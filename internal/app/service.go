// Package app ties config, sources, devices and the syncer together. Both
// the GUI and the CLI drive it.
package app

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"hiby-sync/internal/config"
	"hiby-sync/internal/device"
	"hiby-sync/internal/source"
	"hiby-sync/internal/syncer"
)

// planMaxAge is how long a preview stays valid for StartSync. After that
// the songs to remove may no longer match what was shown.
const planMaxAge = 15 * time.Minute

// Service is safe for concurrent use.
type Service struct {
	mu      sync.Mutex
	cfgPath string
	cfg     config.Config

	plan       *syncer.Plan
	planSource source.Source
	planAt     time.Time

	syncing bool
	cancel  context.CancelFunc

	// listVolumes is device.List, replaceable in tests.
	listVolumes func() ([]device.Volume, error)
}

// New loads the config at cfgPath ("" = default location). A damaged
// config is reported but the service still starts with defaults.
func New(cfgPath string) (*Service, error) {
	if cfgPath == "" {
		p, err := config.Path()
		if err != nil {
			return nil, err
		}
		cfgPath = p
	}
	cfg, err := config.Load(cfgPath)
	return &Service{cfgPath: cfgPath, cfg: cfg, listVolumes: device.List}, err
}

// ConfigPath is where settings are stored.
func (s *Service) ConfigPath() string { return s.cfgPath }

// Config returns a copy of the current settings.
func (s *Service) Config() config.Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// SaveConfig replaces and persists the settings. The device binding is kept
// unless the new config sets one.
func (s *Service) SaveConfig(cfg config.Config) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.syncing {
		return errors.New("wait for the sync to finish before changing settings")
	}
	if cfg.DeviceID == "" {
		cfg.DeviceID, cfg.DeviceName = s.cfg.DeviceID, s.cfg.DeviceName
	}
	if err := config.Save(s.cfgPath, cfg); err != nil {
		return err
	}
	loaded, err := config.Load(s.cfgPath)
	if err != nil {
		return err
	}
	s.cfg = loaded
	s.plan = nil
	return nil
}

// Devices returns candidate volumes and, if connected, the configured HiBy.
func (s *Service) Devices() (all []device.Volume, connected *device.Volume, err error) {
	all, err = s.listVolumes()
	if err != nil {
		return nil, nil, err
	}
	if v, ok := device.Find(all, s.Config().DeviceID); ok {
		connected = &v
	}
	return all, connected, nil
}

// SetupDevice marks the volume at root as the HiBy to sync to.
func (s *Service) SetupDevice(root, name string) (*device.Marker, error) {
	m, err := device.WriteMarker(root, name)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg := s.cfg
	cfg.DeviceID, cfg.DeviceName = m.ID, m.Name
	if err := config.Save(s.cfgPath, cfg); err != nil {
		return nil, err
	}
	s.cfg = cfg
	s.plan = nil
	return m, nil
}

// TestPinchflat checks the server and returns its sources.
func (s *Service) TestPinchflat(ctx context.Context, url, user, pass string) ([]source.PinchflatSource, error) {
	return source.NewPinchflat(url, user, pass, 0).ListSources(ctx)
}

// SongView is a song as shown in the UI.
type SongView struct {
	Title  string `json:"title"`
	Path   string `json:"path"`
	Size   string `json:"size"`
	Reason string `json:"reason,omitempty"`
}

// PlanView is a preview of a sync, ready for display.
type PlanView struct {
	DeviceName      string     `json:"deviceName"`
	DeviceRoot      string     `json:"deviceRoot"`
	MusicDir        string     `json:"musicDir"`
	Source          string     `json:"source"`
	Add             []SongView `json:"add"`
	Update          []SongView `json:"update"`
	Remove          []SongView `json:"remove"`
	KeepCount       int        `json:"keepCount"`
	RemovalsBlocked bool       `json:"removalsBlocked"`
	BlockedReason   string     `json:"blockedReason,omitempty"`
	Warnings        []string   `json:"warnings,omitempty"`
	CopySize        string     `json:"copySize"`
	FreeSpace       string     `json:"freeSpace"`
	EnoughSpace     bool       `json:"enoughSpace"`
	HasChanges      bool       `json:"hasChanges"`
}

// Preview lists the source, compares it with the connected HiBy and keeps
// the plan for Sync.
func (s *Service) Preview(ctx context.Context) (*PlanView, error) {
	cfg := s.Config()
	if probs := cfg.Problems(); len(probs) > 0 {
		return nil, fmt.Errorf("setup isn't finished: %s", probs[0])
	}
	_, dev, err := s.Devices()
	if err != nil {
		return nil, err
	}
	if dev == nil {
		return nil, &FriendlyError{Msg: fmt.Sprintf("%s isn't plugged in. Connect it and pick USB storage on its screen.", nonEmpty(cfg.DeviceName, "The HiBy"))}
	}

	src := cfg.BuildSource()
	tracks, truncated, err := src.List(ctx)
	if err != nil {
		return nil, friendlySourceError(err)
	}
	plan, err := syncer.BuildPlan(dev.Root, cfg.MusicFolder, src, tracks, truncated)
	if err != nil {
		return nil, &FriendlyError{"Couldn't read the HiBy.", err}
	}

	s.mu.Lock()
	s.plan, s.planSource, s.planAt = plan, src, time.Now()
	s.mu.Unlock()

	free, _ := device.FreeSpace(dev.Root)
	v := &PlanView{
		DeviceName:      dev.DisplayName(),
		DeviceRoot:      dev.Root,
		MusicDir:        plan.MusicDir,
		Source:          plan.Source,
		Add:             songViews(plan.Add),
		Update:          songViews(plan.Update),
		Remove:          songViews(plan.Remove),
		KeepCount:       len(plan.Keep),
		RemovalsBlocked: plan.RemovalsBlocked,
		BlockedReason:   plan.BlockedReason,
		Warnings:        plan.Warnings,
		CopySize:        syncer.HumanBytes(plan.BytesToCopy),
		FreeSpace:       syncer.HumanBytes(int64(free)),
		EnoughSpace:     free == 0 || uint64(plan.BytesToCopy) < free,
		HasChanges:      plan.HasChanges(),
	}
	if plan.UnknownSizes > 0 {
		v.CopySize += fmt.Sprintf(" + %d songs of unknown size", plan.UnknownSizes)
	}
	return v, nil
}

// Sync executes the plan from the last Preview. applyRemovals controls
// whether songs that left the source are deleted.
func (s *Service) Sync(ctx context.Context, applyRemovals bool, progress func(syncer.Progress)) (*syncer.Result, error) {
	s.mu.Lock()
	if s.syncing {
		s.mu.Unlock()
		return nil, errors.New("a sync is already running")
	}
	plan, src := s.plan, s.planSource
	if plan == nil || time.Since(s.planAt) > planMaxAge {
		s.mu.Unlock()
		return nil, errors.New("please check for changes again before syncing")
	}
	ctx, cancel := context.WithCancel(ctx)
	s.syncing, s.cancel, s.plan = true, cancel, nil
	cfg := s.cfg
	s.mu.Unlock()

	defer func() {
		cancel()
		s.mu.Lock()
		s.syncing, s.cancel = false, nil
		s.mu.Unlock()
	}()

	// The device must still be the one the plan was made for.
	if _, dev, err := s.Devices(); err != nil || dev == nil || dev.Root != plan.DeviceRoot {
		return nil, &FriendlyError{Msg: "The HiBy was unplugged. Plug it back in and try again."}
	}

	res, err := syncer.Execute(ctx, plan, src, syncer.Options{
		ApplyRemovals: applyRemovals,
		Playlist:      cfg.PlaylistOptions(),
		FreeSpace:     device.FreeSpace,
		Progress:      progress,
	})
	if err != nil {
		return res, friendlySyncError(err)
	}
	return res, nil
}

// Cancel stops a running sync.
func (s *Service) Cancel() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		s.cancel()
	}
}

// Syncing reports whether a sync is running.
func (s *Service) Syncing() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.syncing
}

func songViews(items []syncer.Item) []SongView {
	out := make([]SongView, 0, len(items))
	for _, it := range items {
		size := ""
		if it.Size >= 0 {
			size = syncer.HumanBytes(it.Size)
		}
		out = append(out, SongView{Title: it.Title, Path: it.Path, Size: size, Reason: it.Reason})
	}
	return out
}

// FriendlyError pairs a plain-language message (shown to the user) with
// the technical cause (shown small, for whoever has to fix it).
type FriendlyError struct {
	Msg string
	Err error
}

func (e *FriendlyError) Error() string {
	if e.Err == nil {
		return e.Msg
	}
	return e.Msg + " (" + e.Err.Error() + ")"
}

func (e *FriendlyError) Unwrap() error { return e.Err }

// Detail returns the technical cause, or "".
func (e *FriendlyError) Detail() string {
	if e.Err == nil {
		return ""
	}
	return e.Err.Error()
}

func friendlySourceError(err error) error {
	var he *source.HTTPError
	switch {
	case errors.As(err, &he) && he.Status == 401:
		return &FriendlyError{"Pinchflat didn't accept the username or password. A grown-up needs to check the settings.", err}
	case errors.Is(err, source.ErrSourceUnavailable):
		return &FriendlyError{"Can't reach the music library. Is the computer connected to the home network?", err}
	}
	return &FriendlyError{"Couldn't read the playlist.", err}
}

func friendlySyncError(err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return &FriendlyError{Msg: "Sync stopped. The songs copied so far are saved."}
	case errors.Is(err, syncer.ErrNotEnoughSpace):
		return &FriendlyError{"The HiBy is full. Take some songs out of the playlist and try again.", err}
	}
	return &FriendlyError{"Couldn't copy to the HiBy. Was it unplugged? Plug it back in and try again.", err}
}

func nonEmpty(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
