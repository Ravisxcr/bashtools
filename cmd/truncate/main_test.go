package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("truncate")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

func TestParseSize(t *testing.T) {
	cases := []struct {
		in string
		op byte
		n  int64
	}{
		{"0", 0, 0},
		{"10", 0, 10},
		{"10K", 0, 10240},
		{"10k", 0, 10240},
		{"1KiB", 0, 1024},
		{"1KB", 0, 1000},
		{"2M", 0, 2 << 20},
		{"2m", 0, 2 << 20},
		{"1MB", 0, 1000000},
		{"1G", 0, 1 << 30},
		{"1GB", 0, 1000000000},
		{"1T", 0, 1 << 40},
		{"1P", 0, 1 << 50},
		{"1E", 0, 1 << 60},
		{"+5", '+', 5},
		{"-5K", '-', 5120},
		{"<100", '<', 100},
		{">100", '>', 100},
		{"/4K", '/', 4096},
		{"%512", '%', 512},
	}
	for _, c := range cases {
		got, err := parseSize(c.in)
		if err != nil || got.op != c.op || got.n != c.n {
			t.Errorf("parseSize(%q) = %+v, %v", c.in, got, err)
		}
	}
	for _, bad := range []string{"", "x", "+", "1X", "1Kb", "1p", "--1", "+-1", "16E", "1.5K", "K"} {
		if _, err := parseSize(bad); err == nil {
			t.Errorf("parseSize(%q) accepted", bad)
		}
	}
}

func TestNewSize(t *testing.T) {
	cases := []struct {
		cur  int64
		spec sizeSpec
		want int64
	}{
		{100, sizeSpec{0, 5}, 5},
		{100, sizeSpec{'+', 5}, 105},
		{100, sizeSpec{'-', 5}, 95},
		{3, sizeSpec{'-', 5}, 0},
		{100, sizeSpec{'<', 50}, 50},
		{10, sizeSpec{'<', 50}, 10},
		{100, sizeSpec{'>', 50}, 100},
		{10, sizeSpec{'>', 50}, 50},
		{100, sizeSpec{'/', 32}, 96},
		{100, sizeSpec{'%', 32}, 128},
		{96, sizeSpec{'%', 32}, 96},
	}
	for _, c := range cases {
		if got, err := newSize(c.cur, c.spec); err != nil || got != c.want {
			t.Errorf("newSize(%d, %c%d) = %d, %v; want %d", c.cur, c.spec.op, c.spec.n, got, err, c.want)
		}
	}
}

func size(t *testing.T, p string) int64 {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Size()
}

func TestSizes(t *testing.T) {
	dir := t.TempDir()
	f := testutil.WriteFile(t, dir, "f", "hello world")
	steps := []struct {
		args []string
		want int64
	}{
		{[]string{"-s", "5", "f"}, 5},
		{[]string{"--size=+5", "f"}, 10},
		{[]string{"--size", "-3", "f"}, 7},
		{[]string{"-s>20", "f"}, 20},
		{[]string{"-s<8", "f"}, 8},
		{[]string{"-s%5", "f"}, 10},
		{[]string{"-s/4", "f"}, 8},
		{[]string{"-s", "1K", "f"}, 1024},
		{[]string{"-s", "1KB", "f"}, 1000},
		{[]string{"-o", "-s", "2", "f"}, 8192},
		{[]string{"--io-blocks", "--size=+1", "f"}, 12288},
		{[]string{"-s0", "f"}, 0},
	}
	for _, s := range steps {
		r := bin.Run(t, testutil.Opts{Dir: dir}, s.args...)
		if r.Code != 0 || r.Stderr != "" {
			t.Fatalf("%q: %d %q", s.args, r.Code, r.Stderr)
		}
		if got := size(t, f); got != s.want {
			t.Errorf("%q: size %d, want %d", s.args, got, s.want)
		}
	}
	// shrinking keeps the prefix; extending pads with zeros
	os.WriteFile(f, []byte("abcdef"), 0o644)
	bin.Run(t, testutil.Opts{Dir: dir}, "-s3", "f")
	bin.Run(t, testutil.Opts{Dir: dir}, "-s5", "f")
	if got := testutil.ReadFile(t, f); got != "abc\x00\x00" {
		t.Errorf("content %q", got)
	}
}

func TestCreateAndNoCreate(t *testing.T) {
	dir := t.TempDir()
	r := bin.Run(t, testutil.Opts{Dir: dir}, "-s", "100", "new1", "new2")
	if r.Code != 0 || size(t, filepath.Join(dir, "new1")) != 100 || size(t, filepath.Join(dir, "new2")) != 100 {
		t.Errorf("create: %d %q", r.Code, r.Stderr)
	}
	for _, args := range [][]string{{"-c", "-s", "1", "absent"}, {"--no-create", "-s1", "absent"}, {"-cs1", "absent"}} {
		r = bin.Run(t, testutil.Opts{Dir: dir}, args...)
		if r.Code != 0 || testutil.Exists(filepath.Join(dir, "absent")) {
			t.Errorf("%q: %d %q", args, r.Code, r.Stderr)
		}
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-c", "-s", "7", "new1")
	if r.Code != 0 || size(t, filepath.Join(dir, "new1")) != 7 {
		t.Errorf("-c existing: %d", r.Code)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-s", "1", `nodir\x`)
	if r.Code != 1 || !strings.Contains(r.Stderr, `cannot open 'nodir\x' for writing: No such file or directory`) {
		t.Errorf("no dir: %d %q", r.Code, r.Stderr)
	}
	os.Mkdir(filepath.Join(dir, "d"), 0o755)
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-s", "1", "d")
	if r.Code != 1 || !strings.Contains(r.Stderr, "Is a directory") {
		t.Errorf("dir: %d %q", r.Code, r.Stderr)
	}
}

func TestReference(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "ref", strings.Repeat("x", 50))
	f := testutil.WriteFile(t, dir, "f", "abc")
	r := bin.Run(t, testutil.Opts{Dir: dir}, "-r", "ref", "f")
	if r.Code != 0 || size(t, f) != 50 {
		t.Errorf("-r: %d %q size %d", r.Code, r.Stderr, size(t, f))
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "--reference=ref", "-s", "+10", "f")
	if r.Code != 0 || size(t, f) != 60 {
		t.Errorf("-r -s+10: %d %q size %d", r.Code, r.Stderr, size(t, f))
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-rref", "-s-20", "f")
	if r.Code != 0 || size(t, f) != 30 {
		t.Errorf("-r -s-20: size %d", size(t, f))
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-r", "ref", "-s", "10", "f")
	if r.Code != 1 || !strings.Contains(r.Stderr, "you must specify a relative '--size' with '--reference'") {
		t.Errorf("absolute with ref: %d %q", r.Code, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-r", "noref", "f")
	if r.Code != 1 || !strings.Contains(r.Stderr, "cannot stat 'noref': No such file or directory") {
		t.Errorf("missing ref: %d %q", r.Code, r.Stderr)
	}
}

func TestUsageErrors(t *testing.T) {
	dir := t.TempDir()
	for _, c := range []struct {
		args []string
		msg  string
	}{
		{[]string{"f"}, "you must specify either '--size' or '--reference'"},
		{[]string{"-s", "1"}, "missing file operand"},
		{[]string{"-o", "-r", "x", "f"}, "'--io-blocks' was specified but '--size' was not"},
		{[]string{"-x"}, "invalid option -- 'x'"},
		{[]string{"--bogus"}, "unrecognized option '--bogus'"},
		{[]string{"-s"}, "option requires an argument -- 's'"},
		{[]string{"--size"}, "option '--size' requires an argument"},
	} {
		r := bin.Run(t, testutil.Opts{Dir: dir}, c.args...)
		if r.Code != 1 || !strings.Contains(r.Stderr, c.msg) || !strings.Contains(r.Stderr, "Try 'truncate --help'") {
			t.Errorf("%q: %d %q", c.args, r.Code, r.Stderr)
		}
	}
	r := bin.Run(t, testutil.Opts{Dir: dir}, "-s", "abc", "f")
	if r.Code != 1 || r.Stderr != "truncate: Invalid number: 'abc'\n" {
		t.Errorf("bad size: %d %q", r.Code, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-s", "/0", "f")
	if r.Code != 1 || r.Stderr != "truncate: division by zero\n" {
		t.Errorf("div0: %d %q", r.Code, r.Stderr)
	}
	if testutil.Exists(filepath.Join(dir, "f")) {
		t.Error("file created despite usage errors")
	}
}

func TestHelpVersionAndDashDash(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: truncate") {
		t.Errorf("--help: %d %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "truncate (wintools) 0.1\n" {
		t.Errorf("--version: %d %q", r.Code, r.Stdout)
	}
	dir := t.TempDir()
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-s", "3", "--", "-weird")
	if r.Code != 0 || size(t, filepath.Join(dir, "-weird")) != 3 {
		t.Errorf("--: %d %q", r.Code, r.Stderr)
	}
}
