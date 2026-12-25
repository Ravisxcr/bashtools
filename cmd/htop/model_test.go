package main

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"wintools/internal/proc"
)

var t0 = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func testSnap() *snapshot {
	mk := func(pid, ppid uint32, name, user string, cpu float64, rss uint64, ct time.Duration, startMin int) proc.Info {
		return proc.Info{PID: pid, PPID: ppid, Name: name, Path: `C:\bin\` + name, User: user, CPUPct: cpu,
			WorkingSet: rss, Private: rss * 2, CPUTime: ct, Threads: 3, Access: true,
			Start: t0.Add(time.Duration(startMin) * time.Minute)}
	}
	return &snapshot{
		procs: []proc.Info{
			{PID: 0, Name: "[System Process]", User: ""},
			mk(4, 0, "System", "SYSTEM", 0.5, 1<<20, time.Hour, 0),
			mk(100, 4, "smss.exe", "SYSTEM", 0, 2<<20, time.Second, 1),
			mk(200, 100, "explorer.exe", "alice", 5, 200<<20, 10*time.Minute, 2),
			mk(300, 200, "notepad.exe", "alice", 1, 20<<20, 2*time.Second, 3),
			mk(301, 200, "code.exe", "alice", 30, 900<<20, 20*time.Minute, 4),
			mk(400, 999, "orphan.exe", "bob", 2, 50<<20, time.Minute, 5),
			mk(500, 600, "reused.exe", "bob", 0.1, 10<<20, 0, 6), // parent 600 started later
			mk(600, 1, "newer.exe", "bob", 0.2, 10<<20, 0, 50),
		},
		cpu:   proc.CPUUsage{User: 20, System: 10, Idle: 70, Busy: 30},
		cores: []proc.CPUUsage{{User: 50, System: 25, Busy: 75}, {Busy: 0}, {User: 10, Busy: 10}, {Busy: 100, User: 100}},
		mem:   proc.MemStatus{Total: 16 << 30, Avail: 8 << 30},

		commitTotal: 32 << 30, commitUsed: 12 << 30,
		uptime: 50*time.Hour + 3*time.Minute,
		ncpu:   4,
	}
}

func newTestModel(w, h int) *model {
	m := newModel(w, h)
	m.self = 301 // pretend code.exe is htop itself
	m.setSnapshot(testSnap())
	return m
}

func press(m *model, k tcell.Key) { m.handleKey(tcell.NewEventKey(k, 0, tcell.ModNone)) }

func typeKeys(m *model, s string) {
	for _, r := range s {
		m.handleKey(tcell.NewEventKey(tcell.KeyRune, r, tcell.ModNone))
	}
}

func pids(m *model) []uint32 {
	out := make([]uint32, len(m.rows))
	for i := range m.rows {
		out[i] = m.rows[i].p.PID
	}
	return out
}

func eqPIDs(a []uint32, b ...uint32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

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
			if c := cells[y*w+x]; len(c.Runes) > 0 {
				b.WriteString(string(c.Runes))
			}
		}
		rows[y] = strings.TrimRight(b.String(), " ")
	}
	return s, rows
}

func TestSortKeys(t *testing.T) {
	m := newTestModel(100, 30)
	if got := pids(m); !eqPIDs(got, 301, 200, 400, 300, 4, 600, 500, 0, 100) {
		t.Errorf("default CPU%% order = %v", got)
	}
	typeKeys(m, "I")
	if got := pids(m); got[0] != 0 && got[len(got)-1] != 301 {
		t.Errorf("inverted = %v", got)
	}
	typeKeys(m, "M") // MEM%, descending, resets inversion
	if got := pids(m); got[0] != 301 || got[1] != 200 || m.invert {
		t.Errorf("MEM order = %v", got)
	}
	typeKeys(m, "T")
	if got := pids(m); got[0] != 4 || got[1] != 301 {
		t.Errorf("TIME order = %v", got)
	}
	typeKeys(m, "N")
	if got := pids(m); !eqPIDs(got, 0, 4, 100, 200, 300, 301, 400, 500, 600) {
		t.Errorf("PID order = %v", got)
	}
	typeKeys(m, ">")
	if m.sortCol != 1 || pids(m)[len(m.rows)-1] != 0 && m.rows[len(m.rows)-1].p.User != "SYSTEM" {
		t.Errorf("> : sortCol %d", m.sortCol)
	}
	typeKeys(m, "<<")
	if m.sortCol != len(columns)-1 {
		t.Errorf("<< : sortCol %d", m.sortCol)
	}
	// F6 menu.
	press(m, tcell.KeyF6)
	if m.mode != modeMenu || m.menu.kind != menuSort {
		t.Fatal("F6 did not open sort menu")
	}
	press(m, tcell.KeyHome)
	press(m, tcell.KeyEnter)
	if m.sortCol != colPID || m.mode != modeNormal {
		t.Errorf("sort menu chose %d", m.sortCol)
	}
	for _, c := range []struct {
		in   string
		want int
	}{{"PERCENT_CPU", colCPU}, {"mem%", colMEM}, {"TIME+", colTIME}, {"M_RESIDENT", 4}, {"comm", 8}, {"pid", 0}} {
		if got, ok := sortColumn(c.in); !ok || got != c.want {
			t.Errorf("sortColumn(%q) = %d, %v", c.in, got, ok)
		}
	}
	if _, ok := sortColumn("bogus"); ok {
		t.Error("bogus sort column accepted")
	}
}

func TestSelectionKeepsPID(t *testing.T) {
	m := newTestModel(100, 30)
	press(m, tcell.KeyDown)
	press(m, tcell.KeyDown)
	if m.pid != 400 {
		t.Fatalf("selected %d", m.pid)
	}
	snap := testSnap()
	for i := range snap.procs {
		if snap.procs[i].PID == 400 {
			snap.procs[i].CPUPct = 99 // moves to the top
		}
	}
	m.setSnapshot(snap)
	if m.sel != 0 || m.pid != 400 {
		t.Errorf("after refresh: sel %d pid %d", m.sel, m.pid)
	}
	// The selected process exits: the selection stays at the same index.
	snap = testSnap()
	snap.procs = append(snap.procs[:6], snap.procs[7:]...) // drop 400
	m.setSnapshot(snap)
	if m.sel != 0 || m.pid != 301 {
		t.Errorf("after exit: sel %d pid %d", m.sel, m.pid)
	}
}

func TestNavigationAndScroll(t *testing.T) {
	m := newTestModel(100, 13) // header 2+3+1=6, titles 1, footer 1 -> 5 rows
	if m.listRows() != 5 {
		t.Fatalf("listRows = %d", m.listRows())
	}
	press(m, tcell.KeyEnd)
	if m.sel != 8 || m.top != 4 {
		t.Errorf("End: sel %d top %d", m.sel, m.top)
	}
	press(m, tcell.KeyHome)
	if m.sel != 0 || m.top != 0 {
		t.Errorf("Home: sel %d top %d", m.sel, m.top)
	}
	press(m, tcell.KeyPgDn)
	if m.sel != 5 || m.top != 1 {
		t.Errorf("PgDn: sel %d top %d", m.sel, m.top)
	}
	press(m, tcell.KeyPgUp)
	if m.sel != 0 || m.top != 0 {
		t.Errorf("PgUp: sel %d top %d", m.sel, m.top)
	}
	press(m, tcell.KeyUp)
	if m.sel != 0 {
		t.Errorf("Up at top: %d", m.sel)
	}
	m.handleMouse(tcell.NewEventMouse(0, 0, tcell.WheelDown, 0))
	if m.sel != 3 {
		t.Errorf("wheel: %d", m.sel)
	}
	// Click on the third visible process row.
	m.handleMouse(tcell.NewEventMouse(5, m.listTop()+3, tcell.Button1, 0))
	if m.sel != 2 {
		t.Errorf("click: sel %d", m.sel)
	}
	// Click on the PID title sorts by PID, again inverts.
	m.handleMouse(tcell.NewEventMouse(2, m.listTop(), tcell.Button1, 0))
	if m.sortCol != colPID || m.invert {
		t.Errorf("title click: col %d invert %v", m.sortCol, m.invert)
	}
	m.handleMouse(tcell.NewEventMouse(2, m.listTop(), tcell.Button1, 0))
	if !m.invert || pids(m)[0] != 600 {
		t.Errorf("second title click: invert %v %v", m.invert, pids(m))
	}
	if c := m.columnAt(200); c != len(columns)-1 {
		t.Errorf("columnAt(200) = %d", c)
	}
	if c := m.columnAt(8); c != 1 {
		t.Errorf("columnAt(8) = %d", c)
	}
}

func TestTree(t *testing.T) {
	m := newTestModel(100, 40)
	typeKeys(m, "N") // sort siblings by PID
	press(m, tcell.KeyF5)
	if !m.tree {
		t.Fatal("F5 did not enable tree")
	}
	if got := pids(m); !eqPIDs(got, 0, 4, 100, 200, 300, 301, 400, 500, 600) {
		t.Errorf("tree order = %v", got)
	}
	want := map[uint32]string{0: "", 4: "└─ ", 100: "   └─ ", 200: "      └─ ", 300: "         ├─ ", 301: "         └─ ", 400: "", 500: "", 600: ""}
	for _, r := range m.rows {
		if r.prefix != want[r.p.PID] {
			t.Errorf("PID %d prefix %q, want %q", r.p.PID, r.prefix, want[r.p.PID])
		}
	}
	_, rows := render(t, m)
	found := false
	for _, r := range rows {
		if strings.Contains(r, `├─ C:\bin\notepad.exe`) {
			found = true
		}
	}
	if !found {
		t.Errorf("tree branch not drawn: %q", rows)
	}
	typeKeys(m, "t")
	if m.tree {
		t.Error("t did not toggle")
	}
}

func TestTreeCycle(t *testing.T) {
	list := []proc.Info{{PID: 1, PPID: 2}, {PID: 2, PPID: 1}, {PID: 3, PPID: 3}}
	rows := buildTree(list)
	if len(rows) != 3 {
		t.Fatalf("rows = %d", len(rows))
	}
	if rows[0].p.PID != 3 || rows[1].p.PID != 1 || rows[2].p.PID != 2 || rows[2].prefix != "└─ " {
		t.Errorf("cycle tree = %+v", rows)
	}
}

func TestSearchAndFilter(t *testing.T) {
	m := newTestModel(100, 30)
	press(m, tcell.KeyF3)
	typeKeys(m, "NOTE")
	if m.pid != 300 {
		t.Errorf("search NOTE selected %d", m.pid)
	}
	press(m, tcell.KeyBackspace2)
	press(m, tcell.KeyBackspace2)
	press(m, tcell.KeyBackspace2)
	typeKeys(m, "exe") // "nexe": no match
	if m.msg != "No match" {
		t.Errorf("msg %q", m.msg)
	}
	press(m, tcell.KeyCtrlU)
	typeKeys(m, ".exe")
	first := m.pid
	press(m, tcell.KeyF3)
	if m.pid == first {
		t.Error("F3 did not move to the next match")
	}
	press(m, tcell.KeyEnter)
	if m.mode != modeNormal || len(m.rows) != 9 {
		t.Errorf("search mode %v, rows %d", m.mode, len(m.rows))
	}

	typeKeys(m, "\\")
	typeKeys(m, "e.exe")
	if got := pids(m); !eqPIDs(got, 301) { // only code.exe contains "e.exe"
		t.Errorf("filter rows = %v", got)
	}
	press(m, tcell.KeyEnter)
	_, rows := render(t, m)
	if !strings.Contains(rows[len(rows)-1], "filter: e.exe") {
		t.Errorf("footer = %q", rows[len(rows)-1])
	}
	press(m, tcell.KeyF4)
	press(m, tcell.KeyEscape)
	if m.filter != "" || len(m.rows) != 9 {
		t.Errorf("Esc did not clear filter: %q %d", m.filter, len(m.rows))
	}
}

func TestUserAndPIDFilters(t *testing.T) {
	m := newTestModel(100, 30)
	m.users = "BOB"
	m.rebuild()
	if len(m.rows) != 3 {
		t.Errorf("-u bob rows = %v", pids(m))
	}
	m.users = `DOMAIN\al*`
	m.rebuild()
	if len(m.rows) != 3 || m.rows[0].p.User != "alice" {
		t.Errorf("-u al* rows = %v", pids(m))
	}
	m.users = ""
	m.pids = map[uint32]bool{4: true, 500: true}
	m.rebuild()
	if got := pids(m); !eqPIDs(got, 4, 500) {
		t.Errorf("-p rows = %v", got)
	}
	m.pids = nil
	typeKeys(m, "u")
	if m.mode != modeMenu || m.menu.items[0] != "All users" || len(m.menu.items) != 4 {
		t.Fatalf("user menu = %+v", m.menu)
	}
	press(m, tcell.KeyDown) // alice
	press(m, tcell.KeyEnter)
	if m.users != "alice" || len(m.rows) != 3 {
		t.Errorf("menu user %q rows %d", m.users, len(m.rows))
	}
	typeKeys(m, "u")
	press(m, tcell.KeyHome)
	press(m, tcell.KeyEnter)
	if m.users != "" || len(m.rows) != 9 {
		t.Errorf("All users: %q %d", m.users, len(m.rows))
	}
	typeKeys(m, "K")
	if len(m.rows) != 8 {
		t.Errorf("K hides inaccessible: %d rows", len(m.rows))
	}
}

func TestKillTargets(t *testing.T) {
	rows := []row{{p: proc.Info{PID: 0}}, {p: proc.Info{PID: 4}}, {p: proc.Info{PID: 10}}, {p: proc.Info{PID: 20}}, {p: proc.Info{PID: 99}}}
	p, r := killTargets(rows, 2, nil, 99)
	if !eqPIDs(p, 10) || len(r) != 0 {
		t.Errorf("selected: %v %v", p, r)
	}
	p, r = killTargets(rows, 4, nil, 99)
	if len(p) != 0 || !eqPIDs(r, 99) {
		t.Errorf("self selected: %v %v", p, r)
	}
	p, r = killTargets(rows, 2, map[uint32]bool{20: true, 99: true, 0: true, 4: true, 12345: true}, 99)
	if !eqPIDs(p, 20) || !eqPIDs(r, 0, 4, 99) {
		t.Errorf("tagged: %v %v", p, r)
	}
	p, _ = killTargets(nil, 0, nil, 99)
	if len(p) != 0 {
		t.Errorf("empty: %v", p)
	}
}

type killCall struct {
	pid uint32
	sig int
}

func TestKillFlow(t *testing.T) {
	m := newTestModel(100, 30)
	var calls []killCall
	m.kill = func(pid uint32, sig int) error {
		calls = append(calls, killCall{pid, sig})
		return nil
	}
	// Selected row 0 is code.exe (301) = self: refused, nothing sent.
	press(m, tcell.KeyF9)
	press(m, tcell.KeyEnter)
	if len(calls) != 0 || m.msg != "Refusing to kill htop itself" || m.mode != modeNormal {
		t.Fatalf("self kill: calls %v msg %q", calls, m.msg)
	}
	// Select explorer (200), choose SIGKILL, decline.
	press(m, tcell.KeyDown)
	typeKeys(m, "k")
	press(m, tcell.KeyDown)
	press(m, tcell.KeyEnter)
	if m.mode != modeConfirm || m.confirm.sig.num != 9 || !strings.Contains(m.confirm.desc, "PID 200 (explorer.exe)") {
		t.Fatalf("confirm = %+v", m.confirm)
	}
	_, rows := render(t, m)
	if rows[len(rows)-1] != "Send SIGKILL to PID 200 (explorer.exe)? [y/N]" {
		t.Errorf("confirm footer %q", rows[len(rows)-1])
	}
	typeKeys(m, "n")
	if len(calls) != 0 || m.msg != "Kill cancelled" {
		t.Fatalf("declined: %v %q", calls, m.msg)
	}
	// Accept SIGTERM.
	typeKeys(m, "k")
	press(m, tcell.KeyEnter)
	typeKeys(m, "y")
	if len(calls) != 1 || calls[0] != (killCall{200, 15}) {
		t.Fatalf("calls %v", calls)
	}
	// Tag two processes plus self; kill sends only to the two.
	calls = nil
	press(m, tcell.KeyHome)
	typeKeys(m, "   ") // tag 301 (self), 200, 400
	if len(m.tagged) != 3 {
		t.Fatalf("tagged %v", m.tagged)
	}
	typeKeys(m, "k9")
	press(m, tcell.KeyEnter)
	if m.confirm == nil || !strings.Contains(m.confirm.desc, "2 processes (skipping 1 protected)") {
		t.Fatalf("confirm %+v", m.confirm)
	}
	typeKeys(m, "Y")
	if len(calls) != 2 || calls[0].sig != 9 || calls[0].pid == 301 || calls[1].pid == 301 {
		t.Errorf("tagged kill calls %v", calls)
	}
	if len(m.tagged) != 1 || !m.tagged[301] {
		t.Errorf("tags after kill %v", m.tagged)
	}
	// Errors are reported.
	m.kill = func(uint32, int) error { return errors.New("Operation not permitted") }
	typeKeys(m, "U")
	press(m, tcell.KeyEnd)
	typeKeys(m, "k")
	press(m, tcell.KeyEnter)
	typeKeys(m, "y")
	if !strings.Contains(m.msg, "Operation not permitted") {
		t.Errorf("error msg %q", m.msg)
	}
	// Esc closes the menu without killing.
	typeKeys(m, "k")
	press(m, tcell.KeyEscape)
	if m.mode != modeNormal {
		t.Error("Esc did not close kill menu")
	}
}

// TestKillChildProcess sends a real SIGKILL, but only to a child process
// this test started itself.
func TestKillChildProcess(t *testing.T) {
	cmd := exec.Command("ping", "-n", "30", "127.0.0.1")
	if err := cmd.Start(); err != nil {
		t.Skipf("cannot start child: %v", err)
	}
	defer cmd.Process.Kill()
	child := uint32(cmd.Process.Pid)
	m := newModel(100, 30)
	m.self = uint32(os.Getpid())
	m.kill = sendSignal
	m.setSnapshot(&snapshot{procs: []proc.Info{{PID: child, Name: "PING.EXE", Access: true}}})
	typeKeys(m, "k")
	press(m, tcell.KeyDown)
	press(m, tcell.KeyEnter)
	typeKeys(m, "y")
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("child not killed; msg %q", m.msg)
	}
	if !strings.Contains(m.msg, "SIGKILL sent") {
		t.Errorf("msg %q", m.msg)
	}
}

func TestRenderHeaderAndTable(t *testing.T) {
	m := newTestModel(100, 20)
	s, rows := render(t, m)
	// Per-core bars in two columns.
	if !strings.HasPrefix(rows[0], "  0[") || !strings.Contains(rows[0], "75.0%]") || !strings.Contains(rows[0], "  2[") {
		t.Errorf("row 0 = %q", rows[0])
	}
	if !strings.Contains(rows[1], "  1[") || !strings.Contains(rows[1], "  3[") || !strings.Contains(rows[1], "100.0%]") {
		t.Errorf("row 1 = %q", rows[1])
	}
	if !strings.HasPrefix(rows[2], "Mem[") || !strings.Contains(rows[2], "8.00G/16.00G]") || !strings.Contains(rows[2], "Tasks: 9,") {
		t.Errorf("mem row = %q", rows[2])
	}
	if !strings.HasPrefix(rows[3], "Cmt[") || !strings.Contains(rows[3], "12.00G/32.00G]") || !strings.Contains(rows[3], "Load average: N/A") {
		t.Errorf("cmt row = %q", rows[3])
	}
	if !strings.Contains(rows[4], "Uptime: 2 days, 2:03") {
		t.Errorf("uptime row = %q", rows[4])
	}
	title := rows[m.listTop()]
	if !strings.HasPrefix(title, "    PID USER        THR   VIRT    RES  CPU%  MEM%     TIME+ Command") {
		t.Errorf("title = %q", title)
	}
	first := rows[m.listTop()+1]
	if !strings.HasPrefix(first, "    301 alice         3  1800M   900M  30.0   5.5  20:00.00 C:\\bin\\code.exe") {
		t.Errorf("first row = %q", first)
	}
	// Selection is highlighted across the line; colour mode.
	if _, bg, _ := cellAt(s, 90, m.listTop()+1).Style.Decompose(); bg != tcell.ColorTeal {
		t.Errorf("selection bg = %v", bg)
	}
	// The bar's user part is green: core 0 at 75% user 50%.
	if fg, _, _ := cellAt(s, 4, 0).Style.Decompose(); fg != tcell.ColorGreen {
		t.Errorf("bar fg = %v", fg)
	}
	if !strings.HasPrefix(rows[len(rows)-1], "F1Help  F3SearchF4FilterF5Tree  F6SortByF9Kill  F10Quit") {
		t.Errorf("footer = %q", rows[len(rows)-1])
	}
	// Inaccessible process shows blanks, [name] command.
	for _, r := range rows {
		if strings.HasPrefix(r, "      0 ") && !strings.HasSuffix(r, "[System Process]") {
			t.Errorf("pid 0 row = %q", r)
		}
	}
	// p toggles path display.
	typeKeys(m, "p")
	_, rows = render(t, m)
	if !strings.HasSuffix(rows[m.listTop()+1], " code.exe") || strings.Contains(rows[m.listTop()+1], `C:\`) {
		t.Errorf("name-only row = %q", rows[m.listTop()+1])
	}
}

func cellAt(s tcell.SimulationScreen, x, y int) tcell.SimCell {
	cells, w, _ := s.GetContents()
	return cells[y*w+x]
}

func TestRenderNoColorAggregate(t *testing.T) {
	m := newTestModel(80, 20)
	m.color = false
	snap := testSnap()
	snap.cores = nil // per-core data unavailable: one aggregate bar
	m.setSnapshot(snap)
	s, rows := render(t, m)
	if !strings.HasPrefix(rows[0], "CPU[") || !strings.Contains(rows[0], "30.0%]") || !strings.HasPrefix(rows[1], "Mem[") {
		t.Errorf("aggregate header = %q", rows[:3])
	}
	if m.listTop() != 5 {
		t.Errorf("listTop = %d", m.listTop())
	}
	_, _, a := cellAt(s, 70, m.listTop()+1).Style.Decompose()
	if fg, bg, _ := cellAt(s, 70, m.listTop()+1).Style.Decompose(); fg != tcell.ColorDefault || bg != tcell.ColorDefault || a&tcell.AttrReverse == 0 {
		t.Errorf("monochrome selection style fg %v bg %v attr %v", fg, bg, a)
	}
}

func TestModesRender(t *testing.T) {
	m := newTestModel(100, 30)
	typeKeys(m, "h")
	_, rows := render(t, m)
	if !strings.HasPrefix(rows[0], "htop (wintools)") {
		t.Errorf("help = %q", rows[0])
	}
	typeKeys(m, "x")
	if m.mode != modeNormal || m.quit {
		t.Error("any key should leave help")
	}
	typeKeys(m, "/no")
	s, rows := render(t, m)
	if !strings.Contains(rows[29], "Search: no") {
		t.Errorf("search footer %q", rows[29])
	}
	if _, _, vis := s.GetCursor(); !vis {
		t.Error("cursor hidden in search")
	}
	press(m, tcell.KeyEscape)
	typeKeys(m, "k")
	_, rows = render(t, m)
	if !strings.HasPrefix(rows[m.listTop()], "Send signal:") || !strings.Contains(rows[m.listTop()+1], "15 SIGTERM") ||
		!strings.Contains(rows[m.listTop()+2], "9 SIGKILL") {
		t.Errorf("kill menu = %q", rows[m.listTop():m.listTop()+3])
	}
	press(m, tcell.KeyEscape)
	typeKeys(m, "H")
	if !strings.Contains(m.msg, "Windows") {
		t.Errorf("H msg %q", m.msg)
	}
	press(m, tcell.KeyF7)
	if m.msg != "Not supported on Windows" {
		t.Errorf("F7 msg %q", m.msg)
	}
}

func TestQuitAndResize(t *testing.T) {
	for _, k := range []tcell.Key{tcell.KeyF10, tcell.KeyCtrlC} {
		m := newTestModel(100, 30)
		press(m, k)
		if !m.quit {
			t.Errorf("%v did not quit", k)
		}
	}
	m := newTestModel(100, 30)
	typeKeys(m, "q")
	if !m.quit {
		t.Error("q did not quit")
	}
	m = newTestModel(100, 30)
	press(m, tcell.KeyEnd)
	m.resize(100, 12)
	if m.sel != 8 || m.top != 8-m.listRows()+1 {
		t.Errorf("after shrink sel %d top %d rows %d", m.sel, m.top, m.listRows())
	}
	press(m, tcell.KeyCtrlL)
	if !m.sync {
		t.Error("^L")
	}
}

// TestSampler takes two real samples (read-only) to check the plumbing.
func TestSampler(t *testing.T) {
	s := newSampler()
	if _, err := s.sample(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	snap, err := s.sample()
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.procs) < 2 || snap.mem.Total == 0 || snap.uptime <= 0 || snap.ncpu < 1 {
		t.Errorf("snapshot: %d procs, mem %d, uptime %v", len(snap.procs), snap.mem.Total, snap.uptime)
	}
	if snap.commitTotal == 0 || snap.commitUsed > snap.commitTotal {
		t.Errorf("commit %d/%d", snap.commitUsed, snap.commitTotal)
	}
	if snap.cores != nil && len(snap.cores) != min(snap.ncpu, 64) {
		t.Errorf("cores %d, ncpu %d", len(snap.cores), snap.ncpu)
	}
	self := false
	for _, p := range snap.procs {
		if int(p.PID) == os.Getpid() {
			self = true
		}
	}
	if !self {
		t.Error("own process not listed")
	}
}
