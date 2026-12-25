package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("yes")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

// readSome starts yes with args, reads n bytes of its output, closes the pipe
// and checks that the process exits promptly and silently.
func readSome(t *testing.T, n int, args ...string) string {
	t.Helper()
	cmd := exec.Command(bin.Path, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(out, buf); err != nil {
		t.Fatalf("read: %v", err)
	}
	out.Close()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("yes %q exited with %v, stderr %q", args, err, stderr.String())
		}
		if stderr.Len() != 0 {
			t.Errorf("yes %q stderr %q", args, stderr.String())
		}
	case <-time.After(5 * time.Second):
		cmd.Process.Kill()
		<-done
		t.Fatalf("yes %q did not exit after the pipe closed", args)
	}
	return string(buf)
}

func TestDefault(t *testing.T) {
	got := readSome(t, 1<<20)
	if got != strings.Repeat("y\n", 1<<19) {
		t.Errorf("unexpected output %q...", got[:20])
	}
}

func TestStrings(t *testing.T) {
	for _, tc := range []struct {
		args []string
		line string
	}{
		{[]string{"hello"}, "hello\n"},
		{[]string{"a", "b c"}, "a b c\n"},
		{[]string{"--", "-x", "--help"}, "-x --help\n"},
		{[]string{"-"}, "-\n"},
		{[]string{""}, "\n"},
	} {
		got := readSome(t, len(tc.line)*1000, tc.args...)
		if got != strings.Repeat(tc.line, 1000) {
			t.Errorf("yes %q: got %q...", tc.args, got[:min(len(got), 30)])
		}
	}
}

func TestLongLine(t *testing.T) {
	long := strings.Repeat("z", 20000)
	got := readSome(t, 3*(len(long)+1), long)
	if got != strings.Repeat(long+"\n", 3) {
		t.Error("long line repeated incorrectly")
	}
}

func TestHelpers(t *testing.T) {
	if line(nil) != "y\n" || line([]string{"a", "b"}) != "a b\n" {
		t.Error("line")
	}
	b := fillBuffer("abc\n", 10)
	if string(b) != "abc\nabc\n" {
		t.Errorf("fillBuffer small = %q", b)
	}
	if b := fillBuffer("abcdef\n", 3); string(b) != "abcdef\n" {
		t.Errorf("fillBuffer oversize = %q", b)
	}
	if b := fillBuffer("y\n", bufSize); len(b) != bufSize {
		t.Errorf("fillBuffer len = %d", len(b))
	}
}

type limitWriter struct{ n int }

func (w *limitWriter) Write(p []byte) (int, error) {
	if w.n <= 0 {
		return 0, syscall.Errno(232)
	}
	w.n--
	return len(p), nil
}

func TestRepeat(t *testing.T) {
	w := &limitWriter{n: 3}
	err := repeat(w, []byte("y\n"))
	if !isBrokenPipe(err) {
		t.Errorf("repeat returned %v", err)
	}
}

func TestIsBrokenPipe(t *testing.T) {
	for _, err := range []error{syscall.Errno(109), syscall.Errno(232), syscall.EPIPE,
		&os.PathError{Op: "write", Path: "x", Err: syscall.Errno(232)}, os.ErrClosed} {
		if !isBrokenPipe(err) {
			t.Errorf("isBrokenPipe(%v) = false", err)
		}
	}
	for _, err := range []error{errors.New("x"), syscall.Errno(5), fmt.Errorf("disk full")} {
		if isBrokenPipe(err) {
			t.Errorf("isBrokenPipe(%v) = true", err)
		}
	}
}

func TestOptions(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: yes") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "yes (wintools) 0.1\n" {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
	for _, bad := range []struct{ arg, msg string }{
		{"-x", "invalid option -- 'x'"}, {"--bogus", "unrecognized option '--bogus'"},
	} {
		r = bin.Run(t, testutil.Opts{}, bad.arg)
		if r.Code != 1 || r.Stdout != "" || !strings.Contains(r.Stderr, bad.msg) || !strings.Contains(r.Stderr, "Try 'yes --help'") {
			t.Errorf("%s: code %d, %q", bad.arg, r.Code, r.Stderr)
		}
	}
}
