//go:build windows

package win

import (
	"os"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

// COM entry points, declared by hand: this package is cgo-free.
var (
	ole32                = syscall.NewLazyDLL("ole32.dll")
	procCoInitializeEx   = ole32.NewProc("CoInitializeEx")
	procCoUninitialize   = ole32.NewProc("CoUninitialize")
	procCoCreateInstance = ole32.NewProc("CoCreateInstance")
)

const (
	coinitApartmentThreaded = 0x2
	clsctxInprocServer      = 0x1

	// vtable slots
	slotQueryInterface         = 0
	slotRelease                = 2
	slotIShellLinkGetPath      = 3
	slotIShellLinkGetArguments = 10
	slotIPersistFileLoad       = 5

	maxPath     = 260
	maxArgsSize = 4096
)

// guid is a Windows GUID in memory layout.
type guid struct {
	data1 uint32
	data2 uint16
	data3 uint16
	data4 [8]byte
}

var (
	clsidShellLink  = guid{0x00021401, 0x0000, 0x0000, [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIShellLinkW  = guid{0x000214F9, 0x0000, 0x0000, [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIPersistFile = guid{0x0000010B, 0x0000, 0x0000, [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
)

// vtableCall calls slot of the COM interface obj points at. The interface
// pointer stays an unsafe.Pointer from CoCreateInstance to Release so the
// garbage collector keeps the object alive across the calls.
func vtableCall(obj unsafe.Pointer, slot uintptr, args ...uintptr) (uintptr, error) {
	// A COM interface pointer points at a pointer to its vtable.
	vtbl := *(**uintptr)(obj)
	fn := *(*uintptr)(unsafe.Add(unsafe.Pointer(vtbl), slot*unsafe.Sizeof(uintptr(0))))
	all := make([]uintptr, 0, len(args)+1)
	all = append(all, uintptr(obj))
	all = append(all, args...)
	r, _, err := syscall.SyscallN(fn, all...)
	return r, err
}

// release drops one COM reference.
func release(obj unsafe.Pointer) {
	if obj == nil {
		return
	}
	_, _ = vtableCall(obj, slotRelease)
}

// utf16String truncates a NUL-terminated UTF-16 buffer the way the old app did.
func utf16String(buf []uint16) string {
	n := 0
	for n < len(buf) && buf[n] != 0 {
		n++
	}
	return string(syscall.UTF16ToString(buf[:n]))
}

// ResolveShortcut resolves a .lnk (case-insensitive suffix) to its target and
// verbatim argument string. ok is false for non-shortcuts, COM failures and
// dangling targets; path is then returned unchanged with empty args.
func ResolveShortcut(path string) (target string, args string, ok bool) {
	if !strings.HasSuffix(strings.ToLower(path), ".lnk") {
		return path, "", false
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// S_OK (0) and S_FALSE (1) both mean COM is now initialized for this
	// thread; only then must this call balance it with CoUninitialize.
	hr, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded)
	initialized := hr == 0 || hr == 1
	if initialized {
		defer procCoUninitialize.Call()
	}

	var link unsafe.Pointer
	r, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidShellLink)),
		0,
		clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidIShellLinkW)),
		uintptr(unsafe.Pointer(&link)),
	)
	if r != 0 || link == nil {
		return path, "", false
	}
	defer release(link)

	var persist unsafe.Pointer
	if r, _ = vtableCall(link, slotQueryInterface,
		uintptr(unsafe.Pointer(&iidIPersistFile)),
		uintptr(unsafe.Pointer(&persist)),
	); r != 0 || persist == nil {
		return path, "", false
	}
	defer release(persist)

	wide, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return path, "", false
	}
	if r, _ = vtableCall(persist, slotIPersistFileLoad,
		uintptr(unsafe.Pointer(wide)), 0,
	); r != 0 {
		return path, "", false
	}

	// GetPath(pszFile, cch, pfd, fFlags): cch is the buffer size, and the
	// shell rejects a call with cch 0.
	pathBuf := make([]uint16, maxPath)
	if r, _ = vtableCall(link, slotIShellLinkGetPath,
		uintptr(unsafe.Pointer(&pathBuf[0])),
		uintptr(maxPath),
		0, // pfd: no WIN32_FIND_DATA wanted
		0, // fFlags
	); r != 0 {
		return path, "", false
	}
	target = utf16String(pathBuf)
	if target == "" {
		return path, "", false
	}

	// GetArguments(pszArgs, cch), same buffer-size argument.
	argsBuf := make([]uint16, maxArgsSize)
	if r, _ = vtableCall(link, slotIShellLinkGetArguments,
		uintptr(unsafe.Pointer(&argsBuf[0])),
		uintptr(maxArgsSize),
	); r == 0 {
		args = utf16String(argsBuf)
	}

	if _, err := os.Stat(target); err != nil {
		return path, "", false
	}
	return target, args, true
}
