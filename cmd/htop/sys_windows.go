package main

import (
	"syscall"
	"unsafe"

	"wintools/internal/pmatch"
	"wintools/internal/proc"
)

var (
	ntdll                        = syscall.NewLazyDLL("ntdll.dll")
	kernel32                     = syscall.NewLazyDLL("kernel32.dll")
	procNtQuerySystemInformation = ntdll.NewProc("NtQuerySystemInformation")
	procGlobalMemoryStatusEx     = kernel32.NewProc("GlobalMemoryStatusEx")
)

const systemProcessorPerformanceInformation = 8

// coreTimes returns cumulative times per logical processor (of the current
// processor group, i.e. up to 64 CPUs). Kernel includes Idle, as with
// GetSystemTimes. It returns nil if the information is unavailable.
func coreTimes(n int) []proc.CPUTimes {
	if n <= 0 || n > 64 || procNtQuerySystemInformation.Find() != nil {
		return nil
	}
	type sppi struct {
		Idle, Kernel, User, Dpc, Interrupt int64
		InterruptCount                     uint32
		_                                  uint32
	}
	buf := make([]sppi, n)
	var ret uint32
	r, _, _ := procNtQuerySystemInformation.Call(systemProcessorPerformanceInformation,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))*unsafe.Sizeof(buf[0]), uintptr(unsafe.Pointer(&ret)))
	if r != 0 {
		return nil
	}
	got := int(uintptr(ret) / unsafe.Sizeof(buf[0]))
	if got <= 0 || got > n {
		return nil
	}
	out := make([]proc.CPUTimes, got)
	for i := range out {
		out[i] = proc.CPUTimes{Idle: uint64(buf[i].Idle), Kernel: uint64(buf[i].Kernel), User: uint64(buf[i].User)}
	}
	return out
}

// commitCharge returns the system commit limit and the amount committed.
func commitCharge() (total, used uint64) {
	var ms struct {
		Length               uint32
		MemoryLoad           uint32
		TotalPhys, AvailPhys uint64
		TotalPageFile        uint64
		AvailPageFile        uint64
		TotalVirtual         uint64
		AvailVirtual         uint64
		AvailExtendedVirtual uint64
	}
	ms.Length = uint32(unsafe.Sizeof(ms))
	if r, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&ms))); r == 0 {
		return 0, 0
	}
	if ms.AvailPageFile > ms.TotalPageFile {
		return ms.TotalPageFile, 0
	}
	return ms.TotalPageFile, ms.TotalPageFile - ms.AvailPageFile
}

// sendSignal is the real kill function: 9 terminates, others post WM_CLOSE.
func sendSignal(pid uint32, sig int) error { return pmatch.Send(pid, sig) }
