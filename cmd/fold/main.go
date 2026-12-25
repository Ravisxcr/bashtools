// fold - wrap each input line to fit in specified width (GNU coreutils style).
//
// Without -b, width is counted in columns: each UTF-8 character is one
// column, TAB advances to the next multiple of 8, backspace moves back one
// and carriage return resets to 0. With -b every byte counts as one column.
//
// Line endings: a trailing "\r" (CRLF input) is not counted as content, and
// the breaks fold inserts into a CRLF line are "\r\n" too, so CRLF files stay
// consistently CRLF.
package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"wintools/internal/fsutil"
)

const usage = `Usage: fold [OPTION]... [FILE]...
Wrap input lines in each FILE, writing to standard output.

With no FILE, or when FILE is -, read standard input.

Mandatory arguments to long options are mandatory for short options too.
  -b, --bytes         count bytes rather than columns
  -s, --spaces        break at spaces
  -w, --width=WIDTH   use WIDTH columns instead of 80
      --help          display this help and exit
      --version       output version information and exit

Wildcards in FILE are expanded.
`

type options struct {
	bytes, spaces bool
	width         int
}

func main() {
	o := options{width: 80}
	var files []string

	setWidth := func(v string) {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			fatal(fmt.Sprintf("invalid number of columns: '%s'", v))
		}
		o.width = n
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
			switch name {
			case "--bytes":
				o.bytes = true
			case "--spaces":
				o.spaces = true
			case "--width":
				if !hasVal {
					if len(args) == 0 {
						fatalUsage(fmt.Sprintf("option '%s' requires an argument", name))
					}
					val, args = args[0], args[1:]
				}
				setWidth(val)
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("fold (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			short := arg[1:]
			for i := 0; i < len(short); i++ {
				ch := short[i]
				switch ch {
				case 'b':
					o.bytes = true
				case 's':
					o.spaces = true
				case 'w':
					val := short[i+1:]
					if val == "" {
						if len(args) == 0 {
							fatalUsage(fmt.Sprintf("option requires an argument -- '%c'", ch))
						}
						val, args = args[0], args[1:]
					}
					setWidth(val)
					i = len(short)
				case '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
					// obsolete -WIDTH form
					j := i
					for j < len(short) && short[j] >= '0' && short[j] <= '9' {
						j++
					}
					setWidth(short[i:j])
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

	out := bufio.NewWriterSize(os.Stdout, 64*1024)
	status := 0
	for _, name := range files {
		if err := foldFile(out, name, o); err != nil {
			out.Flush()
			fmt.Fprintf(os.Stderr, "fold: %s: %s\n", name, reason(err))
			status = 1
		}
	}
	if err := out.Flush(); err != nil {
		fmt.Fprintf(os.Stderr, "fold: write error: %s\n", reason(err))
		status = 1
	}
	os.Exit(status)
}

func fatal(msg string) {
	fmt.Fprintf(os.Stderr, "fold: %s\n", msg)
	os.Exit(1)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "fold: %s\nTry 'fold --help' for more information.\n", msg)
	os.Exit(1)
}

func reason(err error) string {
	if errors.Is(err, fs.ErrNotExist) {
		return "No such file or directory"
	}
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

func openInput(name string) (io.ReadCloser, error) {
	if name == "-" {
		return io.NopCloser(os.Stdin), nil
	}
	fi, err := os.Stat(name)
	if err != nil {
		return nil, err
	}
	if fi.IsDir() {
		return nil, errors.New("Is a directory")
	}
	return os.Open(name)
}

func foldFile(out *bufio.Writer, name string, o options) error {
	f, err := openInput(name)
	if err != nil {
		return err
	}
	defer f.Close()
	br := bufio.NewReaderSize(f, 64*1024)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			term := ""
			if bytes.HasSuffix(line, []byte("\n")) {
				line, term = line[:len(line)-1], "\n"
				if bytes.HasSuffix(line, []byte("\r")) {
					line, term = line[:len(line)-1], "\r\n"
				}
			}
			brk := term
			if brk == "" {
				brk = "\n"
			}
			out.Write(foldLine(line, o, brk))
			out.WriteString(term)
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// adjust returns the column after printing the character c at col.
func adjust(col int, c rune, countBytes bool) int {
	if countBytes {
		return col + 1
	}
	switch c {
	case '\b':
		if col > 0 {
			return col - 1
		}
		return 0
	case '\r':
		return 0
	case '\t':
		return col + 8 - col%8
	}
	return col + 1
}

// foldLine wraps one line (without terminator), inserting brk at each break.
// It follows GNU fold's algorithm: a character that would pass the width
// starts a new line; with -s the break goes after the last blank, if any.
func foldLine(line []byte, o options, brk string) []byte {
	var out, buf []byte
	col := 0
	for i := 0; i < len(line); {
		c, size := rune(line[i]), 1
		if !o.bytes {
			c, size = utf8.DecodeRune(line[i:])
		}
		ch := line[i : i+size]
		i += size
		for {
			next := adjust(col, c, o.bytes)
			if next <= o.width {
				col = next
				break
			}
			if o.spaces {
				if k := bytes.LastIndexAny(buf, " \t"); k >= 0 {
					out = append(out, buf[:k+1]...)
					out = append(out, brk...)
					buf = append([]byte(nil), buf[k+1:]...)
					col = width(buf, o.bytes)
					continue
				}
			}
			if len(buf) == 0 {
				// A single character wider than the width: emit it anyway.
				col = next
				break
			}
			out = append(out, buf...)
			out = append(out, brk...)
			buf, col = buf[:0], 0
		}
		buf = append(buf, ch...)
	}
	return append(out, buf...)
}

// width returns the column reached after printing b from column 0.
func width(b []byte, countBytes bool) int {
	col := 0
	for i := 0; i < len(b); {
		c, size := rune(b[i]), 1
		if !countBytes {
			c, size = utf8.DecodeRune(b[i:])
		}
		col = adjust(col, c, countBytes)
		i += size
	}
	return col
}
