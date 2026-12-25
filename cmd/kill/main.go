// kill - send a signal to a process (GNU style, Windows mapping).
package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

const usage = `Usage: kill [-s SIGNAL | -SIGNAL] PID...
  or:  kill -l [SIGNAL|EXITSTATUS]...
Send the given signal (default TERM) to each process PID.

  -s, --signal SIGNAL, -SIGNAL   signal name (TERM, SIGTERM, term) or number
  -n NUMBER                      signal number
      --group                    allow CTRL_BREAK fallback (see below)
  -l, --list [SIG]               list signal names, or convert name <-> number
      --help                     display this help and exit
      --version                  output version information and exit

Windows mapping:
  KILL (9)   TerminateProcess (exit code 137); cannot be caught.
  0          existence check only; nothing is sent.
  any other  graceful request: WM_CLOSE is posted to the process's top-level
  signal     windows. If it has none the process is NOT killed and an error
             is printed; use kill -9 to force termination.
  --group    additionally (as a fallback) send CTRL_BREAK to the console
             process group whose id equals PID. Opt-in because Windows may
             deliver it to the caller's own console group if PID is not a
             group leader.
Exit status: 0 if every PID succeeded, 1 otherwise.
`

var signals = []struct {
	name string
	num  int
}{
	{"HUP", 1}, {"INT", 2}, {"QUIT", 3}, {"ILL", 4}, {"TRAP", 5}, {"ABRT", 6},
	{"BUS", 7}, {"FPE", 8}, {"KILL", 9}, {"USR1", 10}, {"SEGV", 11}, {"USR2", 12},
	{"PIPE", 13}, {"ALRM", 14}, {"TERM", 15},
}

func sigNum(s string) (int, bool) {
	if n, err := strconv.Atoi(s); err == nil {
		if n >= 0 && n <= 64 {
			return n, true
		}
		return 0, false
	}
	u := strings.ToUpper(s)
	u = strings.TrimPrefix(u, "SIG")
	for _, sg := range signals {
		if sg.name == u {
			return sg.num, true
		}
	}
	return 0, false
}

func sigName(n int) string {
	for _, sg := range signals {
		if sg.num == n {
			return sg.name
		}
	}
	return ""
}

func main() {
	sig := 15
	useGroup := false
	var pids []string
	args := os.Args[1:]

	setSig := func(s string) {
		n, ok := sigNum(s)
		if !ok {
			fmt.Fprintf(os.Stderr, "kill: %s: invalid signal specification\n", s)
			os.Exit(1)
		}
		sig = n
	}
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "--":
			pids = append(pids, args...)
			args = nil
		case arg == "--group":
			useGroup = true
		case arg == "--help":
			fmt.Print(usage)
			return
		case arg == "--version":
			fmt.Println("kill (wintools) 0.1")
			return
		case arg == "-l" || arg == "--list" || arg == "-L":
			list(append(args, pids...))
			return
		case arg == "-s" || arg == "--signal" || arg == "-n":
			if len(args) == 0 {
				fatal(fmt.Sprintf("option requires an argument -- '%s'", strings.TrimLeft(arg, "-")))
			}
			setSig(args[0])
			args = args[1:]
		case strings.HasPrefix(arg, "--signal="):
			setSig(strings.TrimPrefix(arg, "--signal="))
		case strings.HasPrefix(arg, "-") && len(arg) > 1 && len(pids) == 0:
			setSig(arg[1:])
		default:
			pids = append(pids, arg)
		}
	}
	if len(pids) == 0 {
		fatal("usage: kill [-s sigspec | -n signum | -sigspec] pid... | kill -l [sigspec]")
	}
	status := 0
	for _, p := range pids {
		// Parse as 32-bit: a wider value would be truncated by uint32() and
		// could signal an unrelated process.
		pid, err := strconv.ParseInt(p, 10, 64)
		if err != nil || pid <= 0 || pid > 0xFFFFFFFF {
			fmt.Fprintf(os.Stderr, "kill: %s: arguments must be process IDs\n", p)
			status = 1
			continue
		}
		if err := send(uint32(pid), sig, useGroup); err != nil {
			fmt.Fprintf(os.Stderr, "kill: (%d) - %s\n", pid, err)
			status = 1
		}
	}
	os.Exit(status)
}

func fatal(msg string) {
	fmt.Fprintf(os.Stderr, "kill: %s\n", msg)
	os.Exit(1)
}

func list(args []string) {
	if len(args) == 0 {
		for i, sg := range signals {
			fmt.Printf("%2d) SIG%-5s", sg.num, sg.name)
			if (i+1)%5 == 0 || i == len(signals)-1 {
				fmt.Println()
			} else {
				fmt.Print(" ")
			}
		}
		return
	}
	status := 0
	for _, a := range args {
		if n, err := strconv.Atoi(a); err == nil {
			if n > 128 {
				n -= 128
			}
			if nm := sigName(n); nm != "" {
				fmt.Println(nm)
				continue
			}
		} else if n, ok := sigNum(a); ok {
			fmt.Println(n)
			continue
		}
		fmt.Fprintf(os.Stderr, "kill: %s: invalid signal specification\n", a)
		status = 1
	}
	os.Exit(status)
}

var (
	user32                       = syscall.NewLazyDLL("user32.dll")
	kernel32                     = syscall.NewLazyDLL("kernel32.dll")
	procEnumWindows              = user32.NewProc("EnumWindows")
	procGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	procPostMessage              = user32.NewProc("PostMessageW")
	procGenerateConsoleCtrlEvent = kernel32.NewProc("GenerateConsoleCtrlEvent")
	procGetExitCodeProcess       = kernel32.NewProc("GetExitCodeProcess")
)

const (
	processTerminate        = 0x0001
	processQueryLimitedInfo = 0x1000
	stillActive             = 259
	wmClose                 = 0x0010
	ctrlBreakEvent          = 1
	errInvalidParameter     = syscall.Errno(87)
)

func errText(err error) string {
	if en, ok := err.(syscall.Errno); ok {
		switch en {
		case syscall.ERROR_ACCESS_DENIED:
			return "Operation not permitted"
		case errInvalidParameter:
			return "No such process"
		}
	}
	return err.Error()
}

func send(pid uint32, sig int, group bool) error {
	switch sig {
	case 0:
		h, err := syscall.OpenProcess(processQueryLimitedInfo, false, pid)
		if err != nil {
			return fmt.Errorf("%s", errText(err))
		}
		defer syscall.CloseHandle(h)
		var code uint32
		r, _, e := procGetExitCodeProcess.Call(uintptr(h), uintptr(unsafe.Pointer(&code)))
		if r == 0 {
			return fmt.Errorf("%s", errText(e))
		}
		if code != stillActive {
			return fmt.Errorf("No such process")
		}
		return nil
	case 9:
		h, err := syscall.OpenProcess(processTerminate, false, pid)
		if err != nil {
			return fmt.Errorf("%s", errText(err))
		}
		defer syscall.CloseHandle(h)
		if err := syscall.TerminateProcess(h, 137); err != nil {
			return fmt.Errorf("%s", errText(err))
		}
		return nil
	}
	// Graceful: check the process exists first for a proper error.
	if err := send(pid, 0, false); err != nil {
		return err
	}
	if closeWindows(pid) > 0 {
		return nil
	}
	if group {
		if r, _, _ := procGenerateConsoleCtrlEvent.Call(ctrlBreakEvent, uintptr(pid)); r != 0 {
			return nil
		}
	}
	name := sigName(sig)
	if name == "" {
		name = strconv.Itoa(sig)
	}
	return fmt.Errorf("cannot deliver SIG%s gracefully (process has no window); use kill -9 to terminate", name)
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
