package syncer

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestSanitizeComponent(t *testing.T) {
	tests := []struct{ in, want string }{
		{"Normal Song.m4a", "Normal Song.m4a"},
		{`AC/DC: "Back" in <Black>?.mp3`, "AC_DC_ _Back_ in _Black__.mp3"},
		{"trailing dots... ", "trailing dots"},
		{"con.mp3", "_con.mp3"},
		{"COM1", "_COM1"},
		{"tab\there\x00.mp3", "tabhere.mp3"},
		{"   ", "_"},
		{"", "_"},
		{"日本語の歌.flac", "日本語の歌.flac"},
		{".hidden", ".hidden"},
	}
	for _, tt := range tests {
		if got := SanitizeComponent(tt.in); got != tt.want {
			t.Errorf("SanitizeComponent(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestSanitizeComponentTruncatesKeepingExtension(t *testing.T) {
	long := strings.Repeat("é", 200) + ".m4a"
	got := SanitizeComponent(long)
	if len(got) > maxComponentBytes || !strings.HasSuffix(got, ".m4a") || !utf8.ValidString(got) {
		t.Fatalf("got %q (%d bytes)", got, len(got))
	}
}

func TestSanitizeRelPathCannotEscape(t *testing.T) {
	tests := map[string]string{
		"../../etc/passwd": "etc/passwd",
		`a\b\c.mp3`:        "a/b/c.mp3",
		"/abs/./x.mp3":     "abs/x.mp3",
		"..":               "_",
		"Music/Sam":        "Music/Sam",
	}
	for in, want := range tests {
		if got := SanitizeRelPath(in); got != want {
			t.Errorf("SanitizeRelPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIsVariantOf(t *testing.T) {
	tests := []struct {
		p, desired string
		want       bool
	}{
		{"Song.m4a", "Song.m4a", true},
		{"song.M4A", "Song.m4a", true},
		{"Song (2).m4a", "Song.m4a", true},
		{"Song (17).m4a", "Song.m4a", true},
		{"Song (1).m4a", "Song.m4a", false},
		{"Song (02).m4a", "Song.m4a", false},
		{"Song (x).m4a", "Song.m4a", false},
		{"Other.m4a", "Song.m4a", false},
		{"dir/Song (2).mp3", "dir/Song.mp3", true},
	}
	for _, tt := range tests {
		if got := isVariantOf(tt.p, tt.desired); got != tt.want {
			t.Errorf("isVariantOf(%q, %q) = %v", tt.p, tt.desired, got)
		}
	}
}

func TestRenderPlaylist(t *testing.T) {
	d := func(n int) time.Time { return baseTime.AddDate(0, 0, n) }
	m := NewManifest()
	m.Entries["1"] = Entry{Path: "b.mp3", Title: "Banana", AddedAt: d(1)}
	m.Entries["2"] = Entry{Path: "sub/a.mp3", Title: "apple\nsplit", AddedAt: d(2)}

	got := RenderPlaylist("Music/Sam", m, PlaylistOptions{PathStyle: PathRoot, Order: OrderOldestFirst})
	want := "#EXTM3U\n#EXTINF:-1,Banana\n/Music/Sam/b.mp3\n#EXTINF:-1,apple split\n/Music/Sam/sub/a.mp3\n"
	if got != want {
		t.Errorf("root/oldest:\n%s", got)
	}
	got = RenderPlaylist("Sam", m, PlaylistOptions{Order: OrderTitle})
	if !strings.HasPrefix(got, "#EXTM3U\n#EXTINF:-1,apple split\n../Sam/sub/a.mp3\n") {
		t.Errorf("relative/title:\n%s", got)
	}
}

func TestHumanBytes(t *testing.T) {
	for in, want := range map[int64]string{0: "0 B", 999: "999 B", 1000: "1.0 kB", 4_200_000: "4.2 MB", 31_900_000_000: "31.9 GB"} {
		if got := HumanBytes(in); got != want {
			t.Errorf("HumanBytes(%d) = %q, want %q", in, got, want)
		}
	}
}
