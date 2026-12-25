package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("date")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

func runOK(t *testing.T, args ...string) string {
	t.Helper()
	r := bin.Run(t, testutil.Opts{}, args...)
	if r.Code != 0 || r.Stderr != "" {
		t.Fatalf("date %q: code %d, stdout %q, stderr %q", args, r.Code, r.Stdout, r.Stderr)
	}
	return r.Stdout
}

func TestDefaultOutput(t *testing.T) {
	out := runOK(t)
	re := regexp.MustCompile(`^(Mon|Tue|Wed|Thu|Fri|Sat|Sun) [A-Z][a-z]{2} [ 123]\d \d\d:\d\d:\d\d \S+ \d{4}\n$`)
	if !re.MatchString(out) {
		t.Errorf("date = %q", out)
	}
	if out := runOK(t, "-u"); !strings.Contains(out, " UTC ") {
		t.Errorf("date -u = %q", out)
	}
}

func TestDateOption(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"-u", "-d", "@0"}, "Thu Jan  1 00:00:00 UTC 1970\n"},
		{[]string{"-u", "--date=@1798193700"}, "Fri Dec 25 10:15:00 UTC 2026\n"},
		{[]string{"-ud", "2026-12-25 10:15:00", "+%F %T"}, "2026-12-25 10:15:00\n"},
		{[]string{"-u", "-d", "2026-12-25T10:15:00+05:30", "+%F %T %Z"}, "2026-12-25 04:45:00 UTC\n"},
		{[]string{"-u", "-d", "2026-12-25 +2 days", "+%F %T"}, "2026-12-27 00:00:00\n"},
		{[]string{"-u", "-d", "2026-12-25 10:00 3 hours ago", "+%F %T"}, "2026-12-25 07:00:00\n"},
		{[]string{"-u", "-R", "-d", "@1798193700"}, "Fri, 25 Dec 2026 10:15:00 +0000\n"},
		{[]string{"-u", "-I", "-d", "@1798193700"}, "2026-12-25\n"},
		{[]string{"-u", "-Ihours", "-d", "@1798193700"}, "2026-12-25T10+00:00\n"},
		{[]string{"-u", "-Iminutes", "-d", "@1798193700"}, "2026-12-25T10:15+00:00\n"},
		{[]string{"-u", "--iso-8601=seconds", "-d", "@1798193700"}, "2026-12-25T10:15:00+00:00\n"},
		{[]string{"-u", "-Ins", "-d", "@1798193700.5"}, "2026-12-25T10:15:00,500000000+00:00\n"},
		{[]string{"-u", "-Is", "-d", "@1798193700"}, "2026-12-25T10:15:00+00:00\n"},
		{[]string{"-u", "--rfc-3339=date", "-d", "@1798193700"}, "2026-12-25\n"},
		{[]string{"-u", "--rfc-3339=seconds", "-d", "@1798193700"}, "2026-12-25 10:15:00+00:00\n"},
		{[]string{"-u", "--rfc-3339", "ns", "-d", "@1798193700.25"}, "2026-12-25 10:15:00.250000000+00:00\n"},
		{[]string{"-d", "@1798193700", "+%s"}, "1798193700\n"},
		{[]string{"--", "+%%"}, "%\n"},
	}
	for _, c := range cases {
		if got := runOK(t, c.args...); got != c.want {
			t.Errorf("date %q = %q, want %q", c.args, got, c.want)
		}
	}
}

func TestDateRoundTrip(t *testing.T) {
	// The default output and -R output parse back to the same instant.
	for _, f := range []string{"-R", "--rfc-3339=seconds", "-Iseconds"} {
		out := strings.TrimSpace(runOK(t, f, "-d", "@1798193700"))
		if got := runOK(t, "-d", out, "+%s"); got != "1798193700\n" {
			t.Errorf("round trip %s %q = %q", f, out, got)
		}
	}
	out := strings.TrimSpace(runOK(t, "-u", "-d", "@1798193700"))
	if got := runOK(t, "-u", "-d", out, "+%s"); got != "1798193700\n" {
		t.Errorf("round trip default %q = %q", out, got)
	}
}

func TestReferenceAndFile(t *testing.T) {
	dir := t.TempDir()
	p := testutil.WriteFile(t, dir, "f.txt", "x")
	when := time.Date(2020, 2, 29, 12, 34, 56, 0, time.UTC)
	if err := os.Chtimes(p, when, when); err != nil {
		t.Fatal(err)
	}
	if got := runOK(t, "-u", "-r", p, "+%F %T"); got != "2020-02-29 12:34:56\n" {
		t.Errorf("-r = %q", got)
	}
	if got := runOK(t, "-u", "--reference="+p, "+%F"); got != "2020-02-29\n" {
		t.Errorf("--reference = %q", got)
	}
	r := bin.Run(t, testutil.Opts{}, "-r", filepath.Join(dir, "missing"))
	if r.Code != 1 || !strings.Contains(r.Stderr, "No such file or directory") {
		t.Errorf("-r missing: code %d, %q", r.Code, r.Stderr)
	}

	df := testutil.WriteFile(t, dir, "dates", "@0\r\nbogus\n2026-12-25 10:15\n")
	r = bin.Run(t, testutil.Opts{}, "-u", "-f", df, "+%F %R")
	if r.Code != 1 || r.Stdout != "1970-01-01 00:00\n2026-12-25 10:15\n" || r.Stderr != "date: invalid date 'bogus'\n" {
		t.Errorf("-f: code %d, %q, %q", r.Code, r.Stdout, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Stdin: "@86400\n"}, "-u", "--file=-", "+%F")
	if r.Code != 0 || r.Stdout != "1970-01-02\n" {
		t.Errorf("-f -: code %d, %q, %q", r.Code, r.Stdout, r.Stderr)
	}
}

func TestErrors(t *testing.T) {
	try := "Try 'date --help' for more information.\n"
	cases := []struct {
		args []string
		msg  string
	}{
		{[]string{"-d", "garbage"}, "date: invalid date 'garbage'\n"},
		{[]string{"-d", "now", "-r", "x"}, "date: the options to specify dates for printing are mutually exclusive\n"},
		{[]string{"-R", "-I"}, "date: multiple output formats specified\n"},
		{[]string{"-R", "+%s"}, "date: multiple output formats specified\n"},
		{[]string{"+%s", "+%s"}, "date: extra operand '+%s'\n" + try},
		{[]string{"-x"}, "date: invalid option -- 'x'\n" + try},
		{[]string{"--bogus"}, "date: unrecognized option '--bogus'\n" + try},
		{[]string{"-d"}, "date: option requires an argument -- 'd'\n" + try},
		{[]string{"--date"}, "date: option '--date' requires an argument\n" + try},
	}
	for _, c := range cases {
		r := bin.Run(t, testutil.Opts{}, c.args...)
		if r.Code != 1 || r.Stderr != c.msg || r.Stdout != "" {
			t.Errorf("date %q: code %d, stdout %q, stderr %q", c.args, r.Code, r.Stdout, r.Stderr)
		}
	}
	r := bin.Run(t, testutil.Opts{}, "-Ifoo")
	if r.Code != 1 || !strings.HasPrefix(r.Stderr, "date: invalid argument 'foo' for '--iso-8601'\nValid arguments are:") {
		t.Errorf("-Ifoo: code %d, %q", r.Code, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{}, "--rfc-3339=hours")
	if r.Code != 1 || !strings.HasPrefix(r.Stderr, "date: invalid argument 'hours' for '--rfc-3339'") {
		t.Errorf("--rfc-3339=hours: code %d, %q", r.Code, r.Stderr)
	}
}

func TestNeverSetsClock(t *testing.T) {
	before := time.Now()
	for _, args := range [][]string{{"-s", "2000-01-01"}, {"--set=2000-01-01"}, {"010100002000"}, {"-u", "1225101526"}} {
		r := bin.Run(t, testutil.Opts{}, args...)
		if r.Code != 1 || !strings.Contains(r.Stderr, "setting the system clock is not supported") || r.Stdout != "" {
			t.Errorf("date %q: code %d, %q, %q", args, r.Code, r.Stdout, r.Stderr)
		}
	}
	if time.Since(before) < 0 || time.Since(before) > time.Minute {
		t.Error("system clock moved")
	}
}

func TestOptions(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: date") || !strings.Contains(r.Stdout, "%:::z") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "date (wintools) 0.1\n" {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
}

// ---- unit tests ----

var ist = time.FixedZone("IST", 5*3600+1800)

func TestStrftime(t *testing.T) {
	tm := time.Date(2026, 12, 25, 10, 15, 7, 123456789, ist) // a Friday
	cases := []struct{ f, want string }{
		{defaultFormat, "Fri Dec 25 10:15:07 IST 2026"},
		{rfcEmail, "Fri, 25 Dec 2026 10:15:07 +0530"},
		{"%Y %m %d %H %M %S", "2026 12 25 10 15 07"},
		{"%N|%3N|%6N|%12N", "123456789|123|123456|123456789000"},
		{"%z|%:z|%::z|%:::z", "+0530|+05:30|+05:30:00|+05:30"},
		{"%Z %a %A %b %B %h", "IST Fri Friday Dec December Dec"},
		{"%j %u %w %q", "359 5 5 4"},
		{"%s", "1798173907"},
		{"%e|%p|%I|%l|%k|%P", "25|AM|10|10|10|am"},
		{"%F|%T|%D|%R|%r", "2026-12-25|10:15:07|12/25/26|10:15|10:15:07 AM"},
		{"%c|%x|%X", "Fri Dec 25 10:15:07 2026|12/25/26|10:15:07"},
		{"%C %y %G %g %V %U %W", "20 26 2026 26 52 51 51"},
		{"a%nb%tc%%d", "a\nb\tc%d"},
		{"%^a %^B %#Z %#p %#a", "FRI DECEMBER ist am FRI"},
		{"%10A|%-10A|%010d|%_5Y|%-j|%3e", "    Friday|Friday|0000000025| 2026|359| 25"},
		{"%Ey %OH", "26 10"},
		{"%Q|%:Y|%", "%Q|%:Y|%"},
		{"%5%", "    %"},
	}
	for _, c := range cases {
		if got := strftime(c.f, tm); got != c.want {
			t.Errorf("strftime(%q) = %q, want %q", c.f, got, c.want)
		}
	}
	early := time.Date(2027, 1, 3, 0, 5, 9, 0, time.UTC) // Sunday; ISO week 53 of 2026
	cases = []struct{ f, want string }{
		{"%e|%-d|%_m|%-m|%k|%l|%I %p|%-I", " 3|3| 1|1| 0|12|12 AM|12"},
		{"%G-W%V-%u %g", "2026-W53-7 26"},
		{"%U %W %j %w %u", "01 00 003 0 7"},
		{"%z %:z %:::z %Z", "+0000 +00:00 +00 UTC"},
		{"%-N|%N", "0|000000000"},
	}
	for _, c := range cases {
		if got := strftime(c.f, early); got != c.want {
			t.Errorf("strftime(%q, early) = %q, want %q", c.f, got, c.want)
		}
	}
	neg := time.Date(2026, 6, 1, 15, 0, 0, 0, time.FixedZone("X", -(3*3600+30*60)))
	if got := strftime("%z %:z %:::z %I %p", neg); got != "-0330 -03:30 -03:30 03 PM" {
		t.Errorf("negative zone: %q", got)
	}
	if got := strftime("%Y %C %y", time.Date(987, 1, 1, 0, 0, 0, 0, time.UTC)); got != "0987 09 87" {
		t.Errorf("year 987: %q", got)
	}
}

func TestZone(t *testing.T) {
	cases := []struct {
		off, colons int
		want        string
	}{
		{0, 0, "+0000"}, {19800, 1, "+05:30"}, {-14400, 0, "-0400"}, {-14400, 3, "-04"},
		{3600*5 + 1800 + 15, 2, "+05:30:15"}, {3600*5 + 1800 + 15, 3, "+05:30:15"}, {20700, 3, "+05:45"},
	}
	for _, c := range cases {
		if got := zone(c.off, c.colons); got != c.want {
			t.Errorf("zone(%d, %d) = %q, want %q", c.off, c.colons, got, c.want)
		}
	}
}

func TestParseDate(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 15, 0, 0, time.UTC)
	cases := []struct{ in, want string }{
		{"now", "2026-12-25 10:15:00"},
		{"today", "2026-12-25 10:15:00"},
		{"", "2026-12-25 00:00:00"},
		{"yesterday", "2026-12-24 10:15:00"},
		{"tomorrow", "2026-12-26 10:15:00"},
		{"midnight", "2026-12-25 00:00:00"},
		{"tomorrow noon", "2026-12-26 12:00:00"},
		{"2 days ago", "2026-12-23 10:15:00"},
		{"+3 hours", "2026-12-25 13:15:00"},
		{"-90 min", "2026-12-25 08:45:00"},
		{"+3days", "2026-12-28 10:15:00"},
		{"1 week", "2027-01-01 10:15:00"},
		{"next month", "2027-01-25 10:15:00"},
		{"last year", "2025-12-25 10:15:00"},
		{"fortnight ago", "2026-12-11 10:15:00"},
		{"1 day 2 hours ago", "2026-12-26 08:15:00"}, // ago binds to the item before it
		{"30 seconds", "2026-12-25 10:15:30"},
		{"10:30", "2026-12-25 10:30:00"},
		{"10:30:15", "2026-12-25 10:30:15"},
		{"2026-01-31", "2026-01-31 00:00:00"},
		{"2026-01-31 +1 month", "2026-03-03 00:00:00"},
		{"2026-01-31 08:00", "2026-01-31 08:00:00"},
		{"2026-01-31T08:00:05", "2026-01-31 08:00:05"},
		{"2026-01-31t08:00:05z", "2026-01-31 08:00:05"},
		{"2026-01-31 08:00 tomorrow", "2026-02-01 08:00:00"},
		{"12/24/2026", "2026-12-24 00:00:00"},
		{"Thu Dec 24 09:00:00 UTC 2026", "2026-12-24 09:00:00"},
		{"Thu, 24 Dec 2026 15:30:00 +0530", "2026-12-24 10:00:00"},
		{"2026-12-24T15:30:00+05:30", "2026-12-24 10:00:00"},
		{"  NOW  ", "2026-12-25 10:15:00"},
		{"@86400", "1970-01-02 00:00:00"},
		{"@-1", "1969-12-31 23:59:59"},
	}
	for _, c := range cases {
		got, err := parseDate(c.in, now, time.UTC)
		if err != nil {
			t.Errorf("parseDate(%q): %v", c.in, err)
			continue
		}
		if s := got.UTC().Format("2006-01-02 15:04:05"); s != c.want {
			t.Errorf("parseDate(%q) = %s, want %s", c.in, s, c.want)
		}
	}
	for _, in := range []string{"garbage", "3", "+3", "ago", "2 ago", "next", "next potato", "5 bananas", "@", "@1.x", "@abc", "2026-13-01", "25:00"} {
		if got, err := parseDate(in, now, time.UTC); err == nil {
			t.Errorf("parseDate(%q) = %v, want error", in, got)
		}
	}
	// Interpretation in a zone: local wall clock, and a UTC designator.
	got, _ := parseDate("2026-12-25 10:00", now, ist)
	if got.UTC().Format("15:04") != "04:30" {
		t.Errorf("IST wall time -> %v", got.UTC())
	}
	got, _ = parseDate("2026-12-25 10:00 UTC", now, ist)
	if got.UTC().Format("15:04") != "10:00" {
		t.Errorf("UTC designator -> %v", got.UTC())
	}
	got, _ = parseDate("@1.25", now, ist)
	if got.UnixNano() != 1250000000 {
		t.Errorf("@1.25 -> %d", got.UnixNano())
	}
}

func TestFormatArgs(t *testing.T) {
	iso := map[string]string{
		"": "%Y-%m-%d", "date": "%Y-%m-%d", "d": "%Y-%m-%d", "h": "%Y-%m-%dT%H%:z",
		"min": "%Y-%m-%dT%H:%M%:z", "seconds": "%Y-%m-%dT%H:%M:%S%:z", "ns": "%Y-%m-%dT%H:%M:%S,%N%:z",
	}
	for in, want := range iso {
		if got, err := isoFormat(in); err != nil || got != want {
			t.Errorf("isoFormat(%q) = %q, %v", in, got, err)
		}
	}
	if _, err := isoFormat("x"); err == nil {
		t.Error("isoFormat(x) accepted")
	}
	for in, want := range map[string]string{"date": "%Y-%m-%d", "s": "%Y-%m-%d %H:%M:%S%:z", "ns": "%Y-%m-%d %H:%M:%S.%N%:z"} {
		if got, err := rfc3339Format(in); err != nil || got != want {
			t.Errorf("rfc3339Format(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "hours", "x"} {
		if _, err := rfc3339Format(in); err == nil {
			t.Errorf("rfc3339Format(%q) accepted", in)
		}
	}
}
