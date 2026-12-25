package main

import (
	"bufio"
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("tree")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

// fixture builds:
//
//	root/
//	  .hidden
//	  a.txt      (3 bytes)
//	  B.md       (5 bytes)
//	  sub/
//	    c.go
//	    deep/
//	      d.txt
//
// and returns the parent directory (run tree from there with arg "root").
func fixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "root/.hidden", "h")
	testutil.WriteFile(t, dir, "root/a.txt", "aaa")
	testutil.WriteFile(t, dir, "root/B.md", "bbbbb")
	testutil.WriteFile(t, dir, "root/sub/c.go", "package c")
	testutil.WriteFile(t, dir, "root/sub/deep/d.txt", "d")
	return dir
}

func run(t *testing.T, dir string, args ...string) testutil.Result {
	t.Helper()
	r := bin.Run(t, testutil.Opts{Dir: dir}, args...)
	if r.Code != 0 {
		t.Fatalf("tree %q: code %d, stderr %q", args, r.Code, r.Stderr)
	}
	return r
}

func check(t *testing.T, args []string, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("tree %q:\ngot:\n%s\nwant:\n%s", args, got, want)
	}
}

func TestDefaultTree(t *testing.T) {
	dir := fixture(t)
	r := run(t, dir, "root")
	want := `root
├── a.txt
├── B.md
└── sub
    ├── c.go
    └── deep
        └── d.txt

2 directories, 4 files
`
	check(t, []string{"root"}, r.Stdout, want)
}

func TestDefaultIsCurrentDir(t *testing.T) {
	dir := fixture(t)
	r := run(t, filepath.Join(dir, "root"))
	if !strings.HasPrefix(r.Stdout, ".\n├── a.txt\n") || !strings.HasSuffix(r.Stdout, "\n2 directories, 4 files\n") {
		t.Errorf("tree with no args:\n%s", r.Stdout)
	}
}

func TestASCII(t *testing.T) {
	dir := fixture(t)
	args := []string{"--ascii", "root"}
	r := run(t, dir, args...)
	want := "root\n|-- a.txt\n|-- B.md\n`-- sub\n    |-- c.go\n    `-- deep\n        `-- d.txt\n\n2 directories, 4 files\n"
	check(t, args, r.Stdout, want)
}

func TestAll(t *testing.T) {
	dir := fixture(t)
	r := run(t, dir, "root")
	if strings.Contains(r.Stdout, ".hidden") {
		t.Errorf("hidden file listed without -a:\n%s", r.Stdout)
	}
	r = run(t, dir, "-a", "root")
	if !strings.Contains(r.Stdout, "├── .hidden\n") || !strings.HasSuffix(r.Stdout, "2 directories, 5 files\n") {
		t.Errorf("-a:\n%s", r.Stdout)
	}
}

func TestDirsOnly(t *testing.T) {
	dir := fixture(t)
	args := []string{"-d", "root"}
	r := run(t, dir, args...)
	check(t, args, r.Stdout, "root\n└── sub\n    └── deep\n\n2 directories\n")
}

func TestFullPath(t *testing.T) {
	dir := fixture(t)
	args := []string{"-f", "root"}
	r := run(t, dir, args...)
	want := `root
├── root/a.txt
├── root/B.md
└── root/sub
    ├── root/sub/c.go
    └── root/sub/deep
        └── root/sub/deep/d.txt

2 directories, 4 files
`
	check(t, args, r.Stdout, want)
}

func TestFullPathFromDot(t *testing.T) {
	dir := fixture(t)
	r := run(t, filepath.Join(dir, "root"), "-f")
	if !strings.Contains(r.Stdout, "├── ./a.txt\n") {
		t.Errorf("-f from .:\n%s", r.Stdout)
	}
}

func TestClassify(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "r/run.exe", "")
	testutil.WriteFile(t, dir, "r/s.BAT", "")
	testutil.WriteFile(t, dir, "r/x.txt", "")
	testutil.WriteFile(t, dir, "r/d/y", "")
	args := []string{"-F", "--noreport", "r"}
	r := run(t, dir, args...)
	check(t, args, r.Stdout, "r/\n├── d/\n│   └── y\n├── run.exe*\n├── s.BAT*\n└── x.txt\n")
}

func TestSizes(t *testing.T) {
	dir := fixture(t)
	args := []string{"-s", "--noreport", "-L", "1", "root"}
	r := run(t, dir, args...)
	lines := strings.Split(r.Stdout, "\n")
	if !strings.Contains(r.Stdout, "├── [    3]  a.txt\n") || !strings.Contains(r.Stdout, "├── [    5]  B.md\n") {
		t.Errorf("-s:\n%s", r.Stdout)
	}
	if !strings.HasPrefix(lines[0], "[") || !strings.HasSuffix(lines[0], "]  root") {
		t.Errorf("-s root line %q", lines[0])
	}

	big := t.TempDir()
	if err := os.WriteFile(filepath.Join(big, "f"), make([]byte, 1536), 0o644); err != nil {
		t.Fatal(err)
	}
	r = run(t, big, "-h", "--noreport")
	if !strings.Contains(r.Stdout, "└── [ 1.5K]  f\n") {
		t.Errorf("-h:\n%s", r.Stdout)
	}
}

func TestNoIndent(t *testing.T) {
	dir := fixture(t)
	args := []string{"-i", "root"}
	r := run(t, dir, args...)
	check(t, args, r.Stdout, "root\na.txt\nB.md\nsub\nc.go\ndeep\nd.txt\n\n2 directories, 4 files\n")
}

func TestLevel(t *testing.T) {
	dir := fixture(t)
	for _, args := range [][]string{{"-L", "1", "root"}, {"-L1", "root"}} {
		r := run(t, dir, args...)
		check(t, args, r.Stdout, "root\n├── a.txt\n├── B.md\n└── sub\n\n1 directory, 2 files\n")
	}
	args := []string{"-L", "2", "root"}
	r := run(t, dir, args...)
	check(t, args, r.Stdout, "root\n├── a.txt\n├── B.md\n└── sub\n    ├── c.go\n    └── deep\n\n2 directories, 3 files\n")
}

func TestInvalidLevel(t *testing.T) {
	dir := fixture(t)
	for _, v := range []string{"0", "-1", "x"} {
		r := bin.Run(t, testutil.Opts{Dir: dir}, "-L", v, "root")
		if r.Code != 1 || !strings.Contains(r.Stderr, "Invalid level, must be greater than 0.") || r.Stdout != "" {
			t.Errorf("-L %s: code %d, stdout %q, stderr %q", v, r.Code, r.Stdout, r.Stderr)
		}
	}
}

func TestMissingArgument(t *testing.T) {
	for _, opt := range []string{"L", "P", "I"} {
		r := bin.Run(t, testutil.Opts{}, "-"+opt)
		if r.Code != 1 || !strings.Contains(r.Stderr, "missing argument to -"+opt) {
			t.Errorf("-%s: code %d, stderr %q", opt, r.Code, r.Stderr)
		}
	}
}

func TestMissingArgumentCombined(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "-aL")
	if r.Code != 1 || !strings.Contains(r.Stderr, "missing argument to -L") {
		t.Errorf("-aL: code %d, stderr %q", r.Code, r.Stderr)
	}
}

func TestPatterns(t *testing.T) {
	dir := fixture(t)
	args := []string{"-P", "*.txt", "root"}
	r := run(t, dir, args...)
	// Directories are always shown; only files are filtered.
	check(t, args, r.Stdout, "root\n├── a.txt\n└── sub\n    └── deep\n        └── d.txt\n\n2 directories, 2 files\n")

	args = []string{"-P", "*.md|*.go", "root"}
	r = run(t, dir, args...)
	check(t, args, r.Stdout, "root\n├── B.md\n└── sub\n    ├── c.go\n    └── deep\n\n2 directories, 2 files\n")

	args = []string{"-I", "*.txt|deep", "root"}
	r = run(t, dir, args...)
	check(t, args, r.Stdout, "root\n├── B.md\n└── sub\n    └── c.go\n\n1 directory, 2 files\n")

	args = []string{"-Isub", "-P*.txt", "root"}
	r = run(t, dir, args...)
	check(t, args, r.Stdout, "root\n└── a.txt\n\n0 directories, 1 file\n")
}

func TestSorting(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "r/b", "")
	testutil.WriteFile(t, dir, "r/A", "")
	testutil.WriteFile(t, dir, "r/c", "")
	testutil.WriteFile(t, dir, "r/z/x", "")
	base := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	for i, n := range []string{"c", "A", "b", "z"} { // c oldest ... z newest
		mt := base.Add(time.Duration(i) * time.Hour)
		if err := os.Chtimes(filepath.Join(dir, "r", n), mt, mt); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		args []string
		want string
	}{
		{nil, "A b c z"},
		{[]string{"-r"}, "z c b A"},
		{[]string{"--dirsfirst"}, "z A b c"},
		{[]string{"--dirsfirst", "-r"}, "z c b A"},
		{[]string{"-t"}, "z b A c"},
		{[]string{"-t", "-r"}, "c A b z"},
	}
	for _, c := range cases {
		args := append(append([]string{"-L", "1", "-i", "--noreport"}, c.args...), "r")
		r := run(t, dir, args...)
		got := strings.Join(strings.Fields(strings.TrimPrefix(r.Stdout, "r\n")), " ")
		if got != c.want {
			t.Errorf("tree %q order = %q, want %q", args, got, c.want)
		}
	}
}

func TestNoReport(t *testing.T) {
	dir := fixture(t)
	r := run(t, dir, "--noreport", "root")
	if strings.Contains(r.Stdout, "directories") || strings.HasSuffix(r.Stdout, "\n\n") {
		t.Errorf("--noreport:\n%s", r.Stdout)
	}
}

func TestIgnoredOptions(t *testing.T) {
	dir := fixture(t)
	a := run(t, dir, "root").Stdout
	if b := run(t, dir, "-C", "-n", "root").Stdout; a != b {
		t.Errorf("-C -n changed output:\n%s", b)
	}
}

func TestMultipleRootsAndFiles(t *testing.T) {
	dir := fixture(t)
	args := []string{"--", "root/sub", "root/a.txt"}
	r := run(t, dir, args...)
	check(t, args, r.Stdout, "root/sub\n├── c.go\n└── deep\n    └── d.txt\nroot/a.txt\n\n1 directory, 2 files\n")
}

func TestWildcardRoots(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "p1/x", "")
	testutil.WriteFile(t, dir, "p2/y", "")
	testutil.WriteFile(t, dir, "q/z", "")
	args := []string{"p*"}
	r := run(t, dir, args...)
	check(t, args, r.Stdout, "p1\n└── x\np2\n└── y\n\n0 directories, 2 files\n")
}

func TestMissingRoot(t *testing.T) {
	dir := fixture(t)
	r := bin.Run(t, testutil.Opts{Dir: dir}, "nope", "root/sub")
	if r.Code != 2 || !strings.Contains(r.Stderr, "tree: nope [error opening dir]") {
		t.Errorf("missing root: code %d, stderr %q", r.Code, r.Stderr)
	}
	if !strings.HasPrefix(r.Stdout, "root/sub\n") || !strings.HasSuffix(r.Stdout, "1 directory, 2 files\n") {
		t.Errorf("missing root stdout:\n%s", r.Stdout)
	}
}

func TestHelpVersionAndBadOptions(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: tree") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || !strings.Contains(r.Stdout, "wintools") {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
	for _, bad := range []struct{ arg, msg string }{
		{"-x", "invalid option -- 'x'"},
		{"-ax", "invalid option -- 'x'"},
		{"--bogus", "unrecognized option '--bogus'"},
	} {
		r = bin.Run(t, testutil.Opts{}, bad.arg)
		if r.Code != 1 || !strings.Contains(r.Stderr, bad.msg) || !strings.Contains(r.Stderr, "Try 'tree --help'") || r.Stdout != "" {
			t.Errorf("%s: code %d, stdout %q, stderr %q", bad.arg, r.Code, r.Stdout, r.Stderr)
		}
	}
}

// ---- unit tests ----

func TestPlural(t *testing.T) {
	for n, want := range map[int]string{0: "files", 1: "file", 2: "files"} {
		if got := plural(n, "file", "files"); got != want {
			t.Errorf("plural(%d) = %q", n, got)
		}
	}
}

func TestHumanSize(t *testing.T) {
	cases := map[int64]string{
		0:              "0",
		1023:           "1023",
		1024:           "1.0K",
		1536:           "1.5K",
		10 * 1024:      "10K",
		1 << 20:        "1.0M",
		5 << 30:        "5.0G",
		200 << 40:      "200T",
		3 << 50:        "3.0P",
		int64(2) << 60: "2.0E",
	}
	for n, want := range cases {
		if got := humanSize(n); got != want {
			t.Errorf("humanSize(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestHumanSizeRoundingBoundary(t *testing.T) {
	if got := humanSize(10239); got != "10K" {
		t.Errorf("humanSize(10239) = %q, want 10K", got)
	}
}

func TestIsExec(t *testing.T) {
	for name, want := range map[string]bool{
		"a.exe": true, "A.EXE": true, "b.bat": true, "c.cmd": true, "d.com": true, "e.ps1": true,
		"f.txt": false, "exe": false, "g": false, "h.exe.txt": false,
	} {
		if got := isExec(name); got != want {
			t.Errorf("isExec(%q) = %v", name, got)
		}
	}
}

func TestMatchAny(t *testing.T) {
	cases := []struct {
		globs []string
		name  string
		want  bool
	}{
		{nil, "x", false},
		{[]string{"*.go"}, "a.go", true},
		{[]string{"*.go"}, "a.txt", false},
		{[]string{"*.md", "a?c"}, "abc", true},
		{[]string{"[ab]*"}, "c", false},
		{[]string{"["}, "[", false}, // malformed pattern never matches
	}
	for _, c := range cases {
		if got := matchAny(c.globs, c.name); got != c.want {
			t.Errorf("matchAny(%q, %q) = %v", c.globs, c.name, got)
		}
	}
}

type fakeInfo struct {
	name string
	size int64
	dir  bool
}

func (f fakeInfo) Name() string { return f.name }
func (f fakeInfo) Size() int64  { return f.size }
func (f fakeInfo) Mode() fs.FileMode {
	if f.dir {
		return fs.ModeDir | 0o777
	}
	return 0o666
}
func (f fakeInfo) ModTime() time.Time { return time.Time{} }
func (f fakeInfo) IsDir() bool        { return f.dir }
func (f fakeInfo) Sys() any           { return nil }

func TestLabel(t *testing.T) {
	file := fakeInfo{name: "x.exe", size: 2048}
	dir := fakeInfo{name: "d", dir: true}
	cases := []struct {
		name, path string
		fi         fs.FileInfo
		o          options
		want       string
	}{
		{"x.exe", `a\x.exe`, file, options{}, "x.exe"},
		{"x.exe", `a\x.exe`, file, options{fullPath: true}, "a/x.exe"},
		{"x.exe", `a\x.exe`, file, options{classify: true}, "x.exe*"},
		{"d", "d", dir, options{classify: true}, "d/"},
		{"x.exe", "x.exe", file, options{size: true}, "[ 2048]  x.exe"},
		{"x.exe", "x.exe", file, options{size: true, human: true}, "[ 2.0K]  x.exe"},
		{"x.exe", `p\x.exe`, file, options{size: true, fullPath: true, classify: true}, "[ 2048]  p/x.exe*"},
	}
	for _, c := range cases {
		if got := label(c.name, c.path, c.fi, c.o); got != c.want {
			t.Errorf("label(%q, %+v) = %q, want %q", c.name, c.o, got, c.want)
		}
	}
}

func TestWalkCounts(t *testing.T) {
	dir := fixture(t)
	var buf bytes.Buffer
	w := bufio.NewWriter(&buf)
	var c counts
	o := options{level: -1, branch: "+ ", last: "+ ", vert: "| ", blank: "  "}
	walk(w, filepath.Join(dir, "root"), "", 1, o, &c)
	w.Flush()
	if c.dirs != 2 || c.files != 4 {
		t.Errorf("counts = %+v, want 2 dirs 4 files", c)
	}
	want := "+ a.txt\n+ B.md\n+ sub\n  + c.go\n  + deep\n    + d.txt\n"
	if buf.String() != want {
		t.Errorf("walk output:\n%s", buf.String())
	}
}
