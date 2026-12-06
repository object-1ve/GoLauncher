package win

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// perFileIconExts carry an icon embedded in the file itself, so their icon
// must be keyed by full path; every other extension shares one system icon.
var perFileIconExts = map[string]bool{
	"exe": true, "lnk": true, "ico": true, "url": true, "msi": true,
	"scr": true, "cpl": true, "com": true, "pif": true, "bat": true,
	"cmd": true, "ps1": true, "vbs": true, "jar": true, "dll": true,
	"ocx": true,
}

const (
	iconSizeMin = 16
	iconSizeMax = 256
)

// clampIconSize keeps a caller from asking for an absurd bitmap.
func clampIconSize(size int) int {
	if size < iconSizeMin {
		return iconSizeMin
	}
	if size > iconSizeMax {
		return iconSizeMax
	}
	return size
}

// SharedIconKey is the cache key the UI also uses to pre-fill siblings:
// "dir:<size>" for directories; "file:<size>:<lower-cased full path>" for
// exe lnk ico url msi scr cpl com pif bat cmd ps1 vbs jar dll ocx;
// otherwise "ext:<size>:<lower-cased extension>".
func SharedIconKey(path string, size int) string {
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		return fmt.Sprintf("dir:%d", size)
	}
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
	if perFileIconExts[ext] {
		return fmt.Sprintf("file:%d:%s", size, strings.ToLower(path))
	}
	return fmt.Sprintf("ext:%d:%s", size, ext)
}

// SharedKeyIsGeneric reports whether key is a "dir:" or "ext:" key.
func SharedKeyIsGeneric(key string) bool {
	return strings.HasPrefix(key, "dir:") || strings.HasPrefix(key, "ext:")
}

// encodeIcon renders PNG bytes as the data URL the UI stores in
// model.FileInfo.Icon.
func encodeIcon(png []byte) string {
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
}
