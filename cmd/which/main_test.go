package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("which")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

const defExts = ".COM;.EXE;.BAT;.CMD"

// fixture lays out two PATH directories with fake programs.
type fixture struct {
	root, d1, d2, cwd string
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	root := t.TempDir()
	f := fixture{root: root, d1: filepath.Join(root, "d1"), d2: filepath.Join(root, "d2"), cwd: filepath.Join(root, "cwd")}
	for _, p := range []string{
		"d1/tool.exe", "d1/tool.bat", "d1/only1.cmd", "d1/notes.txt", "d1/both.exe", "d1/mixed.COM",
		"d2/tool.exe", "d2/only2.bat", "d2/both.exe", "d2/noext",
		"cwd/local.exe", "cwd/sub/rel.exe",
	} {
		testutil.WriteFile(t, root, p, "@echo off\r\n")
	}
	if err := os.MkdirAll(filepath.Join(f.d1, "dir.exe"), 0o755); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f fixture) env(path string, pathext ...string) []string {
	e := []string{"SystemRoot=" + os.Getenv("SystemRoot"), "PATH=" + path}
	if len(pathext) > 0 {
		e = append(e, "PATHEXT="+pathext[0])
	}
	return e
}

func (f fixture) path() string { return f.d1 + ";" + f.d2 }

func lines(s string) []string {
	s = strings.TrimSuffix(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func equalPaths(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if !strings.EqualFold(got[i], want[i]) {
			return false
		}
	}
	return true
}

func TestHelpVersion(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: which") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "which (wintools) 0.1\n" {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
}

func TestUsageErrors(t *testing.T) {
	tests := []struct {
		args []string
		msg  string
	}{
		{nil, "which: missing operand"},
		{[]string{"-a"}, "which: missing operand"},
		{[]string{"-x", "tool"}, "which: invalid option -- 'x'"},
		{[]string{"-ax", "tool"}, "which: invalid option -- 'x'"},
		{[]string{"--bogus", "tool"}, "which: unrecognized option '--bogus'"},
	}
	for _, tt := range tests {
		r := bin.Run(t, testutil.Opts{}, tt.args...)
		if r.Code != 1 || r.Stdout != "" || !strings.Contains(r.Stderr, tt.msg) ||
			!strings.Contains(r.Stderr, "Try 'which --help' for more information.") {
			t.Errorf("which %q: code %d, stdout %q, stderr %q", tt.args, r.Code, r.Stdout, r.Stderr)
		}
	}
}

func TestLookup(t *testing.T) {
	f := newFixture(t)
	j := filepath.Join
	tests := []struct {
		name    string
		args    []string
		pathext []string
		want    []string
		code    int
	}{
		{"first match", []string{"tool"}, nil, []string{j(f.d1, "tool.exe")}, 0},
		{"pathext order", []string{"tool"}, []string{".BAT;.EXE"}, []string{j(f.d1, "tool.bat")}, 0},
		{"lowercase pathext", []string{"tool"}, []string{".bat;.exe"}, []string{j(f.d1, "tool.bat")}, 0},
		{"default pathext when unset", []string{"only1"}, nil, []string{j(f.d1, "only1.cmd")}, 0},
		{"-a", []string{"-a", "tool"}, nil, []string{j(f.d1, "tool.exe"), j(f.d1, "tool.bat"), j(f.d2, "tool.exe")}, 0},
		{"--all", []string{"--all", "both"}, nil, []string{j(f.d1, "both.exe"), j(f.d2, "both.exe")}, 0},
		{"second dir", []string{"only2"}, nil, []string{j(f.d2, "only2.bat")}, 0},
		{"explicit ext", []string{"tool.bat"}, nil, []string{j(f.d1, "tool.bat")}, 0},
		{"explicit ext case", []string{"TOOL.EXE"}, nil, []string{j(f.d1, "TOOL.EXE")}, 0},
		{"upper-case file ext", []string{"mixed"}, nil, []string{j(f.d1, "mixed.com")}, 0},
		{"multiple names", []string{"only2", "only1"}, nil, []string{j(f.d2, "only2.bat"), j(f.d1, "only1.cmd")}, 0},
		{"non-pathext ext", []string{"notes.txt"}, nil, nil, 1},
		{"no ext file", []string{"noext"}, nil, nil, 1},
		{"directory skipped", []string{"dir"}, nil, nil, 1},
		{"cwd not searched", []string{"local"}, nil, nil, 1},
		{"missing", []string{"nothing"}, nil, nil, 1},
		{"some missing", []string{"nothing", "only1"}, nil, []string{j(f.d1, "only1.cmd")}, 1},
		{"after --", []string{"--", "only1"}, nil, []string{j(f.d1, "only1.cmd")}, 0},
		{"absolute path", []string{j(f.d2, "both")}, nil, []string{j(f.d2, "both.exe")}, 0},
		{"absolute path with ext", []string{j(f.d1, "tool.bat")}, nil, []string{j(f.d1, "tool.bat")}, 0},
		{"absolute path -a", []string{"-a", j(f.d1, "tool")}, nil, []string{j(f.d1, "tool.exe"), j(f.d1, "tool.bat")}, 0},
		{"relative path", []string{`.\local`}, nil, []string{`.\local.exe`}, 0},
		{"relative forward slash", []string{"sub/rel"}, nil, []string{"sub/rel.exe"}, 0},
		{"path missing", []string{j(f.d2, "tool.bat")}, nil, nil, 1},
	}
	for _, tt := range tests {
		r := bin.Run(t, testutil.Opts{Dir: f.cwd, Env: f.env(f.path(), tt.pathext...)}, tt.args...)
		if got := lines(r.Stdout); r.Code != tt.code || !equalPaths(got, tt.want) {
			t.Errorf("%s: which %q = code %d, %q, stderr %q; want %d, %q", tt.name, tt.args, r.Code, got, r.Stderr, tt.code, tt.want)
		}
		if tt.code == 0 && r.Stderr != "" {
			t.Errorf("%s: unexpected stderr %q", tt.name, r.Stderr)
		}
	}
}

func TestNotFoundMessage(t *testing.T) {
	f := newFixture(t)
	r := bin.Run(t, testutil.Opts{Env: f.env(f.path())}, "nothing", "only1", "ghost")
	want := "which: no nothing in (" + f.path() + ")\nwhich: no ghost in (" + f.path() + ")\n"
	if r.Code != 1 || r.Stderr != want {
		t.Errorf("code %d, stderr %q, want %q", r.Code, r.Stderr, want)
	}
}

func TestSilent(t *testing.T) {
	f := newFixture(t)
	for _, opt := range []string{"-s", "--silent", "--quiet", "-as", "-sa"} {
		for _, c := range []struct {
			name string
			code int
		}{{"tool", 0}, {"nothing", 1}} {
			r := bin.Run(t, testutil.Opts{Env: f.env(f.path())}, opt, c.name)
			if r.Code != c.code || r.Stdout != "" || r.Stderr != "" {
				t.Errorf("which %s %s: code %d, stdout %q, stderr %q", opt, c.name, r.Code, r.Stdout, r.Stderr)
			}
		}
	}
}

func TestPathQuirks(t *testing.T) {
	f := newFixture(t)
	tests := []struct {
		name string
		path string
		args []string
		want []string
	}{
		{"empty entries", ";" + f.d1 + ";;", []string{"only1"}, []string{filepath.Join(f.d1, "only1.cmd")}},
		{"quoted entry", `"` + f.d2 + `"`, []string{"only2"}, []string{filepath.Join(f.d2, "only2.bat")}},
		{"duplicate dir -a", f.d1 + ";" + f.d1, []string{"-a", "only1"}, []string{filepath.Join(f.d1, "only1.cmd")}},
		{"duplicate dir different case -a", f.d1 + ";" + strings.ToUpper(f.d1), []string{"-a", "only1"}, []string{filepath.Join(f.d1, "only1.cmd")}},
		{"trailing separator", f.d1 + `\`, []string{"only1"}, []string{filepath.Join(f.d1, "only1.cmd")}},
	}
	for _, tt := range tests {
		r := bin.Run(t, testutil.Opts{Env: f.env(tt.path)}, tt.args...)
		if got := lines(r.Stdout); r.Code != 0 || !equalPaths(got, tt.want) {
			t.Errorf("%s: code %d, %q, stderr %q; want %q", tt.name, r.Code, got, r.Stderr, tt.want)
		}
	}

	r := bin.Run(t, testutil.Opts{Env: f.env("")}, "tool")
	if r.Code != 1 || r.Stdout != "" || r.Stderr != "which: no tool in ()\n" {
		t.Errorf("empty PATH: code %d, %q, %q", r.Code, r.Stdout, r.Stderr)
	}
}

func TestPathExts(t *testing.T) {
	tests := []struct {
		env  string
		want []string
	}{
		{"", []string{".com", ".exe", ".bat", ".cmd"}},
		{".EXE", []string{".exe"}},
		{".Exe;;.PS1;", []string{".exe", ".ps1"}},
	}
	for _, tt := range tests {
		t.Setenv("PATHEXT", tt.env)
		if got := pathExts(); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("PATHEXT=%q: pathExts() = %q, want %q", tt.env, got, tt.want)
		}
	}
}

func TestHasExt(t *testing.T) {
	exts := []string{".exe", ".bat"}
	tests := []struct {
		p    string
		want bool
	}{
		{"a.exe", true}, {"a.EXE", true}, {`c:\x\a.Bat`, true}, {"a.txt", false},
		{"a", false}, {"a.exe.txt", false}, {"a.txt.exe", true}, {".exe", true}, {`dir.exe\a`, false},
	}
	for _, tt := range tests {
		if got := hasExt(tt.p, exts); got != tt.want {
			t.Errorf("hasExt(%q) = %v, want %v", tt.p, got, tt.want)
		}
	}
	if hasExt("a.exe", nil) {
		t.Error("hasExt with no exts should be false")
	}
}

func TestCandidates(t *testing.T) {
	exts := []string{".com", ".exe"}
	tests := []struct {
		base string
		want []string
	}{
		{"tool", []string{"tool.com", "tool.exe"}},
		{"tool.EXE", []string{"tool.EXE"}},
		{"tool.txt", []string{"tool.txt.com", "tool.txt.exe"}},
		{`d\tool`, []string{`d\tool.com`, `d\tool.exe`}},
	}
	for _, tt := range tests {
		if got := candidates(tt.base, exts); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("candidates(%q) = %q, want %q", tt.base, got, tt.want)
		}
	}
	if got := candidates("tool", nil); len(got) != 0 {
		t.Errorf("candidates with no exts = %q", got)
	}
}

func TestIsExecutable(t *testing.T) {
	f := newFixture(t)
	exts := []string{".exe", ".bat"}
	tests := []struct {
		p    string
		want bool
	}{
		{filepath.Join(f.d1, "tool.exe"), true},
		{filepath.Join(f.d1, "tool.bat"), true},
		{filepath.Join(f.d1, "only1.cmd"), false}, // not in exts
		{filepath.Join(f.d1, "notes.txt"), false},
		{filepath.Join(f.d1, "dir.exe"), false},
		{filepath.Join(f.d1, "missing.exe"), false},
		{filepath.Join(f.d2, "noext"), false},
	}
	for _, tt := range tests {
		if got := isExecutable(tt.p, exts); got != tt.want {
			t.Errorf("isExecutable(%q) = %v, want %v", tt.p, got, tt.want)
		}
	}
}

func TestFind(t *testing.T) {
	f := newFixture(t)
	exts := []string{".exe", ".bat", ".cmd"}
	dirs := []string{f.d1, "", `"` + f.d2 + `"`, f.d1}
	j := filepath.Join
	tests := []struct {
		name string
		all  bool
		want []string
	}{
		{"tool", false, []string{j(f.d1, "tool.exe")}},
		{"tool", true, []string{j(f.d1, "tool.exe"), j(f.d1, "tool.bat"), j(f.d2, "tool.exe")}},
		{"only2", true, []string{j(f.d2, "only2.bat")}},
		{"nothing", true, nil},
		{"dir", true, nil},
		{j(f.d1, "tool"), false, []string{j(f.d1, "tool.exe")}},
		{j(f.d1, "tool"), true, []string{j(f.d1, "tool.exe"), j(f.d1, "tool.bat")}},
		{j(f.d1, "only1.cmd"), false, []string{j(f.d1, "only1.cmd")}},
		{j(f.d2, "only2"), false, []string{j(f.d2, "only2.bat")}},
		{j(f.root, "cwd", "local"), false, []string{j(f.root, "cwd", "local.exe")}},
	}
	for _, tt := range tests {
		if got := find(tt.name, dirs, exts, tt.all); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("find(%q, all=%v) = %q, want %q", tt.name, tt.all, got, tt.want)
		}
	}
	if got := find("tool", nil, exts, true); got != nil {
		t.Errorf("find with no dirs = %q", got)
	}
}
