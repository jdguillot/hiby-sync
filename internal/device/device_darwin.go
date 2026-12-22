//go:build darwin

package device

import (
	"os"
	"path/filepath"
)

// macOS is not a target, but listing /Volumes keeps the app usable there.
func platformVolumes() ([]Volume, error) {
	entries, err := os.ReadDir("/Volumes")
	if err != nil {
		return nil, err
	}
	var vols []Volume
	for _, e := range entries {
		root := filepath.Join("/Volumes", e.Name())
		if fi, err := os.Lstat(root); err != nil || fi.Mode()&os.ModeSymlink != 0 {
			continue // the boot volume appears as a symlink to /
		}
		vols = append(vols, Volume{Root: root, Label: e.Name(), Removable: true})
	}
	return vols, nil
}
