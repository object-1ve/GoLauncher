//go:build windows

package win

import (
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	gwlStyle  = ^uintptr(15) // GWL_STYLE
	wsSysMenu = 0x00080000
)

// GetWindowLongPtrW / SetWindowLongPtrW are not exported by x/sys.
var (
	user32                = syscall.NewLazyDLL("user32.dll")
	procGetWindowLongPtrW = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtrW = user32.NewProc("SetWindowLongPtrW")
)

// DisableWindowAnimation turns off DWM transitions for hwnd, so the launcher
// panel appears and disappears without a fade.
func DisableWindowAnimation(hwnd uintptr) {
	v := int32(1)
	_ = windows.DwmSetWindowAttribute(
		windows.HWND(hwnd),
		windows.DWMWA_TRANSITIONS_FORCEDISABLED,
		unsafe.Pointer(&v),
		uint32(unsafe.Sizeof(v)),
	)
}

// RemoveSystemMenu strips WS_SYSMENU from hwnd's style, so Alt+Space and the
// window menu cannot close the panel.
func RemoveSystemMenu(hwnd uintptr) {
	style, _, _ := procGetWindowLongPtrW.Call(hwnd, gwlStyle)
	style &^= wsSysMenu
	procSetWindowLongPtrW.Call(hwnd, gwlStyle, style)
}
