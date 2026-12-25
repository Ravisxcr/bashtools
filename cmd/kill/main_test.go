package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

const childEnv = "WINTOOLS_KILL_TEST_CHILD"

func TestMain(m *testing.M) {
	// Re-exec mode: act as a harmless long-running child to be killed.
	if os.Getenv(childEnv) == "1" {
		time.Sleep(60 * time.Second)
		os.Exit(0)
	}
	bin = testutil.MustBuild("kill")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

// child is a process started by this test; only these pids are ever signalled.
type child struct {
	cmd  *exec.Cmd
	done chan struct{}
	err  error
}

func startChild(t *testing.T) *child {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), childEnv+"=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	c := &child{cmd: cmd, done: make(chan struct{})}
	go func() { c.err = cmd.Wait(); close(c.done) }()
	t.Cleanup(func() {
		cmd.Process.Kill()
		<-c.done
	})
	return c
}

func (c *child) pid() string { return strconv.Itoa(c.cmd.Process.Pid) }

func (c *child) exited(within time.Duration) bool {
	select {
	case <-c.done:
		return true
	case <-time.After(within):
		return false
	}
}

func (c *child) exitCode() int {
	var ee *exec.ExitError
	if errors.As(c.err, &ee) {
		return ee.ExitCode()
	}
	return 0
}

// A pid that certainly does not exist (fits in uint32, far above real pids).
const nopid = "4000000000"

func TestKillNine(t *testing.T) {
	for _, args := range [][]string{{"-9"}, {"-KILL"}, {"-SIGKILL"}, {"-kill"}, {"-s", "KILL"}, {"-s", "9"}, {"-n", "9"}, {"--signal", "sigkill"}, {"--signal=9"}} {
		c := startChild(t)
		r := bin.Run(t, testutil.Opts{}, append(args, c.pid())...)
		if r.Code != 0 || r.Stderr != "" {
			t.Errorf("kill %q: code %d, stderr %q", args, r.Code, r.Stderr)
			continue
		}
		if !c.exited(10 * time.Second) {
			t.Errorf("kill %q: child still running", args)
			continue
		}
		if code := c.exitCode(); code != 137 {
			t.Errorf("kill %q: child exit code %d, want 137", args, code)
		}
	}
}

func TestKillMultiplePids(t *testing.T) {
	c1, c2 := startChild(t), startChild(t)
	r := bin.Run(t, testutil.Opts{}, "-9", c1.pid(), nopid, c2.pid())
	if r.Code != 1 || !strings.Contains(r.Stderr, "kill: ("+nopid+") - No such process") {
		t.Errorf("code %d, stderr %q", r.Code, r.Stderr)
	}
	if !c1.exited(10*time.Second) || !c2.exited(10*time.Second) {
		t.Error("valid pids not killed when another pid failed")
	}
}

func TestSignalZero(t *testing.T) {
	c := startChild(t)
	for _, args := range [][]string{{"-0"}, {"-s", "0"}, {"-n", "0"}} {
		r := bin.Run(t, testutil.Opts{}, append(args, c.pid())...)
		if r.Code != 0 || r.Stdout != "" || r.Stderr != "" {
			t.Errorf("kill %q live: code %d, stderr %q", args, r.Code, r.Stderr)
		}
	}
	if c.exited(200 * time.Millisecond) {
		t.Error("signal 0 terminated the child")
	}
	r := bin.Run(t, testutil.Opts{}, "-0", nopid)
	if r.Code != 1 || !strings.Contains(r.Stderr, "kill: ("+nopid+") - No such process") {
		t.Errorf("kill -0 nopid: code %d, stderr %q", r.Code, r.Stderr)
	}
}

func TestGracefulWithoutWindow(t *testing.T) {
	c := startChild(t)
	for _, args := range [][]string{nil, {"-TERM"}, {"-15"}, {"-s", "HUP"}} {
		r := bin.Run(t, testutil.Opts{}, append(args, c.pid())...)
		if r.Code != 1 || !strings.Contains(r.Stderr, "kill: ("+c.pid()+") - cannot deliver SIG") ||
			!strings.Contains(r.Stderr, "use kill -9 to terminate") {
			t.Errorf("kill %q: code %d, stderr %q", args, r.Code, r.Stderr)
		}
	}
	r := bin.Run(t, testutil.Opts{}, "-15", c.pid())
	if !strings.Contains(r.Stderr, "cannot deliver SIGTERM gracefully") {
		t.Errorf("default name: %q", r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{}, "-40", c.pid())
	if !strings.Contains(r.Stderr, "cannot deliver SIG40 gracefully") {
		t.Errorf("numeric name: %q", r.Stderr)
	}
	if c.exited(200 * time.Millisecond) {
		t.Error("graceful signal killed a windowless child")
	}
}

func TestNonexistentPid(t *testing.T) {
	for _, args := range [][]string{{nopid}, {"-9", nopid}, {"-HUP", nopid}} {
		r := bin.Run(t, testutil.Opts{}, args...)
		if r.Code != 1 || !strings.Contains(r.Stderr, "kill: ("+nopid+") - No such process") {
			t.Errorf("kill %q: code %d, stderr %q", args, r.Code, r.Stderr)
		}
	}
}

func TestPidOverflowDoesNotWrap(t *testing.T) {
	// Use 2^32 + our own child's pid so a wrap can only hit our child.
	c := startChild(t)
	big := strconv.FormatInt(1<<32+int64(c.cmd.Process.Pid), 10)
	r := bin.Run(t, testutil.Opts{}, "-9", big)
	if r.Code != 1 {
		t.Errorf("kill -9 %s: code %d, stderr %q", big, r.Code, r.Stderr)
	}
	if c.exited(time.Second) {
		t.Errorf("kill -9 %s killed pid %s", big, c.pid())
	}
}

func TestInvalidPid(t *testing.T) {
	for _, p := range []string{"abc", "12x", "1.5", ""} {
		r := bin.Run(t, testutil.Opts{}, "-0", p)
		if r.Code != 1 || !strings.Contains(r.Stderr, "kill: "+p+": arguments must be process IDs") {
			t.Errorf("pid %q: code %d, stderr %q", p, r.Code, r.Stderr)
		}
	}
	// After a pid, a dash-word is a pid operand, not a signal.
	r := bin.Run(t, testutil.Opts{}, "-0", nopid, "-9")
	if r.Code != 1 || !strings.Contains(r.Stderr, "kill: -9: arguments must be process IDs") {
		t.Errorf("trailing -9: code %d, stderr %q", r.Code, r.Stderr)
	}
}

func TestInvalidSignal(t *testing.T) {
	for _, c := range []struct {
		args []string
		spec string
	}{
		{[]string{"-FOO", nopid}, "FOO"},
		{[]string{"-s", "BOGUS", nopid}, "BOGUS"},
		{[]string{"-65", nopid}, "65"},
		{[]string{"-n", "-1", nopid}, "-1"},
		{[]string{"--signal=SIGXYZ", nopid}, "SIGXYZ"},
		{[]string{"-x", nopid}, "x"},
	} {
		r := bin.Run(t, testutil.Opts{}, c.args...)
		if r.Code != 1 || !strings.Contains(r.Stderr, "kill: "+c.spec+": invalid signal specification") {
			t.Errorf("kill %q: code %d, stderr %q", c.args, r.Code, r.Stderr)
		}
	}
}

func TestUsageErrors(t *testing.T) {
	r := bin.Run(t, testutil.Opts{})
	if r.Code != 1 || !strings.Contains(r.Stderr, "usage: kill") {
		t.Errorf("no args: code %d, stderr %q", r.Code, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{}, "-9")
	if r.Code != 1 || !strings.Contains(r.Stderr, "usage: kill") {
		t.Errorf("-9 only: code %d, stderr %q", r.Code, r.Stderr)
	}
	for _, opt := range []string{"-s", "-n", "--signal"} {
		r = bin.Run(t, testutil.Opts{}, opt)
		want := "option requires an argument -- '" + strings.TrimLeft(opt, "-") + "'"
		if r.Code != 1 || !strings.Contains(r.Stderr, want) {
			t.Errorf("%s: code %d, stderr %q", opt, r.Code, r.Stderr)
		}
	}
}

func TestList(t *testing.T) {
	for _, opt := range []string{"-l", "-L", "--list"} {
		r := bin.Run(t, testutil.Opts{}, opt)
		if r.Code != 0 {
			t.Fatalf("%s: code %d", opt, r.Code)
		}
		lines := strings.Split(strings.TrimRight(r.Stdout, "\n"), "\n")
		if len(lines) != 3 {
			t.Errorf("%s: %d lines, want 3:\n%s", opt, len(lines), r.Stdout)
		}
		for _, want := range []string{" 1) SIGHUP", " 9) SIGKILL", "15) SIGTERM"} {
			if !strings.Contains(r.Stdout, want) {
				t.Errorf("%s: missing %q in:\n%s", opt, want, r.Stdout)
			}
		}
	}
}

func TestListConvert(t *testing.T) {
	cases := []struct{ arg, out string }{
		{"9", "KILL"}, {"15", "TERM"}, {"143", "TERM"}, {"137", "KILL"},
		{"TERM", "15"}, {"SIGHUP", "1"}, {"int", "2"}, {"sigusr1", "10"},
	}
	for _, c := range cases {
		r := bin.Run(t, testutil.Opts{}, "-l", c.arg)
		if r.Code != 0 || r.Stdout != c.out+"\n" {
			t.Errorf("-l %s: code %d, stdout %q, stderr %q", c.arg, r.Code, r.Stdout, r.Stderr)
		}
	}
	r := bin.Run(t, testutil.Opts{}, "-l", "9", "HUP", "BOGUS", "99")
	if r.Code != 1 || r.Stdout != "KILL\n1\n" ||
		!strings.Contains(r.Stderr, "kill: BOGUS: invalid signal specification") ||
		!strings.Contains(r.Stderr, "kill: 99: invalid signal specification") {
		t.Errorf("mixed: code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
}

func TestOptions(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: kill") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || !strings.Contains(r.Stdout, "wintools") {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
	// "--" ends options: a following dash-word is a pid, not a signal.
	r = bin.Run(t, testutil.Opts{}, "--", "-9")
	if r.Code != 1 || !strings.Contains(r.Stderr, "kill: -9: arguments must be process IDs") {
		t.Errorf("-- -9: code %d, stderr %q", r.Code, r.Stderr)
	}
}

func TestSigNum(t *testing.T) {
	ok := map[string]int{
		"0": 0, "9": 9, "64": 64, "KILL": 9, "kill": 9, "SIGKILL": 9, "SigTerm": 15,
		"HUP": 1, "USR2": 12, "ALRM": 14,
	}
	for in, want := range ok {
		if n, good := sigNum(in); !good || n != want {
			t.Errorf("sigNum(%q) = %d, %v; want %d", in, n, good, want)
		}
	}
	for _, in := range []string{"", "-1", "65", "SIG", "FOO", "SIGSIGKILL", "9x"} {
		if n, good := sigNum(in); good {
			t.Errorf("sigNum(%q) = %d, true; want false", in, n)
		}
	}
}

func TestSigName(t *testing.T) {
	for _, s := range signals {
		if got := sigName(s.num); got != s.name {
			t.Errorf("sigName(%d) = %q", s.num, got)
		}
		if n, ok := sigNum(s.name); !ok || n != s.num {
			t.Errorf("round trip %s failed", s.name)
		}
	}
	for _, n := range []int{0, 16, 64, -1} {
		if got := sigName(n); got != "" {
			t.Errorf("sigName(%d) = %q, want empty", n, got)
		}
	}
}

func TestErrText(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{syscall.ERROR_ACCESS_DENIED, "Operation not permitted"},
		{syscall.Errno(87), "No such process"},
		{syscall.Errno(2), syscall.Errno(2).Error()},
		{fmt.Errorf("plain"), "plain"},
	}
	for _, c := range cases {
		if got := errText(c.err); got != c.want {
			t.Errorf("errText(%v) = %q, want %q", c.err, got, c.want)
		}
	}
}

func TestSendDirect(t *testing.T) {
	c := startChild(t)
	pid := uint32(c.cmd.Process.Pid)
	if err := send(pid, 0, false); err != nil {
		t.Errorf("send(0) live: %v", err)
	}
	if err := send(4000000000, 0, false); err == nil || err.Error() != "No such process" {
		t.Errorf("send(0) nopid: %v", err)
	}
	if err := send(pid, 9, false); err != nil {
		t.Fatalf("send(9): %v", err)
	}
	if !c.exited(10 * time.Second) {
		t.Error("child not terminated by send(9)")
	}
}
