package main

import (
	"os"
	"syscall"
	"unsafe"
)

var (
	kernel32                       = syscall.NewLazyDLL("kernel32.dll")
	procGetConsoleScreenBufferInfo = kernel32.NewProc("GetConsoleScreenBufferInfo")
	procSetConsoleMode             = kernel32.NewProc("SetConsoleMode")
)

const enableVTProcessing = 0x0004

// isConsole reports whether f is a Windows console handle.
func isConsole(f *os.File) bool {
	var mode uint32
	return syscall.GetConsoleMode(syscall.Handle(f.Fd()), &mode) == nil
}

// consoleSize returns the visible size of the console window, read through
// CONOUT$ so it works when stdout is redirected.
func consoleSize() (w, h int, ok bool) {
	name, _ := syscall.UTF16PtrFromString("CONOUT$")
	hnd, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		return 0, 0, false
	}
	defer syscall.CloseHandle(hnd)
	var info struct {
		SizeX, SizeY, CurX, CurY int16
		Attr                     uint16
		Left, Top, Right, Bottom int16
		MaxX, MaxY               int16
	}
	if r, _, _ := procGetConsoleScreenBufferInfo.Call(uintptr(hnd), uintptr(unsafe.Pointer(&info))); r == 0 {
		return 0, 0, false
	}
	return int(info.Right-info.Left) + 1, int(info.Bottom-info.Top) + 1, true
}

// enableVT turns on escape-sequence processing for a console stdout so -R
// colours print correctly in -F mode.
func enableVT(f *os.File) {
	var mode uint32
	h := syscall.Handle(f.Fd())
	if syscall.GetConsoleMode(h, &mode) == nil {
		procSetConsoleMode.Call(uintptr(h), uintptr(mode|enableVTProcessing))
	}
}
