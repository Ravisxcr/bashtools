package main

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

type addrKind int

const (
	addrLine  addrKind = iota + 1 // N
	addrLast                      // $
	addrRegex                     // /re/ or \cREc
	addrStep                      // first~step
	addrZero                      // 0 (only valid as 0,/re/)
	addrPlus                      // addr1,+N
	addrMult                      // addr1,~N
)

type address struct {
	kind    addrKind
	n, step int
	re      *sedRE
}

// sedRE is a compiled regex; re == nil means the empty regex, which reuses
// the last regex used.
type sedRE struct {
	re *regexp.Regexp
}

type replKind int

const (
	replLit replKind = iota
	replGroup
	replCase // \U \L \u \l \E
)

type replPart struct {
	kind  replKind
	lit   string
	group int
	op    byte
}

type command struct {
	a1, a2 *address
	negate bool
	name   byte

	// range state
	active   bool
	end      int
	zeroDone bool

	text     string // a i c
	label    string // b t T
	jump     int    // resolved branch target
	blockEnd int    // for '{': index of the matching '}'
	fname    string // r R
	out      *output
	num      int // q Q exit code, l width
	hasNum   bool

	// s
	re     *sedRE
	repl   []replPart
	global bool
	occur  int
	sprint bool

	// y
	ymap map[rune]rune
}

// parseError is a script error; pos is the number of script bytes consumed
// when it was found (GNU's "char N"), or -1 for errors without a position.
type parseError struct {
	pos int
	msg string
}

type parser struct {
	src    string
	pos    int
	ere    bool
	prog   []*command
	blocks []int
	labels map[string]int
	haveRE bool
	openW  func(name string) (*output, error)
}

// parseScript compiles a complete script (all -e and -f pieces joined with
// newlines).
func parseScript(src string, ere bool, openW func(string) (*output, error)) (prog []*command, perr *parseError) {
	p := &parser{src: src, ere: ere, labels: map[string]int{}, openW: openW}
	defer func() {
		if r := recover(); r != nil {
			e, ok := r.(parseError)
			if !ok {
				panic(r)
			}
			prog, perr = nil, &e
		}
	}()
	p.parse()
	return p.prog, nil
}

func (p *parser) fail(format string, a ...any) {
	panic(parseError{p.pos, fmt.Sprintf(format, a...)})
}

func (p *parser) peek() int {
	if p.pos >= len(p.src) {
		return -1
	}
	return int(p.src[p.pos])
}

func (p *parser) next() int {
	if p.pos >= len(p.src) {
		return -1
	}
	c := p.src[p.pos]
	p.pos++
	return int(c)
}

func (p *parser) skipSpaces() {
	for c := p.peek(); c == ' ' || c == '\t'; c = p.peek() {
		p.pos++
	}
}

func isDigit(c int) bool { return c >= '0' && c <= '9' }

func (p *parser) readNum() int {
	if !isDigit(p.peek()) {
		p.next()
		p.fail("expected newer version of sed")
	}
	n := 0
	for isDigit(p.peek()) {
		if n < 1<<40 {
			n = n*10 + p.next() - '0'
		} else {
			p.next()
		}
	}
	return n
}

func (p *parser) parse() {
	for {
		for c := p.peek(); c == ' ' || c == '\t' || c == '\n' || c == ';'; c = p.peek() {
			p.pos++
		}
		if p.peek() == -1 {
			break
		}
		if p.peek() == '#' {
			p.skipComment()
			continue
		}
		cmd := &command{}
		if cmd.a1 = p.parseAddr(false); cmd.a1 != nil {
			p.skipSpaces()
			if p.peek() == ',' {
				p.next()
				p.skipSpaces()
				if cmd.a2 = p.parseAddr(true); cmd.a2 == nil {
					p.fail("unexpected `,'")
				}
				if cmd.a2.kind == addrZero {
					p.fail("invalid usage of line address 0")
				}
			}
			if cmd.a1.kind == addrZero && (cmd.a2 == nil || cmd.a2.kind != addrRegex) {
				p.fail("invalid usage of line address 0")
			}
		}
		p.skipSpaces()
		if p.peek() == '!' {
			p.next()
			cmd.negate = true
			p.skipSpaces()
			if p.peek() == '!' {
				p.next()
				p.fail("multiple `!'s")
			}
		}
		ch := p.next()
		switch ch {
		case -1, '\n', ';':
			p.fail("missing command")
		}
		cmd.name = byte(ch)
		switch ch {
		case '{':
			p.blocks = append(p.blocks, len(p.prog))
			p.prog = append(p.prog, cmd)
			continue
		case '}':
			if cmd.a1 != nil || cmd.negate {
				p.fail("} doesn't want any addresses")
			}
			if len(p.blocks) == 0 {
				p.fail("unexpected `}'")
			}
			open := p.blocks[len(p.blocks)-1]
			p.blocks = p.blocks[:len(p.blocks)-1]
			p.prog[open].blockEnd = len(p.prog)
		case '#':
			p.fail("comments don't accept any addresses")
		case ':':
			if cmd.a1 != nil {
				p.fail(": doesn't want any addresses")
			}
			label := p.readLabel(false)
			if label == "" {
				p.fail("\":\" lacks a label")
			}
			if _, dup := p.labels[label]; dup {
				p.fail("duplicate label `%s'", label)
			}
			p.labels[label] = len(p.prog)
			p.prog = append(p.prog, cmd)
			continue
		case 'a', 'i', 'c':
			cmd.text = p.readText()
			p.prog = append(p.prog, cmd)
			continue
		case '=', 'd', 'D', 'g', 'G', 'h', 'H', 'n', 'N', 'p', 'P', 'x', 'z', 'F':
		case 'l', 'q', 'Q':
			if ch != 'l' && cmd.a2 != nil {
				p.fail("command only uses one address")
			}
			p.skipSpaces()
			if isDigit(p.peek()) {
				cmd.num, cmd.hasNum = p.readNum(), true
			}
		case 'b', 't', 'T':
			cmd.label = p.readLabel(true)
		case 'r', 'R', 'w', 'W':
			cmd.fname = p.readFilename()
			if ch == 'w' || ch == 'W' {
				cmd.out = p.open(cmd.fname)
			}
			p.prog = append(p.prog, cmd)
			continue
		case 's':
			p.parseS(cmd)
		case 'y':
			p.parseY(cmd)
		case 'v':
			// GNU "require version": accepted and ignored.
			p.readLabel(true)
			p.endCmd()
			continue
		default:
			p.fail("unknown command: `%c'", ch)
		}
		p.prog = append(p.prog, cmd)
		p.endCmd()
	}
	if len(p.blocks) > 0 {
		panic(parseError{0, "unmatched `{'"})
	}
	for _, c := range p.prog {
		switch c.name {
		case 'b', 't', 'T':
			if c.label == "" {
				c.jump = len(p.prog)
				continue
			}
			target, ok := p.labels[c.label]
			if !ok {
				panic(parseError{-1, fmt.Sprintf("can't find label for jump to `%s'", c.label)})
			}
			c.jump = target
		}
	}
}

func (p *parser) skipComment() {
	for c := p.next(); c != -1 && c != '\n'; c = p.next() {
	}
}

// endCmd checks that a command is followed by a separator.
func (p *parser) endCmd() {
	p.skipSpaces()
	switch p.peek() {
	case -1, '#', '}':
	case '\n', ';':
		p.next()
	default:
		p.next()
		p.fail("extra characters after command")
	}
}

func (p *parser) open(name string) *output {
	o, err := p.openW(name)
	if err != nil {
		panic(parseError{-1, fmt.Sprintf("couldn't open file %s: %s", name, reason(err))})
	}
	return o
}

func (p *parser) parseAddr(second bool) *address {
	c := p.peek()
	switch {
	case isDigit(c):
		n := p.readNum()
		if !second && p.peek() == '~' {
			p.next()
			step := 0
			if isDigit(p.peek()) {
				step = p.readNum()
			}
			return &address{kind: addrStep, n: n, step: step}
		}
		if n == 0 {
			return &address{kind: addrZero}
		}
		return &address{kind: addrLine, n: n}
	case c == '$':
		p.next()
		return &address{kind: addrLast}
	case c == '/' || c == '\\':
		p.next()
		delim := int('/')
		if c == '\\' {
			delim = p.next()
			if delim == -1 || delim == '\n' || delim == '\\' {
				p.fail("unterminated address regex")
			}
		}
		pat := p.readRegex(delim, "unterminated address regex")
		icase, ml := false, false
		for {
			switch p.peek() {
			case 'I':
				icase = true
				p.next()
				continue
			case 'M':
				ml = true
				p.next()
				continue
			}
			break
		}
		return &address{kind: addrRegex, re: p.compile(pat, icase, ml)}
	case second && (c == '+' || c == '~'):
		p.next()
		kind := addrPlus
		if c == '~' {
			kind = addrMult
		}
		return &address{kind: kind, n: p.readNum()}
	}
	return nil
}

func (p *parser) compile(pat string, icase, ml bool) *sedRE {
	if pat == "" {
		if !p.haveRE {
			p.fail("no previous regular expression")
		}
		return &sedRE{}
	}
	re, err := compileRegex(pat, p.ere, icase, ml)
	if err != nil {
		p.fail("%s", err.Error())
	}
	p.haveRE = true
	return &sedRE{re: re}
}

// readRegex reads up to the closing delimiter. \delim becomes delim and a
// backslash-newline becomes \n; other escapes are left for translateRegex.
func (p *parser) readRegex(delim int, unterminated string) string {
	var b strings.Builder
	for {
		c := p.next()
		switch c {
		case -1, '\n':
			p.fail("%s", unterminated)
		case delim:
			return b.String()
		case '\\':
			d := p.next()
			switch d {
			case -1:
				p.fail("%s", unterminated)
			case delim:
				b.WriteByte(byte(d))
			case '\n':
				b.WriteString(`\n`)
			default:
				b.WriteByte('\\')
				b.WriteByte(byte(d))
			}
		default:
			b.WriteByte(byte(c))
		}
	}
}

// readText reads the text argument of a, i or c: either the classic form
// (a\ newline text) or the GNU one-liner (a text). A backslash-newline
// continues the text on the next line; other backslashes are removed.
func (p *parser) readText() string {
	p.skipSpaces()
	if p.peek() == -1 {
		p.fail("expected \\ after `a', `c' or `i'")
	}
	if p.peek() == '\\' {
		p.next()
		if p.peek() == -1 {
			return "" // "$a\" : output nothing, but end the last line
		}
		if p.peek() == '\n' {
			p.next()
		}
	}
	var b strings.Builder
	for {
		c := p.next()
		if c == -1 || c == '\n' {
			break
		}
		if c == '\\' {
			d := p.next()
			if d == -1 {
				break
			}
			b.WriteByte(byte(d))
			continue
		}
		b.WriteByte(byte(c))
	}
	return b.String() + "\n"
}

// readLabel reads a label for :, b, t or T. Labels end at a newline or ';'
// (and, for branches, at whitespace or '}').
func (p *parser) readLabel(branch bool) string {
	p.skipSpaces()
	start := p.pos
	for {
		c := p.peek()
		if c == -1 || c == '\n' || c == ';' {
			break
		}
		if branch && (c == ' ' || c == '\t' || c == '}') {
			break
		}
		p.pos++
	}
	label := strings.TrimRight(p.src[start:p.pos], " \t")
	if !branch && p.peek() != -1 {
		p.next()
	}
	return label
}

// readFilename reads a file name for r, R, w, W and the s///w flag: the rest
// of the line.
func (p *parser) readFilename() string {
	p.skipSpaces()
	start := p.pos
	for c := p.peek(); c != -1 && c != '\n'; c = p.peek() {
		p.pos++
	}
	name := p.src[start:p.pos]
	p.next()
	if name == "" {
		p.fail("missing filename in r/R/w/W commands")
	}
	return name
}

func (p *parser) parseS(cmd *command) {
	const unterminated = "unterminated `s' command"
	delim := p.next()
	if delim == -1 || delim == '\n' || delim == '\\' {
		p.fail(unterminated)
	}
	pat := p.readRegex(delim, unterminated)
	cmd.repl = p.readRepl(delim)
	icase, ml := false, false
flags:
	for {
		c := p.peek()
		switch {
		case c == 'g':
			p.next()
			if cmd.global {
				p.fail("multiple `g' options to `s' command")
			}
			cmd.global = true
		case c == 'p':
			p.next()
			if cmd.sprint {
				p.fail("multiple `p' options to `s' command")
			}
			cmd.sprint = true
		case c == 'i' || c == 'I':
			p.next()
			icase = true
		case c == 'm' || c == 'M':
			p.next()
			ml = true
		case isDigit(c):
			if cmd.occur > 0 {
				p.readNum()
				p.fail("multiple number options to `s' command")
			}
			n := p.readNum()
			if n == 0 {
				p.fail("number option to `s' command may not be zero")
			}
			cmd.occur = n
		case c == 'w':
			p.next()
			cmd.re = p.compile(pat, icase, ml)
			p.checkRefs(cmd)
			cmd.out = p.open(p.readFilename())
			return
		default:
			break flags
		}
	}
	p.skipSpaces()
	switch p.peek() {
	case -1, '\n', ';', '#', '}':
	default:
		p.next()
		p.fail("unknown option to `s'")
	}
	cmd.re = p.compile(pat, icase, ml)
	p.checkRefs(cmd)
}

func (p *parser) checkRefs(cmd *command) {
	if cmd.re.re == nil {
		return
	}
	n := cmd.re.re.NumSubexp()
	for _, part := range cmd.repl {
		if part.kind == replGroup && part.group > n {
			p.fail("invalid reference \\%d on `s' command's RHS", part.group)
		}
	}
}

func (p *parser) readRepl(delim int) []replPart {
	var parts []replPart
	var lit strings.Builder
	flush := func() {
		if lit.Len() > 0 {
			parts = append(parts, replPart{kind: replLit, lit: lit.String()})
			lit.Reset()
		}
	}
	for {
		c := p.next()
		switch c {
		case -1, '\n':
			p.fail("unterminated `s' command")
		case delim:
			flush()
			return parts
		case '&':
			flush()
			parts = append(parts, replPart{kind: replGroup})
		case '\\':
			d := p.next()
			switch {
			case d == -1:
				p.fail("unterminated `s' command")
			case d == delim:
				lit.WriteByte(byte(d))
			case d == '\n':
				lit.WriteByte('\n')
			case isDigit(d):
				flush()
				parts = append(parts, replPart{kind: replGroup, group: d - '0'})
			case d == 'n':
				lit.WriteByte('\n')
			case d == 't':
				lit.WriteByte('\t')
			case d == 'r':
				lit.WriteByte('\r')
			case d == 'f':
				lit.WriteByte('\f')
			case d == 'v':
				lit.WriteByte('\v')
			case d == 'a':
				lit.WriteByte('\a')
			case d == 'U' || d == 'L' || d == 'u' || d == 'l' || d == 'E':
				flush()
				parts = append(parts, replPart{kind: replCase, op: byte(d)})
			case d == 'o' || d == 'd' || d == 'x' || d == 'c':
				v, used := numEscape(p.src[p.pos:], byte(d))
				if used == 0 {
					lit.WriteByte(byte(d))
				} else {
					lit.WriteByte(v)
					p.pos += used
				}
			default:
				lit.WriteByte(byte(d))
			}
		default:
			lit.WriteByte(byte(c))
		}
	}
}

func (p *parser) parseY(cmd *command) {
	const unterminated = "unterminated `y' command"
	delim := p.next()
	if delim == -1 || delim == '\n' || delim == '\\' {
		p.fail(unterminated)
	}
	part := func() []rune {
		var b strings.Builder
		for {
			c := p.next()
			switch c {
			case -1, '\n':
				p.fail(unterminated)
			case delim:
				return []rune(b.String())
			case '\\':
				d := p.next()
				switch d {
				case -1:
					p.fail(unterminated)
				case delim, '\\':
					b.WriteByte(byte(d))
				case 'n', '\n':
					b.WriteByte('\n')
				case 't':
					b.WriteByte('\t')
				default:
					b.WriteByte('\\')
					b.WriteByte(byte(d))
				}
			default:
				b.WriteByte(byte(c))
			}
		}
	}
	src, dst := part(), part()
	if len(src) != len(dst) {
		p.fail("strings for `y' command are different lengths")
	}
	cmd.ymap = make(map[rune]rune, len(src))
	for i, r := range src {
		if r == utf8.RuneError {
			continue
		}
		cmd.ymap[r] = dst[i]
	}
}
