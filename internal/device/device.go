// Package device finds removable volumes (the HiBy's SD card in USB mass
// storage mode) and remembers which one belongs to us via a marker file.
package device

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// MarkerFile is written to the root of a device during setup so it can be
// recognised again whatever drive letter or mount point it gets.
const MarkerFile = ".hiby-sync-device.json"

// Marker identifies a device set up for syncing.
type Marker struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

// Volume is a mounted volume that could be the HiBy.
type Volume struct {
	Root       string  `json:"root"`  // mount point, or "E:\" on Windows
	Label      string  `json:"label"` // volume label, if known
	FSType     string  `json:"fsType"`
	Removable  bool    `json:"removable"`
	TotalBytes uint64  `json:"totalBytes"`
	FreeBytes  uint64  `json:"freeBytes"`
	LooksHiBy  bool    `json:"looksHiBy"` // has a playlist_data folder
	Marker     *Marker `json:"marker,omitempty"`
}

// DisplayName is a friendly name for the UI.
func (v Volume) DisplayName() string {
	if v.Marker != nil && v.Marker.Name != "" {
		return v.Marker.Name
	}
	if v.Label != "" {
		return fmt.Sprintf("%s (%s)", v.Label, v.Root)
	}
	return v.Root
}

// List returns candidate volumes, sorted with set-up devices first.
func List() ([]Volume, error) {
	vols, err := platformVolumes()
	if err != nil {
		return nil, err
	}
	for i := range vols {
		annotate(&vols[i])
	}
	sort.SliceStable(vols, func(i, j int) bool {
		a, b := vols[i], vols[j]
		if (a.Marker != nil) != (b.Marker != nil) {
			return a.Marker != nil
		}
		if a.LooksHiBy != b.LooksHiBy {
			return a.LooksHiBy
		}
		return a.Root < b.Root
	})
	return vols, nil
}

// Find returns the connected volume whose marker has the given ID.
func Find(vols []Volume, id string) (Volume, bool) {
	if id == "" {
		return Volume{}, false
	}
	for _, v := range vols {
		if v.Marker != nil && v.Marker.ID == id {
			return v, true
		}
	}
	return Volume{}, false
}

func annotate(v *Volume) {
	if fi, err := os.Stat(filepath.Join(v.Root, "playlist_data")); err == nil && fi.IsDir() {
		v.LooksHiBy = true
	}
	if m, err := ReadMarker(v.Root); err == nil {
		v.Marker = m
	}
	if v.TotalBytes == 0 {
		if total, free, err := usage(v.Root); err == nil {
			v.TotalBytes, v.FreeBytes = total, free
		}
	}
}

// ReadMarker reads the marker at the root of a volume. It returns an error
// wrapping fs.ErrNotExist when the volume has not been set up.
func ReadMarker(root string) (*Marker, error) {
	data, err := os.ReadFile(filepath.Join(root, MarkerFile))
	if err != nil {
		return nil, err
	}
	var m Marker
	if err := json.Unmarshal(data, &m); err != nil || m.ID == "" {
		return nil, fmt.Errorf("invalid device marker on %s: %w", root, fs.ErrNotExist)
	}
	return &m, nil
}

// WriteMarker sets a volume up for syncing. An existing marker keeps its ID
// (so re-running setup on the same device does not orphan the config) but
// gets the new name.
func WriteMarker(root, name string) (*Marker, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "My HiBy"
	}
	m, err := ReadMarker(root)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		m = &Marker{ID: newID(), CreatedAt: time.Now().UTC()}
	}
	m.Name = name
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(root, MarkerFile), data, 0o644); err != nil {
		return nil, fmt.Errorf("cannot write to %s (is it read-only?): %w", root, err)
	}
	return m, nil
}

// FreeSpace reports free bytes available at path.
func FreeSpace(path string) (uint64, error) {
	_, free, err := usage(path)
	return free, err
}

func newID() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("dev-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}
