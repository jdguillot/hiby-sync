//go:build windows

package device

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func platformVolumes() ([]Volume, error) {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil, err
	}
	sysDrive := strings.ToUpper(filepath.VolumeName(os.Getenv("SystemRoot")))

	var vols []Volume
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) == 0 {
			continue
		}
		letter := string(rune('A' + i))
		root := letter + `:\`
		if letter+":" == sysDrive {
			continue
		}
		rootPtr, _ := windows.UTF16PtrFromString(root)
		typ := windows.GetDriveType(rootPtr)
		if typ != windows.DRIVE_REMOVABLE && typ != windows.DRIVE_FIXED {
			continue // network, CD-ROM, RAM disks
		}

		var label, fsName [windows.MAX_PATH + 1]uint16
		// Fails for empty card-reader slots ("device not ready"): skip those.
		if err := windows.GetVolumeInformation(rootPtr, &label[0], uint32(len(label)), nil, nil, nil, &fsName[0], uint32(len(fsName))); err != nil {
			continue
		}
		v := Volume{
			Root:      root,
			Label:     windows.UTF16ToString(label[:]),
			FSType:    strings.ToLower(windows.UTF16ToString(fsName[:])),
			Removable: typ == windows.DRIVE_REMOVABLE,
		}
		// Fixed disks are only offered if they already look like a HiBy
		// or were set up before; otherwise every internal drive would show.
		if !v.Removable {
			annotate(&v)
			if v.Marker == nil && !v.LooksHiBy {
				continue
			}
		}
		vols = append(vols, v)
	}
	return vols, nil
}

func usage(path string) (total, free uint64, err error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, 0, err
	}
	var freeAvail, totalBytes, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(p, &freeAvail, &totalBytes, &totalFree); err != nil {
		return 0, 0, err
	}
	return totalBytes, freeAvail, nil
}
