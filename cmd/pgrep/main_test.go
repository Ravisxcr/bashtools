package main

import (
	"crypto/rand"
	"encoding/hex"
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

const sleeperEnv = "WINTOOLS_PGREP_TEST_SLEEPER"

func TestMain(m *testing.M) {
	// Re-exec mode: a harmless child with a unique image name to look up.
	if os.Getenv(sleeperEnv) == "1" {
		time.Sleep(60 * time.Second)
		os.Exit(0)
	}
	bin = testutil.MustBuild("pgrep")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

// sleeper is a copy of the test binary running under a unique name.
type sleeper struct {
	name string // image name without .exe
	cmd  *exec.Cmd
}

func (s *sleeper) pid() string { return strconv.Itoa(s.cmd.Process.Pid) }

func uniqueName(t *testing.T) string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return "wtsleeper_" + hex.EncodeToString(b)
}

// startSleepers starts n copies of the test binary named <unique>.exe, each
// with the given extra argument, and kills them on cleanup.
func startSleepers(t *testing.T, n int, extra string) []*sleeper {
	t.Helper()
	name := uniqueName(t)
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
		cmd := exec.Command(exe, "-test.run=^$", extra)
		cmd.Env = append(os.Environ(), sleeperEnv+"=1")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() { cmd.Wait(); close(done) }()
		t.Cleanup(func() { cmd.Process.Kill(); <-done })
		out = append(out, &sleeper{name, cmd})
		time.Sleep(30 * time.Millisecond) // distinct start times for -n/-o
	}
	return out
}

func TestFindByName(t *testing.T) {
	s := startSleepers(t, 2, "marker")
	want := s[0].pid() + "\n" + s[1].pid() + "\n"
	if s[0].cmd.Process.Pid > s[1].cmd.Process.Pid {
		want = s[1].pid() + "\n" + s[0].pid() + "\n"
	}
	for _, args := range [][]string{
		{s[0].name}, {s[0].name + ".exe"}, {"-x", s[0].name}, {"-x", s[0].name + ".exe"},
		{"^" + s[0].name + "$"}, {"-i", strings.ToUpper(s[0].name)}, {"-ix", strings.ToUpper(s[0].name)},
	} {
		r := bin.Run(t, testutil.Opts{}, args...)
		if r.Code != 0 || r.Stdout != want {
			t.Errorf("pgrep %q: code %d, stdout %q, want %q, stderr %q", args, r.Code, r.Stdout, want, r.Stderr)
		}
	}
	r := bin.Run(t, testutil.Opts{}, "-x", s[0].name[:len(s[0].name)-1])
	if r.Code != 1 || r.Stdout != "" {
		t.Errorf("-x prefix: code %d, stdout %q", r.Code, r.Stdout)
	}
}

func TestListAndCount(t *testing.T) {
	s := startSleepers(t, 2, "marker-arg")
	r := bin.Run(t, testutil.Opts{}, "-c", "-x", s[0].name)
	if r.Code != 0 || r.Stdout != "2\n" {
		t.Errorf("-c: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "-l", "-x", s[0].name)
	for _, sl := range s {
		if !strings.Contains(r.Stdout, sl.pid()+" "+sl.name+".exe\n") {
			t.Errorf("-l output %q lacks %s", r.Stdout, sl.pid())
		}
	}
	r = bin.Run(t, testutil.Opts{}, "-a", "-x", s[0].name)
	if r.Code != 0 || strings.Count(r.Stdout, "marker-arg") != 2 || !strings.Contains(r.Stdout, s[0].pid()+" ") {
		t.Errorf("-a: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "-d", ",", "-x", s[0].name)
	if r.Code != 0 || strings.Count(r.Stdout, ",") != 1 || !strings.HasSuffix(r.Stdout, "\n") || strings.Count(r.Stdout, "\n") != 1 {
		t.Errorf("-d,: code %d, %q", r.Code, r.Stdout)
	}
}

func TestFullCommandLine(t *testing.T) {
	s := startSleepers(t, 1, "zz-unique-"+uniqueName(t))
	marker := s[0].cmd.Args[2]
	r := bin.Run(t, testutil.Opts{}, "-f", marker)
	if r.Code != 0 || r.Stdout != s[0].pid()+"\n" {
		t.Errorf("-f: code %d, %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	// Without -f the argument is not part of the name.
	r = bin.Run(t, testutil.Opts{}, marker)
	if r.Code != 1 || r.Stdout != "" {
		t.Errorf("no -f: code %d, %q", r.Code, r.Stdout)
	}
}

func TestNewestOldestParent(t *testing.T) {
	s := startSleepers(t, 3, "x")
	r := bin.Run(t, testutil.Opts{}, "-n", "-x", s[0].name)
	if r.Stdout != s[2].pid()+"\n" {
		t.Errorf("-n: %q, want %s", r.Stdout, s[2].pid())
	}
	r = bin.Run(t, testutil.Opts{}, "-o", "-x", s[0].name)
	if r.Stdout != s[0].pid()+"\n" {
		t.Errorf("-o: %q, want %s", r.Stdout, s[0].pid())
	}
	self := strconv.Itoa(os.Getpid())
	r = bin.Run(t, testutil.Opts{}, "-c", "-P", self, s[0].name)
	if r.Stdout != "3\n" {
		t.Errorf("-P self: %q", r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "-P", "4000000000", s[0].name)
	if r.Code != 1 {
		t.Errorf("-P nopid: code %d", r.Code)
	}
	// -v negates all criteria together: our sleepers must not appear.
	r = bin.Run(t, testutil.Opts{}, "-v", "-x", s[0].name)
	if r.Code != 0 || r.Stdout == "" {
		t.Errorf("-v: code %d, %q", r.Code, r.Stdout)
	}
	for _, line := range strings.Split(r.Stdout, "\n") {
		for _, sl := range s {
			if line == sl.pid() {
				t.Errorf("-v listed matching pid %s", line)
			}
		}
	}
}

func TestUser(t *testing.T) {
	s := startSleepers(t, 1, "x")
	user := os.Getenv("USERNAME")
	if user == "" {
		t.Skip("USERNAME not set")
	}
	r := bin.Run(t, testutil.Opts{}, "-u", user, "-x", s[0].name)
	if r.Code != 0 || r.Stdout != s[0].pid()+"\n" {
		t.Errorf("-u %s: code %d, %q", user, r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "-u", "no_such_user_xyz", "-x", s[0].name)
	if r.Code != 1 {
		t.Errorf("-u nobody: code %d, %q", r.Code, r.Stdout)
	}
}

func TestNeverSelf(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "-x", "pgrep")
	if r.Code != 1 || r.Stdout != "" {
		t.Errorf("pgrep matched itself: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "-c", "-x", "pgrep")
	if r.Code != 1 || r.Stdout != "0\n" {
		t.Errorf("-c none: code %d, %q", r.Code, r.Stdout)
	}
}

func TestErrors(t *testing.T) {
	cases := []struct {
		args []string
		msg  string
	}{
		{nil, "pgrep: no matching criteria specified"},
		{[]string{"a", "b"}, "pgrep: only one pattern can be provided"},
		{[]string{"-q", "a"}, "pgrep: invalid option -- 'q'"},
		{[]string{"--signal=9", "a"}, "pgrep: unrecognized option '--signal=9'"},
		{[]string{"a("}, "pgrep: invalid pattern 'a('"},
		{[]string{"-P"}, "pgrep: option requires an argument -- 'P'"},
	}
	for _, c := range cases {
		r := bin.Run(t, testutil.Opts{}, c.args...)
		if r.Code != 2 || !strings.HasPrefix(r.Stderr, c.msg) || !strings.Contains(r.Stderr, "Try 'pgrep --help'") {
			t.Errorf("pgrep %q: code %d, stderr %q", c.args, r.Code, r.Stderr)
		}
	}
}

func TestOptions(t *testing.T) {
	for _, a := range []string{"--help", "-h"} {
		r := bin.Run(t, testutil.Opts{}, a)
		if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: pgrep") {
			t.Errorf("%s: code %d, %q", a, r.Code, r.Stdout)
		}
	}
	for _, a := range []string{"--version", "-V"} {
		r := bin.Run(t, testutil.Opts{}, a)
		if r.Code != 0 || r.Stdout != "pgrep (wintools) 0.1\n" {
			t.Errorf("%s: code %d, %q", a, r.Code, r.Stdout)
		}
	}
}
