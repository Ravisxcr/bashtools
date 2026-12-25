package main

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/gdamore/tcell/v2"
)

// options are the display settings; most can be toggled at runtime with -X.
type options struct {
	number, chop, ansi, squeeze bool
	icase                       int  // 0 off, 1 smart (-i), 2 always (-I)
	oneScreen                   bool // -F
	quitEOF, quitEOF2           bool // -E, -e
	quitCtrlC                   bool // -K
	tabs                        int  // -x
	shift                       int  // -#: columns for left/right; 0 = half screen
	prompt                      int  // 0 normal, 1 short (-m), 2 long (-M)
	mouse                       bool
}

// pos is a scroll position: a view line and the wrapped row within it.
type pos struct{ line, sub int }

func (a pos) before(b pos) bool { return a.line < b.line || a.line == b.line && a.sub < b.sub }

// layout is the cached rendering of one line.
type layout struct {
	text  string
	gen   int
	width int
	cells []cell
	rows  [][]cell // wrapped rows (wrap mode only)
}

// fileView is one input together with its scroll state and line mapping.
// When a filter (&pattern) or -s is active, view lines are a subset of the
// source lines listed in idx; otherwise they are the same.
type fileView struct {
	src     *source
	top     pos
	hscroll int

	filter    *regexp.Regexp
	filterNeg bool
	filterPat string
	squeeze   bool
	ansi      bool
	mapped    bool
	idx       []int
	scanned   int
	prevBlank bool

	cache map[int]*layout
}

func newView(src *source, o *options) *fileView {
	v := &fileView{src: src}
	v.setMapping(nil, false, "", o.squeeze, o.ansi)
	return v
}

// setMapping changes the filter/squeeze settings, keeping the top line.
func (v *fileView) setMapping(re *regexp.Regexp, neg bool, pat string, squeeze, ansi bool) {
	realTop := 0
	if v.count() > 0 {
		realTop = v.real(v.top.line)
	}
	v.filter, v.filterNeg, v.filterPat, v.squeeze, v.ansi = re, neg, pat, squeeze, ansi
	v.mapped = re != nil || squeeze
	v.idx, v.scanned, v.prevBlank = nil, 0, false
	v.top = pos{v.viewIndex(realTop), 0}
}

// refresh extends the mapping over newly read lines. A trailing partial
// line is only examined once the input has ended, since it can still grow.
func (v *fileView) refresh() {
	if !v.mapped {
		return
	}
	v.src.mu.Lock()
	n := len(v.src.lines)
	if v.src.eof && len(v.src.partial) > 0 {
		n++
	}
	v.src.mu.Unlock()
	for ; v.scanned < n; v.scanned++ {
		t := v.src.line(v.scanned)
		if v.squeeze {
			blank := t == ""
			if blank && v.prevBlank {
				continue
			}
			v.prevBlank = blank
		}
		if v.filter != nil && v.filter.MatchString(plainText(t, v.ansi)) == v.filterNeg {
			continue
		}
		v.idx = append(v.idx, v.scanned)
	}
}

// count returns the number of view lines.
func (v *fileView) count() int {
	if !v.mapped {
		return v.src.count()
	}
	v.refresh()
	return len(v.idx)
}

// real maps a view line to a source line.
func (v *fileView) real(i int) int {
	if !v.mapped {
		return i
	}
	if i < 0 || len(v.idx) == 0 {
		return 0
	}
	if i >= len(v.idx) {
		return v.idx[len(v.idx)-1]
	}
	return v.idx[i]
}

// viewIndex maps a source line to the first view line at or after it.
func (v *fileView) viewIndex(real int) int {
	if !v.mapped {
		return real
	}
	v.refresh()
	i := sort.SearchInts(v.idx, real)
	if i >= len(v.idx) && i > 0 {
		i = len(v.idx) - 1
	}
	return i
}

func (v *fileView) text(i int) string { return v.src.line(v.real(i)) }

// plainText is the searchable text of a raw line.
func plainText(t string, ansi bool) string {
	if !ansi || !strings.Contains(t, "\x1b") {
		return t
	}
	_, p := parseLine(t, true)
	return p
}

type mark struct{ file, line int }

type promptState struct {
	kind  rune // '/', '?', '&', 'e'
	label string
	text  []rune
	count int
}

type startCmd struct {
	kind byte // 'n' line, 'G' end, '/' pattern, 'F' follow
	n    int
	pat  string
}

// model is the complete pager state. It knows nothing about the terminal:
// handleKey/handleMouse change it, draw renders it onto any tcell.Screen.
type model struct {
	opt   options
	files []*fileView
	cur   int
	help  *fileView
	w, h  int
	gen   int

	search     *regexp.Regexp
	searchNeg  bool
	searchPat  string
	searchBack bool
	lastMatch  int

	marks    map[rune]mark
	prevJump *mark
	digits   string
	pending  rune
	prompt   *promptState
	msg      string
	follow   bool
	quit     bool
	sync     bool // repaint the whole screen
	halfPage int
	start    []startCmd
	notify   func()
}

func newModel(o options, srcs []*source, w, h int) *model {
	if o.tabs <= 0 {
		o.tabs = 8
	}
	m := &model{opt: o, w: w, h: h, lastMatch: -1, marks: map[rune]mark{}}
	for _, s := range srcs {
		m.files = append(m.files, newView(s, &m.opt))
	}
	return m
}

func (m *model) view() *fileView {
	if m.help != nil {
		return m.help
	}
	return m.files[m.cur]
}

func (m *model) pageRows() int {
	if m.h < 2 {
		return 1
	}
	return m.h - 1
}

func (m *model) numWidth() int {
	n := len(strconv.Itoa(m.view().src.count()))
	if n < 7 {
		n = 7
	}
	return n
}

func (m *model) textWidth() int {
	w := m.w
	if m.opt.number {
		w -= m.numWidth() + 1
	}
	if w < 1 {
		w = 1
	}
	return w
}

// layoutOf returns the (cached) rendering of view line i.
func (m *model) layoutOf(v *fileView, i int) *layout {
	r := v.real(i)
	t := v.src.line(r)
	tw := m.textWidth()
	if v.cache == nil || len(v.cache) > 4096 {
		v.cache = map[int]*layout{}
	}
	if c := v.cache[r]; c != nil && c.gen == m.gen && c.width == tw && c.text == t {
		return c
	}
	gs, plain := parseLine(t, m.opt.ansi)
	var hl [][]int
	if m.search != nil && !m.searchNeg {
		hl = m.search.FindAllStringIndex(plain, -1)
	}
	c := &layout{text: t, gen: m.gen, width: tw, cells: expand(gs, m.opt.tabs, hl)}
	if !m.opt.chop {
		c.rows = wrapRows(c.cells, tw)
	}
	v.cache[r] = c
	return c
}

// rows returns the screen rows of view line i.
func (m *model) rows(v *fileView, i int) [][]cell {
	c := m.layoutOf(v, i)
	if m.opt.chop {
		return [][]cell{chopRow(c.cells, v.hscroll, m.textWidth())}
	}
	return c.rows
}

func (m *model) nrows(i int) int {
	if m.opt.chop {
		return 1
	}
	return len(m.layoutOf(m.view(), i).rows)
}

// advance moves p forward n rows, stopping at the last row.
func (m *model) advance(p pos, n int) pos {
	cnt := m.view().count()
	if cnt == 0 {
		return pos{}
	}
	if m.opt.chop {
		p.line += n
		if p.line > cnt-1 {
			p.line = cnt - 1
		}
		p.sub = 0
		return p
	}
	for n > 0 {
		if p.sub+1 < m.nrows(p.line) {
			p.sub++
		} else if p.line+1 < cnt {
			p = pos{p.line + 1, 0}
		} else {
			break
		}
		n--
	}
	return p
}

// retreat moves p back n rows, stopping at the first row.
func (m *model) retreat(p pos, n int) pos {
	if m.opt.chop {
		p.line -= n
		if p.line < 0 {
			p.line = 0
		}
		p.sub = 0
		return p
	}
	for n > 0 {
		if p.sub > 0 {
			p.sub--
		} else if p.line > 0 {
			p.line--
			p.sub = m.nrows(p.line) - 1
		} else {
			break
		}
		n--
	}
	return p
}

func (m *model) lastPos() pos {
	cnt := m.view().count()
	if cnt == 0 {
		return pos{}
	}
	return pos{cnt - 1, m.nrows(cnt-1) - 1}
}

// endTop is the top position that shows the last row at the bottom.
func (m *model) endTop() pos { return m.retreat(m.lastPos(), m.pageRows()-1) }

func (m *model) bottom() pos { return m.advance(m.view().top, m.pageRows()-1) }

// atEnd reports whether the last loaded row is on screen.
func (m *model) atEnd() bool { return !m.bottom().before(m.lastPos()) }

func (m *model) clampTop() {
	v := m.view()
	if cnt := v.count(); v.top.line >= cnt {
		v.top = pos{cnt - 1, 0}
		if cnt == 0 {
			v.top = pos{}
		}
	}
	if !m.opt.chop && v.top.sub > 0 && v.top.sub >= m.nrows(v.top.line) {
		v.top.sub = m.nrows(v.top.line) - 1
	}
	if et := m.endTop(); et.before(v.top) {
		v.top = et
	}
}

// scrollDown moves forward n rows without passing the end.
func (m *model) scrollDown(n int) {
	v := m.view()
	t := m.advance(v.top, n)
	if et := m.endTop(); et.before(t) {
		t = et
		if t.before(v.top) {
			t = v.top
		}
	}
	v.top = t
}

func (m *model) scrollUp(n int) {
	v := m.view()
	v.top = m.retreat(v.top, n)
}

// forward is a user's forward movement, applying -e/-E.
func (m *model) forward(n int) {
	v := m.view()
	eofCheck := m.help == nil && (m.opt.quitEOF || m.opt.quitEOF2)
	if eofCheck && v.src.isEOF() && m.atEnd() {
		m.eofQuit()
		return
	}
	m.scrollDown(n)
	if m.help == nil && m.opt.quitEOF && v.src.isEOF() && m.atEnd() {
		m.eofQuit()
	}
}

// eofQuit goes to the next file, or quits after the last one.
func (m *model) eofQuit() {
	if m.cur+1 < len(m.files) {
		m.switchFile(m.cur + 1)
		return
	}
	m.quit = true
}

func (m *model) setJump() {
	if m.help != nil {
		return
	}
	v := m.view()
	m.prevJump = &mark{m.cur, v.real(v.top.line)}
}

// goLine shows source line n (1-based) at the top.
func (m *model) goLine(n int) {
	m.setJump()
	v := m.view()
	if n < 1 {
		n = 1
	}
	v.top = pos{v.viewIndex(n - 1), 0}
	m.clampTop()
}

func (m *model) goEnd() {
	m.setJump()
	m.view().top = m.endTop()
}

func (m *model) goPercent(p int) {
	m.setJump()
	v := m.view()
	if p > 100 {
		p = 100
	}
	v.top = pos{v.count() * p / 100, 0}
	m.clampTop()
}

func (m *model) switchFile(i int) {
	if i < 0 || i >= len(m.files) {
		if i < 0 {
			m.msg = "No previous file"
		} else {
			m.msg = "No next file"
		}
		return
	}
	m.help = nil
	m.cur, m.lastMatch, m.follow = i, -1, false
	m.files[i].src.start(m.notify)
	m.gen++
}

// ---- searching ----

func hasUpper(s string) bool {
	for _, r := range s {
		if unicode.IsUpper(r) {
			return true
		}
	}
	return false
}

func (m *model) compile(pat string) (*regexp.Regexp, error) {
	if m.opt.icase == 2 || m.opt.icase == 1 && !hasUpper(pat) {
		pat = "(?i)" + pat
	}
	return regexp.Compile(pat)
}

// setSearch installs a search pattern ("!" prefix: non-matching lines).
func (m *model) setSearch(pat string, back bool) bool {
	neg := strings.HasPrefix(pat, "!")
	body := strings.TrimPrefix(pat, "!")
	re, err := m.compile(body)
	if err != nil {
		m.msg = "Invalid pattern: " + strings.TrimPrefix(err.Error(), "error parsing regexp: ")
		return false
	}
	m.search, m.searchNeg, m.searchPat, m.searchBack = re, neg, pat, back
	m.lastMatch = -1
	m.gen++
	return true
}

func (m *model) matches(v *fileView, i int) bool {
	return m.search.MatchString(plainText(v.text(i), m.opt.ansi)) != m.searchNeg
}

// findFrom returns the count-th matching view line from start, or -1.
func (m *model) findFrom(start int, back bool, count int) int {
	v := m.view()
	cnt := v.count()
	step := 1
	if back {
		step = -1
	}
	if count < 1 {
		count = 1
	}
	for i := start; i >= 0 && i < cnt; i += step {
		if m.matches(v, i) {
			if count--; count == 0 {
				return i
			}
		}
	}
	return -1
}

// searchAgain repeats the search (reverse flips the direction).
func (m *model) searchAgain(reverse bool, count int) {
	if m.search == nil {
		m.msg = "No previous regular expression"
		return
	}
	v := m.view()
	back := m.searchBack != reverse
	start := v.top.line
	if back {
		start--
	}
	if m.lastMatch >= 0 && m.lastMatch >= v.top.line && m.lastMatch <= m.bottom().line {
		if back {
			start = m.lastMatch - 1
		} else {
			start = m.lastMatch + 1
		}
	}
	i := m.findFrom(start, back, count)
	if i < 0 {
		m.msg = "Pattern not found"
		if !v.src.isEOF() && !back {
			m.msg += " (still reading input)"
		}
		return
	}
	m.setJump()
	m.lastMatch = i
	v.top = pos{i, 0}
	m.clampTop()
}

func (m *model) setFilter(pat string) {
	v := m.view()
	if pat == "" {
		v.setMapping(nil, false, "", m.opt.squeeze, m.opt.ansi)
		m.lastMatch = -1
		m.clampTop()
		return
	}
	neg := strings.HasPrefix(pat, "!")
	re, err := m.compile(strings.TrimPrefix(pat, "!"))
	if err != nil {
		m.msg = "Invalid pattern: " + strings.TrimPrefix(err.Error(), "error parsing regexp: ")
		return
	}
	v.setMapping(re, neg, pat, m.opt.squeeze, m.opt.ansi)
	m.lastMatch = -1
	m.clampTop()
	if v.count() == 0 && v.src.isEOF() {
		m.msg = "Pattern not found"
	}
}

// ---- events ----

// onData is called when new input arrived (or on a follow-mode tick).
func (m *model) onData() {
	if m.follow {
		m.files[m.cur].src.poll()
		m.view().top = m.endTop()
	}
	m.runStart()
}

// runStart executes +cmd / -p start commands as soon as data allows.
func (m *model) runStart() {
	for len(m.start) > 0 {
		c := &m.start[0]
		v := m.files[m.cur]
		eof := v.src.isEOF()
		switch c.kind {
		case 'n':
			if v.src.count() < c.n && !eof {
				return
			}
			m.goLine(c.n)
		case 'G':
			m.goEnd()
			if !eof {
				return
			}
		case '/':
			if m.search == nil {
				break
			}
			i := m.findFrom(c.n, false, 1)
			if i < 0 {
				if !eof {
					if cnt := v.count(); cnt > 1 {
						c.n = cnt - 1
					}
					return
				}
				m.msg = "Pattern not found"
				break
			}
			m.lastMatch = i
			v.top = pos{i, 0}
			m.clampTop()
		case 'F':
			m.follow = true
			v.top = m.endTop()
		}
		m.start = m.start[1:]
	}
}

func (m *model) resize(w, h int) {
	m.w, m.h = w, h
	m.gen++
	m.clampTop()
}

// takeCount consumes the typed number prefix.
func (m *model) takeCount() (int, bool) {
	if m.digits == "" {
		return 0, false
	}
	n, err := strconv.Atoi(m.digits)
	m.digits = ""
	if err != nil {
		return 1 << 30, true
	}
	return n, true
}

func (m *model) countOr(def int) int {
	if n, ok := m.takeCount(); ok && n > 0 {
		return n
	}
	return def
}

func (m *model) half() int {
	if m.halfPage > 0 {
		return m.halfPage
	}
	h := m.pageRows() / 2
	if h < 1 {
		h = 1
	}
	return h
}

func (m *model) handleMouse(ev *tcell.EventMouse) {
	switch b := ev.Buttons(); {
	case b&tcell.WheelUp != 0:
		m.follow = false
		m.scrollUp(3)
	case b&tcell.WheelDown != 0:
		m.scrollDown(3)
	}
}

func (m *model) handleKey(ev *tcell.EventKey) {
	key, r := ev.Key(), ev.Rune()
	if m.prompt != nil {
		m.promptKey(key, r)
		return
	}
	if m.follow {
		if key == tcell.KeyCtrlC || key == tcell.KeyEscape || key == tcell.KeyRune && (r == 'q' || r == 'Q') {
			m.follow = false
		}
		return
	}
	m.msg = ""
	if m.pending != 0 {
		p := m.pending
		m.pending = 0
		if key == tcell.KeyRune {
			m.pendingKey(p, r)
		}
		m.digits = ""
		return
	}
	switch key {
	case tcell.KeyRune:
		m.runeKey(r)
		return
	case tcell.KeyDown, tcell.KeyEnter, tcell.KeyCtrlE, tcell.KeyCtrlN, tcell.KeyCtrlJ:
		m.forward(m.countOr(1))
	case tcell.KeyUp, tcell.KeyCtrlY, tcell.KeyCtrlP, tcell.KeyCtrlK:
		m.scrollUp(m.countOr(1))
	case tcell.KeyPgDn, tcell.KeyCtrlF, tcell.KeyCtrlV:
		m.forward(m.countOr(m.pageRows()))
	case tcell.KeyPgUp, tcell.KeyCtrlB:
		m.scrollUp(m.countOr(m.pageRows()))
	case tcell.KeyCtrlD:
		m.halfDown()
	case tcell.KeyCtrlU:
		m.halfUp()
	case tcell.KeyHome:
		m.goLine(m.countOr(1))
	case tcell.KeyEnd:
		m.endKey()
	case tcell.KeyLeft:
		m.hscroll(-1)
	case tcell.KeyRight:
		m.hscroll(1)
	case tcell.KeyCtrlL, tcell.KeyCtrlR:
		m.sync = true
	case tcell.KeyCtrlG:
		m.msg = m.statusText(true)
	case tcell.KeyCtrlC:
		if m.opt.quitCtrlC {
			m.quit = true
		}
	case tcell.KeyEscape:
		m.digits = ""
		return
	}
	m.digits = ""
}

func (m *model) halfDown() {
	if n, ok := m.takeCount(); ok && n > 0 {
		m.halfPage = n
	}
	m.forward(m.half())
}

func (m *model) halfUp() {
	if n, ok := m.takeCount(); ok && n > 0 {
		m.halfPage = n
	}
	m.scrollUp(m.half())
}

func (m *model) endKey() {
	if n, ok := m.takeCount(); ok {
		m.goLine(n)
		return
	}
	m.goEnd()
}

func (m *model) hscroll(dir int) {
	if !m.opt.chop {
		return
	}
	v := m.view()
	n := m.opt.shift
	if c, ok := m.takeCount(); ok && c > 0 {
		n = c
	}
	if n <= 0 {
		n = m.textWidth() / 2
		if n < 1 {
			n = 1
		}
	}
	v.hscroll += dir * n
	if v.hscroll < 0 {
		v.hscroll = 0
	}
}

func (m *model) runeKey(r rune) {
	if r >= '0' && r <= '9' {
		m.digits += string(r)
		return
	}
	defer func() { m.digits = "" }()
	switch r {
	case 'q', 'Q':
		if m.help != nil {
			m.closeHelp()
		} else {
			m.quit = true
		}
	case 'j', 'e', 'J':
		m.forward(m.countOr(1))
	case 'k', 'y', 'Y', 'K':
		m.scrollUp(m.countOr(1))
	case ' ', 'f', 'z':
		m.forward(m.countOr(m.pageRows()))
	case 'b', 'w':
		m.scrollUp(m.countOr(m.pageRows()))
	case 'd':
		m.halfDown()
	case 'u':
		m.halfUp()
	case 'g', '<':
		m.goLine(m.countOr(1))
	case 'G', '>':
		m.endKey()
	case 'p', '%':
		n, _ := m.takeCount()
		m.goPercent(n)
	case 'n':
		m.searchAgain(false, m.countOr(1))
	case 'N':
		m.searchAgain(true, m.countOr(1))
	case '/', '?', '&':
		label := string(r)
		if r == '&' {
			label = "&/"
		}
		m.prompt = &promptState{kind: r, label: label, count: m.countOr(1)}
	case 'F':
		if m.help == nil {
			m.follow = true
			m.view().top = m.endTop()
		}
	case 'r', 'R':
		m.sync = true
	case 'h', 'H':
		m.showHelp()
	case '=':
		m.msg = m.statusText(true)
	case 'm', '\'', 'Z', ':', '-':
		m.pending = r
	}
}

func (m *model) pendingKey(p, r rune) {
	switch p {
	case 'Z':
		if r == 'Z' {
			m.quit = true
		}
	case 'm':
		if m.help == nil && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			v := m.view()
			m.marks[r] = mark{m.cur, v.real(v.top.line)}
		}
	case '\'':
		m.jumpMark(r)
	case ':':
		switch r {
		case 'n':
			m.switchFile(m.cur + 1)
		case 'p':
			m.switchFile(m.cur - 1)
		case 'x':
			m.switchFile(0)
		case 'q', 'Q':
			m.quit = true
		case 'f':
			m.msg = m.statusText(true)
		case 'e':
			m.prompt = &promptState{kind: 'e', label: "Examine: "}
		}
	case '-':
		m.toggle(r)
	}
}

func (m *model) jumpMark(r rune) {
	var mk mark
	switch {
	case r == '^':
		m.goLine(1)
		return
	case r == '$':
		m.goEnd()
		return
	case r == '\'':
		if m.prevJump == nil {
			m.goLine(1)
			return
		}
		mk = *m.prevJump
	default:
		var ok bool
		if mk, ok = m.marks[r]; !ok {
			m.msg = "Mark not set"
			return
		}
	}
	m.help = nil
	if mk.file != m.cur {
		m.switchFile(mk.file)
	}
	m.goLine(mk.line + 1)
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

func (m *model) toggle(r rune) {
	switch r {
	case 'N':
		m.opt.number = !m.opt.number
		m.msg = "Line numbers " + onOff(m.opt.number)
	case 'S':
		m.opt.chop = !m.opt.chop
		for _, v := range m.files {
			v.hscroll = 0
		}
		if m.opt.chop {
			m.msg = "Chop long lines"
		} else {
			m.msg = "Fold long lines"
		}
	case 'i':
		if m.opt.icase == 1 {
			m.opt.icase = 0
		} else {
			m.opt.icase = 1
		}
		m.msg = "Ignore case in searches (smart) " + onOff(m.opt.icase == 1)
		m.recompile()
	case 'I':
		if m.opt.icase == 2 {
			m.opt.icase = 0
		} else {
			m.opt.icase = 2
		}
		m.msg = "Ignore case in searches " + onOff(m.opt.icase == 2)
		m.recompile()
	case 'R', 'r':
		m.opt.ansi = !m.opt.ansi
		m.remap()
		m.msg = "Raw control characters (colours) " + onOff(m.opt.ansi)
	case 's':
		m.opt.squeeze = !m.opt.squeeze
		m.remap()
		m.msg = "Squeeze blank lines " + onOff(m.opt.squeeze)
	default:
		m.msg = fmt.Sprintf("There is no -%c option (N S i I R s can be toggled)", r)
		return
	}
	m.gen++
	m.clampTop()
}

func (m *model) recompile() {
	if m.search != nil {
		m.setSearch(m.searchPat, m.searchBack)
	}
}

func (m *model) remap() {
	for _, v := range m.files {
		re := v.filter
		if re != nil {
			re, _ = m.compile(strings.TrimPrefix(v.filterPat, "!"))
		}
		v.setMapping(re, v.filterNeg, v.filterPat, m.opt.squeeze, m.opt.ansi)
	}
}

func (m *model) promptKey(key tcell.Key, r rune) {
	p := m.prompt
	switch key {
	case tcell.KeyEscape, tcell.KeyCtrlC:
		m.prompt = nil
	case tcell.KeyEnter:
		m.prompt = nil
		m.submit(p)
	case tcell.KeyBackspace, tcell.KeyBackspace2:
		if len(p.text) == 0 {
			m.prompt = nil
		} else {
			p.text = p.text[:len(p.text)-1]
		}
	case tcell.KeyCtrlU:
		p.text = nil
	case tcell.KeyRune:
		p.text = append(p.text, r)
	}
}

func (m *model) submit(p *promptState) {
	text := string(p.text)
	switch p.kind {
	case '/', '?':
		back := p.kind == '?'
		if text == "" {
			if m.search == nil {
				m.msg = "No previous regular expression"
				return
			}
			m.searchBack = back
			m.searchAgain(false, p.count)
			return
		}
		if m.setSearch(text, back) {
			m.searchAgain(false, p.count)
		}
	case '&':
		m.setFilter(text)
	case 'e':
		name := strings.TrimSpace(text)
		if name == "" {
			return
		}
		if fi, err := os.Stat(name); err != nil {
			m.msg = name + ": " + reason(err)
			return
		} else if fi.IsDir() {
			m.msg = name + " is a directory"
			return
		}
		v := newView(newFileSource(name), &m.opt)
		at := m.cur + 1
		m.files = append(m.files[:at], append([]*fileView{v}, m.files[at:]...)...)
		m.switchFile(at)
	}
}

func (m *model) showHelp() {
	if m.help != nil {
		return
	}
	m.help = newView(newTextSource("HELP", helpText), &m.opt)
	m.lastMatch = -1
}

func (m *model) closeHelp() {
	m.help = nil
	m.lastMatch = -1
}

// ---- status ----

// statusText describes the position; long adds byte counts and file index.
func (m *model) statusText(long bool) string {
	v := m.view()
	eof, err, nbytes := v.src.state()
	name := v.src.name
	if m.help != nil {
		name = "HELP -- Press q when done"
	}
	cnt := v.count()
	if cnt == 0 {
		switch {
		case err != nil:
			return v.src.name + ": " + reason(err)
		case !eof:
			return name + " (reading...)"
		case v.mapped && v.filter != nil:
			return name + " [&" + v.filterPat + "] (no matching lines)"
		}
		return name + " (empty)"
	}
	var b strings.Builder
	b.WriteString(name)
	if m.help == nil && len(m.files) > 1 && (long || m.opt.prompt != 1) {
		fmt.Fprintf(&b, " (file %d of %d)", m.cur+1, len(m.files))
	}
	first := v.real(v.top.line) + 1
	last := v.real(m.bottom().line) + 1
	total := v.src.count()
	if m.opt.prompt != 1 || long {
		fmt.Fprintf(&b, " lines %d-%d", first, last)
		if eof {
			fmt.Fprintf(&b, "/%d", total)
		}
	}
	if long || m.opt.prompt == 2 {
		fmt.Fprintf(&b, " byte %d", nbytes)
	}
	end := eof && m.atEnd()
	if eof && !end && total > 0 {
		fmt.Fprintf(&b, " %d%%", last*100/total)
	}
	if v.mapped && v.filter != nil {
		fmt.Fprintf(&b, " [&%s]", v.filterPat)
	}
	if end {
		b.WriteString(" (END)")
		if m.help == nil && m.cur+1 < len(m.files) {
			b.WriteString(" - Next: " + m.files[m.cur+1].src.name)
		}
	}
	return b.String()
}

const helpText = `                   SUMMARY OF LESS COMMANDS (wintools)

  A number N typed before a command changes its meaning (see below).

  h  H                 Display this help.
  q  Q  :q  ZZ         Exit.

                           MOVING

  e  ^E  j  ^N  CR  Down   Forward  one line (or N lines).
  y  ^Y  k  ^K  ^P  Up     Backward one line (or N lines).
  f  ^F  ^V  SPACE  PgDn   Forward  one window (or N lines).
  b  ^B  PgUp              Backward one window (or N lines).
  d  ^D                    Forward  one half-window (N sets the size).
  u  ^U                    Backward one half-window (N sets the size).
  Right / Left             Scroll horizontally half a screen (with -S).
  F                        Forward forever, like "tail -f"; ^C or q stops.
  r  ^R  ^L                Repaint the screen.
  Mouse wheel              Scroll three lines.

                           JUMPING

  g  <  Home               Go to first line in file (or line N).
  G  >  End                Go to last line in file (or line N).
  p  %                     Go to N percent into the file.
  m<letter>                Mark the current top line with <letter>.
  '<letter>                Go to a previously marked position.
  ''                       Go to the previous position.
  '^  '$                   Go to the start / end of the file.

                           SEARCHING

  /pattern                 Search forward for (N-th) matching line.
  ?pattern                 Search backward for (N-th) matching line.
  n                        Repeat previous search (for N-th occurrence).
  N                        Repeat previous search in reverse direction.
  &pattern                 Display only matching lines (& alone: all lines).
        Patterns are regular expressions. A leading ! selects lines that
        do NOT match. An empty pattern repeats the previous search.

                           FILES

  :n  :p  :x               Examine the next / previous / first file.
  :e file                  Examine a new file.
  =  ^G  :f                Print current file name and position.

                           OPTIONS (type - then the letter to toggle)

  -N  line numbers         -S  chop long lines        -s  squeeze blank lines
  -i  smart ignore case    -I  ignore case            -R  ANSI colours
`

// reason turns an error into a short message like GNU tools print.
func reason(err error) string {
	var pe *os.PathError
	if e, ok := err.(*os.PathError); ok {
		pe = e
		err = pe.Err
	}
	if os.IsNotExist(err) {
		return "No such file or directory"
	}
	return err.Error()
}
