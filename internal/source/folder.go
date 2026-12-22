package source

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Folder reads songs from a directory tree. Subdirectories are preserved.
type Folder struct {
	Root       string
	Extensions []string // empty = DefaultExtensions
}

// NewFolder returns a Folder source rooted at root.
func NewFolder(root string, exts []string) *Folder {
	return &Folder{Root: root, Extensions: exts}
}

func (f *Folder) Describe() string { return f.Root }

// ErrSourceUnavailable means the source location cannot be reached at all
// (e.g. the network share is not mounted). It is distinct from "empty".
var ErrSourceUnavailable = errors.New("music source is not available")

func (f *Folder) List(ctx context.Context) ([]Track, bool, error) {
	if strings.TrimSpace(f.Root) == "" {
		return nil, false, fmt.Errorf("%w: no folder configured", ErrSourceUnavailable)
	}
	info, err := os.Stat(f.Root)
	if err != nil {
		return nil, false, fmt.Errorf("%w: %v", ErrSourceUnavailable, err)
	}
	if !info.IsDir() {
		return nil, false, fmt.Errorf("%w: %s is not a folder", ErrSourceUnavailable, f.Root)
	}

	var tracks []Track
	err = filepath.WalkDir(f.Root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			// A single unreadable subdirectory should not abort the whole
			// listing, but an error at the root must.
			if p == f.Root {
				return walkErr
			}
			return fs.SkipDir
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if p != f.Root && strings.HasPrefix(name, ".") {
				return fs.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".") || !d.Type().IsRegular() || !IsAudio(name, f.Extensions) {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil // vanished mid-walk
		}
		rel, err := filepath.Rel(f.Root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		tracks = append(tracks, Track{
			Key:     "file:" + rel,
			RelPath: rel,
			Title:   titleFromName(rel),
			Size:    fi.Size(),
			ModTime: fi.ModTime(),
			AddedAt: fi.ModTime(),
		})
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return tracks, false, nil
}

func (f *Folder) Open(_ context.Context, t Track) (io.ReadCloser, error) {
	rel := strings.TrimPrefix(t.Key, "file:")
	full := filepath.Join(f.Root, filepath.FromSlash(rel))
	// Defence in depth: never read outside the root.
	if r, err := filepath.Rel(f.Root, full); err != nil || strings.HasPrefix(r, "..") {
		return nil, fmt.Errorf("track path escapes source folder: %q", rel)
	}
	return os.Open(full)
}
