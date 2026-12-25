package proc

import (
	"testing"
	"time"
)

func TestFormatCPUTime(t *testing.T) {
	cases := map[time.Duration]string{
		0:                "00:00:00",
		65 * time.Second: "00:01:05",
		3*time.Hour + 4*time.Minute + 5*time.Second: "03:04:05",
		123 * time.Hour: "123:00:00",
	}
	for d, want := range cases {
		if got := FormatCPUTime(d); got != want {
			t.Errorf("FormatCPUTime(%v)=%q want %q", d, got, want)
		}
	}
}

func TestFormatTimePlus(t *testing.T) {
	if got := FormatTimePlus(3*time.Minute + 7450*time.Millisecond); got != "3:07.45" {
		t.Errorf("got %q", got)
	}
	if got := FormatTimePlus(59999 * time.Millisecond); got != "0:59.99" {
		t.Errorf("got %q", got)
	}
}

func TestFormatSizeUptimeStart(t *testing.T) {
	if got := FormatSize(512 * 1024); got != "512K" {
		t.Errorf("got %q", got)
	}
	if got := FormatSize(300 << 20); got != "300M" {
		t.Errorf("got %q", got)
	}
	if got := FormatSize(16 << 30); got != "16.0G" {
		t.Errorf("got %q", got)
	}
	if got := FormatUptime(26*time.Hour + 5*time.Minute); got != "1 day, 2:05" {
		t.Errorf("got %q", got)
	}
	if got := FormatUptime(50*time.Hour + 5*time.Minute); got != "2 days, 2:05" {
		t.Errorf("got %q", got)
	}
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.Local)
	if got := FormatStart(now.Add(-time.Hour), now); got != "11:00" {
		t.Errorf("got %q", got)
	}
	if got := FormatStart(now.Add(-48*time.Hour), now); got != "Jun13" {
		t.Errorf("got %q", got)
	}
	if got := FormatStart(now.Add(-800*24*time.Hour), now); got != "2024" {
		t.Errorf("got %q", got)
	}
}

func TestCPUPercent(t *testing.T) {
	s := time.Second
	if got := CPUPercent(0, s, 2*s, 4, true); got != 50 {
		t.Errorf("irix got %v", got)
	}
	if got := CPUPercent(0, s, 2*s, 4, false); got != 12.5 {
		t.Errorf("solaris got %v", got)
	}
	if got := CPUPercent(2*s, s, s, 4, false); got != 0 {
		t.Errorf("negative delta got %v", got)
	}
	if got := CPUPercent(0, s, 0, 4, false); got != 0 {
		t.Errorf("zero elapsed got %v", got)
	}
}

func TestCPUUsageBetween(t *testing.T) {
	prev := CPUTimes{Idle: 100, Kernel: 200, User: 100}
	cur := CPUTimes{Idle: 150, Kernel: 300, User: 150}
	// dIdle=50 dKernel=100 dUser=50 total=150 sys=50
	u := CPUUsageBetween(prev, cur)
	if int(u.Idle+0.5) != 33 || int(u.User+0.5) != 33 || int(u.System+0.5) != 33 || int(u.Busy+0.5) != 67 {
		t.Errorf("got %+v", u)
	}
	if (CPUUsageBetween(cur, cur) != CPUUsage{}) {
		t.Error("expected zero usage")
	}
}

func TestFormatTable(t *testing.T) {
	got := FormatTable([]string{"PID", "NAME"}, [][]string{{"1", "a"}, {"1234", "bcd"}}, []bool{true, false}, false)
	want := " PID NAME\n   1 a\n1234 bcd\n"
	if got != want {
		t.Errorf("got %q want %q", got, want)
	}
	got = FormatTable([]string{"PID", "NAME"}, [][]string{{"1", ""}}, []bool{true, false}, true)
	if got != "1\n" {
		t.Errorf("no-header got %q", got)
	}
}

func TestParsePIDs(t *testing.T) {
	got, err := ParsePIDs("1, 22,333")
	if err != nil || len(got) != 3 || got[2] != 333 {
		t.Errorf("got %v %v", got, err)
	}
	for _, bad := range []string{"", "x", "-1", "1,a"} {
		if _, err := ParsePIDs(bad); err == nil {
			t.Errorf("ParsePIDs(%q) expected error", bad)
		}
	}
}

func TestMatchWildAndFilter(t *testing.T) {
	if !MatchWild("SVC*", "svchost.exe") || !MatchWild("svchost", "svchost.exe") || MatchWild("svc", "svchost.exe") {
		t.Error("MatchWild")
	}
	a := Info{PID: 1, Name: "svchost.exe", User: "SYSTEM"}
	b := Info{PID: 2, Name: "go.exe", User: "Bob"}
	c := Info{PID: 3, Name: "x.exe"}
	list := []Info{a, b, c}
	if got := (&Filter{}).Apply(list); len(got) != 3 {
		t.Error("empty filter")
	}
	f := Filter{Users: []string{`PC\bob`}}
	if got := f.Apply(list); len(got) != 1 || got[0].PID != 2 {
		t.Errorf("user filter %v", got)
	}
	f = Filter{Names: []string{"svc*"}}
	f.AddPIDs([]uint32{3})
	if got := f.Apply(list); len(got) != 2 {
		t.Errorf("or filter %v", got)
	}
}

func TestParseSortAndSort(t *testing.T) {
	keys, err := ParseSort("-mem,name")
	if err != nil || len(keys) != 2 || keys[0] != (SortKey{"rss", true}) || keys[1].Field != "name" {
		t.Fatalf("got %v %v", keys, err)
	}
	if _, err := ParseSort("bogus"); err == nil {
		t.Error("expected error")
	}
	if _, err := ParseSort(""); err == nil {
		t.Error("expected error for empty")
	}
	list := []Info{
		{PID: 1, Name: "b", WorkingSet: 10},
		{PID: 2, Name: "a", WorkingSet: 30},
		{PID: 3, Name: "c", WorkingSet: 30},
	}
	Sort(list, keys)
	if list[0].PID != 2 || list[1].PID != 3 || list[2].PID != 1 {
		t.Errorf("sorted %v", list)
	}
	Sort(list, []SortKey{{"pid", false}})
	if list[0].PID != 1 {
		t.Errorf("pid sort %v", list)
	}
}
