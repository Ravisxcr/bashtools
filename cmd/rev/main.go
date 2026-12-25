// rev - reverse lines characterwise (util-linux style).
//
// Characters are UTF-8 runes; bytes that are not valid UTF-8 are reversed as
// single bytes and passed through unchanged. A line's terminator is kept at
// its end, and so is a trailing "\r" (CRLF input), rather than being moved to
// the front of the reversed line. A last line without terminator is written
// without one.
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
	"unicode/utf8"

	"wintools/internal/fsutil"
)

const usage = `Usage: rev [options] [file ...]

Reverse lines characterwise.

Options:
 -0, --zero     zero termination, use NUL as line delimiter
 -h, --help     display this help
 -V, --version  display version

Wildcards in FILE are expanded.
`

func main() {
	eol := byte('\n')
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
			switch arg {
			case "--zero":
				eol = 0
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("rev (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			for _, ch := range arg[1:] {
				switch ch {
				case '0':
					eol = 0
				case 'h':
					fmt.Print(usage)
					return
				case 'V':
					fmt.Println("rev (wintools) 0.1")
					return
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
		if err := revFile(out, name, eol); err != nil {
			out.Flush()
			fmt.Fprintf(os.Stderr, "rev: cannot open %s: %s\n", name, reason(err))
			status = 1
		}
	}
	if err := out.Flush(); err != nil {
		fmt.Fprintf(os.Stderr, "rev: write error: %s\n", reason(err))
		status = 1
	}
	os.Exit(status)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "rev: %s\nTry 'rev --help' for more information.\n", msg)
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

func revFile(out *bufio.Writer, name string, eol byte) error {
	f, err := openInput(name)
	if err != nil {
		return err
	}
	defer f.Close()
	br := bufio.NewReaderSize(f, 64*1024)
	for {
		line, err := br.ReadBytes(eol)
		if len(line) > 0 {
			var tail []byte
			if line[len(line)-1] == eol {
				line, tail = line[:len(line)-1], line[len(line)-1:]
				if eol == '\n' && bytes.HasSuffix(line, []byte("\r")) {
					line, tail = line[:len(line)-1], []byte("\r\n")
				}
			}
			out.Write(reverseRunes(line))
			out.Write(tail)
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// reverseRunes reverses b by UTF-8 character; invalid bytes stay single.
func reverseRunes(b []byte) []byte {
	out := make([]byte, len(b))
	j := len(b)
	for i := 0; i < len(b); {
		_, size := utf8.DecodeRune(b[i:])
		j -= size
		copy(out[j:], b[i:i+size])
		i += size
	}
	return out
}
