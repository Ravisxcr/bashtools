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
	bin = testutil.MustBuild("rmdir")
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

func mkdirs(t *testing.T, base string, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if err := os.MkdirAll(filepath.Join(base, filepath.FromSlash(p)), 0o755); err != nil {
			t.Fatal(err)
		}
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
	for _, s := range []string{"Usage: rmdir", "--ignore-fail-on-non-empty", "--parents", "--verbose"} {
		if !strings.Contains(r.Stdout, s) {
			t.Errorf("--help missing %q", s)
		}
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	wantOK(t, r)
	if r.Stdout != "rmdir (wintools) 0.1\n" {
		t.Errorf("--version = %q", r.Stdout)
	}
}

func TestUsageErrors(t *testing.T) {
	d := tempDir(t)
	mkdirs(t, d, "a")
	for _, tc := range []struct {
		args []string
		msg  string
	}{
		{nil, "rmdir: missing operand"},
		{[]string{"-z", "a"}, "invalid option -- 'z'"},
		{[]string{"--bogus", "a"}, "unrecognized option '--bogus'"},
	} {
		r := bin.Run(t, testutil.Opts{Dir: d}, tc.args...)
		wantFail(t, r, tc.msg)
		if !strings.Contains(r.Stderr, "Try 'rmdir --help'") {
			t.Errorf("%q: no help hint: %q", tc.args, r.Stderr)
		}
	}
	if !testutil.Exists(filepath.Join(d, "a")) {
		t.Error("a removed by usage error")
	}
}

func TestRemoveEmpty(t *testing.T) {
	d := tempDir(t)
	mkdirs(t, d, "a", "b", "keep")
	r := bin.Run(t, testutil.Opts{Dir: d}, "a", "b")
	wantOK(t, r)
	if r.Stdout != "" || r.Stderr != "" {
		t.Errorf("output %q %q", r.Stdout, r.Stderr)
	}
	if testutil.Exists(filepath.Join(d, "a")) || testutil.Exists(filepath.Join(d, "b")) || !testutil.Exists(filepath.Join(d, "keep")) {
		t.Error("wrong result")
	}
}

func TestErrors(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "full/f", "F")
	testutil.WriteFile(t, d, "file", "F")
	mkdirs(t, d, "empty")
	r := bin.Run(t, testutil.Opts{Dir: d}, "full", "file", "nope", "empty")
	wantFail(t, r, "rmdir: failed to remove 'full': Directory not empty")
	for _, m := range []string{
		"rmdir: failed to remove 'file': Not a directory",
		"rmdir: failed to remove 'nope': No such file or directory",
	} {
		if !strings.Contains(r.Stderr, m) {
			t.Errorf("stderr lacks %q: %q", m, r.Stderr)
		}
	}
	if !testutil.Exists(filepath.Join(d, "full", "f")) || !testutil.Exists(filepath.Join(d, "file")) {
		t.Error("non-empty dir or file removed")
	}
	if testutil.Exists(filepath.Join(d, "empty")) {
		t.Error("later empty operand should still be removed")
	}
}

func TestIgnoreFailOnNonEmpty(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "full/f", "F")
	r := bin.Run(t, testutil.Opts{Dir: d}, "--ignore-fail-on-non-empty", "full")
	if r.Code != 0 || r.Stderr != "" {
		t.Errorf("exit %d stderr %q", r.Code, r.Stderr)
	}
	if !testutil.Exists(filepath.Join(d, "full", "f")) {
		t.Error("full removed")
	}
	// Other failures are still reported.
	wantFail(t, bin.Run(t, testutil.Opts{Dir: d}, "--ignore-fail-on-non-empty", "nope"), "No such file or directory")
}

func TestParents(t *testing.T) {
	for _, flag := range []string{"-p", "--parents"} {
		t.Run(flag, func(t *testing.T) {
			d := tempDir(t)
			mkdirs(t, d, "a/b/c")
			wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, flag, "a/b/c"))
			if testutil.Exists(filepath.Join(d, "a")) {
				t.Error("a not removed")
			}
		})
	}
	// Trailing separator and backslashes.
	d := tempDir(t)
	mkdirs(t, d, "x/y")
	wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, "-p", `x\y\`))
	if testutil.Exists(filepath.Join(d, "x")) {
		t.Error("x not removed")
	}
}

func TestParentsStopsAtNonEmpty(t *testing.T) {
	d := tempDir(t)
	mkdirs(t, d, "a/b/c")
	testutil.WriteFile(t, d, "a/keep", "K")
	r := bin.Run(t, testutil.Opts{Dir: d}, "-p", "a/b/c")
	wantFail(t, r, "rmdir: failed to remove 'a': Directory not empty")
	if testutil.Exists(filepath.Join(d, "a", "b")) {
		t.Error("a/b should be removed")
	}
	if !testutil.Exists(filepath.Join(d, "a", "keep")) {
		t.Error("a/keep removed")
	}
	mkdirs(t, d, "a/b/c")
	r = bin.Run(t, testutil.Opts{Dir: d}, "-p", "--ignore-fail-on-non-empty", "a/b/c")
	if r.Code != 0 || r.Stderr != "" {
		t.Errorf("exit %d stderr %q", r.Code, r.Stderr)
	}
	if testutil.Exists(filepath.Join(d, "a", "b")) || !testutil.Exists(filepath.Join(d, "a", "keep")) {
		t.Error("wrong result with --ignore-fail-on-non-empty")
	}
}

func TestVerbose(t *testing.T) {
	d := tempDir(t)
	mkdirs(t, d, "a/b", "c")
	r := bin.Run(t, testutil.Opts{Dir: d}, "-v", "c")
	wantOK(t, r)
	if r.Stdout != "rmdir: removing directory, 'c'\n" {
		t.Errorf("stdout %q", r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: d}, "--verbose", "-p", "a/b")
	wantOK(t, r)
	if want := "rmdir: removing directory, 'a/b'\nrmdir: removing directory, 'a'\n"; r.Stdout != want {
		t.Errorf("stdout %q, want %q", r.Stdout, want)
	}
	r = bin.Run(t, testutil.Opts{Dir: d}, "-pv", "nope")
	if r.Stdout != "rmdir: removing directory, 'nope'\n" || r.Code != 1 {
		t.Errorf("-pv nope: %q %d", r.Stdout, r.Code)
	}
}

func TestDoubleDash(t *testing.T) {
	d := tempDir(t)
	mkdirs(t, d, "-p")
	wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, "--", "-p"))
	if testutil.Exists(filepath.Join(d, "-p")) {
		t.Error("dir '-p' not removed")
	}
}

// --- direct unit tests of helpers ---

func TestRemoveHelper(t *testing.T) {
	d := tempDir(t)
	mkdirs(t, d, "empty")
	f := testutil.WriteFile(t, d, "full/f", "F")
	for _, tc := range []struct {
		path, want string
	}{
		{filepath.Join(d, "full"), "Directory not empty"},
		{f, "Not a directory"},
		{filepath.Join(d, "missing"), "No such file or directory"},
	} {
		if err := remove(tc.path); err == nil || err.Error() != tc.want {
			t.Errorf("remove(%s) = %v, want %q", filepath.Base(tc.path), err, tc.want)
		}
	}
	if err := remove(filepath.Join(d, "full")); err != errNotEmpty {
		t.Error("non-empty error should be errNotEmpty")
	}
	if err := remove(filepath.Join(d, "empty")); err != nil || testutil.Exists(filepath.Join(d, "empty")) {
		t.Errorf("remove empty: %v", err)
	}
	if !testutil.Exists(f) {
		t.Error("file removed")
	}
}

func TestRemoveDirHelper(t *testing.T) {
	// The temp root holds a file, so the -p walk always stops inside it.
	d := tempDir(t)
	testutil.WriteFile(t, d, "anchor", "A")
	mkdirs(t, d, "a/b/c", "x")
	if !removeDir(filepath.Join(d, "x"), options{}) || testutil.Exists(filepath.Join(d, "x")) {
		t.Error("plain removeDir failed")
	}
	// Parents: removes c, b, a, then fails on the non-empty temp root.
	if removeDir(filepath.Join(d, "a", "b", "c"), options{parents: true}) {
		t.Error("expected failure at non-empty temp root")
	}
	if testutil.Exists(filepath.Join(d, "a")) || !testutil.Exists(filepath.Join(d, "anchor")) {
		t.Error("wrong result")
	}
	mkdirs(t, d, "a/b/c")
	if !removeDir(filepath.Join(d, "a", "b", "c"), options{parents: true, ignoreNonEmpty: true}) {
		t.Error("ignoreNonEmpty should make the walk succeed")
	}
	if testutil.Exists(filepath.Join(d, "a")) || !testutil.Exists(d) {
		t.Error("wrong result with ignoreNonEmpty")
	}
}
