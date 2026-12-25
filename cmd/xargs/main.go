// xargs - build and execute command lines from standard input (GNU findutils
// style, Windows-aware).
package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
)

const usage = `Usage: xargs [OPTION]... COMMAND [INITIAL-ARGS]...
Run COMMAND with arguments INITIAL-ARGS and more arguments read from input.

  -0, --null                   items are separated by a null, not whitespace;
                                 disables quote and backslash processing and
                                 logical EOF processing
  -a, --arg-file=FILE          read arguments from FILE, not standard input
  -d, --delimiter=CHARACTER    items in input stream are separated by CHARACTER,
                                 not by whitespace; disables quote and backslash
                                 processing and logical EOF processing
  -E END                       set logical EOF string; if END occurs as a line
                                 of input, the rest of the input is ignored
  -e, --eof[=END]              equivalent to -E END if END is specified;
                                 otherwise, there is no end-of-file string
  -I R                         same as --replace=R
  -i, --replace[=R]            replace R in INITIAL-ARGS with names read
                                 from standard input, split at newlines;
                                 if R is unspecified, assume {}
  -L, --max-lines=MAX-LINES    use at most MAX-LINES non-blank input lines per
                                 command line
  -l[MAX-LINES]                similar to -L but defaults to at most one non-
                                 blank input line if MAX-LINES is not specified
  -n, --max-args=MAX-ARGS      use at most MAX-ARGS arguments per command line
  -P, --max-procs=MAX-PROCS    run at most MAX-PROCS processes at a time
                                 (0 means as many as possible)
  -p, --interactive            prompt before running commands
  -r, --no-run-if-empty        if there are no arguments, then do not run COMMAND;
                                 if this option is not given, COMMAND will be
                                 run at least once
  -s, --max-chars=MAX-CHARS    limit length of command line to MAX-CHARS
  -t, --verbose                print commands before executing them
  -x, --exit                   exit if the size (see -s) is exceeded
      --help                   display this help and exit
      --version                output version information and exit

Windows notes: if COMMAND is omitted, xargs prints the arguments itself,
separated by spaces and followed by a newline (Windows has no echo.exe; no
echo options are interpreted).  COMMAND is looked up on PATH using PATHEXT,
so .bat and .cmd files work.  The command line limit is 32767 characters,
which is also the largest -s value.  -p reads the answer from the console
(CONIN$).  A command that ends with an NTSTATUS exception code (0xC0000000
and above, e.g. an access violation) is treated like one killed by a signal.

Exit status: 0 on success; 123 if any invocation exited with status 1-254;
124 if a command exited with status 255; 125 if a command was terminated
abnormally; 126 if a command cannot be run; 127 if it was not found;
1 for other errors.
`

const (
	maxCmdLine     = 32767        // CreateProcess limit, in characters
	defaultMaxSize = 32767 - 2048 // headroom, like GNU leaves for safety
)

// Exit statuses, as in GNU xargs.
const (
	exitNonzero = 123
	exit255     = 124
	exitSignal  = 125
	exitCannot  = 126
	exitNotFnd  = 127
)

type options struct {
	null      bool
	delim     byte
	hasDelim  bool
	argFile   string
	eofStr    string
	replace   string
	hasRepl   bool
	maxLines  int
	maxArgs   int
	maxProcs  int
	prompt    bool
	noRunEmpt bool
	maxChars  int
	verbose   bool
	exitSize  bool
}

func main() {
	o := options{maxProcs: 1, maxChars: defaultMaxSize}
	var command []string

	setArgs := func(v int) {
		if o.hasRepl || o.maxLines > 0 {
			warnExclusive("--max-args", o)
		}
		o.maxArgs, o.maxLines, o.hasRepl = v, 0, false
	}
	setLines := func(v int) {
		if o.hasRepl || o.maxArgs > 0 {
			warnExclusive("--max-lines", o)
		}
		o.maxLines, o.maxArgs, o.hasRepl = v, 0, false
		o.exitSize = true
	}
	setReplace := func(r string) {
		if o.maxArgs > 0 || o.maxLines > 0 {
			warnExclusive("--replace", o)
		}
		o.replace, o.hasRepl, o.maxArgs, o.maxLines = r, true, 0, 0
		o.exitSize = true
	}

	args := os.Args[1:]
opts:
	for len(args) > 0 {
		arg := args[0]
		switch {
		case arg == "--":
			args = args[1:]
			break opts
		case arg == "-" || !strings.HasPrefix(arg, "-"):
			break opts // the command; options must precede it
		case strings.HasPrefix(arg, "--"):
			args = args[1:]
			name, val, hasVal := strings.Cut(arg, "=")
			needVal := func() string {
				if hasVal {
					return val
				}
				if len(args) == 0 {
					fatalUsage(fmt.Sprintf("option '%s' requires an argument", name))
				}
				v := args[0]
				args = args[1:]
				return v
			}
			switch name {
			case "--null":
				o.null = true
			case "--arg-file":
				o.argFile = needVal()
			case "--delimiter":
				o.delim, o.hasDelim = parseDelim(needVal()), true
			case "--eof":
				o.eofStr = val // optional argument
			case "--replace":
				if !hasVal {
					val = "{}"
				}
				setReplace(val)
			case "--max-lines":
				if !hasVal {
					val = "1"
				}
				setLines(parseNum(val, "-L", 1, -1))
			case "--max-args":
				setArgs(parseNum(needVal(), "-n", 1, -1))
			case "--max-procs":
				o.maxProcs = parseNum(needVal(), "-P", 0, -1)
			case "--interactive":
				o.prompt, o.verbose = true, true
			case "--no-run-if-empty":
				o.noRunEmpt = true
			case "--max-chars":
				o.maxChars = parseNum(needVal(), "-s", 1, -1)
			case "--verbose":
				o.verbose = true
			case "--exit":
				o.exitSize = true
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("xargs (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			args = args[1:]
			short := arg[1:]
			for i := 0; i < len(short); i++ {
				ch := short[i]
				// required returns the attached value or the next argument.
				required := func() string {
					v := short[i+1:]
					i = len(short)
					if v == "" {
						if len(args) == 0 {
							fatalUsage(fmt.Sprintf("option requires an argument -- '%c'", ch))
						}
						v = args[0]
						args = args[1:]
					}
					return v
				}
				// optional returns only an attached value.
				optional := func() (string, bool) {
					v := short[i+1:]
					i = len(short)
					return v, v != ""
				}
				switch ch {
				case '0':
					o.null = true
				case 'a':
					o.argFile = required()
				case 'd':
					o.delim, o.hasDelim = parseDelim(required()), true
				case 'E':
					o.eofStr = required()
				case 'e':
					o.eofStr, _ = optional()
				case 'I':
					setReplace(required())
				case 'i':
					v, ok := optional()
					if !ok {
						v = "{}"
					}
					setReplace(v)
				case 'L':
					setLines(parseNum(required(), "-L", 1, -1))
				case 'l':
					v, ok := optional()
					if !ok {
						v = "1"
					}
					setLines(parseNum(v, "-l", 1, -1))
				case 'n':
					setArgs(parseNum(required(), "-n", 1, -1))
				case 'P':
					o.maxProcs = parseNum(required(), "-P", 0, -1)
				case 'p':
					o.prompt, o.verbose = true, true
				case 'r':
					o.noRunEmpt = true
				case 's':
					o.maxChars = parseNum(required(), "-s", 1, -1)
				case 't':
					o.verbose = true
				case 'x':
					o.exitSize = true
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", ch))
				}
			}
		}
	}
	command = args

	if o.maxChars > maxCmdLine {
		fmt.Fprintf(os.Stderr, "xargs: value for -s option should be <= %d\n", maxCmdLine)
		o.maxChars = maxCmdLine
	}
	if o.maxProcs == 0 {
		o.maxProcs = 1 << 16
	}

	var input io.Reader = os.Stdin
	if o.argFile != "" {
		f, err := os.Open(o.argFile)
		if err != nil {
			fmt.Fprintf(os.Stderr, "xargs: cannot open input file '%s': %s\n", o.argFile, describe(err))
			os.Exit(1)
		}
		defer f.Close()
		input = f
	}

	var rd itemReader
	br := bufio.NewReaderSize(input, 64*1024)
	switch {
	case o.null:
		rd = &delimReader{r: br, delim: 0}
	case o.hasDelim:
		rd = &delimReader{r: br, delim: o.delim}
	default:
		rd = &quoteReader{r: br, lineMode: o.hasRepl, eof: o.eofStr}
	}

	x := newRunner(command, o)
	x.childStdin = o.argFile != ""
	os.Exit(x.run(rd))
}

func warnExclusive(opt string, o options) {
	prev := "--max-args"
	switch {
	case o.hasRepl:
		prev = "--replace/-I/-i"
	case o.maxLines > 0:
		prev = "--max-lines"
	}
	fmt.Fprintf(os.Stderr, "xargs: warning: options %s and %s are mutually exclusive, ignoring previous %s value\n", prev, opt, prev)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "xargs: %s\nTry 'xargs --help' for more information.\n", msg)
	os.Exit(1)
}

func fatal(msg string) {
	fmt.Fprintf(os.Stderr, "xargs: %s\n", msg)
	os.Exit(1)
}

// parseNum parses a decimal option value in [lo, hi] (hi < 0: no limit).
func parseNum(s, opt string, lo, hi int) int {
	v, err := strconv.Atoi(s)
	if err != nil {
		fatal(fmt.Sprintf("invalid number \"%s\" for %s option", s, opt))
	}
	if v < lo {
		fatal(fmt.Sprintf("value %s for %s option should be >= %d", s, opt, lo))
	}
	if hi >= 0 && v > hi {
		fatal(fmt.Sprintf("value %s for %s option should be <= %d", s, opt, hi))
	}
	return v
}

// parseDelim interprets a -d argument: a single character or a C escape
// (\n, \t, \\, \0, \ooo octal, \xHH hex).
func parseDelim(s string) byte {
	d, err := delimValue(s)
	if err != nil {
		fatal(err.Error())
	}
	return d
}

func delimValue(s string) (byte, error) {
	bad := fmt.Errorf("invalid input delimiter specification %s: the delimiter must be either a single character or an escape sequence starting with \\.", s)
	if len(s) == 1 {
		return s[0], nil
	}
	if len(s) < 2 || s[0] != '\\' {
		return 0, bad
	}
	if len(s) == 2 {
		switch s[1] {
		case 'a':
			return '\a', nil
		case 'b':
			return '\b', nil
		case 'f':
			return '\f', nil
		case 'n':
			return '\n', nil
		case 'r':
			return '\r', nil
		case 't':
			return '\t', nil
		case 'v':
			return '\v', nil
		case '\\':
			return '\\', nil
		}
	}
	var v uint64
	var err error
	switch {
	case s[1] == 'x' && len(s) > 2:
		v, err = strconv.ParseUint(s[2:], 16, 8)
	case s[1] >= '0' && s[1] <= '7':
		v, err = strconv.ParseUint(s[1:], 8, 8)
	default:
		return 0, bad
	}
	if err != nil {
		return 0, bad
	}
	return byte(v), nil
}

func describe(err error) string {
	switch {
	case errors.Is(err, os.ErrNotExist):
		return "No such file or directory"
	case errors.Is(err, os.ErrPermission):
		return "Permission denied"
	}
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

// item is one input argument. eol is set when it ends a logical input line
// (used by -L).
type item struct {
	s   string
	eol bool
}

type itemReader interface {
	// next returns the next item, io.EOF at the end, or a parse error.
	next() (item, error)
}

// delimReader splits input at a single byte, taking everything literally.
type delimReader struct {
	r     *bufio.Reader
	delim byte
}

func (d *delimReader) next() (item, error) {
	s, err := d.r.ReadString(d.delim)
	if err == nil {
		return item{s[:len(s)-1], true}, nil
	}
	if err == io.EOF && s != "" {
		return item{s, true}, nil
	}
	return item{}, err
}

// quoteReader implements xargs' default input format: items separated by
// blanks and newlines, with '...', "..." and backslash quoting. In lineMode
// (-I) each non-blank line is one item, with leading blanks removed and
// trailing blanks kept (as GNU does). CRLF line endings are accepted.
type quoteReader struct {
	r        *bufio.Reader
	lineMode bool
	eof      string
	done     bool
}

var errQuote = errors.New("quote")

func isBlank(c byte) bool { return c == ' ' || c == '\t' }

func (q *quoteReader) next() (item, error) {
	for !q.done {
		it, ok, err := q.scan()
		if err != nil {
			return item{}, err
		}
		if !ok {
			q.done = true
			break
		}
		if q.eof != "" && it.s == q.eof {
			q.done = true
			break
		}
		return it, nil
	}
	return item{}, io.EOF
}

// scan reads one raw item. ok is false at the end of input.
func (q *quoteReader) scan() (it item, ok bool, err error) {
	var buf bytes.Buffer
	started := false
	var quote byte
	for {
		c, rerr := q.r.ReadByte()
		if rerr != nil {
			if rerr != io.EOF {
				return item{}, false, rerr
			}
			if quote != 0 {
				return item{}, false, quoteError(quote)
			}
			if started {
				return item{buf.String(), true}, true, nil
			}
			return item{}, false, nil
		}
		if quote != 0 {
			switch c {
			case quote:
				quote = 0
			case '\n':
				return item{}, false, quoteError(quote)
			default:
				buf.WriteByte(c)
			}
			continue
		}
		switch {
		case c == '\n':
			if started {
				return item{buf.String(), true}, true, nil
			}
		case c == '\r' && !started:
			// Ignore stray carriage returns from CRLF input between items.
		case c == '\r':
			if next, _ := q.r.Peek(1); len(next) == 1 && next[0] == '\n' {
				continue // CRLF line ending
			}
			buf.WriteByte(c)
		case isBlank(c) && !q.lineMode:
			if started {
				return item{buf.String(), false}, true, nil
			}
		case isBlank(c) && !started:
			// Leading blanks are dropped in line mode.
		case c == '\'' || c == '"':
			quote, started = c, true
		case c == '\\':
			n, rerr := q.r.ReadByte()
			if rerr != nil {
				buf.WriteByte('\\')
			} else {
				buf.WriteByte(n)
			}
			started = true
		default:
			buf.WriteByte(c)
			started = true
		}
	}
}

func quoteError(q byte) error {
	kind := "single"
	if q == '"' {
		kind = "double"
	}
	return fmt.Errorf("unmatched %s quote; by default quotes are special to xargs unless you use the -0 option", kind)
}

// runner builds command lines and executes them.
type runner struct {
	o          options
	command    []string // as given; empty means built-in echo
	base       int      // command-line length of the initial arguments
	childStdin bool     // pass our stdin to children (input came from -a)

	mu      sync.Mutex // guards status, stop and output of built-in echo
	status  int
	stop    bool
	wg      sync.WaitGroup
	slots   chan struct{}
	tty     *bufio.Reader
	ranOnce bool
}

func newRunner(command []string, o options) *runner {
	x := &runner{o: o, command: command, slots: make(chan struct{}, o.maxProcs)}
	shown := command
	if len(shown) == 0 {
		shown = []string{"echo"}
	}
	for _, a := range shown {
		x.base += argLen(a) + 1
	}
	return x
}

// argLen is the length of s once quoted for a Windows command line (an
// upper bound when backslashes precede quotes).
func argLen(s string) int {
	if s == "" {
		return 2
	}
	n := len(s)
	if strings.ContainsAny(s, " \t\"") {
		n += 2 + strings.Count(s, `"`) + strings.Count(s, `\`)
	}
	return n
}

func (x *runner) stopped() bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.stop
}

// run consumes all items, executing commands as batches fill, and returns
// the exit status.
func (x *runner) run(rd itemReader) int {
	var batch []string
	size, lines := x.base, 0
	if x.base > x.o.maxChars {
		fatal("argument line too long")
	}
	flush := func() {
		x.exec(batch)
		batch, size, lines = nil, x.base, 0
	}
	for !x.stopped() {
		it, err := rd.next()
		if err == io.EOF {
			break
		}
		if err != nil {
			x.wait()
			fatal(err.Error())
		}
		if x.o.hasRepl {
			x.exec([]string{it.s})
			continue
		}
		l := argLen(it.s) + 1
		if size+l > x.o.maxChars {
			if len(batch) == 0 {
				x.wait()
				fatal("argument line too long")
			}
			if x.o.exitSize && (x.o.maxArgs > 0 || x.o.maxLines > 0) {
				x.wait()
				fatal("argument list too long")
			}
			flush()
		}
		batch = append(batch, it.s)
		size += l
		if it.eol {
			lines++
		}
		if x.o.maxArgs > 0 && len(batch) >= x.o.maxArgs || x.o.maxLines > 0 && lines >= x.o.maxLines {
			flush()
		}
	}
	if !x.stopped() && (len(batch) > 0 || !x.ranOnce && !x.o.noRunEmpt && !x.o.hasRepl) {
		flush()
	}
	x.wait()
	return x.status
}

func (x *runner) wait() { x.wg.Wait() }

// exec runs one command with the given extra arguments (or, with -I, the
// replacement string in items[0]).
func (x *runner) exec(items []string) {
	x.ranOnce = true
	argv := x.argv(items)
	if x.o.hasRepl {
		n := 0
		for _, a := range argv {
			n += argLen(a) + 1
		}
		if n > x.o.maxChars {
			x.wait()
			fatal("argument list too long")
		}
	}
	if x.o.verbose {
		shown := argv
		if len(x.command) == 0 {
			shown = append([]string{"echo"}, argv...)
		}
		line := strings.Join(shown, " ")
		if x.o.prompt {
			if !x.confirm(line) {
				return
			}
		} else {
			x.mu.Lock()
			fmt.Fprintln(os.Stderr, line)
			x.mu.Unlock()
		}
	}

	if len(x.command) == 0 {
		x.mu.Lock()
		io.WriteString(os.Stdout, strings.Join(argv, " ")+"\n")
		x.mu.Unlock()
		return
	}

	path, err := lookPath(argv[0])
	if err != nil {
		x.wait()
		fmt.Fprintf(os.Stderr, "xargs: %s: No such file or directory\n", argv[0])
		os.Exit(exitNotFnd)
	}

	x.slots <- struct{}{}
	x.wg.Add(1)
	run := func() {
		defer func() { <-x.slots; x.wg.Done() }()
		x.result(argv[0], x.start(path, argv))
	}
	if x.o.maxProcs == 1 {
		run()
	} else {
		go run()
	}
}

// argv returns the full argument vector for one invocation.
func (x *runner) argv(items []string) []string {
	if x.o.hasRepl {
		out := make([]string, len(x.command))
		for i, a := range x.command {
			out[i] = strings.ReplaceAll(a, x.o.replace, items[0])
		}
		return out
	}
	out := make([]string, 0, len(x.command)+len(items))
	out = append(out, x.command...)
	return append(out, items...)
}

func (x *runner) start(path string, argv []string) error {
	cmd := exec.Command(path, argv[1:]...)
	if errors.Is(cmd.Err, exec.ErrDot) {
		cmd.Err = nil // lookPath already accepted a match in the current dir
	}
	if x.childStdin {
		cmd.Stdin = os.Stdin
	}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

// result records the outcome of one command.
func (x *runner) result(name string, err error) {
	if err == nil {
		return
	}
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		x.mu.Lock()
		fmt.Fprintf(os.Stderr, "xargs: %s: %s\n", name, describe(unwrapExec(err)))
		x.mu.Unlock()
		x.halt(exitCannot)
		return
	}
	code := uint32(ee.ExitCode())
	switch {
	case code == 255:
		x.mu.Lock()
		fmt.Fprintf(os.Stderr, "xargs: %s: exited with status 255; aborting\n", name)
		x.mu.Unlock()
		x.halt(exit255)
	case code >= 0xC0000000:
		x.mu.Lock()
		fmt.Fprintf(os.Stderr, "xargs: %s: terminated by exception 0x%08X\n", name, code)
		x.mu.Unlock()
		x.halt(exitSignal)
	default:
		x.mu.Lock()
		if x.status == 0 {
			x.status = exitNonzero
		}
		x.mu.Unlock()
	}
}

// halt records a fatal status and stops reading further input.
func (x *runner) halt(code int) {
	x.mu.Lock()
	x.status, x.stop = code, true
	x.mu.Unlock()
}

func unwrapExec(err error) error {
	var ee *exec.Error
	if errors.As(err, &ee) {
		return ee.Err
	}
	return err
}

// ttyPath is the console input device. WINTOOLS_XARGS_TTY overrides it so
// tests can answer -p prompts from a file.
func ttyPath() string {
	if p := os.Getenv("WINTOOLS_XARGS_TTY"); p != "" {
		return p
	}
	return "CONIN$"
}

// confirm prints the -p prompt and reads the answer from the console.
func (x *runner) confirm(line string) bool {
	if x.tty == nil {
		f, err := os.Open(ttyPath())
		if err != nil {
			x.wait()
			fatal(fmt.Sprintf("failed to open the console for reading: %s", describe(err)))
		}
		x.tty = bufio.NewReader(f)
	}
	x.mu.Lock()
	fmt.Fprintf(os.Stderr, "%s ?...", line)
	x.mu.Unlock()
	ans, _ := x.tty.ReadString('\n')
	return len(ans) > 0 && (ans[0] == 'y' || ans[0] == 'Y')
}

// lookPath finds name on PATH (with PATHEXT). Like env, a match in the
// current directory is accepted.
func lookPath(name string) (string, error) {
	path, err := exec.LookPath(name)
	if err != nil && !errors.Is(err, exec.ErrDot) {
		return "", err
	}
	return path, nil
}
