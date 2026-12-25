package main

import (
	"fmt"

	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
)

var (
	statusStyle = tcell.StyleDefault.Reverse(true)
	numberStyle = tcell.StyleDefault.Dim(true)
)

// drawText writes s at (x, y), clipped to maxw columns; returns the end x.
func drawText(s tcell.Screen, x, y, maxw int, text string, st tcell.Style) int {
	end := x + maxw
	for _, r := range text {
		w := runewidth.RuneWidth(r)
		if w == 0 {
			w = 1
		}
		if x+w > end {
			break
		}
		s.SetContent(x, y, r, nil, st)
		x += w
	}
	return x
}

// draw renders the model onto s (it does not call Show).
func (m *model) draw(s tcell.Screen) {
	s.Clear()
	v := m.view()
	rows := m.pageRows()
	cnt := v.count()
	nw := m.numWidth()
	y, p := 0, v.top
	for y < rows && p.line < cnt {
		rs := m.rows(v, p.line)
		for sub := p.sub; sub < len(rs) && y < rows; sub++ {
			x := 0
			if m.opt.number {
				label := fmt.Sprintf("%*s ", nw, "")
				if sub == 0 {
					label = fmt.Sprintf("%*d ", nw, v.real(p.line)+1)
				}
				x = drawText(s, 0, y, m.w, label, numberStyle)
			}
			for _, c := range rs[sub] {
				if x+c.w > m.w {
					break
				}
				s.SetContent(x, y, c.r, c.comb, c.style)
				x += c.w
			}
			y++
		}
		p = pos{p.line + 1, 0}
	}
	if v.src.isEOF() {
		for ; y < rows; y++ {
			s.SetContent(0, y, '~', nil, tcell.StyleDefault)
		}
	}
	m.drawStatus(s)
}

func (m *model) drawStatus(s tcell.Screen) {
	y := m.h - 1
	if y < 0 {
		return
	}
	if p := m.prompt; p != nil {
		x := drawText(s, 0, y, m.w, p.label, tcell.StyleDefault)
		x = drawText(s, x, y, m.w-x, string(p.text), tcell.StyleDefault)
		s.ShowCursor(x, y)
		return
	}
	s.HideCursor()
	var text string
	st := statusStyle
	switch {
	case m.follow:
		text = "Waiting for data... (interrupt to abort)"
	case m.digits != "":
		text, st = ":"+m.digits, tcell.StyleDefault
	case m.pending != 0:
		text, st = string(m.pending), tcell.StyleDefault
	case m.msg != "":
		text = m.msg
	default:
		text = m.statusText(false)
	}
	drawText(s, 0, y, m.w, text, st)
}
