package main

import (
	"bufio"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("watch")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

// All runs below are bounded by -g, -e or -q, so watch exits by itself.

func TestEquExitNoTitle(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "-t", "-q", "2", "-n", "0.1", "echo", "hi")
	if r.Code != 0 || r.Stdout != "hi\r\nhi\r\nhi\r\n" || r.Stderr != "" {
		t.Errorf("code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	if strings.Contains(r.Stdout, "\x1b") {
		t.Error("escape sequences written to a pipe")
	}
}

func TestChgExitWithHeader(t *testing.T) {
	start := time.Now()
	// %TIME% has centiseconds, so the output changes between runs.
	r := bin.Run(t, testutil.Opts{}, "-n", "0.1", "-g", "echo %TIME%")
	if r.Code != 0 || r.Stderr != "" {
		t.Fatalf("code %d, stderr %q", r.Code, r.Stderr)
	}
	if n := strings.Count(r.Stdout, "Every 0.1s: echo %TIME%"); n < 2 {
		t.Errorf("%d headers in %q", n, r.Stdout)
	}
	host, _ := os.Hostname()
	first := strings.SplitN(r.Stdout, "\n", 3)
	if len(first) < 3 || !strings.Contains(first[0], host+": ") || first[1] != "" || len(first[0]) != 80 {
		t.Errorf("header layout: %q", r.Stdout)
	}
	if time.Since(start) > 10*time.Second {
		t.Error("took too long")
	}
}

func TestErrExit(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "-e", "-n", "0.1", "-t", "echo out & exit 3")
	if r.Code != 8 || r.Stdout != "out \r\n" || r.Stderr != "watch: command exit with a non-zero status (3)\n" {
		t.Errorf("code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	// Without -e a failing command keeps being watched.
	r = bin.Run(t, testutil.Opts{}, "-q", "1", "-n", "0.1", "-t", "exit 3")
	if r.Code != 0 {
		t.Errorf("no -e: code %d, %q", r.Code, r.Stderr)
	}
}

func TestStderrCaptured(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "-t", "-q", "1", "-n", "0.1", "echo", "err", "1>&2")
	if r.Code != 0 || r.Stdout != "err \r\nerr \r\n" || r.Stderr != "" {
		t.Errorf("code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
}

func TestExec(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "-x", "-t", "-q", "1", "-n", "0.1", "cmd", "/c", "echo", "a b")
	if r.Code != 0 || !strings.Contains(r.Stdout, "a b") || strings.Count(r.Stdout, "\n") != 2 {
		t.Errorf("-x: code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{}, "-x", "-q", "1", "wt_no_such_program_zz")
	if r.Code != 4 || !strings.Contains(r.Stderr, "watch: unable to run 'wt_no_such_program_zz'") {
		t.Errorf("-x missing: code %d, stderr %q", r.Code, r.Stderr)
	}
}

func TestIntervalHonoured(t *testing.T) {
	for _, args := range [][]string{{"-n", "0.4"}, {"--interval=0,4"}, {"-n0.4", "-p"}} {
		start := time.Now()
		r := bin.Run(t, testutil.Opts{}, append(append([]string{"-t", "-q", "1"}, args...), "echo", "x")...)
		el := time.Since(start)
		if r.Code != 0 || el < 400*time.Millisecond || el > 5*time.Second {
			t.Errorf("%q: code %d, elapsed %v", args, r.Code, el)
		}
	}
	env := append(os.Environ(), "WATCH_INTERVAL=0.1")
	r := bin.Run(t, testutil.Opts{Env: env}, "-q", "1", "echo", "x")
	if !strings.HasPrefix(r.Stdout, "Every 0.1s: echo x") {
		t.Errorf("WATCH_INTERVAL: %q", r.Stdout)
	}
}

func TestKeepsRunningUntilKilled(t *testing.T) {
	cmd := exec.Command(bin.Path, "-n", "30", "echo", "hello")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() { cmd.Process.Kill(); <-done })

	lines := make(chan string, 10)
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	timeout := time.After(10 * time.Second)
	var got []string
	for len(got) < 3 {
		select {
		case l, ok := <-lines:
			if !ok {
				t.Fatalf("watch exited early; output %q", got)
			}
			got = append(got, l)
		case <-timeout:
			t.Fatalf("no output in time; got %q", got)
		}
	}
	if !strings.HasPrefix(got[0], "Every 30.0s: echo hello") || got[1] != "" || strings.TrimSpace(got[2]) != "hello" {
		t.Errorf("first update: %q", got)
	}
	select {
	case <-done:
		t.Error("watch exited instead of waiting for the next update")
	case <-time.After(300 * time.Millisecond):
	}
}

func TestUsageErrors(t *testing.T) {
	try := "Try 'watch --help' for more information.\n"
	cases := []struct {
		args []string
		msg  string
	}{
		{nil, "watch: no command given\n"},
		{[]string{"-n", "1"}, "watch: no command given\n"},
		{[]string{"-n", "abc", "echo"}, "watch: failed to parse argument: 'abc'\n"},
		{[]string{"-q", "0", "echo"}, "watch: failed to parse argument: '0'\n"},
		{[]string{"-z", "echo"}, "watch: invalid option -- 'z'\n"},
		{[]string{"--bogus", "echo"}, "watch: unrecognized option '--bogus'\n"},
		{[]string{"-n"}, "watch: option requires an argument -- 'n'\n"},
		{[]string{"--differences=x", "echo"}, "watch: invalid argument 'x' for '--differences'\n"},
	}
	for _, c := range cases {
		r := bin.Run(t, testutil.Opts{}, c.args...)
		if r.Code != 1 || r.Stderr != c.msg+try || r.Stdout != "" {
			t.Errorf("watch %q: code %d, stdout %q, stderr %q", c.args, r.Code, r.Stdout, r.Stderr)
		}
	}
	for _, a := range []string{"--help", "-h"} {
		r := bin.Run(t, testutil.Opts{}, a)
		if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: watch") {
			t.Errorf("%s: code %d, %q", a, r.Code, r.Stdout)
		}
	}
	for _, a := range []string{"--version", "-v"} {
		r := bin.Run(t, testutil.Opts{}, a)
		if r.Code != 0 || r.Stdout != "watch (wintools) 0.1\n" {
			t.Errorf("%s: code %d, %q", a, r.Code, r.Stdout)
		}
	}
}

// ---- unit tests ----

func TestParseArgs(t *testing.T) {
	o, err := parseArgs([]string{"-tgex", "-n0.5", "-q", "3", "-d", "--", "-cmd", "-x"})
	if err != nil {
		t.Fatal(err)
	}
	if !o.noTitle || !o.chgExit || !o.errExit || !o.exec || !o.diff || o.diffPerm ||
		o.interval != 500*time.Millisecond || o.equExit != 3 || strings.Join(o.cmd, " ") != "-cmd -x" {
		t.Errorf("parsed %+v", o)
	}
	// Options stop at the first non-option: later dashes belong to COMMAND.
	o, err = parseArgs([]string{"--differences=permanent", "--interval", "1", "dir", "-t"})
	if err != nil || !o.diffPerm || o.noTitle || o.interval != time.Second || len(o.cmd) != 2 {
		t.Errorf("parsed %+v, %v", o, err)
	}
	if _, err := parseArgs([]string{"--help"}); err != errHelp {
		t.Errorf("--help: %v", err)
	}
}

func TestParseInterval(t *testing.T) {
	ok := map[string]time.Duration{
		"2": 2 * time.Second, "0.5": 500 * time.Millisecond, "0,25": 250 * time.Millisecond,
		"0": 100 * time.Millisecond, "0.01": 100 * time.Millisecond, " 3 ": 3 * time.Second,
	}
	for in, want := range ok {
		if got, err := parseInterval(in); err != nil || got != want {
			t.Errorf("parseInterval(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "x", "-1", "NaN", "1s"} {
		if _, err := parseInterval(in); err == nil {
			t.Errorf("parseInterval(%q) accepted", in)
		}
	}
}

func TestHeader(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 15, 0, 0, time.UTC)
	h := header(2*time.Second, "dir", "host", now, 60)
	want := "Every 2.0s: dir" + strings.Repeat(" ", 60-15-30) + "host: Fri Dec 25 10:15:00 2026"
	if h != want || len(h) != 60 {
		t.Errorf("header =\n%q, want\n%q", h, want)
	}
	h = header(250*time.Millisecond, strings.Repeat("x", 100), "host", now, 60)
	if len(h) != 60 || !strings.HasPrefix(h, "Every 0.25s: xxx") || !strings.Contains(h, "... ") {
		t.Errorf("long header = %q", h)
	}
	h = header(time.Second, "cmd", "host", now, 10) // narrower than the right part
	if h != "Every 1.0s: cmd  host: Fri Dec 25 10:15:00 2026" {
		t.Errorf("narrow header = %q", h)
	}
}

func TestFormatInterval(t *testing.T) {
	for d, want := range map[time.Duration]string{
		2 * time.Second: "2.0", 500 * time.Millisecond: "0.5", 250 * time.Millisecond: "0.25", 30 * time.Second: "30.0",
	} {
		if got := formatInterval(d); got != want {
			t.Errorf("formatInterval(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestHighlight(t *testing.T) {
	const on, off = "\x1b[7m", "\x1b[0m"
	cases := []struct{ prev, cur, want string }{
		{"abc", "abc", "abc"},
		{"abc", "abd", "ab" + on + "d" + off},
		{"abc", "xbcde", on + "x" + off + "bc" + on + "de" + off},
		{"a\nb", "a\nc\nz", "a\n" + on + "c" + off + "\n" + on + "z" + off},
		{"héllo", "hallo", "h" + on + "a" + off + "llo"},
	}
	for _, c := range cases {
		if got := highlight(c.prev, c.cur, nil); got != c.want {
			t.Errorf("highlight(%q, %q) = %q, want %q", c.prev, c.cur, got, c.want)
		}
	}
	perm := map[[2]int]bool{}
	highlight("abc", "xbc", perm)
	if got := highlight("xbc", "xbc", perm); got != on+"x"+off+"bc" {
		t.Errorf("permanent = %q", got)
	}
}

func TestClip(t *testing.T) {
	cases := []struct {
		s    string
		rows int
		want string
	}{
		{"a\nb\nc\n", 2, "a\nb"},
		{"a\nb\n", 5, "a\nb"},
		{"a", 1, "a"},
		{"a\nb", 0, ""},
	}
	for _, c := range cases {
		if got := clip(c.s, c.rows); got != c.want {
			t.Errorf("clip(%q, %d) = %q, want %q", c.s, c.rows, got, c.want)
		}
	}
}

func TestCommandLine(t *testing.T) {
	c := command(options{cmd: []string{"echo", `"a  b"`}})
	if c.SysProcAttr == nil || !strings.HasSuffix(c.SysProcAttr.CmdLine, `/s /c "echo "a  b""`) {
		t.Errorf("shell command line = %q", c.SysProcAttr.CmdLine)
	}
	c = command(options{exec: true, cmd: []string{"prog", "a b"}})
	if c.SysProcAttr != nil || len(c.Args) != 2 || c.Args[1] != "a b" {
		t.Errorf("exec args = %q", c.Args)
	}
}
