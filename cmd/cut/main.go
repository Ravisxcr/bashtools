// cut - remove sections from each line of files (GNU coreutils style).
//
// Line endings: a trailing "\r" (CRLF input) is removed before the line is cut
// and written back after the cut line, so the last field never carries a
// stray carriage return and CRLF files stay CRLF.
//
// Unlike GNU cut, which treats -c exactly like -b, -c counts UTF-8 characters.
package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"wintools/internal/fsutil"
)

const usage = `Usage: cut OPTION... [FILE]...
Print selected parts of lines from each FILE to standard output.

With no FILE, or when FILE is -, read standard input.

Mandatory arguments to long options are mandatory for short options too.
  -b, --bytes=LIST        select only these bytes
  -c, --characters=LIST   select only these characters
  -d, --delimiter=DELIM   use DELIM instead of TAB for field delimiter
  -f, --fields=LIST       select only these fields;  also print any line
                            that contains no delimiter character, unless
                            the -s option is specified
  -n                      (ignored)
      --complement        complement the set of selected bytes, characters
                            or fields
  -s, --only-delimited    do not print lines not containing delimiters
      --output-delimiter=STRING  use STRING as the output delimiter
                            the default is to use the input delimiter
  -z, --zero-terminated   line delimiter is NUL, not newline
      --help              display this help and exit
      --version           output version information and exit

Use one, and only one of -b, -c or -f.  Each LIST is made up of one
range, or many ranges separated by commas.  Selected input is written
in the same order that it is read, and is written exactly once.
Each range is one of:

  N     N'th byte, character or field, counted from 1
  N-    from N'th byte, character or field, to end of line
  N-M   from N'th to M'th (included) byte, character or field
  -M    from first to M'th (included) byte, character or field

Wildcards in FILE are expanded.
`

const (
	modeNone = iota
	modeBytes
	modeChars
	modeFields
)

// rng is an inclusive 1-based range; hi == math.MaxInt means "to end".
type rng struct{ lo, hi int }

type options struct {
	mode       int
	list       []rng
	delim      string
	delimSet   bool
	outDelim   string
	outSet     bool
	onlyDelim  bool
	complement bool
	eol        byte
}

func main() {
	o := options{delim: "\t", eol: '\n'}
	var files []string
	var listArg string

	setList := func(mode int, v string) {
		if o.mode != modeNone {
			fatalUsage("only one type of list may be specified")
		}
		o.mode, listArg = mode, v
	}
	setDelim := func(v string) {
		if utf8.RuneCountInString(v) != 1 {
			fatalUsage("the delimiter must be a single character")
		}
		o.delim, o.delimSet = v, true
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
			case "--bytes":
				setList(modeBytes, needVal())
			case "--characters":
				setList(modeChars, needVal())
			case "--fields":
				setList(modeFields, needVal())
			case "--delimiter":
				setDelim(needVal())
			case "--output-delimiter":
				o.outDelim, o.outSet = needVal(), true
			case "--only-delimited":
				o.onlyDelim = true
			case "--complement":
				o.complement = true
			case "--zero-terminated":
				o.eol = 0
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("cut (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			short := arg[1:]
			for i := 0; i < len(short); i++ {
				ch := short[i]
				switch ch {
				case 'n':
				case 's':
					o.onlyDelim = true
				case 'z':
					o.eol = 0
				case 'b', 'c', 'f', 'd':
					val := short[i+1:]
					if val == "" {
						if len(args) == 0 {
							fatalUsage(fmt.Sprintf("option requires an argument -- '%c'", ch))
						}
						val = args[0]
						args = args[1:]
					}
					switch ch {
					case 'b':
						setList(modeBytes, val)
					case 'c':
						setList(modeChars, val)
					case 'f':
						setList(modeFields, val)
					case 'd':
						setDelim(val)
					}
					i = len(short)
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", ch))
				}
			}
		}
	}

	if o.mode == modeNone {
		fatalUsage("you must specify a list of bytes, characters, or fields")
	}
	if o.delimSet && o.mode != modeFields {
		fatalUsage("an input delimiter may be specified only when operating on fields")
	}
	if o.onlyDelim && o.mode != modeFields {
		fatalUsage("suppressing non-delimited lines makes sense\n\tonly when operating on fields")
	}
	list, err := parseList(listArg)
	if err != nil {
		fatalUsage(err.Error())
	}
	if o.complement {
		list = complement(list)
	}
	o.list = list
	if !o.outSet {
		o.outDelim = o.delim
	}

	if len(files) == 0 {
		files = []string{"-"}
	}
	files = fsutil.ExpandArgs(files)

	out := bufio.NewWriterSize(os.Stdout, 64*1024)
	status := 0
	for _, name := range files {
		if err := cutFile(out, name, o); err != nil {
			out.Flush()
			fmt.Fprintf(os.Stderr, "cut: %s: %s\n", name, reason(err))
			status = 1
		}
	}
	if err := out.Flush(); err != nil {
		fmt.Fprintf(os.Stderr, "cut: write error: %s\n", reason(err))
		status = 1
	}
	os.Exit(status)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "cut: %s\nTry 'cut --help' for more information.\n", msg)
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

// parseList parses a LIST such as "1,3-5,7-" into sorted, merged ranges.
func parseList(s string) ([]rng, error) {
	var list []rng
	invalid := fmt.Errorf("invalid byte, character or field list")
	if s == "" {
		return nil, invalid
	}
	for _, item := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }) {
		lo, hi := 1, math.MaxInt
		num := func(p string) (int, error) {
			n, err := strconv.Atoi(p)
			if err != nil {
				for _, c := range p {
					if c < '0' || c > '9' {
						return 0, invalid
					}
				}
				n = math.MaxInt // all digits: overflow, treat as huge
			}
			if n == 0 {
				return 0, fmt.Errorf("byte/character positions and fields are numbered from 1")
			}
			return n, nil
		}
		a, b, isRange := strings.Cut(item, "-")
		var err error
		switch {
		case !isRange:
			if lo, err = num(a); err != nil {
				return nil, err
			}
			hi = lo
		case a == "" && b == "":
			return nil, fmt.Errorf("invalid range with no endpoint: -")
		default:
			if a != "" {
				if lo, err = num(a); err != nil {
					return nil, err
				}
			}
			if b != "" {
				if hi, err = num(b); err != nil {
					return nil, err
				}
			}
			if hi < lo {
				return nil, fmt.Errorf("invalid decreasing range")
			}
		}
		list = append(list, rng{lo, hi})
	}
	if len(list) == 0 {
		return nil, invalid
	}
	return merge(list), nil
}

func merge(list []rng) []rng {
	sort.Slice(list, func(i, j int) bool { return list[i].lo < list[j].lo })
	out := []rng{list[0]}
	for _, r := range list[1:] {
		last := &out[len(out)-1]
		if last.hi == math.MaxInt || r.lo <= last.hi+1 {
			if r.hi > last.hi {
				last.hi = r.hi
			}
			continue
		}
		out = append(out, r)
	}
	return out
}

// complement inverts merged ranges over 1..MaxInt.
func complement(list []rng) []rng {
	var out []rng
	next := 1
	for _, r := range list {
		if r.lo > next {
			out = append(out, rng{next, r.lo - 1})
		}
		if r.hi == math.MaxInt {
			return out
		}
		next = r.hi + 1
	}
	return append(out, rng{next, math.MaxInt})
}

// selected reports whether position i (1-based) is in list, and which range.
func selected(list []rng, i int) (bool, int) {
	for k, r := range list {
		if i < r.lo {
			return false, -1
		}
		if i <= r.hi {
			return true, k
		}
	}
	return false, -1
}

func cutFile(out *bufio.Writer, name string, o options) error {
	f, err := openInput(name)
	if err != nil {
		return err
	}
	defer f.Close()
	br := bufio.NewReaderSize(f, 64*1024)
	for {
		line, err := br.ReadBytes(o.eol)
		if len(line) > 0 {
			line = bytes.TrimSuffix(line, []byte{o.eol})
			cr := o.eol == '\n' && bytes.HasSuffix(line, []byte("\r"))
			if cr {
				line = line[:len(line)-1]
			}
			if res, ok := cutLine(line, o); ok {
				out.Write(res)
				if cr {
					out.WriteByte('\r')
				}
				out.WriteByte(o.eol)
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

// cutLine returns the selected part of line (without terminator) and whether
// the line should be printed at all.
func cutLine(line []byte, o options) ([]byte, bool) {
	var res []byte
	switch o.mode {
	case modeBytes, modeChars:
		pos, lastRange := 0, -1
		for i := 0; i < len(line); {
			size := 1
			if o.mode == modeChars {
				_, size = utf8.DecodeRune(line[i:])
			}
			pos++
			if ok, k := selected(o.list, pos); ok {
				if o.outSet && lastRange >= 0 && k != lastRange {
					res = append(res, o.outDelim...)
				}
				lastRange = k
				res = append(res, line[i:i+size]...)
			}
			i += size
		}
		return res, true
	default:
		fields := bytes.Split(line, []byte(o.delim))
		if len(fields) == 1 {
			if o.onlyDelim {
				return nil, false
			}
			return line, true
		}
		first := true
		for i, f := range fields {
			if ok, _ := selected(o.list, i+1); ok {
				if !first {
					res = append(res, o.outDelim...)
				}
				res = append(res, f...)
				first = false
			}
		}
		return res, true
	}
}
