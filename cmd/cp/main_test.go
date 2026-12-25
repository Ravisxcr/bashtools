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
	bin = testutil.MustBuild("cp")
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

func mtime(t *testing.T, path string) time.Time {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.ModTime()
}

// makeReadOnly sets the read-only attribute and restores it on cleanup.
func makeReadOnly(t *testing.T, path string) {
	t.Helper()
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(path, 0o666) })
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
	for _, s := range []string{"Usage: cp", "--no-clobber", "--target-directory", "--update"} {
		if !strings.Contains(r.Stdout, s) {
			t.Errorf("--help missing %q", s)
		}
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	wantOK(t, r)
	if r.Stdout != "cp (wintools) 0.1\n" {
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
		if !strings.Contains(r.Stderr, "Try 'cp --help'") {
			t.Errorf("%q: stderr lacks help hint: %q", tc.args, r.Stderr)
		}
	}
}

func TestCopyFile(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "hello")
	r := bin.Run(t, testutil.Opts{Dir: d}, "a", "b")
	wantOK(t, r)
	if r.Stdout != "" || r.Stderr != "" {
		t.Errorf("unexpected output %q %q", r.Stdout, r.Stderr)
	}
	if got := testutil.ReadFile(t, filepath.Join(d, "b")); got != "hello" {
		t.Errorf("b = %q", got)
	}
	if got := testutil.ReadFile(t, filepath.Join(d, "a")); got != "hello" {
		t.Errorf("source changed: %q", got)
	}
}

func TestCopyOverwritesByDefault(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "new")
	testutil.WriteFile(t, d, "b", "old content that is longer")
	wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, "a", "b"))
	if got := testutil.ReadFile(t, filepath.Join(d, "b")); got != "new" {
		t.Errorf("b = %q, want truncated overwrite", got)
	}
}

func TestCopyIntoDirectory(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "A")
	testutil.WriteFile(t, d, "b", "B")
	os.Mkdir(filepath.Join(d, "dst"), 0o755)
	wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, "a", "b", "dst"))
	if testutil.ReadFile(t, filepath.Join(d, "dst", "a")) != "A" || testutil.ReadFile(t, filepath.Join(d, "dst", "b")) != "B" {
		t.Error("files not copied into dst")
	}
}

func TestMultipleSourcesNonDirTarget(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "A")
	testutil.WriteFile(t, d, "b", "B")
	wantFail(t, bin.Run(t, testutil.Opts{Dir: d}, "a", "b", "c"), "target 'c': Not a directory")
	if testutil.Exists(filepath.Join(d, "c")) {
		t.Error("c should not be created")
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
		if !testutil.Exists(filepath.Join(d, "dst", n)) {
			t.Errorf("%s not copied", n)
		}
	}
	if testutil.Exists(filepath.Join(d, "dst", "y.log")) {
		t.Error("y.log should not be copied")
	}
}

func TestDoubleDashEndsOptions(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "-v", "dash")
	r := bin.Run(t, testutil.Opts{Dir: d}, "--", "-v", "out")
	wantOK(t, r)
	if r.Stdout != "" {
		t.Errorf("-v after -- treated as option: %q", r.Stdout)
	}
	if testutil.ReadFile(t, filepath.Join(d, "out")) != "dash" {
		t.Error("out not copied")
	}
}

func TestNonexistentSource(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "A")
	os.Mkdir(filepath.Join(d, "dst"), 0o755)
	r := bin.Run(t, testutil.Opts{Dir: d}, "nope", "a", "dst")
	wantFail(t, r, "cp: cannot stat 'nope': No such file or directory")
	if !testutil.Exists(filepath.Join(d, "dst", "a")) {
		t.Error("remaining sources should still be copied")
	}
}

func TestDestParentMissing(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "A")
	wantFail(t, bin.Run(t, testutil.Opts{Dir: d}, "a", filepath.Join("nodir", "b")),
		"cannot create regular file '"+filepath.Join("nodir", "b")+"': No such file or directory")
}

func TestSameFile(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "A")
	wantFail(t, bin.Run(t, testutil.Opts{Dir: d}, "a", "a"), "'a' and 'a' are the same file")
	wantFail(t, bin.Run(t, testutil.Opts{Dir: d}, "a", "."), "are the same file")
	if testutil.ReadFile(t, filepath.Join(d, "a")) != "A" {
		t.Error("a was clobbered")
	}
}

func TestDirectoryWithoutRecursive(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "src/f", "F")
	wantFail(t, bin.Run(t, testutil.Opts{Dir: d}, "src", "dst"), "-r not specified; omitting directory 'src'")
	if testutil.Exists(filepath.Join(d, "dst")) {
		t.Error("dst should not exist")
	}
}

func TestRecursiveCopy(t *testing.T) {
	for _, flag := range []string{"-r", "-R", "--recursive"} {
		t.Run(flag, func(t *testing.T) {
			d := tempDir(t)
			testutil.WriteFile(t, d, "src/f", "F")
			testutil.WriteFile(t, d, "src/sub/g", "G")
			os.Mkdir(filepath.Join(d, "src", "empty"), 0o755)
			wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, flag, "src", "dst"))
			if testutil.ReadFile(t, filepath.Join(d, "dst", "f")) != "F" ||
				testutil.ReadFile(t, filepath.Join(d, "dst", "sub", "g")) != "G" {
				t.Error("tree not copied")
			}
			if fi, err := os.Stat(filepath.Join(d, "dst", "empty")); err != nil || !fi.IsDir() {
				t.Error("empty subdir not copied")
			}
			if !testutil.Exists(filepath.Join(d, "src", "sub", "g")) {
				t.Error("source removed")
			}
		})
	}
}

func TestRecursiveIntoExistingDir(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "src/f", "F")
	os.Mkdir(filepath.Join(d, "dst"), 0o755)
	// Trailing separator on the source must not change the destination name.
	wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, "-r", "src"+string(filepath.Separator), "dst"))
	if testutil.ReadFile(t, filepath.Join(d, "dst", "src", "f")) != "F" {
		t.Error("src not copied into dst/src")
	}
}

func TestCopyDirIntoItself(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "a/f", "F")
	r := bin.Run(t, testutil.Opts{Dir: d}, "-r", "a", "a")
	wantFail(t, r, "cannot copy a directory, 'a', into itself, '"+filepath.Join("a", "a")+"'")
	r = bin.Run(t, testutil.Opts{Dir: d}, "-r", "a", filepath.Join("a", "sub"))
	wantFail(t, r, "into itself")
	if testutil.Exists(filepath.Join(d, "a", "a")) || testutil.Exists(filepath.Join(d, "a", "sub")) {
		t.Error("nothing should be created inside a")
	}
	// A sibling sharing the prefix is not "inside".
	wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, "-r", "a", "ab"))
	if testutil.ReadFile(t, filepath.Join(d, "ab", "f")) != "F" {
		t.Error("a not copied to ab")
	}
}

func TestFileOntoDirectory(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "A")
	os.MkdirAll(filepath.Join(d, "dst", "a"), 0o755)
	// dst is a dir, so the target becomes dst/a, which is a directory.
	wantFail(t, bin.Run(t, testutil.Opts{Dir: d}, "a", "dst"),
		"cannot overwrite directory '"+filepath.Join("dst", "a")+"' with non-directory")
	// -T makes dst itself the target.
	wantFail(t, bin.Run(t, testutil.Opts{Dir: d}, "-T", "a", "dst"), "cannot overwrite directory 'dst' with non-directory")
}

func TestDirectoryOntoFile(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "src/f", "F")
	testutil.WriteFile(t, d, "dst", "file")
	wantFail(t, bin.Run(t, testutil.Opts{Dir: d}, "-r", "src", "dst"), "cannot overwrite non-directory 'dst' with directory 'src'")
	if testutil.ReadFile(t, filepath.Join(d, "dst")) != "file" {
		t.Error("dst changed")
	}
}

func TestNoClobber(t *testing.T) {
	for _, args := range [][]string{{"-n"}, {"--no-clobber"}, {"-fn"}, {"-in"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			d := tempDir(t)
			testutil.WriteFile(t, d, "a", "new")
			testutil.WriteFile(t, d, "b", "old")
			r := bin.Run(t, testutil.Opts{Dir: d, Stdin: "y\n"}, append(append([]string{}, args...), "a", "b")...)
			wantOK(t, r)
			if r.Stderr != "" {
				t.Errorf("unexpected stderr %q", r.Stderr)
			}
			if testutil.ReadFile(t, filepath.Join(d, "b")) != "old" {
				t.Error("b was overwritten")
			}
			// A missing destination is still created.
			wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, append(append([]string{}, args...), "a", "c")...))
			if testutil.ReadFile(t, filepath.Join(d, "c")) != "new" {
				t.Error("c not created")
			}
		})
	}
}

func TestForceOverridesNoClobber(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "new")
	testutil.WriteFile(t, d, "b", "old")
	wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, "-nf", "a", "b"))
	if testutil.ReadFile(t, filepath.Join(d, "b")) != "new" {
		t.Error("-nf: later -f should win")
	}
}

func TestForceReadOnlyDest(t *testing.T) {
	for _, flag := range []string{"-f", "--force"} {
		t.Run(flag, func(t *testing.T) {
			d := tempDir(t)
			testutil.WriteFile(t, d, "a", "new")
			b := testutil.WriteFile(t, d, "b", "old")
			makeReadOnly(t, b)
			wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, flag, "a", "b"))
			if testutil.ReadFile(t, b) != "new" {
				t.Error("read-only b not replaced with -f")
			}
		})
	}
}

func TestReadOnlyDestWithoutForce(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "new")
	b := testutil.WriteFile(t, d, "b", "old")
	makeReadOnly(t, b)
	wantFail(t, bin.Run(t, testutil.Opts{Dir: d}, "a", "b"), "cannot create regular file 'b'")
	if testutil.ReadFile(t, b) != "old" {
		t.Error("b changed")
	}
}

func TestInteractive(t *testing.T) {
	for _, tc := range []struct {
		flag, in, want string
	}{
		{"-i", "y\n", "new"},
		{"-i", "Yes\n", "new"},
		{"--interactive", "y\n", "new"},
		{"-i", "n\n", "old"},
		{"-i", "\n", "old"},
		{"-i", "", "old"},
		{"-ni", "y\n", "new"}, // later -i overrides -n
	} {
		t.Run(tc.flag+" "+strings.TrimSpace(tc.in), func(t *testing.T) {
			d := tempDir(t)
			testutil.WriteFile(t, d, "a", "new")
			testutil.WriteFile(t, d, "b", "old")
			r := bin.Run(t, testutil.Opts{Dir: d, Stdin: tc.in}, tc.flag, "a", "b")
			wantOK(t, r)
			if !strings.Contains(r.Stderr, "cp: overwrite 'b'? ") {
				t.Errorf("no prompt: %q", r.Stderr)
			}
			if got := testutil.ReadFile(t, filepath.Join(d, "b")); got != tc.want {
				t.Errorf("b = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestInteractiveNoPromptWhenDestMissing(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "new")
	r := bin.Run(t, testutil.Opts{Dir: d}, "-i", "a", "b")
	wantOK(t, r)
	if r.Stderr != "" {
		t.Errorf("unexpected prompt %q", r.Stderr)
	}
	if testutil.ReadFile(t, filepath.Join(d, "b")) != "new" {
		t.Error("b not created")
	}
}

func TestUpdate(t *testing.T) {
	old := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	newer := time.Now().Add(-1 * time.Hour).Truncate(time.Second)
	for _, tc := range []struct {
		name         string
		srcT, dstT   time.Time
		flag, expect string
	}{
		{"src newer", newer, old, "-u", "src"},
		{"src older", old, newer, "-u", "dst"},
		{"same time", old, old, "--update", "dst"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := tempDir(t)
			a := testutil.WriteFile(t, d, "a", "src")
			b := testutil.WriteFile(t, d, "b", "dst")
			setMtime(t, a, tc.srcT)
			setMtime(t, b, tc.dstT)
			wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, tc.flag, "a", "b"))
			if got := testutil.ReadFile(t, b); got != tc.expect {
				t.Errorf("b = %q, want %q", got, tc.expect)
			}
		})
	}
	// Missing destination is always copied.
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "src")
	wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, "-u", "a", "b"))
	if !testutil.Exists(filepath.Join(d, "b")) {
		t.Error("-u did not create missing b")
	}
}

func TestPreserve(t *testing.T) {
	mt := time.Date(2020, 3, 4, 5, 6, 7, 0, time.UTC)
	for _, flag := range []string{"-p", "--preserve"} {
		t.Run(flag, func(t *testing.T) {
			d := tempDir(t)
			a := testutil.WriteFile(t, d, "a", "A")
			setMtime(t, a, mt)
			wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, flag, "a", "b"))
			if got := mtime(t, filepath.Join(d, "b")); !got.Equal(mt) {
				t.Errorf("mtime %v, want %v", got, mt)
			}
		})
	}
	// Without -p the copy gets a fresh mtime.
	d := tempDir(t)
	a := testutil.WriteFile(t, d, "a", "A")
	setMtime(t, a, mt)
	wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, "a", "b"))
	if mtime(t, filepath.Join(d, "b")).Equal(mt) {
		t.Error("mtime preserved without -p")
	}
}

func TestPreserveRecursive(t *testing.T) {
	d := tempDir(t)
	f := testutil.WriteFile(t, d, "src/sub/f", "F")
	mtF := time.Date(2019, 1, 1, 0, 0, 0, 0, time.UTC)
	mtSub := time.Date(2018, 1, 1, 0, 0, 0, 0, time.UTC)
	mtSrc := time.Date(2017, 1, 1, 0, 0, 0, 0, time.UTC)
	setMtime(t, f, mtF)
	setMtime(t, filepath.Join(d, "src", "sub"), mtSub)
	setMtime(t, filepath.Join(d, "src"), mtSrc)
	wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, "-rp", "src", "dst"))
	for p, want := range map[string]time.Time{
		filepath.Join("dst", "sub", "f"): mtF,
		filepath.Join("dst", "sub"):      mtSub,
		"dst":                            mtSrc,
	} {
		if got := mtime(t, filepath.Join(d, p)); !got.Equal(want) {
			t.Errorf("%s mtime %v, want %v", p, got, want)
		}
	}
}

func TestVerbose(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "A")
	r := bin.Run(t, testutil.Opts{Dir: d}, "-v", "a", "b")
	wantOK(t, r)
	if r.Stdout != "'a' -> 'b'\n" {
		t.Errorf("stdout %q", r.Stdout)
	}
	testutil.WriteFile(t, d, "src/f", "F")
	r = bin.Run(t, testutil.Opts{Dir: d}, "--verbose", "-r", "src", "dst")
	wantOK(t, r)
	want := "'src' -> 'dst'\n'" + filepath.Join("src", "f") + "' -> '" + filepath.Join("dst", "f") + "'\n"
	if r.Stdout != want {
		t.Errorf("stdout %q, want %q", r.Stdout, want)
	}
	// Skipped copies are not reported.
	r = bin.Run(t, testutil.Opts{Dir: d}, "-vn", "a", "b")
	if r.Stdout != "" {
		t.Errorf("-vn printed %q", r.Stdout)
	}
}

func TestTargetDirectory(t *testing.T) {
	for _, args := range [][]string{
		{"-t", "dst", "a", "b"},
		{"-tdst", "a", "b"},
		{"--target-directory=dst", "a", "b"},
		{"--target-directory", "dst", "a", "b"},
		{"a", "b", "-t", "dst"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			d := tempDir(t)
			testutil.WriteFile(t, d, "a", "A")
			testutil.WriteFile(t, d, "b", "B")
			os.Mkdir(filepath.Join(d, "dst"), 0o755)
			wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, args...))
			if testutil.ReadFile(t, filepath.Join(d, "dst", "a")) != "A" || testutil.ReadFile(t, filepath.Join(d, "dst", "b")) != "B" {
				t.Error("files not copied into dst")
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
	if testutil.Exists(filepath.Join(d, "dst", "a")) {
		t.Error("nothing should be copied")
	}
}

func TestNoTargetDirectory(t *testing.T) {
	for _, flag := range []string{"-T", "--no-target-directory"} {
		t.Run(flag, func(t *testing.T) {
			d := tempDir(t)
			testutil.WriteFile(t, d, "src/f", "F")
			testutil.WriteFile(t, d, "dst/old", "O")
			// -rT merges src's contents into dst instead of creating dst/src.
			wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, "-r", flag, "src", "dst"))
			if testutil.ReadFile(t, filepath.Join(d, "dst", "f")) != "F" {
				t.Error("dst/f missing")
			}
			if !testutil.Exists(filepath.Join(d, "dst", "old")) {
				t.Error("dst/old removed")
			}
			if testutil.Exists(filepath.Join(d, "dst", "src")) {
				t.Error("dst/src should not exist with -T")
			}
		})
	}
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "A")
	testutil.WriteFile(t, d, "b", "B")
	wantFail(t, bin.Run(t, testutil.Opts{Dir: d}, "-T", "a", "b", "c"), "target 'c': Not a directory")
}

func TestPartialFailureInTree(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "src/a", "A")
	testutil.WriteFile(t, d, "src/b", "B")
	os.MkdirAll(filepath.Join(d, "dst", "a"), 0o755) // blocks src/a
	r := bin.Run(t, testutil.Opts{Dir: d}, "-rT", "src", "dst")
	wantFail(t, r, "cannot overwrite directory '"+filepath.Join("dst", "a")+"' with non-directory")
	if strings.Contains(r.Stderr, "reported") {
		t.Errorf("internal sentinel leaked: %q", r.Stderr)
	}
	if testutil.ReadFile(t, filepath.Join(d, "dst", "b")) != "B" {
		t.Error("other entries should still be copied")
	}
}

// --- direct unit tests of helpers ---

func TestCopyPathHelper(t *testing.T) {
	d := tempDir(t)
	src := testutil.WriteFile(t, d, "s", "S")
	dst := filepath.Join(d, "d")
	if err := copyPath(src, dst, options{}); err != nil {
		t.Fatal(err)
	}
	if testutil.ReadFile(t, dst) != "S" {
		t.Error("copy failed")
	}
	if err := copyPath(filepath.Join(d, "missing"), dst, options{}); err == nil ||
		!strings.Contains(err.Error(), "No such file or directory") {
		t.Errorf("missing source: %v", err)
	}
	os.Mkdir(filepath.Join(d, "dir"), 0o755)
	if err := copyPath(filepath.Join(d, "dir"), filepath.Join(d, "dir2"), options{}); err == nil ||
		!strings.Contains(err.Error(), "-r not specified") {
		t.Errorf("dir without -r: %v", err)
	}
	if err := copyPath(src, src, options{}); err == nil || !strings.Contains(err.Error(), "same file") {
		t.Errorf("same file: %v", err)
	}
}

func TestCopyFileHelper(t *testing.T) {
	d := tempDir(t)
	src := testutil.WriteFile(t, d, "s", "content")
	mt := time.Date(2021, 6, 7, 8, 9, 10, 0, time.UTC)
	setMtime(t, src, mt)
	si, _ := os.Stat(src)
	dst := filepath.Join(d, "d")
	if err := copyFile(src, dst, si, options{preserve: true}); err != nil {
		t.Fatal(err)
	}
	if testutil.ReadFile(t, dst) != "content" || !mtime(t, dst).Equal(mt) {
		t.Error("content or mtime wrong")
	}
	ro := testutil.WriteFile(t, d, "ro", "old")
	makeReadOnly(t, ro)
	if err := copyFile(src, ro, si, options{}); err == nil {
		t.Error("expected error writing read-only dest without force")
	}
	if err := copyFile(src, ro, si, options{force: true}); err != nil {
		t.Errorf("force: %v", err)
	}
	if testutil.ReadFile(t, ro) != "content" {
		t.Error("force did not replace read-only dest")
	}
}

func TestCopyDirHelper(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "src/x/y", "Y")
	src := filepath.Join(d, "src")
	si, _ := os.Stat(src)
	if err := copyDir(src, filepath.Join(d, "out"), si, options{recursive: true}); err != nil {
		t.Fatal(err)
	}
	if testutil.ReadFile(t, filepath.Join(d, "out", "x", "y")) != "Y" {
		t.Error("tree not copied")
	}
	if err := copyDir(src, filepath.Join(src, "x", "deeper"), si, options{recursive: true}); err == nil ||
		!strings.Contains(err.Error(), "into itself") {
		t.Errorf("into itself: %v", err)
	}
	if testutil.Exists(filepath.Join(src, "x", "deeper")) {
		t.Error("created dir inside source")
	}
	f := testutil.WriteFile(t, d, "file", "F")
	if err := copyDir(src, f, si, options{recursive: true}); err == nil ||
		!strings.Contains(err.Error(), "cannot overwrite non-directory") {
		t.Errorf("onto file: %v", err)
	}
}

func TestReason(t *testing.T) {
	_, err := os.Open(filepath.Join(tempDir(t), "missing"))
	if got := reason(err); got != "No such file or directory" {
		t.Errorf("reason = %q", got)
	}
}
