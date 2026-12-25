// nl - number lines of files (GNU coreutils style).
//
// Line endings: a line holding only "\r" (an empty CRLF line) counts as empty
// for -b t and -l, and section delimiter lines are recognised with or without
// a trailing "\r". Line text, including any "\r", is written unchanged.
// -b pBRE uses Go regular expression syntax rather than POSIX BRE.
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
	"strconv"
	"strings"

	"wintools/internal/fsutil"
)

const usage = `Usage: nl [OPTION]... [FILE]...
Write each FILE to standard output, with line numbers added.

With no FILE, or when FILE is -, read standard input.

Mandatory arguments to long options are mandatory for short options too.
  -b, --body-numbering=STYLE      use STYLE for numbering body lines
  -d, --section-delimiter=CC      use CC for logical page delimiters
  -f, --footer-numbering=STYLE    use STYLE for numbering footer lines
  -h, --header-numbering=STYLE    use STYLE for numbering header lines
  -i, --line-increment=NUMBER     line number increment at each line
  -l, --join-blank-lines=NUMBER   group of NUMBER empty lines counted as one
  -n, --number-format=FORMAT      insert line numbers according to FORMAT
  -p, --no-renumber               do not reset line numbers for each section
  -s, --number-separator=STRING   add STRING after (possible) line number
  -v, --starting-line-number=NUMBER  first line number for each section
  -w, --number-width=NUMBER       use NUMBER columns for line numbers
      --help        display this help and exit
      --version     output version information and exit

Default options are: -bt -d'\:' -fn -hn -i1 -l1 -n'rn' -s<TAB> -v1 -w6

CC are two delimiter characters used to construct logical page delimiters;
a missing second character implies ':'.

STYLE is one of:

  a      number all lines
  t      number only nonempty lines
  n      number no lines
  pBRE   number only lines that contain a match for the basic regular
         expression, BRE

FORMAT is one of:

  ln     left justified, no leading zeros
  rn     right justified, no leading zeros
  rz     right justified, leading zeros

Wildcards in FILE are expanded.
`

// style decides which lines of a section get numbers.
type style struct {
	kind byte // 'a', 't', 'n' or 'p'
	re   *regexp.Regexp
}

type options struct {
	body, header, footer style
	delim                string
	incr, start          int64
	blankJoin            int64
	format               string
	noRenumber           bool
	sep                  string
	width                int
}

const (
	secHeader = iota
	secBody
	secFooter
)

type state struct {
	num     int64
	section int
	blanks  int64
}

func main() {
	o := options{
		body: style{kind: 't'}, header: style{kind: 'n'}, footer: style{kind: 'n'},
		delim: `\:`, incr: 1, start: 1, blankJoin: 1, format: "rn", sep: "\t", width: 6,
	}
	var files []string

	set := func(opt byte, v string) {
		switch opt {
		case 'b', 'h', 'f':
			s, err := parseStyle(v)
			if err != nil {
				what := map[byte]string{'b': "body", 'h': "header", 'f': "footer"}[opt]
				if err == errBadStyle {
					fatalUsage(fmt.Sprintf("invalid %s numbering style: '%s'", what, v))
				}
				fatal(err.Error())
			}
			switch opt {
			case 'b':
				o.body = s
			case 'h':
				o.header = s
			default:
				o.footer = s
			}
		case 'd':
			switch len(v) {
			case 0:
				o.delim = ""
			case 1:
				o.delim = v + ":"
			default:
				o.delim = v
			}
		case 'i', 'v', 'l', 'w':
			n, err := strconv.ParseInt(v, 10, 64)
			names := map[byte]string{'i': "line number increment", 'v': "starting line number",
				'l': "line number of blank lines", 'w': "line number field width"}
			if err != nil || (opt == 'w' && (n < 1 || n > 1<<20)) || (opt == 'l' && n < 1) || (opt == 'i' && n < 0) {
				fatal(fmt.Sprintf("invalid %s: '%s'", names[opt], v))
			}
			switch opt {
			case 'i':
				o.incr = n
			case 'v':
				o.start = n
			case 'l':
				o.blankJoin = n
			default:
				o.width = int(n)
			}
		case 'n':
			if v != "ln" && v != "rn" && v != "rz" {
				fatalUsage(fmt.Sprintf("invalid line numbering format: '%s'", v))
			}
			o.format = v
		case 's':
			o.sep = v
		}
	}
	longs := map[string]byte{
		"body-numbering": 'b', "section-delimiter": 'd', "footer-numbering": 'f',
		"header-numbering": 'h', "line-increment": 'i', "join-blank-lines": 'l',
		"number-format": 'n', "number-separator": 's', "starting-line-number": 'v',
		"number-width": 'w',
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
			case "--no-renumber":
				o.noRenumber = true
				continue
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("nl (wintools) 0.1")
				return
			}
			opt, ok := longs[name[2:]]
			if !ok {
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
			if !hasVal {
				if len(args) == 0 {
					fatalUsage(fmt.Sprintf("option '%s' requires an argument", name))
				}
				val, args = args[0], args[1:]
			}
			set(opt, val)
		default:
			short := arg[1:]
			for i := 0; i < len(short); i++ {
				ch := short[i]
				switch ch {
				case 'p':
					o.noRenumber = true
				case 'b', 'd', 'f', 'h', 'i', 'l', 'n', 's', 'v', 'w':
					val := short[i+1:]
					if val == "" {
						if len(args) == 0 {
							fatalUsage(fmt.Sprintf("option requires an argument -- '%c'", ch))
						}
						val, args = args[0], args[1:]
					}
					set(ch, val)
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

	out := bufio.NewWriterSize(os.Stdout, 64*1024)
	st := &state{num: o.start, section: secBody}
	status := 0
	for _, name := range files {
		if err := nlFile(out, name, o, st); err != nil {
			out.Flush()
			fmt.Fprintf(os.Stderr, "nl: %s: %s\n", name, reason(err))
			status = 1
		}
	}
	if err := out.Flush(); err != nil {
		fmt.Fprintf(os.Stderr, "nl: write error: %s\n", reason(err))
		status = 1
	}
	os.Exit(status)
}

var errBadStyle = errors.New("bad style")

func parseStyle(v string) (style, error) {
	switch {
	case v == "a" || v == "t" || v == "n":
		return style{kind: v[0]}, nil
	case strings.HasPrefix(v, "p"):
		re, err := regexp.Compile(v[1:])
		if err != nil {
			return style{}, fmt.Errorf("invalid regular expression '%s': %v", v[1:], err)
		}
		return style{kind: 'p', re: re}, nil
	}
	return style{}, errBadStyle
}

func fatal(msg string) {
	fmt.Fprintf(os.Stderr, "nl: %s\n", msg)
	os.Exit(1)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "nl: %s\nTry 'nl --help' for more information.\n", msg)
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

// formatNum renders n according to format ("ln", "rn" or "rz") and width.
func formatNum(n int64, format string, width int) string {
	switch format {
	case "ln":
		return fmt.Sprintf("%-*d", width, n)
	case "rz":
		if n < 0 {
			return "-" + fmt.Sprintf("%0*d", width-1, -n)
		}
		return fmt.Sprintf("%0*d", width, n)
	default:
		return fmt.Sprintf("%*d", width, n)
	}
}

// sectionOf reports whether text is a section delimiter line, and which.
func sectionOf(text, delim string) (int, bool) {
	if delim == "" || len(text) == 0 || len(text)%len(delim) != 0 || strings.Count(text, delim) != len(text)/len(delim) {
		return 0, false
	}
	switch len(text) / len(delim) {
	case 3:
		return secHeader, true
	case 2:
		return secBody, true
	case 1:
		return secFooter, true
	}
	return 0, false
}

func nlFile(out *bufio.Writer, name string, o options, st *state) error {
	f, err := openInput(name)
	if err != nil {
		return err
	}
	defer f.Close()
	br := bufio.NewReaderSize(f, 64*1024)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			nlLine(out, line, o, st)
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// nlLine writes one input line (with its terminator, if any) numbered.
func nlLine(out *bufio.Writer, line []byte, o options, st *state) {
	text := bytes.TrimSuffix(bytes.TrimSuffix(line, []byte("\n")), []byte("\r"))
	if sec, ok := sectionOf(string(text), o.delim); ok {
		st.section = sec
		st.blanks = 0
		if sec == secHeader && !o.noRenumber {
			st.num = o.start
		}
		out.WriteString("\n")
		return
	}
	s := o.body
	switch st.section {
	case secHeader:
		s = o.header
	case secFooter:
		s = o.footer
	}
	number := false
	switch s.kind {
	case 'a':
		if len(text) == 0 {
			st.blanks++
			if st.blanks >= o.blankJoin {
				number, st.blanks = true, 0
			}
		} else {
			number, st.blanks = true, 0
		}
	case 't':
		number = len(text) > 0
	case 'p':
		number = s.re.Match(text)
	}
	if number {
		out.WriteString(formatNum(st.num, o.format, o.width))
		out.WriteString(o.sep)
		st.num += o.incr
	} else {
		out.WriteString(strings.Repeat(" ", o.width+len(o.sep)))
	}
	out.Write(line)
	if line[len(line)-1] != '\n' {
		out.WriteString("\n")
	}
}
