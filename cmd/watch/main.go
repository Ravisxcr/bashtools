// watch - execute a program periodically, showing output full screen
// (procps style).
package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const usage = `Usage: watch [OPTION]... COMMAND
Run COMMAND repeatedly, displaying its output and errors full screen.

  -b, --beep               beep if the command has a non-zero exit
  -c, --color              accepted for compatibility (escape sequences in the
                           output are always passed through)
  -d, --differences[=permanent]
                           highlight changes between updates (=permanent:
                           highlight every position that has ever changed)
  -e, --errexit            exit if the command has a non-zero exit
  -g, --chgexit            exit when the output of the command changes
  -n, --interval=SECONDS   seconds to wait between updates (default 2,
                           minimum 0.1; fractions allowed; the WATCH_INTERVAL
                           environment variable sets the default)
  -p, --precise            attempt to run the command at precise intervals
  -q, --equexit=CYCLES     exit when the output does not change for CYCLES
                           consecutive updates
  -t, --no-title           turn off the header
  -x, --exec               run the command directly instead of via the shell
      --help               display this help and exit
  -v, --version            output version information and exit

COMMAND is run through "%ComSpec% /s /c" (cmd.exe); several arguments are
joined with spaces first, as with sh -c on Linux. With -x the first argument
is the program and the rest are passed as its arguments. Standard output and
standard error are both captured.

When standard output is a console the screen is cleared before each update
(alternate screen buffer) and the output is cut to the window height. When
it is not a console (a pipe or file) no escape sequences are written: each
update is appended, preceded by its header unless -t is given; -d and -b
then have no effect. Ctrl-C exits with status 0. With -e, watch prints a
message and, on a console, waits for a key press before exiting.

Exit status: 0 on Ctrl-C or a -g/-q exit, 1 for a usage error, 4 if the
command cannot be started, 8 for an -e exit.
`

type options struct {
	interval               time.Duration
	noTitle, chgExit       bool
	errExit, exec, precise bool
	diff, diffPerm, beep   bool
	equExit                int
	cmd                    []string
}

// parseInterval parses SECONDS as procps does: fractions allowed (also with
// a comma), minimum 0.1s.
func parseInterval(s string) (time.Duration, error) {
	f, err := strconv.ParseFloat(strings.Replace(strings.TrimSpace(s), ",", ".", 1), 64)
	if err != nil || f != f || f < 0 {
		return 0, fmt.Errorf("failed to parse argument: '%s'", s)
	}
	if f < 0.1 {
		f = 0.1
	}
	if f > 1e7 {
		f = 1e7
	}
	return time.Duration(f * float64(time.Second)), nil
}

func parseArgs(args []string) (options, error) {
	o := options{interval: 2 * time.Second}
	if v := os.Getenv("WATCH_INTERVAL"); v != "" {
		if d, err := parseInterval(v); err == nil {
			o.interval = d
		}
	}
	setInterval := func(v string) error {
		d, err := parseInterval(v)
		if err != nil {
			return err
		}
		o.interval = d
		return nil
	}
	setEqu := func(v string) error {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return fmt.Errorf("failed to parse argument: '%s'", v)
		}
		o.equExit = n
		return nil
	}
	for len(args) > 0 {
		arg := args[0]
		if arg == "--" {
			o.cmd = args[1:]
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			o.cmd = args
			break
		}
		args = args[1:]
		if strings.HasPrefix(arg, "--") {
			name, val, hasVal := strings.Cut(arg[2:], "=")
			need := func() (string, error) {
				if hasVal {
					return val, nil
				}
				if len(args) == 0 {
					return "", usageError(fmt.Sprintf("option '--%s' requires an argument", name))
				}
				v := args[0]
				args = args[1:]
				return v, nil
			}
			var err error
			var v string
			switch name {
			case "beep":
				o.beep = true
			case "color", "no-color", "no-wrap":
			case "differences":
				o.diff = true
				if hasVal {
					if val != "permanent" && val != "" {
						return o, usageError(fmt.Sprintf("invalid argument '%s' for '--differences'", val))
					}
					o.diffPerm = val == "permanent"
				}
			case "errexit":
				o.errExit = true
			case "chgexit":
				o.chgExit = true
			case "interval":
				if v, err = need(); err == nil {
					err = setInterval(v)
				}
			case "precise":
				o.precise = true
			case "equexit":
				if v, err = need(); err == nil {
					err = setEqu(v)
				}
			case "no-title":
				o.noTitle = true
			case "exec":
				o.exec = true
			case "help":
				return o, errHelp
			case "version":
				return o, errVersion
			default:
				return o, usageError(fmt.Sprintf("unrecognized option '%s'", arg))
			}
			if err != nil {
				return o, err
			}
			continue
		}
		short := arg[1:]
		for i := 0; i < len(short); i++ {
			ch := short[i]
			value := func() (string, error) {
				v := short[i+1:]
				i = len(short)
				if v != "" {
					return v, nil
				}
				if len(args) == 0 {
					return "", usageError(fmt.Sprintf("option requires an argument -- '%c'", ch))
				}
				v = args[0]
				args = args[1:]
				return v, nil
			}
			var err error
			var v string
			switch ch {
			case 'b':
				o.beep = true
			case 'c', 'w':
			case 'd':
				o.diff = true
			case 'e':
				o.errExit = true
			case 'g':
				o.chgExit = true
			case 'p':
				o.precise = true
			case 't':
				o.noTitle = true
			case 'x':
				o.exec = true
			case 'h':
				return o, errHelp
			case 'v':
				return o, errVersion
			case 'n':
				if v, err = value(); err == nil {
					err = setInterval(v)
				}
			case 'q':
				if v, err = value(); err == nil {
					err = setEqu(v)
				}
			default:
				return o, usageError(fmt.Sprintf("invalid option -- '%c'", ch))
			}
			if err != nil {
				return o, err
			}
		}
	}
	if len(o.cmd) == 0 {
		return o, usageError("no command given")
	}
	return o, nil
}

type usageError string

func (e usageError) Error() string { return string(e) }

var (
	errHelp    = errors.New("help")
	errVersion = errors.New("version")
)

// formatInterval prints seconds with at least one decimal: 2.0, 0.5, 0.25.
func formatInterval(d time.Duration) string {
	s := strconv.FormatFloat(d.Seconds(), 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}

// header builds the title line: left part, then host and time pushed to
// the right edge of width when they fit.
func header(interval time.Duration, cmd, host string, now time.Time, width int) string {
	left := "Every " + formatInterval(interval) + "s: " + cmd
	right := host + ": " + now.Format("Mon Jan _2 15:04:05 2006")
	if room := width - len(right) - 2; room > 0 && len(left) > room {
		if room > 3 {
			left = left[:room-3] + "..."
		} else {
			left = left[:room]
		}
	}
	gap := width - len(left) - len(right)
	if gap < 2 {
		gap = 2
	}
	return left + strings.Repeat(" ", gap) + right
}

// highlight marks with reverse video the characters of cur that differ from
// prev at the same line and column. If perm is non-nil, positions that ever
// changed (recorded in perm) stay highlighted.
func highlight(prev, cur string, perm map[[2]int]bool) string {
	pl := strings.Split(prev, "\n")
	var sb strings.Builder
	for li, line := range strings.Split(cur, "\n") {
		if li > 0 {
			sb.WriteByte('\n')
		}
		var old []rune
		if li < len(pl) {
			old = []rune(pl[li])
		}
		on := false
		for ci, r := range []rune(line) {
			changed := ci >= len(old) || old[ci] != r
			if perm != nil {
				key := [2]int{li, ci}
				if changed {
					perm[key] = true
				}
				changed = perm[key]
			}
			if changed != on {
				if changed {
					sb.WriteString("\x1b[7m")
				} else {
					sb.WriteString("\x1b[0m")
				}
				on = changed
			}
			sb.WriteRune(r)
		}
		if on {
			sb.WriteString("\x1b[0m")
		}
	}
	return sb.String()
}

// clip keeps at most rows lines of s.
func clip(s string, rows int) string {
	if rows <= 0 {
		return ""
	}
	lines := strings.SplitAfter(s, "\n")
	if len(lines) > rows {
		lines = lines[:rows]
	}
	return strings.TrimSuffix(strings.Join(lines, ""), "\n")
}

// command builds the process for one run.
func command(o options) *exec.Cmd {
	if o.exec {
		return exec.Command(o.cmd[0], o.cmd[1:]...)
	}
	shell := os.Getenv("ComSpec")
	if shell == "" {
		shell = "cmd.exe"
	}
	c := exec.Command(shell)
	// /s: strip exactly the outer quotes we add, keep everything inside.
	c.SysProcAttr = &syscall.SysProcAttr{CmdLine: `"` + shell + `" /s /c "` + strings.Join(o.cmd, " ") + `"`}
	return c
}

type result struct {
	out  string
	code int
	err  error
}

func runOnce(o options, sig <-chan os.Signal) (result, bool) {
	c := command(o)
	var buf bytes.Buffer
	c.Stdout, c.Stderr = &buf, &buf
	if err := c.Start(); err != nil {
		return result{err: err}, false
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	select {
	case err := <-done:
		code := 0
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		} else if err != nil {
			return result{err: err}, false
		}
		return result{out: buf.String(), code: code}, false
	case <-sig:
		c.Process.Kill()
		<-done
		return result{}, true
	}
}

var (
	kernel32                       = syscall.NewLazyDLL("kernel32.dll")
	procSetConsoleMode             = kernel32.NewProc("SetConsoleMode")
	procGetConsoleScreenBufferInfo = kernel32.NewProc("GetConsoleScreenBufferInfo")
)

const (
	enableVTProcessing   = 0x0004
	enableLineInput      = 0x0002
	enableEchoInput      = 0x0004
	enableProcessedInput = 0x0001
)

func setMode(h syscall.Handle, mode uint32) bool {
	r, _, _ := procSetConsoleMode.Call(uintptr(h), uintptr(mode))
	return r != 0
}

// consoleSize returns the window size of the stdout console.
func consoleSize() (w, h int) {
	var info struct {
		size, cursor     [2]int16
		attr             uint16
		left, top, right int16
		bottom           int16
		max              [2]int16
	}
	if r, _, _ := procGetConsoleScreenBufferInfo.Call(uintptr(syscall.Stdout), uintptr(unsafe.Pointer(&info))); r == 0 {
		return 80, 24
	}
	return int(info.right-info.left) + 1, int(info.bottom-info.top) + 1
}

func pipeWidth() int {
	if n, err := strconv.Atoi(os.Getenv("COLUMNS")); err == nil && n > 0 {
		return n
	}
	return 80
}

func main() {
	o, err := parseArgs(os.Args[1:])
	switch {
	case err == errHelp:
		os.Stdout.WriteString(usage)
		return
	case err == errVersion:
		fmt.Println("watch (wintools) 0.1")
		return
	case err != nil:
		fmt.Fprintf(os.Stderr, "watch: %s\nTry 'watch --help' for more information.\n", err)
		os.Exit(1)
	}
	os.Exit(run(o))
}

func run(o options) int {
	var outMode uint32
	live := syscall.GetConsoleMode(syscall.Stdout, &outMode) == nil && setMode(syscall.Stdout, outMode|enableVTProcessing)
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)

	restore := func() {}
	if live {
		os.Stdout.WriteString("\x1b[?1049h\x1b[?25l")
		restore = func() {
			os.Stdout.WriteString("\x1b[?25h\x1b[?1049l")
			setMode(syscall.Stdout, outMode)
		}
	}
	host, _ := os.Hostname()
	cmdText := strings.Join(o.cmd, " ")

	var prev string
	var perm map[[2]int]bool
	if o.diffPerm {
		perm = map[[2]int]bool{}
	}
	same := 0
	frame := ""
	next := time.Now()
	for first := true; ; first = false {
		next = next.Add(o.interval)
		res, interrupted := runOnce(o, sig)
		if interrupted {
			restore()
			return 0
		}
		if res.err != nil {
			restore()
			fmt.Fprintf(os.Stderr, "watch: unable to run '%s': %v\n", cmdText, res.err)
			return 4
		}

		title := ""
		if !o.noTitle {
			w := pipeWidth()
			if live {
				w, _ = consoleSize()
			}
			title = header(o.interval, cmdText, host, time.Now(), w) + "\n\n"
		}
		body := res.out
		frame = title + body
		if live {
			_, rows := consoleSize()
			if !o.noTitle {
				rows -= 2
			}
			shown := strings.ReplaceAll(body, "\r\n", "\n")
			if o.diff && !first {
				shown = highlight(strings.ReplaceAll(prev, "\r\n", "\n"), shown, perm)
			}
			os.Stdout.WriteString("\x1b[H\x1b[2J" + title + strings.ReplaceAll(clip(shown, rows), "\n", "\r\n"))
			if o.beep && res.code != 0 {
				os.Stdout.WriteString("\a")
			}
		} else {
			if body != "" && !strings.HasSuffix(body, "\n") {
				body += "\n"
			}
			os.Stdout.WriteString(title + body)
		}

		if o.errExit && res.code != 0 {
			if live {
				os.Stdout.WriteString("\r\n\r\ncommand exit with a non-zero status, press a key to exit")
				waitKey()
				restore()
			}
			fmt.Fprintf(os.Stderr, "watch: command exit with a non-zero status (%d)\n", res.code)
			return 8
		}
		changed := !first && res.out != prev
		if !first && !changed {
			same++
		} else {
			same = 0
		}
		prev = res.out
		if (o.chgExit && changed) || (o.equExit > 0 && same >= o.equExit) {
			if live {
				restore()
				os.Stdout.WriteString(frame)
			}
			return 0
		}

		wait := o.interval
		if o.precise {
			wait = time.Until(next)
			if wait < 0 {
				wait, next = 0, time.Now()
			}
		} else {
			next = time.Now()
		}
		select {
		case <-sig:
			restore()
			return 0
		case <-time.After(wait):
		}
	}
}

// waitKey waits for one key press on a console stdin.
func waitKey() {
	var mode uint32
	if syscall.GetConsoleMode(syscall.Stdin, &mode) != nil {
		return
	}
	if setMode(syscall.Stdin, (mode&^(enableLineInput|enableEchoInput))|enableProcessedInput) {
		defer setMode(syscall.Stdin, mode)
	}
	b := make([]byte, 1)
	os.Stdin.Read(b)
}
