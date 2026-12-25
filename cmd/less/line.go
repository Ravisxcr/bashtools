package main

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
)

// glyph is one character of a parsed line.
type glyph struct {
	r     rune
	bad   bool // r is an invalid byte value, shown as <XX>
	style tcell.Style
	off   int // byte offset of the character in the plain text
}

// parseLine turns a raw line into glyphs plus the plain text used for
// searching. With ansi set, SGR colour sequences become styles and other
// escape sequences are dropped; otherwise ESC is an ordinary control
// character (shown as ^[). Backspace overstriking (man pages) gives bold and
// underline either way.
func parseLine(raw string, ansi bool) ([]glyph, string) {
	gs := make([]glyph, 0, len(raw))
	var plain strings.Builder
	plain.Grow(len(raw))
	style := tcell.StyleDefault
	for i := 0; i < len(raw); {
		if ansi && raw[i] == 0x1b {
			n, st, ok := parseEscape(raw[i:], style)
			if ok {
				style = st
			}
			i += n
			continue
		}
		r, size := utf8.DecodeRuneInString(raw[i:])
		bad := r == utf8.RuneError && size == 1
		if bad {
			r = rune(raw[i])
		}
		// Overstrike: X\bX is bold, _\bX underlined.
		if j := i + size; !bad && j+1 < len(raw) && raw[j] == '\b' && r != '\b' {
			r2, size2 := utf8.DecodeRuneInString(raw[j+1:])
			if r2 != utf8.RuneError && r2 >= ' ' {
				st := style
				out := r2
				switch {
				case r2 == r:
					st = st.Bold(true)
				case r == '_':
					st = st.Underline(true)
				case r2 == '_':
					st, out = st.Underline(true), r
				}
				gs = append(gs, glyph{r: out, style: st, off: plain.Len()})
				plain.WriteRune(out)
				i = j + 1 + size2
				continue
			}
		}
		gs = append(gs, glyph{r: r, bad: bad, style: style, off: plain.Len()})
		plain.WriteString(raw[i : i+size])
		i += size
	}
	return gs, plain.String()
}

// parseEscape consumes one escape sequence at the start of s (s[0] is ESC).
// It returns its length and, for SGR sequences, the updated style.
func parseEscape(s string, style tcell.Style) (int, tcell.Style, bool) {
	if len(s) < 2 {
		return len(s), style, false
	}
	switch s[1] {
	case '[': // CSI params intermediates final
		j := 2
		for j < len(s) && s[j] >= 0x30 && s[j] <= 0x3f {
			j++
		}
		params := s[2:j]
		for j < len(s) && s[j] >= 0x20 && s[j] <= 0x2f {
			j++
		}
		if j >= len(s) {
			return len(s), style, false
		}
		if s[j] == 'm' {
			return j + 1, applySGR(style, params), true
		}
		return j + 1, style, false
	case ']', 'P', '_', '^': // OSC/DCS/APC/PM: up to BEL or ST
		for j := 2; j < len(s); j++ {
			if s[j] == 0x07 {
				return j + 1, style, false
			}
			if s[j] == 0x1b && j+1 < len(s) && s[j+1] == '\\' {
				return j + 2, style, false
			}
		}
		return len(s), style, false
	}
	return 2, style, false
}

// applySGR applies the parameters of an ESC[...m sequence.
func applySGR(st tcell.Style, params string) tcell.Style {
	if params == "" {
		return tcell.StyleDefault
	}
	f := strings.FieldsFunc(params, func(r rune) bool { return r == ';' || r == ':' })
	nums := make([]int, len(f))
	for i, p := range f {
		nums[i], _ = strconv.Atoi(p)
	}
	if len(nums) == 0 { // e.g. ";"
		return tcell.StyleDefault
	}
	for i := 0; i < len(nums); i++ {
		n := nums[i]
		switch {
		case n == 0:
			st = tcell.StyleDefault
		case n == 1:
			st = st.Bold(true)
		case n == 2:
			st = st.Dim(true)
		case n == 3:
			st = st.Italic(true)
		case n == 4:
			st = st.Underline(true)
		case n == 5 || n == 6:
			st = st.Blink(true)
		case n == 7:
			st = st.Reverse(true)
		case n == 9:
			st = st.StrikeThrough(true)
		case n == 22:
			st = st.Bold(false).Dim(false)
		case n == 23:
			st = st.Italic(false)
		case n == 24:
			st = st.Underline(false)
		case n == 25:
			st = st.Blink(false)
		case n == 27:
			st = st.Reverse(false)
		case n == 29:
			st = st.StrikeThrough(false)
		case n >= 30 && n <= 37:
			st = st.Foreground(tcell.PaletteColor(n - 30))
		case n == 39:
			st = st.Foreground(tcell.ColorDefault)
		case n >= 40 && n <= 47:
			st = st.Background(tcell.PaletteColor(n - 40))
		case n == 49:
			st = st.Background(tcell.ColorDefault)
		case n >= 90 && n <= 97:
			st = st.Foreground(tcell.PaletteColor(n - 90 + 8))
		case n >= 100 && n <= 107:
			st = st.Background(tcell.PaletteColor(n - 100 + 8))
		case n == 38 || n == 48:
			var c tcell.Color
			ok := false
			if i+2 < len(nums) && nums[i+1] == 5 {
				c, ok = tcell.PaletteColor(nums[i+2]&0xff), true
				i += 2
			} else if i+4 < len(nums) && nums[i+1] == 2 {
				c, ok = tcell.NewRGBColor(int32(nums[i+2]&0xff), int32(nums[i+3]&0xff), int32(nums[i+4]&0xff)), true
				i += 4
			}
			if ok {
				if n == 38 {
					st = st.Foreground(c)
				} else {
					st = st.Background(c)
				}
			}
		}
	}
	return st
}

// cell is one screen column (or two for wide characters).
type cell struct {
	r     rune
	comb  []rune
	w     int
	style tcell.Style
}

// expand converts glyphs to display cells: tabs to the next tab stop,
// control characters to ^X, invalid bytes to <XX>. Glyphs whose plain-text
// offset falls in one of the hl ranges ([start, end) pairs, ascending) are
// drawn in reverse video.
func expand(gs []glyph, tabs int, hl [][]int) []cell {
	if tabs <= 0 {
		tabs = 8
	}
	cs := make([]cell, 0, len(gs))
	col, h := 0, 0
	for _, g := range gs {
		st := g.style
		for h < len(hl) && hl[h][1] <= g.off {
			h++
		}
		if h < len(hl) && g.off >= hl[h][0] && g.off < hl[h][1] {
			st = st.Reverse(true)
		}
		put := func(r rune, w int) {
			cs = append(cs, cell{r: r, w: w, style: st})
			col += w
		}
		putStr := func(s string) {
			for _, r := range s {
				put(r, 1)
			}
		}
		switch {
		case g.bad:
			putStr(fmt.Sprintf("<%02X>", g.r))
		case g.r == '\t':
			for n := tabs - col%tabs; n > 0; n-- {
				put(' ', 1)
			}
		case g.r < 0x20 || g.r == 0x7f:
			putStr("^" + string(g.r^0x40))
		case g.r >= 0x80 && g.r < 0xa0:
			putStr(fmt.Sprintf("<U+%04X>", g.r))
		default:
			w := runewidth.RuneWidth(g.r)
			if w == 0 {
				if len(cs) > 0 {
					cs[len(cs)-1].comb = append(cs[len(cs)-1].comb, g.r)
				}
				continue
			}
			put(g.r, w)
		}
	}
	return cs
}

// wrapRows splits cells into screen rows at most width columns wide. There
// is always at least one (possibly empty) row.
func wrapRows(cs []cell, width int) [][]cell {
	if width < 1 {
		width = 1
	}
	var rows [][]cell
	start, col := 0, 0
	for i, c := range cs {
		if col+c.w > width && i > start {
			rows = append(rows, cs[start:i])
			start, col = i, 0
		}
		col += c.w
	}
	return append(rows, cs[start:])
}

// chopRow returns the cells visible between columns hscroll and
// hscroll+width. A wide character cut by the left edge becomes a space.
func chopRow(cs []cell, hscroll, width int) []cell {
	var out []cell
	col, used := 0, 0
	for _, c := range cs {
		end := col + c.w
		if end <= hscroll {
			col = end
			continue
		}
		if col < hscroll { // straddles the left edge
			for k := hscroll; k < end && used < width; k++ {
				out = append(out, cell{r: ' ', w: 1, style: c.style})
				used++
			}
			col = end
			continue
		}
		if used+c.w > width {
			break
		}
		out = append(out, c)
		used += c.w
		col = end
	}
	return out
}

// lineWidth is the display width of cells.
func lineWidth(cs []cell) int {
	w := 0
	for _, c := range cs {
		w += c.w
	}
	return w
}

// cellsString renders cells as text (for -F output and tests).
func cellsString(cs []cell) string {
	var b strings.Builder
	for _, c := range cs {
		b.WriteRune(c.r)
		for _, r := range c.comb {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// keepSGR removes every escape sequence except SGR (for -R output).
func keepSGR(raw string) string {
	if !strings.Contains(raw, "\x1b") {
		return raw
	}
	var b strings.Builder
	for i := 0; i < len(raw); {
		if raw[i] == 0x1b {
			n, _, ok := parseEscape(raw[i:], tcell.StyleDefault)
			if ok {
				b.WriteString(raw[i : i+n])
			}
			i += n
			continue
		}
		b.WriteByte(raw[i])
		i++
	}
	return b.String()
}
