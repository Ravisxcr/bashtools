package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

func numbered(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	return b.String()
}

func newTestModel(text string, o options, w, h int) *model {
	return newModel(o, []*source{newTextSource("test.txt", text)}, w, h)
}

func press(m *model, k tcell.Key) { m.handleKey(tcell.NewEventKey(k, 0, tcell.ModNone)) }

func typeKeys(m *model, s string) {
	for _, r := range s {
		if r == '\n' {
			press(m, tcell.KeyEnter)
			continue
		}
		m.handleKey(tcell.NewEventKey(tcell.KeyRune, r, tcell.ModNone))
	}
}

// render draws m on a simulation screen and returns it with the rows.
func render(t *testing.T, m *model) (tcell.SimulationScreen, []string) {
	t.Helper()
	s := tcell.NewSimulationScreen("")
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Fini)
	s.SetSize(m.w, m.h)
	m.draw(s)
	s.Show()
	cells, w, h := s.GetContents()
	rows := make([]string, h)
	for y := 0; y < h; y++ {
		var b strings.Builder
		for x := 0; x < w; x++ {
			c := cells[y*w+x]
			if len(c.Runes) == 0 {
				continue // second half of a wide character
			}
			b.WriteString(string(c.Runes))
		}
		rows[y] = strings.TrimRight(b.String(), " ")
	}
	return s, rows
}

func cellAt(s tcell.SimulationScreen, x, y int) tcell.SimCell {
	cells, w, _ := s.GetContents()
	return cells[y*w+x]
}

func reversed(c tcell.SimCell) bool {
	_, _, a := c.Style.Decompose()
	return a&tcell.AttrReverse != 0
}

func TestScrollKeys(t *testing.T) {
	m := newTestModel(numbered(100), options{}, 40, 11) // 10 text rows
	top := func() int { return m.view().top.line }
	steps := []struct {
		keys string
		key  tcell.Key
		want int
	}{
		{"j", 0, 1}, {"5j", 0, 6}, {"k", 0, 5}, {"e", 0, 6}, {"y", 0, 5},
		{" ", 0, 15}, {"b", 0, 5}, {"f", 0, 15}, {"d", 0, 20}, {"u", 0, 15},
		{"G", 0, 90}, {"j", 0, 90}, {"g", 0, 0}, {"50g", 0, 49}, {"95g", 0, 90},
		{"<", 0, 0}, {">", 0, 90}, {"20G", 0, 19}, {"50p", 0, 50}, {"3 ", 0, 53},
		{"", tcell.KeyHome, 0}, {"", tcell.KeyDown, 1}, {"", tcell.KeyEnter, 2},
		{"", tcell.KeyCtrlN, 3}, {"", tcell.KeyCtrlE, 4}, {"", tcell.KeyUp, 3},
		{"", tcell.KeyCtrlP, 2}, {"", tcell.KeyCtrlY, 1}, {"", tcell.KeyCtrlK, 0},
		{"", tcell.KeyPgDn, 10}, {"", tcell.KeyCtrlF, 20}, {"", tcell.KeyCtrlV, 30},
		{"", tcell.KeyPgUp, 20}, {"", tcell.KeyCtrlB, 10}, {"", tcell.KeyCtrlD, 15},
		{"", tcell.KeyCtrlU, 10}, {"", tcell.KeyEnd, 90}, {"10k", 0, 80},
		{"3d", 0, 83}, {"d", 0, 86}, // count sets the half-page size
	}
	for i, st := range steps {
		if st.keys != "" {
			typeKeys(m, st.keys)
		} else {
			press(m, st.key)
		}
		if top() != st.want {
			t.Fatalf("step %d (%q/%v): top = %d, want %d", i, st.keys, st.key, top(), st.want)
		}
	}
}

func TestStatusAndRender(t *testing.T) {
	m := newTestModel(numbered(100), options{}, 40, 11)
	_, rows := render(t, m)
	if rows[0] != "line 1" || rows[9] != "line 10" {
		t.Errorf("rows = %q", rows)
	}
	if rows[10] != "test.txt lines 1-10/100 10%" {
		t.Errorf("status = %q", rows[10])
	}
	typeKeys(m, "G")
	_, rows = render(t, m)
	if rows[10] != "test.txt lines 91-100/100 (END)" {
		t.Errorf("end status = %q", rows[10])
	}
	// Short file: tildes after EOF.
	m = newTestModel("a\nb\n", options{}, 30, 6)
	_, rows = render(t, m)
	if rows[0] != "a" || rows[1] != "b" || rows[2] != "~" || rows[4] != "~" || !strings.HasSuffix(rows[5], "(END)") {
		t.Errorf("short file rows = %q", rows)
	}
	// -m and -M prompts.
	m = newTestModel(numbered(100), options{prompt: 1}, 40, 11)
	if got := m.statusText(false); got != "test.txt 10%" {
		t.Errorf("-m status = %q", got)
	}
	m = newTestModel(numbered(100), options{prompt: 2}, 40, 11)
	if got := m.statusText(false); !strings.Contains(got, "byte 792") {
		t.Errorf("-M status = %q", got)
	}
	typeKeys(m, "=")
	if _, rows = render(t, m); !strings.Contains(rows[10], "lines 1-10/100") {
		t.Errorf("= message = %q", rows[10])
	}
}

func TestEmptyAndUnterminated(t *testing.T) {
	m := newTestModel("", options{}, 20, 5)
	typeKeys(m, "jG g")
	if got := m.statusText(false); got != "test.txt (empty)" {
		t.Errorf("empty status = %q", got)
	}
	m = newTestModel("one\ntwo", options{}, 20, 5)
	if c := m.view().count(); c != 2 || m.view().text(1) != "two" {
		t.Errorf("unterminated: count %d, line %q", c, m.view().text(1))
	}
	m = newTestModel("dos\r\nlines\r\n", options{}, 20, 5)
	if m.view().text(0) != "dos" {
		t.Errorf("CRLF not stripped: %q", m.view().text(0))
	}
}

func TestWrapAndChop(t *testing.T) {
	long := strings.Repeat("abcdefghij", 3) // 30 columns
	text := "short\n" + long + "\nlast\n"
	m := newTestModel(text, options{}, 12, 4) // 3 text rows
	_, rows := render(t, m)
	want := []string{"short", "abcdefghijab", "cdefghijabcd"}
	for i, w := range want {
		if rows[i] != w {
			t.Errorf("wrap row %d = %q, want %q", i, rows[i], w)
		}
	}
	// Scrolling moves by screen rows, including inside a wrapped line.
	typeKeys(m, "j")
	if p := m.view().top; p != (pos{1, 0}) {
		t.Errorf("after j: %+v", p)
	}
	typeKeys(m, "j")
	if p := m.view().top; p != (pos{1, 1}) {
		t.Errorf("after 2j: %+v", p)
	}
	typeKeys(m, "G")
	_, rows = render(t, m)
	if rows[0] != "cdefghijabcd" || rows[1] != "efghij" || rows[2] != "last" {
		t.Errorf("wrap end rows = %q", rows)
	}
	typeKeys(m, "k")
	if p := m.view().top; p != (pos{1, 0}) {
		t.Errorf("after k: %+v", p)
	}

	// -S chops and scrolls sideways; Left/Right do nothing when wrapping.
	m = newTestModel(text, options{chop: true}, 12, 4)
	_, rows = render(t, m)
	if rows[1] != "abcdefghijab" || rows[2] != "last" {
		t.Errorf("chop rows = %q", rows)
	}
	press(m, tcell.KeyRight)
	_, rows = render(t, m)
	if rows[1] != "ghijabcdefgh" || rows[0] != "" {
		t.Errorf("after Right: %q", rows)
	}
	press(m, tcell.KeyLeft)
	press(m, tcell.KeyLeft)
	if m.view().hscroll != 0 {
		t.Errorf("hscroll = %d", m.view().hscroll)
	}
	typeKeys(m, "-S")
	press(m, tcell.KeyRight)
	if m.view().hscroll != 0 || m.opt.chop {
		t.Errorf("toggle -S / Right in wrap mode: chop=%v hscroll=%d", m.opt.chop, m.view().hscroll)
	}
}

func TestLineNumbers(t *testing.T) {
	m := newTestModel("first\n"+strings.Repeat("x", 30)+"\n", options{number: true}, 20, 5)
	_, rows := render(t, m)
	if rows[0] != "      1 first" || rows[1] != "      2 xxxxxxxxxxxx" || rows[2] != "        xxxxxxxxxxxx" {
		t.Errorf("-N rows = %q", rows)
	}
	typeKeys(m, "-N")
	_, rows = render(t, m)
	if rows[0] != "first" || !strings.Contains(m.msg, "off") {
		t.Errorf("after -N toggle: %q (msg %q)", rows[0], m.msg)
	}
}

func TestExpandAndControls(t *testing.T) {
	cases := []struct {
		in   string
		ansi bool
		tabs int
		want string
	}{
		{"a\tb", false, 8, "a       b"},
		{"ab\tc\td", false, 4, "ab  c   d"},
		{"x\x01y\x7f", false, 8, "x^Ay^?"},
		{"bad\xffbyte", false, 8, "bad<FF>byte"},
		{"\x1b[31mred\x1b[0m", false, 8, "^[[31mred^[[0m"},
		{"\x1b[31mred\x1b[0m!", true, 8, "red!"},
		{"a\x1b[2Kb\x1b]0;title\x07c\x1b]8;;http://x\x1b\\d", true, 8, "abcd"},
		{"\u0085", false, 8, "<U+0085>"},
	}
	for _, c := range cases {
		gs, _ := parseLine(c.in, c.ansi)
		if got := cellsString(expand(gs, c.tabs, nil)); got != c.want {
			t.Errorf("expand(%q, ansi=%v) = %q, want %q", c.in, c.ansi, got, c.want)
		}
	}
}

func TestANSIStyles(t *testing.T) {
	gs, plain := parseLine("\x1b[1;31mA\x1b[0mB\x1b[38;5;200mC\x1b[48;2;1;2;3mD\x1b[4;94mE\x1b[24;39mF\x1b[mG", true)
	if plain != "ABCDEFG" {
		t.Fatalf("plain = %q", plain)
	}
	check := func(i int, fg, bg tcell.Color, attr tcell.AttrMask) {
		t.Helper()
		f, b, a := gs[i].style.Decompose()
		if f != fg || b != bg || a != attr {
			t.Errorf("glyph %c: fg %v bg %v attr %v; want %v %v %v", gs[i].r, f, b, a, fg, bg, attr)
		}
	}
	check(0, tcell.PaletteColor(1), tcell.ColorDefault, tcell.AttrBold)
	check(1, tcell.ColorDefault, tcell.ColorDefault, 0)
	check(2, tcell.PaletteColor(200), tcell.ColorDefault, 0)
	check(3, tcell.PaletteColor(200), tcell.NewRGBColor(1, 2, 3), 0)
	check(4, tcell.PaletteColor(12), tcell.NewRGBColor(1, 2, 3), tcell.AttrUnderline)
	check(5, tcell.ColorDefault, tcell.NewRGBColor(1, 2, 3), 0)
	check(6, tcell.ColorDefault, tcell.ColorDefault, 0)

	// Rendered: the colour reaches the screen cell.
	m := newTestModel("\x1b[32mgreen\x1b[0m plain\n", options{ansi: true}, 20, 3)
	s, rows := render(t, m)
	if rows[0] != "green plain" {
		t.Errorf("row = %q", rows[0])
	}
	if fg, _, _ := cellAt(s, 0, 0).Style.Decompose(); fg != tcell.PaletteColor(2) {
		t.Errorf("fg = %v", fg)
	}
	if fg, _, _ := cellAt(s, 6, 0).Style.Decompose(); fg != tcell.ColorDefault {
		t.Errorf("plain fg = %v", fg)
	}
	if got := keepSGR("\x1b[1mA\x1b[2KB\x1b]0;t\x07"); got != "\x1b[1mAB" {
		t.Errorf("keepSGR = %q", got)
	}
}

func TestOverstrike(t *testing.T) {
	gs, plain := parseLine("b\bbo\bo_\bu", false)
	if plain != "bou" || len(gs) != 3 {
		t.Fatalf("plain %q, %d glyphs", plain, len(gs))
	}
	if _, _, a := gs[0].style.Decompose(); a&tcell.AttrBold == 0 {
		t.Error("b\\bb not bold")
	}
	if _, _, a := gs[2].style.Decompose(); a&tcell.AttrUnderline == 0 {
		t.Error("_\\bu not underlined")
	}
}

func TestUnicodeWidths(t *testing.T) {
	gs, _ := parseLine("日本語x", false)
	cs := expand(gs, 8, nil)
	if lineWidth(cs) != 7 {
		t.Errorf("width = %d", lineWidth(cs))
	}
	rows := wrapRows(cs, 5)
	if len(rows) != 2 || cellsString(rows[0]) != "日本" || cellsString(rows[1]) != "語x" {
		t.Errorf("wrap = %d rows", len(rows))
	}
	if got := cellsString(chopRow(cs, 1, 4)); got != " 本 " && got != " 本" {
		t.Errorf("chop straddle = %q", got)
	}
	gs, _ = parseLine("e\u0301t", false)
	cs = expand(gs, 8, nil)
	if len(cs) != 2 || len(cs[0].comb) != 1 {
		t.Errorf("combining: %+v", cs)
	}
	m := newTestModel("日本語の文章\n", options{}, 7, 3)
	_, rows2 := render(t, m)
	if rows2[0] != "日本語" || rows2[1] != "の文章" {
		t.Errorf("wide render = %q", rows2)
	}
}

func searchText() string {
	var b strings.Builder
	for i := 1; i <= 60; i++ {
		if i == 10 || i == 30 || i == 50 {
			fmt.Fprintf(&b, "line %d has Foo here\n", i)
		} else {
			fmt.Fprintf(&b, "line %d\n", i)
		}
	}
	return b.String()
}

func TestSearch(t *testing.T) {
	m := newTestModel(searchText(), options{}, 40, 11)
	top := func() int { return m.view().top.line }
	typeKeys(m, "/Foo\n")
	if top() != 9 {
		t.Fatalf("/Foo: top %d", top())
	}
	s, rows := render(t, m)
	if rows[0] != "line 10 has Foo here" || !reversed(cellAt(s, 12, 0)) || reversed(cellAt(s, 11, 0)) || reversed(cellAt(s, 15, 0)) {
		t.Errorf("highlight wrong: %q", rows[0])
	}
	typeKeys(m, "n")
	if top() != 29 {
		t.Errorf("n: top %d", top())
	}
	typeKeys(m, "n")
	if top() != 49 {
		t.Errorf("n: top %d (should be clamped to 49 at most)", top())
	}
	typeKeys(m, "n")
	if m.msg != "Pattern not found" {
		t.Errorf("msg %q", m.msg)
	}
	typeKeys(m, "N")
	if top() != 29 {
		t.Errorf("N: top %d", top())
	}
	typeKeys(m, "g2/Foo\n")
	if top() != 29 {
		t.Errorf("2/Foo: top %d", top())
	}
	typeKeys(m, "G?Foo\n")
	if top() != 49 { // line 50 is visible at end; the backward search finds it from the top line - 1? no: from top-1
		// top after G is 50 (lines 51-60); searching backwards from line 50 finds index 49.
		t.Errorf("?Foo: top %d", top())
	}
	typeKeys(m, "n")
	if top() != 29 {
		t.Errorf("? then n: top %d", top())
	}
	typeKeys(m, "N")
	if top() != 49 {
		t.Errorf("? then N: top %d", top())
	}
	// Empty pattern repeats the previous search.
	typeKeys(m, "g/\n")
	if top() != 9 {
		t.Errorf("empty /: top %d", top())
	}
	// Case sensitivity.
	typeKeys(m, "g/foo\n")
	if m.msg != "Pattern not found" {
		t.Errorf("case-sensitive search found foo: msg %q top %d", m.msg, top())
	}
	typeKeys(m, "-i")
	typeKeys(m, "g/foo\n")
	if top() != 9 {
		t.Errorf("-i /foo: top %d msg %q", top(), m.msg)
	}
	typeKeys(m, "g/FOO\n") // smart case: upper case makes it sensitive
	if m.msg != "Pattern not found" {
		t.Errorf("-i /FOO should not match Foo, top %d", top())
	}
	typeKeys(m, "-I")
	typeKeys(m, "g/FOO\n")
	if top() != 9 {
		t.Errorf("-I /FOO: top %d msg %q", top(), m.msg)
	}
	// Negated search and bad regexp.
	typeKeys(m, "g/!line\n")
	if m.msg != "Pattern not found" {
		t.Errorf("/!line: msg %q", m.msg)
	}
	typeKeys(m, "/(\n")
	if !strings.HasPrefix(m.msg, "Invalid pattern") {
		t.Errorf("/(: msg %q", m.msg)
	}
	// Escape cancels a prompt; Backspace on empty input cancels too.
	typeKeys(m, "/abc")
	press(m, tcell.KeyEscape)
	typeKeys(m, "/")
	press(m, tcell.KeyBackspace2)
	if m.prompt != nil {
		t.Error("prompt still open")
	}
}

func TestSearchPromptRender(t *testing.T) {
	m := newTestModel(numbered(5), options{}, 20, 4)
	typeKeys(m, "/ab")
	press(m, tcell.KeyBackspace)
	typeKeys(m, "x")
	s, rows := render(t, m)
	if rows[3] != "/ax" {
		t.Errorf("prompt row = %q", rows[3])
	}
	if x, y, vis := s.GetCursor(); !vis || x != 3 || y != 3 {
		t.Errorf("cursor %d,%d %v", x, y, vis)
	}
	m = newTestModel(numbered(50), options{}, 20, 4)
	typeKeys(m, "12")
	if _, rows = render(t, m); rows[3] != ":12" {
		t.Errorf("count prompt = %q", rows[3])
	}
}

func TestFilter(t *testing.T) {
	m := newTestModel(searchText(), options{number: true}, 40, 11)
	typeKeys(m, "&Foo\n")
	if m.view().count() != 3 {
		t.Fatalf("filtered count = %d", m.view().count())
	}
	_, rows := render(t, m)
	if rows[0] != "     10 line 10 has Foo here" || rows[2] != "     50 line 50 has Foo here" || rows[3] != "~" {
		t.Errorf("filtered rows = %q", rows)
	}
	if !strings.Contains(rows[10], "[&Foo]") || !strings.Contains(rows[10], "(END)") {
		t.Errorf("status = %q", rows[10])
	}
	// Searching inside a filtered view, then clearing the filter keeps place.
	typeKeys(m, "/50\n")
	typeKeys(m, "&\n")
	// All three matches fit on one screen, so the top stayed on line 10.
	if m.view().count() != 60 || m.view().top.line != 9 {
		t.Errorf("unfiltered: count %d top %d", m.view().count(), m.view().top.line)
	}
	typeKeys(m, "&!line\n")
	if m.view().count() != 0 || !strings.Contains(m.statusText(false), "no matching lines") {
		t.Errorf("negated filter: count %d, %q", m.view().count(), m.statusText(false))
	}
}

func TestSqueeze(t *testing.T) {
	m := newTestModel("a\n\n\n\nb\n\nc\n", options{squeeze: true}, 20, 10)
	_, rows := render(t, m)
	if strings.Join(rows[:6], "|") != "a||b||c|~" {
		t.Errorf("squeezed = %q", rows)
	}
	typeKeys(m, "-s")
	if m.view().count() != 7 {
		t.Errorf("after -s toggle count = %d", m.view().count())
	}
}

func TestMarks(t *testing.T) {
	m := newTestModel(numbered(100), options{}, 40, 11)
	typeKeys(m, "20gma")
	typeKeys(m, "G")
	typeKeys(m, "'a")
	if m.view().top.line != 19 {
		t.Errorf("'a: top %d", m.view().top.line)
	}
	typeKeys(m, "''")
	if m.view().top.line != 90 {
		t.Errorf("'': top %d", m.view().top.line)
	}
	typeKeys(m, "'^")
	if m.view().top.line != 0 {
		t.Errorf("'^: top %d", m.view().top.line)
	}
	typeKeys(m, "'$")
	if m.view().top.line != 90 {
		t.Errorf("'$: top %d", m.view().top.line)
	}
	typeKeys(m, "'z")
	if m.msg != "Mark not set" {
		t.Errorf("msg %q", m.msg)
	}
}

func TestQuitKeys(t *testing.T) {
	for _, keys := range []string{"q", "Q", ":q", "ZZ", ":Q"} {
		m := newTestModel(numbered(5), options{}, 20, 5)
		typeKeys(m, keys)
		if !m.quit {
			t.Errorf("%q did not quit", keys)
		}
	}
	m := newTestModel(numbered(5), options{}, 20, 5)
	typeKeys(m, "Zq")
	press(m, tcell.KeyCtrlC)
	if m.quit {
		t.Error("Zq or ^C quit without -K")
	}
	m.opt.quitCtrlC = true
	press(m, tcell.KeyCtrlC)
	if !m.quit {
		t.Error("^C with -K did not quit")
	}
}

func TestQuitAtEOF(t *testing.T) {
	// -E: quit the first time the end is reached by moving forward.
	m := newTestModel(numbered(30), options{quitEOF: true}, 20, 11)
	typeKeys(m, " ")
	if m.quit {
		t.Fatal("-E quit too early")
	}
	typeKeys(m, " ")
	if !m.quit {
		t.Error("-E did not quit at EOF")
	}
	// -e: quit only on the next forward move after reaching the end.
	m = newTestModel(numbered(30), options{quitEOF2: true}, 20, 11)
	typeKeys(m, "  ")
	if m.quit {
		t.Fatal("-e quit at first EOF")
	}
	typeKeys(m, "k")
	typeKeys(m, "j")
	if m.quit {
		t.Fatal("-e quit after moving back")
	}
	typeKeys(m, "j")
	if !m.quit {
		t.Error("-e did not quit at second EOF")
	}
	// Mouse wheel never quits.
	m = newTestModel(numbered(5), options{quitEOF2: true}, 20, 11)
	m.handleMouse(tcell.NewEventMouse(0, 0, tcell.WheelDown, 0))
	m.handleMouse(tcell.NewEventMouse(0, 0, tcell.WheelDown, 0))
	if m.quit {
		t.Error("wheel quit")
	}
}

func TestMouseWheel(t *testing.T) {
	m := newTestModel(numbered(100), options{}, 20, 11)
	m.handleMouse(tcell.NewEventMouse(0, 0, tcell.WheelDown, 0))
	m.handleMouse(tcell.NewEventMouse(0, 0, tcell.WheelDown, 0))
	if m.view().top.line != 6 {
		t.Errorf("wheel down: %d", m.view().top.line)
	}
	m.handleMouse(tcell.NewEventMouse(0, 0, tcell.WheelUp, 0))
	if m.view().top.line != 3 {
		t.Errorf("wheel up: %d", m.view().top.line)
	}
}

func TestMultipleFiles(t *testing.T) {
	m := newModel(options{quitEOF: true}, []*source{
		newTextSource("one.txt", "1a\n1b\n"),
		newTextSource("two.txt", numbered(30)),
	}, 30, 6)
	if st := m.statusText(false); !strings.Contains(st, "one.txt (file 1 of 2)") || !strings.Contains(st, "Next: two.txt") {
		t.Errorf("status = %q", st)
	}
	typeKeys(m, ":n")
	if m.cur != 1 {
		t.Fatalf(":n: cur %d", m.cur)
	}
	typeKeys(m, ":n")
	if m.msg != "No next file" {
		t.Errorf("msg %q", m.msg)
	}
	typeKeys(m, "10g:p")
	if m.cur != 0 || m.view().top.line != 0 {
		t.Errorf(":p: cur %d", m.cur)
	}
	typeKeys(m, ":n")
	if m.view().top.line != 9 {
		t.Errorf("position not kept per file: %d", m.view().top.line)
	}
	typeKeys(m, ":x")
	if m.cur != 0 {
		t.Errorf(":x: cur %d", m.cur)
	}
	// -E at the end of the first file moves on to the next one.
	typeKeys(m, " ")
	if m.cur != 1 || m.quit {
		t.Errorf("-E with more files: cur %d quit %v", m.cur, m.quit)
	}
}

func TestExamine(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "other.txt")
	if err := os.WriteFile(p, []byte("other content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := newTestModel(numbered(5), options{}, 30, 6)
	typeKeys(m, ":e"+p+"\n")
	if len(m.files) != 2 || m.cur != 1 {
		t.Fatalf("files %d cur %d", len(m.files), m.cur)
	}
	m.view().src.waitFor(func() bool { return false }, 2*time.Second)
	defer m.view().src.file.Close()
	if m.view().text(0) != "other content" {
		t.Errorf("examined text %q", m.view().text(0))
	}
	typeKeys(m, ":e"+filepath.Join(dir, "missing")+"\n")
	if !strings.Contains(m.msg, "No such file") {
		t.Errorf("msg %q", m.msg)
	}
}

func TestHelpScreen(t *testing.T) {
	m := newTestModel(numbered(5), options{}, 60, 10)
	typeKeys(m, "h")
	_, rows := render(t, m)
	if !strings.Contains(rows[0], "SUMMARY OF LESS COMMANDS") || !strings.HasPrefix(rows[9], "HELP -- Press q when done") {
		t.Errorf("help rows = %q", rows)
	}
	typeKeys(m, "jj q")
	if m.quit || m.help != nil {
		t.Errorf("q in help: quit %v help %v", m.quit, m.help != nil)
	}
	if _, rows = render(t, m); rows[0] != "line 1" {
		t.Errorf("back from help: %q", rows[0])
	}
}

func TestToggleUnknown(t *testing.T) {
	m := newTestModel(numbered(5), options{}, 60, 10)
	typeKeys(m, "-Z")
	if !strings.Contains(m.msg, "no -Z option") {
		t.Errorf("msg %q", m.msg)
	}
	typeKeys(m, "-R")
	if !m.opt.ansi {
		t.Error("-R toggle")
	}
}

func TestStartCommands(t *testing.T) {
	m := newTestModel(searchText(), options{}, 40, 11)
	m.start = []startCmd{{kind: 'n', n: 20}}
	m.runStart()
	if m.view().top.line != 19 {
		t.Errorf("+20: top %d", m.view().top.line)
	}
	m = newTestModel(searchText(), options{}, 40, 11)
	m.start = []startCmd{{kind: '/', pat: "Foo"}}
	m.setSearch("Foo", false)
	m.runStart()
	if m.view().top.line != 9 || m.lastMatch != 9 {
		t.Errorf("+/Foo: top %d", m.view().top.line)
	}
	typeKeys(m, "n")
	if m.view().top.line != 29 {
		t.Errorf("n after +/Foo: top %d", m.view().top.line)
	}
	m = newTestModel(searchText(), options{}, 40, 11)
	m.start = []startCmd{{kind: 'G'}}
	m.runStart()
	if m.view().top.line != 50 || len(m.start) != 0 {
		t.Errorf("+G: top %d", m.view().top.line)
	}
}

// TestStreaming feeds a pipe slowly: the model shows what has arrived, start
// commands wait for their data, and EOF is noticed.
func TestStreaming(t *testing.T) {
	pr, pw := io.Pipe()
	src := newReaderSource("(standard input)", pr)
	m := newModel(options{}, []*source{src}, 30, 6)
	m.start = []startCmd{{kind: 'n', n: 8}}
	notified := make(chan struct{}, 100)
	m.notify = func() { notified <- struct{}{} }
	src.start(m.notify)

	fmt.Fprint(pw, "l1\nl2\nl3")
	waitCount(t, src, 3)
	m.onData()
	if got := m.statusText(false); got != "(standard input) lines 1-3" {
		t.Errorf("partial status %q", got)
	}
	if len(m.start) != 1 {
		t.Error("+8 ran before line 8 arrived")
	}
	fmt.Fprint(pw, " more\n"+numbered(10))
	waitCount(t, src, 13)
	m.onData()
	if m.view().text(2) != "l3 more" || len(m.start) != 0 || m.view().top.line != 7 {
		t.Errorf("line 3 %q, start %v, top %d", m.view().text(2), m.start, m.view().top.line)
	}
	pw.Close()
	deadline := time.Now().Add(2 * time.Second)
	for !src.isEOF() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !strings.Contains(m.statusText(false), "/13") {
		t.Errorf("final status %q", m.statusText(false))
	}
	if len(notified) == 0 {
		t.Error("notify never called")
	}
}

func waitCount(t *testing.T, s *source, n int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for s.count() < n || (n > 0 && s.line(n-1) == "") {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %d lines (have %d)", n, s.count())
		}
		time.Sleep(2 * time.Millisecond)
	}
	time.Sleep(10 * time.Millisecond)
}

func TestFollowGrowingFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "log.txt")
	if err := os.WriteFile(p, []byte(numbered(20)), 0o644); err != nil {
		t.Fatal(err)
	}
	src := newFileSource(p)
	src.readAll()
	defer src.file.Close()
	m := newModel(options{}, []*source{src}, 30, 6)
	typeKeys(m, "F")
	if !m.follow || m.view().top.line != 15 {
		t.Fatalf("F: follow %v top %d", m.follow, m.view().top.line)
	}
	if _, rows := render(t, m); !strings.HasPrefix(rows[5], "Waiting for data") {
		t.Errorf("status %q", rows[5])
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprint(f, "line 21\nline 22\n")
	f.Close()
	m.onData() // follow tick
	if src.count() != 22 || m.view().top.line != 17 {
		t.Errorf("after growth: count %d top %d", src.count(), m.view().top.line)
	}
	typeKeys(m, "j") // ordinary keys are ignored while following
	if !m.follow {
		t.Error("j stopped follow")
	}
	press(m, tcell.KeyCtrlC)
	if m.follow || m.quit {
		t.Errorf("^C: follow %v quit %v", m.follow, m.quit)
	}
}

func TestResize(t *testing.T) {
	m := newTestModel(numbered(100), options{}, 40, 11)
	typeKeys(m, "G")
	m.resize(40, 21)
	if m.view().top.line != 80 {
		t.Errorf("after grow: top %d", m.view().top.line)
	}
	_, rows := render(t, m)
	if rows[19] != "line 100" {
		t.Errorf("last row %q", rows[19])
	}
}

func TestRepaintAndFitsOneScreen(t *testing.T) {
	m := newTestModel(numbered(5), options{}, 20, 6)
	typeKeys(m, "r")
	if !m.sync {
		t.Error("r did not request repaint")
	}
	if !fitsOneScreen(m) {
		t.Error("5 lines should fit in 5 rows")
	}
	m = newTestModel(numbered(6), options{}, 20, 6)
	if fitsOneScreen(m) {
		t.Error("6 lines should not fit in 5 rows")
	}
	m = newTestModel(strings.Repeat("x", 50)+"\n", options{}, 20, 3)
	if fitsOneScreen(m) {
		t.Error("wrapped line of 3 rows should not fit 2 rows")
	}
	var b strings.Builder
	m = newTestModel("a\tb\x01\n", options{}, 20, 6)
	writeScreen(m, &b)
	if b.String() != "a       b^A\n" {
		t.Errorf("writeScreen = %q", b.String())
	}
}
