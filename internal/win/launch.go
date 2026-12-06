//go:build windows

package win

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"github.com/egoist/mygo"
	"golang.org/x/sys/windows"

	"github.com/object-1ve/GoLauncher/internal/fsx"
)

var (
	shell32           = syscall.NewLazyDLL("shell32.dll")
	procShellExecuteW = shell32.NewProc("ShellExecuteW")
)

const errorElevationRequired = 740

// OpenPath launches path. A .exe file is started with its parent as working
// directory and args appended verbatim (no re-quoting); ERROR_ELEVATION_REQUIRED
// (740) falls back to ShellExecuteW "runas". Anything else is opened with the
// shell.
func OpenPath(path, args string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return errors.New("path is empty")
	}
	abs, err := fsx.ToAbsPath(path)
	if err != nil {
		return err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return fmt.Errorf("path does not exist: %s", abs)
	}

	if info.Mode().IsRegular() && strings.EqualFold(filepath.Ext(abs), ".exe") {
		parent := filepath.Dir(abs)
		if err := startExe(abs, parent, args); err != nil {
			return err
		}
		return nil
	}
	return mygo.Shell.OpenPath(abs)
}

// startExe spawns an executable, retrying through UAC when it demands
// elevation.
func startExe(path, parent, args string) error {
	cmd := exec.Command(path)
	cmd.Dir = parent
	if strings.TrimSpace(args) != "" {
		// CmdLine replaces Go's own quoting so args reach the program exactly
		// as stored, e.g. "com.kuaishou.nebula".
		cmd.SysProcAttr = &syscall.SysProcAttr{
			CmdLine: syscall.EscapeArg(path) + " " + args,
		}
	}
	if err := cmd.Start(); err != nil {
		if errnoOf(err) == errorElevationRequired {
			return launchElevated(path, parent, args)
		}
		return fmt.Errorf("Failed to launch exe: %v", err)
	}
	return nil
}

// errnoOf digs the Win32 error code out of the errors os/exec wraps.
func errnoOf(err error) syscall.Errno {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno
	}
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		if e, ok := pathErr.Err.(syscall.Errno); ok {
			return e
		}
	}
	var linkErr *os.LinkError
	if errors.As(err, &linkErr) {
		if e, ok := linkErr.Err.(syscall.Errno); ok {
			return e
		}
	}
	return 0
}

// launchElevated asks the shell to run the program as administrator; only the
// shell can raise the UAC prompt.
func launchElevated(path, parent, args string) error {
	verb, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	dir, err := windows.UTF16PtrFromString(parent)
	if err != nil {
		return err
	}
	var params *uint16
	if strings.TrimSpace(args) != "" {
		if params, err = windows.UTF16PtrFromString(args); err != nil {
			return err
		}
	}
	// ShellExecuteW signals failure with a return value <= 32 (e.g. the user
	// declined the UAC prompt); x/sys swallows that code, so call it directly
	// to report it.
	code, _, _ := syscall.SyscallN(
		procShellExecuteW.Addr(),
		0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(file)),
		uintptr(unsafe.Pointer(params)),
		uintptr(unsafe.Pointer(dir)),
		uintptr(windows.SW_SHOWNORMAL),
	)
	if code <= 32 {
		return fmt.Errorf("提权启动失败 (ShellExecute code %d)", int(code))
	}
	return nil
}

// OpenFileLocation reveals path in Explorer with it selected.
func OpenFileLocation(path string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return errors.New("path is empty")
	}
	abs, err := fsx.ToAbsPath(path)
	if err != nil {
		return err
	}
	if _, err := os.Stat(abs); err != nil {
		return fmt.Errorf("path does not exist: %s", abs)
	}
	return exec.Command("explorer.exe", "/select,", abs).Start()
}

// OpenWithDialog shows the Windows "Open with" dialog.
func OpenWithDialog(path string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return errors.New("path is empty")
	}
	abs, err := fsx.ToAbsPath(path)
	if err != nil {
		return err
	}
	if _, err := os.Stat(abs); err != nil {
		return fmt.Errorf("path does not exist: %s", abs)
	}
	return exec.Command("rundll32.exe", "shell32.dll,OpenAs_RunDLL", abs).Start()
}

// OpenTerminal opens a PowerShell window in path (or its parent for a file),
// resolving a .lnk first.
func OpenTerminal(path string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return errors.New("path is empty")
	}
	abs, err := fsx.ToAbsPath(path)
	if err != nil {
		return err
	}
	resolved, _, _ := ResolveShortcut(abs)
	info, err := os.Stat(resolved)
	if err != nil {
		return fmt.Errorf("path does not exist: %s", resolved)
	}
	dir := resolved
	if !info.IsDir() {
		parent := filepath.Dir(resolved)
		if parent == "" {
			return fmt.Errorf("cannot resolve parent directory: %s", resolved)
		}
		dir = parent
	}

	escaped := strings.ReplaceAll(dir, "'", "''")
	ps := "Set-Location -LiteralPath '" + escaped + "'"
	cmd := exec.Command("cmd", "/c", "start", "powershell", "-NoExit", "-Command", ps)
	cmd.Dir = dir
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("无法启动终端窗口: %v", err)
	}
	return nil
}
