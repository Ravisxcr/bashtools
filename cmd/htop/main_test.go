package main

import (
	"os"
	"strings"
	"testing"
	"time"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("htop")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

// Only --help, --version and option errors are run end to end: anything
// else would open the console.
func TestOptions(t *testing.T) {
	for _, a := range []string{"--help", "-h"} {
		r := bin.Run(t, testutil.Opts{}, a)
		if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: htop") {
			t.Errorf("%s: %d %q", a, r.Code, r.Stdout)
		}
	}
	for _, a := range []string{"--version", "-V"} {
		r := bin.Run(t, testutil.Opts{}, a)
		if r.Code != 0 || r.Stdout != "htop (wintools) 0.1\n" {
			t.Errorf("%s: %d %q", a, r.Code, r.Stdout)
		}
	}
	bad := []struct {
		args []string
		msg  string
	}{
		{[]string{"-Z"}, "invalid option -- 'Z'"},
		{[]string{"-tZ"}, "invalid option -- 'Z'"},
		{[]string{"--bogus"}, "unrecognized option '--bogus'"},
		{[]string{"-d"}, "option requires an argument -- 'd'"},
		{[]string{"-d", "0"}, "invalid delay '0'"},
		{[]string{"--delay=x"}, "invalid delay 'x'"},
		{[]string{"-p", "abc"}, "invalid PID list 'abc'"},
		{[]string{"-s", "nope"}, "invalid sort column 'nope'"},
		{[]string{"--sort-key"}, "requires an argument"},
		{[]string{"extra"}, "unexpected argument 'extra'"},
	}
	for _, b := range bad {
		r := bin.Run(t, testutil.Opts{}, b.args...)
		if r.Code != 2 || !strings.Contains(r.Stderr, b.msg) ||
			!strings.Contains(r.Stderr, "Try 'htop --help' for more information.") || r.Stdout != "" {
			t.Errorf("%q: code %d, stdout %q, stderr %q", b.args, r.Code, r.Stdout, r.Stderr)
		}
	}
}

func TestParseArgs(t *testing.T) {
	o := parseArgs([]string{"-d", "5", "-u", "alice", "-p", "1,2", "-p3", "-s", "PERCENT_MEM", "-tCM"})
	if o.delay != 500*time.Millisecond || o.users != "alice" || len(o.pids) != 3 || o.sortCol != colMEM ||
		!o.tree || !o.noColor || !o.noMouse {
		t.Errorf("options %+v", o)
	}
	o = parseArgs([]string{"--delay=20", "--sort-key", "TIME", "--tree", "--no-colour", "--user=bob", "--pid=7"})
	if o.delay != 2*time.Second || o.sortCol != colTIME || !o.tree || !o.noColor || o.users != "bob" || !o.pids[7] {
		t.Errorf("long options %+v", o)
	}
	o = parseArgs(nil)
	if o.delay != 1500*time.Millisecond || o.sortCol != colCPU || o.tree {
		t.Errorf("defaults %+v", o)
	}
}
