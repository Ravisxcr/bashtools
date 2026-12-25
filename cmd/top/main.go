// top - display processes with live CPU and memory use (procps style).
package main

import (
	"bytes"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"wintools/internal/proc"
)

const usage = `Usage: top [OPTION]...
Display a live, refreshing list of processes with CPU and memory use.

  -b, --batch           batch mode: no screen control, for piping/redirecting
                        (also used automatically when stdout is not a console)
  -d, --delay=SECS      delay between updates (default 3; fractions allowed)
  -n, --iterations=N    exit after N updates (default: run until quit)
  -p, --pid=PID[,...]   monitor only these process IDs
  -u, --user=USER[,...] monitor only processes owned by USER (wildcards ok)
  -o, --sort=FIELD      sort by FIELD: pid ppid user name cpu(%CPU) time mem
                        vsz threads start. Numeric fields sort descending,
                        pid/name/user ascending; prefix '-' to reverse.
                        Default: cpu.
  -I, --irix            per-core %CPU: 100% is one core, so a multithreaded
                        process can exceed 100 (default: 100% is all cores)
      --help            display this help and exit
      --version         output version information and exit

%CPU is the process CPU time used between two samples divided by elapsed
time and the number of CPUs. The first screen is based on a short initial
sample. Details of processes that cannot be opened are left blank.

Interactive keys (when on a console):
  q        quit                       space/Enter  refresh now
  c m p n  sort by CPU / MEM / PID / name        t  sort by CPU time
  k        kill a PID (asks for confirmation; TerminateProcess)
Ctrl+C also quits; the console mode is restored on exit.
`

// ---- formatting (pure) ----

const (
	rowFmt = "%7s %-12s %6s %5s %7s %4s %10s %s"
)

type view struct {
	now      time.Time
	uptime   time.Duration
	nproc    int
	nthreads int
	cpu      proc.CPUUsage
	ncpu     int
	mem      proc.MemStatus
	procs    []proc.Info
	sortName string
	status   string
}

func trunc(s string, n int) string {
	r := []rune(s)
	if n >= 0 && len(r) > n {
		return string(r[:n])
	}
	return s
}

func formatHeader(v *view) []string {
	memPct := 0.0
	if v.mem.Total > 0 {
		memPct = float64(v.mem.Used()) / float64(v.mem.Total) * 100
	}
	return []string{
		fmt.Sprintf("top - %s up %s,  %d processes, %d threads",
			v.now.Format("15:04:05"), proc.FormatUptime(v.uptime), v.nproc, v.nthreads),
		fmt.Sprintf("CPU: %.1f%% total (%.1f us, %.1f sy, %.1f id), %d cores",
			v.cpu.Busy, v.cpu.User, v.cpu.System, v.cpu.Idle, v.ncpu),
		fmt.Sprintf("Mem: %s used / %s total (%.1f%%), %s available",
			proc.FormatSize(v.mem.Used()), proc.FormatSize(v.mem.Total), memPct, proc.FormatSize(v.mem.Avail)),
		v.status,
	}
}

func formatColumns() string {
	return fmt.Sprintf(rowFmt, "PID", "USER", "%CPU", "%MEM", "RSS", "THR", "TIME+", "NAME")
}

func formatRow(p *proc.Info, totalMem uint64) string {
	cpu, mem, rss, tm := "", "", "", ""
	if p.Access {
		cpu = fmt.Sprintf("%.1f", p.CPUPct)
		if totalMem > 0 {
			mem = fmt.Sprintf("%.1f", float64(p.WorkingSet)/float64(totalMem)*100)
		}
		rss = proc.FormatSize(p.WorkingSet)
		tm = proc.FormatTimePlus(p.CPUTime)
	}
	return fmt.Sprintf(rowFmt, strconv.Itoa(int(p.PID)), trunc(p.User, 12), cpu, mem, rss,
		strconv.Itoa(int(p.Threads)), tm, p.Name)
}

// frame renders the view as lines. maxRows < 0 means unlimited.
func frame(v *view, maxRows int) []string {
	lines := formatHeader(v)
	lines = append(lines, formatColumns())
	rows := v.procs
	if maxRows >= 0 && len(rows) > maxRows {
		rows = rows[:maxRows]
	}
	for i := range rows {
		lines = append(lines, formatRow(&rows[i], v.mem.Total))
	}
	return lines
}

// ---- sampling ----

type prevSample struct {
	cpu   time.Duration
	start time.Time
}

type sampler struct {
	prev    map[uint32]prevSample
	at      time.Time
	cpu     proc.CPUTimes
	ncpu    int
	irix    bool
	usage   proc.CPUUsage
	started bool
}

// sample takes a new snapshot and fills in CPUPct from the previous one.
func (s *sampler) sample() ([]proc.Info, error) {
	list, err := proc.List()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	elapsed := now.Sub(s.at)
	next := make(map[uint32]prevSample, len(list))
	for i := range list {
		p := &list[i]
		if p.Access {
			if old, ok := s.prev[p.PID]; ok && old.start.Equal(p.Start) {
				p.CPUPct = proc.CPUPercent(old.cpu, p.CPUTime, elapsed, s.ncpu, s.irix)
			}
			next[p.PID] = prevSample{p.CPUTime, p.Start}
		}
	}
	if cpu, err := proc.SystemTimes(); err == nil {
		if s.started {
			s.usage = proc.CPUUsageBetween(s.cpu, cpu)
		}
		s.cpu = cpu
	}
	s.prev, s.at, s.started = next, now, true
	return list, nil
}

// ---- console ----

var (
	kernel32                       = syscall.NewLazyDLL("kernel32.dll")
	procSetConsoleMode             = kernel32.NewProc("SetConsoleMode")
	procGetConsoleScreenBufferInfo = kernel32.NewProc("GetConsoleScreenBufferInfo")
)

const (
	enableProcessedInput = 0x0001
	enableLineInput      = 0x0002
	enableEchoInput      = 0x0004
	enableVTProcessing   = 0x0004 // output flag
	processTerminate     = 0x0001
	defaultW, defaultH   = 80, 25
)

func setMode(h syscall.Handle, m uint32) bool {
	r, _, _ := procSetConsoleMode.Call(uintptr(h), uintptr(m))
	return r != 0
}

func consoleSize() (w, h int) {
	var info struct {
		SizeX, SizeY, CurX, CurY int16
		Attr                     uint16
		Left, Top, Right, Bottom int16
		MaxX, MaxY               int16
	}
	r, _, _ := procGetConsoleScreenBufferInfo.Call(uintptr(syscall.Stdout), uintptr(unsafe.Pointer(&info)))
	if r == 0 {
		return defaultW, defaultH
	}
	w, h = int(info.Right-info.Left)+1, int(info.Bottom-info.Top)+1
	if w < 20 || h < 6 {
		return defaultW, defaultH
	}
	return w, h
}

func killPID(pid uint32) error {
	h, err := syscall.OpenProcess(processTerminate, false, pid)
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(h)
	return syscall.TerminateProcess(h, 137)
}

// ---- options ----

type options struct {
	batch      bool
	irix       bool
	delay      time.Duration
	iterations int
	filter     proc.Filter
	sort       []proc.SortKey
}

func fatal(msg string) {
	fmt.Fprintf(os.Stderr, "top: %s\n", msg)
	fmt.Fprintln(os.Stderr, "Try 'top --help' for more information.")
	os.Exit(1)
}

func defaultDesc(field string) bool {
	switch field {
	case "pcpu", "cpu", "rss", "vsz", "threads":
		return true
	}
	return false
}

func sortKeys(field string, reverse bool) []proc.SortKey {
	return []proc.SortKey{{Field: field, Desc: defaultDesc(field) != reverse}}
}

func parseSortOpt(v string) ([]proc.SortKey, error) {
	reverse := strings.HasPrefix(v, "-")
	f, ok := proc.CanonicalField(strings.TrimLeft(v, "+-"))
	if !ok {
		return nil, fmt.Errorf("unknown sort field: %q", v)
	}
	return sortKeys(f, reverse), nil
}

func parseArgs(args []string) options {
	o := options{delay: 3 * time.Second, sort: sortKeys("pcpu", false)}
	value := func(opt string) string {
		if len(args) == 0 {
			fatal(fmt.Sprintf("option requires an argument -- '%s'", opt))
		}
		v := args[0]
		args = args[1:]
		return v
	}
	apply := func(opt, v string) {
		switch opt {
		case "d":
			f, err := strconv.ParseFloat(v, 64)
			if err != nil || f <= 0 || f > 86400 {
				fatal(fmt.Sprintf("bad delay '%s'", v))
			}
			o.delay = time.Duration(f * float64(time.Second))
		case "n":
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				fatal(fmt.Sprintf("bad iteration count '%s'", v))
			}
			o.iterations = n
		case "p":
			pids, err := proc.ParsePIDs(v)
			if err != nil {
				fatal(err.Error())
			}
			o.filter.AddPIDs(pids)
		case "u":
			o.filter.Users = append(o.filter.Users, proc.SplitList(v)...)
		case "o":
			k, err := parseSortOpt(v)
			if err != nil {
				fatal(err.Error())
			}
			o.sort = k
		}
	}
	long := map[string]string{"delay": "d", "iterations": "n", "pid": "p", "user": "u", "sort": "o"}

	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "--help" || arg == "-h":
			fmt.Print(usage)
			os.Exit(0)
		case arg == "--version" || arg == "-V":
			fmt.Println("top (wintools) 0.1")
			os.Exit(0)
		case arg == "--batch":
			o.batch = true
		case arg == "--irix":
			o.irix = true
		case strings.HasPrefix(arg, "--"):
			name, v, hasV := strings.Cut(arg[2:], "=")
			short, ok := long[name]
			if !ok {
				fatal(fmt.Sprintf("unrecognized option '%s'", arg))
			}
			if !hasV {
				v = value(name)
			}
			apply(short, v)
		case strings.HasPrefix(arg, "-") && len(arg) > 1:
			cl := arg[1:]
			for i := 0; i < len(cl); i++ {
				switch c := cl[i]; c {
				case 'b':
					o.batch = true
				case 'I':
					o.irix = true
				case 'd', 'n', 'p', 'u', 'o':
					v := cl[i+1:]
					if v == "" {
						v = value(string(c))
					}
					apply(string(c), v)
					i = len(cl)
				default:
					fatal(fmt.Sprintf("invalid option -- '%c'", c))
				}
			}
		default:
			fatal(fmt.Sprintf("unexpected argument '%s'", arg))
		}
	}
	return o
}

// ---- main loop ----

func main() {
	o := parseArgs(os.Args[1:])
	os.Exit(run(o))
}

type action int

const (
	actNone action = iota
	actQuit
	actResample
	actRedraw
)

func run(o options) int {
	var outMode uint32
	stdoutConsole := syscall.GetConsoleMode(syscall.Stdout, &outMode) == nil
	var inMode uint32
	stdinConsole := syscall.GetConsoleMode(syscall.Stdin, &inMode) == nil

	live := !o.batch && stdoutConsole
	if live {
		if !setMode(syscall.Stdout, outMode|enableVTProcessing) {
			live = false // cannot render escape sequences
		}
	}
	var keys chan byte
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)

	if live {
		defer setMode(syscall.Stdout, outMode)
		os.Stdout.WriteString("\x1b[?1049h\x1b[?25l")
		defer os.Stdout.WriteString("\x1b[?25h\x1b[?1049l")
		if stdinConsole && setMode(syscall.Stdin, (inMode&^(enableLineInput|enableEchoInput))|enableProcessedInput) {
			defer setMode(syscall.Stdin, inMode)
			keys = make(chan byte, 16)
			go func() {
				buf := make([]byte, 1)
				for {
					if n, err := os.Stdin.Read(buf); n == 1 {
						keys <- buf[0]
					} else if err != nil {
						return
					}
				}
			}()
		}
	}

	s := &sampler{ncpu: proc.NumCPU(), irix: o.irix}
	if _, err := s.sample(); err != nil {
		fmt.Fprintf(os.Stderr, "top: cannot enumerate processes: %v\n", err)
		return 1
	}
	first := o.delay
	if first > 500*time.Millisecond {
		first = 500 * time.Millisecond
	}
	select {
	case <-time.After(first):
	case <-sig:
		return 130
	}

	sortBy := o.sort
	status := ""
	var all []proc.Info
	render := func(i int) {
		v := &view{
			now: time.Now(), uptime: proc.Uptime(), nproc: len(all), ncpu: s.ncpu,
			cpu: s.usage, sortName: sortBy[0].Field, status: status,
		}
		v.mem, _ = proc.Memory()
		for k := range all {
			v.nthreads += int(all[k].Threads)
		}
		v.procs = o.filter.Apply(append([]proc.Info(nil), all...))
		proc.Sort(v.procs, sortBy)
		if !live {
			if i > 1 {
				fmt.Println()
			}
			fmt.Print(strings.Join(frame(v, -1), "\n") + "\n")
			return
		}
		if v.status == "" {
			v.status = "q quit | c cpu m mem p pid n name t time | space refresh | k kill | sort: " + v.sortName
		}
		w, h := consoleSize()
		lines := frame(v, h-1-5)
		var out bytes.Buffer
		out.WriteString("\x1b[H")
		for n, l := range lines {
			l = trunc(l, w-1)
			if n == 4 {
				l = "\x1b[7m" + l + "\x1b[0m"
			}
			out.WriteString(l + "\x1b[K\n")
		}
		out.WriteString("\x1b[J")
		os.Stdout.Write(out.Bytes())
	}

	for i := 1; ; i++ {
		var err error
		if all, err = s.sample(); err != nil {
			fmt.Fprintf(os.Stderr, "top: cannot enumerate processes: %v\n", err)
			return 1
		}
		render(i)
		status = ""
		if o.iterations > 0 && i >= o.iterations {
			return 0
		}
		deadline := time.Now().Add(o.delay)
	wait:
		for {
			select {
			case <-sig:
				return 130
			case <-time.After(time.Until(deadline)):
				break wait
			case b := <-keys:
				switch handleKey(b, &sortBy, &status, all, keys, sig) {
				case actQuit:
					return 0
				case actResample:
					break wait
				case actRedraw:
					render(i)
					status = ""
				}
			}
		}
	}
}

func handleKey(b byte, sortBy *[]proc.SortKey, status *string, all []proc.Info, keys <-chan byte, sig <-chan os.Signal) action {
	switch b {
	case 'q', 'Q':
		return actQuit
	case 'c', 'C':
		*sortBy = sortKeys("pcpu", false)
	case 'm', 'M':
		*sortBy = sortKeys("rss", false)
	case 'p', 'P':
		*sortBy = sortKeys("pid", false)
	case 'n', 'N':
		*sortBy = sortKeys("name", false)
	case 't', 'T':
		*sortBy = sortKeys("cpu", false)
	case ' ', '\r', '\n':
		return actResample
	case 'k', 'K':
		*status = killPrompt(all, keys, sig)
		return actRedraw
	default:
		return actNone
	}
	return actRedraw
}

// prompt shows msg on the bottom console row and reads a line of input.
func prompt(msg string, keys <-chan byte, sig <-chan os.Signal) (string, bool) {
	_, h := consoleSize()
	var line []byte
	draw := func() {
		fmt.Fprintf(os.Stdout, "\x1b[%d;1H\x1b[K%s%s\x1b[?25h", h, msg, line)
	}
	draw()
	defer fmt.Fprintf(os.Stdout, "\x1b[%d;1H\x1b[K\x1b[?25l", h)
	for {
		select {
		case <-sig:
			return "", false
		case b := <-keys:
			switch {
			case b == '\r' || b == '\n':
				return string(line), true
			case b == 27:
				return "", false
			case b == 8 || b == 127:
				if len(line) > 0 {
					line = line[:len(line)-1]
				}
			case b >= 32 && b < 127:
				line = append(line, b)
			}
			draw()
		}
	}
}

func killPrompt(all []proc.Info, keys <-chan byte, sig <-chan os.Signal) string {
	if keys == nil {
		return "kill unavailable: no console input"
	}
	in, ok := prompt("PID to kill: ", keys, sig)
	if !ok || strings.TrimSpace(in) == "" {
		return "kill cancelled"
	}
	n, err := strconv.ParseUint(strings.TrimSpace(in), 10, 32)
	if err != nil {
		return fmt.Sprintf("invalid PID '%s'", strings.TrimSpace(in))
	}
	pid := uint32(n)
	if pid == 0 || pid == 4 || int(pid) == os.Getpid() {
		return fmt.Sprintf("refusing to kill PID %d", pid)
	}
	name := "?"
	for i := range all {
		if all[i].PID == pid {
			name = all[i].Name
		}
	}
	ans, ok := prompt(fmt.Sprintf("Kill PID %d (%s)? [y/N] ", pid, name), keys, sig)
	if !ok || !strings.HasPrefix(strings.ToLower(ans), "y") {
		return "kill cancelled"
	}
	if err := killPID(pid); err != nil {
		return fmt.Sprintf("cannot kill %d: %v", pid, err)
	}
	return fmt.Sprintf("killed PID %d (%s)", pid, name)
}
