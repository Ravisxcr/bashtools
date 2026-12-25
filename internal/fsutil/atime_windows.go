package fsutil

import (
	"io/fs"
	"syscall"
	"time"
)

// AccessTime returns the last access time of fi, falling back to the
// modification time if the platform does not provide one.
func AccessTime(fi fs.FileInfo) time.Time {
	if d, ok := fi.Sys().(*syscall.Win32FileAttributeData); ok {
		return time.Unix(0, d.LastAccessTime.Nanoseconds())
	}
	return fi.ModTime()
}
