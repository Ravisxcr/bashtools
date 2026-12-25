// wc - print newline, word, and byte counts for each file (GNU coreutils style).
package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"wintools/internal/fsutil"
)

const usage = `Usage: wc [OPTION]... [FILE]...
Print newline, word, and byte counts for each FILE, and a total line if
more than one FILE is specified. With no FILE, or when FILE is -, read
standard input.

  -c, --bytes           print the byte counts
  -m, --chars           print the character counts
  -l, --lines           print the newline counts
  -L, --max-line-length print the maximum display width
  -w, --words           print the word counts
      --help            display this help and exit
      --version         output version information and exit

The default is to print lines, words and bytes.
`

type counts struct {
	lines, words, chars, bytes, maxLen int64
}

type options struct {
	lines, words, chars, bytes, maxLen bool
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
			switch arg {
			case "--bytes":
				o.bytes = true
			case "--chars":
				o.chars = true
			case "--lines":
				o.lines = true
			case "--max-line-length":
				o.maxLen = true
			case "--words":
				o.words = true
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("wc (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			for _, opt := range arg[1:] {
				switch opt {
				case 'c':
					o.bytes = true
				case 'm':
					o.chars = true
				case 'l':
					o.lines = true
				case 'L':
					o.maxLen = true
				case 'w':
					o.words = true
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", opt))
				}
			}
		}
	}
	if !o.lines && !o.words && !o.chars && !o.bytes && !o.maxLen {
		o.lines, o.words, o.bytes = true, true, true
	}
	if len(files) == 0 {
		files = []string{"-"}
	}
	files = fsutil.ExpandArgs(files)

	type result struct {
		name string
		c    counts
	}
	var results []result
	var total counts
	status := 0
	usesStdin := false
	for _, f := range files {
		var r io.Reader
		if f == "-" {
			r = os.Stdin
			usesStdin = true
		} else {
			fi, err := os.Stat(f)
			if err == nil && fi.IsDir() {
				fmt.Fprintf(os.Stderr, "wc: %s: Is a directory\n", f)
				results = append(results, result{f, counts{}})
				status = 1
				continue
			}
			fh, err := os.Open(f)
			if err != nil {
				fmt.Fprintf(os.Stderr, "wc: %s: %s\n", f, reason(err))
				status = 1
				continue
			}
			defer fh.Close()
			r = fh
		}
		c, err := count(r)
		if err != nil {
			fmt.Fprintf(os.Stderr, "wc: %s: %s\n", f, reason(err))
			status = 1
		}
		results = append(results, result{f, c})
		total.lines += c.lines
		total.words += c.words
		total.chars += c.chars
		total.bytes += c.bytes
		if c.maxLen > total.maxLen {
			total.maxLen = c.maxLen
		}
	}

	nfields := 0
	for _, b := range []bool{o.lines, o.words, o.chars, o.bytes, o.maxLen} {
		if b {
			nfields++
		}
	}
	width := 0
	if nfields > 1 || len(results) > 1 {
		max := total.lines
		for _, v := range []int64{total.words, total.chars, total.bytes, total.maxLen} {
			if v > max {
				max = v
			}
		}
		width = len(strconv.FormatInt(max, 10))
		if usesStdin && width < 7 {
			width = 7
		}
	}

	out := bufio.NewWriter(os.Stdout)
	for _, r := range results {
		name := r.name
		if name == "-" && len(files) == 1 {
			name = ""
		}
		out.WriteString(format(r.c, o, width, name))
	}
	if len(results) > 1 {
		out.WriteString(format(total, o, width, "total"))
	}
	out.Flush()
	os.Exit(status)
}

func format(c counts, o options, width int, name string) string {
	var parts []string
	add := func(on bool, v int64) {
		if on {
			parts = append(parts, fmt.Sprintf("%*d", width, v))
		}
	}
	add(o.lines, c.lines)
	add(o.words, c.words)
	add(o.chars, c.chars)
	add(o.bytes, c.bytes)
	add(o.maxLen, c.maxLen)
	s := strings.Join(parts, " ")
	if name != "" {
		s += " " + name
	}
	return s + "\n"
}

// count scans r, computing all statistics at once.
func count(r io.Reader) (counts, error) {
	var c counts
	br := bufio.NewReaderSize(r, 64*1024)
	inWord := false
	var cur int64 // current display column
	for {
		ru, size, err := br.ReadRune()
		if err != nil {
			if err == io.EOF {
				if cur > c.maxLen {
					c.maxLen = cur
				}
				return c, nil
			}
			return c, err
		}
		c.bytes += int64(size)
		valid := !(ru == utf8.RuneError && size == 1)
		if valid {
			c.chars++
		}
		switch {
		case ru == '\n':
			c.lines++
			if cur > c.maxLen {
				c.maxLen = cur
			}
			cur = 0
			inWord = false
		case ru == '\t':
			cur = (cur/8 + 1) * 8
			inWord = false
		case ru == '\r' || ru == '\f' || ru == '\v':
			if ru == '\r' {
				cur = 0 // CR returns to column 0; CRLF never inflates -L
			}
			inWord = false
		case valid && unicode.IsSpace(ru) && ru != '\u00a0' && ru != '\u2007' && ru != '\u202f' && ru != '\u0085':
			cur++
			inWord = false
		case ru == ' ':
			cur++
			inWord = false
		default:
			if !inWord {
				c.words++
				inWord = true
			}
			if valid && unicode.IsPrint(ru) {
				cur += int64(runeWidth(ru))
			} else if !valid {
				cur++
			}
		}
	}
}

// runeWidth gives a rough display width: 2 for East Asian wide ranges,
// 0 for combining marks, 1 otherwise.
func runeWidth(r rune) int {
	switch {
	case unicode.Is(unicode.Mn, r), unicode.Is(unicode.Me, r):
		return 0
	case r >= 0x1100 && r <= 0x115F, r >= 0x2E80 && r <= 0xA4CF,
		r >= 0xAC00 && r <= 0xD7A3, r >= 0xF900 && r <= 0xFAFF,
		r >= 0xFE30 && r <= 0xFE6F, r >= 0xFF00 && r <= 0xFF60,
		r >= 0xFFE0 && r <= 0xFFE6, r >= 0x1F300 && r <= 0x1F64F,
		r >= 0x20000 && r <= 0x3FFFD:
		return 2
	}
	return 1
}

func reason(err error) string {
	s := err.Error()
	if i := strings.LastIndex(s, ": "); i >= 0 {
		s = s[i+2:]
	}
	if strings.Contains(s, "cannot find") || strings.Contains(s, "no such file") {
		return "No such file or directory"
	}
	return s
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "wc: %s\nTry 'wc --help' for more information.\n", msg)
	os.Exit(2)
}
