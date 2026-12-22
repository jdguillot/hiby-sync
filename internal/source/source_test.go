package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func write(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFolderListsAudioOnly(t *testing.T) {
	root := t.TempDir()
	write(t, root, "Song One [abc123].m4a", "1111")
	write(t, root, "Song One [abc123].jpg", "thumb")
	write(t, root, "Song One [abc123].info.json", "{}")
	write(t, root, "sub/Two.MP3", "22")
	write(t, root, ".hidden.mp3", "x")
	write(t, root, ".stfolder/x.mp3", "x") // Syncthing metadata
	write(t, root, "Song.mp3.part", "x")   // in-progress download

	f := NewFolder(root, nil)
	tracks, truncated, err := f.List(context.Background())
	if err != nil || truncated {
		t.Fatalf("List: %v %v", err, truncated)
	}
	var got []string
	for _, tr := range tracks {
		got = append(got, tr.RelPath)
	}
	sort.Strings(got)
	if strings.Join(got, "|") != "Song One [abc123].m4a|sub/Two.MP3" {
		t.Fatalf("got %v", got)
	}

	for _, tr := range tracks {
		if tr.RelPath == "sub/Two.MP3" {
			if tr.Key != "file:sub/Two.MP3" || tr.Title != "Two" || tr.Size != 2 || tr.ModTime.IsZero() {
				t.Errorf("track = %+v", tr)
			}
			rc, err := f.Open(context.Background(), tr)
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(rc)
			rc.Close()
			if string(b) != "22" {
				t.Errorf("content %q", b)
			}
		}
	}
}

func TestFolderCustomExtensions(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a.webm", "x")
	write(t, root, "b.mp3", "x")
	tracks, _, _ := NewFolder(root, []string{"webm"}).List(context.Background())
	if len(tracks) != 1 || tracks[0].RelPath != "a.webm" {
		t.Fatalf("got %+v", tracks)
	}
}

func TestFolderUnavailable(t *testing.T) {
	_, _, err := NewFolder(filepath.Join(t.TempDir(), "not-mounted"), nil).List(context.Background())
	if !errors.Is(err, ErrSourceUnavailable) {
		t.Fatalf("err = %v", err)
	}
	_, _, err = NewFolder("", nil).List(context.Background())
	if !errors.Is(err, ErrSourceUnavailable) {
		t.Fatalf("err = %v", err)
	}
}

func TestFolderOpenRefusesEscape(t *testing.T) {
	f := NewFolder(t.TempDir(), nil)
	if _, err := f.Open(context.Background(), Track{Key: "file:../../etc/passwd"}); err == nil {
		t.Fatal("expected refusal")
	}
}

// fakePinchflat mimics the parts of the Pinchflat-NGX API we use.
func fakePinchflat(t *testing.T, user, pass string, media []map[string]any) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			u, p, ok := r.BasicAuth()
			if user != "" && (!ok || u != user || p != pass) {
				w.Header().Set("WWW-Authenticate", `Basic realm="Pinchflat"`)
				http.Error(w, `{"error":"API access requires configured Basic Auth credentials."}`, http.StatusUnauthorized)
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("GET /pf/api/sources", auth(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
			{"id": 3, "uuid": "s-3", "custom_name": "Sam", "collection_name": "Sam's Playlist", "original_url": "https://music.youtube.com/playlist?list=PL1"},
			{"id": 4, "uuid": "s-4", "custom_name": nil, "collection_name": "Lofi", "original_url": "x"},
		}})
	}))
	mux.HandleFunc("GET /pf/api/media", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("source_id") != "3" || r.URL.Query().Get("limit") != "500" {
			http.Error(w, "bad query "+r.URL.RawQuery, 400)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"data": media})
	}))
	mux.HandleFunc("GET /pf/media/{uuid}/stream", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("uuid") == "missing" {
			http.Error(w, "File not found", 404)
			return
		}
		fmt.Fprintf(w, "audio-of-%s", r.PathValue("uuid"))
	}))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestPinchflatListAndOpen(t *testing.T) {
	media := []map[string]any{
		{"uuid": "u1", "title": "First Song", "media_filepath": "/downloads/playlist/First Song [x1].m4a", "media_size_bytes": 12,
			"media_downloaded_at": "2026-03-01T10:00:00Z", "inserted_at": "2026-02-01T00:00:00Z", "culled_at": nil},
		{"uuid": "u2", "title": "Not downloaded yet", "media_filepath": nil, "media_size_bytes": nil},
		{"uuid": "u3", "title": "Culled", "media_filepath": "/downloads/playlist/c.m4a", "culled_at": "2026-03-02T00:00:00Z"},
		{"uuid": "u4", "title": "", "media_filepath": `D:\pf\playlist\Win Path.opus`, "media_size_bytes": nil,
			"media_downloaded_at": "2026-03-03T10:00:00", "media_redownloaded_at": "2026-04-01T00:00:00Z"},
		{"uuid": "u5", "title": "Bad date", "media_filepath": "/x/y.mp3", "media_downloaded_at": "yesterday"},
	}
	srv := fakePinchflat(t, "admin", "s3cret", media)
	p := NewPinchflat(srv.URL+"/pf/", "admin", "s3cret", 3)

	srcs, err := p.ListSources(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(srcs) != 2 || srcs[0].Name != "Sam" || srcs[1].Name != "Lofi" {
		t.Fatalf("sources = %+v", srcs)
	}

	tracks, truncated, err := p.List(context.Background())
	if err != nil || truncated {
		t.Fatalf("List: %v %v", err, truncated)
	}
	if len(tracks) != 3 {
		t.Fatalf("got %d tracks: %+v", len(tracks), tracks)
	}
	byKey := map[string]Track{}
	for _, tr := range tracks {
		byKey[tr.Key] = tr
	}
	t1 := byKey["pinchflat:u1"]
	if t1.RelPath != "First Song [x1].m4a" || t1.Title != "First Song" || t1.Size != 12 || t1.AddedAt.Month() != 3 {
		t.Errorf("t1 = %+v", t1)
	}
	t4 := byKey["pinchflat:u4"]
	if t4.RelPath != "Win Path.opus" || t4.Title != "Win Path" || t4.Size != -1 || t4.ModTime.Month() != 4 || t4.AddedAt.Day() != 3 {
		t.Errorf("t4 = %+v", t4)
	}
	if _, ok := byKey["pinchflat:u5"]; !ok {
		t.Error("unparseable date should not drop the track")
	}

	rc, err := p.Open(context.Background(), t1)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	rc.Close()
	if string(b) != "audio-of-u1" {
		t.Errorf("stream = %q", b)
	}

	_, err = p.Open(context.Background(), Track{Key: "pinchflat:missing"})
	var he *HTTPError
	if !errors.As(err, &he) || he.Status != 404 {
		t.Errorf("err = %v", err)
	}
}

func TestPinchflatTruncation(t *testing.T) {
	media := make([]map[string]any, PinchflatMaxItems)
	for i := range media {
		media[i] = map[string]any{"uuid": fmt.Sprint("u", i), "title": "s", "media_filepath": fmt.Sprintf("/d/%d.m4a", i)}
	}
	srv := fakePinchflat(t, "", "", media)
	_, truncated, err := NewPinchflat(srv.URL+"/pf", "", "", 3).List(context.Background())
	if err != nil || !truncated {
		t.Fatalf("truncated=%v err=%v", truncated, err)
	}
}

func TestPinchflatBadCredentials(t *testing.T) {
	srv := fakePinchflat(t, "admin", "s3cret", nil)
	_, err := NewPinchflat(srv.URL+"/pf", "admin", "wrong", 3).ListSources(context.Background())
	var he *HTTPError
	if !errors.As(err, &he) || he.Status != 401 || !strings.Contains(err.Error(), "username/password") {
		t.Fatalf("err = %v", err)
	}
}

func TestPinchflatUnreachableAndMisconfigured(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	if _, _, err := NewPinchflat(url, "", "", 3).List(context.Background()); !errors.Is(err, ErrSourceUnavailable) {
		t.Errorf("unreachable err = %v", err)
	}
	if _, _, err := NewPinchflat("", "", "", 3).List(context.Background()); !errors.Is(err, ErrSourceUnavailable) {
		t.Errorf("empty url err = %v", err)
	}
	if _, _, err := NewPinchflat("not a url", "", "", 3).List(context.Background()); err == nil {
		t.Error("expected invalid URL error")
	}
	if _, _, err := NewPinchflat("http://x", "", "", 0).List(context.Background()); err == nil {
		t.Error("expected missing source error")
	}
}

func TestPinchflatNotPinchflat(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("<html>login</html>"))
	}))
	defer srv.Close()
	_, err := NewPinchflat(srv.URL, "", "", 3).ListSources(context.Background())
	if err == nil || !strings.Contains(err.Error(), "Pinchflat-NGX") {
		t.Fatalf("err = %v", err)
	}
}

func TestTitleFromName(t *testing.T) {
	tests := map[string]string{
		"sub/Espresso - Sabrina Carpenter [eVli-tstM5E].m4a": "Espresso - Sabrina Carpenter",
		"Song [short].m4a":                  "Song [short]",
		"[dQw4w9WgXcQ].m4a":                 "[dQw4w9WgXcQ]",
		"Live [Official] [dQw4w9WgXcQ].mp3": "Live [Official]",
	}
	for in, want := range tests {
		if got := titleFromName(in); got != want {
			t.Errorf("titleFromName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIsAudio(t *testing.T) {
	if !IsAudio("x.FLAC", nil) || IsAudio("x.jpg", nil) || !IsAudio("x.ogg", []string{"ogg"}) || IsAudio("x.mp3", []string{".ogg"}) {
		t.Fatal("IsAudio mismatch")
	}
}
