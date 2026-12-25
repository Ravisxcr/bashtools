package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("mv")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

// tempDir returns a temp dir with symlinks/short names resolved.
func tempDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func setMtime(t *testing.T, path string, mt time.Time) {
	t.Helper()
	if err := os.Chtimes(path, mt, mt); err != nil {
		t.Fatal(err)
	}
}

func wantOK(t *testing.T, r testutil.Result) {
	t.Helper()
	if r.Code != 0 {
		t.Fatalf("exit %d, stderr %q", r.Code, r.Stderr)
	}
}

func wantFail(t *testing.T, r testutil.Result, msg string) {
	t.Helper()
	if r.Code != 1 {
		t.Errorf("exit %d, want 1 (stderr %q)", r.Code, r.Stderr)
	}
	if !strings.Contains(r.Stderr, msg) {
		t.Errorf("stderr %q does not contain %q", r.Stderr, msg)
	}
}

func TestHelpAndVersion(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	wantOK(t, r)
	for _, s := range []string{"Usage: mv", "--no-clobber", "--target-directory", "--update"} {
		if !strings.Contains(r.Stdout, s) {
			t.Errorf("--help missing %q", s)
		}
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	wantOK(t, r)
	if r.Stdout != "mv (wintools) 0.1\n" {
		t.Errorf("--version = %q", r.Stdout)
	}
}

func TestUsageErrors(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "x")
	tests := []struct {
		args []string
		msg  string
	}{
		{nil, "missing file operand"},
		{[]string{"a"}, "missing destination file operand after 'a'"},
		{[]string{"-z", "a", "b"}, "invalid option -- 'z'"},
		{[]string{"--bogus", "a", "b"}, "unrecognized option '--bogus'"},
		{[]string{"a", "-t"}, "option requires an argument -- 't'"},
		{[]string{"a", "--target-directory"}, "option requires an argument -- 'target-directory'"},
		{[]string{"-t", "."}, "missing file operand"},
	}
	for _, tc := range tests {
		r := bin.Run(t, testutil.Opts{Dir: d}, tc.args...)
		wantFail(t, r, tc.msg)
		if !strings.Contains(r.Stderr, "Try 'mv --help'") {
			t.Errorf("%q: stderr lacks help hint: %q", tc.args, r.Stderr)
		}
	}
	if !testutil.Exists(filepath.Join(d, "a")) {
		t.Error("a must not be moved by a usage error")
	}
}

func TestRenameFile(t *testing.T) {
	d := tempDir(t)
	a := testutil.WriteFile(t, d, "a", "hello")
	mt := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	setMtime(t, a, mt)
	r := bin.Run(t, testutil.Opts{Dir: d}, "a", "b")
	wantOK(t, r)
	if r.Stdout != "" || r.Stderr != "" {
		t.Errorf("unexpected output %q %q", r.Stdout, r.Stderr)
	}
	if testutil.Exists(a) {
		t.Error("a still exists")
	}
	b := filepath.Join(d, "b")
	if testutil.ReadFile(t, b) != "hello" {
		t.Error("b content wrong")
	}
	if fi, _ := os.Stat(b); !fi.ModTime().Equal(mt) {
		t.Errorf("mtime not kept: %v", fi.ModTime())
	}
}

func TestRenameDir(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "src/sub/f", "F")
	wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, "src", "dst"))
	if testutil.Exists(filepath.Join(d, "src")) {
		t.Error("src still exists")
	}
	if testutil.ReadFile(t, filepath.Join(d, "dst", "sub", "f")) != "F" {
		t.Error("tree not moved")
	}
}

func TestOverwriteByDefault(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "new")
	testutil.WriteFile(t, d, "b", "old")
	wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, "a", "b"))
	if testutil.Exists(filepath.Join(d, "a")) || testutil.ReadFile(t, filepath.Join(d, "b")) != "new" {
		t.Error("b not replaced")
	}
}

func TestOverwriteReadOnlyDest(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "new")
	b := testutil.WriteFile(t, d, "b", "old")
	os.Chmod(b, 0o444)
	t.Cleanup(func() { os.Chmod(b, 0o666) })
	r := bin.Run(t, testutil.Opts{Dir: d}, "-f", "a", "b")
	wantOK(t, r)
	if testutil.ReadFile(t, b) != "new" {
		t.Error("read-only b not replaced")
	}
}

func TestMoveIntoDirectory(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "A")
	testutil.WriteFile(t, d, "sub/b", "B")
	os.Mkdir(filepath.Join(d, "dst"), 0o755)
	wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, "a", "sub", "dst"))
	if testutil.ReadFile(t, filepath.Join(d, "dst", "a")) != "A" || testutil.ReadFile(t, filepath.Join(d, "dst", "sub", "b")) != "B" {
		t.Error("not moved into dst")
	}
	if testutil.Exists(filepath.Join(d, "a")) || testutil.Exists(filepath.Join(d, "sub")) {
		t.Error("sources remain")
	}
}

func TestMultipleSourcesNonDirTarget(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "A")
	testutil.WriteFile(t, d, "b", "B")
	wantFail(t, bin.Run(t, testutil.Opts{Dir: d}, "a", "b", "c"), "target 'c': Not a directory")
	if !testutil.Exists(filepath.Join(d, "a")) || !testutil.Exists(filepath.Join(d, "b")) {
		t.Error("sources moved")
	}
}

func TestWildcards(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "x1.txt", "1")
	testutil.WriteFile(t, d, "x2.txt", "2")
	testutil.WriteFile(t, d, "y.log", "y")
	os.Mkdir(filepath.Join(d, "dst"), 0o755)
	wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, "*.txt", "dst"))
	for _, n := range []string{"x1.txt", "x2.txt"} {
		if !testutil.Exists(filepath.Join(d, "dst", n)) || testutil.Exists(filepath.Join(d, n)) {
			t.Errorf("%s not moved", n)
		}
	}
	if !testutil.Exists(filepath.Join(d, "y.log")) {
		t.Error("y.log should stay")
	}
}

func TestDoubleDash(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "-v", "dash")
	r := bin.Run(t, testutil.Opts{Dir: d}, "--", "-v", "out")
	wantOK(t, r)
	if r.Stdout != "" || testutil.ReadFile(t, filepath.Join(d, "out")) != "dash" {
		t.Errorf("-- not honoured: %q", r.Stdout)
	}
}

func TestNonexistentSource(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "A")
	os.Mkdir(filepath.Join(d, "dst"), 0o755)
	wantFail(t, bin.Run(t, testutil.Opts{Dir: d}, "nope", "a", "dst"), "mv: cannot stat 'nope': No such file or directory")
	if !testutil.Exists(filepath.Join(d, "dst", "a")) {
		t.Error("remaining sources should still be moved")
	}
}

func TestSameFile(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "A")
	os.Mkdir(filepath.Join(d, "dir"), 0o755)
	if err := os.Link(filepath.Join(d, "a"), filepath.Join(d, "hard")); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	wantFail(t, bin.Run(t, testutil.Opts{Dir: d}, "a", "hard"), "'a' and 'hard' are the same file")
	if testutil.ReadFile(t, filepath.Join(d, "a")) != "A" || !testutil.Exists(filepath.Join(d, "hard")) {
		t.Error("files changed")
	}
}

func TestCaseOnlyRename(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "foo", "F")
	wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, "foo", "FOO"))
	ents, _ := os.ReadDir(d)
	if len(ents) != 1 || ents[0].Name() != "FOO" {
		t.Errorf("entries after case rename: %v", ents)
	}
}

func TestCaseOnlyRenameDir(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "foo/f", "F")
	r := bin.Run(t, testutil.Opts{Dir: d}, "-v", "foo", "FOO")
	wantOK(t, r)
	if r.Stdout != "renamed 'foo' -> 'FOO'\n" {
		t.Errorf("verbose output %q", r.Stdout)
	}
	ents, _ := os.ReadDir(d)
	if len(ents) != 1 || ents[0].Name() != "FOO" {
		t.Fatalf("entries after case rename: %v", ents)
	}
	if testutil.ReadFile(t, filepath.Join(d, "FOO", "f")) != "F" {
		t.Error("contents lost")
	}
	// Moving a directory into a differently-cased path of itself is still refused.
	wantFail(t, bin.Run(t, testutil.Opts{Dir: d}, "-t", "foo", "FOO"), "to a subdirectory of itself")
}

func TestCaseOnlyRenameHelper(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "foo", "")
	testutil.WriteFile(t, d, "bar", "")
	foo := filepath.Join(d, "foo")
	for _, c := range []struct {
		src, dst string
		want     bool
	}{
		{foo, filepath.Join(d, "FOO"), true},
		{foo, filepath.Join(d, "Foo"), true},
		{foo, foo, false},
		{foo, foo + string(filepath.Separator), false},
		{foo, filepath.Join(d, "bar"), false},
		{foo, filepath.Join(d, "missing"), false},
	} {
		if got := caseOnlyRename(c.src, c.dst); got != c.want {
			t.Errorf("caseOnlyRename(%q, %q) = %v, want %v", c.src, c.dst, got, c.want)
		}
	}
}

func TestMoveDirIntoItself(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "a/f", "F")
	wantFail(t, bin.Run(t, testutil.Opts{Dir: d}, "a", "a"),
		"cannot move 'a' to a subdirectory of itself, '"+filepath.Join("a", "a")+"'")
	wantFail(t, bin.Run(t, testutil.Opts{Dir: d}, "a", filepath.Join("a", "sub")), "to a subdirectory of itself")
	if testutil.ReadFile(t, filepath.Join(d, "a", "f")) != "F" {
		t.Error("a damaged")
	}
	if testutil.Exists(filepath.Join(d, "a", "a")) || testutil.Exists(filepath.Join(d, "a", "sub")) {
		t.Error("something created inside a")
	}
	// Prefix-sharing sibling is fine.
	wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, "a", "ab"))
	if testutil.ReadFile(t, filepath.Join(d, "ab", "f")) != "F" {
		t.Error("a not moved to ab")
	}
}

func TestMoveDirIntoItsOwnExistingSubdirT(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "a/f", "F")
	os.Mkdir(filepath.Join(d, "a", "sub"), 0o755)
	wantFail(t, bin.Run(t, testutil.Opts{Dir: d}, "-T", "a", filepath.Join("a", "sub")), "to a subdirectory of itself")
	if !testutil.Exists(filepath.Join(d, "a", "sub")) {
		t.Error("a/sub was removed by a failed mv")
	}
}

func TestFileOntoDirectory(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "A")
	os.MkdirAll(filepath.Join(d, "dst", "a"), 0o755)
	wantFail(t, bin.Run(t, testutil.Opts{Dir: d}, "a", "dst"),
		"cannot overwrite directory '"+filepath.Join("dst", "a")+"' with non-directory")
	wantFail(t, bin.Run(t, testutil.Opts{Dir: d}, "-T", "a", "dst"), "cannot overwrite directory 'dst' with non-directory")
	if !testutil.Exists(filepath.Join(d, "a")) {
		t.Error("a moved")
	}
}

func TestDirectoryOntoFile(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "src/f", "F")
	testutil.WriteFile(t, d, "dst", "file")
	wantFail(t, bin.Run(t, testutil.Opts{Dir: d}, "src", "dst"), "cannot overwrite non-directory 'dst' with directory 'src'")
	if testutil.ReadFile(t, filepath.Join(d, "dst")) != "file" || !testutil.Exists(filepath.Join(d, "src", "f")) {
		t.Error("files changed")
	}
}

func TestDirOntoDirT(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "src/f", "F")
	os.Mkdir(filepath.Join(d, "empty"), 0o755)
	testutil.WriteFile(t, d, "full/x", "X")
	// Empty destination directory is replaced.
	wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, "-T", "src", "empty"))
	if testutil.ReadFile(t, filepath.Join(d, "empty", "f")) != "F" || testutil.Exists(filepath.Join(d, "src")) {
		t.Error("src did not replace empty dir")
	}
	// Non-empty destination directory is an error.
	wantFail(t, bin.Run(t, testutil.Opts{Dir: d}, "--no-target-directory", "empty", "full"),
		"cannot move 'empty' to 'full': Directory not empty")
	if !testutil.Exists(filepath.Join(d, "full", "x")) || !testutil.Exists(filepath.Join(d, "empty", "f")) {
		t.Error("files changed")
	}
}

func TestNoTargetDirectoryMultiple(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "A")
	testutil.WriteFile(t, d, "b", "B")
	os.Mkdir(filepath.Join(d, "dst"), 0o755)
	wantFail(t, bin.Run(t, testutil.Opts{Dir: d}, "-T", "a", "b", "dst"), "target 'dst': Not a directory")
}

func TestNoClobber(t *testing.T) {
	for _, flag := range []string{"-n", "--no-clobber", "-in", "-fn"} {
		t.Run(flag, func(t *testing.T) {
			d := tempDir(t)
			testutil.WriteFile(t, d, "a", "new")
			testutil.WriteFile(t, d, "b", "old")
			r := bin.Run(t, testutil.Opts{Dir: d, Stdin: "y\n"}, flag, "a", "b")
			wantOK(t, r)
			if r.Stderr != "" {
				t.Errorf("stderr %q", r.Stderr)
			}
			if testutil.ReadFile(t, filepath.Join(d, "b")) != "old" || !testutil.Exists(filepath.Join(d, "a")) {
				t.Error("b overwritten or a moved")
			}
			wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, flag, "a", "c"))
			if testutil.ReadFile(t, filepath.Join(d, "c")) != "new" {
				t.Error("missing dest not created")
			}
		})
	}
}

func TestForceOverridesNoClobberAndInteractive(t *testing.T) {
	for _, flag := range []string{"-nf", "-if", "--interactive"} {
		t.Run(flag, func(t *testing.T) {
			d := tempDir(t)
			testutil.WriteFile(t, d, "a", "new")
			testutil.WriteFile(t, d, "b", "old")
			args := []string{flag, "a", "b"}
			if flag == "--interactive" {
				args = []string{flag, "--force", "a", "b"}
			}
			r := bin.Run(t, testutil.Opts{Dir: d}, args...)
			wantOK(t, r)
			if r.Stderr != "" {
				t.Errorf("unexpected prompt %q", r.Stderr)
			}
			if testutil.ReadFile(t, filepath.Join(d, "b")) != "new" {
				t.Error("b not overwritten")
			}
		})
	}
}

func TestInteractive(t *testing.T) {
	for _, tc := range []struct {
		flag, in string
		moved    bool
	}{
		{"-i", "y\n", true},
		{"--interactive", "yes\n", true},
		{"-i", "n\n", false},
		{"-i", "", false},
		{"-ni", "y\n", true},
	} {
		t.Run(tc.flag+" "+strings.TrimSpace(tc.in), func(t *testing.T) {
			d := tempDir(t)
			testutil.WriteFile(t, d, "a", "new")
			testutil.WriteFile(t, d, "b", "old")
			r := bin.Run(t, testutil.Opts{Dir: d, Stdin: tc.in}, tc.flag, "a", "b")
			wantOK(t, r)
			if !strings.Contains(r.Stderr, "mv: overwrite 'b'? ") {
				t.Errorf("no prompt: %q", r.Stderr)
			}
			b := testutil.ReadFile(t, filepath.Join(d, "b"))
			if tc.moved && (b != "new" || testutil.Exists(filepath.Join(d, "a"))) {
				t.Error("expected move")
			}
			if !tc.moved && (b != "old" || !testutil.Exists(filepath.Join(d, "a"))) {
				t.Error("expected no move")
			}
		})
	}
	// No prompt when the destination does not exist.
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "A")
	r := bin.Run(t, testutil.Opts{Dir: d}, "-i", "a", "b")
	wantOK(t, r)
	if r.Stderr != "" || !testutil.Exists(filepath.Join(d, "b")) {
		t.Errorf("stderr %q", r.Stderr)
	}
}

func TestUpdate(t *testing.T) {
	old := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	newer := time.Now().Add(-time.Hour).Truncate(time.Second)
	for _, tc := range []struct {
		name       string
		srcT, dstT time.Time
		flag       string
		moved      bool
	}{
		{"src newer", newer, old, "-u", true},
		{"src older", old, newer, "-u", false},
		{"same", old, old, "--update", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := tempDir(t)
			a := testutil.WriteFile(t, d, "a", "src")
			b := testutil.WriteFile(t, d, "b", "dst")
			setMtime(t, a, tc.srcT)
			setMtime(t, b, tc.dstT)
			wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, tc.flag, "a", "b"))
			want := "dst"
			if tc.moved {
				want = "src"
			}
			if got := testutil.ReadFile(t, b); got != want {
				t.Errorf("b = %q, want %q", got, want)
			}
			if testutil.Exists(a) == tc.moved {
				t.Errorf("a exists = %v", testutil.Exists(a))
			}
		})
	}
}

func TestVerbose(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "A")
	r := bin.Run(t, testutil.Opts{Dir: d}, "-v", "a", "b")
	wantOK(t, r)
	if r.Stdout != "renamed 'a' -> 'b'\n" {
		t.Errorf("stdout %q", r.Stdout)
	}
	os.Mkdir(filepath.Join(d, "dst"), 0o755)
	r = bin.Run(t, testutil.Opts{Dir: d}, "--verbose", "b", "dst")
	wantOK(t, r)
	if want := "renamed 'b' -> '" + filepath.Join("dst", "b") + "'\n"; r.Stdout != want {
		t.Errorf("stdout %q, want %q", r.Stdout, want)
	}
	testutil.WriteFile(t, d, "c", "C")
	testutil.WriteFile(t, d, "e", "E")
	if r = bin.Run(t, testutil.Opts{Dir: d}, "-vn", "c", "e"); r.Stdout != "" {
		t.Errorf("-vn printed %q", r.Stdout)
	}
}

func TestTargetDirectory(t *testing.T) {
	for _, args := range [][]string{
		{"-t", "dst", "a", "b"},
		{"-tdst", "a", "b"},
		{"--target-directory=dst", "a", "b"},
		{"--target-directory", "dst", "a", "b"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			d := tempDir(t)
			testutil.WriteFile(t, d, "a", "A")
			testutil.WriteFile(t, d, "b", "B")
			os.Mkdir(filepath.Join(d, "dst"), 0o755)
			wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, args...))
			if testutil.ReadFile(t, filepath.Join(d, "dst", "a")) != "A" || testutil.ReadFile(t, filepath.Join(d, "dst", "b")) != "B" {
				t.Error("not moved into dst")
			}
		})
	}
}

func TestTargetDirectoryErrors(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "A")
	testutil.WriteFile(t, d, "file", "F")
	os.Mkdir(filepath.Join(d, "dst"), 0o755)
	wantFail(t, bin.Run(t, testutil.Opts{Dir: d}, "-t", "nodir", "a"), "target 'nodir': Not a directory")
	wantFail(t, bin.Run(t, testutil.Opts{Dir: d}, "-t", "file", "a"), "target 'file': Not a directory")
	wantFail(t, bin.Run(t, testutil.Opts{Dir: d}, "-T", "-t", "dst", "a"), "cannot combine --target-directory and --no-target-directory")
	if !testutil.Exists(filepath.Join(d, "a")) {
		t.Error("a moved")
	}
}

// --- direct unit tests of helpers ---

func TestMoveHelper(t *testing.T) {
	d := tempDir(t)
	a := testutil.WriteFile(t, d, "a", "A")
	b := filepath.Join(d, "b")
	if err := move(a, b, options{}); err != nil {
		t.Fatal(err)
	}
	if testutil.Exists(a) || testutil.ReadFile(t, b) != "A" {
		t.Error("move failed")
	}
	if err := move(a, b, options{}); err == nil || !strings.Contains(err.Error(), "No such file or directory") {
		t.Errorf("missing src: %v", err)
	}
	c := testutil.WriteFile(t, d, "c", "C")
	if err := move(c, b, options{noClobber: true}); err != nil {
		t.Fatal(err)
	}
	if testutil.ReadFile(t, b) != "A" || !testutil.Exists(c) {
		t.Error("noClobber overwrote")
	}
	testutil.WriteFile(t, d, "dir/x", "X")
	if err := move(filepath.Join(d, "dir"), filepath.Join(d, "dir", "y"), options{}); err == nil ||
		!strings.Contains(err.Error(), "subdirectory of itself") {
		t.Errorf("into itself: %v", err)
	}
	if err := move(filepath.Join(d, "dir"), b, options{}); err == nil ||
		!strings.Contains(err.Error(), "cannot overwrite non-directory") {
		t.Errorf("dir onto file: %v", err)
	}
	if err := move(c, filepath.Join(d, "dir"), options{}); err == nil ||
		!strings.Contains(err.Error(), "cannot overwrite directory") {
		t.Errorf("file onto dir: %v", err)
	}
}

func TestCopyThenRemove(t *testing.T) {
	d := tempDir(t)
	src := testutil.WriteFile(t, d, "src", "payload")
	mt := time.Date(2019, 9, 9, 9, 9, 9, 0, time.UTC)
	setMtime(t, src, mt)
	si, _ := os.Stat(src)
	dst := filepath.Join(d, "dst")
	if err := copyThenRemove(src, dst, si); err != nil {
		t.Fatal(err)
	}
	if testutil.Exists(src) {
		t.Error("src not removed")
	}
	if testutil.ReadFile(t, dst) != "payload" {
		t.Error("content wrong")
	}
	if fi, _ := os.Stat(dst); !fi.ModTime().Equal(mt) {
		t.Errorf("mtime %v, want %v", fi.ModTime(), mt)
	}
	// Failure to create the destination leaves the source alone.
	src2 := testutil.WriteFile(t, d, "src2", "keep")
	si2, _ := os.Stat(src2)
	if err := copyThenRemove(src2, filepath.Join(d, "nodir", "x"), si2); err == nil {
		t.Error("expected error")
	}
	if testutil.ReadFile(t, src2) != "keep" {
		t.Error("src2 lost")
	}
}

func TestReason(t *testing.T) {
	d := tempDir(t)
	_, err := os.Open(filepath.Join(d, "missing"))
	if got := reason(err); got != "No such file or directory" {
		t.Errorf("reason = %q", got)
	}
	err = os.Rename(filepath.Join(d, "missing"), filepath.Join(d, "x"))
	if got := reason(err); got != "No such file or directory" {
		t.Errorf("link reason = %q", got)
	}
}
