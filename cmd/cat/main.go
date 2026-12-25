// cat - concatenate files and print on the standard output (GNU coreutils style).
package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"wintools/internal/fsutil"
)

const usage = `Usage: cat [OPTION]... [FILE]...
Concatenate FILE(s) to standard output.
With no FILE, or when FILE is -, read standard input.

  -A, --show-all           equivalent to -vET
  -b, --number-nonblank    number nonempty output lines, overrides -n
  -e                       equivalent to -vE
  -E, --show-ends          display $ at end of each line
  -n, --number             number all output lines
  -s, --squeeze-blank      suppress repeated empty output lines
  -t                       equivalent to -vT
  -T, --show-tabs          display TAB characters as ^I
  -u                       (ignored)
  -v, --show-nonprinting   use ^ and M- notation, except for LFD and TAB
      --help               display this help and exit
      --version            output version information and exit

Wildcards in FILE are expanded.
`

type options struct {
	number, nonblank, squeeze bool
	ends, tabs, nonprinting   bool
}

func (o options) plain() bool {
	return !o.number && !o.nonblank && !o.squeeze && !o.ends && !o.tabs && !o.nonprinting
}

// state carries line-numbering state across files.
type state struct {
	lineNo    int
	atLineBeg bool
	prevBlank bool
}

func main() {
	var o options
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
			switch arg[2:] {
			case "show-all":
				o.nonprinting, o.ends, o.tabs = true, true, true
			case "number-nonblank":
				o.nonblank = true
			case "show-ends":
				o.ends = true
			case "number":
				o.number = true
			case "squeeze-blank":
				o.squeeze = true
			case "show-tabs":
				o.tabs = true
			case "show-nonprinting":
				o.nonprinting = true
			case "help":
				fmt.Print(usage)
				return
			case "version":
				fmt.Println("cat (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			for _, c := range arg[1:] {
				switch c {
				case 'A':
					o.nonprinting, o.ends, o.tabs = true, true, true
				case 'b':
					o.nonblank = true
				case 'e':
					o.nonprinting, o.ends = true, true
				case 'E':
					o.ends = true
				case 'n':
					o.number = true
				case 's':
					o.squeeze = true
				case 't':
					o.nonprinting, o.tabs = true, true
				case 'T':
					o.tabs = true
				case 'u':
				case 'v':
					o.nonprinting = true
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", c))
				}
			}
		}
	}
	if o.nonblank {
		o.number = false
	}

	if len(files) == 0 {
		files = []string{"-"}
	} else {
		files = fsutil.ExpandArgs(files)
	}

	out := bufio.NewWriterSize(os.Stdout, 64*1024)
	st := &state{atLineBeg: true}
	status := 0
	for _, f := range files {
		if err := cat(out, f, o, st); err != nil {
			out.Flush()
			fmt.Fprintf(os.Stderr, "cat: %s: %s\n", f, reason(err))
			status = 1
		}
	}
	if err := out.Flush(); err != nil {
		fmt.Fprintf(os.Stderr, "cat: write error: %s\n", reason(err))
		status = 1
	}
	os.Exit(status)
}

func cat(out *bufio.Writer, name string, o options, st *state) error {
	var r io.Reader = os.Stdin
	if name != "-" {
		fi, err := os.Stat(name)
		if err != nil {
			return err
		}
		if fi.IsDir() {
			return errors.New("Is a directory")
		}
		fh, err := os.Open(name)
		if err != nil {
			return err
		}
		defer fh.Close()
		r = fh
	}
	if o.plain() {
		_, err := io.Copy(out, r)
		return err
	}
	return catFormatted(out, r, o, st)
}

func catFormatted(out *bufio.Writer, r io.Reader, o options, st *state) error {
	in := bufio.NewReaderSize(r, 64*1024)
	for {
		c, err := in.ReadByte()
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}

		if st.atLineBeg {
			blank := c == '\n'
			if blank && o.squeeze && st.prevBlank {
				// swallow repeated blank line
				continue
			}
			st.prevBlank = blank
			if o.nonblank && !blank || o.number {
				st.lineNo++
				fmt.Fprintf(out, "%6d\t", st.lineNo)
			}
			st.atLineBeg = false
		}

		switch {
		case c == '\n':
			if o.ends {
				out.WriteByte('$')
			}
			out.WriteByte('\n')
			st.atLineBeg = true
		case c == '\t':
			if o.tabs {
				out.WriteString("^I")
			} else {
				out.WriteByte('\t')
			}
		case o.nonprinting:
			writeNonPrinting(out, c)
		default:
			out.WriteByte(c)
		}
	}
}

// writeNonPrinting renders c using ^ and M- notation.
func writeNonPrinting(out *bufio.Writer, c byte) {
	if c >= 128 {
		out.WriteString("M-")
		c -= 128
	}
	switch {
	case c < 32:
		out.WriteByte('^')
		out.WriteByte(c + 64)
	case c == 127:
		out.WriteString("^?")
	default:
		out.WriteByte(c)
	}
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

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "cat: %s\nTry 'cat --help' for more information.\n", msg)
	os.Exit(1)
}
