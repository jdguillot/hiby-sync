package syncer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"hiby-sync/internal/source"
)

// partSuffix marks a file that is still being copied.
const partSuffix = ".hibysync-part"

// Stage names reported in Progress.
const (
	StageRemoving = "removing"
	StageCopying  = "copying"
	StagePlaylist = "playlist"
	StageDone     = "done"
)

// Progress is reported while a sync runs.
type Progress struct {
	Stage      string `json:"stage"`
	Current    string `json:"current"`    // title of the song being processed
	Index      int    `json:"index"`      // 1-based position within the stage
	Count      int    `json:"count"`      // songs in the stage
	BytesDone  int64  `json:"bytesDone"`  // across the whole copy stage
	BytesTotal int64  `json:"bytesTotal"` // known total for the copy stage
}

// Options control Execute.
type Options struct {
	// ApplyRemovals deletes songs that left the source (ignored when the
	// plan has RemovalsBlocked).
	ApplyRemovals bool
	// Playlist, if Name is set, writes an .m3u playlist of all managed songs.
	Playlist PlaylistOptions
	// FreeSpace reports free bytes at a path. nil skips the space check.
	FreeSpace func(path string) (uint64, error)
	// Progress is called often during the sync. May be nil.
	Progress func(Progress)
}

// Failure is a song that could not be synced.
type Failure struct {
	Title string `json:"title"`
	Error string `json:"error"`
}

// Result summarises a completed sync.
type Result struct {
	Added        int       `json:"added"`
	Updated      int       `json:"updated"`
	Removed      int       `json:"removed"`
	Kept         int       `json:"kept"`
	Failed       []Failure `json:"failed,omitempty"`
	PlaylistPath string    `json:"playlistPath,omitempty"`
	TotalSongs   int       `json:"totalSongs"`
	Duration     string    `json:"duration"`
}

// ErrNotEnoughSpace is returned before copying when the device is too full.
var ErrNotEnoughSpace = errors.New("not enough free space on the device")

// deviceError wraps failures writing to the device. They abort the sync
// (the device was probably unplugged or is full); source-side failures only
// skip the affected song.
type deviceError struct{ err error }

func (e *deviceError) Error() string { return e.err.Error() }
func (e *deviceError) Unwrap() error { return e.err }

// Execute carries out the plan.
func Execute(ctx context.Context, p *Plan, src source.Source, opt Options) (*Result, error) {
	start := time.Now()
	report := opt.Progress
	if report == nil {
		report = func(Progress) {}
	}
	res := &Result{}
	m := p.manifest.clone()
	if src != nil {
		m.Source = src.Describe()
	}

	if err := os.MkdirAll(p.MusicDir, 0o755); err != nil {
		return nil, &deviceError{fmt.Errorf("cannot create %s on the device: %w", p.MusicDir, err)}
	}
	cleanupPartFiles(p.MusicDir)

	// Record adoptions and refreshed entries first; they need no copying.
	for _, k := range p.dropKeys {
		delete(m.Entries, k)
	}
	for _, it := range p.Keep {
		m.Entries[it.Key] = it.entry
	}
	res.Kept = len(p.Keep)
	if err := m.Save(p.MusicDir); err != nil {
		return nil, &deviceError{fmt.Errorf("cannot write to the device: %w", err)}
	}

	// Removals first, so their space is available for new songs.
	if opt.ApplyRemovals && !p.RemovalsBlocked && len(p.Remove) > 0 {
		for i, it := range p.Remove {
			if err := ctx.Err(); err != nil {
				return res, err
			}
			report(Progress{Stage: StageRemoving, Current: it.Title, Index: i + 1, Count: len(p.Remove)})
			if err := removeManaged(p.MusicDir, it.Path); err != nil {
				res.Failed = append(res.Failed, Failure{Title: it.Title, Error: "could not remove: " + err.Error()})
				continue
			}
			delete(m.Entries, it.Key)
			res.Removed++
		}
		if err := m.Save(p.MusicDir); err != nil {
			return res, &deviceError{err}
		}
	}

	copies := append(append([]Item(nil), p.Add...), p.Update...)
	if opt.FreeSpace != nil && p.BytesToCopy > 0 {
		free, err := opt.FreeSpace(p.MusicDir)
		const margin = 16 << 20 // leave a little room for the file system
		if err == nil && uint64(p.BytesToCopy)+margin > free {
			return res, fmt.Errorf("%w: need %s, only %s free", ErrNotEnoughSpace, HumanBytes(p.BytesToCopy), HumanBytes(int64(free)))
		}
	}

	var done int64
	isAdd := make(map[string]bool, len(p.Add))
	for _, it := range p.Add {
		isAdd[it.Key] = true
	}
	for i, it := range copies {
		if err := ctx.Err(); err != nil {
			_ = m.Save(p.MusicDir)
			return res, err
		}
		prog := Progress{Stage: StageCopying, Current: it.Title, Index: i + 1, Count: len(copies), BytesDone: done, BytesTotal: p.BytesToCopy}
		report(prog)
		n, err := copyTrack(ctx, p.MusicDir, src, it, func(written int64) {
			prog.BytesDone = done + written
			report(prog)
		})
		var devErr *deviceError
		if errors.As(err, &devErr) || errors.Is(err, context.Canceled) {
			_ = m.Save(p.MusicDir)
			return res, err
		}
		if err != nil {
			res.Failed = append(res.Failed, Failure{Title: it.Title, Error: err.Error()})
			continue
		}
		if it.Size >= 0 {
			done += it.Size
		}
		if it.OldPath != "" && foldPath(it.OldPath) != foldPath(it.Path) {
			_ = removeManaged(p.MusicDir, it.OldPath)
		}
		m.Entries[it.Key] = Entry{
			Path: it.Path, Title: it.Title, Size: n,
			SourceSize: it.track.Size, SourceModTime: it.track.ModTime, AddedAt: it.track.AddedAt,
		}
		if isAdd[it.Key] {
			res.Added++
		} else {
			res.Updated++
		}
		// Save after every song so an unplug mid-sync loses at most one.
		if err := m.Save(p.MusicDir); err != nil {
			return res, &deviceError{err}
		}
	}

	if opt.Playlist.Name != "" {
		report(Progress{Stage: StagePlaylist, Current: opt.Playlist.Name})
		path, err := WritePlaylist(p.DeviceRoot, p.Folder, m, opt.Playlist)
		if err != nil {
			res.Failed = append(res.Failed, Failure{Title: "Playlist " + opt.Playlist.Name, Error: err.Error()})
		} else {
			res.PlaylistPath = path
		}
	}

	if err := m.Save(p.MusicDir); err != nil {
		return res, &deviceError{err}
	}
	res.TotalSongs = len(m.Entries)
	res.Duration = time.Since(start).Round(time.Second).String()
	report(Progress{Stage: StageDone})
	return res, nil
}

// copyTrack copies one song to a temp file, verifies it, flushes it to the
// device and renames it into place. It returns the bytes written.
func copyTrack(ctx context.Context, musicDir string, src source.Source, it Item, onProgress func(int64)) (int64, error) {
	dst := filepath.Join(musicDir, filepath.FromSlash(it.Path))
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return 0, &deviceError{err}
	}

	r, err := src.Open(ctx, it.track)
	if err != nil {
		return 0, fmt.Errorf("could not read from source: %w", err)
	}
	defer r.Close()

	tmp := dst + partSuffix
	f, err := os.Create(tmp)
	if err != nil {
		return 0, &deviceError{err}
	}
	committed := false
	defer func() {
		if !committed {
			f.Close()
			os.Remove(tmp)
		}
	}()

	pw := &progressWriter{w: f, report: onProgress}
	n, err := io.Copy(pw, &ctxReader{ctx: ctx, r: r})
	if err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		if pw.writeErr != nil {
			return 0, &deviceError{fmt.Errorf("writing to the device failed: %w", pw.writeErr)}
		}
		return 0, fmt.Errorf("download interrupted: %w", err)
	}
	if it.Size >= 0 && n != it.Size {
		return 0, fmt.Errorf("incomplete copy: got %s of %s", HumanBytes(n), HumanBytes(it.Size))
	}
	if err := f.Sync(); err != nil {
		return 0, &deviceError{err}
	}
	if err := f.Close(); err != nil {
		return 0, &deviceError{err}
	}
	if err := os.Rename(tmp, dst); err != nil {
		return 0, &deviceError{err}
	}
	committed = true
	if t := it.track.AddedAt; !t.IsZero() {
		_ = os.Chtimes(dst, t, t) // nice-to-have: sorts by date on the device
	}
	return n, nil
}

// removeManaged deletes a managed file and any directories it leaves empty
// (never the music folder itself).
func removeManaged(musicDir, rel string) error {
	full := filepath.Join(musicDir, filepath.FromSlash(rel))
	if r, err := filepath.Rel(musicDir, full); err != nil || r == "." || strings.HasPrefix(r, "..") {
		return fmt.Errorf("refusing to delete outside the music folder: %q", rel)
	}
	if err := os.Remove(full); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for dir := filepath.Dir(full); dir != musicDir && strings.HasPrefix(dir, musicDir); dir = filepath.Dir(dir) {
		if os.Remove(dir) != nil { // fails when not empty: stop there
			break
		}
	}
	return nil
}

// cleanupPartFiles removes leftovers from an interrupted sync.
func cleanupPartFiles(musicDir string) {
	_ = filepath.WalkDir(musicDir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(d.Name(), partSuffix) {
			_ = os.Remove(p)
		}
		return nil
	})
}

type progressWriter struct {
	w        io.Writer
	n        int64
	last     time.Time
	report   func(int64)
	writeErr error
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	p.n += int64(n)
	if err != nil {
		p.writeErr = err
	}
	if now := time.Now(); now.Sub(p.last) > 150*time.Millisecond {
		p.last = now
		p.report(p.n)
	}
	return n, err
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(b []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(b)
}

// HumanBytes formats a byte count like "4.2 MB".
func HumanBytes(n int64) string {
	const unit = 1000
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "kMGTPE"[exp])
}
