//go:build windows

package win

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/object-1ve/GoLauncher/internal/fsx"
	"github.com/object-1ve/GoLauncher/internal/model"
)

// startMenuPrograms is the all-users Start Menu; the per-user one is
// deliberately not scanned.
const startMenuPrograms = `C:\ProgramData\Microsoft\Windows\Start Menu\Programs`

const startMenuIconSize = 128

// ScanStartMenuPrograms walks the all-users Start Menu recursively for .lnk
// files and returns launcher entries.
func ScanStartMenuPrograms() ([]model.FileInfo, error) {
	var results []model.FileInfo
	if _, err := os.Stat(startMenuPrograms); err != nil {
		return results, nil
	}
	seen := make(map[string]bool)
	var walk func(dir string) error
	walk = func(dir string) error {
		entries, err := os.ReadDir(dir)
		if err != nil {
			// An unreadable subfolder must not abort the whole scan.
			return nil
		}
		for _, entry := range entries {
			path := filepath.Join(dir, entry.Name())
			if entry.IsDir() {
				if err := walk(path); err != nil {
					return err
				}
				continue
			}
			if strings.ToLower(filepath.Ext(entry.Name())) != ".lnk" {
				continue
			}
			if entry, ok := startMenuEntry(path, entry.Name(), seen); ok {
				results = append(results, entry)
			}
		}
		return nil
	}
	if err := walk(startMenuPrograms); err != nil {
		return nil, err
	}
	return results, nil
}

// isUninstallPath filters the shortcuts that only remove a program.
func isUninstallPath(path string) bool {
	lower := strings.ToLower(path)
	return strings.Contains(lower, "uninstall") || strings.Contains(lower, "卸载")
}

// startMenuEntry resolves one shortcut into a launcher entry, or reports it
// should be skipped.
func startMenuEntry(path, name string, seen map[string]bool) (model.FileInfo, bool) {
	if isUninstallPath(path) {
		return model.FileInfo{}, false
	}

	target, args, ok := ResolveShortcut(path)
	if !ok || target == "" {
		return model.FileInfo{}, false
	}
	info, err := os.Stat(target)
	if err != nil || !info.Mode().IsRegular() {
		return model.FileInfo{}, false
	}

	// One exe can be started with different arguments for different features,
	// so the dedupe key must include them.
	key := target + "\x00" + args
	if seen[key] {
		return model.FileInfo{}, false
	}
	seen[key] = true

	displayName := name
	if dot := strings.LastIndex(name, "."); dot >= 0 {
		displayName = name[:dot]
	}

	icon, err := FileIcon(target, startMenuIconSize)
	if err != nil {
		icon = "📦"
	}

	category := "start_menu"
	openCount := int64(0)
	isPinned := false
	dirSizeCalculated := true
	isReparsePoint := false
	entry := model.FileInfo{
		ID:                fsx.GenerateID(),
		Name:              name,
		DisplayName:       displayName,
		Path:              target,
		Size:              info.Size(),
		Type:              "exe",
		Icon:              icon,
		Category:          &category,
		OpenCount:         &openCount,
		IsPinned:          &isPinned,
		DirSizeCalculated: &dirSizeCalculated,
		IsReparsePoint:    &isReparsePoint,
		Exists:            true,
	}
	if args != "" {
		a := args
		entry.Args = &a
	}
	return entry, true
}
