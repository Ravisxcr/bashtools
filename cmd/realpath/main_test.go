package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("realpath")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

// realDir returns a fresh temp dir in canonical form, with a file "f" and a
// directory "d" containing "g".
func realDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	testutil.WriteFile(t, d, "f", "x")
	testutil.WriteFile(t, d, "d/g", "y")
	return d
}

func lines(s string) []string {
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

func eq(a, b string) bool { return strings.EqualFold(a, b) }

func TestBasic(t *testing.T) {
	d := realDir(t)
	for _, tc := range []struct{ arg, want string }{
		{"f", filepath.Join(d, "f")},
		{".", d},
		{"d", filepath.Join(d, "d")},
		{"d/g", filepath.Join(d, "d", "g")},
		{`d\..\f`, filepath.Join(d, "f")},
		{`.\d\.\g`, filepath.Join(d, "d", "g")},
		{"d//g/", filepath.Join(d, "d", "g")},
		{"missing", filepath.Join(d, "missing")},
		{"d/missing", filepath.Join(d, "d", "missing")},
		{filepath.Join(d, "f"), filepath.Join(d, "f")},
		{strings.ReplaceAll(filepath.Join(d, "d", "g"), `\`, "/"), filepath.Join(d, "d", "g")},
	} {
		r := bin.Run(t, testutil.Opts{Dir: d}, tc.arg)
		if r.Code != 0 || !eq(strings.TrimSuffix(r.Stdout, "\n"), tc.want) {
			t.Errorf("realpath %q = %q (code %d, %q), want %q", tc.arg, r.Stdout, r.Code, r.Stderr, tc.want)
		}
	}
}

func TestOnDiskSpelling(t *testing.T) {
	d := realDir(t)
	r := bin.Run(t, testutil.Opts{Dir: d}, "D/G")
	if r.Code != 0 || strings.TrimSuffix(r.Stdout, "\n") != filepath.Join(d, "d", "g") {
		t.Errorf("realpath D/G = %q, want %q", r.Stdout, filepath.Join(d, "d", "g"))
	}
	r = bin.Run(t, testutil.Opts{Dir: d}, "-s", "D/G")
	if r.Code != 0 || strings.TrimSuffix(r.Stdout, "\n") != filepath.Join(d, "D", "G") {
		t.Errorf("realpath -s D/G = %q", r.Stdout)
	}
}

func TestRootAndDrive(t *testing.T) {
	d := realDir(t)
	vol := filepath.VolumeName(d)
	r := bin.Run(t, testutil.Opts{Dir: d}, `\`)
	if r.Code != 0 || !eq(strings.TrimSuffix(r.Stdout, "\n"), vol+`\`) {
		t.Errorf(`realpath \ = %q`, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: d}, vol+"f")
	if r.Code != 0 || !eq(strings.TrimSuffix(r.Stdout, "\n"), filepath.Join(d, "f")) {
		t.Errorf("realpath %sf = %q (%q)", vol, r.Stdout, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Dir: d}, "-m", vol+`\..\..`)
	if r.Code != 0 || !eq(strings.TrimSuffix(r.Stdout, "\n"), vol+`\`) {
		t.Errorf(`realpath C:\..\.. = %q`, r.Stdout)
	}
}

func TestModes(t *testing.T) {
	d := realDir(t)
	type want struct {
		code int
		out  string
	}
	for _, tc := range []struct {
		args []string
		want want
	}{
		{[]string{"missing"}, want{0, filepath.Join(d, "missing")}},
		{[]string{"missing/x"}, want{1, ""}},
		{[]string{"f/x"}, want{1, ""}},
		{[]string{"-e", "f"}, want{0, filepath.Join(d, "f")}},
		{[]string{"-e", "missing"}, want{1, ""}},
		{[]string{"--canonicalize-existing", "d/missing"}, want{1, ""}},
		{[]string{"-m", "missing/x/../y"}, want{0, filepath.Join(d, "missing", "y")}},
		{[]string{"--canonicalize-missing", "a/b/c"}, want{0, filepath.Join(d, "a", "b", "c")}},
		{[]string{"-m", "f/x"}, want{0, filepath.Join(d, "f", "x")}},
		{[]string{"-me", "missing"}, want{1, ""}},
		{[]string{"-em", "missing/x"}, want{0, filepath.Join(d, "missing", "x")}},
	} {
		r := bin.Run(t, testutil.Opts{Dir: d}, tc.args...)
		got := strings.TrimSuffix(r.Stdout, "\n")
		if r.Code != tc.want.code || !eq(got, tc.want.out) {
			t.Errorf("realpath %q: code %d, out %q, stderr %q; want %d %q", tc.args, r.Code, got, r.Stderr, tc.want.code, tc.want.out)
		}
		if tc.want.code != 0 && !strings.HasPrefix(r.Stderr, "realpath: ") {
			t.Errorf("realpath %q: stderr %q", tc.args, r.Stderr)
		}
	}
}

func TestErrorMessages(t *testing.T) {
	d := realDir(t)
	r := bin.Run(t, testutil.Opts{Dir: d}, "-e", "nope", "f")
	if r.Code != 1 || r.Stderr != "realpath: nope: No such file or directory\n" || !eq(r.Stdout, filepath.Join(d, "f")+"\n") {
		t.Errorf("code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Dir: d}, "f/x")
	if r.Code != 1 || r.Stderr != "realpath: f/x: Not a directory\n" {
		t.Errorf("f/x: code %d, stderr %q", r.Code, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Dir: d}, "")
	if r.Code != 1 || !strings.Contains(r.Stderr, "No such file or directory") {
		t.Errorf("empty: code %d, stderr %q", r.Code, r.Stderr)
	}
	for _, q := range []string{"-q", "--quiet"} {
		r = bin.Run(t, testutil.Opts{Dir: d}, q, "-e", "nope", "f")
		if r.Code != 1 || r.Stderr != "" || !eq(r.Stdout, filepath.Join(d, "f")+"\n") {
			t.Errorf("%s: code %d, stdout %q, stderr %q", q, r.Code, r.Stdout, r.Stderr)
		}
	}
}

func TestSymlinks(t *testing.T) {
	d := realDir(t)
	if err := os.Symlink(filepath.Join(d, "d"), filepath.Join(d, "ld")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	os.Symlink(filepath.Join(d, "d", "g"), filepath.Join(d, "lg"))
	os.Symlink(filepath.Join(d, "gone"), filepath.Join(d, "dangling"))
	os.Symlink("d", filepath.Join(d, "rel"))
	testutil.WriteFile(t, d, "d/sub/h", "")
	os.Symlink(filepath.Join(d, "d", "sub"), filepath.Join(d, "lsub"))

	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"ld"}, 0, filepath.Join(d, "d")},
		{[]string{"ld/g"}, 0, filepath.Join(d, "d", "g")},
		{[]string{"lg"}, 0, filepath.Join(d, "d", "g")},
		{[]string{"rel/g"}, 0, filepath.Join(d, "d", "g")},
		{[]string{"-P", "lsub/.."}, 0, filepath.Join(d, "d")},
		{[]string{"lsub/.."}, 0, filepath.Join(d, "d")},
		{[]string{"-L", "lsub/.."}, 0, d},
		{[]string{"--logical", "lsub/../f"}, 0, filepath.Join(d, "f")},
		{[]string{"-LP", "lsub/.."}, 0, filepath.Join(d, "d")},
		{[]string{"--physical", "lsub/.."}, 0, filepath.Join(d, "d")},
		{[]string{"-s", "ld/g"}, 0, filepath.Join(d, "ld", "g")},
		{[]string{"--strip", "lsub/.."}, 0, d},
		{[]string{"--no-symlinks", "lg"}, 0, filepath.Join(d, "lg")},
		{[]string{"dangling"}, 0, filepath.Join(d, "dangling")},
		{[]string{"-e", "dangling"}, 1, ""},
		{[]string{"dangling/x"}, 1, ""},
		{[]string{"-m", "dangling/x"}, 0, filepath.Join(d, "dangling", "x")},
	} {
		r := bin.Run(t, testutil.Opts{Dir: d}, tc.args...)
		got := strings.TrimSuffix(r.Stdout, "\n")
		if r.Code != tc.code || !eq(got, tc.want) {
			t.Errorf("realpath %q: code %d, out %q, stderr %q; want %d %q", tc.args, r.Code, got, r.Stderr, tc.code, tc.want)
		}
	}
}

// TestJunctions uses directory junctions, which (unlike symlinks) need no
// special privilege, so link resolution is exercised on every machine.
func TestJunctions(t *testing.T) {
	d := realDir(t)
	testutil.WriteFile(t, d, "d/sub/h", "")
	out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(d, "jsub"), filepath.Join(d, "d", "sub")).CombinedOutput()
	if err != nil {
		t.Skipf("mklink /J failed: %v %s", err, out)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"jsub"}, filepath.Join(d, "d", "sub")},
		{[]string{"jsub/h"}, filepath.Join(d, "d", "sub", "h")},
		{[]string{"jsub/.."}, filepath.Join(d, "d")},
		{[]string{"-L", "jsub/.."}, d},
		{[]string{"-s", "jsub/h"}, filepath.Join(d, "jsub", "h")},
		{[]string{"-m", "jsub/new/x"}, filepath.Join(d, "d", "sub", "new", "x")},
		{[]string{"--relative-to=d", "jsub/h"}, `sub\h`},
	} {
		r := bin.Run(t, testutil.Opts{Dir: d}, tc.args...)
		if got := strings.TrimSuffix(r.Stdout, "\n"); r.Code != 0 || !eq(got, tc.want) {
			t.Errorf("realpath %q: code %d, out %q, stderr %q; want %q", tc.args, r.Code, got, r.Stderr, tc.want)
		}
	}
}

func TestRelative(t *testing.T) {
	d := realDir(t)
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"--relative-to=d", "d/g", "f", "."}, []string{"g", `..\f`, ".."}},
		{[]string{"--relative-to", d, "d/g"}, []string{`d\g`}},
		{[]string{"--relative-to=.", "."}, []string{"."}},
		{[]string{"--relative-base=d", "d/g", "f", "d"}, []string{"g", filepath.Join(d, "f"), "."}},
		{[]string{"--relative-base=.", "--relative-to=d", "d/g", "f"}, []string{"g", `..\f`}},
		// relative-to outside relative-base: everything absolute.
		{[]string{"--relative-base=d", "--relative-to=.", "d/g", "f"}, []string{filepath.Join(d, "d", "g"), filepath.Join(d, "f")}},
	} {
		r := bin.Run(t, testutil.Opts{Dir: d}, tc.args...)
		got := lines(r.Stdout)
		if r.Code != 0 || len(got) != len(tc.want) {
			t.Errorf("realpath %q: code %d, out %q, stderr %q", tc.args, r.Code, r.Stdout, r.Stderr)
			continue
		}
		for i := range got {
			if !eq(got[i], tc.want[i]) {
				t.Errorf("realpath %q: line %d = %q, want %q", tc.args, i, got[i], tc.want[i])
			}
		}
	}
	r := bin.Run(t, testutil.Opts{Dir: d}, "-e", "--relative-to=nope", "f")
	if r.Code != 1 || !strings.Contains(r.Stderr, "realpath: nope: No such file or directory") {
		t.Errorf("bad relative-to: code %d, %q", r.Code, r.Stderr)
	}
}

func TestZeroAndMultiple(t *testing.T) {
	d := realDir(t)
	for _, z := range []string{"-z", "--zero"} {
		r := bin.Run(t, testutil.Opts{Dir: d}, z, "f", "d")
		want := filepath.Join(d, "f") + "\x00" + filepath.Join(d, "d") + "\x00"
		if r.Code != 0 || !eq(r.Stdout, want) {
			t.Errorf("%s: %q", z, r.Stdout)
		}
	}
	r := bin.Run(t, testutil.Opts{Dir: d}, "--", "-x")
	if r.Code != 0 || !eq(r.Stdout, filepath.Join(d, "-x")+"\n") {
		t.Errorf("-- -x: %q %q", r.Stdout, r.Stderr)
	}
}

func TestWildcards(t *testing.T) {
	d := realDir(t)
	testutil.WriteFile(t, d, "a.txt", "")
	testutil.WriteFile(t, d, "b.txt", "")
	r := bin.Run(t, testutil.Opts{Dir: d}, "*.txt")
	want := []string{filepath.Join(d, "a.txt"), filepath.Join(d, "b.txt")}
	got := lines(r.Stdout)
	if r.Code != 0 || len(got) != 2 || !eq(got[0], want[0]) || !eq(got[1], want[1]) {
		t.Errorf("*.txt: %q", r.Stdout)
	}
}

func TestUsage(t *testing.T) {
	for _, tc := range []struct {
		args []string
		msg  string
	}{
		{nil, "missing operand"},
		{[]string{"-e"}, "missing operand"},
		{[]string{"-x", "f"}, "invalid option -- 'x'"},
		{[]string{"-ex", "f"}, "invalid option -- 'x'"},
		{[]string{"--bogus", "f"}, "unrecognized option '--bogus'"},
		{[]string{"f", "--relative-to"}, "option '--relative-to' requires an argument"},
		{[]string{"f", "--relative-base"}, "option '--relative-base' requires an argument"},
	} {
		r := bin.Run(t, testutil.Opts{}, tc.args...)
		if r.Code != 1 || r.Stdout != "" || !strings.Contains(r.Stderr, "realpath: "+tc.msg) ||
			!strings.Contains(r.Stderr, "Try 'realpath --help'") {
			t.Errorf("realpath %q: code %d, stdout %q, stderr %q", tc.args, r.Code, r.Stdout, r.Stderr)
		}
	}
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: realpath") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "realpath (wintools) 0.1\n" {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
}

func TestHelpers(t *testing.T) {
	root, comps := splitComponents(`C:\a/b\\c\`)
	if root != `C:\` || strings.Join(comps, "|") != "a|b|c" {
		t.Errorf("splitComponents = %q %q", root, comps)
	}
	root, comps = splitComponents(`\\srv\share\x`)
	if root != `\\srv\share\` || strings.Join(comps, "|") != "x" {
		t.Errorf("splitComponents UNC = %q %q", root, comps)
	}
	for _, tc := range []struct {
		p, base string
		want    bool
	}{
		{`C:\a\b`, `C:\a`, true}, {`C:\a`, `C:\a`, true}, {`C:\A\b`, `c:\a`, true},
		{`C:\ab`, `C:\a`, false}, {`C:\`, `C:\a`, false}, {`D:\a`, `C:\a`, false},
		{`C:\a\..b`, `C:\a`, true},
	} {
		if got := isUnder(tc.p, tc.base); got != tc.want {
			t.Errorf("isUnder(%q, %q) = %v", tc.p, tc.base, got)
		}
	}
	if got := relative(`D:\x`, `C:\a`, ""); got != `D:\x` {
		t.Errorf("relative across volumes = %q", got)
	}
	if got := relative(`C:\a\b`, `C:\a`, ""); got != "b" {
		t.Errorf("relative = %q", got)
	}
	if got := relative(`C:\x`, "", ""); got != `C:\x` {
		t.Errorf("relative without dir = %q", got)
	}
	wd, _ := os.Getwd()
	if p, err := rawAbs(`a\..\b`); err != nil || !eq(p, wd+`\a\..\b`) {
		t.Errorf("rawAbs = %q, %v", p, err)
	}
	if p, _ := rawAbs(`C:\x\..`); p != `C:\x\..` {
		t.Errorf("rawAbs abs = %q", p)
	}
}
