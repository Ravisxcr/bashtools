// head - output the first part of files (GNU coreutils style).
package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"strconv"
	"strings"

	"wintools/internal/fsutil"
)

const usage = `Usage: head [OPTION]... [FILE]...
Print the first 10 lines of each FILE to standard output.
With more than one FILE, precede each with a header giving the file name.
With no FILE, or when FILE is -, read standard input.

  -c, --bytes=[-]NUM       print the first NUM bytes of each file;
                           with a leading '-', print all but the last NUM bytes
  -n, --lines=[-]NUM       print the first NUM lines instead of the first 10;
                           with a leading '-', print all but the last NUM lines
  -q, --quiet, --silent    never print headers giving file names
  -v, --verbose            always print headers giving file names
      --help               display this help and exit
      --version            output version information and exit

NUM may have a multiplier suffix: b 512, k 1024, K 1024, m/M 1024*1024,
g/G 1024^3. Wildcards in FILE are expanded.
`

// count is a parsed NUM argument. When neg is set the meaning is "all but the
// last n".
type count struct {
	n   int64
	neg bool
}

type options struct {
	c       count
	bytes   bool
	headers int // 0 = auto, 1 = always, 2 = never
}

func main() {
	o := options{c: count{n: 10}}
	var files []string

	setCount := func(s string, bytes bool) {
		c, err := parseCount(s)
		if err != nil {
			what := "lines"
			if bytes {
				what = "bytes"
			}
			fmt.Fprintf(os.Stderr, "head: invalid number of %s: '%s'\n", what, s)
			os.Exit(2)
		}
		o.c, o.bytes = c, bytes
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
			case "--quiet", "--silent":
				o.headers = 2
			case "--verbose":
				o.headers = 1
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("head (wintools) 0.1")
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
				case 'n', 'c':
					val := short[i+1:]
					if val == "" {
						if len(args) == 0 {
							fatalUsage(fmt.Sprintf("option requires an argument -- '%c'", ch))
						}
						val = args[0]
						args = args[1:]
					}
					setCount(val, ch == 'c')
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
	first := true
	for _, name := range files {
		var r io.Reader
		display := name
		if name == "-" {
			r = os.Stdin
			display = "standard input"
		} else {
			f, err := os.Open(name)
			if err != nil {
				out.Flush()
				fmt.Fprintf(os.Stderr, "head: cannot open '%s' for reading: %s\n", name, reason(err))
				status = 1
				continue
			}
			defer f.Close()
			r = f
		}
		if showHeader {
			if !first {
				out.WriteString("\n")
			}
			fmt.Fprintf(out, "==> %s <==\n", display)
		}
		first = false
		if err := head(r, out, o.c, o.bytes); err != nil {
			out.Flush()
			fmt.Fprintf(os.Stderr, "head: error reading '%s': %s\n", display, reason(err))
			status = 1
		}
	}
	if err := out.Flush(); err != nil {
		fmt.Fprintf(os.Stderr, "head: write error: %s\n", reason(err))
		status = 1
	}
	os.Exit(status)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "head: %s\nTry 'head --help' for more information.\n", msg)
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

// parseCount parses [+-]NUM[suffix].
func parseCount(s string) (count, error) {
	var c count
	if strings.HasPrefix(s, "-") {
		c.neg = true
		s = s[1:]
	} else {
		s = strings.TrimPrefix(s, "+")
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

func head(r io.Reader, w io.Writer, c count, bytes bool) error {
	if bytes {
		return headBytes(r, w, c)
	}
	return headLines(r, w, c)
}

func headLines(r io.Reader, w io.Writer, c count) error {
	br := bufio.NewReaderSize(r, 64*1024)
	if !c.neg {
		var lines int64
		for lines < c.n {
			chunk, err := br.ReadSlice('\n')
			if len(chunk) > 0 {
				if _, werr := w.Write(chunk); werr != nil {
					return werr
				}
			}
			switch {
			case err == nil:
				lines++
			case errors.Is(err, bufio.ErrBufferFull):
			case err == io.EOF:
				return nil
			default:
				return err
			}
		}
		return nil
	}
	// All but the last n lines: hold n lines back.
	var held [][]byte
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			held = append(held, line)
			if int64(len(held)) > c.n {
				if _, werr := w.Write(held[0]); werr != nil {
					return werr
				}
				held[0] = nil
				held = held[1:]
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func headBytes(r io.Reader, w io.Writer, c count) error {
	if !c.neg {
		_, err := io.CopyN(w, r, c.n)
		if err == io.EOF {
			err = nil
		}
		return err
	}
	// All but the last n bytes: hold n bytes back.
	var held []byte
	buf := make([]byte, 32*1024)
	for {
		m, err := r.Read(buf)
		held = append(held, buf[:m]...)
		if int64(len(held)) > c.n {
			cut := int64(len(held)) - c.n
			if _, werr := w.Write(held[:cut]); werr != nil {
				return werr
			}
			held = append(held[:0], held[cut:]...)
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
