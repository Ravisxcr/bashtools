// tac - concatenate and print files in reverse (GNU coreutils style).
//
// Line endings: with the default "\n" separator a "\r" stays part of its
// line, so CRLF files reverse correctly line by line. -r uses Go regular
// expression syntax rather than POSIX BRE; empty regex matches are ignored.
// Each file is read into memory.
package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"
	"strings"

	"wintools/internal/fsutil"
)

const usage = `Usage: tac [OPTION]... [FILE]...
Write each FILE to standard output, last line first.

With no FILE, or when FILE is -, read standard input.

Mandatory arguments to long options are mandatory for short options too.
  -b, --before             attach the separator before instead of after
  -r, --regex              interpret the separator as a regular expression
  -s, --separator=STRING   use STRING as the separator instead of newline
      --help               display this help and exit
      --version            output version information and exit

Wildcards in FILE are expanded.
`

type options struct {
	before, regex bool
	sep           string
}

func main() {
	o := options{sep: "\n"}
	var files []string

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
			case "--before":
				o.before = true
			case "--regex":
				o.regex = true
			case "--separator":
				if !hasVal {
					if len(args) == 0 {
						fatalUsage(fmt.Sprintf("option '%s' requires an argument", name))
					}
					val, args = args[0], args[1:]
				}
				o.sep = val
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("tac (wintools) 0.1")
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
					o.before = true
				case 'r':
					o.regex = true
				case 's':
					val := short[i+1:]
					if val == "" {
						if len(args) == 0 {
							fatalUsage(fmt.Sprintf("option requires an argument -- '%c'", ch))
						}
						val, args = args[0], args[1:]
					}
					o.sep = val
					i = len(short)
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", ch))
				}
			}
		}
	}
	if o.sep == "" {
		fatal("separator cannot be empty")
	}
	var re *regexp.Regexp
	if o.regex {
		var err error
		if re, err = regexp.Compile(o.sep); err != nil {
			fatal(fmt.Sprintf("invalid regular expression: %v", err))
		}
	}

	if len(files) == 0 {
		files = []string{"-"}
	}
	files = fsutil.ExpandArgs(files)

	out := bufio.NewWriterSize(os.Stdout, 64*1024)
	status := 0
	for _, name := range files {
		data, err := readInput(name)
		if err != nil {
			out.Flush()
			fmt.Fprintf(os.Stderr, "tac: %s: %s\n", name, reason(err))
			status = 1
			continue
		}
		for _, rec := range reverse(data, matches(data, o.sep, re), o.before) {
			out.Write(rec)
		}
	}
	if err := out.Flush(); err != nil {
		fmt.Fprintf(os.Stderr, "tac: write error: %s\n", reason(err))
		status = 1
	}
	os.Exit(status)
}

func fatal(msg string) {
	fmt.Fprintf(os.Stderr, "tac: %s\n", msg)
	os.Exit(1)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "tac: %s\nTry 'tac --help' for more information.\n", msg)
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

func readInput(name string) ([]byte, error) {
	if name == "-" {
		return io.ReadAll(os.Stdin)
	}
	fi, err := os.Stat(name)
	if err != nil {
		return nil, err
	}
	if fi.IsDir() {
		return nil, errors.New("Is a directory")
	}
	return os.ReadFile(name)
}

// matches returns the [start, end) positions of every separator in data.
func matches(data []byte, sep string, re *regexp.Regexp) [][2]int {
	var out [][2]int
	if re != nil {
		for _, m := range re.FindAllIndex(data, -1) {
			if m[1] > m[0] {
				out = append(out, [2]int{m[0], m[1]})
			}
		}
		return out
	}
	for pos := 0; ; {
		i := bytes.Index(data[pos:], []byte(sep))
		if i < 0 {
			return out
		}
		out = append(out, [2]int{pos + i, pos + i + len(sep)})
		pos += i + len(sep)
	}
}

// reverse splits data at the separator matches and returns the records in
// output order. Records carry their separator after them, or before them with
// before set; a fragment without a separator keeps none, as in GNU tac.
func reverse(data []byte, ms [][2]int, before bool) [][]byte {
	var recs [][]byte
	if before {
		start := 0
		for _, m := range ms {
			recs = append(recs, data[start:m[0]])
			start = m[0]
		}
		recs = append(recs, data[start:])
	} else {
		start := 0
		for _, m := range ms {
			recs = append(recs, data[start:m[1]])
			start = m[1]
		}
		recs = append(recs, data[start:])
	}
	for i, j := 0, len(recs)-1; i < j; i, j = i+1, j-1 {
		recs[i], recs[j] = recs[j], recs[i]
	}
	return recs
}
