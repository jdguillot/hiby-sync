package syncer

import (
	"fmt"
	"path"
	"strings"
	"unicode/utf8"
)

// maxComponentBytes keeps each path component comfortably inside FAT/exFAT's
// 255 UTF-16 unit limit and Windows' 260-char MAX_PATH for typical roots.
const maxComponentBytes = 150

var reservedWindowsNames = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true,
	"COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true,
	"LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

// SanitizeComponent makes a single file or folder name safe for FAT32,
// exFAT and NTFS (the file systems a HiBy SD card can use).
func SanitizeComponent(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r == utf8.RuneError:
			b.WriteRune('_')
		case r < 0x20 || r == 0x7f:
			// control characters: drop
		case strings.ContainsRune(`<>:"/\|?*`, r):
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}
	s := strings.TrimSpace(b.String())
	// Windows strips trailing dots and spaces, which would make the name we
	// write differ from the name we later look for.
	s = strings.TrimRight(s, ". ")
	if s == "" {
		s = "_"
	}

	ext := path.Ext(s)
	if len(ext) > 16 || ext == s {
		ext = ""
	}
	stem := strings.TrimSuffix(s, ext)
	if reservedWindowsNames[strings.ToUpper(stem)] {
		stem = "_" + stem
	}
	if len(stem)+len(ext) > maxComponentBytes {
		stem = truncateUTF8(stem, maxComponentBytes-len(ext))
		stem = strings.TrimRight(stem, ". ")
		if stem == "" {
			stem = "_"
		}
	}
	return stem + ext
}

// SanitizeRelPath sanitises every component of a slash-separated relative
// path. "." and ".." components are dropped so the result can never escape
// the managed folder.
func SanitizeRelPath(rel string) string {
	rel = strings.ReplaceAll(rel, `\`, "/")
	var parts []string
	for _, p := range strings.Split(rel, "/") {
		if p == "" || p == "." || p == ".." {
			continue
		}
		parts = append(parts, SanitizeComponent(p))
	}
	if len(parts) == 0 {
		return "_"
	}
	return strings.Join(parts, "/")
}

// withSuffix returns rel with " (n)" inserted before the extension.
func withSuffix(rel string, n int) string {
	if n <= 1 {
		return rel
	}
	ext := path.Ext(rel)
	if strings.Contains(ext, "/") {
		ext = ""
	}
	return fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(rel, ext), n, ext)
}

func truncateUTF8(s string, max int) string {
	if len(s) <= max {
		return s
	}
	for max > 0 && !utf8.RuneStart(s[max]) {
		max--
	}
	return s[:max]
}

// foldPath is the comparison key for paths on case-insensitive file systems.
func foldPath(p string) string { return strings.ToLower(p) }
