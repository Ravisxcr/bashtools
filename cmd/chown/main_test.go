package main

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("chown")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

func currentUser(t *testing.T) *user.User {
	t.Helper()
	u, err := user.Current()
	if err != nil {
		t.Skipf("cannot look up current user: %v", err)
	}
	return u
}

// tree creates a small directory tree in a fresh temp dir and returns its root.
func tree(t *testing.T) (root string, paths []string) {
	t.Helper()
	root = filepath.Join(t.TempDir(), "root")
	testutil.WriteFile(t, root, "a.txt", "a")
	testutil.WriteFile(t, root, "sub/b.txt", "b")
	testutil.WriteFile(t, root, "sub/deep/c.txt", "c")
	paths = []string{
		root,
		filepath.Join(root, "a.txt"),
		filepath.Join(root, "sub"),
		filepath.Join(root, "sub", "b.txt"),
		filepath.Join(root, "sub", "deep"),
		filepath.Join(root, "sub", "deep", "c.txt"),
	}
	return root, paths
}

func skipIfNotPermitted(t *testing.T, r testutil.Result) {
	t.Helper()
	if strings.Contains(r.Stderr, "Operation not permitted") {
		t.Skipf("setting owner to self not permitted here: %s", r.Stderr)
	}
}

func TestShow(t *testing.T) {
	u := currentUser(t)
	d := t.TempDir()
	f := testutil.WriteFile(t, d, "f", "")
	r := bin.Run(t, testutil.Opts{Dir: d}, "--show", "f")
	if r.Code != 0 {
		t.Fatalf("code %d, stderr %q", r.Code, r.Stderr)
	}
	own, name, ok := strings.Cut(strings.TrimRight(r.Stdout, "\r\n"), "\t")
	if !ok || name != "f" || own == "" {
		t.Fatalf("output %q", r.Stdout)
	}
	if !strings.EqualFold(own, u.Username) {
		t.Logf("owner %q differs from current user %q (may be a group owner)", own, u.Username)
	}
	direct, err := getOwner(f)
	if err != nil || direct != own {
		t.Errorf("getOwner = %q, %v; --show printed %q", direct, err, own)
	}
}

func TestShowMissing(t *testing.T) {
	d := t.TempDir()
	testutil.WriteFile(t, d, "f", "")
	r := bin.Run(t, testutil.Opts{Dir: d}, "--show", "nope", "f")
	if r.Code != 1 || !strings.Contains(r.Stderr, "chown: cannot access 'nope': No such file or directory") {
		t.Errorf("code %d, stderr %q", r.Code, r.Stderr)
	}
	if !strings.HasSuffix(strings.TrimRight(r.Stdout, "\r\n"), "\tf") {
		t.Errorf("existing file not shown after error: %q", r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: d}, "--show")
	if r.Code != 1 || !strings.Contains(r.Stderr, "chown: missing operand\n") {
		t.Errorf("--show no files: code %d, stderr %q", r.Code, r.Stderr)
	}
}

func TestShowWildcard(t *testing.T) {
	d := t.TempDir()
	testutil.WriteFile(t, d, "x1.txt", "")
	testutil.WriteFile(t, d, "x2.txt", "")
	r := bin.Run(t, testutil.Opts{Dir: d}, "--show", "x*.txt")
	if r.Code != 0 || !strings.Contains(r.Stdout, "\tx1.txt") || !strings.Contains(r.Stdout, "\tx2.txt") {
		t.Errorf("code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
}

func TestMissingOperand(t *testing.T) {
	r := bin.Run(t, testutil.Opts{})
	if r.Code != 1 || !strings.Contains(r.Stderr, "chown: missing operand\n") || !strings.Contains(r.Stderr, "Try 'chown --help'") {
		t.Errorf("no args: code %d, stderr %q", r.Code, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{}, "someone")
	if r.Code != 1 || !strings.Contains(r.Stderr, "chown: missing operand after 'someone'") {
		t.Errorf("owner only: code %d, stderr %q", r.Code, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{}, "-R", "-v", "someone")
	if r.Code != 1 || !strings.Contains(r.Stderr, "missing operand after 'someone'") {
		t.Errorf("-R -v owner: code %d, stderr %q", r.Code, r.Stderr)
	}
}

func TestUnknownUser(t *testing.T) {
	d := t.TempDir()
	f := testutil.WriteFile(t, d, "f", "")
	before, _ := getOwner(f)
	for _, owner := range []string{"no_such_user_wintools_xyz", "no_such_user_wintools_xyz:grp", "S-1-bogus"} {
		r := bin.Run(t, testutil.Opts{Dir: d}, owner, "f")
		name, _, _ := strings.Cut(owner, ":")
		if r.Code != 1 || !strings.Contains(r.Stderr, "chown: invalid user: '"+name+"'") {
			t.Errorf("%s: code %d, stderr %q", owner, r.Code, r.Stderr)
		}
	}
	if after, _ := getOwner(f); after != before {
		t.Errorf("owner changed from %q to %q", before, after)
	}
}

func TestEmptyOwnerChangesNothing(t *testing.T) {
	d := t.TempDir()
	f := testutil.WriteFile(t, d, "f", "")
	before, _ := getOwner(f)
	r := bin.Run(t, testutil.Opts{Dir: d}, ":", "f")
	if r.Code != 0 || r.Stdout != "" || r.Stderr != "" {
		t.Errorf("':': code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Dir: d}, ":staff", "f")
	if r.Code != 0 || !strings.Contains(r.Stderr, "chown: warning: group 'staff' ignored") {
		t.Errorf("':staff': code %d, stderr %q", r.Code, r.Stderr)
	}
	if after, _ := getOwner(f); after != before {
		t.Errorf("owner changed from %q to %q", before, after)
	}
}

func TestNonexistentFile(t *testing.T) {
	u := currentUser(t)
	d := t.TempDir()
	r := bin.Run(t, testutil.Opts{Dir: d}, u.Username, "nope")
	if r.Code != 1 || !strings.Contains(r.Stderr, "chown: cannot access 'nope': No such file or directory") {
		t.Errorf("code %d, stderr %q", r.Code, r.Stderr)
	}
	for _, f := range []string{"-f", "--silent", "--quiet"} {
		r = bin.Run(t, testutil.Opts{Dir: d}, f, u.Username, "nope")
		if r.Code != 1 || r.Stderr != "" {
			t.Errorf("%s: code %d, stderr %q", f, r.Code, r.Stderr)
		}
	}
	r = bin.Run(t, testutil.Opts{Dir: d}, "-R", u.Username, "nope")
	if r.Code != 1 || !strings.Contains(r.Stderr, "cannot access 'nope': No such file or directory") {
		t.Errorf("-R: code %d, stderr %q", r.Code, r.Stderr)
	}
}

func TestSetOwnerToSelf(t *testing.T) {
	u := currentUser(t)
	d := t.TempDir()
	f := testutil.WriteFile(t, d, "f", "")
	for _, owner := range []string{u.Username, u.Uid, u.Username + ":grp"} {
		r := bin.Run(t, testutil.Opts{Dir: d}, "-v", owner, "f")
		skipIfNotPermitted(t, r)
		if r.Code != 0 {
			t.Errorf("%s: code %d, stderr %q", owner, r.Code, r.Stderr)
			continue
		}
		own, err := getOwner(f)
		if err != nil || !strings.EqualFold(own, u.Username) {
			t.Errorf("%s: owner now %q (%v), want %q", owner, own, err, u.Username)
		}
		if !strings.Contains(r.Stdout, "'f'") || !strings.Contains(r.Stdout, own) {
			t.Errorf("%s: verbose output %q", owner, r.Stdout)
		}
	}
	// Second run: owner unchanged, verbose reports "retained".
	r := bin.Run(t, testutil.Opts{Dir: d}, "--verbose", u.Username, "f")
	if r.Code != 0 || r.Stdout != "ownership of 'f' retained as "+mustOwner(t, f)+"\n" {
		t.Errorf("retained: code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	// Without -v nothing is printed.
	r = bin.Run(t, testutil.Opts{Dir: d}, u.Username, "f")
	if r.Code != 0 || r.Stdout != "" || r.Stderr != "" {
		t.Errorf("quiet: code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
}

func mustOwner(t *testing.T, p string) string {
	t.Helper()
	o, err := getOwner(p)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestRecursive(t *testing.T) {
	u := currentUser(t)
	root, paths := tree(t)
	for _, flag := range []string{"-R", "--recursive"} {
		r := bin.Run(t, testutil.Opts{}, flag, "-v", u.Username, root)
		skipIfNotPermitted(t, r)
		if r.Code != 0 {
			t.Fatalf("%s: code %d, stderr %q", flag, r.Code, r.Stderr)
		}
		lines := strings.Split(strings.TrimRight(r.Stdout, "\n"), "\n")
		if len(lines) != len(paths) {
			t.Errorf("%s: %d verbose lines, want %d:\n%s", flag, len(lines), len(paths), r.Stdout)
		}
		for _, p := range paths {
			if !strings.Contains(r.Stdout, "'"+p+"'") {
				t.Errorf("%s: %s not processed", flag, p)
			}
			if own := mustOwner(t, p); !strings.EqualFold(own, u.Username) {
				t.Errorf("%s: %s owner %q", flag, p, own)
			}
		}
	}
	// Without -R only the root is processed.
	r := bin.Run(t, testutil.Opts{}, "-v", u.Username, root)
	if lines := strings.Count(r.Stdout, "\n"); r.Code != 0 || lines != 1 {
		t.Errorf("non-recursive: code %d, %d lines: %q", r.Code, lines, r.Stdout)
	}
}

func TestRecursiveSkipsLinks(t *testing.T) {
	u := currentUser(t)
	root, _ := tree(t)
	outside := t.TempDir()
	testutil.WriteFile(t, outside, "o.txt", "")
	link := filepath.Join(root, "jlink")
	if err := os.Symlink(outside, link); err != nil {
		// No symlink privilege: an NTFS junction needs none.
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, outside).CombinedOutput(); err != nil {
			t.Skipf("cannot create symlink or junction: %v %s", err, out)
		}
	}
	r := bin.Run(t, testutil.Opts{}, "-Rv", u.Username, root)
	skipIfNotPermitted(t, r)
	if r.Code != 0 || !strings.Contains(r.Stdout, "a.txt") {
		t.Errorf("code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	if strings.Contains(r.Stdout, "o.txt") {
		t.Errorf("recursion followed a symlink: %q", r.Stdout)
	}
}

func TestOptions(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: chown") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || !strings.Contains(r.Stdout, "wintools") {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
	d := t.TempDir()
	testutil.WriteFile(t, d, "f", "")
	for _, c := range []struct{ arg, want string }{
		{"-x", "invalid option -- 'x'"},
		{"-Rz", "invalid option -- 'z'"},
		{"--bogus", "unrecognized option '--bogus'"},
		{"--recursive=yes", "unrecognized option '--recursive=yes'"},
	} {
		r = bin.Run(t, testutil.Opts{Dir: d}, c.arg, "someone", "f")
		if r.Code != 1 || !strings.Contains(r.Stderr, c.want) || !strings.Contains(r.Stderr, "Try 'chown --help'") {
			t.Errorf("%s: code %d, stderr %q", c.arg, r.Code, r.Stderr)
		}
	}
	// -h and --no-dereference are accepted.
	for _, f := range []string{"-h", "--no-dereference"} {
		r = bin.Run(t, testutil.Opts{Dir: d}, f, ":", "f")
		if r.Code != 0 {
			t.Errorf("%s: code %d, stderr %q", f, r.Code, r.Stderr)
		}
	}
	// "--" ends options.
	r = bin.Run(t, testutil.Opts{Dir: d}, "--show", "--", "-f")
	if r.Code != 1 || !strings.Contains(r.Stderr, "cannot access '-f'") {
		t.Errorf("-- -f: code %d, stderr %q", r.Code, r.Stderr)
	}
}

func TestReason(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{&fs.PathError{Op: "open", Path: "x", Err: syscall.ERROR_FILE_NOT_FOUND}, "No such file or directory"},
		{syscall.ERROR_PATH_NOT_FOUND, "No such file or directory"},
		{syscall.Errno(1314), "Operation not permitted"},
		{syscall.ERROR_ACCESS_DENIED, "Operation not permitted"},
		{&fs.PathError{Op: "x", Path: "y", Err: syscall.ERROR_ACCESS_DENIED}, "Operation not permitted"},
		{errors.New("other"), "other"},
	}
	for _, c := range cases {
		if got := reason(c.err); got != c.want {
			t.Errorf("reason(%v) = %q, want %q", c.err, got, c.want)
		}
	}
}

func TestGetOwner(t *testing.T) {
	u := currentUser(t)
	d := t.TempDir()
	f := testutil.WriteFile(t, d, "f", "")
	own, err := getOwner(f)
	if err != nil || own == "" {
		t.Fatalf("getOwner = %q, %v", own, err)
	}
	if !strings.Contains(own, `\`) && !strings.HasPrefix(own, "S-1-") {
		t.Errorf("owner %q is neither DOMAIN\\name nor a SID", own)
	}
	if !strings.EqualFold(own, u.Username) {
		t.Logf("owner %q differs from current user %q", own, u.Username)
	}
	if dirOwn, err := getOwner(d); err != nil || dirOwn == "" {
		t.Errorf("getOwner(dir) = %q, %v", dirOwn, err)
	}
	_, err = getOwner(filepath.Join(d, "missing"))
	if err == nil || reason(err) != "No such file or directory" {
		t.Errorf("getOwner(missing) err = %v", err)
	}
}

func TestResolveSID(t *testing.T) {
	u := currentUser(t)
	sid, err := resolveSID(u.Username)
	if err != nil {
		t.Fatalf("resolveSID(%q): %v", u.Username, err)
	}
	if s, _ := sid.String(); !strings.EqualFold(s, u.Uid) {
		t.Errorf("SID %s, want %s", s, u.Uid)
	}
	if sid, err = resolveSID(strings.ToLower(u.Uid)); err != nil {
		t.Errorf("resolveSID(lowercase SID): %v", err)
	} else if s, _ := sid.String(); !strings.EqualFold(s, u.Uid) {
		t.Errorf("literal SID round trip %s", s)
	}
	if _, err := resolveSID("no_such_user_wintools_xyz"); err == nil {
		t.Error("unknown user resolved")
	}
}
