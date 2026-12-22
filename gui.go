package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"hiby-sync/internal/app"
	"hiby-sync/internal/config"
	"hiby-sync/internal/device"
	"hiby-sync/internal/source"
	"hiby-sync/internal/syncer"
)

// Event names sent to the frontend.
const (
	evState    = "state"         // State: devices or settings changed
	evProgress = "sync:progress" // syncer.Progress
	evDone     = "sync:done"     // SyncDone
)

// GUI is bound to the frontend as window.go.main.GUI.
type GUI struct {
	ctx        context.Context
	svc        *app.Service
	startupErr string

	mu      sync.Mutex
	lastSig string
}

// State is everything the frontend needs to render.
type State struct {
	Config       config.Config   `json:"config"`
	Problems     []string        `json:"problems"`
	Volumes      []device.Volume `json:"volumes"`
	Connected    *device.Volume  `json:"connected"`
	Syncing      bool            `json:"syncing"`
	ConfigPath   string          `json:"configPath"`
	Version      string          `json:"version"`
	StartupError string          `json:"startupError,omitempty"`
}

// SyncDone is sent when a sync finishes, successfully or not.
type SyncDone struct {
	Result *syncer.Result `json:"result"`
	Error  string         `json:"error,omitempty"`
	Detail string         `json:"detail,omitempty"`
}

// uiError formats an error for the frontend: the friendly message, then a
// blank line, then the technical detail (the JS splits on the blank line).
func uiError(err error) error {
	if err == nil {
		return nil
	}
	msg, detail := splitError(err)
	if detail == "" {
		return errors.New(msg)
	}
	return errors.New(msg + "\n\n" + detail)
}

func splitError(err error) (msg, detail string) {
	var fe *app.FriendlyError
	if errors.As(err, &fe) {
		return fe.Msg, fe.Detail()
	}
	return err.Error(), ""
}

func newGUI(svc *app.Service, startupErr error) *GUI {
	g := &GUI{svc: svc}
	if startupErr != nil {
		g.startupErr = startupErr.Error()
	}
	return g
}

func (g *GUI) startup(ctx context.Context) {
	g.ctx = ctx
	go g.watchDevices(ctx)
}

// beforeClose stops the window closing mid-sync without asking.
func (g *GUI) beforeClose(ctx context.Context) (prevent bool) {
	if !g.svc.Syncing() {
		return false
	}
	answer, err := runtime.MessageDialog(ctx, runtime.MessageDialogOptions{
		Type:          runtime.QuestionDialog,
		Title:         "Sync in progress",
		Message:       "Music is still being copied. Stop syncing and quit?",
		Buttons:       []string{"Keep syncing", "Stop and quit"},
		DefaultButton: "Keep syncing",
		CancelButton:  "Keep syncing",
	})
	if err != nil {
		return true
	}
	// Linux/Windows return the button text; GTK may return "Yes"/"No".
	if answer == "Stop and quit" || answer == "Yes" {
		g.svc.Cancel()
		time.Sleep(300 * time.Millisecond) // let the current file clean up
		return false
	}
	return true
}

// watchDevices polls for drives and pushes state when anything changes.
func (g *GUI) watchDevices(ctx context.Context) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		st := g.GetState()
		sig := stateSignature(st)
		g.mu.Lock()
		changed := sig != g.lastSig
		g.lastSig = sig
		g.mu.Unlock()
		if changed {
			runtime.EventsEmit(ctx, evState, st)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func stateSignature(st State) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%v|", st.Syncing)
	for _, v := range st.Volumes {
		id := ""
		if v.Marker != nil {
			id = v.Marker.ID + v.Marker.Name
		}
		fmt.Fprintf(&b, "%s/%s/%v;", v.Root, id, v.LooksHiBy)
	}
	return b.String()
}

// GetState returns the current settings and devices.
func (g *GUI) GetState() State {
	cfg := g.svc.Config()
	st := State{
		Config:       cfg,
		Problems:     cfg.Problems(),
		Syncing:      g.svc.Syncing(),
		ConfigPath:   g.svc.ConfigPath(),
		Version:      version,
		StartupError: g.startupErr,
	}
	vols, connected, err := g.svc.Devices()
	if err == nil {
		st.Volumes, st.Connected = vols, connected
	}
	if st.Volumes == nil {
		st.Volumes = []device.Volume{}
	}
	if st.Problems == nil {
		st.Problems = []string{}
	}
	return st
}

func (g *GUI) pushState() {
	if g.ctx != nil {
		st := g.GetState()
		g.mu.Lock()
		g.lastSig = stateSignature(st)
		g.mu.Unlock()
		runtime.EventsEmit(g.ctx, evState, st)
	}
}

// SaveSettings stores new settings.
func (g *GUI) SaveSettings(cfg config.Config) (State, error) {
	if err := g.svc.SaveConfig(cfg); err != nil {
		return State{}, err
	}
	g.startupErr = ""
	st := g.GetState()
	g.pushState()
	return st, nil
}

// ChooseFolder opens a folder picker. Returns "" if cancelled.
func (g *GUI) ChooseFolder(current string) (string, error) {
	return runtime.OpenDirectoryDialog(g.ctx, runtime.OpenDialogOptions{
		Title:            "Choose the folder Pinchflat saves the playlist to",
		DefaultDirectory: current,
	})
}

// TestPinchflat connects to Pinchflat and lists its sources.
func (g *GUI) TestPinchflat(url, user, pass string) ([]source.PinchflatSource, error) {
	ctx, cancel := context.WithTimeout(g.ctx, 30*time.Second)
	defer cancel()
	srcs, err := g.svc.TestPinchflat(ctx, url, user, pass)
	return srcs, uiError(err)
}

// SetupDevice marks the drive at root as the HiBy.
func (g *GUI) SetupDevice(root, name string) (State, error) {
	if _, err := g.svc.SetupDevice(root, name); err != nil {
		return State{}, err
	}
	g.pushState()
	return g.GetState(), nil
}

// Preview works out what a sync would do.
func (g *GUI) Preview() (*app.PlanView, error) {
	ctx, cancel := context.WithTimeout(g.ctx, 2*time.Minute)
	defer cancel()
	pv, err := g.svc.Preview(ctx)
	return pv, uiError(err)
}

// StartSync runs the previewed sync in the background. Progress and the
// result arrive as events.
func (g *GUI) StartSync(applyRemovals bool) error {
	if g.svc.Syncing() {
		return errors.New("a sync is already running")
	}
	started := make(chan struct{})
	go func() {
		var once sync.Once
		markStarted := func() { once.Do(func() { close(started) }) }
		defer markStarted()

		res, err := g.svc.Sync(g.ctx, applyRemovals, func(p syncer.Progress) {
			markStarted()
			runtime.EventsEmit(g.ctx, evProgress, p)
		})
		done := SyncDone{Result: res}
		if err != nil {
			done.Error, done.Detail = splitError(err)
		}
		runtime.EventsEmit(g.ctx, evDone, done)
		g.pushState()
	}()
	<-started
	return nil
}

// CancelSync stops a running sync after the current song.
func (g *GUI) CancelSync() { g.svc.Cancel() }

func showWindow(g *GUI) {
	runtime.WindowUnminimise(g.ctx)
	runtime.WindowShow(g.ctx)
}
