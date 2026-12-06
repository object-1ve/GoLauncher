package fsx

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/object-1ve/GoLauncher/internal/model"
)

// ListDirectory lists one directory. path "" / "This PC" / "此电脑" lists the
// Windows drives (id "drive-X", name "X:\", displayName "本地磁盘 (X:)", type
// "directory", size 0, DirSizeCalculated false). cached supplies folder_sizes
// entries; a directory hit gets Size=cached and DirSizeCalculated=true, a miss
// gets Size 0 and false. Files get Size=len and DirSizeCalculated=true.
// Icon is always "". Entries whose name starts with '$' are skipped.
// IsReparsePoint is set for symlinks and Windows reparse points.
// CreatedAt/ModifiedAt are millis. Content, Args, Category, OpenCount,
// LastOpened, Notes stay nil; IsPinned is false.
// Sorted directories first, then by lower-cased name (stable).
// IDs come from GenerateID.
func ListDirectory(path string, cached map[string]int64) ([]model.FileInfo, error) {
	if isThisPC(path) {
		return listDrives(), nil
	}

	abs, err := ToAbsPath(path)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("Not a directory: %s", abs)
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return nil, err
	}

	out := make([]model.FileInfo, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, "$") {
			continue
		}
		entryPath := filepath.Join(abs, name)
		// Lstat, so a symlinked directory stays a link instead of being
		// reported as the directory it points at.
		fi, err := os.Lstat(entryPath)
		if err != nil {
			continue
		}
		isDir := fi.IsDir()
		reparse := fi.Mode()&os.ModeSymlink != 0 || isReparsePoint(entryPath, fi)

		typ := "directory"
		if !isDir {
			typ = extension(name)
		}

		size := fi.Size()
		calculated := true
		if isDir {
			if s, ok := cached[entryPath]; ok {
				size = s
			} else {
				size, calculated = 0, false
			}
		}

		out = append(out, model.FileInfo{
			ID:                GenerateID(),
			Name:              name,
			DisplayName:       name,
			Path:              entryPath,
			Size:              size,
			Type:              typ,
			Icon:              "",
			CreatedAt:         createdMillis(entryPath, fi),
			ModifiedAt:        modMillis(fi.ModTime()),
			IsPinned:          new(false),
			DirSizeCalculated: new(calculated),
			IsReparsePoint:    new(reparse),
		})
	}

	sort.SliceStable(out, func(i, j int) bool {
		di := out[i].Type == "directory"
		dj := out[j].Type == "directory"
		if di != dj {
			return di
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

func isThisPC(path string) bool {
	p := strings.TrimSpace(path)
	return p == "" || p == "This PC" || p == "此电脑"
}

// extension mirrors Rust's Path::extension: the part after the last dot of the
// last element, but nothing for a leading-dot name like ".gitignore".
func extension(name string) string {
	i := strings.LastIndex(name, ".")
	if i <= 0 || i == len(name)-1 {
		return ""
	}
	return name[i+1:]
}

func modMillis(t time.Time) *int64 {
	if t.IsZero() {
		return nil
	}
	return new(t.UnixMilli())
}

func listDrives() []model.FileInfo {
	letters := logicalDrives()
	if letters == nil {
		// Non-Windows: a single filesystem root stands in for "This PC".
		return []model.FileInfo{{
			ID:                "root",
			Name:              "/",
			DisplayName:       "根目录",
			Path:              "/",
			Type:              "directory",
			Icon:              "",
			IsPinned:          new(false),
			DirSizeCalculated: new(false),
			IsReparsePoint:    new(false),
		}}
	}
	out := make([]model.FileInfo, 0, len(letters))
	for _, l := range letters {
		letter := string(l)
		root := letter + `:\`
		out = append(out, model.FileInfo{
			ID:                "drive-" + letter,
			Name:              root,
			DisplayName:       fmt.Sprintf("本地磁盘 (%s:)", letter),
			Path:              root,
			Type:              "directory",
			Icon:              "",
			IsPinned:          new(false),
			DirSizeCalculated: new(false),
			IsReparsePoint:    new(false),
		})
	}
	return out
}
