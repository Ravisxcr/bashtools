package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"wintools/internal/proc"
	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("uptime")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

func TestDefault(t *testing.T) {
	r := bin.Run(t, testutil.Opts{})
	re := regexp.MustCompile(`^ \d\d:\d\d:\d\d up (\d+ days?, )?(\d+ min|[ \d]\d:\d\d),\s+\d+ users?,  load average: 0\.00, 0\.00, 0\.00\n$`)
	if r.Code != 0 || !re.MatchString(r.Stdout) {
		t.Errorf("uptime: code %d, %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
}

func TestPrettyAndSince(t *testing.T) {
	for _, a := range []string{"-p", "--pretty"} {
		r := bin.Run(t, testutil.Opts{}, a)
		if r.Code != 0 || !regexp.MustCompile(`^up \d+ \w+(, \d+ \w+)*\n$`).MatchString(r.Stdout) {
			t.Errorf("%s: code %d, %q", a, r.Code, r.Stdout)
		}
	}
	for _, a := range []string{"-s", "--since"} {
		r := bin.Run(t, testutil.Opts{}, a)
		got, err := time.ParseInLocation("2006-01-02 15:04:05\n", r.Stdout, time.Local)
		if r.Code != 0 || err != nil {
			t.Fatalf("%s: code %d, %q, %v", a, r.Code, r.Stdout, err)
		}
		want := time.Now().Add(-proc.Uptime())
		if d := want.Sub(got); d < -5*time.Second || d > 5*time.Second {
			t.Errorf("%s: %v, want about %v", a, got, want)
		}
	}
}

func TestErrors(t *testing.T) {
	cases := []struct{ arg, msg string }{
		{"-x", "uptime: invalid option -- 'x'\n"},
		{"--bogus", "uptime: unrecognized option '--bogus'\n"},
		{"extra", "uptime: extra operand 'extra'\n"},
	}
	for _, c := range cases {
		r := bin.Run(t, testutil.Opts{}, c.arg)
		if r.Code != 1 || r.Stderr != c.msg+"Try 'uptime --help' for more information.\n" {
			t.Errorf("uptime %s: code %d, stderr %q", c.arg, r.Code, r.Stderr)
		}
	}
	for _, a := range []string{"--help", "-h"} {
		r := bin.Run(t, testutil.Opts{}, a)
		if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: uptime") {
			t.Errorf("%s: code %d, %q", a, r.Code, r.Stdout)
		}
	}
	for _, a := range []string{"--version", "-V"} {
		r := bin.Run(t, testutil.Opts{}, a)
		if r.Code != 0 || r.Stdout != "uptime (wintools) 0.1\n" {
			t.Errorf("%s: code %d, %q", a, r.Code, r.Stdout)
		}
	}
}

func TestLine(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 15, 0, 0, time.UTC)
	cases := []struct {
		up    time.Duration
		users int
		want  string
	}{
		{3*24*time.Hour + 2*time.Hour + 4*time.Minute, 1, " 10:15:00 up 3 days,  2:04,  1 user,  load average: 0.00, 0.00, 0.00"},
		{24*time.Hour + 12*time.Hour, 2, " 10:15:00 up 1 day, 12:00,  2 users,  load average: 0.00, 0.00, 0.00"},
		{5*time.Minute + 30*time.Second, 0, " 10:15:00 up 5 min,  0 users,  load average: 0.00, 0.00, 0.00"},
		{2 * 24 * time.Hour, 12, " 10:15:00 up 2 days, 0 min, 12 users,  load average: 0.00, 0.00, 0.00"},
	}
	for _, c := range cases {
		if got := line(now, c.up, c.users); got != c.want {
			t.Errorf("line(%v, %d) =\n%q, want\n%q", c.up, c.users, got, c.want)
		}
	}
}

func TestPretty(t *testing.T) {
	day := 24 * time.Hour
	cases := []struct {
		up   time.Duration
		want string
	}{
		{30 * time.Second, "up 0 minutes"},
		{time.Minute, "up 1 minute"},
		{time.Hour + 2*time.Minute, "up 1 hour, 2 minutes"},
		{3*day + 2*time.Hour + 4*time.Minute, "up 3 days, 2 hours, 4 minutes"},
		{8 * day, "up 1 week, 1 day"},
		{366*day + 15*day, "up 1 year, 2 weeks, 2 days"},
	}
	for _, c := range cases {
		if got := pretty(c.up); got != c.want {
			t.Errorf("pretty(%v) = %q, want %q", c.up, got, c.want)
		}
	}
}

func TestSince(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 15, 0, 500e6, time.UTC)
	if got := since(now, 2*time.Hour+30*time.Minute); got != "2026-12-25 07:45:00" {
		t.Errorf("since = %q", got)
	}
}

func TestCountUsers(t *testing.T) {
	if n := countUsers(); n < 0 {
		t.Errorf("countUsers = %d", n)
	}
}
