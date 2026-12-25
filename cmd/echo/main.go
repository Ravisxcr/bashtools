// echo - display a line of text (GNU coreutils style).
package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"
)

const usage = `Usage: echo [SHORT-OPTION]... [STRING]...
  or:  echo LONG-OPTION
Echo the STRING(s) to standard output.

  -n             do not output the trailing newline
  -e             enable interpretation of backslash escapes
  -E             disable interpretation of backslash escapes (default)
      --help     display this help and exit
      --version  output version information and exit

If -e is in effect, the following sequences are recognized:

  \\      backslash
  \a      alert (BEL)
  \b      backspace
  \c      produce no further output
  \e      escape
  \f      form feed
  \n      new line
  \r      carriage return
  \t      horizontal tab
  \v      vertical tab
  \0NNN   byte with octal value NNN (1 to 3 digits)
  \xHH    byte with hexadecimal value HH (1 to 2 digits)
`

func main() {
	args := os.Args[1:]

	if len(args) == 1 {
		switch args[0] {
		case "--help":
			fmt.Print(usage)
			return
		case "--version":
			fmt.Println("echo (wintools) 0.1")
			return
		}
	}

	newline, escapes := true, false
	for len(args) > 0 && isOptionCluster(args[0]) {
		for _, c := range args[0][1:] {
			switch c {
			case 'n':
				newline = false
			case 'e':
				escapes = true
			case 'E':
				escapes = false
			}
		}
		args = args[1:]
	}

	out := bufio.NewWriter(os.Stdout)
	defer out.Flush()

	for i, a := range args {
		if i > 0 {
			out.WriteByte(' ')
		}
		if escapes {
			if !writeEscaped(out, a) {
				return // \c: stop everything, including the newline
			}
		} else {
			out.WriteString(a)
		}
	}
	if newline {
		out.WriteByte('\n')
	}
}

// isOptionCluster reports whether s is "-" followed only by n, e and E.
func isOptionCluster(s string) bool {
	return len(s) > 1 && s[0] == '-' && strings.Trim(s[1:], "neE") == ""
}

// writeEscaped writes s with backslash escapes interpreted. It returns false
// if a \c was seen and output must stop.
func writeEscaped(w *bufio.Writer, s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 == len(s) {
			w.WriteByte(s[i])
			continue
		}
		i++
		switch s[i] {
		case '\\':
			w.WriteByte('\\')
		case 'a':
			w.WriteByte('\a')
		case 'b':
			w.WriteByte('\b')
		case 'c':
			return false
		case 'e':
			w.WriteByte(0x1b)
		case 'f':
			w.WriteByte('\f')
		case 'n':
			w.WriteByte('\n')
		case 'r':
			w.WriteByte('\r')
		case 't':
			w.WriteByte('\t')
		case 'v':
			w.WriteByte('\v')
		case '0':
			v, n := 0, 0
			for n < 3 && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '7' {
				v = v*8 + int(s[i+1]-'0')
				i++
				n++
			}
			w.WriteByte(byte(v))
		case 'x':
			v, n := 0, 0
			for n < 2 && i+1 < len(s) && isHex(s[i+1]) {
				v = v*16 + hexVal(s[i+1])
				i++
				n++
			}
			if n == 0 {
				w.WriteString(`\x`)
			} else {
				w.WriteByte(byte(v))
			}
		default:
			w.WriteByte('\\')
			w.WriteByte(s[i])
		}
	}
	return true
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func hexVal(c byte) int {
	switch {
	case c >= 'a':
		return int(c-'a') + 10
	case c >= 'A':
		return int(c-'A') + 10
	}
	return int(c - '0')
}
