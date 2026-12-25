package pmatch

import (
	"bytes"
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"wintools/internal/proc"
)

func TestSigNum(t *testing.T) {
	ok := map[string]int{"0": 0, "9": 9, "64": 64, "KILL": 9, "kill": 9, "SIGKILL": 9, "SigTerm": 15, "HUP": 1}
	for in, want := range ok {
		if n, good := SigNum(in); !good || n != want {
			t.Errorf("SigNum(%q) = %d, %v; want %d", in, n, good, want)
		}
	}
	for _, in := range []string{"", "-1", "+9", "65", "SIG", "FOO", "f", "x", "9x", "n"} {
		if n, good := SigNum(in); good {
			t.Errorf("SigNum(%q) = %d, true; want false", in, n)
		}
	}
	for _, s := range Signals {
		if SigName(s.Num) != s.Name {
			t.Errorf("SigName(%d) = %q", s.Num, SigName(s.Num))
		}
	}
	if SigName(40) != "" {
		t.Error("SigName(40) not empty")
	}
}

func TestMatchName(t *testing.T) {
	cases := []struct {
		pat, name string
		want      bool
	}{
		{"notepad", "notepad.exe", true},
		{"notepad.exe", "notepad.exe", true},
		{"^notepad$", "notepad.exe", true},
		{"^notepad$", "NOTEPAD.EXE", false},
		{"pad", "notepad.exe", true},
		{"^pad", "notepad.exe", false},
		{"exe$", "notepad.exe", true},
		{"^svc$", "svchost.exe", false},
		{"^System$", "System", true},
	}
	for _, c := range cases {
		if got := MatchName(regexp.MustCompile(c.pat), c.name); got != c.want {
			t.Errorf("MatchName(%q, %q) = %v", c.pat, c.name, got)
		}
	}
}

func mustParse(t *testing.T, kill bool, args ...string) Config {
	t.Helper()
	c, err := Parse(kill, args)
	if err != nil {
		t.Fatalf("Parse(%v, %q): %v", kill, args, err)
	}
	return c
}

func TestParse(t *testing.T) {
	c := mustParse(t, false, "-lfix", "-d,", "-u", `DOM\alice,bob`, "-P1,2", "pat")
	if !c.ListName || !c.Full || !c.IgnoreCase || !c.Exact || c.Delim != "," ||
		len(c.Users) != 2 || len(c.Parents) != 2 || c.Pattern != "pat" {
		t.Errorf("parsed %+v", c)
	}
	c = mustParse(t, false, "--list-full", "--count", "--delimiter=;", "--parent", "7", "--newest", "--", "-x")
	if !c.ListFull || !c.Count || c.Delim != ";" || c.Parents[0] != 7 || !c.Newest || c.Pattern != "-x" {
		t.Errorf("parsed %+v", c)
	}
	if c := mustParse(t, true, "x"); c.Signal != 15 {
		t.Errorf("default signal %d", c.Signal)
	}
	for _, args := range [][]string{{"-9", "x"}, {"-KILL", "x"}, {"-SIGKILL", "x"}, {"--signal", "kill", "x"}, {"--signal=9", "x"}, {"x", "-9"}} {
		if c := mustParse(t, true, args...); c.Signal != 9 {
			t.Errorf("pkill %q: signal %d", args, c.Signal)
		}
	}
	if c := mustParse(t, true, "-HUP", "-e", "x"); c.Signal != 1 || !c.Echo {
		t.Errorf("-HUP -e: %+v", c)
	}
	if c := mustParse(t, false, "--help"); !c.Help {
		t.Error("--help")
	}
	if c := mustParse(t, true, "-V"); !c.Version {
		t.Error("-V")
	}
	if c := mustParse(t, false, "-u", "me"); c.HasPattern {
		t.Error("pattern without operand")
	}
}

func TestParseErrors(t *testing.T) {
	cases := []struct {
		kill bool
		args []string
		msg  string
	}{
		{false, nil, "no matching criteria specified"},
		{false, []string{"a", "b"}, "only one pattern can be provided"},
		{false, []string{"-z", "a"}, "invalid option -- 'z'"},
		{false, []string{"-e", "a"}, "invalid option -- 'e'"},
		{true, []string{"-l", "a"}, "invalid option -- 'l'"},
		{true, []string{"-d,", "a"}, "invalid option -- 'd'"},
		{true, []string{"--list-name", "a"}, "unrecognized option '--list-name'"},
		{false, []string{"--signal=9", "a"}, "unrecognized option '--signal=9'"},
		{false, []string{"--bogus"}, "unrecognized option '--bogus'"},
		{false, []string{"-d"}, "option requires an argument -- 'd'"},
		{false, []string{"--parent"}, "option '--parent' requires an argument"},
		{false, []string{"-P", "abc"}, "invalid argument 'abc' for '-P'"},
		{false, []string{"-u", ""}, "invalid argument '' for '-u'"},
		{false, []string{"--count=1", "a"}, "doesn't allow an argument"},
		{true, []string{"--signal=FOO", "a"}, `Unknown signal "FOO".`},
		{false, []string{"-n", "-o", "a"}, "mutually exclusive"},
		{false, []string{"a("}, "invalid pattern 'a('"},
	}
	for _, c := range cases {
		_, err := Parse(c.kill, c.args)
		var ue *UsageError
		if !errors.As(err, &ue) || !strings.Contains(err.Error(), c.msg) {
			t.Errorf("Parse(%v, %q) = %v; want %q", c.kill, c.args, err, c.msg)
		}
	}
}

var t0 = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func sample() []proc.Info {
	return []proc.Info{
		{PID: 0, Name: "[System Process]"},
		{PID: 4, Name: "System", User: "SYSTEM"},
		{PID: 100, PPID: 4, Name: "shell.exe", User: "alice", Start: t0},
		{PID: 200, PPID: 100, Name: "notepad.exe", User: "alice", Start: t0.Add(time.Hour)},
		{PID: 300, PPID: 100, Name: "Notepad.exe", User: "bob", Start: t0.Add(2 * time.Hour)},
		{PID: 400, PPID: 100, Name: "tool.exe", User: "alice", Start: t0.Add(3 * time.Hour)},
		{PID: 500, PPID: 400, Name: "notepad.exe", User: "alice", Start: t0.Add(4 * time.Hour)},
	}
}

func pids(list []proc.Info) []uint32 {
	var out []uint32
	for _, p := range list {
		out = append(out, p.PID)
	}
	return out
}

func selectPIDs(t *testing.T, kill bool, self uint32, args ...string) []uint32 {
	t.Helper()
	c := mustParse(t, kill, args...)
	c.selfPID = self
	c.commandLine = func(pid uint32) string {
		if pid == 400 {
			return `tool.exe --open notepad`
		}
		return ""
	}
	return pids(c.Select(sample()))
}

func TestSelect(t *testing.T) {
	cases := []struct {
		kill bool
		args []string
		want []uint32
	}{
		{false, []string{"notepad"}, []uint32{200, 500}},
		{false, []string{"-i", "notepad"}, []uint32{200, 300, 500}},
		{false, []string{"-x", "note"}, nil},
		{false, []string{"-x", "notepad"}, []uint32{200, 500}},
		{false, []string{"-x", "notepad.exe"}, []uint32{200, 500}},
		{false, []string{"-f", "open notepad"}, []uint32{400}},
		{false, []string{"-u", "bob"}, []uint32{300}},
		{false, []string{"-u", `HOST\Bob`, "-i", "note"}, []uint32{300}},
		{false, []string{"-P", "100"}, []uint32{200, 300, 400}},
		{false, []string{"-P", "100", "notepad"}, []uint32{200}},
		{false, []string{"-n", "-i", "notepad"}, []uint32{500}},
		{false, []string{"-n", "-i", "-u", "bob", "notepad"}, []uint32{300}},
		{false, []string{"-o", "notepad"}, []uint32{200}},
		{false, []string{"-v", "-u", "alice"}, []uint32{4, 300}},
		{false, []string{"."}, []uint32{4, 100, 200, 300, 500}}, // self (400) excluded
		{true, []string{"."}, []uint32{200, 300, 500}},          // pkill also skips ancestors 100, 4
	}
	for _, c := range cases {
		self := uint32(999)
		if c.args[0] == "." {
			self = 400
		}
		got := selectPIDs(t, c.kill, self, c.args...)
		if !equal(got, c.want) {
			t.Errorf("kill=%v %q: got %v, want %v", c.kill, c.args, got, c.want)
		}
	}
}

func equal(a, b []uint32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestAncestors(t *testing.T) {
	list := sample()
	got := Ancestors(list, 500)
	if len(got) != 3 || !got[400] || !got[100] || !got[4] {
		t.Errorf("Ancestors(500) = %v", got)
	}
	// A "parent" that started after its child is a reused PID: stop there.
	list = append(list, proc.Info{PID: 600, PPID: 300, Name: "x.exe", Start: t0.Add(time.Minute)})
	if got := Ancestors(list, 600); len(got) != 0 {
		t.Errorf("Ancestors across reused pid = %v", got)
	}
	// Cycles terminate.
	loop := []proc.Info{{PID: 1, PPID: 2}, {PID: 2, PPID: 1}}
	if got := Ancestors(loop, 1); len(got) != 2 {
		t.Errorf("cycle: %v", got)
	}
}

func TestMainOutput(t *testing.T) {
	var out, errb bytes.Buffer
	if code := Main("pgrep", "Usage: pgrep\n", []string{"--help"}, &out, &errb); code != 0 || out.String() != "Usage: pgrep\n" {
		t.Errorf("--help: %d %q", code, out.String())
	}
	out.Reset()
	if code := Main("pkill", "", []string{"--version"}, &out, &errb); code != 0 || out.String() != "pkill (wintools) 0.1\n" {
		t.Errorf("--version: %d %q", code, out.String())
	}
	out.Reset()
	if code := Main("pgrep", "", []string{"-z"}, &out, &errb); code != 2 ||
		errb.String() != "pgrep: invalid option -- 'z'\nTry 'pgrep --help' for more information.\n" {
		t.Errorf("-z: %d %q", code, errb.String())
	}
}

func TestCommandLineSelf(t *testing.T) {
	s, err := CommandLine(uint32(os.Getpid()))
	if err != nil {
		t.Skipf("command line unavailable: %v", err)
	}
	if !strings.Contains(strings.ToLower(s), "pmatch") || !strings.Contains(s, "-test.") {
		t.Errorf("own command line = %q", s)
	}
}

func TestSendNoProcess(t *testing.T) {
	for _, sig := range []int{0, 9, 15} {
		if err := Send(4000000000, sig); err == nil {
			t.Errorf("Send(nopid, %d) succeeded", sig)
		}
	}
	if err := Send(uint32(os.Getpid()), 0); err != nil {
		t.Errorf("Send(self, 0): %v", err)
	}
}
