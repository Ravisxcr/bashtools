// less - page through text one screenful at a time (GNU less style).
package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gdamore/tcell/v2"

	"wintools/internal/fsutil"
)

const usage = `Usage: less [OPTION]... [+CMD] [FILE]...
Page through FILEs (or standard input) one screen at a time. Input is shown
as soon as it arrives and read on in the background, so huge or never-ending
input works. When standard output is not a console, less copies its input
to standard output like cat.

  -N, --LINE-NUMBERS         show line numbers
  -n, --line-numbers         do not show line numbers
  -S, --chop-long-lines      chop long lines instead of wrapping them
                             (scroll sideways with Left/Right)
  -R, --RAW-CONTROL-CHARS    show ANSI colour sequences as colours; other
  -r, --raw-control-chars    escape sequences are dropped (without -R, ESC
                             is shown as ^[)
  -i, --ignore-case          ignore case in searches unless the pattern has
                             upper-case letters
  -I, --IGNORE-CASE          ignore case in searches always
  -s, --squeeze-blank-lines  show runs of blank lines as one
  -F, --quit-if-one-screen   exit at once if the input fits on one screen
  -E, --QUIT-AT-EOF          exit the first time end of file is reached
  -e, --quit-at-eof          exit the second time end of file is reached
  -K, --quit-on-intr         exit on Ctrl+C
  -X, --no-init              accepted for compatibility
  -m, --long-prompt          status line shows only file name and percentage
  -M, --LONG-PROMPT          status line also shows file index and bytes
  -p, --pattern=PATTERN      start at the first line matching PATTERN
  -x, --tabs=N               tab stops every N columns (default 8)
  -#, --shift=N              columns to scroll sideways (default half screen)
      --mouse                scroll with the mouse wheel (default)
      --no-mouse             leave the mouse to the console (text selection)
  -q, -Q, --quiet, --silent  accepted (less never rings the bell)
  -?, --help                 display this help and exit
      --version              output version information and exit

  +N        start at line N           +G   start at the end
  +/PATTERN start at first match      +F   start in follow mode (tail -f)

Options are also read from the LESS environment variable (e.g. LESS=FRX).
Wildcards in FILE are expanded. Press h inside less for the list of keys.
`

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "less: %s\nTry 'less --help' for more information.\n", msg)
	os.Exit(2)
}

// parseArgs parses options (env first, then the command line).
func parseArgs(args []string) (options, []startCmd, []string) {
	o := options{tabs: 8, mouse: true}
	var start []startCmd
	var files []string
	posInt := func(opt, v string) int {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			fatalUsage(fmt.Sprintf("invalid number '%s' for option %s", v, opt))
		}
		return n
	}
	apply := func(name string, val string) {
		switch name {
		case "x":
			if n := posInt("-x", val); n > 0 {
				o.tabs = n
			}
		case "#":
			o.shift = posInt("-#", val)
		case "p":
			start = append(start, startCmd{kind: '/', pat: val})
		}
	}
	plusCmd := func(c string) {
		switch {
		case c == "":
		case c == "G" || c == ">":
			start = append(start, startCmd{kind: 'G'})
		case c == "F":
			start = append(start, startCmd{kind: 'F'})
		case c == "g" || c == "<":
			start = append(start, startCmd{kind: 'n', n: 1})
		case strings.HasPrefix(c, "/"):
			start = append(start, startCmd{kind: '/', pat: c[1:]})
		default:
			n, err := strconv.Atoi(strings.TrimSuffix(c, "g"))
			if err != nil {
				fatalUsage(fmt.Sprintf("unsupported start command '+%s'", c))
			}
			start = append(start, startCmd{kind: 'n', n: n})
		}
	}
	long := map[string]func(){
		"LINE-NUMBERS":        func() { o.number = true },
		"line-numbers":        func() { o.number = false },
		"chop-long-lines":     func() { o.chop = true },
		"RAW-CONTROL-CHARS":   func() { o.ansi = true },
		"raw-control-chars":   func() { o.ansi = true },
		"ignore-case":         func() { o.icase = 1 },
		"IGNORE-CASE":         func() { o.icase = 2 },
		"squeeze-blank-lines": func() { o.squeeze = true },
		"quit-if-one-screen":  func() { o.oneScreen = true },
		"QUIT-AT-EOF":         func() { o.quitEOF = true },
		"quit-at-eof":         func() { o.quitEOF2 = true },
		"quit-on-intr":        func() { o.quitCtrlC = true },
		"no-init":             func() {},
		"long-prompt":         func() { o.prompt = 1 },
		"LONG-PROMPT":         func() { o.prompt = 2 },
		"mouse":               func() { o.mouse = true },
		"no-mouse":            func() { o.mouse = false },
		"quiet":               func() {}, "silent": func() {}, "QUIET": func() {}, "SILENT": func() {},
	}
	longArg := map[string]string{"tabs": "x", "pattern": "p", "shift": "#"}

	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "--":
			files = append(files, args...)
			args = nil
		case strings.HasPrefix(arg, "+") && len(arg) > 1:
			plusCmd(strings.TrimPrefix(arg[1:], "+"))
		case arg == "-" || !strings.HasPrefix(arg, "-"):
			files = append(files, arg)
		case arg == "--help":
			fmt.Print(usage)
			os.Exit(0)
		case arg == "--version":
			fmt.Println("less (wintools) 0.1")
			os.Exit(0)
		case strings.HasPrefix(arg, "--"):
			name, val, hasVal := strings.Cut(arg[2:], "=")
			if f, ok := long[name]; ok && !hasVal {
				f()
				continue
			}
			short, ok := longArg[name]
			if !ok {
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
			if !hasVal {
				if len(args) == 0 {
					fatalUsage(fmt.Sprintf("option '--%s' requires an argument", name))
				}
				val, args = args[0], args[1:]
			}
			apply(short, val)
		default:
			cl := arg[1:]
			for i := 0; i < len(cl); i++ {
				switch c := cl[i]; c {
				case 'N':
					o.number = true
				case 'n':
					o.number = false
				case 'S':
					o.chop = true
				case 'R', 'r':
					o.ansi = true
				case 'i':
					o.icase = 1
				case 'I':
					o.icase = 2
				case 's':
					o.squeeze = true
				case 'F':
					o.oneScreen = true
				case 'E':
					o.quitEOF = true
				case 'e':
					o.quitEOF2 = true
				case 'K':
					o.quitCtrlC = true
				case 'm':
					o.prompt = 1
				case 'M':
					o.prompt = 2
				case 'X', 'q', 'Q', 'c', 'C', 'f', 'L', 'w', 'W', '~':
					// accepted for compatibility
				case '?':
					fmt.Print(usage)
					os.Exit(0)
				case 'x', 'p', '#', 'h', 'j', 'y', 'z', 'b':
					v := cl[i+1:]
					if v == "" {
						if len(args) == 0 {
							fatalUsage(fmt.Sprintf("option requires an argument -- '%c'", c))
						}
						v, args = args[0], args[1:]
					}
					apply(string(c), v)
					i = len(cl)
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", c))
				}
			}
		}
	}
	return o, start, files
}

// envArgs splits $LESS; words without a leading - or + get one, as in GNU.
func envArgs() []string {
	var out []string
	for _, f := range strings.Fields(os.Getenv("LESS")) {
		if !strings.HasPrefix(f, "-") && !strings.HasPrefix(f, "+") {
			f = "-" + f
		}
		out = append(out, f)
	}
	return out
}

func main() {
	o, start, files := parseArgs(append(envArgs(), os.Args[1:]...))
	files = fsutil.ExpandArgs(files)
	if !isConsole(os.Stdout) {
		os.Exit(catMode(files, os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(interactive(o, start, files))
}

// catMode copies the inputs to out, like GNU less when output is not a
// terminal.
func catMode(files []string, stdin io.Reader, out, errw io.Writer) int {
	if len(files) == 0 {
		files = []string{"-"}
	}
	w := bufio.NewWriterSize(out, 64*1024)
	defer w.Flush()
	status := 0
	for _, name := range files {
		if name == "-" {
			if _, err := io.Copy(w, stdin); err != nil {
				status = 1
			}
			continue
		}
		if fi, err := os.Stat(name); err == nil && fi.IsDir() {
			w.Flush()
			fmt.Fprintf(errw, "less: %s is a directory\n", name)
			status = 1
			continue
		}
		f, err := os.Open(name)
		if err != nil {
			w.Flush()
			fmt.Fprintf(errw, "less: %s: %s\n", name, reason(err))
			status = 1
			continue
		}
		_, err = io.Copy(w, f)
		f.Close()
		if err != nil {
			w.Flush()
			fmt.Fprintf(errw, "less: %s: %s\n", name, reason(err))
			status = 1
		}
	}
	return status
}

// openSources makes a source per readable input, reporting the others.
func openSources(files []string, stdin *os.File, errw io.Writer) []*source {
	var srcs []*source
	for _, name := range files {
		if name == "-" {
			s := newReaderSource("(standard input)", stdin)
			srcs = append(srcs, s)
			continue
		}
		fi, err := os.Stat(name)
		switch {
		case err != nil:
			fmt.Fprintf(errw, "less: %s: %s\n", name, reason(err))
		case fi.IsDir():
			fmt.Fprintf(errw, "less: %s is a directory\n", name)
		default:
			srcs = append(srcs, newFileSource(name))
		}
	}
	return srcs
}

// fitsOneScreen reports whether all of the (fully read) first file fits in
// the page rows of m.
func fitsOneScreen(m *model) bool {
	v := m.view()
	if !v.src.isEOF() {
		return false
	}
	rows := 0
	for i := 0; i < v.count(); i++ {
		rows += m.nrows(i)
		if rows > m.pageRows() {
			return false
		}
	}
	return true
}

// writeScreen prints the first file as less would show it (for -F).
func writeScreen(m *model, out io.Writer) {
	v := m.view()
	w := bufio.NewWriter(out)
	for i := 0; i < v.count(); i++ {
		if m.opt.ansi {
			w.WriteString(keepSGR(v.text(i)))
		} else {
			w.WriteString(cellsString(m.layoutOf(v, i).cells))
		}
		w.WriteString("\n")
	}
	w.Flush()
}

func interactive(o options, start []startCmd, files []string) int {
	if len(files) == 0 {
		if isConsole(os.Stdin) {
			fmt.Fprintln(os.Stderr, `Missing filename ("less --help" for help)`)
			return 1
		}
		files = []string{"-"}
	}
	srcs := openSources(files, os.Stdin, os.Stderr)
	if len(srcs) == 0 {
		return 1
	}

	if o.oneScreen && len(srcs) == 1 {
		if w, h, ok := consoleSize(); ok {
			m := newModel(o, srcs, w, h)
			src := srcs[0]
			src.start(nil)
			src.waitFor(func() bool { return src.count() > h }, 2*time.Second)
			if fitsOneScreen(m) {
				enableVT(os.Stdout)
				writeScreen(m, os.Stdout)
				return 0
			}
		}
	}

	s, err := tcell.NewScreen()
	if err == nil {
		err = s.Init()
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "less: cannot open the console: %v\n", err)
		return 1
	}
	defer s.Fini()
	if o.mouse {
		s.EnableMouse(tcell.MouseButtonEvents)
	}
	w, h := s.Size()
	m := newModel(o, srcs, w, h)
	m.start = start
	for _, sc := range start {
		if sc.kind == '/' {
			m.setSearch(sc.pat, false)
		}
	}

	var dataPending, following int32
	m.notify = func() {
		if atomic.CompareAndSwapInt32(&dataPending, 0, 1) {
			if s.PostEvent(tcell.NewEventInterrupt(nil)) != nil {
				atomic.StoreInt32(&dataPending, 0)
			}
		}
	}
	go func() {
		for range time.Tick(250 * time.Millisecond) {
			if atomic.LoadInt32(&following) == 1 {
				s.PostEvent(tcell.NewEventInterrupt(nil))
			}
		}
	}()
	m.files[0].src.start(m.notify)
	m.runStart()

	for !m.quit {
		m.draw(s)
		if m.sync {
			m.sync = false
			s.Sync()
		} else {
			s.Show()
		}
		if m.follow {
			atomic.StoreInt32(&following, 1)
		} else {
			atomic.StoreInt32(&following, 0)
		}
		switch ev := s.PollEvent().(type) {
		case nil:
			return 0
		case *tcell.EventResize:
			w, h := ev.Size()
			m.resize(w, h)
			m.sync = true
		case *tcell.EventKey:
			m.handleKey(ev)
		case *tcell.EventMouse:
			m.handleMouse(ev)
		case *tcell.EventInterrupt:
			atomic.StoreInt32(&dataPending, 0)
			m.onData()
		}
	}
	return 0
}
