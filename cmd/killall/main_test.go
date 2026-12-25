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

	"wintools/internal/proc"
	"wintools/internal/testutil"
)

var bin *testutil.Bin

const sleeperEnv = "WINTOOLS_KILLALL_TEST_SLEEPER"

func TestMain(m *testing.M) {
	// Re-exec mode: a harmless windowless child with a unique image name.
	if os.Getenv(sleeperEnv) == "1" {
		time.Sleep(60 * time.Second)
		os.Exit(0)
	}
	bin = testutil.MustBuild("killall")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

// sleeper is a copy of the test binary running under a unique name. Only
// these processes are ever signalled, always by that exact name (or an
// anchored regex of it).
type sleeper struct {
	name string // image name without .exe
	cmd  *exec.Cmd
	done chan struct{}
	err  error
}

func (s *sleeper) pid() int { return s.cmd.Process.Pid }

func (s *sleeper) exited(within time.Duration) bool {
	select {
	case <-s.done:
		return true
	case <-time.After(within):
		return false
	}
}

func (s *sleeper) running() bool {
	select {
	case <-s.done:
		return false
	default:
		return true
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
	name := "wtkillall_" + hex.EncodeToString(b)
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
	}
	time.Sleep(100 * time.Millisecond)
	return out
}

func expectKilled(t *testing.T, what string, ss []*sleeper) {
	t.Helper()
	for _, s := range ss {
		if !s.exited(10 * time.Second) {
			t.Errorf("%s: pid %d still running", what, s.pid())
		} else if c := s.exitCode(); c != 137 {
			t.Errorf("%s: pid %d exit code %d, want 137", what, s.pid(), c)
		}
	}
}

func TestKillByName(t *testing.T) {
	for _, form := range [][]string{{"-9"}, {"-KILL"}, {"-SIGKILL"}, {"-s", "9"}, {"-skill"}, {"--signal=KILL"}, {"--signal", "9"}} {
		for _, withExe := range []bool{false, true} {
			s := startSleepers(t, 2)
			name := s[0].name
			if withExe {
				name += ".exe"
			}
			r := bin.Run(t, testutil.Opts{}, append(form, name)...)
			if r.Code != 0 || r.Stdout != "" || r.Stderr != "" {
				t.Errorf("killall %q %s: code %d, stdout %q, stderr %q", form, name, r.Code, r.Stdout, r.Stderr)
			}
			expectKilled(t, strings.Join(form, " "), s)
		}
	}
}

func TestVerboseWait(t *testing.T) {
	s := startSleepers(t, 2)
	r := bin.Run(t, testutil.Opts{}, "-9", "-v", "-w", s[0].name)
	if r.Code != 0 {
		t.Fatalf("code %d, stderr %q", r.Code, r.Stderr)
	}
	for _, sl := range s {
		want := "Killed " + sl.name + ".exe(" + strconv.Itoa(sl.pid()) + ") with signal 9\n"
		if !strings.Contains(r.Stdout, want) {
			t.Errorf("stdout %q lacks %q", r.Stdout, want)
		}
		// -w: the process must be gone by the time killall returns. Our
		// Wait goroutine may lag slightly behind, so allow a short grace.
		if !sl.exited(2 * time.Second) {
			t.Errorf("pid %d still running after -w", sl.pid())
		}
	}
}

func TestTermFailsWithoutWindow(t *testing.T) {
	s := startSleepers(t, 1)
	r := bin.Run(t, testutil.Opts{}, s[0].name)
	want := s[0].name + ".exe(" + strconv.Itoa(s[0].pid()) + "): cannot deliver SIGTERM gracefully"
	if r.Code != 1 || !strings.Contains(r.Stderr, want) {
		t.Errorf("code %d, stderr %q, want %q", r.Code, r.Stderr, want)
	}
	if !s[0].running() {
		t.Errorf("windowless process was killed by TERM")
	}
	// -q suppresses the complaint but not the status.
	r = bin.Run(t, testutil.Opts{}, "-q", s[0].name)
	if r.Code != 1 || r.Stderr != "" {
		t.Errorf("-q: code %d stderr %q", r.Code, r.Stderr)
	}
	// Signal 0 only checks existence and counts as success.
	r = bin.Run(t, testutil.Opts{}, "-0", "-v", s[0].name)
	if r.Code != 0 || !strings.Contains(r.Stdout, "with signal 0") || !s[0].running() {
		t.Errorf("-0: code %d stdout %q stderr %q", r.Code, r.Stdout, r.Stderr)
	}
}

func TestInteractive(t *testing.T) {
	s := startSleepers(t, 1)
	prompt := "Kill " + s[0].name + ".exe(" + strconv.Itoa(s[0].pid()) + ") ? (y/N) "
	for _, ans := range []string{"n\n", "\n", ""} {
		r := bin.Run(t, testutil.Opts{Stdin: ans}, "-9", "-i", s[0].name)
		if r.Code != 1 || r.Stdout != prompt || r.Stderr != "" {
			t.Errorf("answer %q: code %d stdout %q stderr %q", ans, r.Code, r.Stdout, r.Stderr)
		}
		if !s[0].running() {
			t.Fatalf("answer %q killed the process", ans)
		}
	}
	r := bin.Run(t, testutil.Opts{Stdin: "y\n"}, "-9", "-i", s[0].name)
	if r.Code != 0 || r.Stdout != prompt {
		t.Errorf("answer y: code %d stdout %q stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	expectKilled(t, "-i y", s)
}

func TestCaseAndRegex(t *testing.T) {
	s := startSleepers(t, 1)
	upper := strings.ToUpper(s[0].name)

	r := bin.Run(t, testutil.Opts{}, "-9", upper)
	if r.Code != 1 || r.Stderr != upper+": no process found\n" || !s[0].running() {
		t.Errorf("case-sensitive: code %d stderr %q", r.Code, r.Stderr)
	}
	// A prefix is not an exact match, even with -e.
	r = bin.Run(t, testutil.Opts{}, "-9", "-e", s[0].name[:len(s[0].name)-2])
	if r.Code != 1 || !strings.Contains(r.Stderr, "no process found") || !s[0].running() {
		t.Errorf("prefix: code %d stderr %q", r.Code, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{}, "-9", "-I", "-e", upper)
	if r.Code != 0 || r.Stderr != "" {
		t.Errorf("-I: code %d stderr %q", r.Code, r.Stderr)
	}
	expectKilled(t, "-I", s)

	s = startSleepers(t, 2)
	r = bin.Run(t, testutil.Opts{}, "-9", "-r", "-v", "^"+s[0].name+`\.exe$`)
	if r.Code != 0 || strings.Count(r.Stdout, "Killed ") != 2 {
		t.Errorf("-r: code %d stdout %q stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	expectKilled(t, "-r", s)

	s = startSleepers(t, 1)
	r = bin.Run(t, testutil.Opts{}, "-9", "-r", "-I", "^"+strings.ToUpper(s[0].name)+"$")
	if r.Code != 0 {
		t.Errorf("-r -I: code %d stderr %q", r.Code, r.Stderr)
	}
	expectKilled(t, "-r -I", s)

	r = bin.Run(t, testutil.Opts{}, "-r", "(")
	if r.Code != 1 || !strings.Contains(r.Stderr, "Bad regular expression") {
		t.Errorf("bad regex: code %d stderr %q", r.Code, r.Stderr)
	}
}

func TestMultipleNamesAndPath(t *testing.T) {
	s := startSleepers(t, 1)
	missing := s[0].name + "_missing"
	r := bin.Run(t, testutil.Opts{}, "-9", s[0].name, missing)
	if r.Code != 1 || r.Stderr != missing+": no process found\n" {
		t.Errorf("code %d stderr %q", r.Code, r.Stderr)
	}
	expectKilled(t, "two names", s)

	s = startSleepers(t, 1)
	r = bin.Run(t, testutil.Opts{}, "-9", s[0].cmd.Path)
	if r.Code != 0 || r.Stderr != "" {
		t.Errorf("by path: code %d stderr %q", r.Code, r.Stderr)
	}
	expectKilled(t, "path", s)

	r = bin.Run(t, testutil.Opts{}, "-q", missing)
	if r.Code != 1 || r.Stderr != "" || r.Stdout != "" {
		t.Errorf("-q missing: code %d %q %q", r.Code, r.Stdout, r.Stderr)
	}
}

func TestUserFilter(t *testing.T) {
	s := startSleepers(t, 1)
	r := bin.Run(t, testutil.Opts{}, "-9", "-u", "no_such_user_wt", s[0].name)
	if r.Code != 1 || !strings.Contains(r.Stderr, "no process found") || !s[0].running() {
		t.Errorf("-u other: code %d stderr %q", r.Code, r.Stderr)
	}
	list, err := proc.List()
	if err != nil {
		t.Fatal(err)
	}
	user := ""
	for _, p := range list {
		if int(p.PID) == s[0].pid() {
			user = p.User
		}
	}
	if user == "" {
		t.Skip("cannot determine owner of the sleeper")
	}
	r = bin.Run(t, testutil.Opts{}, "-9", "--user="+user, s[0].name)
	if r.Code != 0 {
		t.Errorf("-u %s: code %d stderr %q", user, r.Code, r.Stderr)
	}
	expectKilled(t, "-u", s)
}

func TestOptions(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: killall") {
		t.Errorf("--help: %d %q", r.Code, r.Stdout)
	}
	for _, a := range []string{"-V", "--version"} {
		r = bin.Run(t, testutil.Opts{}, a)
		if r.Code != 0 || r.Stdout != "killall (wintools) 0.1\n" {
			t.Errorf("%s: %d %q", a, r.Code, r.Stdout)
		}
	}
	for _, a := range []string{"-l", "--list"} {
		r = bin.Run(t, testutil.Opts{}, a)
		if r.Code != 0 || !strings.HasPrefix(r.Stdout, "HUP INT QUIT") || !strings.Contains(r.Stdout, "KILL") || !strings.HasSuffix(r.Stdout, "TERM\n") {
			t.Errorf("%s: %d %q", a, r.Code, r.Stdout)
		}
	}
	r = bin.Run(t, testutil.Opts{})
	if r.Code != 1 || !strings.HasPrefix(r.Stderr, "Usage: killall") {
		t.Errorf("no args: %d %q", r.Code, r.Stderr)
	}
	for _, bad := range [][]string{{"-x", "a"}, {"--bogus", "a"}, {"-s"}, {"-s", "BOGUS", "a"}, {"-u"}, {"--wait=1", "a"}} {
		r = bin.Run(t, testutil.Opts{}, bad...)
		if r.Code != 1 || r.Stdout != "" || !strings.Contains(r.Stderr, "killall: ") {
			t.Errorf("%q: code %d stdout %q stderr %q", bad, r.Code, r.Stdout, r.Stderr)
		}
	}
	r = bin.Run(t, testutil.Opts{}, "-s", "BOGUS", "a")
	if !strings.Contains(r.Stderr, "unknown signal; killall -l lists signals.") {
		t.Errorf("bad signal message %q", r.Stderr)
	}
}

func TestParseArgs(t *testing.T) {
	o, e := parseArgs([]string{"-Iiqrvw", "-HUP", "-u", "bob", "--", "-name"})
	if e != nil || !o.ignoreCase || !o.interactive || !o.quiet || !o.regex || !o.verbose || !o.wait ||
		o.signal != 1 || len(o.users) != 1 || o.users[0] != "bob" || len(o.names) != 1 || o.names[0] != "-name" {
		t.Errorf("parse: %+v %v", o, e)
	}
	o, e = parseArgs([]string{"-sINT", "a", "b"})
	if e != nil || o.signal != 2 || len(o.names) != 2 {
		t.Errorf("-sINT: %+v %v", o, e)
	}
}

func TestMatcher(t *testing.T) {
	mk := func(name string, o options) *matcher {
		m, err := newMatcher(name, &o)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	p := &proc.Info{Name: "Notepad.exe", Path: `C:\Windows\notepad.exe`}
	cases := []struct {
		name string
		o    options
		want bool
	}{
		{"Notepad", options{}, true},
		{"Notepad.exe", options{}, true},
		{"notepad", options{}, false},
		{"notepad", options{ignoreCase: true}, true},
		{"Note", options{}, false},
		{"Note.ad", options{}, false}, // '.' is literal without -r
		{"Note.ad", options{regex: true}, true},
		{"^Note$", options{regex: true}, false},
		{"pad", options{regex: true}, true},
		{"^NOTEPAD$", options{regex: true, ignoreCase: true}, true},
		{`C:\Windows\notepad.exe`, options{}, true},
		{`c:\windows\NOTEPAD`, options{}, true},
		{`C:/Windows/notepad.exe`, options{}, true},
		{`D:\notepad.exe`, options{}, false},
	}
	for _, c := range cases {
		if got := mk(c.name, c.o).match(p); got != c.want {
			t.Errorf("match(%q, %+v) = %v, want %v", c.name, c.o, got, c.want)
		}
	}
}

func TestCandidatesExcludeSelfAndAncestors(t *testing.T) {
	now := time.Now()
	list := []proc.Info{
		{PID: 0, Name: "Idle"},
		{PID: 4, PPID: 0, Name: "System", Start: now.Add(-5 * time.Hour)},
		{PID: 100, PPID: 4, Name: "shell.exe", Start: now.Add(-4 * time.Hour)},
		{PID: 200, PPID: 100, Name: "killall.exe", Start: now.Add(-time.Minute)},
		{PID: 300, PPID: 100, Name: "other.exe", Start: now},
	}
	got := candidates(list, 200)
	if len(got) != 1 || got[0].PID != 300 {
		t.Errorf("candidates = %+v", got)
	}
}

func TestSignalList(t *testing.T) {
	s := signalList()
	for _, line := range strings.Split(strings.TrimSuffix(s, "\n"), "\n") {
		if len(line) > 79 {
			t.Errorf("line too long: %q", line)
		}
	}
	if strings.Fields(s)[8] != "KILL" {
		t.Errorf("order: %q", s)
	}
}
