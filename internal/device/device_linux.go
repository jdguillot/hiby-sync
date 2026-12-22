//go:build linux

package device

import (
	"os"
	"path/filepath"
	"strings"
)

func platformVolumes() ([]Volume, error) {
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return nil, err
	}
	defer f.Close()

	labels := diskLabels()
	seen := map[string]bool{}
	var vols []Volume
	for _, m := range parseMountinfo(f) {
		if !removableFSTypes[m.FSType] || seen[m.MountPoint] {
			continue
		}
		removable := isRemovableBlock(m.Source)
		if !removable && !isUserMountPoint(m.MountPoint) {
			continue
		}
		if strings.HasPrefix(m.MountPoint, "/boot") || m.MountPoint == "/efi" {
			continue
		}
		seen[m.MountPoint] = true
		label := labels[m.Source]
		if label == "" {
			label = filepath.Base(m.MountPoint)
		}
		vols = append(vols, Volume{Root: m.MountPoint, Label: label, FSType: m.FSType, Removable: removable})
	}
	return vols, nil
}

// isRemovableBlock reports whether /dev/sdXN sits on a removable or USB disk.
func isRemovableBlock(dev string) bool {
	if !strings.HasPrefix(dev, "/dev/") {
		return false
	}
	sys, err := filepath.EvalSymlinks(filepath.Join("/sys/class/block", filepath.Base(dev)))
	if err != nil {
		return false
	}
	if strings.Contains(sys, "/usb") {
		return true
	}
	disk := sys
	if _, err := os.Stat(filepath.Join(sys, "partition")); err == nil {
		disk = filepath.Dir(sys)
	}
	b, err := os.ReadFile(filepath.Join(disk, "removable"))
	return err == nil && strings.TrimSpace(string(b)) == "1"
}

// diskLabels maps /dev/sdXN to its file system label.
func diskLabels() map[string]string {
	out := map[string]string{}
	const dir = "/dev/disk/by-label"
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		target, err := filepath.EvalSymlinks(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		out[target] = udevUnescape(e.Name())
	}
	return out
}
