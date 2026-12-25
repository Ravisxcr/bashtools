package main

import (
	"strings"
	"testing"
	"time"

	"wintools/internal/proc"
)

func TestFormatRow(t *testing.T) {
	p := proc.Info{PID: 1234, User: "Alice", Name: "go.exe", Threads: 8, Access: true,
		CPUPct: 12.34, CPUTime: 75*time.Second + 500*time.Millisecond, WorkingSet: 100 << 20}
	got := formatRow(&p, 1<<30)
	want := "   1234 Alice          12.3   9.8    100M    8    1:15.50 go.exe"
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	blank := formatRow(&proc.Info{PID: 4, Name: "x", Threads: 1}, 1<<30)
	if strings.Contains(blank, "0.0") {
		t.Errorf("inaccessible process should be blank: %q", blank)
	}
}

func TestFrameAndTruncate(t *testing.T) {
	v := &view{now: time.Date(2026, 1, 2, 3, 4, 5, 0, time.Local), uptime: 90 * time.Minute, nproc: 2, nthreads: 5,
		ncpu: 4, mem: proc.MemStatus{Total: 8 << 30, Avail: 2 << 30},
		procs: []proc.Info{{PID: 1, Name: "a"}, {PID: 2, Name: "b"}, {PID: 3, Name: "c"}}}
	all := frame(v, -1)
	if len(all) != 5+3 {
		t.Fatalf("lines=%d", len(all))
	}
	if !strings.HasPrefix(all[0], "top - 03:04:05 up 1:30,  2 processes, 5 threads") {
		t.Errorf("header: %q", all[0])
	}
	if !strings.Contains(all[2], "6144M used / 8192M total (75.0%)") {
		t.Errorf("mem: %q", all[2])
	}
	if got := frame(v, 1); len(got) != 6 {
		t.Errorf("limited lines=%d", len(got))
	}
	if trunc("héllo", 3) != "hél" || trunc("ab", 5) != "ab" {
		t.Error("trunc")
	}
}

func TestParseSortOpt(t *testing.T) {
	k, err := parseSortOpt("%CPU")
	if err != nil || k[0] != (proc.SortKey{Field: "pcpu", Desc: true}) {
		t.Errorf("%v %v", k, err)
	}
	k, _ = parseSortOpt("-mem")
	if k[0].Desc {
		t.Error("reverse of mem should be ascending")
	}
	k, _ = parseSortOpt("name")
	if k[0].Desc {
		t.Error("name ascending by default")
	}
	if _, err := parseSortOpt("zzz"); err == nil {
		t.Error("expected error")
	}
}
