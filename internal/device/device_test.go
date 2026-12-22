package device

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sampleMountinfo = `22 1 259:2 / / rw,relatime shared:1 - ext4 /dev/nvme0n1p2 rw
25 22 259:1 / /boot rw,relatime shared:2 - vfat /dev/nvme0n1p1 rw,fmask=0022
90 22 8:17 / /run/media/sam/HIBY\040R1 rw,nosuid,nodev,relatime shared:50 - exfat /dev/sdb1 rw,uid=1000
91 22 8:33 / /media/usb rw shared:51 - vfat /dev/sdc1 rw
92 22 0:50 / /mnt/nas rw shared:52 - cifs //server/media rw
93 22 8:49 / /home/u/odd rw shared:53 - ntfs3 /dev/sdd1 rw
malformed line
`

func TestParseMountinfo(t *testing.T) {
	ms := parseMountinfo(strings.NewReader(sampleMountinfo))
	if len(ms) != 6 {
		t.Fatalf("got %d entries: %+v", len(ms), ms)
	}
	hiby := ms[2]
	if hiby.MountPoint != "/run/media/sam/HIBY R1" || hiby.FSType != "exfat" || hiby.Source != "/dev/sdb1" {
		t.Errorf("hiby = %+v", hiby)
	}

	var candidates []string
	for _, m := range ms {
		if removableFSTypes[m.FSType] && isUserMountPoint(m.MountPoint) {
			candidates = append(candidates, m.MountPoint)
		}
	}
	// /boot (EFI), the NAS share and ext4 root are excluded; /home/u/odd
	// is only included when its block device is removable.
	if strings.Join(candidates, "|") != "/run/media/sam/HIBY R1|/media/usb" {
		t.Errorf("candidates = %v", candidates)
	}
}

func TestUnescape(t *testing.T) {
	if got := unescapeMount(`/a\040b\134c\`); got != `/a b\c\` {
		t.Errorf("unescapeMount = %q", got)
	}
	if got := udevUnescape(`MY\x20CARD\x2`); got != `MY CARD\x2` {
		t.Errorf("udevUnescape = %q", got)
	}
}

func TestMarkerRoundTrip(t *testing.T) {
	root := t.TempDir()
	if _, err := ReadMarker(root); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("err = %v", err)
	}
	m1, err := WriteMarker(root, "Sam's HiBy")
	if err != nil {
		t.Fatal(err)
	}
	m2, err := WriteMarker(root, "Renamed")
	if err != nil {
		t.Fatal(err)
	}
	if m1.ID == "" || m1.ID != m2.ID || m2.Name != "Renamed" {
		t.Fatalf("m1=%+v m2=%+v", m1, m2)
	}
	os.WriteFile(filepath.Join(root, MarkerFile), []byte("garbage"), 0o644)
	if _, err := ReadMarker(root); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("corrupt marker err = %v", err)
	}
}

func TestAnnotateAndFind(t *testing.T) {
	plain, hiby, mine := t.TempDir(), t.TempDir(), t.TempDir()
	os.Mkdir(filepath.Join(hiby, "playlist_data"), 0o755)
	m, _ := WriteMarker(mine, "Sam")

	vols := []Volume{{Root: plain}, {Root: hiby}, {Root: mine}}
	for i := range vols {
		annotate(&vols[i])
	}
	if vols[0].LooksHiBy || !vols[1].LooksHiBy || vols[2].Marker == nil {
		t.Fatalf("vols = %+v", vols)
	}
	if vols[0].TotalBytes == 0 {
		t.Error("usage not filled in")
	}
	v, ok := Find(vols, m.ID)
	if !ok || v.Root != mine || v.DisplayName() != "Sam" {
		t.Fatalf("Find = %+v %v", v, ok)
	}
	if _, ok := Find(vols, ""); ok {
		t.Error("empty id must not match")
	}
}

func TestListDoesNotFail(t *testing.T) {
	if _, err := List(); err != nil {
		t.Fatal(err)
	}
}
