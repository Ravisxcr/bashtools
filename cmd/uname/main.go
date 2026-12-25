// uname - print system information (GNU coreutils style, Windows values).
package main

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

const usage = `Usage: uname [OPTION]...
Print certain system information.  With no OPTION, same as -s.

  -a, --all                print all information, in the following order,
                             except omit -p and -i if unknown:
  -s, --kernel-name        print the kernel name
  -n, --nodename           print the network node hostname
  -r, --kernel-release     print the kernel release
  -v, --kernel-version     print the kernel version
  -m, --machine            print the machine hardware name
  -p, --processor          print the processor type (non-portable)
  -i, --hardware-platform  print the hardware platform (non-portable)
  -o, --operating-system   print the operating system
      --help               display this help and exit
      --version            output version information and exit

Windows values: the kernel name is "Windows_NT"; the release is
MAJOR.MINOR.BUILD from RtlGetVersion (e.g. 10.0.26100); the kernel version
is "Build BUILD.UBR" with the update build revision from the registry; the
machine is the native architecture (x86_64, aarch64, i686, armv7l), even for
an emulated binary; processor and hardware platform equal the machine; the
operating system is "Windows".
`

// Field bits in GNU output order.
const (
	fKernel = 1 << iota
	fNode
	fRelease
	fVersion
	fMachine
	fProcessor
	fPlatform
	fOS
)

type sysInfo struct {
	kernel, node, release, version, machine, processor, platform, os string
}

// format joins the selected fields with spaces in GNU order. With all set
// (-a) unknown processor/platform fields are omitted.
func format(si sysInfo, sel int, all bool) string {
	var parts []string
	add := func(bit int, v string, omitUnknown bool) {
		if sel&bit == 0 {
			return
		}
		if v == "" {
			v = "unknown"
		}
		if omitUnknown && all && v == "unknown" {
			return
		}
		parts = append(parts, v)
	}
	add(fKernel, si.kernel, false)
	add(fNode, si.node, false)
	add(fRelease, si.release, false)
	add(fVersion, si.version, false)
	add(fMachine, si.machine, false)
	add(fProcessor, si.processor, true)
	add(fPlatform, si.platform, true)
	add(fOS, si.os, false)
	return strings.Join(parts, " ")
}

// machineName maps an IMAGE_FILE_MACHINE_* value, or failing that a GOARCH,
// to the GNU machine name.
func machineName(imageMachine uint16, goarch string) string {
	switch imageMachine {
	case 0x8664:
		return "x86_64"
	case 0xAA64:
		return "aarch64"
	case 0x014C:
		return "i686"
	case 0x01C4:
		return "armv7l"
	}
	switch goarch {
	case "amd64":
		return "x86_64"
	case "arm64":
		return "aarch64"
	case "386":
		return "i686"
	case "arm":
		return "armv7l"
	}
	return goarch
}

var (
	ntdll                 = syscall.NewLazyDLL("ntdll.dll")
	kernel32              = syscall.NewLazyDLL("kernel32.dll")
	procRtlGetVersion     = ntdll.NewProc("RtlGetVersion")
	procIsWow64Process2   = kernel32.NewProc("IsWow64Process2")
	procGetCurrentProcess = kernel32.NewProc("GetCurrentProcess")
)

type osVersionInfo struct {
	size, major, minor, build, platform uint32
	csd                                 [128]uint16
}

// windowsVersion returns the real version (RtlGetVersion is not subject to
// the compatibility shims that affect GetVersionEx).
func windowsVersion() (major, minor, build uint32) {
	var vi osVersionInfo
	vi.size = uint32(unsafe.Sizeof(vi))
	if procRtlGetVersion.Find() == nil {
		if st, _, _ := procRtlGetVersion.Call(uintptr(unsafe.Pointer(&vi))); st == 0 {
			return vi.major, vi.minor, vi.build
		}
	}
	v, _ := syscall.GetVersion()
	return v & 0xff, v >> 8 & 0xff, v >> 16 & 0xffff
}

// ubr reads the update build revision (the number after the build, as in
// 26100.2605) from the registry; 0 if unavailable.
func ubr() uint32 {
	var k syscall.Handle
	path, _ := syscall.UTF16PtrFromString(`SOFTWARE\Microsoft\Windows NT\CurrentVersion`)
	if syscall.RegOpenKeyEx(syscall.HKEY_LOCAL_MACHINE, path, 0, syscall.KEY_QUERY_VALUE, &k) != nil {
		return 0
	}
	defer syscall.RegCloseKey(k)
	name, _ := syscall.UTF16PtrFromString("UBR")
	var typ, val uint32
	n := uint32(4)
	if syscall.RegQueryValueEx(k, name, nil, &typ, (*byte)(unsafe.Pointer(&val)), &n) != nil || typ != syscall.REG_DWORD {
		return 0
	}
	return val
}

func nativeMachine() uint16 {
	if procIsWow64Process2.Find() != nil {
		return 0
	}
	h, _, _ := procGetCurrentProcess.Call()
	var proc, native uint16
	if r, _, _ := procIsWow64Process2.Call(h, uintptr(unsafe.Pointer(&proc)), uintptr(unsafe.Pointer(&native))); r == 0 {
		return 0
	}
	return native
}

func gather() sysInfo {
	major, minor, build := windowsVersion()
	host, _ := os.Hostname()
	version := "Build " + strconv.Itoa(int(build))
	if u := ubr(); u != 0 {
		version += "." + strconv.Itoa(int(u))
	}
	m := machineName(nativeMachine(), runtime.GOARCH)
	return sysInfo{
		kernel:    "Windows_NT",
		node:      host,
		release:   fmt.Sprintf("%d.%d.%d", major, minor, build),
		version:   version,
		machine:   m,
		processor: m,
		platform:  m,
		os:        "Windows",
	}
}

func main() {
	sel, all := 0, false
	longs := map[string]int{
		"kernel-name": fKernel, "nodename": fNode, "kernel-release": fRelease,
		"kernel-version": fVersion, "machine": fMachine, "processor": fProcessor,
		"hardware-platform": fPlatform, "operating-system": fOS,
	}
	shorts := map[byte]int{
		's': fKernel, 'n': fNode, 'r': fRelease, 'v': fVersion, 'm': fMachine,
		'p': fProcessor, 'i': fPlatform, 'o': fOS,
	}
	const allBits = fKernel | fNode | fRelease | fVersion | fMachine | fProcessor | fPlatform | fOS

	args := os.Args[1:]
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "--":
			if len(args) > 0 {
				fatalUsage(fmt.Sprintf("extra operand '%s'", args[0]))
			}
		case strings.HasPrefix(arg, "--"):
			name := arg[2:]
			if b, ok := longs[name]; ok {
				sel |= b
				continue
			}
			switch name {
			case "all":
				sel, all = sel|allBits, true
			case "help":
				fmt.Print(usage)
				return
			case "version":
				fmt.Println("uname (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		case strings.HasPrefix(arg, "-") && arg != "-":
			for i := 1; i < len(arg); i++ {
				if b, ok := shorts[arg[i]]; ok {
					sel |= b
				} else if arg[i] == 'a' {
					sel, all = sel|allBits, true
				} else {
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", arg[i]))
				}
			}
		default:
			fatalUsage(fmt.Sprintf("extra operand '%s'", arg))
		}
	}
	if sel == 0 {
		sel = fKernel
	}
	fmt.Println(format(gather(), sel, all))
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "uname: %s\nTry 'uname --help' for more information.\n", msg)
	os.Exit(1)
}
