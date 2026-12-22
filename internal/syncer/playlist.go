package syncer

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// PlaylistDir is where HiBy players look for .m3u playlists (at the root of
// the SD card).
const PlaylistDir = "playlist_data"

// Path styles for entries inside the .m3u file. HiBy owners report mixed
// results, so this is configurable.
const (
	// PathRelative writes "../<music folder>/<song>" (relative to playlist_data/).
	PathRelative = "relative"
	// PathRoot writes "/<music folder>/<song>" (from the root of the card).
	PathRoot = "root"
)

// Orders for songs in the playlist.
const (
	OrderNewestFirst = "newest_first"
	OrderOldestFirst = "oldest_first"
	OrderTitle       = "title"
)

// PlaylistOptions configures the generated playlist.
type PlaylistOptions struct {
	Name      string // file name without extension; empty disables
	PathStyle string // PathRelative (default) or PathRoot
	Order     string // OrderNewestFirst (default), OrderOldestFirst, OrderTitle
}

// WritePlaylist writes <deviceRoot>/playlist_data/<Name>.m3u listing every
// song in the manifest. folder is the music folder relative to deviceRoot.
func WritePlaylist(deviceRoot, folder string, m *Manifest, opt PlaylistOptions) (string, error) {
	folder = SanitizeRelPath(folder)
	dir := filepath.Join(deviceRoot, PlaylistDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := SanitizeComponent(opt.Name)
	if !strings.HasSuffix(strings.ToLower(name), ".m3u") {
		name += ".m3u"
	}
	out := filepath.Join(dir, name)
	if err := writeFileAtomic(out, []byte(RenderPlaylist(folder, m, opt))); err != nil {
		return "", err
	}
	return out, nil
}

// RenderPlaylist returns the .m3u content. folder is the music folder's
// path relative to the card root, using forward slashes.
func RenderPlaylist(folder string, m *Manifest, opt PlaylistOptions) string {
	entries := make([]Entry, 0, len(m.Entries))
	for _, e := range m.Entries {
		entries = append(entries, e)
	}
	sortEntries(entries, opt.Order)

	prefix := "../" + folder + "/"
	if opt.PathStyle == PathRoot {
		prefix = "/" + folder + "/"
	}
	var b strings.Builder
	b.WriteString("#EXTM3U\n")
	for _, e := range entries {
		title := strings.NewReplacer("\r", " ", "\n", " ").Replace(e.Title)
		fmt.Fprintf(&b, "#EXTINF:-1,%s\n%s%s\n", title, prefix, e.Path)
	}
	return b.String()
}

func sortEntries(es []Entry, order string) {
	sort.SliceStable(es, func(i, j int) bool {
		a, b := es[i], es[j]
		switch order {
		case OrderTitle:
			return strings.ToLower(a.Title) < strings.ToLower(b.Title)
		case OrderOldestFirst:
			if !a.AddedAt.Equal(b.AddedAt) {
				return a.AddedAt.Before(b.AddedAt)
			}
		default: // newest first
			if !a.AddedAt.Equal(b.AddedAt) {
				return a.AddedAt.After(b.AddedAt)
			}
		}
		return a.Path < b.Path
	})
}

// MusicDirFor joins the card root and the configured folder name
// ("Music/Sam" style, either slash) into an absolute directory.
func MusicDirFor(deviceRoot, folder string) string {
	return filepath.Join(deviceRoot, filepath.FromSlash(SanitizeRelPath(folder)))
}
