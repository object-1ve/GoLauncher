//go:build !windows

package fsx

import "os"

func logicalDrives() []byte { return nil }

// isReparsePoint: on POSIX os.Lstat's ModeSymlink already covers links.
func isReparsePoint(_ string, _ os.FileInfo) bool { return false }

// createdMillis: POSIX has no portable birth time, so it stays nil.
func createdMillis(_ string, _ os.FileInfo) *int64 { return nil }
