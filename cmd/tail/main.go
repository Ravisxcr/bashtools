// tail - output the last part of files (GNU coreutils style).
package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"

	"wintools/internal/fsutil"
)

const usage = `Usage: tail [OPTION]... [FILE]...
Print the last 10 lines of each FILE to standard output.
With more than one FILE, precede each with a header giving the file name.
With no FILE, or when FILE is -, read standard input.

  -c, --bytes=[+]NUM       output the last NUM bytes; or use -c +NUM to
                           output starting with byte NUM of each file
  -f, --follow             output appended data as the file grows
  -F                       same as --follow=name --retry
      --follow=name        follow by file name (reopen on rotation)
  -n, --lines=[+]NUM       output the last NUM lines, instead of the last 10;
                           or use -n +NUM to output starting with line NUM
      --pid=PID            with -f, terminate after process ID, PID dies
  -q, --quiet, --silent    never output headers giving file names
      --retry              keep trying to open a file if it is inaccessible
  -s, --sleep-interval=N   with -f, sleep for approximately N seconds
                           (default 0.2) between iterations
  -v, --verbose            always output headers giving file names
      --help               display this help and exit
      --version            output version information and exit

NUM may have a multiplier suffix: b 512, k 1024, K 1024, m/M 1024*1024,
g/G 1024^3. Wildcards in FILE are expanded.
`

// count is a parsed NUM argument. fromStart means "+NUM": start output at
// line/byte NUM instead of printing the last NUM.
type count struct {
	n         int64
	fromStart bool
}

type options struct {
	c        count
	bytes    bool
	headers  int // 0 auto, 1 always, 2 never
	follow   bool
	byName   bool // -F / --follow=name
	retry    bool
	pid      int
	interval time.Duration
}

func main() {
	o := options{c: count{n: 10}, interval: 200 * time.Millisecond}
	var files []string

	setCount := func(s string, bytes bool) {
		c, err := parseCount(s)
		if err != nil {
			what := "lines"
			if bytes {
				what = "bytes"
			}
			fmt.Fprintf(os.Stderr, "tail: invalid number of %s: '%s'\n", what, s)
			os.Exit(2)
		}
		o.c, o.bytes = c, bytes
	}
	setSleep := func(s string) {
		v, err := strconv.ParseFloat(s, 64)
		if err != nil || v < 0 || math.IsNaN(v) || v > 1e6 {
			fmt.Fprintf(os.Stderr, "tail: invalid number of seconds: '%s'\n", s)
			os.Exit(2)
		}
		o.interval = time.Duration(v * float64(time.Second))
	}
	setPid := func(s string) {
		v, err := strconv.Atoi(s)
		if err != nil || v < 0 {
			fmt.Fprintf(os.Stderr, "tail: invalid PID: '%s'\n", s)
			os.Exit(2)
		}
		o.pid = v
	}

	args := os.Args[1:]
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "--":
			files = append(files, args...)
			args = nil
		case arg == "-" || !strings.HasPrefix(arg, "-"):
			files = append(files, arg)
		case strings.HasPrefix(arg, "--"):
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
			case "--lines":
				setCount(needVal(), false)
			case "--bytes":
				setCount(needVal(), true)
			case "--follow":
				o.follow = true
				if hasVal {
					switch val {
					case "name":
						o.byName = true
					case "descriptor":
						o.byName = false
					default:
						fatalUsage(fmt.Sprintf("invalid argument '%s' for '--follow'", val))
					}
				}
			case "--retry":
				o.retry = true
			case "--pid":
				setPid(needVal())
			case "--sleep-interval":
				setSleep(needVal())
			case "--quiet", "--silent":
				o.headers = 2
			case "--verbose":
				o.headers = 1
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("tail (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			short := arg[1:]
			for i := 0; i < len(short); i++ {
				ch := short[i]
				switch ch {
				case 'q':
					o.headers = 2
				case 'v':
					o.headers = 1
				case 'f':
					o.follow = true
				case 'F':
					o.follow, o.byName, o.retry = true, true, true
				case 'n', 'c', 's':
					val := short[i+1:]
					if val == "" {
						if len(args) == 0 {
							fatalUsage(fmt.Sprintf("option requires an argument -- '%c'", ch))
						}
						val = args[0]
						args = args[1:]
					}
					if ch == 's' {
						setSleep(val)
					} else {
						setCount(val, ch == 'c')
					}
					i = len(short)
				case '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
					// obsolete -NUM form
					j := i
					for j < len(short) && short[j] >= '0' && short[j] <= '9' {
						j++
					}
					setCount(short[i:j], false)
					i = j - 1
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", ch))
				}
			}
		}
	}

	if len(files) == 0 {
		files = []string{"-"}
	}
	files = fsutil.ExpandArgs(files)
	showHeader := o.headers == 1 || (o.headers == 0 && len(files) > 1)

	out := bufio.NewWriterSize(os.Stdout, 64*1024)
	status := 0
	var fols []*follower
	lastHeader := ""
	first := true

	for _, name := range files {
		display := name
		var f *os.File
		if name == "-" {
			display = "standard input"
			f = os.Stdin
		} else {
			var err error
			f, err = os.Open(name)
			if err != nil {
				out.Flush()
				fmt.Fprintf(os.Stderr, "tail: cannot open '%s' for reading: %s\n", name, reason(err))
				status = 1
				if o.follow && o.byName && o.retry {
					fols = append(fols, &follower{name: name, path: name})
				}
				continue
			}
		}
		if showHeader {
			if !first {
				out.WriteString("\n")
			}
			fmt.Fprintf(out, "==> %s <==\n", display)
		}
		first = false
		lastHeader = display

		off, err := tail(f, out, o.c, o.bytes)
		if err != nil {
			out.Flush()
			fmt.Fprintf(os.Stderr, "tail: error reading '%s': %s\n", display, reason(err))
			status = 1
		}
		if name == "-" || !o.follow {
			if name != "-" {
				f.Close()
			}
			continue
		}
		fi, _ := f.Stat()
		fols = append(fols, &follower{name: name, path: name, f: f, fi: fi, off: off})
	}
	if err := out.Flush(); err != nil {
		fmt.Fprintf(os.Stderr, "tail: write error: %s\n", reason(err))
		os.Exit(1)
	}

	if o.follow && len(fols) > 0 {
		follow(fols, out, o, showHeader, lastHeader, status)
		return
	}
	if o.follow && status != 0 {
		fmt.Fprintln(os.Stderr, "tail: no files remaining")
	}
	os.Exit(status)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "tail: %s\nTry 'tail --help' for more information.\n", msg)
	os.Exit(2)
}

func reason(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	if errors.Is(err, fs.ErrNotExist) {
		return "No such file or directory"
	}
	return err.Error()
}

// parseCount parses [+-]NUM[suffix]. A leading '-' is the same as no sign.
func parseCount(s string) (count, error) {
	var c count
	if strings.HasPrefix(s, "+") {
		c.fromStart = true
		s = s[1:]
	} else {
		s = strings.TrimPrefix(s, "-")
	}
	mult := uint64(1)
	if s != "" {
		switch s[len(s)-1] {
		case 'b':
			mult = 512
		case 'k', 'K':
			mult = 1 << 10
		case 'm', 'M':
			mult = 1 << 20
		case 'g', 'G':
			mult = 1 << 30
		}
		if mult != 1 {
			s = s[:len(s)-1]
		}
	}
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		var ne *strconv.NumError
		if errors.As(err, &ne) && errors.Is(ne.Err, strconv.ErrRange) {
			v = math.MaxInt64
		} else {
			return c, err
		}
	}
	if v > math.MaxInt64/mult {
		c.n = math.MaxInt64
	} else {
		c.n = int64(v * mult)
	}
	return c, nil
}

// ---- core output logic ----

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// tail writes the requested tail of f to w and returns the offset in f at
// which following should continue. Regular files with a "last N" request are
// read from the end without scanning the whole file.
func tail(f *os.File, w io.Writer, c count, bytes bool) (int64, error) {
	if !c.fromStart {
		if fi, err := f.Stat(); err == nil && fi.Mode().IsRegular() {
			size := fi.Size()
			var start int64
			switch {
			case c.n == 0:
				start = size
			case bytes:
				start = size - c.n
				if start < 0 {
					start = 0
				}
			default:
				var err error
				start, err = lastLinesOffset(f, size, c.n)
				if err != nil {
					return 0, err
				}
			}
			if _, err := f.Seek(start, io.SeekStart); err != nil {
				return 0, err
			}
			n, err := io.CopyN(w, f, size-start)
			if err == io.EOF {
				err = nil
			}
			return start + n, err
		}
	}
	cr := &countingReader{r: f}
	err := tailStream(cr, w, c, bytes)
	return cr.n, err
}

// tailStream handles non-seekable input, and "+NUM" requests.
func tailStream(r io.Reader, w io.Writer, c count, bytes bool) error {
	br := bufio.NewReaderSize(r, 64*1024)
	if c.fromStart {
		skip := c.n - 1
		if skip < 0 {
			skip = 0
		}
		if bytes {
			if _, err := io.CopyN(io.Discard, br, skip); err != nil {
				if err == io.EOF {
					return nil
				}
				return err
			}
		} else {
			for skip > 0 {
				_, err := br.ReadSlice('\n')
				switch {
				case err == nil:
					skip--
				case errors.Is(err, bufio.ErrBufferFull):
				case err == io.EOF:
					return nil
				default:
					return err
				}
			}
		}
		_, err := io.Copy(w, br)
		return err
	}

	if bytes {
		held := make([]byte, 0)
		buf := make([]byte, 32*1024)
		for {
			m, err := br.Read(buf)
			held = append(held, buf[:m]...)
			if int64(len(held)) > c.n {
				held = append(held[:0], held[int64(len(held))-c.n:]...)
			}
			if err == io.EOF {
				break
			}
			if err != nil {
				return err
			}
		}
		_, err := w.Write(held)
		return err
	}

	var lines [][]byte
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 && c.n > 0 {
			lines = append(lines, line)
			if int64(len(lines)) > c.n {
				lines[0] = nil
				lines = lines[1:]
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	for _, l := range lines {
		if _, err := w.Write(l); err != nil {
			return err
		}
	}
	return nil
}

// lastLinesOffset returns the offset where the last n lines of a size-byte
// input begin, scanning backwards in blocks. A trailing newline terminates the
// final line rather than starting an empty one.
func lastLinesOffset(ra io.ReaderAt, size, n int64) (int64, error) {
	if n <= 0 || size == 0 {
		return size, nil
	}
	const block = 64 * 1024
	buf := make([]byte, block)
	end := size
	// Peek at the final byte; a trailing newline is not a line boundary.
	var last [1]byte
	if _, err := ra.ReadAt(last[:], size-1); err != nil && err != io.EOF {
		return 0, err
	}
	if last[0] == '\n' {
		end--
	}
	var seen int64
	for end > 0 {
		start := end - block
		if start < 0 {
			start = 0
		}
		chunk := buf[:end-start]
		if _, err := ra.ReadAt(chunk, start); err != nil && err != io.EOF {
			return 0, err
		}
		for i := len(chunk) - 1; i >= 0; i-- {
			if chunk[i] == '\n' {
				seen++
				if seen == n {
					return start + int64(i) + 1, nil
				}
			}
		}
		end = start
	}
	return 0, nil
}

// ---- follow mode ----

type follower struct {
	name, path string
	f          *os.File
	fi         os.FileInfo
	off        int64
}

func follow(fols []*follower, out *bufio.Writer, o options, showHeader bool, lastHeader string, status int) {
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)

	finish := func() {
		out.Flush()
		os.Exit(status)
	}

	poll := func() {
		for _, fl := range fols {
			if !pollOne(fl, out, o, showHeader, &lastHeader) {
				status = 1
			}
		}
		out.Flush()
		if !o.byName {
			alive := false
			for _, fl := range fols {
				if fl.f != nil {
					alive = true
				}
			}
			if !alive {
				fmt.Fprintln(os.Stderr, "tail: no files remaining")
				os.Exit(1)
			}
		}
	}

	for {
		dead := o.pid != 0 && !processAlive(o.pid)
		select {
		case <-sig:
			finish()
		case <-time.After(o.interval):
		}
		poll()
		if dead {
			finish()
		}
	}
}

// pollOne checks one followed file; it returns false if an error was reported.
func pollOne(fl *follower, out *bufio.Writer, o options, showHeader bool, lastHeader *string) bool {
	ok := true
	if o.byName {
		st, err := os.Stat(fl.path)
		if err != nil {
			if fl.f != nil {
				fl.f.Close()
				fl.f = nil
				fmt.Fprintf(os.Stderr, "tail: '%s' has become inaccessible: %s\n", fl.name, reason(err))
			}
			return ok
		}
		reopen := false
		switch {
		case fl.f == nil:
			reopen = true
			fmt.Fprintf(os.Stderr, "tail: '%s' has appeared;  following new file\n", fl.name)
		case !os.SameFile(fl.fi, st):
			reopen = true
			fl.f.Close()
			fmt.Fprintf(os.Stderr, "tail: '%s' has been replaced;  following new file\n", fl.name)
		}
		if reopen {
			f, err := os.Open(fl.path)
			if err != nil {
				fl.f = nil
				return ok
			}
			fl.f, fl.off = f, 0
			fl.fi, _ = f.Stat()
		}
	}
	if fl.f == nil {
		return ok
	}
	fi, err := fl.f.Stat()
	if err != nil {
		return ok
	}
	size := fi.Size()
	if size < fl.off {
		fmt.Fprintf(os.Stderr, "tail: %s: file truncated\n", fl.name)
		if _, err := fl.f.Seek(0, io.SeekStart); err != nil {
			return false
		}
		fl.off = 0
	}
	if size == fl.off {
		return ok
	}
	if showHeader && *lastHeader != fl.name {
		if *lastHeader != "" {
			out.WriteString("\n")
		}
		fmt.Fprintf(out, "==> %s <==\n", fl.name)
	}
	*lastHeader = fl.name
	n, err := io.Copy(out, fl.f)
	fl.off += n
	if err != nil {
		out.Flush()
		fmt.Fprintf(os.Stderr, "tail: error reading '%s': %s\n", fl.name, reason(err))
		ok = false
	}
	return ok
}

func processAlive(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	p.Release()
	return true
}
