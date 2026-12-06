//go:build !windows

package win

import (
	"errors"
	"fmt"

	"github.com/object-1ve/GoLauncher/internal/model"
)

var errUnsupported = errors.New("unsupported")

// ResolveShortcut is unsupported: there are no .lnk files elsewhere.
func ResolveShortcut(path string) (string, string, bool) { return path, "", false }

// FileIcon is unsupported: no system icon service outside Windows.
func FileIcon(string, int) (string, error) { return "", errUnsupported }

func OpenPath(string, string) error { return errUnsupported }
func OpenFileLocation(string) error { return errUnsupported }
func OpenWithDialog(string) error   { return errUnsupported }
func OpenTerminal(string) error     { return errUnsupported }

func ScanStartMenuPrograms() ([]model.FileInfo, error) { return nil, errUnsupported }

func Drives() []string           { return nil }
func IsReparsePoint(string) bool { return false }
func Trash(string) error         { return errUnsupported }

func AutostartEnabled() bool         { return false }
func AutostartEnable([]string) error { return errUnsupported }
func AutostartDisable() error        { return errUnsupported }

func DisableWindowAnimation(uintptr) {}
func RemoveSystemMenu(uintptr)       {}

// driveDisplayName and driveRoot mirror the Windows formatting so the "This
// PC" listing labels stay identical on every platform.
func driveDisplayName(letter byte) string {
	return fmt.Sprintf("本地磁盘 (%s:)", string(letter))
}

func driveRoot(letter byte) string {
	return string(letter) + `:\`
}
