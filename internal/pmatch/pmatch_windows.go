package pmatch

import (
	"errors"
	"fmt"
	"strconv"
	"syscall"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	ntdll    = syscall.NewLazyDLL("ntdll.dll")

	procEnumWindows               = user32.NewProc("EnumWindows")
	procGetWindowThreadProcessId  = user32.NewProc("GetWindowThreadProcessId")
	procPostMessage               = user32.NewProc("PostMessageW")
	procGetExitCodeProcess        = kernel32.NewProc("GetExitCodeProcess")
	procNtQueryInformationProcess = ntdll.NewProc("NtQueryInformationProcess")
)

const (
	processTerminate         = 0x0001
	processQueryLimitedInfo  = 0x1000
	stillActive              = 259
	wmClose                  = 0x0010
	errInvalidParameter      = syscall.Errno(87)
	processCommandLineInfo   = 60 // PROCESSINFOCLASS ProcessCommandLineInformation
	statusInfoLengthMismatch = 0xC0000004
	statusBufferTooSmall     = 0xC0000023
)

func errText(err error) string {
	var en syscall.Errno
	if errors.As(err, &en) {
		switch en {
		case syscall.ERROR_ACCESS_DENIED:
			return "Operation not permitted"
		case errInvalidParameter:
			return "No such process"
		}
	}
	return err.Error()
}

// Send delivers sig to pid with the same Windows mapping as kill: 0 checks
// existence, 9 (KILL) calls TerminateProcess (exit code 137), anything else
// posts WM_CLOSE to the process's top-level windows and fails if it has none.
func Send(pid uint32, sig int) error {
	switch sig {
	case 0:
		h, err := syscall.OpenProcess(processQueryLimitedInfo, false, pid)
		if err != nil {
			return errors.New(errText(err))
		}
		defer syscall.CloseHandle(h)
		var code uint32
		if r, _, e := procGetExitCodeProcess.Call(uintptr(h), uintptr(unsafe.Pointer(&code))); r == 0 {
			return errors.New(errText(e))
		}
		if code != stillActive {
			return errors.New("No such process")
		}
		return nil
	case 9:
		h, err := syscall.OpenProcess(processTerminate, false, pid)
		if err != nil {
			return errors.New(errText(err))
		}
		defer syscall.CloseHandle(h)
		if err := syscall.TerminateProcess(h, 137); err != nil {
			return errors.New(errText(err))
		}
		return nil
	}
	if err := Send(pid, 0); err != nil {
		return err
	}
	if closeWindows(pid) > 0 {
		return nil
	}
	name := SigName(sig)
	if name == "" {
		name = strconv.Itoa(sig)
	}
	return fmt.Errorf("cannot deliver SIG%s gracefully (process has no window); use -9 to terminate", name)
}

// closeWindows posts WM_CLOSE to all top-level windows of pid and returns
// how many were posted.
func closeWindows(pid uint32) int {
	count := 0
	cb := syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
		var wp uint32
		procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&wp)))
		if wp == pid {
			if r, _, _ := procPostMessage.Call(hwnd, wmClose, 0, 0); r != 0 {
				count++
			}
		}
		return 1
	})
	procEnumWindows.Call(cb, 0)
	return count
}

type unicodeString struct {
	Length, MaximumLength uint16
	Buffer                *uint16
}

// CommandLine returns the full command line of pid using
// NtQueryInformationProcess(ProcessCommandLineInformation), available on
// Windows 8.1 and later. Protected and other users' processes usually fail.
func CommandLine(pid uint32) (string, error) {
	if err := procNtQueryInformationProcess.Find(); err != nil {
		return "", err
	}
	h, err := syscall.OpenProcess(processQueryLimitedInfo, false, pid)
	if err != nil {
		return "", err
	}
	defer syscall.CloseHandle(h)
	size := uint32(1024)
	for tries := 0; tries < 4; tries++ {
		buf := make([]byte, size)
		var ret uint32
		st, _, _ := procNtQueryInformationProcess.Call(uintptr(h), processCommandLineInfo,
			uintptr(unsafe.Pointer(&buf[0])), uintptr(size), uintptr(unsafe.Pointer(&ret)))
		switch uint32(st) {
		case 0:
			us := (*unicodeString)(unsafe.Pointer(&buf[0]))
			if us.Buffer == nil || us.Length == 0 {
				return "", nil
			}
			// The string data follows the header inside buf; slice it by
			// offset rather than trusting the raw pointer.
			off := uintptr(unsafe.Pointer(us.Buffer)) - uintptr(unsafe.Pointer(&buf[0]))
			n := uintptr(us.Length)
			if off < unsafe.Sizeof(*us) || off+n > uintptr(len(buf)) {
				return "", errors.New("unexpected command line layout")
			}
			raw := buf[off : off+n]
			chars := make([]uint16, n/2)
			for i := range chars {
				chars[i] = uint16(raw[2*i]) | uint16(raw[2*i+1])<<8
			}
			return syscall.UTF16ToString(chars), nil
		case statusInfoLengthMismatch, statusBufferTooSmall:
			if ret <= size {
				ret = size * 2
			}
			size = ret
		default:
			return "", fmt.Errorf("NtQueryInformationProcess: status 0x%08X", uint32(st))
		}
	}
	return "", errors.New("command line too long")
}
