package main

import (
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("nproc")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

// env returns the test environment without OMP variables, plus extra.
func env(extra ...string) []string {
	var out []string
	for _, e := range os.Environ() {
		u := strings.ToUpper(e)
		if strings.HasPrefix(u, "OMP_NUM_THREADS=") || strings.HasPrefix(u, "OMP_THREAD_LIMIT=") {
			continue
		}
		out = append(out, e)
	}
	return append(out, extra...)
}

func run(t *testing.T, e []string, args ...string) int {
	t.Helper()
	r := bin.Run(t, testutil.Opts{Env: e}, args...)
	n, err := strconv.Atoi(strings.TrimSpace(r.Stdout))
	if r.Code != 0 || err != nil || !strings.HasSuffix(r.Stdout, "\n") {
		t.Fatalf("nproc %q: code %d, stdout %q, stderr %q", args, r.Code, r.Stdout, r.Stderr)
	}
	return n
}

func TestCounts(t *testing.T) {
	n := run(t, env())
	if n != runtime.NumCPU() {
		t.Errorf("nproc = %d, want %d", n, runtime.NumCPU())
	}
	all := run(t, env(), "--all")
	if all < n {
		t.Errorf("--all = %d < available %d", all, n)
	}
	if got := run(t, env(), "--ignore=1"); n > 1 && got != n-1 {
		t.Errorf("--ignore=1 = %d", got)
	}
	if got := run(t, env(), "--ignore", "100000"); got != 1 {
		t.Errorf("--ignore huge = %d", got)
	}
	if got := run(t, env(), "--all", "--ignore=1"); all > 1 && got != all-1 {
		t.Errorf("--all --ignore=1 = %d", got)
	}
}

func TestOMP(t *testing.T) {
	if got := run(t, env("OMP_NUM_THREADS=37")); got != 37 {
		t.Errorf("OMP_NUM_THREADS=37: %d", got)
	}
	if got := run(t, env("OMP_NUM_THREADS=5,2,1", "OMP_THREAD_LIMIT=3")); got != 3 {
		t.Errorf("limit 3: %d", got)
	}
	if got := run(t, env("OMP_NUM_THREADS=37"), "--ignore=7"); got != 30 {
		t.Errorf("omp 37 ignore 7: %d", got)
	}
	if got := run(t, env("OMP_NUM_THREADS=37"), "--all"); got == 37 && runtime.NumCPU() != 37 {
		t.Errorf("--all honoured OMP_NUM_THREADS")
	}
	if got := run(t, env("OMP_NUM_THREADS=junk")); got != runtime.NumCPU() {
		t.Errorf("invalid OMP value used: %d", got)
	}
}

func TestErrors(t *testing.T) {
	cases := []struct {
		args []string
		msg  string
	}{
		{[]string{"--ignore=x"}, "nproc: invalid number: 'x'\n"},
		{[]string{"--ignore=-1"}, "nproc: invalid number: '-1'\n"},
		{[]string{"extra"}, "nproc: extra operand 'extra'\nTry 'nproc --help' for more information.\n"},
		{[]string{"-a"}, "nproc: invalid option -- 'a'\nTry 'nproc --help' for more information.\n"},
		{[]string{"--bogus"}, "nproc: unrecognized option '--bogus'\nTry 'nproc --help' for more information.\n"},
		{[]string{"--ignore"}, "nproc: option '--ignore' requires an argument\nTry 'nproc --help' for more information.\n"},
		{[]string{"--all=1"}, "nproc: option '--all' doesn't allow an argument\nTry 'nproc --help' for more information.\n"},
	}
	for _, c := range cases {
		r := bin.Run(t, testutil.Opts{}, c.args...)
		if r.Code != 1 || r.Stderr != c.msg || r.Stdout != "" {
			t.Errorf("nproc %q: code %d, stdout %q, stderr %q", c.args, r.Code, r.Stdout, r.Stderr)
		}
	}
}

func TestOptions(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: nproc") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "nproc (wintools) 0.1\n" {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
}

func TestCount(t *testing.T) {
	cases := []struct {
		all          bool
		avail, total int
		omp, limit   string
		ignore       uint64
		want         int
	}{
		{false, 8, 16, "", "", 0, 8},
		{true, 8, 16, "", "", 0, 16},
		{false, 8, 16, "4", "", 0, 4},
		{false, 8, 16, " 4 , 2", "", 0, 4},
		{false, 8, 16, "0", "", 0, 8},
		{false, 8, 16, "", "2", 0, 2},
		{false, 8, 16, "12", "10", 1, 9},
		{true, 8, 16, "4", "2", 0, 16},
		{false, 8, 16, "", "", 8, 1},
		{false, 8, 16, "", "", 3, 5},
		{false, 8, 16, "x", "y", 0, 8},
	}
	for _, c := range cases {
		if got := count(c.all, c.avail, c.total, c.omp, c.limit, c.ignore); got != c.want {
			t.Errorf("count(%+v) = %d", c, got)
		}
	}
}

func TestInstalled(t *testing.T) {
	if n := installed(); n < runtime.NumCPU() || n < 1 {
		t.Errorf("installed() = %d", n)
	}
}
