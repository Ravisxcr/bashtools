package checksum

import (
	"bytes"
	"crypto/md5"
	"strings"
	"testing"
)

var md5Algo = Algo{Cmd: "md5sum", Tag: "MD5", Bits: 128, New: md5.New}

const abc = "900150983cd24fb0d6963f7d28e17f72"

func TestEscapeRoundTrip(t *testing.T) {
	for _, s := range []string{"plain", `a\b`, "new\nline", "cr\rx", `\\`, ""} {
		e := Escape(s)
		if strings.ContainsAny(e, "\n\r") {
			t.Errorf("Escape(%q) = %q still has newline", s, e)
		}
		got, ok := Unescape(e)
		if !ok || got != s {
			t.Errorf("Unescape(Escape(%q)) = %q, %v", s, got, ok)
		}
	}
	for _, bad := range []string{`a\`, `a\x`} {
		if _, ok := Unescape(bad); ok {
			t.Errorf("Unescape(%q) accepted", bad)
		}
	}
}

func TestFormatLine(t *testing.T) {
	cases := []struct {
		name              string
		binary, bsd, zero bool
		want              string
	}{
		{"f", false, false, false, abc + "  f\n"},
		{"f", true, false, false, abc + " *f\n"},
		{"f", false, true, false, "MD5 (f) = " + abc + "\n"},
		{`d\f`, false, false, false, `\` + abc + `  d\\f` + "\n"},
		{`d\f`, false, true, false, `\MD5 (d\\f) = ` + abc + "\n"},
		{"a\nb", false, false, true, abc + "  a\nb\x00"},
	}
	for _, c := range cases {
		if got := FormatLine("MD5", abc, c.name, c.binary, c.bsd, c.zero); got != c.want {
			t.Errorf("FormatLine(%q,%v,%v,%v) = %q, want %q", c.name, c.binary, c.bsd, c.zero, got, c.want)
		}
	}
}

func TestParseLine(t *testing.T) {
	cases := []struct {
		line, sum, name string
		ok              bool
	}{
		{abc + "  file", abc, "file", true},
		{abc + " *file name", abc, "file name", true},
		{strings.ToUpper(abc) + "  f", abc, "f", true},
		{"MD5 (a (b)) = " + abc, abc, "a (b)", true},
		{`\` + abc + `  d\\f\nx`, abc, "d\\f\nx", true},
		{`\MD5 (d\\f) = ` + abc, abc, `d\f`, true},
		{abc + "  ", "", "", false},
		{abc + "x file", "", "", false},
		{abc[:31] + "  file", "", "", false},
		{"zz" + abc[2:] + "  file", "", "", false},
		{"SHA1 (f) = " + abc, "", "", false},
		{"MD5 (f) = short", "", "", false},
		{`\` + abc + `  bad\q`, "", "", false},
		{"", "", "", false},
	}
	for _, c := range cases {
		sum, name, ok := ParseLine(c.line, "MD5", 32)
		if ok != c.ok || sum != c.sum || name != c.name {
			t.Errorf("ParseLine(%q) = %q, %q, %v", c.line, sum, name, ok)
		}
	}
}

func TestMainStdin(t *testing.T) {
	var out, errb bytes.Buffer
	code := Main(md5Algo, nil, strings.NewReader("abc"), &out, &errb)
	if code != 0 || out.String() != abc+"  -\n" {
		t.Errorf("Main: %d %q %q", code, out.String(), errb.String())
	}
	out.Reset()
	// the list itself consumes stdin, so "-" inside it hashes as empty
	code = Main(md5Algo, []string{"-c"}, strings.NewReader("d41d8cd98f00b204e9800998ecf8427e  -\n"), &out, &errb)
	if code != 0 {
		t.Errorf("Main -c: %d %q %q", code, out.String(), errb.String())
	}
}
