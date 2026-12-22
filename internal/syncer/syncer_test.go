package syncer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"hiby-sync/internal/source"
)

// fakeSource is an in-memory source.
type fakeSource struct {
	tracks    map[string]source.Track
	data      map[string][]byte
	failOpen  map[string]error
	shortRead map[string]bool // deliver one byte less than advertised
	truncated bool
	opened    []string
}

func newFake() *fakeSource {
	return &fakeSource{tracks: map[string]source.Track{}, data: map[string][]byte{}, failOpen: map[string]error{}, shortRead: map[string]bool{}}
}

var baseTime = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func (f *fakeSource) add(key, rel, content string, addedDays int) {
	t := baseTime.Add(time.Duration(addedDays) * 24 * time.Hour)
	f.tracks[key] = source.Track{Key: key, RelPath: rel, Title: strings.TrimSuffix(filepath.Base(rel), filepath.Ext(rel)),
		Size: int64(len(content)), ModTime: t, AddedAt: t}
	f.data[key] = []byte(content)
}

func (f *fakeSource) Describe() string { return "fake" }
func (f *fakeSource) List(context.Context) ([]source.Track, bool, error) {
	var out []source.Track
	for _, t := range f.tracks {
		out = append(out, t)
	}
	return out, f.truncated, nil
}
func (f *fakeSource) Open(_ context.Context, t source.Track) (io.ReadCloser, error) {
	f.opened = append(f.opened, t.Key)
	if err := f.failOpen[t.Key]; err != nil {
		return nil, err
	}
	d := f.data[t.Key]
	if f.shortRead[t.Key] {
		d = d[:len(d)-1]
	}
	return io.NopCloser(bytes.NewReader(d)), nil
}

const folder = "YouTube Music"

func plan(t *testing.T, root string, src *fakeSource) *Plan {
	t.Helper()
	tracks, trunc, _ := src.List(context.Background())
	p, err := BuildPlan(root, folder, src, tracks, trunc)
	if err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}
	return p
}

func run(t *testing.T, root string, src *fakeSource, applyRemovals bool) (*Plan, *Result) {
	t.Helper()
	p := plan(t, root, src)
	res, err := Execute(context.Background(), p, src, Options{
		ApplyRemovals: applyRemovals,
		Playlist:      PlaylistOptions{Name: "Sam"},
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	return p, res
}

func musicFile(root, rel string) string {
	return filepath.Join(root, folder, filepath.FromSlash(rel))
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read %s: %v", p, err)
	}
	return string(b)
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func keys(items []Item) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.Key)
	}
	sort.Strings(out)
	return out
}

func TestFreshSyncCopiesEverythingAndWritesPlaylist(t *testing.T) {
	root := t.TempDir()
	src := newFake()
	src.add("a", "Song A.m4a", "aaaa", 1)
	src.add("b", "sub/Song B.mp3", "bbbbbb", 2)

	p, res := run(t, root, src, true)
	if len(p.Add) != 2 || res.Added != 2 || res.TotalSongs != 2 {
		t.Fatalf("plan add=%d res=%+v", len(p.Add), res)
	}
	if got := readFile(t, musicFile(root, "Song A.m4a")); got != "aaaa" {
		t.Errorf("content = %q", got)
	}
	if got := readFile(t, musicFile(root, "sub/Song B.mp3")); got != "bbbbbb" {
		t.Errorf("content = %q", got)
	}
	pl := readFile(t, filepath.Join(root, "playlist_data", "Sam.m3u"))
	want := "#EXTM3U\n#EXTINF:-1,Song B\n../YouTube Music/sub/Song B.mp3\n#EXTINF:-1,Song A\n../YouTube Music/Song A.m4a\n"
	if pl != want {
		t.Errorf("playlist:\n%s\nwant:\n%s", pl, want)
	}
	if fi, _ := os.Stat(musicFile(root, "Song A.m4a")); !fi.ModTime().Equal(baseTime.Add(24 * time.Hour)) {
		t.Errorf("mtime not set to AddedAt: %v", fi.ModTime())
	}
}

func TestSecondSyncIsNoop(t *testing.T) {
	root := t.TempDir()
	src := newFake()
	src.add("a", "A.m4a", "aaaa", 1)
	run(t, root, src, true)
	src.opened = nil

	p := plan(t, root, src)
	if p.HasChanges() || len(p.Keep) != 1 {
		t.Fatalf("expected no changes, got add=%d update=%d remove=%d keep=%d", len(p.Add), len(p.Update), len(p.Remove), len(p.Keep))
	}
}

func TestRemovalRequiresApprovalAndPrunesEmptyDirs(t *testing.T) {
	root := t.TempDir()
	src := newFake()
	src.add("a", "A.m4a", "aaaa", 1)
	src.add("b", "sub/B.m4a", "bb", 2)
	run(t, root, src, true)

	delete(src.tracks, "b")
	p, res := run(t, root, src, false) // she chose "keep"
	if got := keys(p.Remove); len(got) != 1 || got[0] != "b" {
		t.Fatalf("remove = %v", got)
	}
	if res.Removed != 0 || !exists(musicFile(root, "sub/B.m4a")) {
		t.Fatal("file removed without approval")
	}

	_, res = run(t, root, src, true)
	if res.Removed != 1 || exists(musicFile(root, "sub/B.m4a")) {
		t.Fatalf("expected removal, res=%+v", res)
	}
	if exists(musicFile(root, "sub")) {
		t.Error("empty subfolder not pruned")
	}
	if !exists(filepath.Join(root, folder)) {
		t.Error("music folder itself must never be removed")
	}
	if pl := readFile(t, filepath.Join(root, "playlist_data", "Sam.m3u")); strings.Contains(pl, "B.m4a") {
		t.Error("removed song still in playlist")
	}
}

func TestUnmanagedFilesAreNeverDeleted(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, folder), 0o755); err != nil {
		t.Fatal(err)
	}
	mine := musicFile(root, "copied by hand.mp3")
	os.WriteFile(mine, []byte("hers"), 0o644)
	other := filepath.Join(root, "Other Music", "x.flac")
	os.MkdirAll(filepath.Dir(other), 0o755)
	os.WriteFile(other, []byte("x"), 0o644)

	src := newFake()
	src.add("a", "A.m4a", "aaaa", 1)
	run(t, root, src, true)
	delete(src.tracks, "a")
	src.add("c", "C.m4a", "c", 3)
	run(t, root, src, true)

	if !exists(mine) || !exists(other) {
		t.Fatal("unmanaged file was deleted")
	}
}

func TestEmptySourceBlocksRemovals(t *testing.T) {
	root := t.TempDir()
	src := newFake()
	src.add("a", "A.m4a", "aaaa", 1)
	run(t, root, src, true)

	empty := newFake()
	p, res := run(t, root, empty, true)
	if !p.RemovalsBlocked || len(p.Remove) != 1 {
		t.Fatalf("expected blocked removal, got %+v", p)
	}
	if res.Removed != 0 || !exists(musicFile(root, "A.m4a")) {
		t.Fatal("empty source wiped the device")
	}
}

func TestTruncatedSourceBlocksRemovals(t *testing.T) {
	root := t.TempDir()
	src := newFake()
	src.add("a", "A.m4a", "aaaa", 1)
	src.add("b", "B.m4a", "bbbb", 2)
	run(t, root, src, true)

	delete(src.tracks, "a")
	src.truncated = true
	p, _ := run(t, root, src, true)
	if !p.RemovalsBlocked || !exists(musicFile(root, "A.m4a")) {
		t.Fatal("truncated listing must not delete")
	}
	if len(p.Warnings) == 0 {
		t.Error("expected a truncation warning")
	}
}

func TestCaseInsensitiveCollisionsGetStableSuffix(t *testing.T) {
	root := t.TempDir()
	src := newFake()
	src.add("k1", "Song.m4a", "one", 1)
	src.add("k2", "song.m4a", "two!", 2)
	src.add("k3", "So:ng.m4a", "three", 3) // sanitises to So_ng, no clash
	p, _ := run(t, root, src, true)

	paths := map[string]string{}
	for _, it := range p.Add {
		paths[it.Key] = it.Path
	}
	if paths["k1"] != "Song.m4a" || paths["k2"] != "song (2).m4a" || paths["k3"] != "So_ng.m4a" {
		t.Fatalf("paths = %v", paths)
	}
	if p2 := plan(t, root, src); p2.HasChanges() {
		t.Fatalf("collision suffix not stable: add=%v update=%v", keys(p2.Add), keys(p2.Update))
	}
}

func TestAdoptsIdenticalExistingFile(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, folder), 0o755)
	os.WriteFile(musicFile(root, "A.m4a"), []byte("aaaa"), 0o644)
	os.WriteFile(musicFile(root, "B.m4a"), []byte("different"), 0o644)

	src := newFake()
	src.add("a", "A.m4a", "aaaa", 1)
	src.add("b", "B.m4a", "bb", 2)
	p, _ := run(t, root, src, true)

	if got := keys(p.Keep); len(got) != 1 || got[0] != "a" {
		t.Fatalf("keep = %v", got)
	}
	if len(p.Add) != 1 || p.Add[0].Path != "B (2).m4a" {
		t.Fatalf("add = %+v", p.Add)
	}
	if readFile(t, musicFile(root, "B.m4a")) != "different" {
		t.Error("existing file with different content was overwritten")
	}
	for _, k := range src.opened {
		if k == "a" {
			t.Error("adopted file was downloaded again")
		}
	}
}

func TestSwitchingSourceTypeAdoptsInsteadOfRemoving(t *testing.T) {
	root := t.TempDir()
	folderSrc := newFake()
	folderSrc.add("file:A.m4a", "A.m4a", "aaaa", 1)
	run(t, root, folderSrc, true)

	pf := newFake()
	pf.add("pinchflat:uuid-1", "A.m4a", "aaaa", 1)
	p, res := run(t, root, pf, true)
	if len(p.Remove) != 0 || len(p.Add) != 0 || res.Removed != 0 {
		t.Fatalf("expected adoption, got add=%v remove=%v", keys(p.Add), keys(p.Remove))
	}
	m, _ := LoadManifest(filepath.Join(root, folder))
	if _, ok := m.Entries["file:A.m4a"]; ok {
		t.Error("old key not dropped from manifest")
	}
	if _, ok := m.Entries["pinchflat:uuid-1"]; !ok {
		t.Error("new key not recorded")
	}
}

func TestChangedAndMissingFilesAreRecopied(t *testing.T) {
	root := t.TempDir()
	src := newFake()
	src.add("a", "A.m4a", "aaaa", 1)
	src.add("b", "B.m4a", "bbbb", 2)
	src.add("c", "C.m4a", "cccc", 3)
	run(t, root, src, true)

	src.add("a", "A.m4a", "aaaa-v2", 1)                        // re-downloaded on the server
	os.Remove(musicFile(root, "B.m4a"))                        // deleted on the device
	os.WriteFile(musicFile(root, "C.m4a"), []byte("c"), 0o644) // truncated on the device

	p, res := run(t, root, src, true)
	if got := keys(p.Update); strings.Join(got, ",") != "a,b,c" {
		t.Fatalf("update = %v", got)
	}
	if res.Updated != 3 || readFile(t, musicFile(root, "A.m4a")) != "aaaa-v2" || readFile(t, musicFile(root, "C.m4a")) != "cccc" {
		t.Fatalf("res=%+v", res)
	}
}

func TestRenameInSourceMovesFile(t *testing.T) {
	root := t.TempDir()
	src := newFake()
	src.add("a", "Old Name.m4a", "aaaa", 1)
	run(t, root, src, true)

	src.add("a", "New Name.m4a", "aaaa", 1)
	p, res := run(t, root, src, true)
	if len(p.Update) != 1 || p.Update[0].OldPath != "Old Name.m4a" || len(p.Remove) != 0 {
		t.Fatalf("plan = %+v", p)
	}
	if res.Updated != 1 || exists(musicFile(root, "Old Name.m4a")) || !exists(musicFile(root, "New Name.m4a")) {
		t.Fatal("rename not applied")
	}
}

func TestSourceFailureSkipsSongAndRetriesNextTime(t *testing.T) {
	root := t.TempDir()
	src := newFake()
	src.add("a", "A.m4a", "aaaa", 1)
	src.add("b", "B.m4a", "bbbb", 2)
	src.failOpen["a"] = errors.New("network down")
	src.shortRead["b"] = true

	_, res := run(t, root, src, true)
	if len(res.Failed) != 2 || res.Added != 0 {
		t.Fatalf("res = %+v", res)
	}
	if exists(musicFile(root, "A.m4a")) || exists(musicFile(root, "B.m4a")) || exists(musicFile(root, "B.m4a"+partSuffix)) {
		t.Fatal("partial files left behind")
	}

	delete(src.failOpen, "a")
	delete(src.shortRead, "b")
	if _, res = run(t, root, src, true); res.Added != 2 {
		t.Fatalf("retry res = %+v", res)
	}
}

func TestNotEnoughSpace(t *testing.T) {
	root := t.TempDir()
	src := newFake()
	src.add("a", "A.m4a", strings.Repeat("x", 100), 1)
	p := plan(t, root, src)
	_, err := Execute(context.Background(), p, src, Options{FreeSpace: func(string) (uint64, error) { return 1 << 20, nil }})
	if !errors.Is(err, ErrNotEnoughSpace) {
		t.Fatalf("err = %v", err)
	}
	if exists(musicFile(root, "A.m4a")) {
		t.Fatal("copied despite lack of space")
	}
}

func TestCancelStopsSync(t *testing.T) {
	root := t.TempDir()
	src := newFake()
	for i := 0; i < 5; i++ {
		src.add(fmt.Sprint(i), fmt.Sprintf("%d.m4a", i), "data", i)
	}
	p := plan(t, root, src)
	ctx, cancel := context.WithCancel(context.Background())
	copied := 0
	res, err := Execute(ctx, p, src, Options{Progress: func(pr Progress) {
		if pr.Stage == StageCopying && pr.Index == 3 && copied == 0 {
			copied = pr.Index - 1
			cancel()
		}
	}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if res.Added != copied {
		t.Fatalf("added = %d, want %d", res.Added, copied)
	}
	// What was copied is recorded, so the next sync only does the rest.
	if p2 := plan(t, root, src); len(p2.Add) != 5-copied {
		t.Fatalf("next plan add = %d", len(p2.Add))
	}
}

func TestLeftoverPartFilesAreCleaned(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, folder), 0o755)
	stale := musicFile(root, "Old.m4a"+partSuffix)
	os.WriteFile(stale, []byte("junk"), 0o644)
	src := newFake()
	src.add("a", "A.m4a", "aaaa", 1)
	run(t, root, src, true)
	if exists(stale) {
		t.Fatal("stale part file not cleaned")
	}
}

func TestCorruptManifestIsAnError(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, folder), 0o755)
	os.WriteFile(filepath.Join(root, folder, ManifestName), []byte("{nope"), 0o644)
	_, err := BuildPlan(root, folder, newFake(), nil, false)
	if err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Fatalf("err = %v", err)
	}
}

func TestMissingDeviceIsAnError(t *testing.T) {
	_, err := BuildPlan(filepath.Join(t.TempDir(), "gone"), folder, newFake(), nil, false)
	if err == nil {
		t.Fatal("expected error")
	}
}
