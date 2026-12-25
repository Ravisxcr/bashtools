// paste - merge lines of files (GNU coreutils style).
//
// Line endings: a trailing "\r" is removed from every input line, so pasting
// CRLF files does not leave carriage returns in the middle of output lines.
// Output lines always end in "\n" (or NUL with -z).
package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"wintools/internal/fsutil"
)

const usage = `Usage: paste [OPTION]... [FILE]...
Write lines consisting of the sequentially corresponding lines from
each FILE, separated by TABs, to standard output.

With no FILE, or when FILE is -, read standard input.

Mandatory arguments to long options are mandatory for short options too.
  -d, --delimiters=LIST   reuse characters from LIST instead of TABs
  -s, --serial            paste one file at a time instead of in parallel
  -z, --zero-terminated   line delimiter is NUL, not newline
      --help              display this help and exit
      --version           output version information and exit

LIST may contain the escapes \n (newline), \t (tab), \\ (backslash) and
\0 (empty string, no delimiter). Wildcards in FILE are expanded.
`

func main() {
	delims := []string{"\t"}
	serial := false
	eol := byte('\n')
	var files []string

	setDelims := func(v string) {
		d, err := parseDelims(v)
		if err != nil {
			fatal(err.Error())
		}
		delims = d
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
			case "--delimiters":
				if !hasVal {
					if len(args) == 0 {
						fatalUsage(fmt.Sprintf("option '%s' requires an argument", name))
					}
					val, args = args[0], args[1:]
				}
				setDelims(val)
			case "--serial":
				serial = true
			case "--zero-terminated":
				eol = 0
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("paste (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			short := arg[1:]
			for i := 0; i < len(short); i++ {
				ch := short[i]
				switch ch {
				case 's':
					serial = true
				case 'z':
					eol = 0
				case 'd':
					val := short[i+1:]
					if val == "" {
						if len(args) == 0 {
							fatalUsage(fmt.Sprintf("option requires an argument -- '%c'", ch))
						}
						val, args = args[0], args[1:]
					}
					setDelims(val)
					i = len(short)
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

	// Open everything first: GNU paste fails before writing anything.
	var stdin *bufio.Reader
	readers := make([]*bufio.Reader, len(files))
	for i, name := range files {
		if name == "-" {
			if stdin == nil {
				stdin = bufio.NewReaderSize(os.Stdin, 64*1024)
			}
			readers[i] = stdin
			continue
		}
		f, err := openFile(name)
		if err != nil {
			fatal(fmt.Sprintf("%s: %s", name, reason(err)))
		}
		defer f.Close()
		readers[i] = bufio.NewReaderSize(f, 64*1024)
	}

	out := bufio.NewWriterSize(os.Stdout, 64*1024)
	var err error
	if serial {
		err = pasteSerial(out, readers, delims, eol)
	} else {
		err = pasteParallel(out, readers, delims, eol)
	}
	if ferr := out.Flush(); err == nil {
		err = ferr
	}
	if err != nil {
		fatal(reason(err))
	}
}

func fatal(msg string) {
	fmt.Fprintf(os.Stderr, "paste: %s\n", msg)
	os.Exit(1)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "paste: %s\nTry 'paste --help' for more information.\n", msg)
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

func openFile(name string) (*os.File, error) {
	fi, err := os.Stat(name)
	if err != nil {
		return nil, err
	}
	if fi.IsDir() {
		return nil, errors.New("Is a directory")
	}
	return os.Open(name)
}

// parseDelims splits LIST into delimiters, decoding escapes. "\0" is an
// empty delimiter; an empty LIST means no delimiters at all.
func parseDelims(s string) ([]string, error) {
	if s == "" {
		return []string{""}, nil
	}
	var out []string
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			out = append(out, s[i:i+1])
			continue
		}
		if i+1 >= len(s) {
			return nil, fmt.Errorf("delimiter list ends with an unescaped backslash: %s", s)
		}
		i++
		switch s[i] {
		case 'n':
			out = append(out, "\n")
		case 't':
			out = append(out, "\t")
		case '0':
			out = append(out, "")
		case 'b':
			out = append(out, "\b")
		case 'f':
			out = append(out, "\f")
		case 'r':
			out = append(out, "\r")
		case 'v':
			out = append(out, "\v")
		default:
			out = append(out, s[i:i+1])
		}
	}
	return out, nil
}

// readLine returns the next line without terminator (and without a trailing
// "\r" when eol is '\n'); ok is false at end of input.
func readLine(r *bufio.Reader, eol byte) (line []byte, ok bool, err error) {
	line, err = r.ReadBytes(eol)
	if err == io.EOF {
		if len(line) == 0 {
			return nil, false, nil
		}
		err = nil
	}
	if err != nil {
		return nil, false, err
	}
	line = bytes.TrimSuffix(line, []byte{eol})
	if eol == '\n' {
		line = bytes.TrimSuffix(line, []byte("\r"))
	}
	return line, true, nil
}

func pasteParallel(out *bufio.Writer, readers []*bufio.Reader, delims []string, eol byte) error {
	done := make([]bool, len(readers))
	for {
		var row []byte
		got := false
		for i, r := range readers {
			if !done[i] {
				line, ok, err := readLine(r, eol)
				if err != nil {
					return err
				}
				if ok {
					got = true
					row = append(row, line...)
				} else {
					done[i] = true
				}
			}
			if i < len(readers)-1 {
				row = append(row, delims[i%len(delims)]...)
			}
		}
		if !got {
			return nil
		}
		out.Write(row)
		out.WriteByte(eol)
	}
}

func pasteSerial(out *bufio.Writer, readers []*bufio.Reader, delims []string, eol byte) error {
	for _, r := range readers {
		n := 0
		for {
			line, ok, err := readLine(r, eol)
			if err != nil {
				return err
			}
			if !ok {
				break
			}
			if n > 0 {
				out.WriteString(delims[(n-1)%len(delims)])
			}
			out.Write(line)
			n++
		}
		out.WriteByte(eol)
	}
	return nil
}
