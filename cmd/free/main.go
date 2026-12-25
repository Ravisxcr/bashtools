// free - display the amount of free and used memory (procps-ng style).
package main

import (
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const usage = `Usage: free [OPTION]...
Display the amount of free and used memory in the system.

  -b, --bytes         show output in bytes
      --kilo          show output in kilobytes (1000)
      --mega          show output in megabytes (1000^2)
      --giga          show output in gigabytes (1000^3)
      --tera          show output in terabytes (1000^4)
      --peta          show output in petabytes (1000^5)
  -k, --kibi          show output in kibibytes (default)
  -m, --mebi          show output in mebibytes
  -g, --gibi          show output in gibibytes
      --tebi          show output in tebibytes
      --pebi          show output in pebibytes
  -h, --human         show human-readable output (B, Ki, Mi, Gi, ...)
      --si            use powers of 1000 not 1024 (also for -k/-m/-g/-h)
  -l, --lohi          show detailed low and high memory statistics
  -t, --total         show total for RAM + swap
  -v, --committed     show committed memory (commit charge) line
  -s N, --seconds=N   repeat printing every N seconds (fractions allowed)
  -c N, --count=N     repeat printing N times, then exit
  -w, --wide          wide output (separate buffers and cache columns)
      --help          display this help and exit
  -V, --version       output version information and exit

Windows mapping:
  Mem total       installed physical memory usable by Windows
  Mem available   available physical memory (free + standby lists)
  Mem used        total - available
  Mem buff/cache  system file cache (GetPerformanceInfo SystemCache *
                  PageSize), clamped to available; "buffers" is always 0
  Mem free        available - buff/cache (never below 0)
  Mem shared      always 0 (not tracked separately on Windows)
  Swap total      page file part of the commit limit:
                  commit limit - physical memory
  Swap used       commit charge beyond physical memory in use:
                  (commit charge - used physical memory), within [0, total]
  Swap free       Swap total - Swap used
  Comm (-v)       commit limit, commit charge, limit - charge
  Low/High (-l)   all memory is "low" memory; High is always 0
So used + free + buff/cache equals total.
`

// stats holds memory figures in bytes.
type stats struct {
	memTotal, memUsed, memFree, shared, buffers, cache, avail uint64
	swapTotal, swapUsed, swapFree                             uint64
	commitLimit, commitTotal                                  uint64
}

type options struct {
	exp      int  // unit exponent: 0 bytes, 1 kilo, 2 mega ...
	si       bool // powers of 1000
	human    bool
	lohi     bool
	total    bool
	commit   bool
	wide     bool
	interval time.Duration
	repeat   bool // -s given
	count    int  // 0 = unlimited (or once if !repeat)
}

func main() {
	o, err := parseArgs(os.Args[1:])
	if err != nil {
		if err == errHelp {
			fmt.Print(usage)
			return
		}
		if err == errVersion {
			fmt.Println("free (wintools) 0.1")
			return
		}
		fmt.Fprintf(os.Stderr, "free: %s\nTry 'free --help' for more information.\n", err)
		os.Exit(1)
	}
	n := 0
	for {
		st, err := read()
		if err != nil {
			fmt.Fprintf(os.Stderr, "free: cannot read memory information: %v\n", err)
			os.Exit(1)
		}
		fmt.Print(format(st, o))
		n++
		if !o.repeat && o.count == 0 || o.count > 0 && n >= o.count {
			return
		}
		fmt.Println()
		time.Sleep(o.interval)
	}
}

type parseErr string

func (e parseErr) Error() string { return string(e) }

var (
	errHelp    = parseErr("help")
	errVersion = parseErr("version")
)

func parseArgs(args []string) (options, error) {
	o := options{exp: 1, interval: time.Second}
	setSeconds := func(v string) error {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f < 0 || math.IsInf(f, 0) || math.IsNaN(f) || f > 1e7 {
			return parseErr(fmt.Sprintf("seconds argument '%s' failed", v))
		}
		o.interval = time.Duration(f * float64(time.Second))
		o.repeat = true
		return nil
	}
	setCount := func(v string) error {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return parseErr(fmt.Sprintf("failed to parse count argument: '%s'", v))
		}
		o.count = n
		return nil
	}
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "--":
			if len(args) > 0 {
				return o, parseErr(fmt.Sprintf("extra operand '%s'", args[0]))
			}
		case !strings.HasPrefix(arg, "-") || arg == "-":
			return o, parseErr(fmt.Sprintf("extra operand '%s'", arg))
		case strings.HasPrefix(arg, "--"):
			name, val, hasVal := strings.Cut(arg[2:], "=")
			need := func() (string, error) {
				if hasVal {
					return val, nil
				}
				if len(args) == 0 {
					return "", parseErr(fmt.Sprintf("option '--%s' requires an argument", name))
				}
				v := args[0]
				args = args[1:]
				return v, nil
			}
			if hasVal && name != "seconds" && name != "count" {
				return o, parseErr(fmt.Sprintf("option '--%s' doesn't allow an argument", name))
			}
			switch name {
			case "bytes":
				o.exp, o.human = 0, false
			case "kilo", "mega", "giga", "tera", "peta":
				o.exp, o.si, o.human = map[string]int{"kilo": 1, "mega": 2, "giga": 3, "tera": 4, "peta": 5}[name], true, false
			case "kibi", "mebi", "gibi", "tebi", "pebi":
				o.exp, o.human = map[string]int{"kibi": 1, "mebi": 2, "gibi": 3, "tebi": 4, "pebi": 5}[name], false
			case "human":
				o.human = true
			case "si":
				o.si = true
			case "lohi":
				o.lohi = true
			case "total":
				o.total = true
			case "committed":
				o.commit = true
			case "wide":
				o.wide = true
			case "seconds", "count":
				v, err := need()
				if err == nil {
					if name == "seconds" {
						err = setSeconds(v)
					} else {
						err = setCount(v)
					}
				}
				if err != nil {
					return o, err
				}
			case "help":
				return o, errHelp
			case "version":
				return o, errVersion
			default:
				return o, parseErr(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			short := arg[1:]
			for i := 0; i < len(short); i++ {
				ch := short[i]
				switch ch {
				case 'b':
					o.exp, o.human = 0, false
				case 'k':
					o.exp, o.human = 1, false
				case 'm':
					o.exp, o.human = 2, false
				case 'g':
					o.exp, o.human = 3, false
				case 'h':
					o.human = true
				case 'l':
					o.lohi = true
				case 't':
					o.total = true
				case 'v':
					o.commit = true
				case 'w':
					o.wide = true
				case 'V':
					return o, errVersion
				case 's', 'c':
					v := short[i+1:]
					i = len(short)
					if v == "" {
						if len(args) == 0 {
							return o, parseErr(fmt.Sprintf("option requires an argument -- '%c'", ch))
						}
						v, args = args[0], args[1:]
					}
					var err error
					if ch == 's' {
						err = setSeconds(v)
					} else {
						err = setCount(v)
					}
					if err != nil {
						return o, err
					}
				default:
					return o, parseErr(fmt.Sprintf("invalid option -- '%c'", ch))
				}
			}
		}
	}
	return o, nil
}

// ---- formatting (pure) ----

// scale formats a byte count for the chosen unit.
func scale(b uint64, o options) string {
	base := 1024.0
	if o.si {
		base = 1000
	}
	if o.human {
		return human(b, o.si)
	}
	if o.exp == 0 {
		return strconv.FormatUint(b, 10)
	}
	if !o.si {
		return strconv.FormatUint(b>>(10*uint(o.exp)), 10)
	}
	return strconv.FormatUint(uint64(float64(b)/math.Pow(base, float64(o.exp))), 10)
}

// human formats like procps: 512B, 7.5Gi, 15Gi (or K/M/G with si).
func human(b uint64, si bool) string {
	base := 1024.0
	units := []string{"Ki", "Mi", "Gi", "Ti", "Pi", "Ei"}
	if si {
		base = 1000
		units = []string{"K", "M", "G", "T", "P", "E"}
	}
	if float64(b) < base {
		return strconv.FormatUint(b, 10) + "B"
	}
	v := float64(b)
	for _, u := range units {
		v /= base
		if v < 10 {
			return fmt.Sprintf("%.1f%s", math.Floor(v*10+0.5)/10, u)
		}
		if v < base-0.5 {
			return fmt.Sprintf("%.0f%s", v, u)
		}
	}
	return fmt.Sprintf("%.0f%s", v, units[len(units)-1])
}

func row(label string, cols []string) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "%-8s", label)
	for _, c := range cols {
		fmt.Fprintf(&sb, " %11s", c)
	}
	return strings.TrimRight(sb.String(), " ") + "\n"
}

// format renders one report.
func format(s stats, o options) string {
	f := func(v uint64) string { return scale(v, o) }
	var sb strings.Builder
	if o.wide {
		sb.WriteString(row("", []string{"total", "used", "free", "shared", "buffers", "cache", "available"}))
		sb.WriteString(row("Mem:", []string{f(s.memTotal), f(s.memUsed), f(s.memFree), f(s.shared), f(s.buffers), f(s.cache), f(s.avail)}))
	} else {
		sb.WriteString(row("", []string{"total", "used", "free", "shared", "buff/cache", "available"}))
		sb.WriteString(row("Mem:", []string{f(s.memTotal), f(s.memUsed), f(s.memFree), f(s.shared), f(s.buffers + s.cache), f(s.avail)}))
	}
	if o.lohi {
		sb.WriteString(row("Low:", []string{f(s.memTotal), f(s.memUsed), f(s.memFree + s.buffers + s.cache)}))
		sb.WriteString(row("High:", []string{f(0), f(0), f(0)}))
	}
	sb.WriteString(row("Swap:", []string{f(s.swapTotal), f(s.swapUsed), f(s.swapFree)}))
	if o.total {
		sb.WriteString(row("Total:", []string{f(s.memTotal + s.swapTotal), f(s.memUsed + s.swapUsed), f(s.memFree + s.swapFree)}))
	}
	if o.commit {
		sb.WriteString(row("Comm:", []string{f(s.commitLimit), f(s.commitTotal), f(sub(s.commitLimit, s.commitTotal))}))
	}
	return sb.String()
}

func sub(a, b uint64) uint64 {
	if a < b {
		return 0
	}
	return a - b
}

func minU(a, b uint64) uint64 {
	if a < b {
		return a
	}
	return b
}

// compute derives the reported figures from raw Windows counters (bytes).
func compute(totalPhys, availPhys, commitLimit, commitTotal, systemCache uint64) stats {
	var s stats
	s.memTotal = totalPhys
	s.avail = minU(availPhys, totalPhys)
	s.memUsed = s.memTotal - s.avail
	s.cache = minU(systemCache, s.avail)
	s.memFree = s.avail - s.cache
	s.swapTotal = sub(commitLimit, totalPhys)
	s.swapUsed = minU(sub(commitTotal, s.memUsed), s.swapTotal)
	s.swapFree = s.swapTotal - s.swapUsed
	s.commitLimit, s.commitTotal = commitLimit, commitTotal
	return s
}

// ---- Windows data ----

var (
	kernel32                  = syscall.NewLazyDLL("kernel32.dll")
	procGlobalMemoryStatusEx  = kernel32.NewProc("GlobalMemoryStatusEx")
	procK32GetPerformanceInfo = kernel32.NewProc("K32GetPerformanceInfo")
)

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys, AvailPhys uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

type performanceInfo struct {
	Cb                uint32
	CommitTotal       uintptr
	CommitLimit       uintptr
	CommitPeak        uintptr
	PhysicalTotal     uintptr
	PhysicalAvailable uintptr
	SystemCache       uintptr
	KernelTotal       uintptr
	KernelPaged       uintptr
	KernelNonpaged    uintptr
	PageSize          uintptr
	HandleCount       uint32
	ProcessCount      uint32
	ThreadCount       uint32
}

func read() (stats, error) {
	var ms memoryStatusEx
	ms.Length = uint32(unsafe.Sizeof(ms))
	if r, _, err := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&ms))); r == 0 {
		return stats{}, err
	}
	commitLimit := ms.TotalPageFile
	commitTotal := ms.TotalPageFile - minU(ms.AvailPageFile, ms.TotalPageFile)
	var cache uint64
	var pi performanceInfo
	pi.Cb = uint32(unsafe.Sizeof(pi))
	if procK32GetPerformanceInfo.Find() == nil {
		if r, _, _ := procK32GetPerformanceInfo.Call(uintptr(unsafe.Pointer(&pi)), uintptr(pi.Cb)); r != 0 {
			ps := uint64(pi.PageSize)
			cache = uint64(pi.SystemCache) * ps
		}
	}
	return compute(ms.TotalPhys, ms.AvailPhys, commitLimit, commitTotal, cache), nil
}
