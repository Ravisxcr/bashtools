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
	bin = testutil.MustBuild("mkdir")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

// tempDir returns a temp dir with symlinks/short names resolved. Any
// read-only directories made inside it are made writable again on cleanup.
func tempDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		filepath.Walk(d, func(p string, fi os.FileInfo, err error) error {
			if err == nil {
				os.Chmod(p, 0o777)
			}
			return nil
		})
	})
	return d
}

func isDir(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

func writable(t *testing.T, path string) bool {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()&0o200 != 0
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
	for _, s := range []string{"Usage: mkdir", "--mode=MODE", "--parents", "--verbose"} {
		if !strings.Contains(r.Stdout, s) {
			t.Errorf("--help missing %q", s)
		}
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	wantOK(t, r)
	if r.Stdout != "mkdir (wintools) 0.1\n" {
		t.Errorf("--version = %q", r.Stdout)
	}
}

func TestUsageErrors(t *testing.T) {
	d := tempDir(t)
	for _, tc := range []struct {
		args []string
		msg  string
	}{
		{nil, "mkdir: missing operand"},
		{[]string{"-z", "a"}, "invalid option -- 'z'"},
		{[]string{"--bogus", "a"}, "unrecognized option '--bogus'"},
		{[]string{"a", "-m"}, "option requires an argument -- 'm'"},
		{[]string{"a", "--mode"}, "option '--mode' requires an argument"},
	} {
		r := bin.Run(t, testutil.Opts{Dir: d}, tc.args...)
		wantFail(t, r, tc.msg)
		if !strings.Contains(r.Stderr, "Try 'mkdir --help'") {
			t.Errorf("%q: no help hint: %q", tc.args, r.Stderr)
		}
	}
	if testutil.Exists(filepath.Join(d, "a")) {
		t.Error("a created despite usage error")
	}
}

func TestInvalidMode(t *testing.T) {
	d := tempDir(t)
	for _, m := range []string{"9", "abc", "10000", "-1", "u+w", ""} {
		r := bin.Run(t, testutil.Opts{Dir: d}, "--mode="+m, "a")
		wantFail(t, r, "mkdir: invalid mode '"+m+"'")
	}
	wantFail(t, bin.Run(t, testutil.Opts{Dir: d}, "-m", "8", "a"), "invalid mode '8'")
	if testutil.Exists(filepath.Join(d, "a")) {
		t.Error("a created despite invalid mode")
	}
}

func TestCreate(t *testing.T) {
	d := tempDir(t)
	r := bin.Run(t, testutil.Opts{Dir: d}, "a", "b")
	wantOK(t, r)
	if r.Stdout != "" || r.Stderr != "" {
		t.Errorf("output %q %q", r.Stdout, r.Stderr)
	}
	if !isDir(filepath.Join(d, "a")) || !isDir(filepath.Join(d, "b")) {
		t.Error("dirs not created")
	}
	if !writable(t, filepath.Join(d, "a")) {
		t.Error("default dir should be writable")
	}
}

func TestExisting(t *testing.T) {
	d := tempDir(t)
	os.Mkdir(filepath.Join(d, "a"), 0o755)
	testutil.WriteFile(t, d, "f", "F")
	r := bin.Run(t, testutil.Opts{Dir: d}, "a", "f", "new")
	wantFail(t, r, "mkdir: cannot create directory 'a': File exists")
	if !strings.Contains(r.Stderr, "mkdir: cannot create directory 'f': File exists") {
		t.Errorf("stderr %q", r.Stderr)
	}
	if !isDir(filepath.Join(d, "new")) {
		t.Error("later operand should still be created")
	}
	if testutil.ReadFile(t, filepath.Join(d, "f")) != "F" {
		t.Error("file changed")
	}
}

func TestMissingParent(t *testing.T) {
	d := tempDir(t)
	r := bin.Run(t, testutil.Opts{Dir: d}, "a/b")
	wantFail(t, r, "mkdir: cannot create directory 'a/b'")
	if testutil.Exists(filepath.Join(d, "a")) {
		t.Error("parent created without -p")
	}
}

func TestMissingParentMessage(t *testing.T) {
	d := tempDir(t)
	wantFail(t, bin.Run(t, testutil.Opts{Dir: d}, "a/b"), "cannot create directory 'a/b': No such file or directory")
}

func TestParents(t *testing.T) {
	for _, flag := range []string{"-p", "--parents"} {
		t.Run(flag, func(t *testing.T) {
			d := tempDir(t)
			wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, flag, "a/b/c", `x\y`))
			if !isDir(filepath.Join(d, "a", "b", "c")) || !isDir(filepath.Join(d, "x", "y")) {
				t.Error("tree not created")
			}
			// Existing paths are not an error with -p.
			r := bin.Run(t, testutil.Opts{Dir: d}, flag, "a/b/c", "a", "a/b/c/")
			if r.Code != 0 || r.Stderr != "" {
				t.Errorf("existing with -p: exit %d stderr %q", r.Code, r.Stderr)
			}
		})
	}
}

func TestParentsThroughFile(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "f", "F")
	wantFail(t, bin.Run(t, testutil.Opts{Dir: d}, "-p", "f/sub"), "mkdir: cannot create directory 'f/sub': Not a directory")
	wantFail(t, bin.Run(t, testutil.Opts{Dir: d}, "-p", "f"), "cannot create directory 'f': Not a directory")
	if testutil.ReadFile(t, filepath.Join(d, "f")) != "F" {
		t.Error("file changed")
	}
}

func TestParentsWithDotDot(t *testing.T) {
	d := tempDir(t)
	os.Mkdir(filepath.Join(d, "base"), 0o755)
	wantOK(t, bin.Run(t, testutil.Opts{Dir: filepath.Join(d, "base")}, "-p", "../sib/x"))
	if !isDir(filepath.Join(d, "sib", "x")) {
		t.Error("../sib/x not created")
	}
}

func TestVerbose(t *testing.T) {
	d := tempDir(t)
	r := bin.Run(t, testutil.Opts{Dir: d}, "-v", "a")
	wantOK(t, r)
	if r.Stdout != "mkdir: created directory 'a'\n" {
		t.Errorf("stdout %q", r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: d}, "--verbose", "-p", "a/b/c")
	wantOK(t, r)
	want := "mkdir: created directory '" + filepath.Join("a", "b") + "'\nmkdir: created directory '" + filepath.Join("a", "b", "c") + "'\n"
	if r.Stdout != want {
		t.Errorf("stdout %q, want %q", r.Stdout, want)
	}
	// Nothing created, nothing printed.
	if r = bin.Run(t, testutil.Opts{Dir: d}, "-pv", "a"); r.Stdout != "" {
		t.Errorf("-pv existing printed %q", r.Stdout)
	}
}

func TestMode(t *testing.T) {
	for _, tc := range []struct {
		args     []string
		writable bool
	}{
		{[]string{"-m", "555"}, false},
		{[]string{"-m555"}, false},
		{[]string{"--mode=0500"}, false},
		{[]string{"--mode", "444"}, false},
		{[]string{"-m", "755"}, true},
		{[]string{"-m", "0700"}, true},
		{[]string{"-pm", "555"}, false},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			d := tempDir(t)
			wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, append(tc.args, "a")...))
			if !isDir(filepath.Join(d, "a")) {
				t.Fatal("a not created")
			}
			if got := writable(t, filepath.Join(d, "a")); got != tc.writable {
				t.Errorf("writable = %v, want %v", got, tc.writable)
			}
		})
	}
}

func TestModeAppliesOnlyToLeafWithParents(t *testing.T) {
	d := tempDir(t)
	wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, "-p", "-m", "555", "a/b"))
	if writable(t, filepath.Join(d, "a", "b")) {
		t.Error("leaf should be read-only")
	}
	if !writable(t, filepath.Join(d, "a")) {
		t.Error("parent should keep default (writable) mode")
	}
}

func TestDoubleDash(t *testing.T) {
	d := tempDir(t)
	wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, "--", "-p"))
	if !isDir(filepath.Join(d, "-p")) {
		t.Error("dir '-p' not created")
	}
}

// --- direct unit tests of helpers ---

func TestParseModeValid(t *testing.T) {
	for in, want := range map[string]os.FileMode{
		"755": 0o755, "0555": 0o555, "0": 0, "7777": 0o777, "1777": 0o777,
	} {
		if got := parseMode(in); got != want {
			t.Errorf("parseMode(%q) = %o, want %o", in, got, want)
		}
	}
}

func TestMakeDirHelper(t *testing.T) {
	d := tempDir(t)
	o := options{mode: 0o777}
	if err := makeDir(filepath.Join(d, "a"), o); err != nil {
		t.Fatal(err)
	}
	if err := makeDir(filepath.Join(d, "a"), o); err == nil || !strings.HasSuffix(err.Error(), "File exists") {
		t.Errorf("existing: %v", err)
	}
	if err := makeDir(filepath.Join(d, "x", "y"), o); err == nil {
		t.Error("missing parent without -p should fail")
	}
	o.parents = true
	if err := makeDir(filepath.Join(d, "x", "y", "z"), o); err != nil || !isDir(filepath.Join(d, "x", "y", "z")) {
		t.Errorf("-p: %v", err)
	}
	if err := makeDir(filepath.Join(d, "x", "y"), o); err != nil {
		t.Errorf("-p existing: %v", err)
	}
	f := testutil.WriteFile(t, d, "f", "F")
	if err := makeDir(filepath.Join(f, "sub"), o); err == nil || !strings.HasSuffix(err.Error(), "Not a directory") {
		t.Errorf("through file: %v", err)
	}
	ro := options{mode: 0o555}
	if err := makeDir(filepath.Join(d, "ro"), ro); err != nil {
		t.Fatal(err)
	}
	if writable(t, filepath.Join(d, "ro")) {
		t.Error("mode 555 should make dir read-only")
	}
}
