package main

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("gzip")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

func gunzipBytes(t *testing.T, data []byte) (string, gzip.Header) {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("not gzip: %v", err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("bad gzip data: %v", err)
	}
	return string(out), zr.Header
}

func gzipBytes(t *testing.T, s string) []byte {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	zw.Write([]byte(s))
	zw.Close()
	return buf.Bytes()
}

func TestStripSuffix(t *testing.T) {
	opts.suffix = ".gz"
	cases := map[string]struct {
		out string
		ok  bool
	}{
		"a.gz": {"a", true}, "A.GZ": {"A", true}, "a-gz": {"a", true}, "a.z": {"a", true}, "a_z": {"a", true},
		"x.tgz": {"x.tar", true}, "x.taz": {"x.tar", true}, "a.txt": {"a.txt", false}, ".gz": {".gz", false},
		`dir\.gz`: {`dir\.gz`, false},
	}
	for in, want := range cases {
		out, ok := stripSuffix(in)
		if out != want.out || ok != want.ok {
			t.Errorf("stripSuffix(%q) = %q %v", in, out, ok)
		}
	}
	opts.suffix = ".zz"
	if out, ok := stripSuffix("f.zz"); !ok || out != "f" {
		t.Errorf("custom suffix: %q %v", out, ok)
	}
	opts.suffix = ".gz"
	if r := ratio(100, 25); r != 75 {
		t.Errorf("ratio = %v", r)
	}
}

func TestCompressDecompressFile(t *testing.T) {
	dir := t.TempDir()
	content := strings.Repeat("hello gzip world\n", 200)
	p := testutil.WriteFile(t, dir, "a.txt", content)
	mt := time.Date(2021, 3, 4, 5, 6, 7, 0, time.UTC)
	os.Chtimes(p, mt, mt)

	r := bin.Run(t, testutil.Opts{Dir: dir}, "a.txt")
	if r.Code != 0 || r.Stderr != "" {
		t.Fatalf("compress: %d %q", r.Code, r.Stderr)
	}
	if testutil.Exists(p) {
		t.Error("original not removed")
	}
	gz := filepath.Join(dir, "a.txt.gz")
	data := testutil.ReadFile(t, gz)
	got, hdr := gunzipBytes(t, []byte(data))
	if got != content || hdr.Name != "a.txt" || !hdr.ModTime.Equal(mt) {
		t.Errorf("round trip: name %q mtime %v", hdr.Name, hdr.ModTime)
	}
	if fi, _ := os.Stat(gz); !fi.ModTime().Equal(mt) {
		t.Errorf("output mtime %v, want %v", fi.ModTime(), mt)
	}

	r = bin.Run(t, testutil.Opts{Dir: dir}, "-d", "a.txt.gz")
	if r.Code != 0 || testutil.ReadFile(t, p) != content || testutil.Exists(gz) {
		t.Errorf("decompress: %d %q", r.Code, r.Stderr)
	}
	if fi, _ := os.Stat(p); !fi.ModTime().Equal(mt) {
		t.Errorf("decompressed mtime %v", fi.ModTime())
	}
	// gunzip foo finds foo.gz
	bin.Run(t, testutil.Opts{Dir: dir}, "a.txt")
	r = bin.Run(t, testutil.Opts{Dir: dir}, "--decompress", "a.txt")
	if r.Code != 0 || testutil.ReadFile(t, p) != content {
		t.Errorf("implicit .gz: %d %q", r.Code, r.Stderr)
	}
}

func TestKeepStdoutForce(t *testing.T) {
	dir := t.TempDir()
	p := testutil.WriteFile(t, dir, "f", "data data data")
	for _, k := range []string{"-k", "--keep"} {
		os.Remove(p + ".gz")
		r := bin.Run(t, testutil.Opts{Dir: dir}, k, "f")
		if r.Code != 0 || !testutil.Exists(p) || !testutil.Exists(p+".gz") {
			t.Errorf("%s: %d %q", k, r.Code, r.Stderr)
		}
	}
	// refuse to overwrite
	r := bin.Run(t, testutil.Opts{Dir: dir}, "-k", "f")
	if r.Code != 2 || !strings.Contains(r.Stderr, "f.gz already exists; not overwritten") {
		t.Errorf("overwrite: %d %q", r.Code, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-q", "-k", "f")
	if r.Code != 2 || r.Stderr != "" {
		t.Errorf("quiet warning: %d %q", r.Code, r.Stderr)
	}
	os.WriteFile(p+".gz", []byte("junk"), 0o644)
	for _, f := range []string{"-f", "--force"} {
		r = bin.Run(t, testutil.Opts{Dir: dir}, f, "-k", "f")
		if got, _ := gunzipBytes(t, []byte(testutil.ReadFile(t, p+".gz"))); r.Code != 0 || got != "data data data" {
			t.Errorf("%s: %d %q", f, r.Code, r.Stderr)
		}
	}
	for _, c := range []string{"-c", "--stdout", "--to-stdout"} {
		r = bin.Run(t, testutil.Opts{Dir: dir}, c, "f")
		if got, hdr := gunzipBytes(t, []byte(r.Stdout)); r.Code != 0 || got != "data data data" || hdr.Name != "f" || !testutil.Exists(p) {
			t.Errorf("%s: %d %q", c, r.Code, r.Stderr)
		}
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-dc", "f.gz")
	if r.Stdout != "data data data" || !testutil.Exists(p+".gz") {
		t.Errorf("-dc: %q", r.Stdout)
	}
	// zcat -f passes through non-gzip data
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-dcf", "f")
	if r.Code != 0 || r.Stdout != "data data data" {
		t.Errorf("-dcf plain: %d %q %q", r.Code, r.Stdout, r.Stderr)
	}
	// decompress with -f overwrites
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-d", "f.gz")
	if r.Code != 2 || !strings.Contains(r.Stderr, "already exists") {
		t.Errorf("decompress overwrite: %d %q", r.Code, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-df", "f.gz")
	if r.Code != 0 || testutil.Exists(p+".gz") {
		t.Errorf("-df: %d %q", r.Code, r.Stderr)
	}
}

func TestStdin(t *testing.T) {
	r := bin.Run(t, testutil.Opts{Stdin: "piped"})
	if got, hdr := gunzipBytes(t, []byte(r.Stdout)); r.Code != 0 || got != "piped" || hdr.Name != "" {
		t.Errorf("stdin compress: %d %q", r.Code, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Stdin: string(gzipBytes(t, "unpacked"))}, "-d")
	if r.Code != 0 || r.Stdout != "unpacked" {
		t.Errorf("stdin decompress: %d %q %q", r.Code, r.Stdout, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Stdin: string(gzipBytes(t, "x"))}, "-d", "-")
	if r.Stdout != "x" {
		t.Errorf("- operand: %q", r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Stdin: "not gzip"}, "-d")
	if r.Code != 1 || !strings.Contains(r.Stderr, "stdin: not in gzip format") {
		t.Errorf("bad stdin: %d %q", r.Code, r.Stderr)
	}
	// multi-member streams concatenate
	two := append(gzipBytes(t, "ab"), gzipBytes(t, "cd")...)
	r = bin.Run(t, testutil.Opts{Stdin: string(two)}, "-d")
	if r.Stdout != "abcd" {
		t.Errorf("multi-member: %q", r.Stdout)
	}
}

func TestLevelsAndNames(t *testing.T) {
	dir := t.TempDir()
	content := strings.Repeat("abcdefghij", 5000)
	testutil.WriteFile(t, dir, "f", content)
	sizes := map[string]int{}
	for _, lv := range []string{"-1", "-9", "--fast", "--best", "-5"} {
		r := bin.Run(t, testutil.Opts{Dir: dir}, lv, "-c", "f")
		got, _ := gunzipBytes(t, []byte(r.Stdout))
		if r.Code != 0 || got != content {
			t.Errorf("%s failed", lv)
		}
		sizes[lv] = len(r.Stdout)
	}
	if sizes["-9"] > sizes["-1"] {
		t.Errorf("-9 (%d) larger than -1 (%d)", sizes["-9"], sizes["-1"])
	}
	for _, n := range []string{"-n", "--no-name"} {
		r := bin.Run(t, testutil.Opts{Dir: dir}, n, "-c", "f")
		if _, hdr := gunzipBytes(t, []byte(r.Stdout)); hdr.Name != "" || !hdr.ModTime.IsZero() {
			t.Errorf("%s stored name %q / time %v", n, hdr.Name, hdr.ModTime)
		}
	}
	// -N restores the stored name and time
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	zw.Name = "original.txt"
	mt := time.Date(2019, 1, 2, 3, 4, 5, 0, time.UTC)
	zw.ModTime = mt
	zw.Write([]byte("named"))
	zw.Close()
	os.WriteFile(filepath.Join(dir, "renamed.gz"), buf.Bytes(), 0o644)
	for _, n := range []string{"-N", "--name"} {
		r := bin.Run(t, testutil.Opts{Dir: dir}, "-dk", n, "renamed.gz")
		out := filepath.Join(dir, "original.txt")
		fi, err := os.Stat(out)
		if r.Code != 0 || err != nil || testutil.ReadFile(t, out) != "named" || !fi.ModTime().Equal(mt) {
			t.Errorf("%s: %d %q %v", n, r.Code, r.Stderr, err)
		}
		os.Remove(out)
	}
	r := bin.Run(t, testutil.Opts{Dir: dir}, "-dk", "renamed.gz")
	if r.Code != 0 || !testutil.Exists(filepath.Join(dir, "renamed")) {
		t.Errorf("default ignores stored name: %d %q", r.Code, r.Stderr)
	}
}

func TestSuffixRecursiveVerbose(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "f", "abc")
	for _, args := range [][]string{{"-S", ".zz"}, {"-S.zz"}, {"--suffix=.zz"}, {"--suffix", ".zz"}} {
		r := bin.Run(t, testutil.Opts{Dir: dir}, append(args, "-k", "-f", "f")...)
		if r.Code != 0 || !testutil.Exists(filepath.Join(dir, "f.zz")) {
			t.Errorf("%q: %d %q", args, r.Code, r.Stderr)
		}
	}
	r := bin.Run(t, testutil.Opts{Dir: dir}, "-d", "-S", ".zz", "-f", "f.zz")
	if r.Code != 0 || testutil.ReadFile(t, filepath.Join(dir, "f")) != "abc" {
		t.Errorf("-d -S: %d %q", r.Code, r.Stderr)
	}

	makeTree := func() string {
		tree := t.TempDir()
		testutil.WriteFile(t, tree, "a.txt", "aaa")
		testutil.WriteFile(t, tree, "sub/b.txt", "bbb")
		testutil.WriteFile(t, tree, "sub/deep/c.txt", "ccc")
		testutil.WriteFile(t, tree, "sub/already.gz", string(gzipBytes(t, "z")))
		return tree
	}
	tree := makeTree()
	r = bin.Run(t, testutil.Opts{Dir: tree}, "sub")
	if r.Code != 2 || !strings.Contains(r.Stderr, "sub is a directory -- ignored") {
		t.Errorf("dir without -r: %d %q", r.Code, r.Stderr)
	}
	for _, rf := range []string{"-r", "--recursive"} {
		tree := makeTree()
		r = bin.Run(t, testutil.Opts{Dir: tree}, rf, ".")
		if r.Code != 0 || r.Stderr != "" {
			t.Errorf("%s: %d %q", rf, r.Code, r.Stderr)
		}
		for _, f := range []string{"a.txt.gz", "sub/b.txt.gz", "sub/deep/c.txt.gz", "sub/already.gz"} {
			if !testutil.Exists(filepath.Join(tree, f)) {
				t.Errorf("%s: missing %s", rf, f)
			}
		}
		r = bin.Run(t, testutil.Opts{Dir: tree}, rf, "-d", ".")
		if r.Code != 0 || testutil.ReadFile(t, filepath.Join(tree, "sub/deep/c.txt")) != "ccc" || !testutil.Exists(filepath.Join(tree, "sub/already")) {
			t.Errorf("%s -d: %d %q", rf, r.Code, r.Stderr)
		}
	}

	v := t.TempDir()
	testutil.WriteFile(t, v, "v.txt", strings.Repeat("v", 1000))
	for _, vf := range []string{"-v", "--verbose"} {
		r = bin.Run(t, testutil.Opts{Dir: v}, vf, "v.txt")
		if !regexp.MustCompile(`^v\.txt:\s+\d+\.\d% -- replaced with v\.txt\.gz\n$`).MatchString(r.Stderr) {
			t.Errorf("%s compress: %q", vf, r.Stderr)
		}
		r = bin.Run(t, testutil.Opts{Dir: v}, vf, "-d", "v.txt.gz")
		if !regexp.MustCompile(`^v\.txt\.gz:\s+\d+\.\d% -- replaced with v\.txt\n$`).MatchString(r.Stderr) {
			t.Errorf("%s decompress: %q", vf, r.Stderr)
		}
	}
}

func TestListAndTest(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.gz"), gzipBytes(t, strings.Repeat("a", 1000)), 0o644)
	os.WriteFile(filepath.Join(dir, "b.gz"), gzipBytes(t, "bb"), 0o644)
	os.WriteFile(filepath.Join(dir, "bad.gz"), []byte("this is not gzip data"), 0o644)
	good := gzipBytes(t, strings.Repeat("x", 100))
	corrupt := append([]byte{}, good...)
	corrupt[len(corrupt)-8] ^= 0xff // break the CRC
	os.WriteFile(filepath.Join(dir, "crc.gz"), corrupt, 0o644)

	for _, l := range []string{"-l", "--list"} {
		r := bin.Run(t, testutil.Opts{Dir: dir}, l, "a.gz", "b.gz")
		lines := strings.Split(strings.TrimRight(r.Stdout, "\n"), "\n")
		if r.Code != 0 || len(lines) != 4 || lines[0] != "         compressed        uncompressed  ratio uncompressed_name" {
			t.Fatalf("%s: %d %q", l, r.Code, r.Stdout)
		}
		if f := strings.Fields(lines[1]); f[1] != "1000" || f[3] != "a" {
			t.Errorf("row a: %q", lines[1])
		}
		if f := strings.Fields(lines[2]); f[1] != "2" || f[3] != "b" || !strings.HasPrefix(f[2], "-") {
			t.Errorf("row b: %q", lines[2])
		}
		if f := strings.Fields(lines[3]); f[1] != "1002" || f[3] != "(totals)" {
			t.Errorf("totals: %q", lines[3])
		}
	}
	r := bin.Run(t, testutil.Opts{Dir: dir}, "-l", "bad.gz")
	if r.Code != 1 || !strings.Contains(r.Stderr, "not in gzip format") {
		t.Errorf("-l bad: %d %q", r.Code, r.Stderr)
	}

	for _, tf := range []string{"-t", "--test"} {
		r = bin.Run(t, testutil.Opts{Dir: dir}, tf, "a.gz", "b.gz")
		if r.Code != 0 || r.Stdout != "" || r.Stderr != "" || !testutil.Exists(filepath.Join(dir, "a.gz")) {
			t.Errorf("%s good: %d %q %q", tf, r.Code, r.Stdout, r.Stderr)
		}
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-tv", "a.gz")
	if r.Stderr != "a.gz:\t OK\n" {
		t.Errorf("-tv: %q", r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-t", "bad.gz")
	if r.Code != 1 || r.Stderr != "gzip: bad.gz: not in gzip format\n" {
		t.Errorf("-t bad: %d %q", r.Code, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-t", "crc.gz")
	if r.Code != 1 || !strings.Contains(r.Stderr, "crc.gz: invalid compressed data--crc error") {
		t.Errorf("-t crc: %d %q", r.Code, r.Stderr)
	}
	// failed decompression leaves no partial output and keeps the input
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-d", "crc.gz")
	if r.Code != 1 || testutil.Exists(filepath.Join(dir, "crc")) || !testutil.Exists(filepath.Join(dir, "crc.gz")) {
		t.Errorf("-d crc: %d %q", r.Code, r.Stderr)
	}
}

func TestWarningsAndErrors(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "x.gz", "whatever")
	testutil.WriteFile(t, dir, "plain", "p")
	r := bin.Run(t, testutil.Opts{Dir: dir}, "x.gz")
	if r.Code != 2 || r.Stderr != "gzip: x.gz already has .gz suffix -- unchanged\n" {
		t.Errorf("already gz: %d %q", r.Code, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-d", "plain")
	if r.Code != 2 || r.Stderr != "gzip: plain: unknown suffix -- ignored\n" {
		t.Errorf("unknown suffix: %d %q", r.Code, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "missing", "plain")
	if r.Code != 1 || r.Stderr != "gzip: missing: No such file or directory\n" || !testutil.Exists(filepath.Join(dir, "plain.gz")) {
		t.Errorf("missing: %d %q", r.Code, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-d", "x.gz")
	if r.Code != 1 || r.Stderr != "gzip: x.gz: not in gzip format\n" || testutil.Exists(filepath.Join(dir, "x")) {
		t.Errorf("bad data: %d %q", r.Code, r.Stderr)
	}
	for _, c := range []struct {
		args []string
		msg  string
	}{
		{[]string{"-Z"}, "invalid option -- 'Z'"},
		{[]string{"--bogus"}, "unrecognized option '--bogus'"},
		{[]string{"-S"}, "option requires an argument -- 'S'"},
		{[]string{"--suffix"}, "option '--suffix' requires an argument"},
	} {
		r = bin.Run(t, testutil.Opts{Dir: dir}, c.args...)
		if r.Code != 1 || !strings.Contains(r.Stderr, c.msg) || !strings.Contains(r.Stderr, "Try 'gzip --help'") {
			t.Errorf("%q: %d %q", c.args, r.Code, r.Stderr)
		}
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-S", "", "plain")
	if r.Code != 1 || !strings.Contains(r.Stderr, "invalid suffix ''") {
		t.Errorf("empty suffix: %d %q", r.Code, r.Stderr)
	}
	for _, h := range []string{"-h", "--help"} {
		r = bin.Run(t, testutil.Opts{}, h)
		if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: gzip") {
			t.Errorf("%s: %d %q", h, r.Code, r.Stdout)
		}
	}
	for _, v := range []string{"-V", "--version"} {
		r = bin.Run(t, testutil.Opts{}, v)
		if r.Code != 0 || r.Stdout != "gzip (wintools) 0.1\n" {
			t.Errorf("%s: %d %q", v, r.Code, r.Stdout)
		}
	}
	testutil.WriteFile(t, dir, "-dash", "d")
	r = bin.Run(t, testutil.Opts{Dir: dir}, "--", "-dash")
	if r.Code != 0 || !testutil.Exists(filepath.Join(dir, "-dash.gz")) {
		t.Errorf("--: %d %q", r.Code, r.Stderr)
	}
	testutil.WriteFile(t, dir, "w1.txt", "1")
	testutil.WriteFile(t, dir, "w2.txt", "2")
	r = bin.Run(t, testutil.Opts{Dir: dir}, "w*.txt")
	if r.Code != 0 || !testutil.Exists(filepath.Join(dir, "w1.txt.gz")) || !testutil.Exists(filepath.Join(dir, "w2.txt.gz")) {
		t.Errorf("wildcard: %d %q", r.Code, r.Stderr)
	}
}

// TestInvokedAs runs copies of the binary named gunzip and zcat.
func TestInvokedAs(t *testing.T) {
	tools := t.TempDir()
	exe := testutil.ReadFile(t, bin.Path)
	for _, n := range []string{"gunzip", "zcat"} {
		os.WriteFile(filepath.Join(tools, n+".exe"), []byte(exe), 0o755)
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "f.gz"), gzipBytes(t, "inside"), 0o644)

	zcat := &testutil.Bin{Path: filepath.Join(tools, "zcat.exe")}
	r := zcat.Run(t, testutil.Opts{Dir: dir}, "f.gz")
	if r.Code != 0 || r.Stdout != "inside" || !testutil.Exists(filepath.Join(dir, "f.gz")) {
		t.Errorf("zcat: %d %q %q", r.Code, r.Stdout, r.Stderr)
	}
	gunzip := &testutil.Bin{Path: filepath.Join(tools, "gunzip.exe")}
	r = gunzip.Run(t, testutil.Opts{Dir: dir}, "f.gz")
	if r.Code != 0 || testutil.ReadFile(t, filepath.Join(dir, "f")) != "inside" || testutil.Exists(filepath.Join(dir, "f.gz")) {
		t.Errorf("gunzip: %d %q", r.Code, r.Stderr)
	}
}
