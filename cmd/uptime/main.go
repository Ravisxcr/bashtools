// uptime - tell how long the system has been running (procps style).
package main

import (
	"fmt"
	"os"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"wintools/internal/proc"
)

const usage = `Usage: uptime [OPTION]...
Print the current time, how long the system has been running, the number of
logged-in users and the system load averages.

  -p, --pretty   show uptime in pretty format
  -s, --since    system up since, in yyyy-mm-dd HH:MM:SS format
  -h, --help     display this help and exit
  -V, --version  output version information and exit

Windows notes: uptime is measured with GetTickCount64 and includes time spent
in sleep/hibernation on some systems; with Fast Startup enabled a "shutdown"
does not reset it. Users are the Remote Desktop / console sessions with a
signed-in user (WTSEnumerateSessions). Windows keeps no load average, so the
three load figures are always printed as 0.00 to keep the GNU line format.
`

// line formats the default procps line.
func line(now time.Time, up time.Duration, users int) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, " %s up ", now.Format("15:04:05"))
	m := int(up / time.Minute)
	days, hours, mins := m/1440, m/60%24, m%60
	if days > 0 {
		s := "s"
		if days == 1 {
			s = ""
		}
		fmt.Fprintf(&sb, "%d day%s, ", days, s)
	}
	if hours > 0 {
		fmt.Fprintf(&sb, "%2d:%02d, ", hours, mins)
	} else {
		fmt.Fprintf(&sb, "%d min, ", mins)
	}
	s := "s"
	if users == 1 {
		s = ""
	}
	fmt.Fprintf(&sb, "%2d user%s, ", users, s)
	sb.WriteString(" load average: 0.00, 0.00, 0.00")
	return sb.String()
}

// pretty formats like "up 1 week, 2 days, 3 hours, 1 minute".
func pretty(up time.Duration) string {
	m := int64(up / time.Minute)
	parts := []struct {
		n    int64
		unit string
	}{
		{m / (365 * 1440), "year"},
		{m % (365 * 1440) / (7 * 1440), "week"},
		{m % (365 * 1440) % (7 * 1440) / 1440, "day"},
		{m / 60 % 24, "hour"},
		{m % 60, "minute"},
	}
	var out []string
	for _, p := range parts {
		if p.n == 0 {
			continue
		}
		s := fmt.Sprintf("%d %s", p.n, p.unit)
		if p.n != 1 {
			s += "s"
		}
		out = append(out, s)
	}
	if len(out) == 0 {
		return "up 0 minutes"
	}
	return "up " + strings.Join(out, ", ")
}

// since formats the boot time.
func since(now time.Time, up time.Duration) string {
	return now.Add(-up).Truncate(time.Second).Format("2006-01-02 15:04:05")
}

var (
	wtsapi32                       = syscall.NewLazyDLL("wtsapi32.dll")
	procWTSEnumerateSessions       = wtsapi32.NewProc("WTSEnumerateSessionsW")
	procWTSQuerySessionInformation = wtsapi32.NewProc("WTSQuerySessionInformationW")
	procWTSFreeMemory              = wtsapi32.NewProc("WTSFreeMemory")
)

type wtsSessionInfo struct {
	SessionID  uint32
	WinStation *uint16
	State      uint32
}

const wtsUserName = 5

// countUsers returns the number of sessions with a signed-in user.
func countUsers() int {
	if procWTSEnumerateSessions.Find() != nil {
		return 0
	}
	var info *wtsSessionInfo
	var n uint32
	if r, _, _ := procWTSEnumerateSessions.Call(0, 0, 1, uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&n))); r == 0 {
		return 0
	}
	defer procWTSFreeMemory.Call(uintptr(unsafe.Pointer(info)))
	sessions := unsafe.Slice(info, n)
	users := 0
	for _, s := range sessions {
		var buf *uint16
		var size uint32
		if r, _, _ := procWTSQuerySessionInformation.Call(0, uintptr(s.SessionID), wtsUserName,
			uintptr(unsafe.Pointer(&buf)), uintptr(unsafe.Pointer(&size))); r == 0 || buf == nil {
			continue
		}
		name := syscall.UTF16ToString(unsafe.Slice(buf, size/2))
		procWTSFreeMemory.Call(uintptr(unsafe.Pointer(buf)))
		if name != "" {
			users++
		}
	}
	return users
}

func main() {
	mode := ""
	args := os.Args[1:]
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "--":
			if len(args) > 0 {
				fatalUsage(fmt.Sprintf("extra operand '%s'", args[0]))
			}
		case arg == "--pretty":
			mode = "p"
		case arg == "--since":
			mode = "s"
		case arg == "--help":
			fmt.Print(usage)
			return
		case arg == "--version":
			fmt.Println("uptime (wintools) 0.1")
			return
		case strings.HasPrefix(arg, "--"):
			fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
		case strings.HasPrefix(arg, "-") && arg != "-":
			for i := 1; i < len(arg); i++ {
				switch arg[i] {
				case 'p':
					mode = "p"
				case 's':
					mode = "s"
				case 'h':
					fmt.Print(usage)
					return
				case 'V':
					fmt.Println("uptime (wintools) 0.1")
					return
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", arg[i]))
				}
			}
		default:
			fatalUsage(fmt.Sprintf("extra operand '%s'", arg))
		}
	}
	now, up := time.Now(), proc.Uptime()
	switch mode {
	case "p":
		fmt.Println(pretty(up))
	case "s":
		fmt.Println(since(now, up))
	default:
		fmt.Println(line(now, up, countUsers()))
	}
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "uptime: %s\nTry 'uptime --help' for more information.\n", msg)
	os.Exit(1)
}
