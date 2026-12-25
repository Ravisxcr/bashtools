// sort - sort lines of text files (GNU coreutils style).
package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"wintools/internal/fsutil"
)

const usage = `Usage: sort [OPTION]... [FILE]...
Write sorted concatenation of all FILE(s) to standard output.
With no FILE, or when FILE is -, read standard input.

Ordering options:
  -b, --ignore-leading-blanks  ignore leading blanks
  -f, --ignore-case            fold lower case to upper case characters
  -h, --human-numeric-sort     compare human readable numbers (e.g., 2K 1G)
  -n, --numeric-sort           compare according to string numerical value
  -r, --reverse                reverse the result of comparisons
  -V, --version-sort           natural sort of (version) numbers within text

Other options:
  -c, --check                  check for sorted input; do not sort
  -k, --key=KEYDEF             sort via a key; KEYDEF is F[.C][OPTS][,F[.C][OPTS]]
                                 OPTS is one or more of b, f, h, n, r, V
  -o, --output=FILE            write result to FILE instead of standard output
  -s, --stable                 disable last-resort comparison
  -t, --field-separator=SEP    use SEP instead of non-blank to blank transition
  -u, --unique                 output only the first of equal lines
  -z, --zero-terminated        line delimiter is NUL, not newline
      --help                   display this help and exit
      --version                output version information and exit

Comparison is by bytes (UTF-8 code point order), independent of locale.
`

func main() {
	var g keyOpts
	var keys []keyDef
	var files []string
	var output, sep string
	var haveSep, check, stable, unique, zero bool

	args := os.Args[1:]
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		// need pulls the option argument (attached or next word).
		need := func(attached string, hasAttached bool, name string) string {
			if hasAttached {
				return attached
			}
			if len(args) == 0 {
				fatalUsage(fmt.Sprintf("option requires an argument -- '%s'", name))
			}
			v := args[0]
			args = args[1:]
			return v
		}
		switch {
		case arg == "--":
			files = append(files, args...)
			args = nil
		case arg == "-" || !strings.HasPrefix(arg, "-"):
			files = append(files, arg)
		case strings.HasPrefix(arg, "--"):
			name, val, hasVal := strings.Cut(arg[2:], "=")
			switch name {
			case "ignore-leading-blanks":
				g.blanks = true
			case "ignore-case":
				g.fold = true
			case "human-numeric-sort":
				g.human = true
			case "numeric-sort":
				g.num = true
			case "reverse":
				g.rev = true
			case "version-sort":
				g.ver = true
			case "check":
				check = true
			case "key":
				k, err := parseKeyDef(need(val, hasVal, "k"))
				if err != nil {
					fatal(err.Error())
				}
				keys = append(keys, k)
			case "output":
				output = need(val, hasVal, "o")
			case "stable":
				stable = true
			case "field-separator":
				sep, haveSep = need(val, hasVal, "t"), true
			case "unique":
				unique = true
			case "zero-terminated":
				zero = true
			case "help":
				fmt.Print(usage)
				return
			case "version":
				fmt.Println("sort (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			for i, opt := range arg[1:] {
				rest := arg[1+i+1:]
				stop := false
				switch opt {
				case 'b':
					g.blanks = true
				case 'f':
					g.fold = true
				case 'h':
					g.human = true
				case 'n':
					g.num = true
				case 'r':
					g.rev = true
				case 'V':
					g.ver = true
				case 'c':
					check = true
				case 's':
					stable = true
				case 'u':
					unique = true
				case 'z':
					zero = true
				case 'k':
					k, err := parseKeyDef(need(rest, rest != "", "k"))
					if err != nil {
						fatal(err.Error())
					}
					keys = append(keys, k)
					stop = true
				case 'o':
					output = need(rest, rest != "", "o")
					stop = true
				case 't':
					sep, haveSep = need(rest, rest != "", "t"), true
					stop = true
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", opt))
				}
				if stop {
					break
				}
			}
		}
	}
	if haveSep {
		if sep == `\0` {
			sep = "\x00"
		} else if sep == `\t` {
			sep = "\t"
		}
		if sep == "" || utf8.RuneCountInString(sep) != 1 {
			fatal("multi-character tab '" + sep + "'")
		}
	}

	cmp := newComparator(keys, g, sep, haveSep, !stable && !unique)

	if len(files) == 0 {
		files = []string{"-"}
	}
	files = fsutil.ExpandArgs(files)
	delim := byte('\n')
	if zero {
		delim = 0
	}

	if check {
		os.Exit(runCheck(files, delim, cmp, unique))
	}

	status := 0
	var lines [][]byte
	for _, f := range files {
		ls, err := readLines(f, delim)
		if err != nil {
			fmt.Fprintf(os.Stderr, "sort: cannot read: %s: %s\n", f, reason(err))
			status = 2
			continue
		}
		lines = append(lines, ls...)
	}
	if status != 0 {
		os.Exit(status)
	}
	sort.SliceStable(lines, func(i, j int) bool { return cmp.compare(lines[i], lines[j]) < 0 })

	// All input has been read into memory, so -o may safely name an input file.
	var w io.Writer = os.Stdout
	var of *os.File
	if output != "" {
		var err error
		of, err = os.Create(output)
		if err != nil {
			fmt.Fprintf(os.Stderr, "sort: open failed: %s: %s\n", output, reason(err))
			os.Exit(2)
		}
		w = of
	}
	bw := bufio.NewWriterSize(w, 64*1024)
	for i, l := range lines {
		if unique && i > 0 && cmp.compare(lines[i-1], l) == 0 {
			continue
		}
		bw.Write(l)
		bw.WriteByte(delim)
	}
	if err := bw.Flush(); err != nil {
		fmt.Fprintf(os.Stderr, "sort: write failed: %s\n", reason(err))
		status = 2
	}
	if of != nil {
		of.Close()
	}
	os.Exit(status)
}

func runCheck(files []string, delim byte, cmp *comparator, unique bool) int {
	if len(files) > 1 {
		fatal("extra operand '" + files[1] + "' not allowed with -c")
	}
	f := files[0]
	lines, err := readLines(f, delim)
	if err != nil {
		fmt.Fprintf(os.Stderr, "sort: cannot read: %s: %s\n", f, reason(err))
		return 2
	}
	name := f
	if f == "-" {
		name = "-"
	}
	for i := 1; i < len(lines); i++ {
		c := cmp.compare(lines[i-1], lines[i])
		if c > 0 || (unique && c == 0) {
			fmt.Fprintf(os.Stderr, "sort: %s:%d: disorder: %s\n", name, i+1, lines[i])
			return 1
		}
	}
	return 0
}

func readLines(name string, delim byte) ([][]byte, error) {
	var data []byte
	var err error
	if name == "-" {
		data, err = io.ReadAll(os.Stdin)
	} else {
		data, err = os.ReadFile(name)
	}
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, nil
	}
	if data[len(data)-1] == delim {
		data = data[:len(data)-1]
	}
	return bytes.Split(data, []byte{delim}), nil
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

func fatal(msg string) {
	fmt.Fprintf(os.Stderr, "sort: %s\n", msg)
	os.Exit(2)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "sort: %s\nTry 'sort --help' for more information.\n", msg)
	os.Exit(2)
}

// ---- keys and comparison (pure logic) ----

// keyOpts are per-key (or global) ordering options.
type keyOpts struct {
	blanks, fold, human, num, rev, ver bool
}

func (o keyOpts) any() bool {
	return o.blanks || o.fold || o.human || o.num || o.rev || o.ver
}

// keyDef is a parsed KEYDEF. Fields and chars are 1-based; ec == 0 means
// "to the end of field ef"; ef == 0 means "to the end of the line".
type keyDef struct {
	sf, sc, ef, ec int
	startBlanks    bool
	endBlanks      bool
	opts           keyOpts
}

// parseKeyDef parses F[.C][OPTS][,F[.C][OPTS]].
func parseKeyDef(s string) (keyDef, error) {
	var k keyDef
	startPart, endPart, hasEnd := strings.Cut(s, ",")
	var err error
	var o keyOpts
	k.sf, k.sc, o, err = parsePos(startPart, true)
	if err != nil {
		return k, fmt.Errorf("invalid number at field start: %s", err)
	}
	k.startBlanks = o.blanks
	k.opts = o
	if hasEnd {
		var eo keyOpts
		k.ef, k.ec, eo, err = parsePos(endPart, false)
		if err != nil {
			return k, fmt.Errorf("invalid number after ',': %s", err)
		}
		if k.ef == 0 {
			return k, fmt.Errorf("invalid number after ',': invalid count at start of '%s'", endPart)
		}
		k.endBlanks = eo.blanks
		k.opts.blanks = k.opts.blanks || eo.blanks
		k.opts.fold = k.opts.fold || eo.fold
		k.opts.human = k.opts.human || eo.human
		k.opts.num = k.opts.num || eo.num
		k.opts.rev = k.opts.rev || eo.rev
		k.opts.ver = k.opts.ver || eo.ver
	}
	return k, nil
}

func parsePos(s string, start bool) (field, char int, o keyOpts, err error) {
	i := 0
	num := func() (int, bool) {
		n, st := 0, i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			n = n*10 + int(s[i]-'0')
			i++
		}
		return n, i > st
	}
	var ok bool
	field, ok = num()
	if !ok || field == 0 {
		return 0, 0, o, fmt.Errorf("invalid count at start of '%s'", s)
	}
	if i < len(s) && s[i] == '.' {
		i++
		char, ok = num()
		if !ok {
			return 0, 0, o, fmt.Errorf("invalid character position in '%s'", s)
		}
		if char == 0 && start {
			return 0, 0, o, fmt.Errorf("character offset is zero")
		}
	} else if start {
		char = 1
	}
	for ; i < len(s); i++ {
		switch s[i] {
		case 'b':
			o.blanks = true
		case 'f':
			o.fold = true
		case 'h':
			o.human = true
		case 'n':
			o.num = true
		case 'r':
			o.rev = true
		case 'V':
			o.ver = true
		default:
			return 0, 0, o, fmt.Errorf("stray character '%c' in '%s'", s[i], s)
		}
	}
	return
}

type comparator struct {
	keys       []keyDef
	global     keyOpts
	sep        rune
	haveSep    bool
	lastResort bool
}

func newComparator(keys []keyDef, g keyOpts, sep string, haveSep bool, lastResort bool) *comparator {
	c := &comparator{global: g, haveSep: haveSep, lastResort: lastResort}
	if haveSep {
		c.sep, _ = utf8.DecodeRuneInString(sep)
	}
	if len(keys) == 0 {
		keys = []keyDef{{sf: 1, sc: 1, opts: g, startBlanks: g.blanks}}
	}
	for i := range keys {
		if !keys[i].opts.any() {
			keys[i].opts = g
			keys[i].startBlanks = g.blanks
			keys[i].endBlanks = g.blanks
		}
	}
	c.keys = keys
	return c
}

func isBlank(b byte) bool { return b == ' ' || b == '\t' }

// fieldBounds returns the [start,end) byte offsets of 1-based field n, or
// ok=false if the line has fewer fields.
func (c *comparator) fieldBounds(line []byte, n int) (int, int, bool) {
	pos := 0
	if c.haveSep {
		sepBytes := []byte(string(c.sep))
		for f := 1; ; f++ {
			idx := bytes.Index(line[pos:], sepBytes)
			end := len(line)
			if idx >= 0 {
				end = pos + idx
			}
			if f == n {
				return pos, end, true
			}
			if idx < 0 {
				return len(line), len(line), false
			}
			pos = end + len(sepBytes)
		}
	}
	for f := 1; ; f++ {
		start := pos
		for pos < len(line) && isBlank(line[pos]) {
			pos++
		}
		for pos < len(line) && !isBlank(line[pos]) {
			pos++
		}
		if f == n {
			return start, pos, start < len(line) || f == 1
		}
		if pos >= len(line) {
			return len(line), len(line), false
		}
	}
}

// advance moves p forward by n characters (runes), not past limit.
func advance(line []byte, p, n, limit int) int {
	for ; n > 0 && p < limit; n-- {
		_, sz := utf8.DecodeRune(line[p:limit])
		p += sz
	}
	return p
}

// extract returns the part of line selected by key k.
func (c *comparator) extract(line []byte, k keyDef) []byte {
	s, e, ok := c.fieldBounds(line, k.sf)
	if !ok {
		return nil
	}
	if k.startBlanks {
		for s < e && isBlank(line[s]) {
			s++
		}
	}
	s = advance(line, s, k.sc-1, e)
	end := len(line)
	if k.ef != 0 {
		fs, fe, ok := c.fieldBounds(line, k.ef)
		if !ok {
			end = len(line)
		} else if k.ec == 0 {
			end = fe
		} else {
			if k.endBlanks {
				for fs < fe && isBlank(line[fs]) {
					fs++
				}
			}
			end = advance(line, fs, k.ec, len(line))
			if end > fe && c.haveSep == false {
				end = fe
			}
		}
	}
	if end < s {
		return nil
	}
	return line[s:end]
}

func (c *comparator) compare(a, b []byte) int {
	for _, k := range c.keys {
		x, y := c.extract(a, k), c.extract(b, k)
		r := compareValues(x, y, k.opts)
		if k.opts.rev {
			r = -r
		}
		if r != 0 {
			return r
		}
	}
	if c.lastResort {
		r := bytes.Compare(a, b)
		if c.global.rev {
			r = -r
		}
		return r
	}
	return 0
}

func compareValues(x, y []byte, o keyOpts) int {
	switch {
	case o.num:
		return cmpNumeric(x, y)
	case o.human:
		return cmpHuman(x, y)
	case o.ver:
		return cmpVersion(string(x), string(y))
	case o.fold:
		return cmpFold(string(x), string(y))
	}
	return bytes.Compare(x, y)
}

func cmpFold(a, b string) int {
	for len(a) > 0 && len(b) > 0 {
		ra, sa := utf8.DecodeRuneInString(a)
		rb, sb := utf8.DecodeRuneInString(b)
		ua, ub := unicode.ToUpper(ra), unicode.ToUpper(rb)
		if ua != ub {
			if ua < ub {
				return -1
			}
			return 1
		}
		a, b = a[sa:], b[sb:]
	}
	switch {
	case len(a) == 0 && len(b) == 0:
		return 0
	case len(a) == 0:
		return -1
	}
	return 1
}

// number is a parsed decimal: sign (-1,0,1), integer digits without leading
// zeros, fraction digits without trailing zeros.
type number struct {
	sign   int
	ip, fp string
	exp    int // human-numeric suffix exponent (K=1 ...)
}

func parseNumber(s []byte, human bool) number {
	i := 0
	for i < len(s) && isBlank(s[i]) {
		i++
	}
	n := number{sign: 1}
	if i < len(s) && s[i] == '-' {
		n.sign = -1
		i++
	} else if i < len(s) && s[i] == '+' {
		i++
	}
	st := i
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	n.ip = strings.TrimLeft(string(s[st:i]), "0")
	if i < len(s) && s[i] == '.' {
		j := i + 1
		for j < len(s) && s[j] >= '0' && s[j] <= '9' {
			j++
		}
		n.fp = strings.TrimRight(string(s[i+1:j]), "0")
		i = j
	}
	if n.ip == "" && n.fp == "" {
		n.sign = 0
		return n
	}
	if human && i < len(s) {
		if p := strings.IndexByte("KMGTPEZY", upperASCII(s[i])); p >= 0 {
			n.exp = p + 1
		}
	}
	return n
}

func upperASCII(b byte) byte {
	if b >= 'a' && b <= 'z' {
		return b - 32
	}
	return b
}

func cmpMagnitude(a, b number) int {
	if len(a.ip) != len(b.ip) {
		if len(a.ip) < len(b.ip) {
			return -1
		}
		return 1
	}
	if r := strings.Compare(a.ip, b.ip); r != 0 {
		return r
	}
	return strings.Compare(a.fp, b.fp)
}

func cmpParsed(a, b number) int {
	if a.sign != b.sign {
		if a.sign < b.sign {
			return -1
		}
		return 1
	}
	if a.sign == 0 {
		return 0
	}
	r := 0
	if a.exp != b.exp {
		if a.exp < b.exp {
			r = -1
		} else {
			r = 1
		}
	} else {
		r = cmpMagnitude(a, b)
	}
	return r * a.sign
}

func cmpNumeric(x, y []byte) int { return cmpParsed(parseNumber(x, false), parseNumber(y, false)) }
func cmpHuman(x, y []byte) int   { return cmpParsed(parseNumber(x, true), parseNumber(y, true)) }

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

// cmpVersion compares strings treating digit runs as numbers.
func cmpVersion(a, b string) int {
	for len(a) > 0 && len(b) > 0 {
		if isDigit(a[0]) && isDigit(b[0]) {
			i, j := 0, 0
			for i < len(a) && isDigit(a[i]) {
				i++
			}
			for j < len(b) && isDigit(b[j]) {
				j++
			}
			na, nb := strings.TrimLeft(a[:i], "0"), strings.TrimLeft(b[:j], "0")
			if len(na) != len(nb) {
				if len(na) < len(nb) {
					return -1
				}
				return 1
			}
			if r := strings.Compare(na, nb); r != 0 {
				return r
			}
			a, b = a[i:], b[j:]
			continue
		}
		if a[0] != b[0] {
			if a[0] < b[0] {
				return -1
			}
			return 1
		}
		a, b = a[1:], b[1:]
	}
	switch {
	case len(a) == 0 && len(b) == 0:
		return 0
	case len(a) == 0:
		return -1
	}
	return 1
}
