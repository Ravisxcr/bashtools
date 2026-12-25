package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

const sleeperEnv = "WINTOOLS_PKILL_TEST_SLEEPER"

func TestMain(m *testing.M) {
	// Re-exec mode: a harmless child with a unique image name to signal.
	if os.Getenv(sleeperEnv) == "1" {
		time.Sleep(60 * time.Second)
		os.Exit(0)
	}
	bin = testutil.MustBuild("pkill")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

// sleeper is a copy of the test binary running under a unique name. Only
// these processes are ever signalled, always with -x and that name.
type sleeper struct {
	name string // image name without .exe
	cmd  *exec.Cmd
	done chan struct{}
	err  error
}

func (s *sleeper) pid() string { return strconv.Itoa(s.cmd.Process.Pid) }

func (s *sleeper) exited(within time.Duration) bool {
	select {
	case <-s.done:
		return true
	case <-time.After(within):
		return false
	}
}

func (s *sleeper) exitCode() int {
	var ee *exec.ExitError
	if errors.As(s.err, &ee) {
		return ee.ExitCode()
	}
	return 0
}

func startSleepers(t *testing.T, n int) []*sleeper {
	t.Helper()
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	name := "wtsleeper_" + hex.EncodeToString(b)
	exe := filepath.Join(t.TempDir(), name+".exe")
	src, err := os.Open(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	dst, err := os.Create(exe)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(dst, src)
	src.Close()
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		t.Fatal(err)
	}
	var out []*sleeper
	for i := 0; i < n; i++ {
		cmd := exec.Command(exe, "-test.run=^$")
		cmd.Env = append(os.Environ(), sleeperEnv+"=1")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		s := &sleeper{name: name, cmd: cmd, done: make(chan struct{})}
		go func() { s.err = cmd.Wait(); close(s.done) }()
		t.Cleanup(func() { cmd.Process.Kill(); <-s.done })
		out = append(out, s)
		time.Sleep(30 * time.Millisecond)
	}
	return out
}

func TestKillByName(t *testing.T) {
	for _, sig := range [][]string{{"-9"}, {"-KILL"}, {"-SIGKILL"}, {"--signal", "kill"}, {"--signal=9"}} {
		s := startSleepers(t, 2)
		r := bin.Run(t, testutil.Opts{}, append(sig, "-x", s[0].name)...)
		if r.Code != 0 || r.Stdout != "" || r.Stderr != "" {
			t.Errorf("pkill %q: code %d, stdout %q, stderr %q", sig, r.Code, r.Stdout, r.Stderr)
		}
		for _, sl := range s {
			if !sl.exited(10 * time.Second) {
				t.Errorf("pkill %q: %s still running", sig, sl.pid())
			} else if c := sl.exitCode(); c != 137 {
				t.Errorf("pkill %q: exit code %d, want 137", sig, c)
			}
		}
	}
}

func TestEchoCountNewest(t *testing.T) {
	s := startSleepers(t, 2)
	r := bin.Run(t, testutil.Opts{}, "-9", "-e", "-c", "-n", "-x", s[0].name+".exe")
	want := s[0].name + ".exe killed (pid " + s[1].pid() + ")\n1\n"
	if r.Code != 0 || r.Stdout != want {
		t.Errorf("-e -c -n: code %d, stdout %q, want %q, stderr %q", r.Code, r.Stdout, want, r.Stderr)
	}
	if !s[1].exited(10 * time.Second) {
		t.Error("newest not killed")
	}
	if s[0].exited(300 * time.Millisecond) {
		t.Error("-n killed the older process too")
	}
	r = bin.Run(t, testutil.Opts{}, "-9", "-o", "-x", s[0].name)
	if r.Code != 0 || !s[0].exited(10*time.Second) {
		t.Errorf("-o: code %d, stderr %q", r.Code, r.Stderr)
	}
}

func TestSignalZeroAndGraceful(t *testing.T) {
	s := startSleepers(t, 1)
	r := bin.Run(t, testutil.Opts{}, "-0", "-e", "-x", s[0].name)
	if r.Code != 0 || !strings.Contains(r.Stdout, "(pid "+s[0].pid()+")") {
		t.Errorf("-0: code %d, %q, %q", r.Code, r.Stdout, r.Stderr)
	}
	// Default TERM cannot reach a windowless process: matched but none
	// signalled is exit 3, and the process survives.
	r = bin.Run(t, testutil.Opts{}, "-x", s[0].name)
	if r.Code != 3 || !strings.Contains(r.Stderr, "pkill: killing pid "+s[0].pid()+" failed: cannot deliver SIGTERM gracefully") {
		t.Errorf("TERM: code %d, stderr %q", r.Code, r.Stderr)
	}
	if s[0].exited(300 * time.Millisecond) {
		t.Error("graceful TERM killed a windowless process")
	}
}

func TestNoMatch(t *testing.T) {
	s := startSleepers(t, 1)
	r := bin.Run(t, testutil.Opts{}, "-9", "-x", s[0].name+"_nope")
	if r.Code != 1 || r.Stdout != "" || r.Stderr != "" {
		t.Errorf("no match: code %d, %q, %q", r.Code, r.Stdout, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{}, "-9", "-c", "-x", s[0].name+"_nope")
	if r.Code != 1 || r.Stdout != "0\n" {
		t.Errorf("-c no match: code %d, %q", r.Code, r.Stdout)
	}
	// A parent filter that excludes our sleeper.
	r = bin.Run(t, testutil.Opts{}, "-9", "-P", "4000000000", "-x", s[0].name)
	if r.Code != 1 || s[0].exited(200*time.Millisecond) {
		t.Errorf("-P mismatch: code %d", r.Code)
	}
	// Never signals itself (the pkill image is named pkill.exe).
	r = bin.Run(t, testutil.Opts{}, "-0", "-x", "pkill")
	if r.Code != 1 {
		t.Errorf("pkill matched itself: code %d, %q", r.Code, r.Stdout)
	}
}

func TestErrors(t *testing.T) {
	cases := []struct {
		args []string
		msg  string
	}{
		{nil, "pkill: no matching criteria specified"},
		{[]string{"-9"}, "pkill: no matching criteria specified"},
		{[]string{"-l", "x"}, "pkill: invalid option -- 'l'"},
		{[]string{"-FOO", "x"}, "pkill: invalid option -- 'F'"},
		{[]string{"--signal=FOO", "x"}, `pkill: Unknown signal "FOO".`},
		{[]string{"--signal"}, "pkill: option '--signal' requires an argument"},
		{[]string{"x", "y"}, "pkill: only one pattern can be provided"},
	}
	for _, c := range cases {
		r := bin.Run(t, testutil.Opts{}, c.args...)
		if r.Code != 2 || !strings.HasPrefix(r.Stderr, c.msg) || !strings.Contains(r.Stderr, "Try 'pkill --help'") {
			t.Errorf("pkill %q: code %d, stderr %q", c.args, r.Code, r.Stderr)
		}
	}
}

func TestOptions(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: pkill") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "pkill (wintools) 0.1\n" {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
}
