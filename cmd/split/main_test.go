package main

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("split")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

func TestSuffixer(t *testing.T) {
	collect := func(s *suffixer, n int) []string {
		var out []string
		for i := 0; i < n; i++ {
			v, ok := s.next()
			if !ok {
				break
			}
			out = append(out, v)
		}
		return out
	}
	got := collect(newSuffixer(alphaLower, 2, true, 0), 3)
	if !reflect.DeepEqual(got, []string{"aa", "ab", "ac"}) {
		t.Errorf("alpha: %v", got)
	}
	got = collect(newSuffixer(alphaLower, 1, true, 0), 30)
	if len(got) != 26 || got[25] != "z" {
		t.Errorf("fixed length 1 should give 26 suffixes, got %d", len(got))
	}
	got = collect(newSuffixer(digits10, 2, true, 7), 4)
	if !reflect.DeepEqual(got, []string{"07", "08", "09", "10"}) {
		t.Errorf("numeric from 7: %v", got)
	}
	got = collect(newSuffixer(digits16, 2, true, 0), 17)
	if got[15] != "0f" || got[16] != "10" {
		t.Errorf("hex: %v", got)
	}
	// widening: yz -> zaaa
	all := collect(newSuffixer(alphaLower, 2, false, 0), 700)
	if all[649] != "yz" || all[650] != "zaaa" || all[651] != "zaab" {
		t.Errorf("widening: %v", all[648:652])
	}
	num := collect(newSuffixer(digits10, 2, false, 0), 92)
	if num[89] != "89" || num[90] != "9000" {
		t.Errorf("numeric widening: %v", num[88:92])
	}
}

func TestParseHelpers(t *testing.T) {
	for in, want := range map[string]int64{"10": 10, "1K": 1024, "1k": 1024, "2KiB": 2048, "1KB": 1000, "1M": 1 << 20, "1MB": 1e6, "2b": 1024, "1G": 1 << 30} {
		if got, err := parseSize(in); err != nil || got != want {
			t.Errorf("parseSize(%q) = %d, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "x", "1X", "1.5", "K", "-1"} {
		if _, err := parseSize(bad); err == nil {
			t.Errorf("parseSize(%q) accepted", bad)
		}
	}
	type chunk struct {
		kind byte
		k, n int64
	}
	for in, want := range map[string]chunk{"4": {0, 0, 4}, "2/4": {0, 2, 4}, "l/3": {'l', 0, 3}, "l/1/3": {'l', 1, 3}, "r/2": {'r', 0, 2}, "r/2/2": {'r', 2, 2}} {
		kind, k, n, err := parseChunks(in)
		if err != nil || (chunk{kind, k, n}) != want {
			t.Errorf("parseChunks(%q) = %c %d %d %v", in, kind, k, n, err)
		}
	}
	for _, bad := range []string{"0", "x", "5/4", "0/4", "l/", "1/2/3", "q/2"} {
		if _, _, _, err := parseChunks(bad); err == nil {
			t.Errorf("parseChunks(%q) accepted", bad)
		}
	}
	if s, e := chunkBounds(10, 3, 2); s != 6 || e != 10 {
		t.Errorf("chunkBounds = %d %d", s, e)
	}
}

// files returns name->content of every file in dir except the excluded ones.
func files(t *testing.T, dir string, exclude ...string) map[string]string {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]string{}
outer:
	for _, e := range ents {
		for _, x := range exclude {
			if e.Name() == x {
				continue outer
			}
		}
		m[e.Name()] = testutil.ReadFile(t, filepath.Join(dir, e.Name()))
	}
	return m
}

func lines(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		b.WriteString(strings.Repeat("x", i%7) + "\n")
	}
	return b.String()
}

func TestLines(t *testing.T) {
	dir := t.TempDir()
	in := lines(2500)
	testutil.WriteFile(t, dir, "in", in)
	r := bin.Run(t, testutil.Opts{Dir: dir}, "in")
	got := files(t, dir, "in")
	if r.Code != 0 || len(got) != 3 || strings.Count(got["xaa"], "\n") != 1000 || strings.Count(got["xac"], "\n") != 500 {
		t.Fatalf("default: %d %q %v", r.Code, r.Stderr, len(got))
	}
	if got["xaa"]+got["xab"]+got["xac"] != in {
		t.Error("pieces do not concatenate to input")
	}

	dir = t.TempDir()
	for _, args := range [][]string{{"-l", "2"}, {"-l2"}, {"--lines=2"}, {"--lines", "2"}} {
		r = bin.Run(t, testutil.Opts{Dir: dir, Stdin: "1\n2\n3\n4\n5"}, append(args, "-", "p")...)
		want := map[string]string{"paa": "1\n2\n", "pab": "3\n4\n", "pac": "5"}
		if g := files(t, dir); r.Code != 0 || !reflect.DeepEqual(g, want) {
			t.Errorf("%q: %v %q", args, g, r.Stderr)
		}
	}
	// empty input makes no files
	dir = t.TempDir()
	r = bin.Run(t, testutil.Opts{Dir: dir, Stdin: ""})
	if r.Code != 0 || len(files(t, dir)) != 0 {
		t.Errorf("empty input produced files")
	}
}

func TestBytesAndSuffixes(t *testing.T) {
	dir := t.TempDir()
	r := bin.Run(t, testutil.Opts{Dir: dir, Stdin: "abcdefgh"}, "-b", "3")
	if want := map[string]string{"xaa": "abc", "xab": "def", "xac": "gh"}; r.Code != 0 || !reflect.DeepEqual(files(t, dir), want) {
		t.Errorf("-b 3: %v", files(t, dir))
	}
	dir = t.TempDir()
	testutil.WriteFile(t, dir, "in", strings.Repeat("z", 2048+10))
	r = bin.Run(t, testutil.Opts{Dir: dir}, "--bytes=1K", "-d", "in", "part.")
	got := files(t, dir, "in")
	if r.Code != 0 || len(got["part.00"]) != 1024 || len(got["part.01"]) != 1024 || len(got["part.02"]) != 10 {
		t.Errorf("1K -d: %v", len(got))
	}
	dir = t.TempDir()
	r = bin.Run(t, testutil.Opts{Dir: dir, Stdin: "abcd"}, "-b1", "-a", "3", "--additional-suffix=.txt", "--numeric-suffixes=5")
	if want := []string{"x005.txt", "x006.txt", "x007.txt", "x008.txt"}; r.Code != 0 || !reflect.DeepEqual(names(t, dir), want) {
		t.Errorf("suffix opts: %v %q", names(t, dir), r.Stderr)
	}
	dir = t.TempDir()
	r = bin.Run(t, testutil.Opts{Dir: dir, Stdin: strings.Repeat("a", 17)}, "-xb1", "--suffix-length=2")
	if n := names(t, dir); r.Code != 0 || len(n) != 17 || n[15] != "x0f" || n[16] != "x10" {
		t.Errorf("-x: %v", n)
	}
	dir = t.TempDir()
	r = bin.Run(t, testutil.Opts{Dir: dir, Stdin: "abc"}, "--hex-suffixes=a", "-b1")
	if want := []string{"x0a", "x0b", "x0c"}; !reflect.DeepEqual(names(t, dir), want) {
		t.Errorf("--hex-suffixes=a: %v", names(t, dir))
	}
	// suffixes exhausted with a fixed length
	dir = t.TempDir()
	r = bin.Run(t, testutil.Opts{Dir: dir, Stdin: "abcdefghijkl"}, "-b1", "-a1", "-d")
	if r.Code != 1 || r.Stderr != "split: output file suffixes exhausted\n" || len(names(t, dir)) != 10 {
		t.Errorf("exhausted: %d %q %v", r.Code, r.Stderr, names(t, dir))
	}
	// auto widening without -a
	dir = t.TempDir()
	r = bin.Run(t, testutil.Opts{Dir: dir, Stdin: strings.Repeat("a", 92)}, "-b1", "-d")
	if n := names(t, dir); r.Code != 0 || len(n) != 92 || n[0] != "x00" || n[91] != "x9001" {
		t.Errorf("widening: %d %q %v", r.Code, r.Stderr, n[len(n)-2:])
	}
}

func names(t *testing.T, dir string) []string {
	var n []string
	for k := range files(t, dir) {
		n = append(n, k)
	}
	sort.Strings(n)
	return n
}

func TestChunks(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "in", "0123456789")
	r := bin.Run(t, testutil.Opts{Dir: dir}, "-n", "3", "in")
	if want := map[string]string{"xaa": "012", "xab": "345", "xac": "6789"}; r.Code != 0 || !reflect.DeepEqual(files(t, dir, "in"), want) {
		t.Errorf("-n 3: %v %q", files(t, dir, "in"), r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-n", "2/3", "in")
	if r.Code != 0 || r.Stdout != "345" {
		t.Errorf("-n 2/3: %q", r.Stdout)
	}
	// stdin input
	dir = t.TempDir()
	r = bin.Run(t, testutil.Opts{Dir: dir, Stdin: "abcd"}, "--number=2")
	if want := map[string]string{"xaa": "ab", "xab": "cd"}; !reflect.DeepEqual(files(t, dir), want) {
		t.Errorf("stdin -n: %v", files(t, dir))
	}
	// line chunks never split lines
	dir = t.TempDir()
	testutil.WriteFile(t, dir, "in", "aaaa\nb\nc\ndddddd\n")
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-n", "l/2", "in")
	got := files(t, dir, "in")
	if r.Code != 0 || got["xaa"]+got["xab"] != "aaaa\nb\nc\ndddddd\n" || !strings.HasSuffix(got["xaa"], "\n") || len(got) != 2 {
		t.Errorf("l/2: %v", got)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-n", "l/2/2", "in")
	if r.Stdout != got["xab"] {
		t.Errorf("l/2/2: %q want %q", r.Stdout, got["xab"])
	}
	// round robin
	dir = t.TempDir()
	r = bin.Run(t, testutil.Opts{Dir: dir, Stdin: "1\n2\n3\n4\n5\n"}, "-n", "r/2")
	if want := map[string]string{"xaa": "1\n3\n5\n", "xab": "2\n4\n"}; !reflect.DeepEqual(files(t, dir), want) {
		t.Errorf("r/2: %v", files(t, dir))
	}
	r = bin.Run(t, testutil.Opts{Dir: dir, Stdin: "1\n2\n3\n4\n5\n"}, "-n", "r/2/2")
	if r.Stdout != "2\n4\n" {
		t.Errorf("r/2/2: %q", r.Stdout)
	}
	// more chunks than bytes: empty files unless -e
	dir = t.TempDir()
	r = bin.Run(t, testutil.Opts{Dir: dir, Stdin: "ab"}, "-n", "4")
	if len(files(t, dir)) != 4 {
		t.Errorf("-n 4 on 2 bytes: %v", files(t, dir))
	}
	for _, e := range []string{"-e", "--elide-empty-files"} {
		dir = t.TempDir()
		r = bin.Run(t, testutil.Opts{Dir: dir, Stdin: "ab"}, e, "-n", "4")
		if want := map[string]string{"xaa": "ab"}; !reflect.DeepEqual(files(t, dir), want) {
			t.Errorf("%s: %v", e, files(t, dir))
		}
	}
	// suffix length grows to fit N
	dir = t.TempDir()
	r = bin.Run(t, testutil.Opts{Dir: dir, Stdin: strings.Repeat("a", 200)}, "-d", "-a1", "-n", "100")
	if r.Code != 1 || !strings.Contains(r.Stderr, "suffixes exhausted") {
		t.Errorf("-a1 -n100: %d %q", r.Code, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir, Stdin: strings.Repeat("a", 200)}, "-d", "-n", "100")
	if n := names(t, dir); r.Code != 0 || len(n) != 100 || n[99] != "x99" {
		t.Errorf("-n100: %d %v", r.Code, len(n))
	}
}

func TestVerbose(t *testing.T) {
	dir := t.TempDir()
	r := bin.Run(t, testutil.Opts{Dir: dir, Stdin: "abcd"}, "--verbose", "-b2")
	if r.Code != 0 || r.Stdout != "creating file 'xaa'\ncreating file 'xab'\n" {
		t.Errorf("--verbose: %q", r.Stdout)
	}
}

func TestErrors(t *testing.T) {
	dir := t.TempDir()
	r := bin.Run(t, testutil.Opts{Dir: dir}, "missing")
	if r.Code != 1 || r.Stderr != "split: cannot open 'missing' for reading: No such file or directory\n" {
		t.Errorf("missing: %d %q", r.Code, r.Stderr)
	}
	for _, c := range []struct {
		args []string
		msg  string
	}{
		{[]string{"-l", "0"}, "invalid number of lines: '0'"},
		{[]string{"-l", "x"}, "invalid number of lines: 'x'"},
		{[]string{"-b", "1Q"}, "invalid number of bytes: '1Q'"},
		{[]string{"-n", "0"}, "invalid number of chunks: '0'"},
		{[]string{"-a", "0"}, "0: invalid suffix length"},
		{[]string{"--numeric-suffixes=z"}, "invalid start value"},
		{[]string{"--additional-suffix=a/b"}, "contains directory separator"},
		{[]string{"-l1", "-b1"}, "cannot split in more than one way"},
		{[]string{"a", "b", "c"}, "extra operand 'c'"},
		{[]string{"-q"}, "invalid option -- 'q'"},
		{[]string{"--bogus"}, "unrecognized option '--bogus'"},
		{[]string{"-l"}, "option requires an argument -- 'l'"},
		{[]string{"--bytes"}, "option '--bytes' requires an argument"},
	} {
		r = bin.Run(t, testutil.Opts{Dir: dir}, c.args...)
		if r.Code != 1 || !strings.Contains(r.Stderr, c.msg) {
			t.Errorf("%q: %d %q", c.args, r.Code, r.Stderr)
		}
	}
	if len(files(t, dir)) != 0 {
		t.Errorf("errors left files: %v", files(t, dir))
	}
}

func TestHelpVersion(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: split") {
		t.Errorf("--help: %d %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "split (wintools) 0.1\n" {
		t.Errorf("--version: %d %q", r.Code, r.Stdout)
	}
	dir := t.TempDir()
	r = bin.Run(t, testutil.Opts{Dir: dir, Stdin: "a\n"}, "--", "-", "-p")
	if !testutil.Exists(filepath.Join(dir, "-paa")) {
		t.Errorf("-- prefix: %v", files(t, dir))
	}
}
