package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hiby-sync/internal/config"
	"hiby-sync/internal/device"
	"hiby-sync/internal/syncer"
)

type env struct {
	svc     *Service
	library string
	card    string
	plugged bool
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{library: t.TempDir(), card: t.TempDir(), plugged: true}
	svc, err := New(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	svc.listVolumes = func() ([]device.Volume, error) {
		if !e.plugged {
			return nil, nil
		}
		v := device.Volume{Root: e.card}
		if m, err := device.ReadMarker(e.card); err == nil {
			v.Marker = m
		}
		return []device.Volume{v}, nil
	}
	e.svc = svc

	cfg := config.Default()
	cfg.FolderPath = e.library
	cfg.PlaylistName = "Sam"
	if err := svc.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) song(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(e.library, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestEndToEnd(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()

	if _, err := e.svc.Preview(ctx); err == nil || !strings.Contains(err.Error(), "set it up") {
		t.Fatalf("expected setup error, got %v", err)
	}
	if _, err := e.svc.SetupDevice(e.card, "Sam's HiBy"); err != nil {
		t.Fatal(err)
	}
	_, connected, _ := e.svc.Devices()
	if connected == nil || connected.DisplayName() != "Sam's HiBy" {
		t.Fatalf("connected = %+v", connected)
	}

	e.song(t, "One.m4a", "1111")
	e.song(t, "Two.mp3", "22")
	pv, err := e.svc.Preview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(pv.Add) != 2 || !pv.HasChanges || !pv.EnoughSpace {
		t.Fatalf("preview = %+v", pv)
	}

	var stages []string
	res, err := e.svc.Sync(ctx, true, func(p syncer.Progress) { stages = append(stages, p.Stage) })
	if err != nil {
		t.Fatal(err)
	}
	if res.Added != 2 || stages[len(stages)-1] != syncer.StageDone {
		t.Fatalf("res=%+v stages=%v", res, stages)
	}
	if _, err := os.Stat(filepath.Join(e.card, "YouTube Music", "One.m4a")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e.card, "playlist_data", "Sam.m3u")); err != nil {
		t.Fatal(err)
	}

	// The plan is used once.
	if _, err := e.svc.Sync(ctx, true, nil); err == nil {
		t.Fatal("second Sync without Preview should fail")
	}

	// Removal is shown, then applied only when asked.
	os.Remove(filepath.Join(e.library, "Two.mp3"))
	pv, _ = e.svc.Preview(ctx)
	if len(pv.Remove) != 1 || pv.Remove[0].Title != "Two" {
		t.Fatalf("remove = %+v", pv.Remove)
	}
	if res, _ = e.svc.Sync(ctx, false, nil); res.Removed != 0 {
		t.Fatal("removed without approval")
	}
	e.svc.Preview(ctx)
	if res, _ = e.svc.Sync(ctx, true, nil); res.Removed != 1 {
		t.Fatalf("res = %+v", res)
	}
}

func TestUnpluggedAndStalePlan(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.svc.SetupDevice(e.card, "HiBy")
	e.song(t, "One.m4a", "1")

	e.plugged = false
	if _, err := e.svc.Preview(ctx); err == nil || !strings.Contains(err.Error(), "isn't plugged in") {
		t.Fatalf("err = %v", err)
	}

	e.plugged = true
	if _, err := e.svc.Preview(ctx); err != nil {
		t.Fatal(err)
	}
	e.plugged = false
	if _, err := e.svc.Sync(ctx, true, nil); err == nil || !strings.Contains(err.Error(), "unplugged") {
		t.Fatalf("err = %v", err)
	}

	e.plugged = true
	e.svc.Preview(ctx)
	e.svc.planAt = time.Now().Add(-planMaxAge - time.Minute)
	if _, err := e.svc.Sync(ctx, true, nil); err == nil {
		t.Fatal("stale plan accepted")
	}
}

func TestSourceUnavailableMessage(t *testing.T) {
	e := newEnv(t)
	e.svc.SetupDevice(e.card, "HiBy")
	cfg := e.svc.Config()
	cfg.FolderPath = filepath.Join(e.library, "share-not-mounted")
	e.svc.SaveConfig(cfg)
	_, err := e.svc.Preview(context.Background())
	if err == nil || !strings.Contains(err.Error(), "home network") {
		t.Fatalf("err = %v", err)
	}
}

func TestSaveConfigKeepsDevice(t *testing.T) {
	e := newEnv(t)
	m, _ := e.svc.SetupDevice(e.card, "HiBy")
	cfg := e.svc.Config()
	cfg.DeviceID = ""
	cfg.MusicFolder = "Other"
	if err := e.svc.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if got := e.svc.Config(); got.DeviceID != m.ID || got.MusicFolder != "Other" {
		t.Fatalf("cfg = %+v", got)
	}
}
