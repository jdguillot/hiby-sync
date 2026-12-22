// Package config loads and saves hiby-sync's settings.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"hiby-sync/internal/source"
	"hiby-sync/internal/syncer"
)

// Source types.
const (
	SourceFolder    = "folder"
	SourcePinchflat = "pinchflat"
)

// Config is everything the app remembers. It is stored as JSON in the
// user's config directory (see Path). The Pinchflat password is stored in
// plain text, so the file is written with 0600 permissions.
type Config struct {
	SourceType string `json:"source_type"`

	// Folder source: a local path, mounted SMB/NFS share, Syncthing folder...
	FolderPath string   `json:"folder_path"`
	Extensions []string `json:"extensions,omitempty"` // empty = default audio types

	// Pinchflat source.
	PinchflatURL        string `json:"pinchflat_url"`
	PinchflatUsername   string `json:"pinchflat_username"`
	PinchflatPassword   string `json:"pinchflat_password"`
	PinchflatSourceID   int    `json:"pinchflat_source_id"`
	PinchflatSourceName string `json:"pinchflat_source_name"`

	// Device: which HiBy (by marker ID) and where on it the music goes.
	DeviceID    string `json:"device_id"`
	DeviceName  string `json:"device_name"`
	MusicFolder string `json:"music_folder"`

	// Playlist written to playlist_data/ on the device.
	PlaylistEnabled   bool   `json:"playlist_enabled"`
	PlaylistName      string `json:"playlist_name"`
	PlaylistPathStyle string `json:"playlist_path_style"`
	PlaylistOrder     string `json:"playlist_order"`
}

// Default returns a config with sensible defaults.
func Default() Config {
	return Config{
		SourceType:        SourceFolder,
		MusicFolder:       "YouTube Music",
		PlaylistEnabled:   true,
		PlaylistName:      "YouTube Music",
		PlaylistPathStyle: syncer.PathRelative,
		PlaylistOrder:     syncer.OrderNewestFirst,
	}
}

// Path returns the config file location. HIBY_SYNC_CONFIG overrides it.
func Path() (string, error) {
	if p := os.Getenv("HIBY_SYNC_CONFIG"); p != "" {
		return p, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "hiby-sync", "config.json"), nil
}

// Load reads the config at path; a missing file yields Default().
func Load(path string) (Config, error) {
	cfg := Default()
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Default(), fmt.Errorf("settings file %s is damaged: %w", path, err)
	}
	cfg.fillDefaults()
	return cfg, nil
}

// Save writes the config atomically with owner-only permissions.
func Save(path string, cfg Config) error {
	cfg.fillDefaults()
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil && !isWindows() {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func (c *Config) fillDefaults() {
	d := Default()
	c.FolderPath = strings.TrimSpace(c.FolderPath)
	c.PinchflatURL = strings.TrimRight(strings.TrimSpace(c.PinchflatURL), "/")
	if c.SourceType != SourcePinchflat {
		c.SourceType = SourceFolder
	}
	if strings.TrimSpace(c.MusicFolder) == "" {
		c.MusicFolder = d.MusicFolder
	}
	c.MusicFolder = syncer.SanitizeRelPath(c.MusicFolder)
	if strings.TrimSpace(c.PlaylistName) == "" {
		c.PlaylistName = d.PlaylistName
	}
	if c.PlaylistPathStyle != syncer.PathRoot {
		c.PlaylistPathStyle = syncer.PathRelative
	}
	switch c.PlaylistOrder {
	case syncer.OrderOldestFirst, syncer.OrderTitle, syncer.OrderNewestFirst:
	default:
		c.PlaylistOrder = d.PlaylistOrder
	}
}

// Problems lists what still needs setting up, in plain language. An empty
// result means the app is ready to sync.
func (c Config) Problems() []string {
	var out []string
	switch c.SourceType {
	case SourcePinchflat:
		if u, err := url.Parse(c.PinchflatURL); c.PinchflatURL == "" || err != nil || u.Host == "" {
			out = append(out, "Enter the Pinchflat server address (for example http://nas:8945).")
		}
		if c.PinchflatSourceID <= 0 {
			out = append(out, "Pick which Pinchflat playlist to sync.")
		}
	default:
		if c.FolderPath == "" {
			out = append(out, "Choose the music folder to sync from.")
		}
	}
	if c.DeviceID == "" {
		out = append(out, "Plug in the HiBy and set it up.")
	}
	return out
}

// BuildSource creates the configured source.
func (c Config) BuildSource() source.Source {
	if c.SourceType == SourcePinchflat {
		return source.NewPinchflat(c.PinchflatURL, c.PinchflatUsername, c.PinchflatPassword, c.PinchflatSourceID)
	}
	return source.NewFolder(c.FolderPath, c.Extensions)
}

// PlaylistOptions returns the syncer playlist settings (Name empty when
// disabled).
func (c Config) PlaylistOptions() syncer.PlaylistOptions {
	if !c.PlaylistEnabled {
		return syncer.PlaylistOptions{}
	}
	return syncer.PlaylistOptions{Name: c.PlaylistName, PathStyle: c.PlaylistPathStyle, Order: c.PlaylistOrder}
}

func isWindows() bool { return runtime.GOOS == "windows" }
