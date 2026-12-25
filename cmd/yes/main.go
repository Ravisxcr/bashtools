// yes - output a string repeatedly until killed (GNU coreutils style).
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
)

const usage = `Usage: yes [STRING]...
  or:  yes OPTION
Repeatedly output a line with all specified STRING(s), or 'y'.

      --help     display this help and exit
      --version  output version information and exit

Output stops silently when the reader goes away (broken pipe).
`

const bufSize = 64 * 1024

func main() {
	var operands []string
	args := os.Args[1:]
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "--":
			operands = append(operands, args...)
			args = nil
		case arg == "-" || !strings.HasPrefix(arg, "-"):
			operands = append(operands, arg)
		case strings.HasPrefix(arg, "--"):
			switch arg {
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("yes (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			fatalUsage(fmt.Sprintf("invalid option -- '%c'", arg[1]))
		}
	}

	err := repeat(os.Stdout, fillBuffer(line(operands), bufSize))
	if isBrokenPipe(err) {
		os.Exit(0)
	}
	fmt.Fprintf(os.Stderr, "yes: standard output: %v\n", err)
	os.Exit(1)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "yes: %s\nTry 'yes --help' for more information.\n", msg)
	os.Exit(1)
}

// line returns the text printed on each line, including the newline.
func line(operands []string) string {
	if len(operands) == 0 {
		return "y\n"
	}
	return strings.Join(operands, " ") + "\n"
}

// fillBuffer repeats s as many whole times as fit in about size bytes (at
// least once), so each write carries many lines.
func fillBuffer(s string, size int) []byte {
	n := size / len(s)
	if n < 1 {
		n = 1
	}
	return []byte(strings.Repeat(s, n))
}

// repeat writes buf to w until a write fails, and returns that error.
func repeat(w io.Writer, buf []byte) error {
	for {
		if _, err := w.Write(buf); err != nil {
			return err
		}
	}
}

// isBrokenPipe reports whether err means the reading end of the pipe closed.
// On Windows that surfaces as ERROR_BROKEN_PIPE (109) or ERROR_NO_DATA (232).
func isBrokenPipe(err error) bool {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno == syscall.EPIPE || errno == 109 || errno == 232
	}
	return errors.Is(err, os.ErrClosed)
}
