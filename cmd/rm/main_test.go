package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wintools/internal/testutil"
)

// SAFETY: every path these tests remove lives under a t.TempDir(). Root
// refusal is checked through the pure isRoot helper only; the binary is
// never invoked with a real drive root.

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("rm")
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
	for _, s := range []string{"Usage: rm", "--recursive", "--no-preserve-root", "--dir"} {
		if !strings.Contains(r.Stdout, s) {
			t.Errorf("--help missing %q", s)
		}
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	wantOK(t, r)
	if r.Stdout != "rm (wintools) 0.1\n" {
		t.Errorf("--version = %q", r.Stdout)
	}
}

func TestUsageErrors(t *testing.T) {
	d := tempDir(t)
	a := testutil.WriteFile(t, d, "a", "x")
	for _, tc := range []struct {
		args []string
		msg  string
	}{
		{nil, "rm: missing operand"},
		{[]string{"-z", "a"}, "invalid option -- 'z'"},
		{[]string{"--bogus", "a"}, "unrecognized option '--bogus'"},
	} {
		r := bin.Run(t, testutil.Opts{Dir: d}, tc.args...)
		wantFail(t, r, tc.msg)
		if !strings.Contains(r.Stderr, "Try 'rm --help'") {
			t.Errorf("%q: no help hint: %q", tc.args, r.Stderr)
		}
	}
	if !testutil.Exists(a) {
		t.Error("a removed by usage error")
	}
	// -f with no operands is silently fine.
	r := bin.Run(t, testutil.Opts{Dir: d}, "-f")
	if r.Code != 0 || r.Stderr != "" {
		t.Errorf("rm -f: exit %d stderr %q", r.Code, r.Stderr)
	}
}

func TestRemoveFiles(t *testing.T) {
	d := tempDir(t)
	a := testutil.WriteFile(t, d, "a", "A")
	b := testutil.WriteFile(t, d, "b", "")
	keep := testutil.WriteFile(t, d, "keep", "K")
	r := bin.Run(t, testutil.Opts{Dir: d}, "a", "b")
	wantOK(t, r)
	if r.Stdout != "" || r.Stderr != "" {
		t.Errorf("output %q %q", r.Stdout, r.Stderr)
	}
	if testutil.Exists(a) || testutil.Exists(b) || !testutil.Exists(keep) {
		t.Error("wrong files removed")
	}
}

func TestNonexistent(t *testing.T) {
	d := tempDir(t)
	a := testutil.WriteFile(t, d, "a", "A")
	wantFail(t, bin.Run(t, testutil.Opts{Dir: d}, "nope", "a"), "rm: cannot remove 'nope': No such file or directory")
	if testutil.Exists(a) {
		t.Error("remaining operands should still be removed")
	}
	for _, flag := range []string{"-f", "--force"} {
		r := bin.Run(t, testutil.Opts{Dir: d}, flag, "nope")
		if r.Code != 0 || r.Stderr != "" {
			t.Errorf("%s nope: exit %d stderr %q", flag, r.Code, r.Stderr)
		}
	}
}

func TestReadOnlyFile(t *testing.T) {
	for _, args := range [][]string{{}, {"-f"}} {
		t.Run(strings.Join(args, ""), func(t *testing.T) {
			d := tempDir(t)
			a := testutil.WriteFile(t, d, "a", "A")
			makeReadOnly(t, a)
			r := bin.Run(t, testutil.Opts{Dir: d}, append(args, "a")...)
			wantOK(t, r)
			if r.Stderr != "" {
				t.Errorf("stderr %q (read-only files are removed without asking)", r.Stderr)
			}
			if testutil.Exists(a) {
				t.Error("read-only file not removed")
			}
		})
	}
}

func TestDirectoryWithoutRecursive(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "dir/f", "F")
	wantFail(t, bin.Run(t, testutil.Opts{Dir: d}, "dir"), "rm: cannot remove 'dir': Is a directory")
	if !testutil.Exists(filepath.Join(d, "dir", "f")) {
		t.Error("dir removed")
	}
}

func TestDirFlag(t *testing.T) {
	for _, flag := range []string{"-d", "--dir"} {
		t.Run(flag, func(t *testing.T) {
			d := tempDir(t)
			os.Mkdir(filepath.Join(d, "empty"), 0o755)
			testutil.WriteFile(t, d, "full/f", "F")
			wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, flag, "empty"))
			if testutil.Exists(filepath.Join(d, "empty")) {
				t.Error("empty dir not removed")
			}
			wantFail(t, bin.Run(t, testutil.Opts{Dir: d}, flag, "full"), "rm: cannot remove 'full': Directory not empty")
			if !testutil.Exists(filepath.Join(d, "full", "f")) {
				t.Error("full dir damaged")
			}
		})
	}
}

func TestRecursive(t *testing.T) {
	for _, flag := range []string{"-r", "-R", "--recursive"} {
		t.Run(flag, func(t *testing.T) {
			d := tempDir(t)
			testutil.WriteFile(t, d, "dir/a", "A")
			testutil.WriteFile(t, d, "dir/sub/b", "B")
			os.Mkdir(filepath.Join(d, "dir", "empty"), 0o755)
			keep := testutil.WriteFile(t, d, "keep", "K")
			wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, flag, "dir"))
			if testutil.Exists(filepath.Join(d, "dir")) || !testutil.Exists(keep) {
				t.Error("wrong result")
			}
		})
	}
}

func TestRecursiveForceReadOnlyContents(t *testing.T) {
	d := tempDir(t)
	f := testutil.WriteFile(t, d, "dir/sub/ro", "R")
	makeReadOnly(t, f)
	wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, "-rf", "dir"))
	if testutil.Exists(filepath.Join(d, "dir")) {
		t.Error("dir with read-only file not removed")
	}
}

func TestRefuseDotAndDotDot(t *testing.T) {
	// Run inside a nested temp dir so that even a failed refusal could only
	// touch temp content.
	d := tempDir(t)
	sentinel := testutil.WriteFile(t, d, "a/sentinel", "S")
	inner := testutil.WriteFile(t, d, "a/b/inner", "I")
	cwd := filepath.Join(d, "a", "b")
	for _, arg := range []string{".", "..", "./", "../", ".\\", "..\\"} {
		r := bin.Run(t, testutil.Opts{Dir: cwd}, "-rf", arg)
		wantFail(t, r, "rm: refusing to remove '.' or '..' directory: skipping '"+arg+"'")
		if !testutil.Exists(sentinel) || !testutil.Exists(inner) {
			t.Fatalf("rm -rf %q removed temp content", arg)
		}
	}
}

func TestRefuseTrailingDotDot(t *testing.T) {
	d := tempDir(t)
	f := testutil.WriteFile(t, d, "x/a/f", "F")
	r := bin.Run(t, testutil.Opts{Dir: d}, "-r", "x/a/..")
	wantFail(t, r, "refusing to remove '.' or '..' directory")
	if !testutil.Exists(f) {
		t.Error("x/a/.. removed its parent tree")
	}
}

func TestIsDotOperand(t *testing.T) {
	// Pure string checks: nothing is removed.
	for path, want := range map[string]bool{
		".": true, "..": true, "./": true, `..\`: true, "x/a/..": true, `x\a\.`: true,
		"x/a/../": true, "C:": true, "c:": true, "C:.": true, "C:..": true, `C:\x\..`: true,
		"x": false, "x/a": false, ".x": false, "..x": false, "x..": false, "a/.b": false,
		`C:\`: false, "C:/": false, "C:x": false, `C:\x`: false, "": false,
	} {
		if got := isDotOperand(path); got != want {
			t.Errorf("isDotOperand(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestPreserveRootFlagsAccepted(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "x/f", "F")
	testutil.WriteFile(t, d, "y/f", "F")
	wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, "-r", "--preserve-root", "x"))
	wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, "-r", "--no-preserve-root", "y"))
	if testutil.Exists(filepath.Join(d, "x")) || testutil.Exists(filepath.Join(d, "y")) {
		t.Error("dirs not removed")
	}
}

func TestVerbose(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "A")
	testutil.WriteFile(t, d, "dir/f", "F")
	r := bin.Run(t, testutil.Opts{Dir: d}, "-v", "a")
	wantOK(t, r)
	if r.Stdout != "removed 'a'\n" {
		t.Errorf("stdout %q", r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: d}, "--verbose", "-r", "dir")
	wantOK(t, r)
	want := "removed '" + filepath.Join("dir", "f") + "'\nremoved directory 'dir'\n"
	if r.Stdout != want {
		t.Errorf("stdout %q, want %q", r.Stdout, want)
	}
}

func TestInteractiveFile(t *testing.T) {
	for _, tc := range []struct {
		in      string
		removed bool
	}{
		{"y\n", true}, {"Y\n", true}, {"n\n", false}, {"", false},
	} {
		d := tempDir(t)
		a := testutil.WriteFile(t, d, "a", "A")
		e := testutil.WriteFile(t, d, "e", "")
		r := bin.Run(t, testutil.Opts{Dir: d, Stdin: tc.in + tc.in}, "-i", "a", "e")
		wantOK(t, r)
		if !strings.Contains(r.Stderr, "rm: remove regular file 'a'? ") ||
			!strings.Contains(r.Stderr, "rm: remove regular empty file 'e'? ") {
			t.Errorf("prompts %q", r.Stderr)
		}
		if testutil.Exists(a) == tc.removed || testutil.Exists(e) == tc.removed {
			t.Errorf("input %q: a exists %v", tc.in, testutil.Exists(a))
		}
	}
}

func TestInteractiveRecursive(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "dir/f", "F")
	// Decline descending: everything stays.
	r := bin.Run(t, testutil.Opts{Dir: d, Stdin: "n\n"}, "-ri", "dir")
	wantOK(t, r)
	if !strings.Contains(r.Stderr, "rm: descend into directory 'dir'? ") || !testutil.Exists(filepath.Join(d, "dir", "f")) {
		t.Errorf("decline descend: %q", r.Stderr)
	}
	// Descend, keep file: directory stays.
	r = bin.Run(t, testutil.Opts{Dir: d, Stdin: "y\nn\n"}, "-ri", "dir")
	wantOK(t, r)
	if !testutil.Exists(filepath.Join(d, "dir", "f")) {
		t.Error("file removed despite 'n'")
	}
	if strings.Contains(r.Stderr, "remove directory") {
		t.Errorf("should not offer to remove non-empty dir: %q", r.Stderr)
	}
	// Accept everything.
	r = bin.Run(t, testutil.Opts{Dir: d, Stdin: "y\ny\ny\n"}, "-ri", "dir")
	wantOK(t, r)
	for _, p := range []string{"descend into directory 'dir'?", "remove regular file '" + filepath.Join("dir", "f") + "'?", "remove directory 'dir'?"} {
		if !strings.Contains(r.Stderr, p) {
			t.Errorf("missing prompt %q in %q", p, r.Stderr)
		}
	}
	if testutil.Exists(filepath.Join(d, "dir")) {
		t.Error("dir not removed")
	}
}

func TestForceAndInteractiveOrder(t *testing.T) {
	d := tempDir(t)
	a := testutil.WriteFile(t, d, "a", "A")
	// -if: the later -f wins, no prompt.
	r := bin.Run(t, testutil.Opts{Dir: d}, "-if", "a")
	wantOK(t, r)
	if r.Stderr != "" || testutil.Exists(a) {
		t.Errorf("-if: stderr %q", r.Stderr)
	}
	// -fi: the later -i wins, prompts.
	b := testutil.WriteFile(t, d, "b", "B")
	r = bin.Run(t, testutil.Opts{Dir: d, Stdin: "n\n"}, "-fi", "b")
	wantOK(t, r)
	if !strings.Contains(r.Stderr, "remove regular file 'b'?") || !testutil.Exists(b) {
		t.Errorf("-fi: stderr %q", r.Stderr)
	}
}

func TestWildcardsAndDoubleDash(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "x1.txt", "1")
	testutil.WriteFile(t, d, "x2.txt", "2")
	keep := testutil.WriteFile(t, d, "y.log", "y")
	wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, "*.txt"))
	if testutil.Exists(filepath.Join(d, "x1.txt")) || testutil.Exists(filepath.Join(d, "x2.txt")) || !testutil.Exists(keep) {
		t.Error("wildcard removal wrong")
	}
	dash := testutil.WriteFile(t, d, "-f", "D")
	wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, "--", "-f"))
	if testutil.Exists(dash) {
		t.Error("file '-f' not removed after --")
	}
}

func TestSymlinkRemovedNotTarget(t *testing.T) {
	d := tempDir(t)
	target := testutil.WriteFile(t, d, "dir/f", "F")
	if err := os.Symlink(filepath.Join(d, "dir"), filepath.Join(d, "link")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	wantOK(t, bin.Run(t, testutil.Opts{Dir: d}, "-r", "link"))
	if testutil.Exists(filepath.Join(d, "link")) || !testutil.Exists(target) {
		t.Error("rm -r link should remove only the link")
	}
}

// --- direct unit tests of helpers ---

func TestIsRoot(t *testing.T) {
	d := tempDir(t)
	for _, tc := range []struct {
		path string
		want bool
	}{
		{`C:\`, true},
		{`C:/`, true},
		{`D:\`, true},
		{`\`, true},
		{`/`, true},
		{`\\server\share\`, true},
		{`C:\Windows`, false},
		{`C:\Windows\..\Users`, false},
		{d, false},
		{filepath.Join(d, "x"), false},
	} {
		if got := isRoot(tc.path); got != tc.want {
			t.Errorf("isRoot(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestKind(t *testing.T) {
	d := tempDir(t)
	full := testutil.WriteFile(t, d, "full", "x")
	empty := testutil.WriteFile(t, d, "empty", "")
	for p, want := range map[string]string{full: "regular file", empty: "regular empty file"} {
		fi, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		if got := kind(fi); got != want {
			t.Errorf("kind(%s) = %q, want %q", filepath.Base(p), got, want)
		}
	}
	t.Run("symlink", func(t *testing.T) {
		link := filepath.Join(d, "link")
		if err := os.Symlink(full, link); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		fi, _ := os.Lstat(link)
		if got := kind(fi); got != "symbolic link" {
			t.Errorf("kind(link) = %q", got)
		}
	})
}

func TestRemovePathHelper(t *testing.T) {
	d := tempDir(t)
	f := testutil.WriteFile(t, d, "f", "F")
	if ok, removed := removePath(f, options{}); !ok || !removed || testutil.Exists(f) {
		t.Errorf("file: ok=%v removed=%v", ok, removed)
	}
	missing := filepath.Join(d, "missing")
	if ok, removed := removePath(missing, options{force: true}); !ok || removed {
		t.Errorf("missing -f: ok=%v removed=%v", ok, removed)
	}
	if ok, _ := removePath(missing, options{}); ok {
		t.Error("missing without -f should fail")
	}
	testutil.WriteFile(t, d, "dir/sub/x", "X")
	dir := filepath.Join(d, "dir")
	if ok, _ := removePath(dir, options{}); ok || !testutil.Exists(dir) {
		t.Error("dir without -r should fail")
	}
	if ok, _ := removePath(dir, options{dir: true}); ok || !testutil.Exists(dir) {
		t.Error("non-empty dir with -d should fail")
	}
	ro := testutil.WriteFile(t, d, "dir/ro", "R")
	makeReadOnly(t, ro)
	if ok, removed := removePath(dir, options{recursive: true}); !ok || !removed || testutil.Exists(dir) {
		t.Errorf("recursive: ok=%v removed=%v", ok, removed)
	}
}

func TestRemoveDirEntry(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "full/x", "X")
	if err := removeDirEntry(filepath.Join(d, "full")); err == nil || err.Error() != "Directory not empty" {
		t.Errorf("err = %v", err)
	}
	os.Mkdir(filepath.Join(d, "empty"), 0o755)
	if err := removeDirEntry(filepath.Join(d, "empty")); err != nil || testutil.Exists(filepath.Join(d, "empty")) {
		t.Errorf("empty: %v", err)
	}
}
