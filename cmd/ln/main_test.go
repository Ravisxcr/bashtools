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
	bin = testutil.MustBuild("ln")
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

func sameFile(t *testing.T, a, b string) bool {
	t.Helper()
	fa, err := os.Stat(a)
	if err != nil {
		t.Fatalf("stat %s: %v", a, err)
	}
	fb, err := os.Stat(b)
	if err != nil {
		t.Fatalf("stat %s: %v", b, err)
	}
	return os.SameFile(fa, fb)
}

// requireSymlinks skips the test when the process cannot create symlinks.
func requireSymlinks(t *testing.T) {
	t.Helper()
	d := t.TempDir()
	if err := os.Symlink("x", filepath.Join(d, "probe")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}

// makeJunction creates an NTFS junction link -> target using ln itself.
func makeJunction(t *testing.T, target, link string) {
	t.Helper()
	r := bin.Run(t, testutil.Opts{}, "-s", "--junction", target, link)
	if r.Code != 0 {
		t.Skipf("junctions unavailable: %s", r.Stderr)
	}
}

func TestHardLinkDefault(t *testing.T) {
	d := tempDir(t)
	a := testutil.WriteFile(t, d, "a", "hello")
	r := bin.Run(t, testutil.Opts{Dir: d}, "a", "b")
	if r.Code != 0 || r.Stdout != "" || r.Stderr != "" {
		t.Fatalf("ln a b: code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	b := filepath.Join(d, "b")
	fi, err := os.Lstat(b)
	if err != nil || fi.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("b should be a regular file: %v %v", fi, err)
	}
	if !sameFile(t, a, b) {
		t.Error("a and b are not the same file")
	}
	// Writes through one name are visible through the other.
	if err := os.WriteFile(a, []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := testutil.ReadFile(t, b); got != "changed" {
		t.Errorf("b content %q", got)
	}
}

func TestSingleOperandLinksIntoCwd(t *testing.T) {
	src := tempDir(t)
	cwd := tempDir(t)
	a := testutil.WriteFile(t, src, "file.txt", "x")
	r := bin.Run(t, testutil.Opts{Dir: cwd}, a)
	if r.Code != 0 {
		t.Fatalf("code %d, stderr %q", r.Code, r.Stderr)
	}
	if !sameFile(t, a, filepath.Join(cwd, "file.txt")) {
		t.Error("link in cwd is not the same file")
	}
}

func TestLinkIntoDirectory(t *testing.T) {
	d := tempDir(t)
	a := testutil.WriteFile(t, d, "a", "1")
	b := testutil.WriteFile(t, d, "b", "2")
	if err := os.Mkdir(filepath.Join(d, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Two operands, last is a directory.
	r := bin.Run(t, testutil.Opts{Dir: d}, "a", "dir")
	if r.Code != 0 {
		t.Fatalf("ln a dir: code %d, %q", r.Code, r.Stderr)
	}
	if !sameFile(t, a, filepath.Join(d, "dir", "a")) {
		t.Error("dir/a not linked")
	}
	// Many operands.
	os.Remove(filepath.Join(d, "dir", "a"))
	r = bin.Run(t, testutil.Opts{Dir: d}, "a", "b", "dir")
	if r.Code != 0 {
		t.Fatalf("ln a b dir: code %d, %q", r.Code, r.Stderr)
	}
	if !sameFile(t, a, filepath.Join(d, "dir", "a")) || !sameFile(t, b, filepath.Join(d, "dir", "b")) {
		t.Error("dir/a or dir/b not linked")
	}
}

func TestMultipleOperandsLastNotDir(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "")
	testutil.WriteFile(t, d, "b", "")
	r := bin.Run(t, testutil.Opts{Dir: d}, "a", "b", "c")
	if r.Code != 1 || !strings.Contains(r.Stderr, "target 'c' is not a directory") {
		t.Errorf("code %d, stderr %q", r.Code, r.Stderr)
	}
	if testutil.Exists(filepath.Join(d, "c")) {
		t.Error("c was created")
	}
}

func TestTargetDirectoryOption(t *testing.T) {
	for _, form := range [][]string{
		{"-t", "dir", "a", "b"},
		{"-tdir", "a", "b"},
		{"--target-directory=dir", "a", "b"},
		{"--target-directory", "dir", "a", "b"},
		{"a", "-t", "dir", "b"},
	} {
		d := tempDir(t)
		a := testutil.WriteFile(t, d, "a", "")
		b := testutil.WriteFile(t, d, "b", "")
		os.Mkdir(filepath.Join(d, "dir"), 0o755)
		r := bin.Run(t, testutil.Opts{Dir: d}, form...)
		if r.Code != 0 {
			t.Errorf("ln %q: code %d, %q", form, r.Code, r.Stderr)
			continue
		}
		if !sameFile(t, a, filepath.Join(d, "dir", "a")) || !sameFile(t, b, filepath.Join(d, "dir", "b")) {
			t.Errorf("ln %q: links missing", form)
		}
	}
}

func TestTargetDirectoryErrors(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "")
	testutil.WriteFile(t, d, "notdir", "")
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"-t", "notdir", "a"}, "target 'notdir' is not a directory"},
		{[]string{"-t", "missing", "a"}, "target 'missing' is not a directory"},
		{[]string{"a", "-t"}, "option requires an argument -- 't'"},
		{[]string{"a", "--target-directory"}, "option '--target-directory' requires an argument"},
		{[]string{"-T", "-t", ".", "a"}, "cannot combine --target-directory and --no-target-directory"},
	}
	for _, c := range cases {
		r := bin.Run(t, testutil.Opts{Dir: d}, c.args...)
		if r.Code != 1 || !strings.Contains(r.Stderr, c.want) {
			t.Errorf("ln %q: code %d, stderr %q, want %q", c.args, r.Code, r.Stderr, c.want)
		}
	}
}

func TestNoTargetDirectory(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "")
	os.Mkdir(filepath.Join(d, "dir"), 0o755)

	// -T with an existing directory as LINK_NAME: no linking inside it.
	r := bin.Run(t, testutil.Opts{Dir: d}, "-T", "a", "dir")
	if r.Code != 1 || !strings.Contains(r.Stderr, "failed to create hard link 'dir': File exists") {
		t.Errorf("-T a dir: code %d, stderr %q", r.Code, r.Stderr)
	}
	if testutil.Exists(filepath.Join(d, "dir", "a")) {
		t.Error("-T linked into the directory")
	}

	// -T with a fresh name works.
	r = bin.Run(t, testutil.Opts{Dir: d}, "--no-target-directory", "a", "new")
	if r.Code != 0 || !sameFile(t, filepath.Join(d, "a"), filepath.Join(d, "new")) {
		t.Errorf("-T a new: code %d, stderr %q", r.Code, r.Stderr)
	}

	r = bin.Run(t, testutil.Opts{Dir: d}, "-T", "a")
	if r.Code != 1 || !strings.Contains(r.Stderr, "missing destination file operand after 'a'") {
		t.Errorf("-T a: code %d, stderr %q", r.Code, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Dir: d}, "-T", "a", "b", "c")
	if r.Code != 1 || !strings.Contains(r.Stderr, "extra operand 'c'") {
		t.Errorf("-T a b c: code %d, stderr %q", r.Code, r.Stderr)
	}
}

func TestForceDoesNotRemoveDirectory(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "")
	dir := filepath.Join(d, "dir")
	os.Mkdir(dir, 0o755)
	r := bin.Run(t, testutil.Opts{Dir: d}, "-Tf", "a", "dir")
	fi, err := os.Lstat(dir)
	if r.Code != 1 || err != nil || !fi.IsDir() {
		t.Errorf("-Tf a dir: code %d, stderr %q, dir still a directory: %v", r.Code, r.Stderr, err == nil && fi.IsDir())
	}
}

func TestExistingDestination(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "A")
	b := testutil.WriteFile(t, d, "b", "B")
	r := bin.Run(t, testutil.Opts{Dir: d}, "a", "b")
	if r.Code != 1 || !strings.Contains(r.Stderr, "ln: failed to create hard link 'b': File exists") {
		t.Errorf("code %d, stderr %q", r.Code, r.Stderr)
	}
	if got := testutil.ReadFile(t, b); got != "B" {
		t.Errorf("b was modified: %q", got)
	}
}

func TestForce(t *testing.T) {
	d := tempDir(t)
	a := testutil.WriteFile(t, d, "a", "A")
	b := filepath.Join(d, "b")
	for _, f := range []string{"-f", "--force"} {
		os.Remove(b)
		testutil.WriteFile(t, d, "b", "B")
		r := bin.Run(t, testutil.Opts{Dir: d}, f, "a", "b")
		if r.Code != 0 || r.Stderr != "" {
			t.Fatalf("%s: code %d, stderr %q", f, r.Code, r.Stderr)
		}
		if !sameFile(t, a, b) || testutil.ReadFile(t, b) != "A" {
			t.Errorf("%s: b not replaced by link to a", f)
		}
	}
}

func TestForceSameFile(t *testing.T) {
	d := tempDir(t)
	a := testutil.WriteFile(t, d, "a", "A")
	r := bin.Run(t, testutil.Opts{Dir: d}, "-f", "a", "a")
	if r.Code != 1 || !strings.Contains(r.Stderr, "'a' and 'a' are the same file") {
		t.Errorf("code %d, stderr %q", r.Code, r.Stderr)
	}
	if testutil.ReadFile(t, a) != "A" {
		t.Error("a lost")
	}
	// Existing hard link to the same file.
	bin.Run(t, testutil.Opts{Dir: d}, "a", "b")
	r = bin.Run(t, testutil.Opts{Dir: d}, "-f", "a", "b")
	if r.Code != 1 || !strings.Contains(r.Stderr, "are the same file") {
		t.Errorf("-f a b (same inode): code %d, stderr %q", r.Code, r.Stderr)
	}
	if !testutil.Exists(filepath.Join(d, "b")) {
		t.Error("b removed")
	}
}

func TestVerbose(t *testing.T) {
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "")
	r := bin.Run(t, testutil.Opts{Dir: d}, "-v", "a", "b")
	if r.Code != 0 || r.Stdout != "'b' => 'a'\n" {
		t.Errorf("-v: code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Dir: d}, "--verbose", "a", "c")
	if r.Code != 0 || r.Stdout != "'c' => 'a'\n" {
		t.Errorf("--verbose: code %d, stdout %q", r.Code, r.Stdout)
	}
	// Failure prints nothing on stdout.
	r = bin.Run(t, testutil.Opts{Dir: d}, "-v", "a", "b")
	if r.Code != 1 || r.Stdout != "" {
		t.Errorf("-v failing: code %d, stdout %q", r.Code, r.Stdout)
	}
}

func TestHardLinkDirectoryRefused(t *testing.T) {
	d := tempDir(t)
	os.Mkdir(filepath.Join(d, "dir"), 0o755)
	r := bin.Run(t, testutil.Opts{Dir: d}, "-T", "dir", "dlink")
	if r.Code != 1 || !strings.Contains(r.Stderr, "ln: dir: hard link not allowed for directory") {
		t.Errorf("code %d, stderr %q", r.Code, r.Stderr)
	}
	if testutil.Exists(filepath.Join(d, "dlink")) {
		t.Error("dlink created")
	}
}

func TestMissingTarget(t *testing.T) {
	d := tempDir(t)
	r := bin.Run(t, testutil.Opts{Dir: d}, "nope", "l")
	if r.Code != 1 || !strings.Contains(r.Stderr, "failed to create hard link 'l' => 'nope': No such file or directory") {
		t.Errorf("code %d, stderr %q", r.Code, r.Stderr)
	}
}

func TestPartialFailureContinues(t *testing.T) {
	d := tempDir(t)
	a := testutil.WriteFile(t, d, "a", "")
	os.Mkdir(filepath.Join(d, "dir"), 0o755)
	r := bin.Run(t, testutil.Opts{Dir: d}, "nope", "a", "dir")
	if r.Code != 1 || !strings.Contains(r.Stderr, "nope") {
		t.Errorf("code %d, stderr %q", r.Code, r.Stderr)
	}
	if !sameFile(t, a, filepath.Join(d, "dir", "a")) {
		t.Error("second operand not linked after first failed")
	}
}

func TestSymbolic(t *testing.T) {
	requireSymlinks(t)
	d := tempDir(t)
	testutil.WriteFile(t, d, "a", "data")
	r := bin.Run(t, testutil.Opts{Dir: d}, "-sv", "a", "s")
	if r.Code != 0 || r.Stdout != "'s' -> 'a'\n" {
		t.Fatalf("-sv: code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	s := filepath.Join(d, "s")
	fi, err := os.Lstat(s)
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("s is not a symlink: %v", err)
	}
	if tgt, _ := os.Readlink(s); tgt != "a" {
		t.Errorf("readlink = %q, want stored as given 'a'", tgt)
	}
	if testutil.ReadFile(t, s) != "data" {
		t.Error("symlink does not resolve")
	}
	// Dangling symlinks are allowed.
	r = bin.Run(t, testutil.Opts{Dir: d}, "--symbolic", "missing", "dang")
	if r.Code != 0 || !testutil.Exists(filepath.Join(d, "dang")) {
		t.Errorf("dangling: code %d, %q", r.Code, r.Stderr)
	}
	// -f replaces an existing symlink.
	testutil.WriteFile(t, d, "b", "other")
	r = bin.Run(t, testutil.Opts{Dir: d}, "-sf", "b", "s")
	if r.Code != 0 || testutil.ReadFile(t, s) != "other" {
		t.Errorf("-sf: code %d, %q", r.Code, r.Stderr)
	}
}

func TestSymbolicRelativeTargetIntoDir(t *testing.T) {
	requireSymlinks(t)
	d := tempDir(t)
	os.Mkdir(filepath.Join(d, "dir"), 0o755)
	testutil.WriteFile(t, d, "dir/f", "inside")
	r := bin.Run(t, testutil.Opts{Dir: d}, "-s", "f", "dir/l")
	if r.Code != 0 {
		t.Fatalf("code %d, %q", r.Code, r.Stderr)
	}
	if got := testutil.ReadFile(t, filepath.Join(d, "dir", "l")); got != "inside" {
		t.Errorf("relative target not resolved from link dir: %q", got)
	}
}

func TestSymbolicPrivilegeHint(t *testing.T) {
	d := t.TempDir()
	if err := os.Symlink("x", filepath.Join(d, "probe")); err == nil {
		t.Skip("symlinks available; privilege hint not reachable")
	}
	testutil.WriteFile(t, d, "a", "")
	r := bin.Run(t, testutil.Opts{Dir: d}, "-s", "a", "s")
	if r.Code != 1 || !strings.Contains(r.Stderr, "A required privilege is not held") ||
		!strings.Contains(r.Stderr, "ln: hint: for directories, --junction needs no privilege") {
		t.Errorf("code %d, stderr %q", r.Code, r.Stderr)
	}
}

func TestJunction(t *testing.T) {
	d := tempDir(t)
	os.Mkdir(filepath.Join(d, "dir"), 0o755)
	testutil.WriteFile(t, d, "dir/f", "j")
	r := bin.Run(t, testutil.Opts{Dir: d}, "--junction", "dir", "j")
	if r.Code != 0 {
		t.Skipf("junction failed: %q", r.Stderr)
	}
	if got := testutil.ReadFile(t, filepath.Join(d, "j", "f")); got != "j" {
		t.Errorf("through junction: %q", got)
	}
	testutil.WriteFile(t, d, "file", "")
	r = bin.Run(t, testutil.Opts{Dir: d}, "-s", "--junction", "file", "j2")
	if r.Code != 1 || !strings.Contains(r.Stderr, "target 'file' is not an existing directory") {
		t.Errorf("junction to file: code %d, %q", r.Code, r.Stderr)
	}
}

func TestNoDereference(t *testing.T) {
	d := tempDir(t)
	target := filepath.Join(d, "real")
	os.Mkdir(target, 0o755)
	makeJunction(t, target, filepath.Join(d, "jdir"))
	testutil.WriteFile(t, d, "a", "")

	// Without -n, a link to a directory is followed: link goes inside.
	r := bin.Run(t, testutil.Opts{Dir: d}, "a", "jdir")
	if r.Code != 0 || !testutil.Exists(filepath.Join(target, "a")) {
		t.Errorf("ln a jdir: code %d, %q", r.Code, r.Stderr)
	}

	// With -n, jdir is treated as a normal file: File exists.
	r = bin.Run(t, testutil.Opts{Dir: d}, "-n", "a", "jdir")
	if r.Code != 1 || !strings.Contains(r.Stderr, "'jdir': File exists") {
		t.Errorf("ln -n a jdir: code %d, %q", r.Code, r.Stderr)
	}

	// -nf replaces the link itself, not the directory it points to.
	r = bin.Run(t, testutil.Opts{Dir: d}, "--no-dereference", "-f", "a", "jdir")
	if r.Code != 0 {
		t.Fatalf("ln -nf a jdir: code %d, %q", r.Code, r.Stderr)
	}
	if !sameFile(t, filepath.Join(d, "a"), filepath.Join(d, "jdir")) {
		t.Error("jdir not replaced by hard link to a")
	}
	if fi, err := os.Stat(target); err != nil || !fi.IsDir() {
		t.Error("target directory was harmed")
	}
}

func TestOptions(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: ln") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || !strings.Contains(r.Stdout, "wintools") {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
	for _, c := range []struct{ arg, want string }{
		{"-x", "invalid option -- 'x'"},
		{"-sz", "invalid option -- 'z'"},
		{"--bogus", "unrecognized option '--bogus'"},
	} {
		r = bin.Run(t, testutil.Opts{}, c.arg, "a", "b")
		if r.Code != 1 || !strings.Contains(r.Stderr, c.want) || !strings.Contains(r.Stderr, "Try 'ln --help'") {
			t.Errorf("%s: code %d, stderr %q", c.arg, r.Code, r.Stderr)
		}
	}
	r = bin.Run(t, testutil.Opts{})
	if r.Code != 1 || !strings.Contains(r.Stderr, "missing file operand") {
		t.Errorf("no args: code %d, stderr %q", r.Code, r.Stderr)
	}
}

func TestDoubleDash(t *testing.T) {
	d := tempDir(t)
	a := testutil.WriteFile(t, d, "-a", "")
	r := bin.Run(t, testutil.Opts{Dir: d}, "--", "-a", "-b")
	if r.Code != 0 || !sameFile(t, a, filepath.Join(d, "-b")) {
		t.Errorf("code %d, stderr %q", r.Code, r.Stderr)
	}
}

func TestKindName(t *testing.T) {
	if got := kindName(options{}); got != "hard" {
		t.Errorf("kindName(hard) = %q", got)
	}
	if got := kindName(options{symbolic: true}); got != "symbolic" {
		t.Errorf("kindName(symbolic) = %q", got)
	}
}

func TestSame(t *testing.T) {
	d := tempDir(t)
	a := testutil.WriteFile(t, d, "a", "")
	b := testutil.WriteFile(t, d, "b", "")
	h := filepath.Join(d, "h")
	if err := os.Link(a, h); err != nil {
		t.Fatal(err)
	}
	if !same(a, a) || !same(a, h) {
		t.Error("same() false for same file")
	}
	if same(a, b) || same(a, filepath.Join(d, "missing")) || same(filepath.Join(d, "x"), filepath.Join(d, "x")) {
		t.Error("same() true for different/missing files")
	}
}

func TestMakeLink(t *testing.T) {
	d := tempDir(t)
	a := testutil.WriteFile(t, d, "a", "A")
	l := filepath.Join(d, "l")
	if err := makeLink(a, l, options{}); err != nil {
		t.Fatal(err)
	}
	if !sameFile(t, a, l) {
		t.Error("not linked")
	}
	err := makeLink(a, l, options{})
	if err == nil || err.Error() != "failed to create hard link '"+l+"': File exists" {
		t.Errorf("existing: %v", err)
	}
	err = makeLink(a, l, options{force: true})
	if err == nil || !strings.Contains(err.Error(), "are the same file") {
		t.Errorf("force same: %v", err)
	}
	other := testutil.WriteFile(t, d, "other", "O")
	if err := makeLink(other, l, options{force: true}); err != nil || testutil.ReadFile(t, l) != "O" {
		t.Errorf("force replace: %v", err)
	}
	err = makeLink(d, filepath.Join(d, "dl"), options{})
	if err == nil || !strings.HasSuffix(err.Error(), "hard link not allowed for directory") {
		t.Errorf("dir: %v", err)
	}
	err = makeLink(filepath.Join(d, "missing"), filepath.Join(d, "m"), options{})
	if err == nil || !strings.HasSuffix(err.Error(), ": No such file or directory") {
		t.Errorf("missing: %v", err)
	}
}

func TestReason(t *testing.T) {
	_, err := os.Stat(filepath.Join(t.TempDir(), "missing"))
	if got := reason(err); got != "No such file or directory" {
		t.Errorf("reason(not exist) = %q", got)
	}
	d := t.TempDir()
	a := testutil.WriteFile(t, d, "a", "")
	err = os.Link(a, a)
	if got := reason(err); got != "File exists" {
		t.Errorf("reason(link exists) = %q", got)
	}
}
