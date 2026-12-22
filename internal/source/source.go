// Package source lists and reads the songs that should end up on the device.
//
// Two implementations exist: Folder (any local path, including mounted
// SMB/NFS shares and Syncthing folders) and Pinchflat (the Pinchflat-NGX
// HTTP API).
package source

import (
	"context"
	"io"
	"path"
	"regexp"
	"strings"
	"time"
)

// Track is one song available from a source.
type Track struct {
	// Key uniquely and stably identifies the track within its source. It is
	// what the sync manifest uses to recognise a song across runs.
	Key string
	// RelPath is the path the song should have on the device, relative to
	// the managed music folder, using forward slashes. It is not yet
	// sanitised for FAT/exFAT; the syncer does that.
	RelPath string
	// Title is a human-friendly name used in the UI and playlist.
	Title string
	// Size is the file size in bytes, or -1 if unknown.
	Size int64
	// ModTime is when the source file last changed (zero if unknown).
	ModTime time.Time
	// AddedAt is when the song appeared in the source; used for ordering.
	AddedAt time.Time
}

// Source is somewhere songs come from.
type Source interface {
	// Describe returns a short human-readable description, e.g. a path or URL.
	Describe() string
	// List returns all tracks currently available. Truncated is true when
	// the source could not return the complete list (callers must then not
	// treat missing tracks as deleted).
	List(ctx context.Context) (tracks []Track, truncated bool, err error)
	// Open returns the track's content.
	Open(ctx context.Context, t Track) (io.ReadCloser, error)
}

// DefaultExtensions are the audio file types synced when none are configured.
// They are formats the HiBy R1 can play.
var DefaultExtensions = []string{
	".mp3", ".m4a", ".aac", ".flac", ".ogg", ".opus", ".wav", ".ape",
	".wma", ".aiff", ".aif", ".alac", ".dsf", ".dff",
}

// IsAudio reports whether name has one of the given extensions
// (case-insensitive). An empty list means DefaultExtensions.
func IsAudio(name string, exts []string) bool {
	if len(exts) == 0 {
		exts = DefaultExtensions
	}
	ext := strings.ToLower(path.Ext(name))
	for _, e := range exts {
		e = strings.ToLower(e)
		if !strings.HasPrefix(e, ".") {
			e = "." + e
		}
		if ext == e {
			return true
		}
	}
	return false
}

// youtubeIDSuffix matches the " [dQw4w9WgXcQ]" yt-dlp/Pinchflat append to
// file names by default. YouTube video IDs are exactly 11 characters.
var youtubeIDSuffix = regexp.MustCompile(`\s*\[[A-Za-z0-9_-]{11}\]$`)

// titleFromName derives a display title from a file name.
func titleFromName(name string) string {
	base := path.Base(name)
	title := strings.TrimSuffix(base, path.Ext(base))
	if t := youtubeIDSuffix.ReplaceAllString(title, ""); t != "" {
		title = t
	}
	return title
}
