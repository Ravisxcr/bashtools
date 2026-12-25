package main

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v2"

	"wintools/internal/proc"
)

// column is one field of the process table.
type column struct {
	title string
	width int  // 0: the rest of the line
	right bool // right-aligned
	field string
	desc  bool // natural sort direction is descending
}

var columns = []column{
	{"PID", 7, true, "pid", false},
	{"USER", 10, false, "user", false},
	{"THR", 4, true, "threads", true},
	{"VIRT", 6, true, "vsz", true},
	{"RES", 6, true, "rss", true},
	{"CPU%", 5, true, "pcpu", true},
	{"MEM%", 5, true, "rss", true},
	{"TIME+", 9, true, "cpu", true},
	{"Command", 0, false, "cmd", false},
}

const (
	colPID  = 0
	colCPU  = 5
	colMEM  = 6
	colTIME = 7
)

// sortColumn maps a -s argument (htop field names, column titles or ps
// aliases) to a column index.
func sortColumn(name string) (int, bool) {
	switch strings.ToUpper(name) {
	case "PID":
		return colPID, true
	case "USER":
		return 1, true
	case "NLWP", "THR", "THREADS":
		return 2, true
	case "M_VIRT", "M_SIZE", "VIRT", "VSZ":
		return 3, true
	case "M_RESIDENT", "RES", "RSS":
		return 4, true
	case "PERCENT_CPU", "CPU%", "CPU", "%CPU", "PCPU":
		return colCPU, true
	case "PERCENT_MEM", "MEM%", "MEM", "%MEM", "PMEM":
		return colMEM, true
	case "TIME", "TIME+", "CPUTIME":
		return colTIME, true
	case "COMM", "COMMAND", "CMD", "NAME":
		return 8, true
	}
	return 0, false
}

// row is one displayed process.
type row struct {
	p      proc.Info
	prefix string // tree branch drawing
}

type mode int

const (
	modeNormal mode = iota
	modeSearch
	modeFilter
	modeMenu
	modeConfirm
	modeHelp
)

type menuKind int

const (
	menuKill menuKind = iota
	menuSort
	menuUser
)

type menu struct {
	kind  menuKind
	title string
	items []string
	sel   int
}

type signal struct {
	num  int
	name string
	desc string
}

var signals = []signal{
	{15, "SIGTERM", "ask to close (WM_CLOSE to its windows)"},
	{9, "SIGKILL", "terminate at once (TerminateProcess)"},
}

type confirm struct {
	sig  signal
	pids []uint32
	desc string
}

// noPID marks "nothing selected yet" (PID 0 is a real process).
const noPID = ^uint32(0)

// model is the whole htop state; it does no I/O except through kill.
type model struct {
	snap *snapshot
	rows []row
	sel  int
	top  int
	pid  uint32 // PID of the selected row, kept across refreshes
	w, h int

	sortCol      int
	invert       bool
	tree         bool
	showPath     bool
	hideNoAccess bool
	color        bool

	users  string          // -u / u menu (wildcards)
	pids   map[uint32]bool // -p
	filter string
	search string
	tagged map[uint32]bool

	mode    mode
	menu    *menu
	confirm *confirm
	msg     string
	quit    bool
	sync    bool

	self uint32
	kill func(pid uint32, sig int) error
}

func newModel(w, h int) *model {
	return &model{w: w, h: h, sortCol: colCPU, showPath: true, color: true,
		tagged: map[uint32]bool{}, snap: &snapshot{}, pid: noPID}
}

func (m *model) sortKeys() []proc.SortKey {
	c := columns[m.sortCol]
	return []proc.SortKey{{Field: c.field, Desc: c.desc != m.invert}}
}

func (m *model) setSnapshot(s *snapshot) {
	m.snap = s
	m.rebuild()
}

func containsFold(s, sub string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(sub))
}

// visible reports whether p passes the -u, -p, filter and K settings.
func (m *model) visible(p *proc.Info) bool {
	if len(m.pids) > 0 && !m.pids[p.PID] {
		return false
	}
	if m.users != "" {
		ok := false
		for _, u := range proc.SplitList(m.users) {
			if i := strings.LastIndexByte(u, '\\'); i >= 0 {
				u = u[i+1:]
			}
			if p.User != "" && proc.MatchWild(u, p.User) {
				ok = true
			}
		}
		if !ok {
			return false
		}
	}
	if m.hideNoAccess && !p.Access {
		return false
	}
	if m.filter != "" && !containsFold(p.Name, m.filter) && !containsFold(p.Path, m.filter) {
		return false
	}
	return true
}

// rebuild recomputes the rows from the snapshot and keeps the selection on
// the same PID when it is still listed.
func (m *model) rebuild() {
	var list []proc.Info
	for i := range m.snap.procs {
		if m.visible(&m.snap.procs[i]) {
			list = append(list, m.snap.procs[i])
		}
	}
	proc.Sort(list, m.sortKeys())
	if m.tree {
		m.rows = buildTree(list)
	} else {
		m.rows = make([]row, len(list))
		for i := range list {
			m.rows[i] = row{p: list[i]}
		}
	}
	idx := -1
	for i := range m.rows {
		if m.rows[i].p.PID == m.pid {
			idx = i
			break
		}
	}
	if idx < 0 {
		idx = m.sel
	}
	m.selectRow(idx)
}

// buildTree orders an already sorted list as a process tree. A process is a
// root when its parent is not listed, or when the "parent" started after it
// (the parent exited and its PID was reused). Cycles are broken.
func buildTree(list []proc.Info) []row {
	byPID := make(map[uint32]int, len(list))
	for i := range list {
		byPID[list[i].PID] = i
	}
	children := map[uint32][]int{}
	var roots []int
	for i := range list {
		p := &list[i]
		pi, ok := byPID[p.PPID]
		if ok && p.PPID != p.PID {
			par := &list[pi]
			if par.Start.IsZero() || p.Start.IsZero() || !par.Start.After(p.Start) {
				children[p.PPID] = append(children[p.PPID], i)
				continue
			}
		}
		roots = append(roots, i)
	}
	out := make([]row, 0, len(list))
	seen := make([]bool, len(list))
	var walk func(i int, prefix string, last, root bool)
	walk = func(i int, prefix string, last, root bool) {
		if seen[i] {
			return
		}
		seen[i] = true
		branch, next := "", ""
		if !root {
			if last {
				branch, next = prefix+"└─ ", prefix+"   "
			} else {
				branch, next = prefix+"├─ ", prefix+"│  "
			}
		}
		out = append(out, row{p: list[i], prefix: branch})
		var kids []int
		for _, k := range children[list[i].PID] {
			if !seen[k] {
				kids = append(kids, k)
			}
		}
		for n, k := range kids {
			walk(k, next, n == len(kids)-1, false)
		}
	}
	for _, r := range roots {
		walk(r, "", true, true)
	}
	for i := range list { // members of cycles
		walk(i, "", true, true)
	}
	return out
}

// ---- geometry ----

// cpuRows is the number of header rows used by CPU bars.
func (m *model) cpuRows() int {
	if n := len(m.snap.cores); n > 0 && n <= 64 {
		return (n + 1) / 2
	}
	return 1
}

func (m *model) headerHeight() int { return m.cpuRows() + 3 + 1 } // bars, mem/cmt/blank, spacer

// listTop is the screen row of the column titles.
func (m *model) listTop() int { return m.headerHeight() }

// listRows is the number of process rows that fit.
func (m *model) listRows() int {
	n := m.h - m.listTop() - 2 // column titles and footer
	if n < 1 {
		n = 1
	}
	return n
}

func (m *model) selectRow(i int) {
	if i >= len(m.rows) {
		i = len(m.rows) - 1
	}
	if i < 0 {
		i = 0
	}
	m.sel = i
	if len(m.rows) > 0 {
		m.pid = m.rows[i].p.PID
	}
	n := m.listRows()
	if m.sel < m.top {
		m.top = m.sel
	}
	if m.sel >= m.top+n {
		m.top = m.sel - n + 1
	}
	if max := len(m.rows) - n; m.top > max {
		m.top = max
	}
	if m.top < 0 {
		m.top = 0
	}
}

func (m *model) resize(w, h int) {
	m.w, m.h = w, h
	m.selectRow(m.sel)
}

// ---- searching ----

func (m *model) rowMatches(i int, s string) bool {
	p := &m.rows[i].p
	return containsFold(p.Name, s) || containsFold(p.Path, s)
}

// findNext selects the first row matching the search from start, wrapping.
func (m *model) findNext(start int) bool {
	n := len(m.rows)
	if m.search == "" || n == 0 {
		return false
	}
	for k := 0; k < n; k++ {
		i := (start + k) % n
		if m.rowMatches(i, m.search) {
			m.selectRow(i)
			return true
		}
	}
	return false
}

// ---- killing ----

// killTargets returns the PIDs a kill would affect: the tagged processes
// that are listed, else the selected one. It never includes self or the
// System Idle (0) and System (4) processes; those are returned in refused.
func killTargets(rows []row, sel int, tagged map[uint32]bool, self uint32) (pids, refused []uint32) {
	var cand []uint32
	for i := range rows {
		if tagged[rows[i].p.PID] {
			cand = append(cand, rows[i].p.PID)
		}
	}
	if len(cand) == 0 && sel >= 0 && sel < len(rows) {
		cand = []uint32{rows[sel].p.PID}
	}
	for _, p := range cand {
		if p == self || p == 0 || p == 4 {
			refused = append(refused, p)
		} else {
			pids = append(pids, p)
		}
	}
	return pids, refused
}

func (m *model) nameOf(pid uint32) string {
	for i := range m.rows {
		if m.rows[i].p.PID == pid {
			return m.rows[i].p.Name
		}
	}
	return "?"
}

func (m *model) openKill() {
	if len(m.rows) == 0 {
		return
	}
	items := make([]string, len(signals))
	for i, s := range signals {
		items[i] = fmt.Sprintf("%2d %-8s %s", s.num, s.name, s.desc)
	}
	m.menu = &menu{kind: menuKill, title: "Send signal:", items: items}
	m.mode = modeMenu
}

func (m *model) chooseSignal(sig signal) {
	pids, refused := killTargets(m.rows, m.sel, m.tagged, m.self)
	m.mode = modeNormal
	if len(pids) == 0 {
		if len(refused) > 0 && refused[0] == m.self {
			m.msg = "Refusing to kill htop itself"
		} else if len(refused) > 0 {
			m.msg = fmt.Sprintf("Refusing to kill PID %d", refused[0])
		}
		return
	}
	var desc string
	if len(pids) == 1 {
		desc = fmt.Sprintf("PID %d (%s)", pids[0], m.nameOf(pids[0]))
	} else {
		desc = fmt.Sprintf("%d processes", len(pids))
	}
	if len(refused) > 0 {
		desc += fmt.Sprintf(" (skipping %d protected)", len(refused))
	}
	m.confirm = &confirm{sig: sig, pids: pids, desc: desc}
	m.mode = modeConfirm
}

func (m *model) doKill() {
	c := m.confirm
	m.confirm, m.mode = nil, modeNormal
	if m.kill == nil {
		m.msg = "kill unavailable"
		return
	}
	var errs []string
	ok := 0
	for _, pid := range c.pids {
		if pid == m.self { // defence in depth
			continue
		}
		if err := m.kill(pid, c.sig.num); err != nil {
			errs = append(errs, fmt.Sprintf("%d: %v", pid, err))
		} else {
			ok++
			delete(m.tagged, pid)
		}
	}
	switch {
	case len(errs) > 0:
		m.msg = fmt.Sprintf("%s sent to %d of %d; %s", c.sig.name, ok, len(c.pids), errs[0])
	case ok == 1:
		m.msg = fmt.Sprintf("%s sent to %s", c.sig.name, c.desc)
	default:
		m.msg = fmt.Sprintf("%s sent to %d processes", c.sig.name, ok)
	}
}

// ---- menus ----

func (m *model) openSortMenu() {
	items := make([]string, len(columns))
	for i, c := range columns {
		items[i] = c.title
	}
	m.menu = &menu{kind: menuSort, title: "Sort by:", items: items, sel: m.sortCol}
	m.mode = modeMenu
}

func (m *model) openUserMenu() {
	set := map[string]bool{}
	for i := range m.snap.procs {
		if u := m.snap.procs[i].User; u != "" {
			set[u] = true
		}
	}
	users := make([]string, 0, len(set))
	for u := range set {
		users = append(users, u)
	}
	sort.Slice(users, func(i, j int) bool { return strings.ToLower(users[i]) < strings.ToLower(users[j]) })
	items := append([]string{"All users"}, users...)
	sel := 0
	for i, u := range items {
		if i > 0 && strings.EqualFold(u, m.users) {
			sel = i
		}
	}
	m.menu = &menu{kind: menuUser, title: "Show processes of:", items: items, sel: sel}
	m.mode = modeMenu
}

func (m *model) menuKey(key tcell.Key, r rune) {
	mu := m.menu
	switch key {
	case tcell.KeyUp:
		if mu.sel > 0 {
			mu.sel--
		}
	case tcell.KeyDown:
		if mu.sel+1 < len(mu.items) {
			mu.sel++
		}
	case tcell.KeyHome:
		mu.sel = 0
	case tcell.KeyEnd:
		mu.sel = len(mu.items) - 1
	case tcell.KeyEscape, tcell.KeyF10:
		m.menu, m.mode = nil, modeNormal
	case tcell.KeyEnter:
		m.menu, m.mode = nil, modeNormal
		switch mu.kind {
		case menuKill:
			m.chooseSignal(signals[mu.sel])
		case menuSort:
			m.setSort(mu.sel)
		case menuUser:
			if mu.sel == 0 {
				m.users = ""
			} else {
				m.users = mu.items[mu.sel]
			}
			m.rebuild()
		}
	case tcell.KeyRune:
		switch {
		case r == 'q':
			m.menu, m.mode = nil, modeNormal
		case mu.kind == menuKill && r >= '0' && r <= '9':
			// typing the number picks the signal directly: 9 or 1(5)
			for i, s := range signals {
				if strconv.Itoa(s.num)[0] == byte(r) {
					mu.sel = i
				}
			}
		}
	}
}

func (m *model) setSort(col int) {
	if col == m.sortCol {
		return
	}
	m.sortCol, m.invert = col, false
	m.rebuild()
}

// ---- keys ----

func (m *model) handleKey(ev *tcell.EventKey) {
	key, r := ev.Key(), ev.Rune()
	switch m.mode {
	case modeHelp:
		m.mode = modeNormal
		return
	case modeMenu:
		m.menuKey(key, r)
		return
	case modeConfirm:
		if key == tcell.KeyRune && (r == 'y' || r == 'Y') {
			m.doKill()
		} else {
			m.confirm, m.mode = nil, modeNormal
			m.msg = "Kill cancelled"
		}
		return
	case modeSearch, modeFilter:
		m.lineKey(key, r)
		return
	}
	m.msg = ""
	switch key {
	case tcell.KeyUp, tcell.KeyCtrlP:
		m.selectRow(m.sel - 1)
	case tcell.KeyDown, tcell.KeyCtrlN:
		m.selectRow(m.sel + 1)
	case tcell.KeyPgUp:
		m.selectRow(m.sel - m.listRows())
	case tcell.KeyPgDn:
		m.selectRow(m.sel + m.listRows())
	case tcell.KeyHome:
		m.selectRow(0)
	case tcell.KeyEnd:
		m.selectRow(len(m.rows) - 1)
	case tcell.KeyF1:
		m.mode = modeHelp
	case tcell.KeyF3:
		m.mode = modeSearch
	case tcell.KeyF4:
		m.mode = modeFilter
	case tcell.KeyF5:
		m.toggleTree()
	case tcell.KeyF6:
		m.openSortMenu()
	case tcell.KeyF9:
		m.openKill()
	case tcell.KeyF10:
		m.quit = true
	case tcell.KeyF2, tcell.KeyF7, tcell.KeyF8:
		m.msg = "Not supported on Windows"
	case tcell.KeyCtrlL:
		m.sync = true
	case tcell.KeyCtrlC:
		m.quit = true
	case tcell.KeyRune:
		m.runeKey(r)
	}
}

func (m *model) toggleTree() {
	m.tree = !m.tree
	m.rebuild()
}

func (m *model) runeKey(r rune) {
	switch r {
	case 'q':
		m.quit = true
	case 'h', '?':
		m.mode = modeHelp
	case '/':
		m.mode = modeSearch
	case '\\':
		m.mode = modeFilter
	case 't':
		m.toggleTree()
	case 'k':
		m.openKill()
	case 'u':
		m.openUserMenu()
	case 'P':
		m.setSort(colCPU)
	case 'M':
		m.setSort(colMEM)
	case 'T':
		m.setSort(colTIME)
	case 'N':
		m.setSort(colPID)
	case 'I':
		m.invert = !m.invert
		m.rebuild()
	case '<', ',':
		m.setSort((m.sortCol + len(columns) - 1) % len(columns))
	case '>', '.':
		m.setSort((m.sortCol + 1) % len(columns))
	case ' ':
		if len(m.rows) > 0 {
			pid := m.rows[m.sel].p.PID
			if m.tagged[pid] {
				delete(m.tagged, pid)
			} else {
				m.tagged[pid] = true
			}
			m.selectRow(m.sel + 1)
		}
	case 'U':
		m.tagged = map[uint32]bool{}
	case 'p':
		m.showPath = !m.showPath
	case 'K':
		m.hideNoAccess = !m.hideNoAccess
		m.rebuild()
		if m.hideNoAccess {
			m.msg = "Hiding processes whose details are inaccessible"
		} else {
			m.msg = "Showing all processes"
		}
	case 'H':
		m.msg = "Threads are not listed separately on Windows"
	}
}

// lineKey edits the search or filter text.
func (m *model) lineKey(key tcell.Key, r rune) {
	text := &m.search
	if m.mode == modeFilter {
		text = &m.filter
	}
	changed := false
	switch key {
	case tcell.KeyEscape:
		if m.mode == modeFilter {
			m.filter = ""
			m.rebuild()
		}
		m.mode = modeNormal
		return
	case tcell.KeyEnter:
		m.mode = modeNormal
		return
	case tcell.KeyF3:
		if m.mode == modeSearch {
			if !m.findNext(m.sel + 1) {
				m.msg = "No match"
			}
		}
		return
	case tcell.KeyBackspace, tcell.KeyBackspace2:
		if rs := []rune(*text); len(rs) > 0 {
			*text = string(rs[:len(rs)-1])
			changed = true
		}
	case tcell.KeyCtrlU:
		*text, changed = "", true
	case tcell.KeyRune:
		*text += string(r)
		changed = true
	case tcell.KeyUp, tcell.KeyDown, tcell.KeyPgUp, tcell.KeyPgDn:
		m.mode = modeNormal
		m.handleKey(tcell.NewEventKey(key, 0, tcell.ModNone))
		return
	}
	if !changed {
		return
	}
	m.msg = ""
	if m.mode == modeFilter {
		m.rebuild()
	} else if m.search != "" && !m.findNext(m.sel) {
		m.msg = "No match"
	}
}

// ---- mouse ----

// columnAt returns the column index under screen column x.
func (m *model) columnAt(x int) int {
	pos := 0
	for i, c := range columns {
		if c.width == 0 || x < pos+c.width+1 {
			return i
		}
		pos += c.width + 1
	}
	return len(columns) - 1
}

func (m *model) handleMouse(ev *tcell.EventMouse) {
	if m.mode != modeNormal {
		return
	}
	x, y := ev.Position()
	b := ev.Buttons()
	switch {
	case b&tcell.WheelUp != 0:
		m.selectRow(m.sel - 3)
	case b&tcell.WheelDown != 0:
		m.selectRow(m.sel + 3)
	case b&tcell.Button1 != 0:
		if y == m.listTop() {
			col := m.columnAt(x)
			if col == m.sortCol {
				m.invert = !m.invert
				m.rebuild()
			} else {
				m.setSort(col)
			}
			return
		}
		if i := m.top + y - m.listTop() - 1; y > m.listTop() && i < len(m.rows) && i < m.top+m.listRows() {
			m.selectRow(i)
		}
	}
}

const helpText = `htop (wintools) - interactive process viewer

  Up/Down PgUp/PgDn Home/End   move the selection (mouse: click, wheel)
  F3 /     incremental search by name; F3 again for the next match
  F4 \     filter: show only processes whose name or path contains text
  F5 t     tree view (parent/child by PPID)
  F6       choose the sort column        < >   previous / next sort column
  P M T N  sort by CPU% / MEM% / TIME+ / PID        I   invert sort order
  click on a column title to sort by it (again to invert)
  u        show only one user's processes
  Space    tag/untag the selected process         U   untag all
  F9 k     kill the tagged processes (or the selected one): choose
           15 SIGTERM (WM_CLOSE: ask the program to close) or
           9 SIGKILL (TerminateProcess), then confirm with y.
           htop itself is never killed.
  p        show full paths / names only
  K        hide processes whose details are inaccessible
  Ctrl+L   redraw              F10 q   quit

CPU bars: green user, red kernel time. Mem is physical memory in use; Cmt
is the commit charge against the commit limit (RAM plus page files).
Windows has no load average. CPU% is a share of all CPUs.

Press any key to return.`
