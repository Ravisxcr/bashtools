package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wintools/internal/fsutil"
	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("touch")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

// NTFS stores times in 100ns units; allow a small tolerance for equality.
const tol = time.Microsecond

func times(t *testing.T, path string) (atime, mtime time.Time) {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fsutil.AccessTime(fi), fi.ModTime()
}

func near(a, b time.Time, d time.Duration) bool {
	diff := a.Sub(b)
	if diff < 0 {
		diff = -diff
	}
	return diff <= d
}

// setTimes puts a file at known, old times so changes are observable.
func setTimes(t *testing.T, path string, a, m time.Time) {
	t.Helper()
	if err := os.Chtimes(path, a, m); err != nil {
		t.Fatal(err)
	}
}

var (
	oldA = time.Date(2001, 2, 3, 4, 5, 6, 0, time.Local)
	oldM = time.Date(2002, 3, 4, 5, 6, 7, 0, time.Local)
)

func TestCreatesFile(t *testing.T) {
	d := t.TempDir()
	before := time.Now().Add(-2 * time.Second)
	r := bin.Run(t, testutil.Opts{Dir: d}, "new", "new2")
	if r.Code != 0 || r.Stdout != "" || r.Stderr != "" {
		t.Fatalf("code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	for _, n := range []string{"new", "new2"} {
		p := filepath.Join(d, n)
		fi, err := os.Stat(p)
		if err != nil || fi.Size() != 0 {
			t.Fatalf("%s not created empty: %v", n, err)
		}
		if fi.ModTime().Before(before) {
			t.Errorf("%s mtime %v too old", n, fi.ModTime())
		}
	}
}

func TestUpdatesExistingToNow(t *testing.T) {
	d := t.TempDir()
	p := testutil.WriteFile(t, d, "f", "keep")
	setTimes(t, p, oldA, oldM)
	before := time.Now().Add(-2 * time.Second)
	r := bin.Run(t, testutil.Opts{Dir: d}, "f")
	if r.Code != 0 {
		t.Fatalf("code %d, %q", r.Code, r.Stderr)
	}
	a, m := times(t, p)
	if a.Before(before) || m.Before(before) {
		t.Errorf("times not updated: atime %v mtime %v", a, m)
	}
	if testutil.ReadFile(t, p) != "keep" {
		t.Error("content changed")
	}
}

func TestNoCreate(t *testing.T) {
	d := t.TempDir()
	for _, f := range []string{"-c", "--no-create"} {
		r := bin.Run(t, testutil.Opts{Dir: d}, f, "missing")
		if r.Code != 0 || r.Stderr != "" {
			t.Errorf("%s: code %d, %q", f, r.Code, r.Stderr)
		}
		if testutil.Exists(filepath.Join(d, "missing")) {
			t.Errorf("%s created the file", f)
		}
	}
	// -c still updates existing files.
	p := testutil.WriteFile(t, d, "f", "")
	setTimes(t, p, oldA, oldM)
	r := bin.Run(t, testutil.Opts{Dir: d}, "-c", "-d", "2010-01-01", "f")
	if _, m := times(t, p); r.Code != 0 || !m.Equal(time.Date(2010, 1, 1, 0, 0, 0, 0, time.Local)) {
		t.Errorf("-c existing: code %d, mtime %v", r.Code, m)
	}
}

func TestDateStrings(t *testing.T) {
	cases := []struct {
		in   string
		want time.Time
	}{
		{"2024-01-02", time.Date(2024, 1, 2, 0, 0, 0, 0, time.Local)},
		{"2024-01-02 03:04", time.Date(2024, 1, 2, 3, 4, 0, 0, time.Local)},
		{"2024-01-02 03:04:05", time.Date(2024, 1, 2, 3, 4, 5, 0, time.Local)},
		{"2024-01-02T03:04", time.Date(2024, 1, 2, 3, 4, 0, 0, time.Local)},
		{"2024-01-02T03:04:05", time.Date(2024, 1, 2, 3, 4, 5, 0, time.Local)},
		{"2024-03-04T05:06:07Z", time.Date(2024, 3, 4, 5, 6, 7, 0, time.UTC)},
		{"2024-03-04T05:06:07.25+02:00", time.Date(2024, 3, 4, 3, 6, 7, 250e6, time.UTC)},
		{"@1700000000", time.Unix(1700000000, 0)},
		{"@1700000000.5", time.Unix(1700000000, 5e8)},
		{"  2024-01-02  ", time.Date(2024, 1, 2, 0, 0, 0, 0, time.Local)},
	}
	d := t.TempDir()
	p := testutil.WriteFile(t, d, "f", "")
	for _, c := range cases {
		for _, form := range [][]string{{"-d", c.in}, {"--date=" + c.in}, {"--date", c.in}} {
			setTimes(t, p, oldA, oldM)
			r := bin.Run(t, testutil.Opts{Dir: d}, append(form, "f")...)
			if r.Code != 0 {
				t.Errorf("%q: code %d, %q", form, r.Code, r.Stderr)
				continue
			}
			a, m := times(t, p)
			if !near(a, c.want, tol) || !near(m, c.want, tol) {
				t.Errorf("%q: atime %v mtime %v, want %v", form, a, m, c.want)
			}
		}
	}
	// Attached short-option value.
	setTimes(t, p, oldA, oldM)
	r := bin.Run(t, testutil.Opts{Dir: d}, "-d2015-06-07", "f")
	if _, m := times(t, p); r.Code != 0 || !m.Equal(time.Date(2015, 6, 7, 0, 0, 0, 0, time.Local)) {
		t.Errorf("-dVALUE: code %d, mtime %v", r.Code, m)
	}
}

func TestDateNow(t *testing.T) {
	d := t.TempDir()
	p := testutil.WriteFile(t, d, "f", "")
	for _, v := range []string{"now", ""} {
		setTimes(t, p, oldA, oldM)
		r := bin.Run(t, testutil.Opts{Dir: d}, "-d", v, "f")
		if _, m := times(t, p); r.Code != 0 || !near(m, time.Now(), time.Minute) {
			t.Errorf("-d %q: code %d, mtime %v", v, r.Code, m)
		}
	}
}

func TestInvalidDate(t *testing.T) {
	d := t.TempDir()
	for _, args := range [][]string{
		{"-d", "yesterday-ish"},
		{"-d", "2024-13-01"},
		{"--date=@abc"},
		{"-t", "abc"},
		{"-t", "1234567"},
		{"-t", "202413011200"},
		{"-t", "202401011200.5"},
		{"-t", "2024010112xx"},
	} {
		r := bin.Run(t, testutil.Opts{Dir: d}, append(args, "f")...)
		if r.Code != 1 || !strings.Contains(r.Stderr, "invalid date format") {
			t.Errorf("%q: code %d, stderr %q", args, r.Code, r.Stderr)
		}
		if testutil.Exists(filepath.Join(d, "f")) {
			t.Errorf("%q: file created despite bad date", args)
		}
	}
}

func TestStamps(t *testing.T) {
	year := time.Now().Year()
	cases := []struct {
		in   string
		want time.Time
	}{
		{"202401020304", time.Date(2024, 1, 2, 3, 4, 0, 0, time.Local)},
		{"202401020304.05", time.Date(2024, 1, 2, 3, 4, 5, 0, time.Local)},
		{"2401020304", time.Date(2024, 1, 2, 3, 4, 0, 0, time.Local)},
		{"6801020304", time.Date(2068, 1, 2, 3, 4, 0, 0, time.Local)},
		{"6901020304", time.Date(1969, 1, 2, 3, 4, 0, 0, time.Local)},
		{"9912312359.59", time.Date(1999, 12, 31, 23, 59, 59, 0, time.Local)},
		{"01020304", time.Date(year, 1, 2, 3, 4, 0, 0, time.Local)},
	}
	d := t.TempDir()
	p := testutil.WriteFile(t, d, "f", "")
	for _, c := range cases {
		setTimes(t, p, oldA, oldM)
		r := bin.Run(t, testutil.Opts{Dir: d}, "-t", c.in, "f")
		if r.Code != 0 {
			t.Errorf("-t %s: code %d, %q", c.in, r.Code, r.Stderr)
			continue
		}
		a, m := times(t, p)
		if !a.Equal(c.want) || !m.Equal(c.want) {
			t.Errorf("-t %s: atime %v mtime %v, want %v", c.in, a, m, c.want)
		}
	}
}

func TestAccessOnly(t *testing.T) {
	d := t.TempDir()
	p := testutil.WriteFile(t, d, "f", "")
	want := time.Date(2020, 5, 6, 7, 8, 9, 0, time.Local)
	for _, args := range [][]string{{"-a"}, {"--time=atime"}, {"--time=access"}, {"--time", "use"}} {
		setTimes(t, p, oldA, oldM)
		r := bin.Run(t, testutil.Opts{Dir: d}, append(args, "-t", "202005060708.09", "f")...)
		a, m := times(t, p)
		if r.Code != 0 || !a.Equal(want) || !m.Equal(oldM) {
			t.Errorf("%q: code %d %q, atime %v (want %v), mtime %v (want %v)", args, r.Code, r.Stderr, a, want, m, oldM)
		}
	}
}

func TestModifyOnly(t *testing.T) {
	d := t.TempDir()
	p := testutil.WriteFile(t, d, "f", "")
	want := time.Date(2020, 5, 6, 7, 8, 9, 0, time.Local)
	for _, args := range [][]string{{"-m"}, {"--time=mtime"}, {"--time=modify"}} {
		setTimes(t, p, oldA, oldM)
		r := bin.Run(t, testutil.Opts{Dir: d}, append(args, "-t", "202005060708.09", "f")...)
		a, m := times(t, p)
		if r.Code != 0 || !m.Equal(want) || !a.Equal(oldA) {
			t.Errorf("%q: code %d %q, atime %v (want %v), mtime %v (want %v)", args, r.Code, r.Stderr, a, oldA, m, want)
		}
	}
	// -a -m together means both.
	setTimes(t, p, oldA, oldM)
	r := bin.Run(t, testutil.Opts{Dir: d}, "-am", "-t", "202005060708.09", "f")
	a, m := times(t, p)
	if r.Code != 0 || !a.Equal(want) || !m.Equal(want) {
		t.Errorf("-am: code %d, atime %v mtime %v", r.Code, a, m)
	}
}

func TestReference(t *testing.T) {
	d := t.TempDir()
	ref := testutil.WriteFile(t, d, "ref", "")
	refA := time.Date(2011, 1, 1, 1, 1, 1, 0, time.Local)
	refM := time.Date(2012, 2, 2, 2, 2, 2, 0, time.Local)
	setTimes(t, ref, refA, refM)
	p := testutil.WriteFile(t, d, "f", "")

	for _, args := range [][]string{{"-r", "ref"}, {"-rref"}, {"--reference=ref"}, {"--reference", "ref"}} {
		setTimes(t, p, oldA, oldM)
		r := bin.Run(t, testutil.Opts{Dir: d}, append(args, "f")...)
		a, m := times(t, p)
		if r.Code != 0 || !a.Equal(refA) || !m.Equal(refM) {
			t.Errorf("%q: code %d %q, atime %v mtime %v", args, r.Code, r.Stderr, a, m)
		}
	}
	// -r creates a missing file with the reference times.
	r := bin.Run(t, testutil.Opts{Dir: d}, "-r", "ref", "created")
	a, m := times(t, filepath.Join(d, "created"))
	if r.Code != 0 || !a.Equal(refA) || !m.Equal(refM) {
		t.Errorf("-r new file: code %d, atime %v mtime %v", r.Code, a, m)
	}
	// -m -r copies only mtime.
	setTimes(t, p, oldA, oldM)
	r = bin.Run(t, testutil.Opts{Dir: d}, "-m", "-r", "ref", "f")
	a, m = times(t, p)
	if r.Code != 0 || !a.Equal(oldA) || !m.Equal(refM) {
		t.Errorf("-m -r: code %d, atime %v mtime %v", r.Code, a, m)
	}
	// Missing reference file.
	r = bin.Run(t, testutil.Opts{Dir: d}, "-r", "nope", "g")
	if r.Code != 1 || !strings.Contains(r.Stderr, "failed to get attributes of 'nope': No such file or directory") {
		t.Errorf("missing ref: code %d, %q", r.Code, r.Stderr)
	}
	if testutil.Exists(filepath.Join(d, "g")) {
		t.Error("g created despite missing reference")
	}
}

func TestDirectoryAndReadOnly(t *testing.T) {
	d := t.TempDir()
	sub := filepath.Join(d, "sub")
	os.Mkdir(sub, 0o755)
	want := time.Date(2019, 9, 9, 9, 9, 0, 0, time.Local)
	r := bin.Run(t, testutil.Opts{Dir: d}, "-t", "201909090909", "sub")
	if _, m := times(t, sub); r.Code != 0 || !m.Equal(want) {
		t.Errorf("dir: code %d %q, mtime %v", r.Code, r.Stderr, m)
	}
	ro := testutil.WriteFile(t, d, "ro", "")
	os.Chmod(ro, 0o444)
	t.Cleanup(func() { os.Chmod(ro, 0o644) })
	r = bin.Run(t, testutil.Opts{Dir: d}, "-t", "201909090909", "ro")
	if _, m := times(t, ro); r.Code != 0 || !m.Equal(want) {
		t.Errorf("read-only: code %d %q, mtime %v", r.Code, r.Stderr, m)
	}
}

func TestCannotTouch(t *testing.T) {
	d := t.TempDir()
	testutil.WriteFile(t, d, "ok", "")
	r := bin.Run(t, testutil.Opts{Dir: d}, filepath.Join("nodir", "f"), "later")
	if r.Code != 1 || !strings.Contains(r.Stderr, "cannot touch '"+filepath.Join("nodir", "f")+"': No such file or directory") {
		t.Errorf("code %d, stderr %q", r.Code, r.Stderr)
	}
	if !testutil.Exists(filepath.Join(d, "later")) {
		t.Error("processing stopped after first failure")
	}
}

func TestWildcards(t *testing.T) {
	d := t.TempDir()
	a := testutil.WriteFile(t, d, "a.txt", "")
	b := testutil.WriteFile(t, d, "b.txt", "")
	setTimes(t, a, oldA, oldM)
	setTimes(t, b, oldA, oldM)
	r := bin.Run(t, testutil.Opts{Dir: d}, "-t", "201001010000", "*.txt")
	want := time.Date(2010, 1, 1, 0, 0, 0, 0, time.Local)
	for _, p := range []string{a, b} {
		if _, m := times(t, p); r.Code != 0 || !m.Equal(want) {
			t.Errorf("%s: code %d %q, mtime %v", p, r.Code, r.Stderr, m)
		}
	}
}

func TestOptions(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: touch") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || !strings.Contains(r.Stdout, "wintools") {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
	d := t.TempDir()
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"-x", "f"}, "invalid option -- 'x'"},
		{[]string{"-cz", "f"}, "invalid option -- 'z'"},
		{[]string{"--bogus", "f"}, "unrecognized option '--bogus'"},
		{[]string{"--time=bogus", "f"}, "invalid argument 'bogus' for '--time'"},
		{[]string{"f", "-t"}, "option requires an argument -- 't'"},
		{[]string{"f", "-d"}, "option requires an argument -- 'd'"},
		{[]string{"f", "--reference"}, "option requires an argument -- 'reference'"},
		{nil, "missing file operand"},
		{[]string{"-c"}, "missing file operand"},
	} {
		r = bin.Run(t, testutil.Opts{Dir: d}, c.args...)
		if r.Code != 1 || !strings.Contains(r.Stderr, c.want) || !strings.Contains(r.Stderr, "Try 'touch --help'") {
			t.Errorf("%q: code %d, stderr %q", c.args, r.Code, r.Stderr)
		}
	}
	if testutil.Exists(filepath.Join(d, "f")) {
		t.Error("f created by a usage error")
	}
	// -f is accepted and ignored.
	r = bin.Run(t, testutil.Opts{Dir: d}, "-f", "g")
	if r.Code != 0 || !testutil.Exists(filepath.Join(d, "g")) {
		t.Errorf("-f: code %d, %q", r.Code, r.Stderr)
	}
	// "--" ends options.
	r = bin.Run(t, testutil.Opts{Dir: d}, "--", "-h")
	if r.Code != 0 || !testutil.Exists(filepath.Join(d, "-h")) {
		t.Errorf("-- -h: code %d, %q", r.Code, r.Stderr)
	}
}

func TestParseDateUnit(t *testing.T) {
	if got := parseDate("2024-02-29 12:00"); !got.Equal(time.Date(2024, 2, 29, 12, 0, 0, 0, time.Local)) {
		t.Errorf("parseDate = %v", got)
	}
	if got := parseDate("@0"); !got.Equal(time.Unix(0, 0)) {
		t.Errorf("parseDate(@0) = %v", got)
	}
	if got := parseDate("@-1.5"); !got.Equal(time.Unix(-2, 5e8)) {
		t.Errorf("parseDate(@-1.5) = %v", got)
	}
	if got := parseDate("now"); !near(got, time.Now(), time.Second) {
		t.Errorf("parseDate(now) = %v", got)
	}
}

func TestParseStampUnit(t *testing.T) {
	if got := parseStamp("203012312359.58"); !got.Equal(time.Date(2030, 12, 31, 23, 59, 58, 0, time.Local)) {
		t.Errorf("parseStamp = %v", got)
	}
	if got := parseStamp("0102030405"); !got.Equal(time.Date(2001, 2, 3, 4, 5, 0, 0, time.Local)) {
		t.Errorf("parseStamp(YY) = %v", got)
	}
	if got := parseStamp("12312359"); got.Year() != time.Now().Year() || got.Month() != 12 {
		t.Errorf("parseStamp(MMDDhhmm) = %v", got)
	}
}

func TestTouchUnit(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "f")
	when := time.Date(2005, 5, 5, 5, 5, 5, 0, time.Local)
	if err := touch(p, options{atime: true, mtime: true, when: when, haveWhen: true}, time.Time{}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if a, m := times(t, p); !a.Equal(when) || !m.Equal(when) {
		t.Errorf("touch: atime %v mtime %v", a, m)
	}
	if err := touch(filepath.Join(d, "nc"), options{noCreate: true, atime: true, mtime: true}, time.Time{}, time.Time{}); err != nil || testutil.Exists(filepath.Join(d, "nc")) {
		t.Errorf("noCreate: %v", err)
	}
	err := touch(filepath.Join(d, "x", "y"), options{atime: true, mtime: true}, time.Time{}, time.Time{})
	if err == nil || reason(err) != "No such file or directory" {
		t.Errorf("missing parent: %v (%s)", err, reason(err))
	}
}
