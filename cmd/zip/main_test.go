package main

import (
	"archive/zip"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("zip")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

// readZip returns entry name -> content, in archive order via names.
func readZip(t *testing.T, p string) ([]string, map[string]string, map[string]*zip.File) {
	t.Helper()
	rc, err := zip.OpenReader(p)
	if err != nil {
		t.Fatalf("open %s: %v", p, err)
	}
	defer rc.Close()
	var names []string
	content := map[string]string{}
	files := map[string]*zip.File{}
	for _, f := range rc.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatalf("%s: %v", f.Name, err)
		}
		names = append(names, f.Name)
		content[f.Name] = string(b)
		files[f.Name] = f
	}
	return names, content, files
}

func TestEntryName(t *testing.T) {
	cases := []struct {
		in        string
		dir, junk bool
		want      string
	}{
		{`a.txt`, false, false, "a.txt"},
		{`dir\sub\a.txt`, false, false, "dir/sub/a.txt"},
		{`.\dir\a.txt`, false, false, "dir/a.txt"},
		{`C:\abs\a.txt`, false, false, "abs/a.txt"},
		{`\root\a.txt`, false, false, "root/a.txt"},
		{`..\..\up\a.txt`, false, false, "up/a.txt"},
		{`dir`, true, false, "dir/"},
		{`.`, true, false, ""},
		{`dir\sub\a.txt`, false, true, "a.txt"},
	}
	for _, c := range cases {
		if got := entryName(c.in, c.dir, c.junk); got != c.want {
			t.Errorf("entryName(%q, %v, %v) = %q, want %q", c.in, c.dir, c.junk, got, c.want)
		}
	}
}

func TestMatchEntry(t *testing.T) {
	cases := []struct {
		pat, name string
		want      bool
	}{
		{"a.txt", "a.txt", true},
		{"*.txt", "a.txt", true},
		{"*.txt", "d/a.txt", false},
		{"d/*.txt", "d/a.txt", true},
		{"d", "d/", true},
		{"d", "d/x/y", true},
		{`d\x`, "d/x", true},
		{"b.txt", "a.txt", false},
	}
	for _, c := range cases {
		if got := matchEntry(c.pat, c.name); got != c.want {
			t.Errorf("matchEntry(%q, %q) = %v", c.pat, c.name, got)
		}
	}
}

func setupTree(t *testing.T) string {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "a.txt", strings.Repeat("hello zip\n", 100))
	testutil.WriteFile(t, dir, "empty.txt", "")
	testutil.WriteFile(t, dir, "d/b.txt", "bbb")
	testutil.WriteFile(t, dir, "d/sub/c.txt", "ccc")
	return dir
}

func TestCreate(t *testing.T) {
	dir := setupTree(t)
	mt := time.Date(2022, 6, 7, 8, 9, 10, 0, time.UTC)
	os.Chtimes(filepath.Join(dir, "a.txt"), mt, mt)
	r := bin.Run(t, testutil.Opts{Dir: dir}, "out", "a.txt", "empty.txt", `d\b.txt`)
	if r.Code != 0 {
		t.Fatalf("code %d %q", r.Code, r.Stderr)
	}
	want := "  adding: a.txt (deflated 95%)\n  adding: empty.txt (stored 0%)\n  adding: d/b.txt (deflated 0%)\n"
	if !regexp.MustCompile(`^  adding: a\.txt \(deflated \d+%\)\n  adding: empty\.txt \(stored 0%\)\n  adding: d/b\.txt \(deflated \d+%\)\n$`).MatchString(r.Stdout) {
		t.Errorf("messages %q, want like %q", r.Stdout, want)
	}
	names, content, files := readZip(t, filepath.Join(dir, "out.zip"))
	if !reflect.DeepEqual(names, []string{"a.txt", "empty.txt", "d/b.txt"}) || content["d/b.txt"] != "bbb" || content["a.txt"] != strings.Repeat("hello zip\n", 100) {
		t.Errorf("entries %v", names)
	}
	if !files["a.txt"].Modified.Equal(mt) {
		t.Errorf("mtime %v, want %v", files["a.txt"].Modified, mt)
	}
	if files["a.txt"].Method != zip.Deflate || files["empty.txt"].Method != zip.Store {
		t.Errorf("methods %d %d", files["a.txt"].Method, files["empty.txt"].Method)
	}
	// explicit extension is kept; quiet mode prints nothing
	for _, q := range []string{"-q", "--quiet"} {
		r = bin.Run(t, testutil.Opts{Dir: dir}, q, "x.jar", "a.txt")
		if r.Code != 0 || r.Stdout != "" || !testutil.Exists(filepath.Join(dir, "x.jar")) {
			t.Errorf("%s: %d %q", q, r.Code, r.Stdout)
		}
	}
	// directory without -r: just the directory entry
	r = bin.Run(t, testutil.Opts{Dir: dir}, "dironly.zip", "d")
	if names, _, _ := readZip(t, filepath.Join(dir, "dironly.zip")); r.Code != 0 || !reflect.DeepEqual(names, []string{"d/"}) || r.Stdout != "  adding: d/ (stored 0%)\n" {
		t.Errorf("dir entry: %v %q", names, r.Stdout)
	}
}

func TestRecurseJunkNoDirs(t *testing.T) {
	dir := setupTree(t)
	for _, rf := range []string{"-r", "--recurse-paths"} {
		os.Remove(filepath.Join(dir, "r.zip"))
		r := bin.Run(t, testutil.Opts{Dir: dir}, rf, "-q", "r.zip", "d")
		names, content, _ := readZip(t, filepath.Join(dir, "r.zip"))
		if r.Code != 0 || !reflect.DeepEqual(names, []string{"d/", "d/b.txt", "d/sub/", "d/sub/c.txt"}) || content["d/sub/c.txt"] != "ccc" {
			t.Errorf("%s: %v %q", rf, names, r.Stderr)
		}
	}
	// recursing into the archive's own directory skips the archive
	r := bin.Run(t, testutil.Opts{Dir: dir}, "-rq", "self.zip", ".")
	names, _, _ := readZip(t, filepath.Join(dir, "self.zip"))
	for _, n := range names {
		if strings.HasSuffix(n, "self.zip") || strings.HasSuffix(n, ".tmp") {
			t.Errorf("archive contains %s", n)
		}
	}
	if r.Code != 0 || len(names) == 0 {
		t.Errorf("-r .: %d %v", r.Code, names)
	}
	for _, j := range []string{"-j", "--junk-paths"} {
		os.Remove(filepath.Join(dir, "j.zip"))
		r = bin.Run(t, testutil.Opts{Dir: dir}, "-rq", j, "j.zip", "d")
		if names, _, _ := readZip(t, filepath.Join(dir, "j.zip")); r.Code != 0 || !reflect.DeepEqual(names, []string{"b.txt", "c.txt"}) {
			t.Errorf("%s: %v", j, names)
		}
	}
	for _, nd := range []string{"-D", "--no-dir-entries"} {
		os.Remove(filepath.Join(dir, "nd.zip"))
		r = bin.Run(t, testutil.Opts{Dir: dir}, "-rq", nd, "nd.zip", "d")
		if names, _, _ := readZip(t, filepath.Join(dir, "nd.zip")); r.Code != 0 || !reflect.DeepEqual(names, []string{"d/b.txt", "d/sub/c.txt"}) {
			t.Errorf("%s: %v", nd, names)
		}
	}
	// wildcard operands
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-q", "w.zip", "*.txt")
	if names, _, _ := readZip(t, filepath.Join(dir, "w.zip")); !reflect.DeepEqual(names, []string{"a.txt", "empty.txt"}) {
		t.Errorf("wildcard: %v", names)
	}
}

func TestLevels(t *testing.T) {
	dir := setupTree(t)
	r := bin.Run(t, testutil.Opts{Dir: dir}, "-0", "s.zip", "a.txt")
	_, content, files := readZip(t, filepath.Join(dir, "s.zip"))
	if r.Code != 0 || files["a.txt"].Method != zip.Store || content["a.txt"] != strings.Repeat("hello zip\n", 100) || r.Stdout != "  adding: a.txt (stored 0%)\n" {
		t.Errorf("-0: %q", r.Stdout)
	}
	for _, lv := range []string{"-1", "-9"} {
		os.Remove(filepath.Join(dir, "l.zip"))
		r = bin.Run(t, testutil.Opts{Dir: dir}, lv, "l.zip", "a.txt")
		if _, _, files := readZip(t, filepath.Join(dir, "l.zip")); r.Code != 0 || files["a.txt"].Method != zip.Deflate {
			t.Errorf("%s: %d", lv, r.Code)
		}
	}
}

func TestUpdateAndReplace(t *testing.T) {
	dir := setupTree(t)
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	os.Chtimes(filepath.Join(dir, "a.txt"), old, old)
	os.Chtimes(filepath.Join(dir, "d/b.txt"), old, old)
	bin.Run(t, testutil.Opts{Dir: dir}, "-q", "u.zip", "a.txt", `d\b.txt`)

	// unchanged files are not re-added with -u; new ones are
	for _, u := range []string{"-u", "--update"} {
		r := bin.Run(t, testutil.Opts{Dir: dir}, u, "u.zip", "a.txt", `d\b.txt`)
		if r.Code != 0 || r.Stdout != "" {
			t.Errorf("%s unchanged: %d %q", u, r.Code, r.Stdout)
		}
	}
	testutil.WriteFile(t, dir, "d/b.txt", "new b content")
	r := bin.Run(t, testutil.Opts{Dir: dir}, "-u", "u.zip", "a.txt", `d\b.txt`, "empty.txt")
	if r.Stdout != "updating: d/b.txt (deflated 0%)\n  adding: empty.txt (stored 0%)\n" && !regexp.MustCompile(`^updating: d/b\.txt \(deflated \d+%\)\n  adding: empty\.txt \(stored 0%\)\n$`).MatchString(r.Stdout) {
		t.Errorf("-u changed: %q", r.Stdout)
	}
	names, content, _ := readZip(t, filepath.Join(dir, "u.zip"))
	if !reflect.DeepEqual(names, []string{"a.txt", "d/b.txt", "empty.txt"}) || content["d/b.txt"] != "new b content" {
		t.Errorf("after -u: %v %q", names, content["d/b.txt"])
	}
	// without -u, naming an entry again replaces it in place
	r = bin.Run(t, testutil.Opts{Dir: dir}, "u.zip", "a.txt")
	if !strings.HasPrefix(r.Stdout, "updating: a.txt (deflated") {
		t.Errorf("replace: %q", r.Stdout)
	}
	if names, _, _ := readZip(t, filepath.Join(dir, "u.zip")); !reflect.DeepEqual(names, []string{"a.txt", "d/b.txt", "empty.txt"}) {
		t.Errorf("order after replace: %v", names)
	}
}

func TestDelete(t *testing.T) {
	dir := setupTree(t)
	bin.Run(t, testutil.Opts{Dir: dir}, "-rq", "del.zip", "a.txt", "empty.txt", "d")
	r := bin.Run(t, testutil.Opts{Dir: dir}, "-d", "del.zip", "*.txt")
	if r.Code != 0 || r.Stdout != "deleting: a.txt\ndeleting: empty.txt\n" {
		t.Errorf("-d *.txt: %d %q %q", r.Code, r.Stdout, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "--delete", "del.zip", "d/sub")
	if names, _, _ := readZip(t, filepath.Join(dir, "del.zip")); r.Code != 0 || !reflect.DeepEqual(names, []string{"d/", "d/b.txt"}) {
		t.Errorf("--delete dir: %v %q", names, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-d", "del.zip", "nothing")
	if r.Code != 12 || !strings.Contains(r.Stderr, "name not matched: nothing") || !strings.Contains(r.Stderr, "Nothing to do!") {
		t.Errorf("-d no match: %d %q", r.Code, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-dq", "del.zip", "d")
	if r.Code != 0 || testutil.Exists(filepath.Join(dir, "del.zip")) || !strings.Contains(r.Stderr, "zip file empty") {
		t.Errorf("delete all: %d %q", r.Code, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-d", "absent.zip", "x")
	if r.Code != 12 || !strings.Contains(r.Stderr, "absent.zip not found or empty") {
		t.Errorf("-d missing archive: %d %q", r.Code, r.Stderr)
	}
}

func TestTestAndShow(t *testing.T) {
	dir := setupTree(t)
	bin.Run(t, testutil.Opts{Dir: dir}, "-q", "t.zip", "a.txt", "empty.txt")
	for _, tf := range []string{"-T", "--test"} {
		r := bin.Run(t, testutil.Opts{Dir: dir}, tf, "t.zip")
		if r.Code != 0 || r.Stdout != "test of t.zip OK\n" {
			t.Errorf("%s: %d %q %q", tf, r.Code, r.Stdout, r.Stderr)
		}
	}
	r := bin.Run(t, testutil.Opts{Dir: dir}, "-T", "t.zip", `d\b.txt`)
	if r.Code != 0 || !strings.HasSuffix(r.Stdout, "test of t.zip OK\n") || !strings.Contains(r.Stdout, "adding: d/b.txt") {
		t.Errorf("-T with add: %q", r.Stdout)
	}
	// corrupt the deflated data of a.txt
	data := []byte(testutil.ReadFile(t, filepath.Join(dir, "t.zip")))
	zr, err := zip.OpenReader(filepath.Join(dir, "t.zip"))
	if err != nil {
		t.Fatal(err)
	}
	off, err := zr.File[0].DataOffset()
	zr.Close()
	if err != nil || zr.File[0].Name != "a.txt" {
		t.Fatalf("DataOffset: %v", err)
	}
	data[off+5] ^= 0xff
	os.WriteFile(filepath.Join(dir, "bad.zip"), data, 0o644)
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-T", "bad.zip")
	if r.Code != 3 || r.Stdout != "test of bad.zip FAILED\n" {
		t.Errorf("-T corrupt: %d %q %q", r.Code, r.Stdout, r.Stderr)
	}
	testutil.WriteFile(t, dir, "notzip.zip", "garbage")
	r = bin.Run(t, testutil.Opts{Dir: dir}, "notzip.zip", "a.txt")
	if r.Code != 3 || !strings.Contains(r.Stderr, "Zip file structure invalid") {
		t.Errorf("invalid archive: %d %q", r.Code, r.Stderr)
	}
	for _, sf := range []string{"-sf", "--sf", "--show-files"} {
		r = bin.Run(t, testutil.Opts{Dir: dir}, sf, "t.zip")
		if r.Code != 0 || r.Stdout != "Archive contains:\n  a.txt\n  empty.txt\n  d/b.txt\nTotal 3 entries (1003 bytes)\n" {
			t.Errorf("%s: %d %q", sf, r.Code, r.Stdout)
		}
	}
}

func TestErrors(t *testing.T) {
	dir := setupTree(t)
	r := bin.Run(t, testutil.Opts{Dir: dir}, "m.zip", "missing", "a.txt")
	if r.Code != 18 || !strings.Contains(r.Stderr, "zip warning: name not matched: missing") {
		t.Errorf("missing: %d %q", r.Code, r.Stderr)
	}
	if names, _, _ := readZip(t, filepath.Join(dir, "m.zip")); !reflect.DeepEqual(names, []string{"a.txt"}) {
		t.Errorf("partial archive: %v", names)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "n.zip", "missing")
	if r.Code != 12 || !strings.Contains(r.Stderr, "Nothing to do! (n.zip)") || testutil.Exists(filepath.Join(dir, "n.zip")) {
		t.Errorf("nothing: %d %q", r.Code, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "n.zip")
	if r.Code != 12 {
		t.Errorf("no files: %d %q", r.Code, r.Stderr)
	}
	for _, c := range []struct {
		args []string
		msg  string
	}{
		{nil, "missing archive operand"},
		{[]string{"-Z", "a.zip", "a.txt"}, "invalid option -- 'Z'"},
		{[]string{"--bogus", "a.zip"}, "unrecognized option '--bogus'"},
		{[]string{"-du", "a.zip", "a.txt"}, "cannot be used together"},
	} {
		r = bin.Run(t, testutil.Opts{Dir: dir}, c.args...)
		if r.Code != 16 || !strings.Contains(r.Stderr, c.msg) || !strings.Contains(r.Stderr, "Try 'zip --help'") {
			t.Errorf("%q: %d %q", c.args, r.Code, r.Stderr)
		}
	}
	r = bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: zip") {
		t.Errorf("--help: %d %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "zip (wintools) 0.1\n" {
		t.Errorf("--version: %d %q", r.Code, r.Stdout)
	}
	testutil.WriteFile(t, dir, "-dash", "x")
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-q", "--", "dash.zip", "-dash")
	if names, _, _ := readZip(t, filepath.Join(dir, "dash.zip")); r.Code != 0 || !reflect.DeepEqual(names, []string{"-dash"}) {
		t.Errorf("--: %v %q", names, r.Stderr)
	}
}
