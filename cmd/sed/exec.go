package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// output is a destination for text: stdout, stderr, a w file or the
// temporary file of an in-place edit.
type output struct {
	w       *bufio.Writer
	f       *os.File // nil for stdout and stderr
	missing bool     // last line was written without its newline
}

// inLine is one input line without its terminator.
type inLine struct {
	text string
	nl   bool // had a terminator
	cr   bool // had a CR before the newline (removed)
	file string
}

// input reads lines from a list of files as one stream, with one line of
// lookahead so that $ can be detected.
type input struct {
	s     *sed
	names []string
	r     *bufio.Reader
	f     *os.File
	name  string
	look  *inLine
}

type appendItem struct {
	text  string
	rfile string // non-empty: copy this file
}

type sed struct {
	prog []*command

	quiet, zero, binary, posix, unbuffered, ere bool
	lineWrap                                    int

	stdout, stderr *output
	out            *output // current main output
	wfiles         map[string]*output
	rfiles         map[string]*bufio.Reader

	ps, hold  string
	line      int
	file      string
	crlf      bool // the last line read ended in CRLF
	noNL      bool // the last line read had no terminator
	tflag     bool
	appendQ   []appendItem
	lastRE    *regexp.Regexp
	fallback  *regexp.Regexp
	quit      bool
	exitCode  int
	status    int
	stdinUsed bool
}

type action int

const (
	actEnd     action = iota // end of script: autoprint
	actDelete                // end cycle without autoprint
	actRestart               // D: restart without reading input
	actQuitNow               // Q
)

func (s *sed) delim() byte {
	if s.zero {
		return 0
	}
	return '\n'
}

func (s *sed) setStatus(n int) {
	if n > s.status {
		s.status = n
	}
}

// warn prints an error message, keeping it ordered after earlier output.
func (s *sed) warn(format string, a ...any) {
	s.stdout.w.Flush()
	fmt.Fprintf(os.Stderr, "sed: "+format+"\n", a...)
}

// ---- input ----

func (in *input) open(name string) bool {
	s := in.s
	in.name = name
	if name == "-" {
		in.r = bufio.NewReaderSize(os.Stdin, 64*1024)
		in.f = nil
		return true
	}
	f, err := os.Open(name)
	if err != nil {
		s.warn("can't read %s: %s", name, reason(err))
		s.setStatus(2)
		return false
	}
	if fi, err := f.Stat(); err == nil && fi.IsDir() {
		f.Close()
		s.warn("read error on %s: Is a directory", name)
		s.setStatus(4)
		return false
	}
	in.f = f
	in.r = bufio.NewReaderSize(f, 64*1024)
	return true
}

func (in *input) close() {
	if in.f != nil {
		in.f.Close()
	}
	in.f, in.r = nil, nil
}

// fill makes sure in.look holds the next line, if there is one.
func (in *input) fill() bool {
	s := in.s
	for in.look == nil {
		if in.r == nil {
			if len(in.names) == 0 {
				return false
			}
			name := in.names[0]
			in.names = in.names[1:]
			if !in.open(name) {
				continue
			}
		}
		text, err := in.r.ReadString(s.delim())
		if len(text) > 0 {
			l := &inLine{file: in.name}
			if strings.HasSuffix(text, string(s.delim())) {
				text = text[:len(text)-1]
				l.nl = true
			}
			// CRLF handling: see the comment in main.go.
			if !s.zero && !s.binary && strings.HasSuffix(text, "\r") {
				text = text[:len(text)-1]
				l.cr = true
			}
			l.text = text
			in.look = l
		}
		if err != nil {
			if err != io.EOF {
				s.warn("read error on %s: %s", in.name, reason(err))
				s.setStatus(4)
			}
			in.close()
		}
	}
	return true
}

func (in *input) next() (*inLine, bool) {
	if !in.fill() {
		return nil, false
	}
	l := in.look
	in.look = nil
	return l, true
}

func (in *input) isLast() bool { return !in.fill() }

// ---- output ----

func (s *sed) eol() string {
	switch {
	case s.zero:
		return "\x00"
	case s.crlf:
		return "\r\n"
	}
	return "\n"
}

// conv turns the newlines of text into CRLF when the current line is CRLF.
func (s *sed) conv(text string) string {
	if s.crlf && !s.zero {
		return strings.ReplaceAll(text, "\n", "\r\n")
	}
	return text
}

// emit writes text as one output line; without terminate the terminator is
// held back and written only if more output follows (as GNU sed does for a
// last input line without a newline).
func (s *sed) emit(o *output, text string, terminate bool) {
	if o.missing {
		o.w.WriteString(s.eol())
		o.missing = false
	}
	o.w.WriteString(s.conv(text))
	if terminate {
		o.w.WriteString(s.eol())
	} else {
		o.missing = true
	}
	if o != s.out || s.unbuffered {
		o.w.Flush()
	}
}

// emitText writes text that carries its own newlines (a, i, c, R).
func (s *sed) emitText(o *output, text string) {
	if text == "" && !o.missing {
		return
	}
	if o.missing {
		o.w.WriteString(s.eol())
		o.missing = false
	}
	o.w.WriteString(s.conv(text))
}

func (s *sed) printPS(o *output) { s.emit(o, s.ps, !s.noNL) }

func (s *sed) dumpAppend() {
	for _, a := range s.appendQ {
		if a.rfile == "" {
			s.emitText(s.out, a.text)
			continue
		}
		var data []byte
		var err error
		if a.rfile == "/dev/stdin" || a.rfile == "-" {
			data, err = io.ReadAll(os.Stdin)
		} else {
			data, err = os.ReadFile(a.rfile)
		}
		if err != nil || len(data) == 0 {
			continue // like GNU, a missing r file is silently ignored
		}
		if s.out.missing {
			s.out.w.WriteString(s.eol())
			s.out.missing = false
		}
		s.out.w.Write(data)
	}
	s.appendQ = s.appendQ[:0]
}

// readR returns the next line of an R file, with a newline.
func (s *sed) readR(name string) (string, bool) {
	r, ok := s.rfiles[name]
	if !ok {
		if name == "/dev/stdin" || name == "-" {
			r = bufio.NewReader(os.Stdin)
		} else if f, err := os.Open(name); err == nil {
			r = bufio.NewReader(f)
		}
		s.rfiles[name] = r
	}
	if r == nil {
		return "", false
	}
	line, _ := r.ReadString('\n')
	if line == "" {
		return "", false
	}
	line = strings.TrimSuffix(line, "\n")
	if !s.binary {
		line = strings.TrimSuffix(line, "\r")
	}
	return line + "\n", true
}

// ---- execution ----

func (s *sed) setLine(l *inLine) {
	s.ps = l.text
	s.line++
	s.crlf = l.cr
	s.noNL = !l.nl
	s.file = l.file
}

// runStream runs the script over every line of in.
func (s *sed) runStream(in *input) {
	for _, c := range s.prog {
		c.active, c.zeroDone = false, false
	}
	restart := false
	for !s.quit {
		if !restart {
			l, ok := in.next()
			if !ok {
				break
			}
			s.setLine(l)
			s.tflag = false
		}
		restart = false
		switch s.execute(in) {
		case actEnd:
			if !s.quiet {
				s.printPS(s.out)
			}
		case actRestart:
			restart = true
		case actQuitNow:
			return
		}
		s.dumpAppend()
		if s.unbuffered {
			s.out.w.Flush()
		}
	}
}

func (s *sed) execute(in *input) action {
	prog := s.prog
	for pc := 0; pc < len(prog); {
		c := prog[pc]
		if !s.matches(c, in) {
			if c.name == '{' {
				pc = c.blockEnd + 1
			} else {
				pc++
			}
			continue
		}
		switch c.name {
		case '{', '}', ':':
		case '=':
			s.emitRawLine(s.out, strconv.Itoa(s.line))
		case 'a':
			s.appendQ = append(s.appendQ, appendItem{text: c.text})
		case 'i':
			s.emitText(s.out, c.text)
		case 'c':
			if c.a2 == nil || !c.active {
				s.emitText(s.out, c.text)
			}
			return actDelete
		case 'b':
			pc = c.jump
			continue
		case 't':
			if s.tflag {
				s.tflag = false
				pc = c.jump
				continue
			}
		case 'T':
			if !s.tflag {
				pc = c.jump
				continue
			}
			s.tflag = false
		case 'd':
			return actDelete
		case 'D':
			i := strings.IndexByte(s.ps, s.delim())
			if i < 0 {
				return actDelete
			}
			s.ps = s.ps[i+1:]
			return actRestart
		case 'F':
			s.emitRawLine(s.out, s.file)
		case 'g':
			s.ps = s.hold
		case 'G':
			s.ps += string(s.delim()) + s.hold
		case 'h':
			s.hold = s.ps
		case 'H':
			s.hold += string(s.delim()) + s.ps
		case 'x':
			s.ps, s.hold = s.hold, s.ps
		case 'l':
			s.list(c)
		case 'n':
			if in.isLast() {
				return actEnd // GNU: print (unless -n) and exit
			}
			if !s.quiet {
				s.printPS(s.out)
			}
			s.dumpAppend()
			l, _ := in.next()
			s.setLine(l)
		case 'N':
			if in.isLast() {
				if s.posix {
					return actDelete
				}
				return actEnd
			}
			s.dumpAppend()
			l, _ := in.next()
			ps := s.ps
			s.setLine(l)
			s.ps = ps + string(s.delim()) + l.text
		case 'p':
			s.printPS(s.out)
		case 'P':
			if i := strings.IndexByte(s.ps, s.delim()); i >= 0 {
				s.emit(s.out, s.ps[:i], true)
			} else {
				s.printPS(s.out)
			}
		case 'q':
			s.exitCode, s.quit = c.num, true
			return actEnd
		case 'Q':
			s.exitCode, s.quit = c.num, true
			return actQuitNow
		case 'r':
			s.appendQ = append(s.appendQ, appendItem{rfile: c.fname})
		case 'R':
			if text, ok := s.readR(c.fname); ok {
				s.appendQ = append(s.appendQ, appendItem{text: text})
			}
		case 's':
			s.subst(c)
		case 'w':
			s.printPS(c.out)
		case 'W':
			if i := strings.IndexByte(s.ps, s.delim()); i >= 0 {
				s.emit(c.out, s.ps[:i], true)
			} else {
				s.printPS(c.out)
			}
		case 'y':
			s.ps = strings.Map(func(r rune) rune {
				if t, ok := c.ymap[r]; ok {
					return t
				}
				return r
			}, s.ps)
		case 'z':
			s.ps = ""
		}
		pc++
	}
	return actEnd
}

func (s *sed) matches(c *command, in *input) bool {
	if c.a1 == nil {
		return !c.negate
	}
	var m bool
	if c.a2 == nil {
		m = s.matchAddr(c.a1, in)
	} else {
		m = s.matchRange(c, in)
	}
	return m != c.negate
}

func (s *sed) matchAddr(a *address, in *input) bool {
	switch a.kind {
	case addrLine:
		return s.line == a.n
	case addrLast:
		return in.isLast()
	case addrRegex:
		return s.regex(a.re).MatchString(s.ps)
	case addrStep:
		if a.step <= 0 {
			return s.line == a.n
		}
		return s.line >= a.n && (s.line-a.n)%a.step == 0
	}
	return false
}

func (s *sed) matchRange(c *command, in *input) bool {
	if !c.active {
		if c.a1.kind == addrZero {
			if c.zeroDone {
				return false
			}
			c.zeroDone = true
			c.active = !s.regex(c.a2.re).MatchString(s.ps)
			return true
		}
		if !s.matchAddr(c.a1, in) {
			return false
		}
		switch c.a2.kind {
		case addrLine:
			c.end = c.a2.n
			c.active = c.end > s.line
		case addrPlus:
			c.end = s.line + c.a2.n
			c.active = c.end > s.line
		case addrMult:
			if c.a2.n > 0 && s.line%c.a2.n != 0 {
				c.end = (s.line/c.a2.n + 1) * c.a2.n
				c.active = true
			}
		case addrLast:
			c.active = !in.isLast()
		case addrRegex:
			c.active = true
		}
		return true
	}
	switch c.a2.kind {
	case addrLine, addrPlus, addrMult:
		if s.line >= c.end {
			c.active = false
			return s.line == c.end
		}
	case addrLast:
		if in.isLast() {
			c.active = false
		}
	case addrRegex:
		if s.regex(c.a2.re).MatchString(s.ps) {
			c.active = false
		}
	}
	return true
}

// regex resolves the empty regex to the last one used.
func (s *sed) regex(r *sedRE) *regexp.Regexp {
	re := r.re
	if re == nil {
		re = s.lastRE
		if re == nil {
			re = s.fallback
		}
		if re == nil {
			s.warn("no previous regular expression")
			s.finish()
			os.Exit(4)
		}
	}
	s.lastRE = re
	return re
}

func (s *sed) subst(c *command) {
	re := s.regex(c.re)
	ms := re.FindAllStringSubmatchIndex(s.ps, -1)
	if len(ms) == 0 {
		return
	}
	occur := c.occur
	if occur == 0 {
		occur = 1
	}
	var b strings.Builder
	last, done := 0, false
	for i, m := range ms {
		if i+1 < occur {
			continue
		}
		if i+1 > occur && !c.global {
			break
		}
		b.WriteString(s.ps[last:m[0]])
		expand(&b, c.repl, s.ps, m)
		last, done = m[1], true
	}
	if !done {
		return
	}
	b.WriteString(s.ps[last:])
	s.ps = b.String()
	s.tflag = true
	if c.sprint {
		s.printPS(s.out)
	}
	if c.out != nil {
		s.printPS(c.out)
	}
}

// expand writes the replacement for one match, applying \U \L \u \l \E.
func expand(b *strings.Builder, repl []replPart, src string, m []int) {
	var mode, one byte
	write := func(str string) {
		if str == "" {
			return
		}
		if one != 0 {
			r, size := utf8.DecodeRuneInString(str)
			if one == 'u' {
				r = unicode.ToUpper(r)
			} else {
				r = unicode.ToLower(r)
			}
			b.WriteRune(r)
			str = str[size:]
			one = 0
		}
		switch mode {
		case 'U':
			str = strings.ToUpper(str)
		case 'L':
			str = strings.ToLower(str)
		}
		b.WriteString(str)
	}
	for _, p := range repl {
		switch p.kind {
		case replLit:
			write(p.lit)
		case replGroup:
			if 2*p.group+1 < len(m) && m[2*p.group] >= 0 {
				write(src[m[2*p.group]:m[2*p.group+1]])
			}
		case replCase:
			switch p.op {
			case 'U', 'L':
				mode = p.op
			case 'E':
				mode, one = 0, 0
			default:
				one = p.op
			}
		}
	}
}

// list implements the l command.
func (s *sed) list(c *command) {
	width := s.lineWrap
	if c.hasNum {
		width = c.num
	}
	var b strings.Builder
	col := 0
	for i := 0; i < len(s.ps); i++ {
		ch := s.ps[i]
		var rep string
		switch ch {
		case '\\':
			rep = `\\`
		case '\a':
			rep = `\a`
		case '\b':
			rep = `\b`
		case '\f':
			rep = `\f`
		case '\n':
			rep = `\n`
		case '\r':
			rep = `\r`
		case '\t':
			rep = `\t`
		case '\v':
			rep = `\v`
		default:
			if ch < 32 || ch >= 127 {
				rep = fmt.Sprintf("\\%03o", ch)
			} else {
				rep = string(ch)
			}
		}
		if width > 1 && col+len(rep) > width-1 {
			b.WriteString("\\\n")
			col = 0
		}
		b.WriteString(rep)
		col += len(rep)
	}
	b.WriteByte('$')
	// The wrapped lines are part of one output record.
	text := b.String()
	if s.crlf && !s.zero {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	s.emitRawLine(s.out, text)
}

// emitRawLine is emit without newline conversion of text.
func (s *sed) emitRawLine(o *output, text string) {
	if o.missing {
		o.w.WriteString(s.eol())
		o.missing = false
	}
	o.w.WriteString(text)
	if s.zero {
		o.w.WriteString("\n")
	} else {
		o.w.WriteString(s.eol())
	}
}

// finish flushes and closes every output.
func (s *sed) finish() {
	if err := s.stdout.w.Flush(); err != nil {
		fmt.Fprintf(os.Stderr, "sed: couldn't flush stdout: %s\n", reason(err))
		s.setStatus(4)
	}
	s.stderr.w.Flush()
	for name, o := range s.wfiles {
		if o.f == nil {
			continue
		}
		if err := o.w.Flush(); err != nil {
			fmt.Fprintf(os.Stderr, "sed: couldn't write to %s: %s\n", name, reason(err))
			s.setStatus(4)
		}
		o.f.Close()
	}
}
