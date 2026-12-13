package fsx

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// ToAbsPath trims, resolves relative paths against the working directory,
// canonicalizes when possible and strips a leading `\\?\` on Windows.
func ToAbsPath(path string) (string, error) {
	p := strings.TrimSpace(path)
	if p == "" {
		p = "."
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	if runtime.GOOS == "windows" {
		abs = strings.TrimPrefix(abs, `\\?\`)
	}
	return abs, nil
}

// PathsExist reports existence per input, order preserved. Unlike ToAbsPath
// it does not resolve symlinks or canonicalize the path: one Stat is enough,
// and EvalSymlinks would double the filesystem work for every launcher entry.
func PathsExist(paths []string) []bool {
	out := make([]bool, len(paths))
	for i, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if !filepath.IsAbs(p) {
			abs, err := filepath.Abs(p)
			if err != nil {
				continue
			}
			p = abs
		}
		_, err := os.Stat(p)
		out[i] = err == nil
	}
	return out
}

// DirSize sums the sizes of all files below path, recursing into
// subdirectories, ignoring entries that cannot be read.
func DirSize(path string) (int64, error) {
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return 0, fmt.Errorf("Not a directory: %s", path)
	}
	var total int64
	var walk func(string)
	walk = func(dir string) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			// DirEntry.Info does not follow symlinks, so a link loop cannot
			// make this recurse forever.
			fi, err := e.Info()
			if err != nil {
				continue
			}
			if fi.IsDir() {
				walk(filepath.Join(dir, e.Name()))
				continue
			}
			total += fi.Size()
		}
	}
	walk(path)
	return total, nil
}

// Copy copies src into the destination DIRECTORY dst (creating dst/<srcName>).
func Copy(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return fmt.Errorf("Source path does not exist: %s", src)
	}
	name := baseName(src)
	if name == "" {
		return errors.New("Invalid source file name")
	}
	target := filepath.Join(dst, name)
	if info.IsDir() {
		if err := copyDir(src, target); err != nil {
			return fmt.Errorf("Failed to copy directory: %v", err)
		}
		return nil
	}
	if err := copyFile(src, target); err != nil {
		return fmt.Errorf("Failed to copy file: %v", err)
	}
	return nil
}

// Move moves src into the destination DIRECTORY dst, rename first, then
// copy+delete across volumes.
func Move(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return fmt.Errorf("Source path does not exist: %s", src)
	}
	name := baseName(src)
	if name == "" {
		return errors.New("Invalid source name")
	}
	target := filepath.Join(dst, name)
	if err := os.Rename(src, target); err == nil {
		return nil
	}
	if info.IsDir() {
		if err := copyDir(src, target); err != nil {
			return fmt.Errorf("Failed to move directory: %v", err)
		}
		if err := os.RemoveAll(src); err != nil {
			return fmt.Errorf("Failed to move directory: %v", err)
		}
		return nil
	}
	if err := copyFile(src, target); err != nil {
		return fmt.Errorf("Failed to move file: %v", err)
	}
	if err := os.Remove(src); err != nil {
		return fmt.Errorf("Failed to move file: %v", err)
	}
	return nil
}

// baseName returns the last path element, or "" when src has none (a root or
// a bare "." / "..").
func baseName(src string) string {
	clean := filepath.Clean(src)
	name := filepath.Base(clean)
	if name == "." || name == ".." || name == string(filepath.Separator) {
		return ""
	}
	if vol := filepath.VolumeName(clean); vol != "" && name == strings.TrimSuffix(vol, ":") {
		return ""
	}
	return name
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func copyDir(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dst, info.Mode().Perm()); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		s := filepath.Join(src, e.Name())
		d := filepath.Join(dst, e.Name())
		if e.IsDir() {
			if err := copyDir(s, d); err != nil {
				return err
			}
			continue
		}
		if err := copyFile(s, d); err != nil {
			return err
		}
	}
	return nil
}

// CreateFile creates an empty file named name inside parentDir.
func CreateFile(parentDir, name string) (string, error) {
	info, err := os.Stat(parentDir)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("Parent directory does not exist: %s", parentDir)
	}
	p := filepath.Join(parentDir, name)
	if _, err := os.Stat(p); err == nil {
		return "", fmt.Errorf("File already exists: %s", p)
	}
	f, err := os.Create(p)
	if err != nil {
		return "", fmt.Errorf("Failed to create file: %v", err)
	}
	if err := f.Close(); err != nil {
		return "", fmt.Errorf("Failed to create file: %v", err)
	}
	return p, nil
}

// CreateFolder creates a directory named name inside parentDir.
func CreateFolder(parentDir, name string) (string, error) {
	info, err := os.Stat(parentDir)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("Parent directory does not exist: %s", parentDir)
	}
	p := filepath.Join(parentDir, name)
	if _, err := os.Stat(p); err == nil {
		return "", fmt.Errorf("Folder already exists: %s", p)
	}
	if err := os.Mkdir(p, 0o755); err != nil {
		return "", fmt.Errorf("Failed to create folder: %v", err)
	}
	return p, nil
}

// Invalid characters for a new name: the Windows set plus the full-width colon
// the old app also rejected.
const invalidNameChars = `<>:"：/\|?*`

var reservedStems = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true,
	"COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true,
	"LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

// ValidateNewName enforces Windows file-name rules with the old app's messages.
func ValidateNewName(name string) error {
	if name == "" {
		return errors.New("名称不能为空")
	}
	for _, c := range name {
		if c < 0x20 || strings.ContainsRune(invalidNameChars, c) {
			return fmt.Errorf("名称不能包含字符「%c」", c)
		}
	}
	// Windows silently drops trailing dots and spaces, so the resulting name
	// would not match what the user typed.
	if strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return errors.New("名称不能以点或空格结尾")
	}
	stem := strings.ToUpper(strings.SplitN(name, ".", 2)[0])
	if reservedStems[stem] {
		return fmt.Errorf("「%s」是系统保留名称", stem)
	}
	return nil
}

// Rename renames path to newName in place and returns the new absolute path.
func Rename(path, newName string) (string, error) {
	newName = strings.TrimSpace(newName)
	if err := ValidateNewName(newName); err != nil {
		return "", err
	}
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("Path does not exist: %s", path)
	}
	src := filepath.Clean(path)
	parent := filepath.Dir(src)
	if parent == "" || parent == src {
		return "", errors.New("无法重命名该位置")
	}
	dest := filepath.Join(parent, newName)
	if _, err := os.Stat(dest); err == nil && !strings.EqualFold(src, dest) {
		return "", fmt.Errorf("「%s」已存在", newName)
	}
	if err := os.Rename(src, dest); err != nil {
		return "", fmt.Errorf("重命名失败: %v", err)
	}
	if abs, err := filepath.Abs(dest); err == nil {
		return abs, nil
	}
	return dest, nil
}

// GenerateID returns a hex nanosecond timestamp, unique per call in practice.
func GenerateID() string {
	return fmt.Sprintf("%x", time.Now().UnixNano())
}

var displayNameExts = map[string]bool{
	"exe": true, "lnk": true, "js": true, "ts": true, "html": true, "css": true,
	"py": true, "rs": true, "c": true, "cpp": true, "h": true, "hpp": true,
	"go": true, "sql": true, "yml": true, "yaml": true, "toml": true,
	"xml": true, "txt": true, "md": true, "json": true,
}

// DisplayName strips a trailing extension only for the whitelisted ones.
func DisplayName(name string) string {
	i := strings.LastIndex(name, ".")
	if i < 0 {
		return name
	}
	if !displayNameExts[strings.ToLower(name[i+1:])] {
		return name
	}
	return name[:i]
}

var windowsPathRe = regexp.MustCompile(`^[a-zA-Z]:[\\/]`)

// NormalizePathKey is the dedupe key: trim; for Windows-looking paths
// (^[a-zA-Z]:[\\/] or containing '\') convert / to \, collapse runs of \ and
// lower-case; otherwise only normalize slashes.
func NormalizePathKey(path string) string {
	p := strings.TrimSpace(path)
	if p == "" {
		return ""
	}
	if windowsPathRe.MatchString(p) || strings.Contains(p, `\`) {
		p = strings.ReplaceAll(p, "/", `\`)
		for strings.Contains(p, `\\`) {
			p = strings.ReplaceAll(p, `\\`, `\`)
		}
		// Keep the root's own separator ("c:\"), drop trailing ones elsewhere.
		if len(p) > 3 || (len(p) > 1 && !windowsPathRe.MatchString(p)) {
			p = strings.TrimRight(p, `\`)
		}
		return strings.ToLower(p)
	}
	p = strings.ReplaceAll(p, `\`, "/")
	for strings.Contains(p, "//") {
		p = strings.ReplaceAll(p, "//", "/")
	}
	if len(p) > 1 {
		p = strings.TrimRight(p, "/")
	}
	return p
}

// FormatSize renders bytes as B / KB / MB / GB / TB with one decimal.
func FormatSize(b int64) string {
	const unit = 1024
	units := [...]string{"B", "KB", "MB", "GB", "TB"}
	f := float64(b)
	i := 0
	for f >= unit && i < len(units)-1 {
		f /= unit
		i++
	}
	return fmt.Sprintf("%.1f %s", f, units[i])
}
