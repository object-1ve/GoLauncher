//go:build windows

package fsx

import (
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

const (
	fileAttributeReparsePoint = 0x400
	// 100ns units between the FILETIME epoch (1601) and the Unix epoch (1970).
	filetimeEpochDiff = 116444736000000000
)

// logicalDrives returns the letters of the existing drive roots, A..Z.
func logicalDrives() []byte {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}
	letters := make([]byte, 0, 26)
	for i := range 26 {
		if mask&(1<<uint(i)) != 0 {
			letters = append(letters, byte('A'+i))
		}
	}
	return letters
}

// isReparsePoint reports the FILE_ATTRIBUTE_REPARSE_POINT bit; os.Lstat only
// sets ModeSymlink for a subset of reparse tags (junctions do not).
func isReparsePoint(_ string, fi os.FileInfo) bool {
	d, ok := fi.Sys().(*syscall.Win32FileAttributeData)
	return ok && d.FileAttributes&fileAttributeReparsePoint != 0
}

// createdMillis reads the Win32 creation time, which os.FileInfo does not
// expose as a method.
func createdMillis(_ string, fi os.FileInfo) *int64 {
	d, ok := fi.Sys().(*syscall.Win32FileAttributeData)
	if !ok {
		return nil
	}
	ft := int64(d.CreationTime.HighDateTime)<<32 | int64(d.CreationTime.LowDateTime)
	if ft == 0 {
		return nil
	}
	return new((ft - filetimeEpochDiff) / 10000)
}
