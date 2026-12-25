package proc

import (
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

var (
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	psapi    = syscall.NewLazyDLL("psapi.dll")

	procGetProcessMemoryInfo      = psapi.NewProc("GetProcessMemoryInfo")
	procQueryFullProcessImageName = kernel32.NewProc("QueryFullProcessImageNameW")
	procGlobalMemoryStatusEx      = kernel32.NewProc("GlobalMemoryStatusEx")
	procGetSystemTimes            = kernel32.NewProc("GetSystemTimes")
	procGetTickCount64            = kernel32.NewProc("GetTickCount64")
)

const (
	processQueryLimitedInfo = 0x1000
	tokenQuery              = 0x0008
)

// NumCPU returns the number of logical processors.
func NumCPU() int { return runtime.NumCPU() }

type memCountersEx struct {
	CB                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
	PrivateUsage               uintptr
}

// List enumerates all processes. Details that cannot be read (protected or
// other users' processes) are left blank without error.
func List() ([]Info, error) {
	snap, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer syscall.CloseHandle(snap)

	var pe syscall.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	if err := syscall.Process32First(snap, &pe); err != nil {
		return nil, err
	}
	users := map[string]string{}
	var out []Info
	for {
		p := Info{
			PID:     pe.ProcessID,
			PPID:    pe.ParentProcessID,
			Threads: pe.Threads,
			Name:    syscall.UTF16ToString(pe.ExeFile[:]),
		}
		enrich(&p, users)
		out = append(out, p)
		if err := syscall.Process32Next(snap, &pe); err != nil {
			break
		}
	}
	return out, nil
}

func enrich(p *Info, users map[string]string) {
	switch p.PID {
	case 0:
		return
	case 4:
		p.User = "SYSTEM"
	}
	h, err := syscall.OpenProcess(processQueryLimitedInfo, false, p.PID)
	if err != nil {
		return
	}
	defer syscall.CloseHandle(h)

	var creation, exit, kernel, user syscall.Filetime
	if syscall.GetProcessTimes(h, &creation, &exit, &kernel, &user) == nil {
		p.Access = true
		p.Start = time.Unix(0, creation.Nanoseconds())
		p.CPUTime = time.Duration(ftTicks(kernel)+ftTicks(user)) * 100
	}
	var mc memCountersEx
	mc.CB = uint32(unsafe.Sizeof(mc))
	if r, _, _ := procGetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&mc)), uintptr(mc.CB)); r != 0 {
		p.WorkingSet = uint64(mc.WorkingSetSize)
		p.Private = uint64(mc.PrivateUsage)
	}
	var buf [1024]uint16
	n := uint32(len(buf))
	if r, _, _ := procQueryFullProcessImageName.Call(uintptr(h), 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n))); r != 0 {
		p.Path = syscall.UTF16ToString(buf[:n])
	}
	var tok syscall.Token
	if syscall.OpenProcessToken(h, tokenQuery, &tok) == nil {
		defer tok.Close()
		if tu, err := tok.GetTokenUser(); err == nil {
			key, _ := tu.User.Sid.String()
			name, ok := users[key]
			if !ok {
				if acct, _, _, err := tu.User.Sid.LookupAccount(""); err == nil {
					name = acct
				}
				users[key] = name
			}
			p.User = name
		}
	}
}

func ftTicks(f syscall.Filetime) uint64 {
	return uint64(f.HighDateTime)<<32 | uint64(f.LowDateTime)
}

// MemStatus is physical memory state in bytes.
type MemStatus struct {
	Total, Avail uint64
	Load         uint32 // percent in use
}

// Used returns the bytes of physical memory in use.
func (m MemStatus) Used() uint64 { return sub(m.Total, m.Avail) }

// Memory returns system physical memory totals (GlobalMemoryStatusEx).
func Memory() (MemStatus, error) {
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
	if r, _, err := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&ms))); r == 0 {
		return MemStatus{}, err
	}
	return MemStatus{Total: ms.TotalPhys, Avail: ms.AvailPhys, Load: ms.MemoryLoad}, nil
}

// SystemTimes returns cumulative system CPU times (GetSystemTimes).
func SystemTimes() (CPUTimes, error) {
	var idle, kernel, user syscall.Filetime
	r, _, err := procGetSystemTimes.Call(
		uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&kernel)), uintptr(unsafe.Pointer(&user)))
	if r == 0 {
		return CPUTimes{}, err
	}
	return CPUTimes{Idle: ftTicks(idle), Kernel: ftTicks(kernel), User: ftTicks(user)}, nil
}

// Uptime returns the time since boot.
func Uptime() time.Duration {
	r, _, _ := procGetTickCount64.Call()
	return time.Duration(r) * time.Millisecond
}
