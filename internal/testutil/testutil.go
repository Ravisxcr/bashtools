// Package testutil builds a command's binary once per test run and executes
// it, so tests can exercise flag parsing and exit codes that live in main().
package testutil

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Bin is a built command binary.
type Bin struct {
	Path string
	dir  string
}

// Build compiles the package in the current directory (the package under
// test) into a temporary directory. Call it from TestMain and Close the
// result after m.Run.
func Build(name string) (*Bin, error) {
	dir, err := os.MkdirTemp("", "wintools-"+name+"-")
	if err != nil {
		return nil, err
	}
	exe := filepath.Join(dir, name+".exe")
	cmd := exec.Command("go", "build", "-o", exe, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		os.RemoveAll(dir)
		return nil, fmt.Errorf("go build %s: %v\n%s", name, err, out)
	}
	return &Bin{Path: exe, dir: dir}, nil
}

// MustBuild is Build for TestMain: it exits the process on failure.
func MustBuild(name string) *Bin {
	b, err := Build(name)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	return b
}

// Close removes the temporary build directory.
func (b *Bin) Close() { os.RemoveAll(b.dir) }

// Result is the outcome of one run.
type Result struct {
	Stdout, Stderr string
	Code           int
}

// Opts configures a run. Zero value: inherit env, cwd of the test, no stdin.
type Opts struct {
	Dir   string   // working directory
	Stdin string   // standard input
	Env   []string // if non-nil, the complete environment
}

// Run executes the binary with args and returns its output and exit code.
func (b *Bin) Run(t testing.TB, o Opts, args ...string) Result {
	t.Helper()
	cmd := exec.Command(b.Path, args...)
	cmd.Dir = o.Dir
	cmd.Stdin = strings.NewReader(o.Stdin)
	if o.Env != nil {
		cmd.Env = o.Env
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			t.Fatalf("run %s %q: %v", filepath.Base(b.Path), args, err)
		}
		code = ee.ExitCode()
	}
	return Result{stdout.String(), stderr.String(), code}
}

// WriteFile creates path (and its parents) under dir with content.
func WriteFile(t testing.TB, dir, path, content string) string {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// ReadFile returns the content of path, failing the test on error.
func ReadFile(t testing.TB, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Exists reports whether path exists (without following a final symlink).
func Exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}
