package main

import (
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("seq")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

func TestSequences(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"3"}, "1\n2\n3\n"},
		{[]string{"2", "5"}, "2\n3\n4\n5\n"},
		{[]string{"1", "2", "7"}, "1\n3\n5\n7\n"},
		{[]string{"10", "-3", "1"}, "10\n7\n4\n1\n"},
		{[]string{"5", "1"}, ""},
		{[]string{"0"}, ""},
		{[]string{"-2", "1"}, "-2\n-1\n0\n1\n"},
		{[]string{"-1", "-1", "-3"}, "-1\n-2\n-3\n"},
		{[]string{"1", "0.5", "3"}, "1.0\n1.5\n2.0\n2.5\n3.0\n"},
		{[]string{"0.1", "0.1", "0.3"}, "0.1\n0.2\n0.3\n"},
		{[]string{"0", "0.1", "1"}, "0.0\n0.1\n0.2\n0.3\n0.4\n0.5\n0.6\n0.7\n0.8\n0.9\n1.0\n"},
		{[]string{"1", "3.5"}, "1\n2\n3\n"},
		{[]string{"0", "0.1", "0.15"}, "0.0\n0.1\n"},
		{[]string{"1", "-0.1", "0.7"}, "1.0\n0.9\n0.8\n0.7\n"},
		{[]string{"-f", "%.0f", "0", "0.1", "0.2"}, "0\n0\n0\n"},
		{[]string{"1.5e1", "16"}, "15\n16\n"},
		{[]string{"1e2", "1e2"}, "100\n"},
		{[]string{"0x1p1", "3"}, "2\n3\n"},
		{[]string{"-.5", ".5", ".5"}, "-0.5\n0.0\n0.5\n"},
		{[]string{"9223372036854775806", "9223372036854775807"}, "9223372036854775806\n9223372036854775807\n"},
		{[]string{"--", "-1", "1"}, "-1\n0\n1\n"},
	} {
		r := bin.Run(t, testutil.Opts{}, tc.args...)
		if r.Code != 0 || r.Stdout != tc.want || r.Stderr != "" {
			t.Errorf("seq %q: code %d, stdout %q, stderr %q; want %q", tc.args, r.Code, r.Stdout, r.Stderr, tc.want)
		}
	}
}

func TestNoAccumulatedError(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "0", "0.01", "100")
	lines := strings.Split(strings.TrimSuffix(r.Stdout, "\n"), "\n")
	if len(lines) != 10001 || lines[10000] != "100.00" || lines[4321] != "43.21" {
		t.Errorf("got %d lines, last %q", len(lines), lines[len(lines)-1])
	}
}

func TestOptions(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-s,", "5"}, "1,2,3,4,5\n"},
		{[]string{"-s", ", ", "3"}, "1, 2, 3\n"},
		{[]string{"--separator=:", "3"}, "1:2:3\n"},
		{[]string{"--separator", "", "3"}, "123\n"},
		{[]string{"3", "-s", "+"}, "1+2+3\n"},
		{[]string{"-w", "8", "11"}, "08\n09\n10\n11\n"},
		{[]string{"--equal-width", "1", "2", "10"}, "01\n03\n05\n07\n09\n"},
		{[]string{"-w", "-1", "1"}, "-1\n00\n01\n"},
		{[]string{"-w", "1", "0.5", "10"}, strings.Join([]string{"01.0", "01.5", "02.0", "02.5", "03.0", "03.5", "04.0", "04.5", "05.0", "05.5", "06.0", "06.5", "07.0", "07.5", "08.0", "08.5", "09.0", "09.5", "10.0"}, "\n") + "\n"},
		{[]string{"-ws,", "9", "10"}, "09,10\n"},
		{[]string{"-f", "%05.2f", "1", "3"}, "01.00\n02.00\n03.00\n"},
		{[]string{"-f%g", "0", "0.1", "0.3"}, "0\n0.1\n0.2\n0.3\n"},
		{[]string{"--format=x%ey", "2"}, "x1.000000e+00y\nx2.000000e+00y\n"},
		{[]string{"--format", "%.1f%%", "2"}, "1.0%\n2.0%\n"},
		{[]string{"-f", "%3.0f", "-s", "|", "1", "3"}, "  1|  2|  3\n"},
	} {
		r := bin.Run(t, testutil.Opts{}, tc.args...)
		if r.Code != 0 || r.Stdout != tc.want || r.Stderr != "" {
			t.Errorf("seq %q: code %d, stdout %q, stderr %q; want %q", tc.args, r.Code, r.Stdout, r.Stderr, tc.want)
		}
	}
}

func TestErrors(t *testing.T) {
	for _, tc := range []struct {
		args []string
		msg  string
		try  bool
	}{
		{nil, "missing operand", true},
		{[]string{"1", "2", "3", "4"}, "extra operand '4'", true},
		{[]string{"x"}, "invalid floating point argument: 'x'", true},
		{[]string{"1_0"}, "invalid floating point argument: '1_0'", true},
		{[]string{"nan"}, "invalid 'not-a-number' argument: 'nan'", true},
		{[]string{"1", "0", "3"}, "invalid Zero increment value: '0'", true},
		{[]string{"1", "0.0", "3"}, "invalid Zero increment value: '0.0'", true},
		{[]string{"-w", "-f", "%g", "3"}, "format string may not be specified when printing equal width strings", true},
		{[]string{"-f", "abc", "3"}, "format 'abc' has no % directive", false},
		{[]string{"-f", "%d", "3"}, "format '%d' has unknown %d directive", false},
		{[]string{"-f", "%g%g", "3"}, "format '%g%g' has too many % directives", false},
		{[]string{"-f", "%", "3"}, "format '%' ends in %", false},
		{[]string{"-x", "3"}, "invalid option -- 'x'", true},
		{[]string{"-wq", "3"}, "invalid option -- 'q'", true},
		{[]string{"--bogus", "3"}, "unrecognized option '--bogus'", true},
		{[]string{"3", "-s"}, "option requires an argument -- 's'", true},
		{[]string{"3", "--format"}, "option '--format' requires an argument", true},
		{[]string{"-1", "-s,", "3"}, "invalid floating point argument: '-s,'", true},
	} {
		r := bin.Run(t, testutil.Opts{}, tc.args...)
		if r.Code != 1 || r.Stdout != "" || !strings.Contains(r.Stderr, "seq: "+tc.msg) ||
			strings.Contains(r.Stderr, "Try 'seq --help'") != tc.try {
			t.Errorf("seq %q: code %d, stdout %q, stderr %q", tc.args, r.Code, r.Stdout, r.Stderr)
		}
	}
}

func TestHelpVersion(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: seq") || !strings.Contains(r.Stdout, "%g") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "seq (wintools) 0.1\n" {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
}

func TestInfiniteStopsOnClosedPipe(t *testing.T) {
	cmd := exec.Command(bin.Path, "1", "inf")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 6)
	if _, err := io.ReadFull(out, buf); err != nil || string(buf) != "1\n2\n3\n" {
		t.Fatalf("read %q, %v", buf, err)
	}
	out.Close()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		cmd.Process.Kill()
		<-done
		t.Fatal("seq 1 inf did not exit after the pipe closed")
	}
}

func TestParseOperand(t *testing.T) {
	for _, tc := range []struct {
		in    string
		v     float64
		prec  int
		isInt bool
	}{
		{"1", 1, 0, true}, {"-3", -3, 0, true}, {"+4", 4, 0, true},
		{"1.50", 1.5, 2, false}, {".5", 0.5, 1, false}, {"5.", 5, 0, false},
		{"1e2", 100, 0, false}, {"1.5e1", 15, 0, false}, {"1.25e1", 12.5, 1, false},
		{"1e-2", 0.01, 2, false}, {"1.5e-3", 0.0015, 4, false},
		{"0x1p4", 16, -1, false}, {"inf", math.Inf(1), -1, false}, {"-Infinity", math.Inf(-1), -1, false},
		{" 7", 7, 0, true},
	} {
		n, err := parseOperand(tc.in)
		if err != nil || n.v != tc.v || n.prec != tc.prec || n.isInt != tc.isInt {
			t.Errorf("parseOperand(%q) = %+v, %v", tc.in, n, err)
		}
	}
	for _, in := range []string{"", "x", "1x", "1_0", "--1", "nan", "1..2", "0x10"} {
		if n, err := parseOperand(in); err == nil {
			t.Errorf("parseOperand(%q) = %+v, want error", in, n)
		}
	}
}

func TestFormat(t *testing.T) {
	// Expected values are what C printf produces.
	for _, tc := range []struct {
		format string
		v      float64
		want   string
	}{
		{"%g", 0.1 + 0.2, "0.3"},
		{"%g", 100000, "100000"},
		{"%g", 1000000, "1e+06"},
		{"%g", 0.0001, "0.0001"},
		{"%g", 0.00001, "1e-05"},
		{"%g", 0, "0"},
		{"%g", -2.5, "-2.5"},
		{"%.3g", 1234567, "1.23e+06"},
		{"%.0g", 25, "2e+01"}, {"%.0g", 35, "4e+01"},
		{"%#g", 1, "1.00000"},
		{"%#.0g", 1, "1."},
		{"%G", 1e-10, "1E-10"},
		{"%G", math.Inf(1), "INF"},
		{"%g", math.Inf(-1), "-inf"},
		{"%f", 1, "1.000000"},
		{"%.2f", 2.345, "2.35"},
		{"%.0f", 2.5, "2"},
		{"%#.0f", 3, "3."},
		{"%F", math.Inf(1), "INF"},
		{"%e", 12345, "1.234500e+04"},
		{"%.1E", 0.000123, "1.2E-04"},
		{"%#.0e", 1, "1.e+00"},
		{"%a", 1, "0x1p+0"},
		{"%.3a", 2, "0x1.000p+1"},
		{"%A", 0.5, "0X1P-1"},
		{"%08.3f", -3.14159, "-003.142"},
		{"%-8.2f|", 1, "1.00    |"},
		{"%8.2f", 1, "    1.00"},
		{"%+.1f", 1, "+1.0"},
		{"% .1f", 1, " 1.0"},
		{"%+.1f", -1, "-1.0"},
		{"%08g", math.Inf(1), "     inf"},
		{"%010a", 1, "0x00001p+0"},
		{"%'.0f", 1234567, "1234567"},
		{"%Lg", 1.5, "1.5"},
		{"[%g]", 1, "[1]"},
		{"%%%g%%", 1, "%1%"},
		{"%.0f", math.Copysign(0, -1), "-0"},
	} {
		s, err := parseFormat(tc.format)
		if err != nil {
			t.Errorf("parseFormat(%q): %v", tc.format, err)
			continue
		}
		if got := s.format(tc.v); got != tc.want {
			t.Errorf("format(%q, %v) = %q, want %q", tc.format, tc.v, got, tc.want)
		}
	}
	for _, bad := range []string{"", "x", "%d", "%s", "%g %f", "%5", "%.2"} {
		if _, err := parseFormat(bad); err == nil {
			t.Errorf("parseFormat(%q) succeeded", bad)
		}
	}
}

func TestDefaultFormat(t *testing.T) {
	op := func(s string) operand {
		n, err := parseOperand(s)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if f := defaultFormat(op("1"), op("0.25"), op("2"), false); f.format(1.5) != "1.50" {
		t.Errorf("prec 2: %q", f.format(1.5))
	}
	if f := defaultFormat(op("1"), op("1"), op("0x1p3"), false); f.verb != 'g' {
		t.Errorf("hex last should give %%g, got %c", f.verb)
	}
	if f := defaultFormat(op("-1"), op("0.5"), op("10"), true); f.format(2) != "02.0" || f.format(-1) != "-1.0" {
		t.Errorf("-w: %q %q", f.format(2), f.format(-1))
	}
}

func TestTrimZeros(t *testing.T) {
	for in, want := range map[string]string{"1.500": "1.5", "2.000": "2", "100": "100", "0.0": "0"} {
		if got := trimZeros(in); got != want {
			t.Errorf("trimZeros(%q) = %q", in, got)
		}
	}
}

func TestIsBrokenPipe(t *testing.T) {
	if !isBrokenPipe(&os.PathError{Err: syscall.Errno(232)}) || !isBrokenPipe(syscall.Errno(109)) {
		t.Error("broken pipe not recognized")
	}
	if isBrokenPipe(errors.New("x")) || isBrokenPipe(syscall.Errno(5)) {
		t.Error("false positive")
	}
}

func TestIsNegNumber(t *testing.T) {
	for in, want := range map[string]bool{"-1": true, "-.5": true, "-x": false, "-": false, "1": false, "--1": false, "-inf": false} {
		if isNegNumber(in) != want {
			t.Errorf("isNegNumber(%q) != %v", in, want)
		}
	}
}
