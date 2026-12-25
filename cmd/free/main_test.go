package main

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("free")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

const header = "               total        used        free      shared  buff/cache   available"

// parseLines maps a label ("Mem:") to its numeric columns.
func parseLines(t *testing.T, out string) map[string][]uint64 {
	t.Helper()
	m := map[string][]uint64{}
	for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || !strings.HasSuffix(f[0], ":") {
			continue
		}
		var nums []uint64
		for _, s := range f[1:] {
			n, err := strconv.ParseUint(s, 10, 64)
			if err != nil {
				t.Fatalf("line %q: %v", line, err)
			}
			nums = append(nums, n)
		}
		m[f[0]] = nums
	}
	return m
}

func TestDefaultOutput(t *testing.T) {
	r := bin.Run(t, testutil.Opts{})
	if r.Code != 0 || r.Stderr != "" {
		t.Fatalf("code %d, stderr %q", r.Code, r.Stderr)
	}
	lines := strings.Split(strings.TrimRight(r.Stdout, "\n"), "\n")
	if len(lines) != 3 || lines[0] != header || !strings.HasPrefix(lines[1], "Mem:") || !strings.HasPrefix(lines[2], "Swap:") {
		t.Fatalf("unexpected output:\n%s", r.Stdout)
	}
	m := parseLines(t, r.Stdout)
	mem, swap := m["Mem:"], m["Swap:"]
	if len(mem) != 6 || len(swap) != 3 {
		t.Fatalf("columns: %v %v", mem, swap)
	}
	total, used, free, cache, avail := mem[0], mem[1], mem[2], mem[4], mem[5]
	if total == 0 || avail > total {
		t.Errorf("bad totals %v", mem)
	}
	// Each column is truncated to KiB separately, so allow rounding slack.
	if d := int64(total) - int64(used+free+cache); d < 0 || d > 3 {
		t.Errorf("used+free+cache = %d, total %d", used+free+cache, total)
	}
	if d := int64(total) - int64(used+avail); d < 0 || d > 2 {
		t.Errorf("used+avail = %d, total %d", used+avail, total)
	}
	if d := int64(swap[0]) - int64(swap[1]+swap[2]); d < 0 || d > 2 {
		t.Errorf("swap %v inconsistent", swap)
	}
}

func TestUnitsAndExtraLines(t *testing.T) {
	rb := bin.Run(t, testutil.Opts{}, "-b")
	rk := bin.Run(t, testutil.Opts{}, "-k")
	rm := bin.Run(t, testutil.Opts{}, "--mebi")
	bt := parseLines(t, rb.Stdout)["Mem:"][0]
	kt := parseLines(t, rk.Stdout)["Mem:"][0]
	mt := parseLines(t, rm.Stdout)["Mem:"][0]
	if bt>>10 != kt || bt>>20 != mt {
		t.Errorf("totals b=%d k=%d m=%d", bt, kt, mt)
	}

	r := bin.Run(t, testutil.Opts{}, "-t", "-l", "-v", "-w")
	if r.Code != 0 {
		t.Fatalf("code %d %q", r.Code, r.Stderr)
	}
	if !strings.Contains(r.Stdout, "     buffers       cache   available") {
		t.Errorf("wide header missing:\n%s", r.Stdout)
	}
	m := parseLines(t, r.Stdout)
	for _, l := range []string{"Mem:", "Low:", "High:", "Swap:", "Total:", "Comm:"} {
		if _, ok := m[l]; !ok {
			t.Errorf("missing %s line:\n%s", l, r.Stdout)
		}
	}
	if len(m["Mem:"]) != 7 {
		t.Errorf("wide Mem columns %v", m["Mem:"])
	}
	tot := m["Total:"]
	if d := int64(tot[0]) - int64(m["Mem:"][0]+m["Swap:"][0]); d < -1 || d > 1 {
		t.Errorf("Total %v vs Mem %v Swap %v", tot, m["Mem:"], m["Swap:"])
	}

	r = bin.Run(t, testutil.Opts{}, "-h")
	if r.Code != 0 || !strings.Contains(r.Stdout, "i") || !strings.HasPrefix(r.Stdout, header) {
		t.Errorf("-h output:\n%s", r.Stdout)
	}
}

func TestRepeat(t *testing.T) {
	start := time.Now()
	r := bin.Run(t, testutil.Opts{}, "-c", "2", "-s", "0.1")
	if r.Code != 0 {
		t.Fatalf("code %d %q", r.Code, r.Stderr)
	}
	if n := strings.Count(r.Stdout, "Mem:"); n != 2 {
		t.Errorf("got %d reports:\n%s", n, r.Stdout)
	}
	if !strings.Contains(r.Stdout, "\n\n") {
		t.Errorf("reports not separated by a blank line")
	}
	if el := time.Since(start); el > 10*time.Second {
		t.Errorf("took %v", el)
	}
	r = bin.Run(t, testutil.Opts{}, "--count=3", "--seconds=0")
	if n := strings.Count(r.Stdout, "Swap:"); n != 3 {
		t.Errorf("--count=3: %d reports", n)
	}
}

func TestOptions(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: free") {
		t.Errorf("--help: %d %q", r.Code, r.Stdout)
	}
	for _, a := range []string{"-V", "--version"} {
		r = bin.Run(t, testutil.Opts{}, a)
		if r.Code != 0 || r.Stdout != "free (wintools) 0.1\n" {
			t.Errorf("%s: %d %q", a, r.Code, r.Stdout)
		}
	}
	for _, bad := range [][]string{{"-x"}, {"--bogus"}, {"-c", "0"}, {"-s", "abc"}, {"-s"}, {"extra"}, {"--wide=1"}} {
		r = bin.Run(t, testutil.Opts{}, bad...)
		if r.Code != 1 || r.Stdout != "" || !strings.Contains(r.Stderr, "free: ") {
			t.Errorf("%q: code %d stdout %q stderr %q", bad, r.Code, r.Stdout, r.Stderr)
		}
	}
}

func TestCompute(t *testing.T) {
	const g = 1 << 30
	s := compute(16*g, 6*g, 24*g, 12*g, 2*g)
	want := stats{memTotal: 16 * g, memUsed: 10 * g, memFree: 4 * g, cache: 2 * g, avail: 6 * g,
		swapTotal: 8 * g, swapUsed: 2 * g, swapFree: 6 * g, commitLimit: 24 * g, commitTotal: 12 * g}
	if s != want {
		t.Errorf("compute = %+v\nwant %+v", s, want)
	}
	// Cache larger than available is clamped; commit below used physical
	// means no swap use; commit limit below physical means no swap.
	s = compute(8*g, g, 4*g, 2*g, 3*g)
	if s.cache != g || s.memFree != 0 || s.swapTotal != 0 || s.swapUsed != 0 || s.swapFree != 0 {
		t.Errorf("clamping: %+v", s)
	}
	s = compute(8*g, 4*g, 10*g, 20*g, 0)
	if s.swapUsed != 2*g || s.swapFree != 0 {
		t.Errorf("swap used clamp: %+v", s)
	}
}

func TestFormat(t *testing.T) {
	s := stats{memTotal: 16 << 30, memUsed: 10 << 30, memFree: 4 << 30, cache: 2 << 30, avail: 6 << 30,
		swapTotal: 8 << 30, swapUsed: 1 << 29, swapFree: 15 << 29, commitLimit: 24 << 30, commitTotal: 12 << 30}
	got := format(s, options{exp: 1})
	want := header + "\n" +
		"Mem:        16777216    10485760     4194304           0     2097152     6291456\n" +
		"Swap:        8388608      524288     7864320\n"
	if got != want {
		t.Errorf("format -k:\n%s\nwant:\n%s", got, want)
	}
	got = format(s, options{exp: 3, total: true, commit: true})
	want = header + "\n" +
		"Mem:              16          10           4           0           2           6\n" +
		"Swap:              8           0           7\n" +
		"Total:            24          10          11\n" +
		"Comm:             24          12          12\n"
	if got != want {
		t.Errorf("format -g -t -v:\n%s\nwant:\n%s", got, want)
	}
	got = format(s, options{human: true})
	if !strings.Contains(got, "Mem:            16Gi        10Gi       4.0Gi          0B       2.0Gi       6.0Gi") ||
		!strings.Contains(got, "Swap:          8.0Gi       512Mi       7.5Gi") {
		t.Errorf("format -h:\n%s", got)
	}
}

func TestScale(t *testing.T) {
	cases := []struct {
		b    uint64
		o    options
		want string
	}{
		{1536, options{exp: 0}, "1536"},
		{1536, options{exp: 1}, "1"},
		{3 << 20, options{exp: 2}, "3"},
		{5 << 40, options{exp: 4}, "5"},
		{2000000, options{exp: 1, si: true}, "2000"},
		{2000000, options{exp: 2, si: true}, "2"},
		{3000000000, options{exp: 3, si: true}, "3"},
		{999, options{human: true}, "999B"},
		{1024, options{human: true}, "1.0Ki"},
		{1536, options{human: true}, "1.5Ki"},
		{100 << 20, options{human: true}, "100Mi"},
		{1 << 40, options{human: true}, "1.0Ti"},
		{1500, options{human: true, si: true}, "1.5K"},
		{250000000, options{human: true, si: true}, "250M"},
	}
	for _, c := range cases {
		if got := scale(c.b, c.o); got != c.want {
			t.Errorf("scale(%d, %+v) = %q, want %q", c.b, c.o, got, c.want)
		}
	}
}

func TestParseArgs(t *testing.T) {
	o, err := parseArgs([]string{"--giga", "-t", "-s0.5", "-c", "4"})
	if err != nil || o.exp != 3 || !o.si || !o.total || o.interval != 500*time.Millisecond || !o.repeat || o.count != 4 {
		t.Errorf("parse: %+v %v", o, err)
	}
	o, err = parseArgs([]string{"--si", "-m"})
	if err != nil || o.exp != 2 || !o.si {
		t.Errorf("--si -m: %+v %v", o, err)
	}
	if _, err := parseArgs([]string{"--help"}); err != errHelp {
		t.Errorf("--help: %v", err)
	}
}
