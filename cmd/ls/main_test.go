package main

import (
	"bytes"
	"io/fs"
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
	bin = testutil.MustBuild("ls")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

// fixture builds a directory with:
//
//	.hidden  a.txt(3)  B.md(2000)  c.exe(0)  sub/  sub/inner.txt
func fixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	testutil.WriteFile(t, dir, ".hidden", "h")
	testutil.WriteFile(t, dir, "a.txt", "aaa")
	testutil.WriteFile(t, dir, "B.md", strings.Repeat("b", 2000))
	testutil.WriteFile(t, dir, "c.exe", "")
	testutil.WriteFile(t, dir, "sub/inner.txt", "i")
	return dir
}

func ls(t *testing.T, dir string, args ...string) string {
	t.Helper()
	r := bin.Run(t, testutil.Opts{Dir: dir}, args...)
	if r.Code != 0 {
		t.Fatalf("ls %q: code %d, stderr %q", args, r.Code, r.Stderr)
	}
	return r.Stdout
}

func eq(t *testing.T, args []string, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("ls %q:\ngot  %q\nwant %q", args, got, want)
	}
}

func TestDefaultOnePerLineToPipe(t *testing.T) {
	dir := fixture(t)
	for _, args := range [][]string{nil, {"."}, {"-1"}, {"-l1"}} {
		eq(t, args, ls(t, dir, args...), "a.txt\nB.md\nc.exe\nsub\n")
	}
}

func TestAllAndAlmostAll(t *testing.T) {
	dir := fixture(t)
	for _, args := range [][]string{{"-a"}, {"--all"}} {
		eq(t, args, ls(t, dir, args...), ".\n..\n.hidden\na.txt\nB.md\nc.exe\nsub\n")
	}
	for _, args := range [][]string{{"-A"}, {"--almost-all"}} {
		eq(t, args, ls(t, dir, args...), ".hidden\na.txt\nB.md\nc.exe\nsub\n")
	}
}

func TestClassifyAndSlash(t *testing.T) {
	dir := fixture(t)
	for _, args := range [][]string{{"-F"}, {"--classify"}} {
		eq(t, args, ls(t, dir, args...), "a.txt\nB.md\nc.exe*\nsub/\n")
	}
	args := []string{"-p"}
	eq(t, args, ls(t, dir, args...), "a.txt\nB.md\nc.exe\nsub/\n")
	args = []string{"-aF"}
	eq(t, args, ls(t, dir, args...), "./\n../\n.hidden\na.txt\nB.md\nc.exe*\nsub/\n")
}

func TestDirectory(t *testing.T) {
	dir := fixture(t)
	eq(t, []string{"-d"}, ls(t, dir, "-d"), ".\n")
	eq(t, []string{"--directory", "sub"}, ls(t, dir, "--directory", "sub"), "sub\n")
	eq(t, []string{"-dF", "sub", "a.txt"}, ls(t, dir, "-dF", "sub", "a.txt"), "a.txt\nsub/\n")
}

func TestSorting(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "b", "12345")
	testutil.WriteFile(t, dir, "A", "1")
	testutil.WriteFile(t, dir, "c", "123")
	testutil.WriteFile(t, dir, "d", "123") // same size as c
	base := time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC)
	for i, n := range []string{"c", "A", "b", "d"} { // c oldest, d newest
		mt := base.Add(time.Duration(i) * time.Minute)
		if err := os.Chtimes(filepath.Join(dir, n), mt, mt); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		args []string
		want string
	}{
		{nil, "A b c d"},
		{[]string{"-r"}, "d c b A"},
		{[]string{"--reverse"}, "d c b A"},
		{[]string{"-S"}, "b c d A"},
		{[]string{"-Sr"}, "A d c b"},
		{[]string{"-t"}, "d b A c"},
		{[]string{"-t", "-r"}, "c A b d"},
	}
	for _, c := range cases {
		got := strings.Join(strings.Fields(ls(t, dir, c.args...)), " ")
		if got != c.want {
			t.Errorf("ls %q = %q, want %q", c.args, got, c.want)
		}
	}
	// Equal mtimes fall back to name order.
	same := time.Date(2024, 3, 2, 0, 0, 0, 0, time.UTC)
	for _, n := range []string{"A", "b", "c", "d"} {
		os.Chtimes(filepath.Join(dir, n), same, same)
	}
	if got := strings.Join(strings.Fields(ls(t, dir, "-t")), " "); got != "A b c d" {
		t.Errorf("ls -t with equal mtimes = %q", got)
	}
}

func TestNoSort(t *testing.T) {
	dir := t.TempDir()
	names := []string{"q", "a", "m", "z", "b"}
	for _, n := range names {
		testutil.WriteFile(t, dir, n, "")
	}
	got := strings.Fields(ls(t, dir, "-U"))
	if len(got) != len(names) {
		t.Fatalf("ls -U = %q", got)
	}
	// -U must not apply -r/-t/-S ordering either: output equals the -U order.
	if b := strings.Fields(ls(t, dir, "-Ur")); strings.Join(b, " ") != strings.Join(got, " ") {
		t.Errorf("ls -Ur = %q, ls -U = %q", b, got)
	}
}

var longLine = regexp.MustCompile(`^([-dl][-rwx]{9}) +(\S+) ([A-Z][a-z]{2} [ \d]\d (?:\d\d:\d\d| \d{4})) (.+)$`)

func parseLong(t *testing.T, out string) (total string, rows [][]string) {
	t.Helper()
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	for _, l := range lines {
		if strings.HasPrefix(l, "total ") {
			total = l
			continue
		}
		m := longLine.FindStringSubmatch(l)
		if m == nil {
			t.Fatalf("unparseable long line %q in:\n%s", l, out)
		}
		rows = append(rows, m[1:])
	}
	return
}

func TestLongFormat(t *testing.T) {
	dir := fixture(t)
	old := time.Date(2020, 5, 17, 8, 30, 0, 0, time.Local)
	if err := os.Chtimes(filepath.Join(dir, "a.txt"), old, old); err != nil {
		t.Fatal(err)
	}
	recent := time.Now().Add(-time.Hour).Truncate(time.Minute)
	if err := os.Chtimes(filepath.Join(dir, "B.md"), recent, recent); err != nil {
		t.Fatal(err)
	}
	readonly := testutil.WriteFile(t, dir, "r.txt", "")
	if err := os.Chmod(readonly, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(readonly, 0o644) })

	out := ls(t, dir, "-l")
	total, rows := parseLong(t, out)
	// ceil(3/1024)+ceil(2000/1024)+0+0+dir size(0 on Windows)
	if total != "total 3" {
		t.Errorf("total line %q", total)
	}
	want := map[string][2]string{ // name -> mode, size
		"a.txt": {"-rw-rw-rw-", "3"},
		"B.md":  {"-rw-rw-rw-", "2000"},
		"c.exe": {"-rwxrwxrwx", "0"},
		"r.txt": {"-r--r--r--", "0"},
		"sub":   {"drwxrwxrwx", ""},
	}
	var names []string
	for _, r := range rows {
		names = append(names, r[3])
		w, ok := want[r[3]]
		if !ok {
			t.Errorf("unexpected row %q", r)
			continue
		}
		if r[0] != w[0] || (w[1] != "" && r[1] != w[1]) {
			t.Errorf("%s: mode %s size %s, want %s %s", r[3], r[0], r[1], w[0], w[1])
		}
		switch r[3] {
		case "a.txt":
			if r[2] != "May 17  2020" {
				t.Errorf("old file time %q", r[2])
			}
		case "B.md":
			if r[2] != recent.Format("Jan _2 15:04") {
				t.Errorf("recent file time %q, want %q", r[2], recent.Format("Jan _2 15:04"))
			}
		}
	}
	if strings.Join(names, " ") != "a.txt B.md c.exe r.txt sub" {
		t.Errorf("long names order %q", names)
	}
}

func TestLongHumanAndIndicators(t *testing.T) {
	dir := fixture(t)
	for _, args := range [][]string{{"-lh"}, {"-l", "--human-readable"}} {
		_, rows := parseLong(t, ls(t, dir, args...))
		for _, r := range rows {
			if r[3] == "B.md" && r[1] != "2.0K" {
				t.Errorf("%q: B.md size %q, want 2.0K", args, r[1])
			}
			if r[3] == "a.txt" && r[1] != "3" {
				t.Errorf("%q: a.txt size %q", args, r[1])
			}
		}
	}
	_, rows := parseLong(t, ls(t, dir, "-lF"))
	var names []string
	for _, r := range rows {
		names = append(names, r[3])
	}
	if strings.Join(names, " ") != "a.txt B.md c.exe* sub/" {
		t.Errorf("-lF names %q", names)
	}
	// -h without -l has no effect.
	eq(t, []string{"-h"}, ls(t, dir, "-h"), "a.txt\nB.md\nc.exe\nsub\n")
}

func TestLongFileOperandHasNoTotal(t *testing.T) {
	dir := fixture(t)
	out := ls(t, dir, "-l", "a.txt")
	if strings.Contains(out, "total") {
		t.Errorf("file operand printed total:\n%s", out)
	}
	if _, rows := parseLong(t, out); len(rows) != 1 || rows[0][3] != "a.txt" {
		t.Errorf("rows %q", rows)
	}
}

func TestOperands(t *testing.T) {
	dir := fixture(t)
	testutil.WriteFile(t, dir, "other/x", "")
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"c.exe", "a.txt"}, "a.txt\nc.exe\n"},
		{[]string{"sub"}, "inner.txt\n"},
		{[]string{"sub", "other"}, "other:\nx\n\nsub:\ninner.txt\n"},
		{[]string{"sub", "a.txt"}, "a.txt\n\nsub:\ninner.txt\n"},
		{[]string{"--", "a.txt"}, "a.txt\n"},
		{[]string{"*.txt"}, "a.txt\n"},
		{[]string{"*.md", "*.exe"}, "B.md\nc.exe\n"},
	}
	for _, c := range cases {
		eq(t, c.args, ls(t, dir, c.args...), c.want)
	}
}

func TestEmptyDir(t *testing.T) {
	dir := t.TempDir()
	eq(t, nil, ls(t, dir), "")
	if out := ls(t, dir, "-l"); out != "total 0\n" {
		t.Errorf("ls -l empty = %q", out)
	}
}

func TestMissingOperand(t *testing.T) {
	dir := fixture(t)
	r := bin.Run(t, testutil.Opts{Dir: dir}, "nope", "a.txt", "sub")
	if r.Code != 2 || !strings.Contains(r.Stderr, "ls: cannot access 'nope': No such file or directory") {
		t.Errorf("missing: code %d, stderr %q", r.Code, r.Stderr)
	}
	if r.Stdout != "a.txt\n\nsub:\ninner.txt\n" {
		t.Errorf("missing stdout %q", r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "*.nomatch")
	if r.Code != 2 || !strings.Contains(r.Stderr, "'*.nomatch'") {
		t.Errorf("unmatched glob: code %d, stderr %q", r.Code, r.Stderr)
	}
}

func TestRecursive(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "d/f1", "")
	testutil.WriteFile(t, dir, "d/s/f2", "")
	testutil.WriteFile(t, dir, "d/s/t/f3", "")
	testutil.WriteFile(t, dir, "d/.h/f4", "")
	for _, args := range [][]string{{"-R", "d"}, {"--recursive", "d"}} {
		got := filepath.ToSlash(ls(t, dir, args...))
		eq(t, args, got, "d:\nf1\ns\n\nd/s:\nf2\nt\n\nd/s/t:\nf3\n")
	}
	// -a lists hidden dirs and recurses into them but not into . and ..
	args := []string{"-Ra", "d"}
	got := filepath.ToSlash(ls(t, dir, args...))
	eq(t, args, got, "d:\n.\n..\n.h\nf1\ns\n\nd/.h:\n.\n..\nf4\n\nd/s:\n.\n..\nf2\nt\n\nd/s/t:\n.\n..\nf3\n")
	// -R with -d does not descend.
	eq(t, []string{"-Rd", "d"}, ls(t, dir, "-Rd", "d"), "d\n")
}

func TestRecursiveDotPrefix(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "sub/f", "")
	got := filepath.ToSlash(ls(t, dir, "-R"))
	if got != ".:\nsub\n\n./sub:\nf\n" {
		t.Errorf("ls -R = %q", got)
	}
}

func TestHelpVersionAndBadOptions(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: ls") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || !strings.Contains(r.Stdout, "wintools") {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
	for _, bad := range []struct{ arg, msg string }{
		{"-z", "invalid option -- 'z'"},
		{"-lz", "invalid option -- 'z'"},
		{"--bogus", "unrecognized option '--bogus'"},
	} {
		r = bin.Run(t, testutil.Opts{}, bad.arg)
		if r.Code != 2 || !strings.Contains(r.Stderr, "ls: "+bad.msg) || !strings.Contains(r.Stderr, "Try 'ls --help'") || r.Stdout != "" {
			t.Errorf("%s: code %d, stdout %q, stderr %q", bad.arg, r.Code, r.Stdout, r.Stderr)
		}
	}
}

// ---- unit tests ----

type fakeInfo struct {
	name string
	size int64
	mode fs.FileMode
	mt   time.Time
}

func (f fakeInfo) Name() string       { return f.name }
func (f fakeInfo) Size() int64        { return f.size }
func (f fakeInfo) Mode() fs.FileMode  { return f.mode }
func (f fakeInfo) ModTime() time.Time { return f.mt }
func (f fakeInfo) IsDir() bool        { return f.mode.IsDir() }
func (f fakeInfo) Sys() any           { return nil }

func ent(name string, size int64, mt time.Time) entry {
	return entry{name: name, path: name, info: fakeInfo{name: name, size: size, mode: 0o666, mt: mt}}
}

func names(es []entry) string {
	var s []string
	for _, e := range es {
		s = append(s, e.name)
	}
	return strings.Join(s, " ")
}

func TestSortEntries(t *testing.T) {
	t0 := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	mk := func() []entry {
		return []entry{
			ent("b", 10, t0.Add(2*time.Hour)),
			ent("a", 30, t0),
			ent("C", 20, t0.Add(time.Hour)),
			ent("c", 20, t0.Add(time.Hour)),
			ent("A", 5, t0.Add(3*time.Hour)),
		}
	}
	cases := []struct {
		o    options
		want string
	}{
		{options{}, "A a b C c"},
		{options{reverse: true}, "c C b a A"},
		{options{bySize: true}, "a C c b A"},
		{options{bySize: true, reverse: true}, "A b c C a"},
		{options{byTime: true}, "A b C c a"},
		{options{byTime: true, reverse: true}, "a c C b A"},
		{options{noSort: true}, "b a C c A"},
		{options{noSort: true, reverse: true, bySize: true}, "b a C c A"},
	}
	for _, c := range cases {
		es := mk()
		sortEntries(es, c.o)
		if got := names(es); got != c.want {
			t.Errorf("sortEntries(%+v) = %q, want %q", c.o, got, c.want)
		}
	}
}

func TestModeString(t *testing.T) {
	cases := []struct {
		name string
		mode fs.FileMode
		want string
	}{
		{"f.txt", 0o666, "-rw-rw-rw-"},
		{"f.txt", 0o444, "-r--r--r--"},
		{"f.exe", 0o666, "-rwxrwxrwx"},
		{"f.EXE", 0o444, "-r-xr-xr-x"},
		{"f.sh", 0o755, "-rwxrwxrwx"},
		{"d", fs.ModeDir | 0o777, "drwxrwxrwx"},
		{"d", fs.ModeDir | 0o555, "dr-xr-xr-x"},
		{"l", fs.ModeSymlink | 0o666, "lrw-rw-rw-"},
	}
	for _, c := range cases {
		if got := modeString(fakeInfo{name: c.name, mode: c.mode}); got != c.want {
			t.Errorf("modeString(%s, %v) = %q, want %q", c.name, c.mode, got, c.want)
		}
	}
}

func TestFormatSize(t *testing.T) {
	cases := []struct {
		n     int64
		human bool
		want  string
	}{
		{0, false, "0"},
		{123456789, false, "123456789"},
		{0, true, "0"},
		{1023, true, "1023"},
		{1024, true, "1.0K"},
		{1025, true, "1.1K"}, // GNU rounds up
		{1536, true, "1.5K"},
		{2000, true, "2.0K"},
		{10 * 1024, true, "10K"},
		{10*1024 + 1, true, "11K"},
		{1 << 20, true, "1.0M"},
		{3 << 30, true, "3.0G"},
		{100 << 40, true, "100T"},
	}
	for _, c := range cases {
		if got := formatSize(c.n, c.human); got != c.want {
			t.Errorf("formatSize(%d, %v) = %q, want %q", c.n, c.human, got, c.want)
		}
	}
}

func TestFormatSizeRoundingBoundary(t *testing.T) {
	if got := formatSize(10239, true); got != "10K" {
		t.Errorf("formatSize(10239) = %q, want 10K", got)
	}
	if got := formatSize(1<<20-1, true); got != "1.0M" {
		t.Errorf("formatSize(1048575) = %q, want 1.0M", got)
	}
}

func TestFormatTime(t *testing.T) {
	now := time.Now()
	recent := now.Add(-2 * time.Hour)
	if got := formatTime(recent); got != recent.Format("Jan _2 15:04") {
		t.Errorf("recent: %q", got)
	}
	old := now.AddDate(-1, 0, 0)
	if got := formatTime(old); got != old.Format("Jan _2  2006") {
		t.Errorf("old: %q", got)
	}
	future := now.Add(48 * time.Hour)
	if got := formatTime(future); got != future.Format("Jan _2  2006") {
		t.Errorf("future: %q", got)
	}
	nearFuture := now.Add(10 * time.Minute)
	if got := formatTime(nearFuture); got != nearFuture.Format("Jan _2 15:04") {
		t.Errorf("near future: %q", got)
	}
	fixed := time.Date(2001, 2, 3, 4, 5, 0, 0, time.Local)
	if got := formatTime(fixed); got != "Feb  3  2001" {
		t.Errorf("fixed: %q", got)
	}
}

func TestIndicator(t *testing.T) {
	dir := fakeInfo{name: "d", mode: fs.ModeDir | 0o777}
	exe := fakeInfo{name: "x.cmd", mode: 0o666}
	txt := fakeInfo{name: "x.txt", mode: 0o666}
	cases := []struct {
		fi   fs.FileInfo
		o    options
		want string
	}{
		{dir, options{}, ""},
		{dir, options{classify: true}, "/"},
		{dir, options{slashDirs: true}, "/"},
		{exe, options{}, ""},
		{exe, options{classify: true}, "*"},
		{exe, options{slashDirs: true}, ""},
		{txt, options{classify: true}, ""},
		{fakeInfo{name: "d.exe", mode: fs.ModeDir}, options{classify: true}, "/"},
	}
	for _, c := range cases {
		if got := indicator(c.fi, c.o); got != c.want {
			t.Errorf("indicator(%s, %+v) = %q, want %q", c.fi.Name(), c.o, got, c.want)
		}
	}
}

func TestIsExec(t *testing.T) {
	for name, want := range map[string]bool{
		"a.exe": true, "a.Bat": true, "a.CMD": true, "a.com": true, "a.ps1": true,
		"a.sh": false, "a": false, ".exe.txt": false,
	} {
		if got := isExec(name); got != want {
			t.Errorf("isExec(%q) = %v", name, got)
		}
	}
}

func TestPrintEntries(t *testing.T) {
	var buf bytes.Buffer
	w := newWriter(&buf)
	t0 := time.Date(2001, 2, 3, 4, 5, 0, 0, time.Local)
	es := []entry{ent("x", 5, t0), ent("y.bat", 12345, t0)}
	printEntries(w, es, options{classify: true})
	printEntries(w, es, options{long: true})
	printEntries(w, es, options{long: true, human: true})
	w.flush()
	want := "x\ny.bat*\n" +
		"-rw-rw-rw-     5 Feb  3  2001 x\n" +
		"-rwxrwxrwx 12345 Feb  3  2001 y.bat\n" +
		"-rw-rw-rw-   5 Feb  3  2001 x\n" +
		"-rwxrwxrwx 13K Feb  3  2001 y.bat\n"
	if buf.String() != want {
		t.Errorf("printEntries:\n%s\nwant:\n%s", buf.String(), want)
	}
}

func TestReason(t *testing.T) {
	_, err := os.Stat(filepath.Join(t.TempDir(), "nope"))
	if got := reason(err); got != "No such file or directory" {
		t.Errorf("reason = %q", got)
	}
}
