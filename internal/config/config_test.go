package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"hiby-sync/internal/source"
	"hiby-sync/internal/syncer"
)

func TestLoadMissingGivesDefaults(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "nope.json"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SourceType != SourceFolder || cfg.MusicFolder != "YouTube Music" || !cfg.PlaylistEnabled {
		t.Fatalf("cfg = %+v", cfg)
	}
}

func TestSaveLoadRoundTripAndNormalise(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "config.json")
	in := Default()
	in.SourceType = SourcePinchflat
	in.PinchflatURL = "  http://nas:8945/ "
	in.PinchflatPassword = "secret"
	in.PinchflatSourceID = 7
	in.MusicFolder = "Music/Sa:m"
	in.PlaylistOrder = "bogus"
	if err := Save(path, in); err != nil {
		t.Fatal(err)
	}
	out, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if out.PinchflatURL != "http://nas:8945" || out.MusicFolder != "Music/Sa_m" || out.PlaylistOrder != syncer.OrderNewestFirst || out.PinchflatPassword != "secret" {
		t.Fatalf("out = %+v", out)
	}
	if runtime.GOOS != "windows" {
		fi, _ := os.Stat(path)
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("perm = %v", fi.Mode().Perm())
		}
	}
}

func TestLoadDamaged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	os.WriteFile(path, []byte("{"), 0o600)
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Fatalf("err = %v", err)
	}
}

func TestProblems(t *testing.T) {
	c := Default()
	if len(c.Problems()) != 2 {
		t.Fatalf("problems = %v", c.Problems())
	}
	c.FolderPath = "/x"
	c.DeviceID = "d"
	if len(c.Problems()) != 0 {
		t.Fatalf("problems = %v", c.Problems())
	}
	c.SourceType = SourcePinchflat
	if len(c.Problems()) != 2 {
		t.Fatalf("problems = %v", c.Problems())
	}
}

func TestBuildSourceAndPlaylist(t *testing.T) {
	c := Default()
	c.FolderPath = "/music"
	if _, ok := c.BuildSource().(*source.Folder); !ok {
		t.Error("expected folder source")
	}
	c.SourceType = SourcePinchflat
	if _, ok := c.BuildSource().(*source.Pinchflat); !ok {
		t.Error("expected pinchflat source")
	}
	if c.PlaylistOptions().Name == "" {
		t.Error("playlist should be enabled by default")
	}
	c.PlaylistEnabled = false
	if c.PlaylistOptions().Name != "" {
		t.Error("disabled playlist should have empty name")
	}
}

func TestPathOverride(t *testing.T) {
	t.Setenv("HIBY_SYNC_CONFIG", "/tmp/x.json")
	if p, _ := Path(); p != "/tmp/x.json" {
		t.Fatal(p)
	}
}
