// join - join lines of two files on a common field (GNU coreutils style).
//
// Line endings: a trailing "\r" is removed from every input line before it is
// split into fields, so the last field of CRLF input compares and prints
// cleanly. Output lines end in "\n".
//
// Keys are compared byte-wise (as in the C locale), ASCII case-insensitively
// with -i. Input order is not checked; unsorted input silently gives
// incomplete output.
package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strconv"
	"strings"

	"wintools/internal/fsutil"
)

const usage = `Usage: join [OPTION]... FILE1 FILE2
For each pair of input lines with identical join fields, write a line to
standard output.  The default join field is the first, delimited by blanks.

When FILE1 or FILE2 (not both) is -, read standard input.

  -a FILENUM        also print unpairable lines from file FILENUM, where
                      FILENUM is 1 or 2, corresponding to FILE1 or FILE2
  -e STRING         replace missing (empty) input fields with STRING;
                      I.e., missing fields specified with '-12jo' options
  -i, --ignore-case  ignore differences in case when comparing fields
  -j FIELD          equivalent to '-1 FIELD -2 FIELD'
  -o FORMAT         obey FORMAT while constructing output line
  -t CHAR           use CHAR as input and output field separator
  -v FILENUM        like -a FILENUM, but suppress joined output lines
  -1 FIELD          join on this FIELD of file 1
  -2 FIELD          join on this FIELD of file 2
      --header      treat the first line in each file as field headers,
                      print them without trying to pair them
      --nocheck-order  accepted for compatibility (order is never checked)
      --help        display this help and exit
      --version     output version information and exit

Unless -t CHAR is given, leading blanks separate fields and are ignored,
else fields are separated by CHAR.  Any FIELD is a field number counted
from 1.  FORMAT is one or more comma or blank separated specifications,
each being 'FILENUM.FIELD' or '0'.  Default FORMAT outputs the join field,
the remaining fields from FILE1, the remaining fields from FILE2, all
separated by CHAR.  If FORMAT is the keyword 'auto', then the first
line of each file determines the number of fields output for each line.

Important: FILE1 and FILE2 must be sorted on the join fields.
Wildcards in FILE are expanded.
`

// spec is one FORMAT item: file 0 means the join field, else file 1 or 2
// and a 0-based field index.
type spec struct{ file, field int }

type options struct {
	field      [2]int // 0-based join field per file
	sep        string // "" = blanks
	sepSet     bool
	unpaired   [2]bool
	onlyUnpair bool
	format     []spec
	formatAuto bool
	empty      string
	ignoreCase bool
	header     bool
}

func main() {
	var o options
	var files []string

	fieldNum := func(v string) int {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			fatal(fmt.Sprintf("invalid field number: '%s'", v))
		}
		return n - 1
	}
	fileNum := func(v string) int {
		if v != "1" && v != "2" {
			fatal(fmt.Sprintf("invalid file number: '%s'", v))
		}
		return int(v[0] - '1')
	}
	set := func(opt byte, v string) {
		switch opt {
		case '1':
			o.field[0] = fieldNum(v)
		case '2':
			o.field[1] = fieldNum(v)
		case 'j':
			n := fieldNum(v)
			o.field = [2]int{n, n}
		case 'a':
			o.unpaired[fileNum(v)] = true
		case 'v':
			o.unpaired[fileNum(v)] = true
			o.onlyUnpair = true
		case 'e':
			o.empty = v
		case 't':
			if len(v) > 1 && v != `\0` {
				fatal(fmt.Sprintf("multi-character tab '%s'", v))
			}
			if o.sepSet && o.sep != v {
				fatal("incompatible tabs")
			}
			o.sep, o.sepSet = v, true
		case 'o':
			if v == "auto" {
				o.formatAuto = true
				return
			}
			f, err := parseFormat(v)
			if err != nil {
				fatal(err.Error())
			}
			o.format = append(o.format, f...)
		}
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
			switch arg {
			case "--ignore-case":
				o.ignoreCase = true
			case "--header":
				o.header = true
			case "--nocheck-order":
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("join (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			short := arg[1:]
			for i := 0; i < len(short); i++ {
				ch := short[i]
				switch ch {
				case 'i':
					o.ignoreCase = true
				case '1', '2', 'j', 'a', 'v', 'e', 't', 'o':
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
	if o.formatAuto && len(o.format) > 0 {
		fatal("conflicting output formats")
	}
	if o.sep == `\0` {
		o.sep = "\x00"
	}

	files = fsutil.ExpandArgs(files)
	switch len(files) {
	case 0:
		fatalUsage("missing operand")
	case 1:
		fatalUsage(fmt.Sprintf("missing operand after '%s'", files[0]))
	case 2:
	default:
		fatalUsage(fmt.Sprintf("extra operand '%s'", files[2]))
	}
	if files[0] == "-" && files[1] == "-" {
		fatal("both files cannot be standard input")
	}

	var readers [2]*bufio.Reader
	for i, name := range files {
		if name == "-" {
			readers[i] = bufio.NewReaderSize(os.Stdin, 64*1024)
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
	err := join(out, readers[0], readers[1], o)
	if ferr := out.Flush(); err == nil {
		err = ferr
	}
	if err != nil {
		fatal(reason(err))
	}
}

func fatal(msg string) {
	fmt.Fprintf(os.Stderr, "join: %s\n", msg)
	os.Exit(1)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "join: %s\nTry 'join --help' for more information.\n", msg)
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

// parseFormat parses an -o FORMAT list such as "0,1.2 2.3".
func parseFormat(s string) ([]spec, error) {
	var out []spec
	items := strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })
	if len(items) == 0 {
		return nil, fmt.Errorf("invalid field specifier: '%s'", s)
	}
	for _, item := range items {
		if item == "0" {
			out = append(out, spec{0, 0})
			continue
		}
		f, n, ok := strings.Cut(item, ".")
		if !ok {
			return nil, fmt.Errorf("invalid field specifier: '%s'", item)
		}
		if f != "1" && f != "2" {
			return nil, fmt.Errorf("invalid file number in field spec: '%s'", item)
		}
		k, err := strconv.Atoi(n)
		if err != nil || k < 1 {
			return nil, fmt.Errorf("invalid field number: '%s'", n)
		}
		out = append(out, spec{int(f[0] - '0'), k - 1})
	}
	return out, nil
}

// splitFields splits a line into fields: on runs of blanks (ignoring leading
// ones) when sep is unset, else on every sep; an empty set sep makes the
// whole line one field.
func splitFields(line, sep string, sepSet bool) []string {
	switch {
	case !sepSet:
		return strings.FieldsFunc(line, func(r rune) bool { return r == ' ' || r == '\t' })
	case sep == "":
		return []string{line}
	}
	return strings.Split(line, sep)
}

type record struct {
	fields []string
	key    string
}

type input struct {
	r     *bufio.Reader
	o     *options
	n     int // 0 or 1
	peek  *record
	eof   bool
	first *record // first line read, for -o auto
}

func (in *input) readRecord() (*record, error) {
	line, err := in.r.ReadString('\n')
	if err == io.EOF {
		if line == "" {
			return nil, nil
		}
		err = nil
	}
	if err != nil {
		return nil, err
	}
	line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
	rec := &record{fields: splitFields(line, in.o.sep, in.o.sepSet)}
	if f := in.o.field[in.n]; f < len(rec.fields) {
		rec.key = rec.fields[f]
	}
	if in.first == nil {
		in.first = rec
	}
	return rec, nil
}

// next returns the next record, or nil at end of input.
func (in *input) next() (*record, error) {
	if in.peek != nil {
		r := in.peek
		in.peek = nil
		return r, nil
	}
	if in.eof {
		return nil, nil
	}
	r, err := in.readRecord()
	if r == nil && err == nil {
		in.eof = true
	}
	return r, err
}

func (in *input) unread(r *record) { in.peek = r }

// group returns the next run of records with equal keys.
func (in *input) group(cmp func(a, b string) int) ([]*record, error) {
	first, err := in.next()
	if first == nil || err != nil {
		return nil, err
	}
	g := []*record{first}
	for {
		r, err := in.next()
		if err != nil {
			return nil, err
		}
		if r == nil {
			return g, nil
		}
		if cmp(r.key, first.key) != 0 {
			in.unread(r)
			return g, nil
		}
		g = append(g, r)
	}
}

func compareKeys(ignoreCase bool) func(a, b string) int {
	return func(a, b string) int {
		if ignoreCase {
			a, b = asciiUpper(a), asciiUpper(b)
		}
		return strings.Compare(a, b)
	}
}

func asciiUpper(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'a' && c <= 'z' {
			b[i] = c - 32
		}
	}
	return string(b)
}

type printer struct {
	w      *bufio.Writer
	o      *options
	outSep string
	format []spec
}

// line writes the output for a pair; r1 or r2 may be nil for unpaired lines.
func (p *printer) line(r1, r2 *record) {
	var parts []string
	get := func(r *record, i int) string {
		if r != nil && i < len(r.fields) {
			return r.fields[i]
		}
		return p.o.empty
	}
	key := func() string {
		if r1 != nil {
			return get(r1, p.o.field[0])
		}
		return get(r2, p.o.field[1])
	}
	if p.format != nil {
		for _, s := range p.format {
			switch s.file {
			case 0:
				parts = append(parts, key())
			case 1:
				parts = append(parts, get(r1, s.field))
			default:
				parts = append(parts, get(r2, s.field))
			}
		}
	} else {
		parts = append(parts, key())
		for n, r := range []*record{r1, r2} {
			if r == nil {
				continue
			}
			for i, f := range r.fields {
				if i != p.o.field[n] {
					parts = append(parts, f)
				}
			}
		}
	}
	p.w.WriteString(strings.Join(parts, p.outSep))
	p.w.WriteByte('\n')
}

func join(w *bufio.Writer, r1, r2 *bufio.Reader, o options) error {
	in := [2]*input{{r: r1, o: &o, n: 0}, {r: r2, o: &o, n: 1}}
	cmp := compareKeys(o.ignoreCase)
	p := &printer{w: w, o: &o, outSep: " ", format: o.format}
	if o.sepSet {
		p.outSep = o.sep
	}

	var hdr [2]*record
	if o.header {
		for i := range in {
			r, err := in[i].next()
			if err != nil {
				return err
			}
			hdr[i] = r
		}
	}
	// Prime both inputs so -o auto can see each file's first line.
	var g [2][]*record
	for i := range in {
		var err error
		if g[i], err = in[i].group(cmp); err != nil {
			return err
		}
	}
	if o.formatAuto {
		p.format = []spec{{0, 0}}
		for n := 0; n < 2; n++ {
			if in[n].first != nil {
				for k := range in[n].first.fields {
					if k != o.field[n] {
						p.format = append(p.format, spec{n + 1, k})
					}
				}
			}
		}
	}
	if hdr[0] != nil || hdr[1] != nil {
		p.line(hdr[0], hdr[1])
	}

	advance := func(i int) error {
		var err error
		g[i], err = in[i].group(cmp)
		return err
	}
	for g[0] != nil && g[1] != nil {
		c := cmp(g[0][0].key, g[1][0].key)
		switch {
		case c < 0:
			if o.unpaired[0] {
				for _, r := range g[0] {
					p.line(r, nil)
				}
			}
			if err := advance(0); err != nil {
				return err
			}
		case c > 0:
			if o.unpaired[1] {
				for _, r := range g[1] {
					p.line(nil, r)
				}
			}
			if err := advance(1); err != nil {
				return err
			}
		default:
			if !o.onlyUnpair {
				for _, a := range g[0] {
					for _, b := range g[1] {
						p.line(a, b)
					}
				}
			}
			if err := advance(0); err != nil {
				return err
			}
			if err := advance(1); err != nil {
				return err
			}
		}
	}
	for i := 0; i < 2; i++ {
		for g[i] != nil {
			if o.unpaired[i] {
				for _, r := range g[i] {
					if i == 0 {
						p.line(r, nil)
					} else {
						p.line(nil, r)
					}
				}
			}
			if err := advance(i); err != nil {
				return err
			}
		}
	}
	return nil
}
