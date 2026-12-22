// Package syncer works out what has to change on the device (a Plan) and
// then carries it out (Execute).
//
// Safety rules:
//   - Only the managed music folder is ever written to (plus one playlist
//     file in playlist_data/).
//   - Only files recorded in the manifest are ever deleted.
//   - Removals are blocked when the source looks broken (empty, or only a
//     partial listing), because an unmounted share must never wipe the
//     device.
package syncer

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"hiby-sync/internal/source"
)

// Item is one song in a plan.
type Item struct {
	Key     string `json:"key"`
	Title   string `json:"title"`
	Path    string `json:"path"`              // relative to the music folder
	Size    int64  `json:"size"`              // expected bytes, -1 if unknown
	Reason  string `json:"reason,omitempty"`  // why an update is needed
	OldPath string `json:"oldPath,omitempty"` // previous path to delete after copying

	track source.Track
	entry Entry // for Keep: the manifest entry to record
}

// Plan describes what a sync will do. Nothing is touched until Execute.
type Plan struct {
	DeviceRoot string `json:"deviceRoot"` // root of the SD card
	Folder     string `json:"folder"`     // managed folder, relative to DeviceRoot
	MusicDir   string `json:"musicDir"`   // DeviceRoot + Folder
	Source     string `json:"source"`

	Add    []Item `json:"add"`    // new songs to copy
	Update []Item `json:"update"` // songs to copy again (changed or missing)
	Keep   []Item `json:"keep"`   // already on the device, nothing to do
	Remove []Item `json:"remove"` // no longer in the source

	// RemovalsBlocked is set when removing would be unsafe; Remove is then
	// informational only and Execute will not delete anything.
	RemovalsBlocked bool     `json:"removalsBlocked"`
	BlockedReason   string   `json:"blockedReason,omitempty"`
	Warnings        []string `json:"warnings,omitempty"`

	BytesToCopy  int64 `json:"bytesToCopy"`
	UnknownSizes int   `json:"unknownSizes"` // songs whose size we don't know yet

	manifest *Manifest
	dropKeys []string // manifest keys whose file was adopted by another key
}

// HasChanges reports whether executing the plan would do anything besides
// refreshing the playlist.
func (p *Plan) HasChanges() bool {
	return len(p.Add) > 0 || len(p.Update) > 0 || (len(p.Remove) > 0 && !p.RemovalsBlocked)
}

// BuildPlan compares the source listing with what is on the device.
//
// deviceRoot is the root of the SD card and folder the managed music folder
// inside it (e.g. "YouTube Music"); the folder need not exist yet.
func BuildPlan(deviceRoot, folder string, src source.Source, tracks []source.Track, truncated bool) (*Plan, error) {
	if fi, err := os.Stat(deviceRoot); err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("device %s is not available", deviceRoot)
	}
	folder = SanitizeRelPath(folder)
	musicDir := MusicDirFor(deviceRoot, folder)
	m, err := LoadManifest(musicDir)
	if err != nil {
		return nil, err
	}

	p := &Plan{DeviceRoot: deviceRoot, Folder: folder, MusicDir: musicDir, manifest: m}
	if src != nil {
		p.Source = src.Describe()
	}

	// Deterministic order so collision suffixes are stable between runs.
	tracks = append([]source.Track(nil), tracks...)
	sort.SliceStable(tracks, func(i, j int) bool { return tracks[i].Key < tracks[j].Key })

	inSource := make(map[string]bool, len(tracks))
	for _, t := range tracks {
		if inSource[t.Key] {
			p.Warnings = append(p.Warnings, fmt.Sprintf("duplicate song in source ignored: %s", t.Title))
		}
		inSource[t.Key] = true
	}

	statDev := func(rel string) (fs.FileInfo, bool) {
		fi, err := os.Stat(filepath.Join(musicDir, filepath.FromSlash(rel)))
		if err != nil || !fi.Mode().IsRegular() {
			return nil, false
		}
		return fi, true
	}

	claimed := map[string]string{} // folded path -> key
	var pending []source.Track
	seen := map[string]bool{}

	// Pass 1: songs already on the device at (a variant of) their expected path.
	for _, t := range tracks {
		if seen[t.Key] {
			continue
		}
		seen[t.Key] = true
		desired := SanitizeRelPath(t.RelPath)
		e, ok := m.Entries[t.Key]
		if !ok || !isVariantOf(e.Path, desired) {
			pending = append(pending, t)
			continue
		}
		if _, taken := claimed[foldPath(e.Path)]; taken {
			pending = append(pending, t)
			continue
		}
		claimed[foldPath(e.Path)] = t.Key
		it := Item{Key: t.Key, Title: t.Title, Path: e.Path, Size: t.Size, track: t}

		fi, exists := statDev(e.Path)
		switch {
		case !exists:
			it.Reason = "missing from the device"
			p.Update = append(p.Update, it)
		case fi.Size() != e.Size:
			it.Reason = "file on the device is incomplete or was changed"
			p.Update = append(p.Update, it)
		case sourceChanged(t, e):
			it.Reason = "updated in the source"
			p.Update = append(p.Update, it)
		default:
			it.entry = refreshEntry(e, t)
			p.Keep = append(p.Keep, it)
		}
	}

	// Pass 2: new songs, renamed songs, and songs whose path was taken.
	for _, t := range pending {
		desired := SanitizeRelPath(t.RelPath)
		prev, inManifest := m.Entries[t.Key]
		placed := false
		for n := 1; n <= 1000 && !placed; n++ {
			cand := withSuffix(desired, n)
			if _, taken := claimed[foldPath(cand)]; taken {
				continue
			}
			fi, exists := statDev(cand)
			if !exists {
				claimed[foldPath(cand)] = t.Key
				it := Item{Key: t.Key, Title: t.Title, Path: cand, Size: t.Size, track: t}
				if inManifest {
					it.Reason = "renamed in the source"
					it.OldPath = prev.Path
					p.Update = append(p.Update, it)
				} else {
					p.Add = append(p.Add, it)
				}
				placed = true
				continue
			}
			// Something is already there. Adopt it if it is clearly the
			// same song (e.g. copied by hand earlier, or the manifest was
			// lost); otherwise leave it alone and try another name.
			if !inManifest && t.Size >= 0 && fi.Size() == t.Size {
				claimed[foldPath(cand)] = t.Key
				p.Keep = append(p.Keep, Item{
					Key: t.Key, Title: t.Title, Path: cand, Size: t.Size, track: t,
					entry: Entry{Path: cand, Title: t.Title, Size: fi.Size(), SourceSize: t.Size,
						SourceModTime: t.ModTime, AddedAt: t.AddedAt},
				})
				placed = true
			}
		}
		if !placed {
			p.Warnings = append(p.Warnings, fmt.Sprintf("could not find a free file name for %q; skipped", t.Title))
		}
	}

	// A renamed song's old file can only be deleted if nothing else now
	// lives at that path.
	for i := range p.Update {
		if op := p.Update[i].OldPath; op != "" {
			if _, taken := claimed[foldPath(op)]; taken {
				p.Update[i].OldPath = ""
			}
		}
	}

	// Removals: managed files whose song is gone from the source.
	removeKeys := make([]string, 0)
	for k := range m.Entries {
		if !inSource[k] {
			removeKeys = append(removeKeys, k)
		}
	}
	sort.Strings(removeKeys)
	for _, k := range removeKeys {
		e := m.Entries[k]
		if _, taken := claimed[foldPath(e.Path)]; taken {
			p.dropKeys = append(p.dropKeys, k)
			continue
		}
		p.Remove = append(p.Remove, Item{Key: k, Title: e.Title, Path: e.Path, Size: e.Size})
	}

	switch {
	case len(p.Remove) > 0 && len(tracks) == 0:
		p.RemovalsBlocked = true
		p.BlockedReason = "The music source is empty. This usually means the server or network folder isn't connected, so nothing will be removed from the device."
	case len(p.Remove) > 0 && truncated:
		p.RemovalsBlocked = true
		p.BlockedReason = fmt.Sprintf("Pinchflat only lists the newest %d songs, so songs beyond that can't be checked. Nothing will be removed.", source.PinchflatMaxItems)
	}
	if truncated {
		p.Warnings = append(p.Warnings, fmt.Sprintf("Only the newest %d songs from Pinchflat can be synced. Use the folder source to sync more.", source.PinchflatMaxItems))
	}

	for _, list := range [][]Item{p.Add, p.Update} {
		for _, it := range list {
			if it.Size >= 0 {
				p.BytesToCopy += it.Size
			} else {
				p.UnknownSizes++
			}
		}
	}
	return p, nil
}

func sourceChanged(t source.Track, e Entry) bool {
	if t.Size >= 0 && e.SourceSize >= 0 && t.Size != e.SourceSize {
		return true
	}
	if !t.ModTime.IsZero() && !e.SourceModTime.IsZero() && !t.ModTime.Equal(e.SourceModTime) {
		return true
	}
	return false
}

func refreshEntry(e Entry, t source.Track) Entry {
	e.Title = t.Title
	if !t.AddedAt.IsZero() {
		e.AddedAt = t.AddedAt
	}
	if e.SourceSize < 0 && t.Size >= 0 {
		e.SourceSize = t.Size
	}
	if e.SourceModTime.IsZero() {
		e.SourceModTime = t.ModTime
	}
	return e
}

// isVariantOf reports whether p is desired or desired with a " (n)" suffix,
// compared case-insensitively.
func isVariantOf(p, desired string) bool {
	fp, fd := foldPath(p), foldPath(desired)
	if fp == fd {
		return true
	}
	ext := path.Ext(fd)
	stem := strings.TrimSuffix(fd, ext)
	rest, ok := strings.CutPrefix(fp, stem+" (")
	if !ok {
		return false
	}
	num, ok := strings.CutSuffix(rest, ")"+ext)
	if !ok {
		return false
	}
	n, err := strconv.Atoi(num)
	return err == nil && n >= 2 && strconv.Itoa(n) == num
}
