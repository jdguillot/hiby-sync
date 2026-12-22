package syncer

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// ManifestName is the file, inside the managed music folder, that records
// which files hiby-sync put there. Only files listed in it are ever deleted.
const ManifestName = ".hiby-sync-manifest.json"

const manifestVersion = 1

// Manifest records the files hiby-sync manages on a device.
type Manifest struct {
	Version   int              `json:"version"`
	Source    string           `json:"source,omitempty"`
	UpdatedAt time.Time        `json:"updated_at"`
	Entries   map[string]Entry `json:"entries"` // keyed by source.Track.Key
}

// Entry is one managed file.
type Entry struct {
	Path          string    `json:"path"` // relative to the music folder, '/'-separated
	Title         string    `json:"title"`
	Size          int64     `json:"size"`        // bytes on the device
	SourceSize    int64     `json:"source_size"` // -1 if the source did not know
	SourceModTime time.Time `json:"source_mod_time"`
	AddedAt       time.Time `json:"added_at"`
}

// NewManifest returns an empty manifest.
func NewManifest() *Manifest {
	return &Manifest{Version: manifestVersion, Entries: map[string]Entry{}}
}

// LoadManifest reads the manifest from musicDir. A missing manifest yields
// an empty one; a corrupt one is an error (we must not guess what we own).
func LoadManifest(musicDir string) (*Manifest, error) {
	data, err := os.ReadFile(filepath.Join(musicDir, ManifestName))
	if errors.Is(err, fs.ErrNotExist) {
		return NewManifest(), nil
	}
	if err != nil {
		return nil, err
	}
	m := NewManifest()
	if err := json.Unmarshal(data, m); err != nil {
		return nil, fmt.Errorf("sync manifest %s is damaged: %w", filepath.Join(musicDir, ManifestName), err)
	}
	if m.Version > manifestVersion {
		return nil, fmt.Errorf("sync manifest was written by a newer hiby-sync (version %d)", m.Version)
	}
	if m.Entries == nil {
		m.Entries = map[string]Entry{}
	}
	return m, nil
}

// Save writes the manifest atomically.
func (m *Manifest) Save(musicDir string) error {
	m.Version = manifestVersion
	m.UpdatedAt = time.Now().UTC()
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(musicDir, ManifestName), data)
}

func (m *Manifest) clone() *Manifest {
	c := &Manifest{Version: m.Version, Source: m.Source, UpdatedAt: m.UpdatedAt, Entries: make(map[string]Entry, len(m.Entries))}
	for k, v := range m.Entries {
		c.Entries[k] = v
	}
	return c
}

// writeFileAtomic writes data to a temp file next to name, syncs it and
// renames it into place.
func writeFileAtomic(name string, data []byte) error {
	dir := filepath.Dir(name)
	f, err := os.CreateTemp(dir, ".tmp-hiby-sync-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp) // no-op after a successful rename
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, name)
}
