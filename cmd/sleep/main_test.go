package main

import (
	"math"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("sleep")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

func TestParseInterval(t *testing.T) {
	good := map[string]float64{
		"0": 0, "1": 1, "1.5": 1.5, ".5": 0.5, "2s": 2, "1m": 60, "0.5m": 30,
		"1h": 3600, "1d": 86400, "1e1": 10, "0x1p4": 16, "5.": 5,
	}
	for in, want := range good {
		got, err := parseInterval(in)
		if err != nil || got != want {
			t.Errorf("parseInterval(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"inf", "infinity", "INF", "Infinity", "infs", "infd"} {
		got, err := parseInterval(in)
		if err != nil || !math.IsInf(got, 1) {
			t.Errorf("parseInterval(%q) = %v, %v; want +Inf", in, got, err)
		}
	}
	for _, in := range []string{"", "x", "1x", "s", "-1", "1ss", "nan", "1 ", "1_0", "--1", "1.2.3", "m"} {
		if got, err := parseInterval(in); err == nil {
			t.Errorf("parseInterval(%q) = %v, want error", in, got)
		}
	}
}

func TestToDuration(t *testing.T) {
	if d := toDuration(1.5); d != 1500*time.Millisecond {
		t.Errorf("toDuration(1.5) = %v", d)
	}
	if d := toDuration(1e300); d != time.Duration(math.MaxInt64) {
		t.Errorf("toDuration(1e300) = %v", d)
	}
	if d := toDuration(math.Inf(1)); d != time.Duration(math.MaxInt64) {
		t.Errorf("toDuration(inf) = %v", d)
	}
}

func TestSleeps(t *testing.T) {
	start := time.Now()
	r := bin.Run(t, testutil.Opts{}, "0.1", ".05s", "0.0005m")
	el := time.Since(start)
	if r.Code != 0 || r.Stdout != "" || r.Stderr != "" {
		t.Fatalf("code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	if el < 180*time.Millisecond {
		t.Errorf("slept only %v, want >= 0.18s", el)
	}
	r = bin.Run(t, testutil.Opts{}, "0", "--", "0")
	if r.Code != 0 {
		t.Errorf("sleep 0 -- 0: code %d, %q", r.Code, r.Stderr)
	}
}

func TestInfinity(t *testing.T) {
	for _, arg := range []string{"infinity", "inf"} {
		cmd := exec.Command(bin.Path, arg)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case err := <-done:
			t.Errorf("sleep %s exited early: %v", arg, err)
		case <-time.After(300 * time.Millisecond):
			cmd.Process.Kill()
			<-done
		}
	}
}

func TestErrors(t *testing.T) {
	r := bin.Run(t, testutil.Opts{})
	if r.Code != 1 || !strings.Contains(r.Stderr, "sleep: missing operand") || !strings.Contains(r.Stderr, "Try 'sleep --help'") {
		t.Errorf("no args: code %d, %q", r.Code, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{}, "1x", "0", "abc")
	if r.Code != 1 || !strings.Contains(r.Stderr, "invalid time interval '1x'") ||
		!strings.Contains(r.Stderr, "invalid time interval 'abc'") || strings.Count(r.Stderr, "Try ") != 1 {
		t.Errorf("bad intervals: code %d, %q", r.Code, r.Stderr)
	}
	for _, bad := range []struct{ arg, msg string }{
		{"-1", "invalid option -- '1'"}, {"-x", "invalid option -- 'x'"}, {"--bogus", "unrecognized option '--bogus'"},
	} {
		r = bin.Run(t, testutil.Opts{}, bad.arg)
		if r.Code != 1 || !strings.Contains(r.Stderr, bad.msg) {
			t.Errorf("%s: code %d, %q", bad.arg, r.Code, r.Stderr)
		}
	}
	r = bin.Run(t, testutil.Opts{}, "--", "-1")
	if r.Code != 1 || !strings.Contains(r.Stderr, "invalid time interval '-1'") {
		t.Errorf("-- -1: code %d, %q", r.Code, r.Stderr)
	}
}

func TestHelpVersion(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: sleep") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "sleep (wintools) 0.1\n" {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
}
