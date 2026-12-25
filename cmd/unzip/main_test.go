package main

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"hash/crc32"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("unzip")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

type entry struct {
	name   string
	data   string
	store  bool
	mod    time.Time // zero: a fixed default
	dosOld bool      // only an MS-DOS timestamp (no extended timestamp)
	badCRC bool      // stored with a wrong CRC
	crypt  bool      // flagged as encrypted
}

var defMod = time.Date(2024, 3, 5, 14, 7, 0, 0, time.Local)

// makeZip writes a zip archive with the given entries and returns its path.
func makeZip(t *testing.T, dir, name string, entries []entry) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		mod := e.mod
		if mod.IsZero() {
			mod = defMod
		}
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.store || strings.HasSuffix(e.name, "/") {
			h.Method = zip.Store
		}
		if strings.HasSuffix(e.name, "/") {
			h.SetMode(os.ModeDir | 0o755)
		}
		var err error
		switch {
		case e.badCRC || e.crypt:
			h.Method = zip.Store
			h.Modified = mod
			h.CRC32 = crc32.ChecksumIEEE([]byte(e.data))
			if e.badCRC {
				h.CRC32 ^= 0xdeadbeef
			}
			if e.crypt {
				h.Flags |= 1
			}
			h.CompressedSize64 = uint64(len(e.data))
			h.UncompressedSize64 = uint64(len(e.data))
			w, err2 := zw.CreateRaw(h)
			if err2 != nil {
				t.Fatal(err2)
			}
			_, err = w.Write([]byte(e.data))
		default:
			if e.dosOld {
				// MS-DOS date/time fields only, in local wall-clock time.
				h.ModifiedDate = uint16((mod.Year()-1980)<<9 | int(mod.Month())<<5 | mod.Day())
				h.ModifiedTime = uint16(mod.Hour()<<11 | mod.Minute()<<5 | mod.Second()/2)
			} else {
				h.Modified = mod
			}
			w, err2 := zw.CreateHeader(h)
			if err2 != nil {
				t.Fatal(err2)
			}
			_, err = w.Write([]byte(e.data))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

var big = strings.Repeat("hello deflate world\n", 200)

func sample() []entry {
	return []entry{
		{name: "a.txt", data: "alpha\n", store: true, mod: time.Date(2023, 1, 2, 3, 4, 6, 0, time.Local)},
		{name: "dir/", mod: time.Date(2022, 6, 7, 8, 9, 10, 0, time.Local)},
		{name: "dir/b.txt", data: big},
		{name: "dir/sub/", mod: time.Date(2021, 2, 3, 4, 5, 6, 0, time.Local)},
		{name: "dir/sub/c.md", data: "gamma\n"},
	}
}

func lines(s string) []string { return strings.Split(strings.TrimRight(s, "\n"), "\n") }

func checkMtime(t *testing.T, p string, want time.Time) {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if d := fi.ModTime().Sub(want); d < -time.Second || d > time.Second {
		t.Errorf("%s: mtime %v, want %v", p, fi.ModTime(), want)
	}
}

func TestExtract(t *testing.T) {
	dir := t.TempDir()
	makeZip(t, dir, "s.zip", sample())
	r := bin.Run(t, testutil.Opts{Dir: dir}, "s") // .zip is appended
	if r.Code != 0 || r.Stderr != "" {
		t.Fatalf("code %d stderr %q", r.Code, r.Stderr)
	}
	want := []string{
		"Archive:  s.zip",
		" extracting: a.txt",
		"   creating: dir/",
		"  inflating: dir/b.txt",
		"   creating: dir/sub/",
		"  inflating: dir/sub/c.md",
	}
	if got := lines(r.Stdout); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("output:\n%s\nwant:\n%s", r.Stdout, strings.Join(want, "\n"))
	}
	if testutil.ReadFile(t, filepath.Join(dir, "a.txt")) != "alpha\n" ||
		testutil.ReadFile(t, filepath.Join(dir, "dir", "b.txt")) != big ||
		testutil.ReadFile(t, filepath.Join(dir, "dir", "sub", "c.md")) != "gamma\n" {
		t.Error("contents differ")
	}
	checkMtime(t, filepath.Join(dir, "a.txt"), time.Date(2023, 1, 2, 3, 4, 6, 0, time.Local))
	checkMtime(t, filepath.Join(dir, "dir", "b.txt"), defMod)
	checkMtime(t, filepath.Join(dir, "dir"), time.Date(2022, 6, 7, 8, 9, 10, 0, time.Local))
	checkMtime(t, filepath.Join(dir, "dir", "sub"), time.Date(2021, 2, 3, 4, 5, 6, 0, time.Local))
}

func TestExtractToDir(t *testing.T) {
	dir := t.TempDir()
	makeZip(t, dir, "s.zip", sample())
	// Options after the archive, -d DIR created with parents.
	r := bin.Run(t, testutil.Opts{Dir: dir}, "s.zip", "-d", "out/x")
	if r.Code != 0 || !strings.Contains(r.Stdout, "  inflating: out/x/dir/b.txt\n") || !strings.Contains(r.Stdout, "   creating: out/x/dir/\n") {
		t.Errorf("code %d stdout %q stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	if testutil.ReadFile(t, filepath.Join(dir, "out", "x", "dir", "sub", "c.md")) != "gamma\n" {
		t.Error("c.md missing")
	}
	// Attached form -dDIR, quiet.
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-q", "-dother", "s.zip")
	if r.Code != 0 || r.Stdout != "" || !testutil.Exists(filepath.Join(dir, "other", "a.txt")) {
		t.Errorf("-q -dother: code %d stdout %q stderr %q", r.Code, r.Stdout, r.Stderr)
	}
}

func TestDOSTimestamp(t *testing.T) {
	dir := t.TempDir()
	mod := time.Date(2020, 8, 9, 10, 11, 12, 0, time.Local)
	makeZip(t, dir, "d.zip", []entry{{name: "old.txt", data: "x", dosOld: true, mod: mod}})
	r := bin.Run(t, testutil.Opts{Dir: dir}, "-q", "d.zip")
	if r.Code != 0 {
		t.Fatalf("code %d %q", r.Code, r.Stderr)
	}
	checkMtime(t, filepath.Join(dir, "old.txt"), mod)
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-l", "d.zip")
	if !strings.Contains(r.Stdout, "2020-08-09 10:11   old.txt") {
		t.Errorf("list: %q", r.Stdout)
	}
}

func TestOverwrite(t *testing.T) {
	ents := []entry{{name: "a.txt", data: "new-a"}, {name: "b.txt", data: "new-b"}}
	setup := func(t *testing.T) string {
		dir := t.TempDir()
		makeZip(t, dir, "o.zip", ents)
		testutil.WriteFile(t, dir, "a.txt", "old-a")
		testutil.WriteFile(t, dir, "b.txt", "old-b")
		return dir
	}
	read := func(dir string) string {
		return testutil.ReadFile(t, filepath.Join(dir, "a.txt")) + "," + testutil.ReadFile(t, filepath.Join(dir, "b.txt"))
	}
	prompt := func(n string) string {
		return "replace " + n + "? [y]es, [n]o, [A]ll, [N]one, [r]ename: "
	}
	cases := []struct {
		args  []string
		stdin string
		want  string
		nAsk  int
	}{
		{nil, "n\ny\n", "old-a,new-b", 2},
		{nil, "y\nn\n", "new-a,old-b", 2},
		{nil, "A\n", "new-a,new-b", 1},
		{nil, "N\n", "old-a,old-b", 1},
		{nil, "", "old-a,old-b", 1}, // EOF: [N]one
		{[]string{"-o"}, "", "new-a,new-b", 0},
		{[]string{"-n"}, "", "old-a,old-b", 0},
	}
	for _, c := range cases {
		dir := setup(t)
		r := bin.Run(t, testutil.Opts{Dir: dir, Stdin: c.stdin}, append(c.args, "o.zip")...)
		if r.Code != 0 || read(dir) != c.want || strings.Count(r.Stdout, "replace ") != c.nAsk {
			t.Errorf("%q stdin %q: code %d got %q want %q\nstdout %q", c.args, c.stdin, r.Code, read(dir), c.want, r.Stdout)
		}
		if c.nAsk > 0 && !strings.Contains(r.Stdout, prompt("a.txt")) {
			t.Errorf("prompt missing: %q", r.Stdout)
		}
	}

	// Invalid answer, then rename.
	dir := setup(t)
	r := bin.Run(t, testutil.Opts{Dir: dir, Stdin: "z\nr\nrenamed.txt\nn\n"}, "o.zip")
	if r.Code != 0 || !strings.Contains(r.Stdout, "error:  invalid response [z]") ||
		!strings.Contains(r.Stdout, "new name: ") || !strings.Contains(r.Stdout, "  inflating: renamed.txt") {
		t.Errorf("rename: code %d stdout %q stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	if read(dir) != "old-a,old-b" || testutil.ReadFile(t, filepath.Join(dir, "renamed.txt")) != "new-a" {
		t.Errorf("rename result %q", read(dir))
	}
	// Renaming to a traversal path is refused.
	dir = setup(t)
	r = bin.Run(t, testutil.Opts{Dir: dir, Stdin: "r\n../x.txt\nn\n"}, "o.zip")
	if r.Code != 1 || !strings.Contains(r.Stderr, `warning: skipped "../x.txt" (path traversal)`) ||
		testutil.Exists(filepath.Join(filepath.Dir(dir), "x.txt")) {
		t.Errorf("rename traversal: code %d stderr %q", r.Code, r.Stderr)
	}
	// Read-only existing files are overwritten with -o.
	dir = setup(t)
	os.Chmod(filepath.Join(dir, "a.txt"), 0o444)
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-o", "o.zip")
	if r.Code != 0 || read(dir) != "new-a,new-b" {
		t.Errorf("read-only: code %d %q %q", r.Code, read(dir), r.Stderr)
	}
}

func TestZipSlip(t *testing.T) {
	base := t.TempDir()
	dest := filepath.Join(base, "dest")
	bad := []string{"../evil.txt", "C:/evil.txt", "/abs.txt", `..\evil2.txt`, "a/../../evil3.txt",
		"//server/share/unc.txt", `\\server\share\unc2.txt`, "c:rel.txt"}
	invalid := []string{"CON", "sub/nul.txt", "a.txt:stream", "dots./x.txt", "trail "}
	var ents []entry
	for _, n := range append(append([]string{}, bad...), invalid...) {
		ents = append(ents, entry{name: n, data: "evil"})
	}
	ents = append(ents, entry{name: "ok/../fine.txt", data: "fine"}, entry{name: "good.txt", data: "good"})
	zp := makeZip(t, base, "slip.zip", ents)
	cDrive := testutil.Exists(`C:\evil.txt`)

	r := bin.Run(t, testutil.Opts{Dir: base}, "-d", dest, zp)
	if r.Code != 1 {
		t.Errorf("exit code %d, want 1", r.Code)
	}
	for _, n := range bad {
		if w := fmt.Sprintf("warning: skipped %q (path traversal)\n", n); !strings.Contains(r.Stderr, w) {
			t.Errorf("stderr lacks %q", w)
		}
	}
	for _, n := range invalid {
		if w := fmt.Sprintf("warning: skipped %q (invalid name)\n", n); !strings.Contains(r.Stderr, w) {
			t.Errorf("stderr lacks %q", w)
		}
	}
	if testutil.ReadFile(t, filepath.Join(dest, "good.txt")) != "good" || testutil.ReadFile(t, filepath.Join(dest, "fine.txt")) != "fine" {
		t.Error("safe entries not extracted")
	}
	// Nothing outside dest, and dest holds only the safe files.
	names := func(d string) []string {
		es, _ := os.ReadDir(d)
		var out []string
		for _, e := range es {
			out = append(out, e.Name())
		}
		sort.Strings(out)
		return out
	}
	if got := strings.Join(names(base), ","); got != "dest,slip.zip" {
		t.Errorf("base contains %s", got)
	}
	if got := strings.Join(names(dest), ","); got != "fine.txt,good.txt" {
		t.Errorf("dest contains %s", got)
	}
	if !cDrive && testutil.Exists(`C:\evil.txt`) {
		os.Remove(`C:\evil.txt`)
		t.Error(`C:\evil.txt was created`)
	}
	// -j does not bypass the checks either.
	r = bin.Run(t, testutil.Opts{Dir: base}, "-j", "-d", dest, zp, "../evil.txt")
	if r.Code != 1 || !strings.Contains(r.Stderr, "path traversal") || testutil.Exists(filepath.Join(dest, "evil.txt")) {
		t.Errorf("-j: code %d stderr %q", r.Code, r.Stderr)
	}
}

func makeLink(t *testing.T, target, link string, dir bool) {
	t.Helper()
	if err := os.Symlink(target, link); err == nil {
		return
	}
	if dir {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err == nil {
			return
		} else {
			t.Skipf("cannot create link: %v %s", err, out)
		}
	}
	t.Skip("symlinks unavailable")
}

func TestLinksNotFollowed(t *testing.T) {
	base := t.TempDir()
	outside := filepath.Join(base, "outside")
	dest := filepath.Join(base, "dest")
	os.MkdirAll(outside, 0o755)
	os.MkdirAll(dest, 0o755)
	makeLink(t, outside, filepath.Join(dest, "ldir"), true)
	zp := makeZip(t, base, "l.zip", []entry{{name: "ldir/x.txt", data: "x"}, {name: "ldir/", data: ""}, {name: "y.txt", data: "y"}})
	r := bin.Run(t, testutil.Opts{Dir: base}, "-o", "-d", dest, zp)
	if r.Code != 1 || !strings.Contains(r.Stderr, "refusing to follow symbolic link or junction") {
		t.Errorf("dir link: code %d stderr %q", r.Code, r.Stderr)
	}
	if es, _ := os.ReadDir(outside); len(es) != 0 {
		t.Errorf("wrote through directory link: %v", es)
	}
	if testutil.ReadFile(t, filepath.Join(dest, "y.txt")) != "y" {
		t.Error("y.txt missing")
	}
}

func TestFileLinkReplaced(t *testing.T) {
	base := t.TempDir()
	dest := filepath.Join(base, "dest")
	os.MkdirAll(dest, 0o755)
	target := testutil.WriteFile(t, base, "target.txt", "precious")
	link := filepath.Join(dest, "f.txt")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	zp := makeZip(t, base, "f.zip", []entry{{name: "f.txt", data: "from zip"}})
	r := bin.Run(t, testutil.Opts{Dir: base}, "-o", "-d", dest, zp)
	if r.Code != 0 {
		t.Errorf("code %d stderr %q", r.Code, r.Stderr)
	}
	if testutil.ReadFile(t, target) != "precious" {
		t.Error("wrote through file symlink")
	}
	fi, err := os.Lstat(link)
	if err != nil || fi.Mode()&os.ModeSymlink != 0 || testutil.ReadFile(t, link) != "from zip" {
		t.Errorf("link not replaced by a regular file: %v %v", fi, err)
	}
}

func TestList(t *testing.T) {
	dir := t.TempDir()
	makeZip(t, dir, "s.zip", sample())
	r := bin.Run(t, testutil.Opts{Dir: dir}, "-l", "s.zip")
	want := "Archive:  s.zip\n" +
		"  Length      Date    Time    Name\n" +
		"---------  ---------- -----   ----\n" +
		"        6  2023-01-02 03:04   a.txt\n" +
		"        0  2022-06-07 08:09   dir/\n" +
		fmt.Sprintf("%9d  2024-03-05 14:07   dir/b.txt\n", len(big)) +
		"        0  2021-02-03 04:05   dir/sub/\n" +
		"        6  2024-03-05 14:07   dir/sub/c.md\n" +
		"---------                     -------\n" +
		fmt.Sprintf("%9d                     5 files\n", len(big)+12)
	if r.Code != 0 || r.Stdout != want {
		t.Errorf("-l: code %d\n%s\nwant:\n%s", r.Code, r.Stdout, want)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-lq", "s.zip", "a.txt")
	if !strings.HasPrefix(r.Stdout, "  Length") || !strings.HasSuffix(r.Stdout, "1 file\n") {
		t.Errorf("-lq: %q", r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-l", "-qq", "s.zip", "a.txt")
	if r.Stdout != "        6  2023-01-02 03:04   a.txt\n" {
		t.Errorf("-lqq: %q", r.Stdout)
	}
}

func TestVerboseList(t *testing.T) {
	dir := t.TempDir()
	makeZip(t, dir, "s.zip", sample())
	r := bin.Run(t, testutil.Opts{Dir: dir}, "-v", "s.zip")
	if r.Code != 0 {
		t.Fatalf("code %d %q", r.Code, r.Stderr)
	}
	l := lines(r.Stdout)
	if l[1] != " Length   Method    Size  Cmpr    Date    Time   CRC-32   Name" {
		t.Errorf("header %q", l[1])
	}
	wantA := fmt.Sprintf("       6  Stored        6   0%% 2023-01-02 03:04 %08x  a.txt", crc32.ChecksumIEEE([]byte("alpha\n")))
	if l[3] != wantA {
		t.Errorf("row a:\n%q\nwant\n%q", l[3], wantA)
	}
	if !strings.Contains(l[5], "  Defl:N ") || !strings.HasSuffix(l[5], fmt.Sprintf("%08x  dir/b.txt", crc32.ChecksumIEEE([]byte(big)))) {
		t.Errorf("row b: %q", l[5])
	}
	if !strings.HasSuffix(l[len(l)-1], "5 files") {
		t.Errorf("footer %q", l[len(l)-1])
	}
	// -v without an archive prints the version.
	r = bin.Run(t, testutil.Opts{}, "-v")
	if r.Code != 0 || r.Stdout != "unzip (wintools) 0.1\n" {
		t.Errorf("-v alone: %q", r.Stdout)
	}
}

func TestTest(t *testing.T) {
	dir := t.TempDir()
	makeZip(t, dir, "s.zip", sample())
	r := bin.Run(t, testutil.Opts{Dir: dir}, "-t", "s.zip")
	if r.Code != 0 || !strings.Contains(r.Stdout, "    testing: dir/b.txt                OK\n") ||
		!strings.HasSuffix(r.Stdout, "No errors detected in compressed data of s.zip.\n") {
		t.Errorf("-t: code %d %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-tq", "s.zip")
	if r.Code != 0 || r.Stdout != "No errors detected in compressed data of s.zip.\n" {
		t.Errorf("-tq: %q", r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-tqq", "s.zip")
	if r.Code != 0 || r.Stdout != "" {
		t.Errorf("-tqq: %q", r.Stdout)
	}

	makeZip(t, dir, "bad.zip", []entry{{name: "ok.txt", data: "fine"}, {name: "bad.txt", data: "corrupt me", badCRC: true}})
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-t", "bad.zip")
	good := crc32.ChecksumIEEE([]byte("corrupt me"))
	if r.Code != 2 || !strings.Contains(r.Stderr, fmt.Sprintf("bad CRC %08x  (should be %08x)", good, good^0xdeadbeef)) ||
		!strings.Contains(r.Stderr, "At least one error was detected in bad.zip.") || strings.Contains(r.Stdout, "No errors") {
		t.Errorf("bad CRC: code %d stdout %q stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	// Extraction reports the bad CRC with exit 2 but extracts the rest.
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-o", "-d", "x", "bad.zip")
	if r.Code != 2 || !strings.Contains(r.Stderr, "x/bad.txt  bad CRC") || testutil.ReadFile(t, filepath.Join(dir, "x", "ok.txt")) != "fine" {
		t.Errorf("extract bad CRC: code %d stderr %q", r.Code, r.Stderr)
	}
}

func TestPipeAndNames(t *testing.T) {
	dir := t.TempDir()
	makeZip(t, dir, "s.zip", sample())
	r := bin.Run(t, testutil.Opts{Dir: dir}, "-p", "s.zip", "a.txt", "dir/sub/*")
	if r.Code != 0 || r.Stdout != "alpha\ngamma\n" || r.Stderr != "" {
		t.Errorf("-p: code %d %q %q", r.Code, r.Stdout, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-Z1", "s.zip")
	if r.Code != 0 || r.Stdout != "a.txt\ndir/\ndir/b.txt\ndir/sub/\ndir/sub/c.md\n" {
		t.Errorf("-Z1: %q", r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-Z", "-1", "s.zip", "*.md")
	if r.Stdout != "dir/sub/c.md\n" {
		t.Errorf("-Z -1: %q", r.Stdout)
	}
	if es, _ := os.ReadDir(dir); len(es) != 1 {
		t.Errorf("-p/-Z1 created files: %v", es)
	}
}

func TestPatterns(t *testing.T) {
	dir := t.TempDir()
	makeZip(t, dir, "s.zip", sample())
	z1 := func(args ...string) (string, int, string) {
		r := bin.Run(t, testutil.Opts{Dir: dir}, append([]string{"-Z1", "s.zip"}, args...)...)
		return strings.Join(lines(r.Stdout), " "), r.Code, r.Stderr
	}
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"*.txt"}, "a.txt dir/b.txt"},
		{[]string{"dir/*"}, "dir/ dir/b.txt dir/sub/ dir/sub/c.md"},
		{[]string{"?.txt"}, "a.txt"},
		{[]string{"dir/[a-c].txt"}, "dir/b.txt"},
		{[]string{"dir/[!b].txt"}, ""},
		{[]string{"*", "-x", "*.txt", "*/"}, "dir/sub/c.md"},
		{[]string{"-x", "dir/*"}, "a.txt"},
		{[]string{"-C", "A.TXT"}, "a.txt"},
		{[]string{`dir\sub\*`}, "dir/sub/ dir/sub/c.md"},
	}
	for _, c := range cases {
		got, code, stderr := z1(c.args...)
		if got != c.want {
			t.Errorf("%q: got %q (code %d, %q), want %q", c.args, got, code, stderr, c.want)
		}
	}
	got, code, stderr := z1("A.TXT")
	if got != "" || code != 11 || stderr != "caution: filename not matched:  A.TXT\n" {
		t.Errorf("case-sensitive: %q %d %q", got, code, stderr)
	}
	r := bin.Run(t, testutil.Opts{Dir: dir}, "s.zip", "nothing*")
	if r.Code != 11 || !strings.Contains(r.Stderr, "caution: filename not matched:  nothing*") {
		t.Errorf("extract unmatched: %d %q", r.Code, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-Z1", "s.zip", "a.txt", "-x", "zzz")
	if r.Code != 0 || !strings.Contains(r.Stderr, "caution: excluded filename not matched:  zzz") {
		t.Errorf("unmatched exclude: %d %q", r.Code, r.Stderr)
	}
}

func TestJunkPaths(t *testing.T) {
	dir := t.TempDir()
	makeZip(t, dir, "s.zip", sample())
	r := bin.Run(t, testutil.Opts{Dir: dir}, "-j", "-d", "flat", "s.zip")
	if r.Code != 0 || strings.Contains(r.Stdout, "creating") {
		t.Errorf("-j: %d %q %q", r.Code, r.Stdout, r.Stderr)
	}
	es, _ := os.ReadDir(filepath.Join(dir, "flat"))
	var names []string
	for _, e := range es {
		names = append(names, e.Name())
	}
	if strings.Join(names, ",") != "a.txt,b.txt,c.md" {
		t.Errorf("flat has %v", names)
	}
}

func TestEncryptedSkipped(t *testing.T) {
	dir := t.TempDir()
	makeZip(t, dir, "e.zip", []entry{{name: "secret.txt", data: "xx", crypt: true}, {name: "plain.txt", data: "p"}})
	r := bin.Run(t, testutil.Opts{Dir: dir}, "e.zip")
	if r.Code != 1 || !strings.Contains(r.Stderr, "skipping: secret.txt  encrypted") ||
		testutil.Exists(filepath.Join(dir, "secret.txt")) || !testutil.Exists(filepath.Join(dir, "plain.txt")) {
		t.Errorf("code %d stderr %q", r.Code, r.Stderr)
	}
}

func TestErrors(t *testing.T) {
	dir := t.TempDir()
	r := bin.Run(t, testutil.Opts{Dir: dir}, "missing")
	if r.Code != 9 || r.Stderr != "unzip:  cannot find or open missing, missing.zip or missing.ZIP.\n" {
		t.Errorf("missing: %d %q", r.Code, r.Stderr)
	}
	testutil.WriteFile(t, dir, "junk.zip", "this is not a zip file at all")
	r = bin.Run(t, testutil.Opts{Dir: dir}, "junk.zip")
	if r.Code != 3 || !strings.Contains(r.Stderr, "End-of-central-directory signature not found") {
		t.Errorf("corrupt: %d %q", r.Code, r.Stderr)
	}
	makeZip(t, dir, "empty.zip", nil)
	r = bin.Run(t, testutil.Opts{Dir: dir}, "empty.zip")
	if r.Code != 1 || !strings.Contains(r.Stderr, "zipfile is empty") {
		t.Errorf("empty: %d %q", r.Code, r.Stderr)
	}
	for _, bad := range [][]string{{"-y", "a.zip"}, {"--bogus"}, {"-d"}, {"-Z", "a.zip"}} {
		r = bin.Run(t, testutil.Opts{Dir: dir}, bad...)
		if r.Code != 10 || r.Stdout != "" || !strings.HasPrefix(r.Stderr, "unzip: ") {
			t.Errorf("%q: %d %q %q", bad, r.Code, r.Stdout, r.Stderr)
		}
	}
	for _, args := range [][]string{nil, {"-h"}, {"--help"}} {
		r = bin.Run(t, testutil.Opts{Dir: dir}, args...)
		if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: unzip") {
			t.Errorf("%q: %d %q", args, r.Code, r.Stdout)
		}
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "unzip (wintools) 0.1\n" {
		t.Errorf("--version: %q", r.Stdout)
	}
	// A file where a directory is needed.
	makeZip(t, dir, "s.zip", sample())
	testutil.WriteFile(t, dir, "blk/dir", "i am a file")
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-o", "-d", "blk", "s.zip")
	if r.Code != 1 || !strings.Contains(r.Stderr, "not a directory") || testutil.ReadFile(t, filepath.Join(dir, "blk", "a.txt")) != "alpha\n" {
		t.Errorf("file blocks dir: %d %q", r.Code, r.Stderr)
	}
}

func TestWildMatch(t *testing.T) {
	cases := []struct {
		p, s string
		fold bool
		want bool
	}{
		{"*", "a/b/c", false, true},
		{"*.txt", "dir/x.txt", false, true},
		{"*.txt", "x.txt.bak", false, false},
		{"a?c", "abc", false, true},
		{"a?c", "ac", false, false},
		{"[abc]x", "bx", false, true},
		{"[a-c]x", "dx", false, false},
		{"[!a-c]x", "dx", false, true},
		{"[^a-c]x", "ax", false, false},
		{"[]]", "]", false, true},
		{"[", "[", false, true},
		{"a[", "a[", false, true},
		{"ABC", "abc", false, false},
		{"ABC", "abc", true, true},
		{"[A-C]*", "beta", true, true},
		{"*a*b*", "xxaxxbxx", false, true},
		{"*a*b", "xxaxxbxxc", false, false},
		{`d\*`, "d/x", false, true},
		{"é?", "éa", false, true},
		{"", "", false, true},
		{"", "a", false, false},
	}
	for _, c := range cases {
		if got := wildMatch(c.p, c.s, c.fold); got != c.want {
			t.Errorf("wildMatch(%q, %q, %v) = %v", c.p, c.s, c.fold, got)
		}
	}
}

func TestSafeName(t *testing.T) {
	cases := []struct{ in, rel, reason string }{
		{"a.txt", "a.txt", ""},
		{"dir/", "dir", ""},
		{"a/./b/../c.txt", "a/c.txt", ""},
		{`win\path.txt`, "win/path.txt", ""},
		{"./", "", ""},
		{"../x", "", "path traversal"},
		{"a/../../x", "", "path traversal"},
		{"..", "", "path traversal"},
		{"/x", "", "path traversal"},
		{`\x`, "", "path traversal"},
		{"C:/x", "", "path traversal"},
		{"c:x", "", "path traversal"},
		{"//srv/share/x", "", "path traversal"},
		{"a:b", "", "path traversal"},
		{"ab:c", "", "invalid name"},
		{"nul", "", "invalid name"},
		{"d/Com1.txt", "", "invalid name"},
		{"LPT9", "", "invalid name"},
		{"console.txt", "console.txt", ""},
		{"x/.. /y", "", "invalid name"},
		{"a?.txt", "", "invalid name"},
		{"tab\there", "", "invalid name"},
		{"...", "", "invalid name"},
	}
	for _, c := range cases {
		rel, reason := safeName(c.in)
		if rel != c.rel || reason != c.reason {
			t.Errorf("safeName(%q) = %q, %q; want %q, %q", c.in, rel, reason, c.rel, c.reason)
		}
	}
}

func TestEnsureDir(t *testing.T) {
	root := t.TempDir()
	created, err := ensureDir(root, "a/b/c")
	if err != nil || !created || !testutil.Exists(filepath.Join(root, "a", "b", "c")) {
		t.Fatalf("ensureDir: %v %v", created, err)
	}
	created, err = ensureDir(root, "a/b")
	if err != nil || created {
		t.Errorf("existing: %v %v", created, err)
	}
	outside := t.TempDir()
	makeLink(t, outside, filepath.Join(root, "a", "link"), true)
	if _, err := ensureDir(root, "a/link/x"); !errors.Is(err, errLink) {
		t.Errorf("through link: %v", err)
	}
	if testutil.Exists(filepath.Join(outside, "x")) {
		t.Error("created through link")
	}
}

func TestSeverity(t *testing.T) {
	order := []int{0, 1, 11, 2, 3, 50, 9}
	for i := 1; i < len(order); i++ {
		if severity(order[i-1]) >= severity(order[i]) {
			t.Errorf("severity(%d) >= severity(%d)", order[i-1], order[i])
		}
	}
}
