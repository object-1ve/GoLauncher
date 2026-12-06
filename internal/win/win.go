//go:build windows

package win

import (
	"fmt"
	"os"
	"sync"

	"github.com/egoist/mygo"
	"golang.org/x/sys/windows"
)

const (
	// iconCacheLimit is the number of keys kept; when it is reached the
	// oldest quarter plus one is dropped, so one eviction leaves real headroom.
	iconCacheLimit = 512

	fileAttributeReparsePoint = 0x400
)

type iconCache struct {
	mu      sync.Mutex
	entries map[string]string
	order   []string
}

var icons = iconCache{entries: make(map[string]string)}

// get returns a cached icon. The lock is never held across
// mygo.Shell.FileIcon, which hops to the main thread and waits for it.
func (c *iconCache) get(key string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.entries[key]
	return v, ok
}

func (c *iconCache) put(key, icon string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= iconCacheLimit {
		drop := iconCacheLimit/4 + 1
		for i := 0; i < drop && len(c.order) > 0; i++ {
			delete(c.entries, c.order[0])
			c.order = c.order[1:]
		}
	}
	if _, dup := c.entries[key]; !dup {
		c.order = append(c.order, key)
	}
	c.entries[key] = icon
}

// FileIcon returns "data:image/png;base64,<png>" for path at size pixels,
// through a process-wide cache keyed by SharedIconKey. Size is clamped to
// 16..256. Only successes are cached: a failure is usually a path that is
// briefly unavailable, and caching it would blank the icon of a whole class
// of files for good.
func FileIcon(path string, size int) (string, error) {
	size = clampIconSize(size)
	key := SharedIconKey(path, size)
	if cached, ok := icons.get(key); ok {
		return cached, nil
	}
	png, err := mygo.Shell.FileIcon(path, size)
	if err != nil {
		return "", err
	}
	icon := encodeIcon(png)
	icons.put(key, icon)
	return icon, nil
}

// Trash moves path to the recycle bin.
func Trash(path string) error {
	return mygo.Shell.TrashItem(path)
}

// Drives returns the existing drive roots, e.g. ["C:\\", "D:\\"].
func Drives() []string {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}
	out := make([]string, 0, 26)
	for i := range 26 {
		if mask&(1<<uint(i)) != 0 {
			out = append(out, driveRoot(byte('A'+i)))
		}
	}
	return out
}

// IsReparsePoint reports a symlink or Windows reparse point. os.Lstat only
// sets ModeSymlink for a subset of reparse tags, so read the attribute bit.
func IsReparsePoint(path string) bool {
	if fi, err := os.Lstat(path); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return true
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	attrs, err := windows.GetFileAttributes(p)
	if err != nil {
		return false
	}
	return attrs&fileAttributeReparsePoint != 0
}

// driveDisplayName and driveRoot format one drive letter the way the old app
// labelled the "This PC" listing.
func driveDisplayName(letter byte) string {
	return fmt.Sprintf("本地磁盘 (%s:)", string(letter))
}

func driveRoot(letter byte) string {
	return string(letter) + `:\`
}
