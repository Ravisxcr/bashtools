package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"

	"wintools/internal/proc"
)

type styles struct {
	normal, label, barUser, barSys, barMem, barText  tcell.Style
	title, titleSorted, sel, tagged, footKey, footLb tcell.Style
	menu, menuSel, warn                              tcell.Style
}

func (m *model) styles() styles {
	d := tcell.StyleDefault
	if !m.color {
		return styles{
			normal: d, label: d.Bold(true), barUser: d, barSys: d, barMem: d, barText: d,
			title: d.Reverse(true), titleSorted: d.Reverse(true).Bold(true).Underline(true),
			sel: d.Reverse(true), tagged: d.Bold(true), footKey: d, footLb: d.Reverse(true),
			menu: d.Reverse(true), menuSel: d.Bold(true), warn: d.Bold(true),
		}
	}
	return styles{
		normal:      d,
		label:       d.Foreground(tcell.ColorTeal).Bold(true),
		barUser:     d.Foreground(tcell.ColorGreen),
		barSys:      d.Foreground(tcell.ColorRed),
		barMem:      d.Foreground(tcell.ColorGreen),
		barText:     d.Foreground(tcell.ColorGray),
		title:       d.Foreground(tcell.ColorBlack).Background(tcell.ColorGreen),
		titleSorted: d.Foreground(tcell.ColorBlack).Background(tcell.ColorTeal),
		sel:         d.Foreground(tcell.ColorBlack).Background(tcell.ColorTeal),
		tagged:      d.Foreground(tcell.ColorYellow).Bold(true),
		footKey:     d.Foreground(tcell.ColorWhite).Background(tcell.ColorBlack),
		footLb:      d.Foreground(tcell.ColorBlack).Background(tcell.ColorTeal),
		menu:        d.Foreground(tcell.ColorBlack).Background(tcell.ColorTeal),
		menuSel:     d.Foreground(tcell.ColorBlack).Background(tcell.ColorWhite),
		warn:        d.Foreground(tcell.ColorRed).Bold(true),
	}
}

// put writes text at (x, y) clipped at column maxX; returns the end x.
func put(s tcell.Screen, x, y, maxX int, text string, st tcell.Style) int {
	for _, r := range text {
		w := runewidth.RuneWidth(r)
		if w == 0 {
			w = 1
		}
		if x+w > maxX {
			break
		}
		s.SetContent(x, y, r, nil, st)
		x += w
	}
	return x
}

func fill(s tcell.Screen, x, y, maxX int, st tcell.Style) {
	for ; x < maxX; x++ {
		s.SetContent(x, y, ' ', nil, st)
	}
}

// bar draws "LBL[|||||      text]" in width columns. parts are fractions
// (0..1) with their styles.
func bar(s tcell.Screen, x, y, width int, lbl string, parts []float64, pst []tcell.Style, text string, st styles) {
	end := x + width
	x = put(s, x, y, end, lbl, st.label)
	x = put(s, x, y, end, "[", st.normal)
	inner := end - x - 1
	if inner < 1 {
		return
	}
	cells := make([]tcell.Style, inner)
	chars := make([]rune, inner)
	for i := range chars {
		chars[i], cells[i] = ' ', st.normal
	}
	pos := 0
	acc := 0.0
	for k, f := range parts {
		if f < 0 {
			f = 0
		}
		acc += f
		if acc > 1 {
			acc = 1
		}
		upto := int(acc*float64(inner) + 0.5)
		for ; pos < upto && pos < inner; pos++ {
			chars[pos], cells[pos] = '|', pst[k]
		}
	}
	if tl := runewidth.StringWidth(text); tl <= inner {
		i := inner - tl
		for _, r := range text {
			chars[i] = r
			if i >= pos {
				cells[i] = st.barText
			}
			i++
		}
	}
	for i := 0; i < inner; i++ {
		s.SetContent(x+i, y, chars[i], nil, cells[i])
	}
	put(s, x+inner, y, end+1, "]", st.normal)
}

func sizeG(b uint64) string {
	if b >= 1<<30 {
		return fmt.Sprintf("%.2fG", float64(b)/(1<<30))
	}
	return fmt.Sprintf("%dM", b>>20)
}

func (m *model) drawHeader(s tcell.Screen, st styles) {
	sn := m.snap
	half := m.w / 2
	lw := half - 1
	if lw < 10 {
		lw = m.w
	}
	y := 0
	if n := len(sn.cores); n > 0 && n <= 64 {
		rows := m.cpuRows()
		for i, c := range sn.cores {
			x, yy, w := 0, i, lw
			if i >= rows {
				x, yy, w = half+1, i-rows, m.w-half-1
			}
			lbl := fmt.Sprintf("%3d", i)
			bar(s, x, yy, w, lbl, []float64{c.User / 100, c.System / 100},
				[]tcell.Style{st.barUser, st.barSys}, fmt.Sprintf("%.1f%%", c.Busy), st)
		}
		y = rows
	} else {
		c := sn.cpu
		bar(s, 0, 0, lw, "CPU", []float64{c.User / 100, c.System / 100},
			[]tcell.Style{st.barUser, st.barSys}, fmt.Sprintf("%.1f%%", c.Busy), st)
		y = 1
	}
	memFrac, cmtFrac := 0.0, 0.0
	if sn.mem.Total > 0 {
		memFrac = float64(sn.mem.Used()) / float64(sn.mem.Total)
	}
	if sn.commitTotal > 0 {
		cmtFrac = float64(sn.commitUsed) / float64(sn.commitTotal)
	}
	bar(s, 0, y, lw, "Mem", []float64{memFrac}, []tcell.Style{st.barMem},
		sizeG(sn.mem.Used())+"/"+sizeG(sn.mem.Total), st)
	bar(s, 0, y+1, lw, "Cmt", []float64{cmtFrac}, []tcell.Style{st.barSys},
		sizeG(sn.commitUsed)+"/"+sizeG(sn.commitTotal), st)

	threads := 0
	for i := range sn.procs {
		threads += int(sn.procs[i].Threads)
	}
	rx := half + 1
	if lw == m.w {
		return
	}
	x := put(s, rx, y, m.w, "Tasks: ", st.label)
	put(s, x, y, m.w, fmt.Sprintf("%d, %d thr; %d shown", len(sn.procs), threads, len(m.rows)), st.normal)
	x = put(s, rx, y+1, m.w, "Load average: ", st.label)
	put(s, x, y+1, m.w, "N/A", st.normal)
	x = put(s, rx, y+2, m.w, "Uptime: ", st.label)
	put(s, x, y+2, m.w, proc.FormatUptime(sn.uptime), st.normal)
}

// cellText formats column c of process p.
func (m *model) cellText(c int, r *row) string {
	p := &r.p
	switch c {
	case 0:
		return strconv.Itoa(int(p.PID))
	case 1:
		return p.User
	case 2:
		return strconv.Itoa(int(p.Threads))
	case 8:
		cmd := p.Name
		if m.showPath {
			cmd = p.Cmd()
		}
		return r.prefix + cmd
	}
	if !p.Access {
		return ""
	}
	switch c {
	case 3:
		return proc.FormatSize(p.Private)
	case 4:
		return proc.FormatSize(p.WorkingSet)
	case 5:
		return fmt.Sprintf("%.1f", p.CPUPct)
	case 6:
		if m.snap.mem.Total == 0 {
			return "0.0"
		}
		return fmt.Sprintf("%.1f", float64(p.WorkingSet)/float64(m.snap.mem.Total)*100)
	case 7:
		return proc.FormatTimePlus(p.CPUTime)
	}
	return ""
}

func pad(s string, w int, right bool) string {
	sw := runewidth.StringWidth(s)
	if sw > w {
		return runewidth.Truncate(s, w, "")
	}
	if right {
		return strings.Repeat(" ", w-sw) + s
	}
	return s + strings.Repeat(" ", w-sw)
}

// formatRow lays out a table line (titles when r is nil).
func (m *model) formatRow(r *row) string {
	var b strings.Builder
	for i, c := range columns {
		t := c.title
		if r != nil {
			t = m.cellText(i, r)
		}
		if c.width == 0 {
			b.WriteString(t)
			break
		}
		b.WriteString(pad(t, c.width, c.right))
		b.WriteByte(' ')
	}
	return b.String()
}

func (m *model) drawTable(s tcell.Screen, st styles) {
	y := m.listTop()
	fill(s, 0, y, m.w, st.title)
	x := 0
	for i, c := range columns {
		cst := st.title
		if i == m.sortCol {
			cst = st.titleSorted
		}
		t := c.title
		if c.width > 0 {
			t = pad(t, c.width, c.right)
		}
		x = put(s, x, y, m.w, t, cst)
		x = put(s, x, y, m.w, " ", st.title)
	}
	n := m.listRows()
	for k := 0; k < n && m.top+k < len(m.rows); k++ {
		i := m.top + k
		r := &m.rows[i]
		rst := st.normal
		if m.tagged[r.p.PID] {
			rst = st.tagged
		}
		if i == m.sel {
			rst = st.sel
			fill(s, 0, y+1+k, m.w, rst)
		}
		put(s, 0, y+1+k, m.w, m.formatRow(r), rst)
	}
}

func (m *model) drawFooter(s tcell.Screen, st styles) {
	y := m.h - 1
	fill(s, 0, y, m.w, st.normal)
	switch m.mode {
	case modeSearch, modeFilter:
		lbl, text := "Search: ", m.search
		if m.mode == modeFilter {
			lbl, text = "Filter: ", m.filter
		}
		x := put(s, 0, y, m.w, "F3", st.footKey)
		x = put(s, x, y, m.w, "Next  ", st.footLb)
		x = put(s, x, y, m.w, "Esc", st.footKey)
		x = put(s, x, y, m.w, "Cancel ", st.footLb)
		x = put(s, x, y, m.w, " "+lbl, st.label)
		x = put(s, x, y, m.w, text, st.normal)
		s.ShowCursor(x, y)
		if m.msg != "" {
			put(s, x+2, y, m.w, m.msg, st.warn)
		}
		return
	case modeConfirm:
		put(s, 0, y, m.w, fmt.Sprintf("Send %s to %s? [y/N]", m.confirm.sig.name, m.confirm.desc), st.warn)
		return
	}
	if m.msg != "" {
		put(s, 0, y, m.w, m.msg, st.warn)
		return
	}
	keys := []struct{ k, l string }{
		{"F1", "Help  "}, {"F3", "Search"}, {"F4", "Filter"}, {"F5", "Tree  "},
		{"F6", "SortBy"}, {"F9", "Kill  "}, {"F10", "Quit  "},
	}
	x := 0
	for _, k := range keys {
		x = put(s, x, y, m.w, k.k, st.footKey)
		x = put(s, x, y, m.w, k.l, st.footLb)
	}
	var extra []string
	if m.filter != "" {
		extra = append(extra, "filter: "+m.filter)
	}
	if m.users != "" {
		extra = append(extra, "user: "+m.users)
	}
	if len(m.tagged) > 0 {
		extra = append(extra, fmt.Sprintf("%d tagged", len(m.tagged)))
	}
	if len(extra) > 0 {
		put(s, x+1, y, m.w, "["+strings.Join(extra, ", ")+"]", st.label)
	}
}

func (m *model) drawMenu(s tcell.Screen, st styles) {
	mu := m.menu
	w := runewidth.StringWidth(mu.title)
	for _, it := range mu.items {
		if l := runewidth.StringWidth(it); l > w {
			w = l
		}
	}
	w += 2
	if w > m.w {
		w = m.w
	}
	top := m.listTop()
	maxItems := m.h - top - 2
	first := 0
	if mu.sel >= maxItems && maxItems > 0 {
		first = mu.sel - maxItems + 1
	}
	fill(s, 0, top, w, st.title)
	put(s, 0, top, w, mu.title, st.title)
	for k := 0; first+k < len(mu.items) && k < maxItems; k++ {
		i := first + k
		ist := st.menu
		if i == mu.sel {
			ist = st.menuSel
		}
		fill(s, 0, top+1+k, w, ist)
		put(s, 1, top+1+k, w, mu.items[i], ist)
	}
}

func (m *model) drawHelp(s tcell.Screen, st styles) {
	for y, line := range strings.Split(helpText, "\n") {
		if y >= m.h {
			break
		}
		put(s, 0, y, m.w, line, st.normal)
	}
}

// draw renders the model onto s (without Show).
func (m *model) draw(s tcell.Screen) {
	s.Clear()
	s.HideCursor()
	st := m.styles()
	if m.mode == modeHelp {
		m.drawHelp(s, st)
		return
	}
	m.drawHeader(s, st)
	m.drawTable(s, st)
	if m.mode == modeMenu {
		m.drawMenu(s, st)
	}
	m.drawFooter(s, st)
}
