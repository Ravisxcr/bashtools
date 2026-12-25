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
	bin = testutil.MustBuild("pwd")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

// realDir returns a temp dir with symlinks resolved, so it compares equal to
// what a physical pwd prints.
func realDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestPrintsWorkingDir(t *testing.T) {
	dir := realDir(t)
	for _, args := range [][]string{nil, {"-P"}, {"--physical"}, {"-L"}, {"--logical"}, {"-LP"}, {"--"}} {
		r := bin.Run(t, testutil.Opts{Dir: dir}, args...)
		if r.Code != 0 || !strings.EqualFold(strings.TrimSpace(r.Stdout), dir) {
			t.Errorf("pwd %q = %q (code %d, stderr %q), want %q", args, r.Stdout, r.Code, r.Stderr, dir)
		}
	}
}

func TestLogicalUsesPWD(t *testing.T) {
	dir := realDir(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	env := append(os.Environ(), "PWD="+link)

	r := bin.Run(t, testutil.Opts{Dir: dir, Env: env}, "-L")
	if got := strings.TrimSpace(r.Stdout); got != link {
		t.Errorf("-L with PWD=%s printed %q", link, got)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir, Env: env}, "-P")
	if got := strings.TrimSpace(r.Stdout); !strings.EqualFold(got, dir) {
		t.Errorf("-P printed %q, want %q", got, dir)
	}
}

func TestLogicalIgnoresStalePWD(t *testing.T) {
	dir := realDir(t)
	other := realDir(t)
	for _, pwd := range []string{other, "relative\\path", ""} {
		env := append(os.Environ(), "PWD="+pwd)
		r := bin.Run(t, testutil.Opts{Dir: dir, Env: env}, "-L")
		if got := strings.TrimSpace(r.Stdout); !strings.EqualFold(got, dir) {
			t.Errorf("PWD=%q: printed %q, want %q", pwd, got, dir)
		}
	}
}

func TestPOSIXLYCorrectDefaultsToLogical(t *testing.T) {
	dir := realDir(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	env := append(os.Environ(), "PWD="+link, "POSIXLY_CORRECT=1")
	r := bin.Run(t, testutil.Opts{Dir: dir, Env: env})
	if got := strings.TrimSpace(r.Stdout); got != link {
		t.Errorf("POSIXLY_CORRECT pwd printed %q, want %q", got, link)
	}
}

func TestOptions(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: pwd") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || !strings.Contains(r.Stdout, "wintools") {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
	for _, bad := range []struct{ arg, name string }{{"-x", "x"}, {"-Lz", "z"}, {"--bogus", "bogus"}} {
		r = bin.Run(t, testutil.Opts{}, bad.arg)
		if r.Code != 2 || !strings.Contains(r.Stderr, "invalid option -- '"+bad.name+"'") || r.Stdout != "" {
			t.Errorf("%s: code %d, stdout %q, stderr %q", bad.arg, r.Code, r.Stdout, r.Stderr)
		}
	}
}

func TestNonOptionArgs(t *testing.T) {
	dir := realDir(t)
	for _, args := range [][]string{{"extra"}, {"-"}, {"--", "-L"}} {
		r := bin.Run(t, testutil.Opts{Dir: dir}, args...)
		if r.Code != 0 || !strings.Contains(r.Stderr, "ignoring non-option arguments") ||
			!strings.EqualFold(strings.TrimSpace(r.Stdout), dir) {
			t.Errorf("pwd %q: code %d, stdout %q, stderr %q", args, r.Code, r.Stdout, r.Stderr)
		}
	}
}

func TestCurrentDir(t *testing.T) {
	dir := realDir(t)
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(old) })
	t.Setenv("PWD", "")
	for _, logical := range []bool{false, true} {
		got, err := currentDir(logical)
		if err != nil || !strings.EqualFold(got, dir) {
			t.Errorf("currentDir(%v) = %q, %v; want %q", logical, got, err, dir)
		}
	}
}
