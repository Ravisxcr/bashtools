package main

import (
	"math"
	"strings"
	"testing"
)

func TestParseOK(t *testing.T) {
	for _, src := range []string{
		"",
		"\n\n",
		"BEGIN{}END{}",
		"{ print > \"f\" }",
		"{ print $1, $2 > $3 }",
		"{ print \"a\" | \"cmd\" ; close(\"cmd\") }",
		"{ print (1,2) > \"x\" }",
		"{ printf(\"%s\", 1) >> \"x\" }",
		"{ \"cmd\" | getline; \"cmd\" | getline x; getline; getline x; getline < \"f\"; getline x < \"f\" }",
		"{ while ((getline line < file) > 0) n++ }",
		"{ if ((i, j) in a) delete a[i, j]; delete a }",
		"function f(a, b,\n c) { return }\n",
		"function f(a) {\n return a\n}",
		"BEGIN { for (k in a) ; for (;;) break; do x++; while (x < 3) }",
		"BEGIN { if (x) y; else z }",
		"BEGIN { if (x) { y } else { z } }",
		"BEGIN { x = y ? 1 : 2; a = b = c }",
		"BEGIN { x = !a; y = -b; z = a ^ -b; w = a++ + ++b }",
		"NR==1, NR==2",
		"/a/,/b/ { print }",
		"BEGIN { getline line < \"a\" \"b\" }",
		"BEGIN { $i++; $++i; $NF--; $(1)=2 }",
		"BEGIN { x = length; y = length() ; z = length $0 }",
		"BEGIN { a[1]; n = split(s, a, /,/); sub(/x/, \"y\"); gsub(\"x\", \"y\", a[1]) }",
		"BEGIN { print 1,\n 2 }",
		"BEGIN { print a > \"f\" \".txt\" }",
		"BEGIN { exit } END { exit 1 }",
		"BEGIN { nextfile_like = 1 }",
		"function f(x) { next } { f(1) }",
		"BEGIN { delete(a) }",
	} {
		if _, err := parseProgram(src); err != nil {
			t.Errorf("parse(%q): %v", src, err)
		}
	}
}

func TestParseErrors(t *testing.T) {
	cases := []struct{ src, msg string }{
		{"BEGIN { x = }", "unexpected }"},
		{"BEGIN { print 1", "missing }"},
		{"{ x = (1, 2) + 3 }", "illegal grouping"},
		{"BEGIN", "need an action"},
		{"BEGIN { f() }", "undefined function f"},
		{"function f(a) {} BEGIN { f(1, 2) }", "called with 2 args"},
		{"function f(a, a) {}", "duplicate parameter"},
		{"function f(f) {}", "cannot use function name"},
		{"function f() {} function f() {}", "redefined"},
		{"function NR() {}", "special variable"},
		{"function f() {} BEGIN { f = 1 }", "used as a variable"},
		{"BEGIN { f = 1 } function f() {}", "used as a variable"},
		{"BEGIN { continue }", "outside a loop"},
		{"END { next }", "BEGIN or END"},
		{"BEGIN { return }", "return not in function"},
		{"BEGIN { printf }", "no format"},
		{"BEGIN { split(s, a[1]) }", "array name"},
		{"BEGIN { sub(/a/, \"b\", \"c\") }", "third argument"},
		{"BEGIN { substr(\"a\") }", "wrong number of arguments"},
		{"BEGIN { substr \"a\" }", "expected ("},
		{"BEGIN { x = /a(/ }", "invalid regular expression"},
		{"BEGIN { 3++ }", "unexpected"},
		{"BEGIN { ++3 }", "non-variable"},
		{"{ print } }", "unexpected }"},
	}
	for _, tc := range cases {
		_, err := parseProgram(tc.src)
		if err == nil {
			t.Errorf("parse(%q): no error", tc.src)
			continue
		}
		if !strings.Contains(err.Error(), tc.msg) || !strings.HasPrefix(err.Error(), "syntax error at source line") {
			t.Errorf("parse(%q) = %q, want it to contain %q", tc.src, err, tc.msg)
		}
	}
}

func TestParseLineNumbers(t *testing.T) {
	_, err := parseProgram("BEGIN {\n  x = 1\n\n  y = * 2\n}")
	se, ok := err.(*syntaxError)
	if !ok || se.line != 4 || !strings.Contains(se.context, ">>> * <<<") {
		t.Errorf("err = %#v", err)
	}
}

func TestParseStructure(t *testing.T) {
	p, err := parseProgram("BEGIN { a = 1 } /x/ { print } NR==1, NR==2\nEND { } function f(p, q) { return p + g }")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.begins) != 1 || len(p.ends) != 1 || len(p.items) != 2 {
		t.Fatalf("begins %d, items %d, ends %d", len(p.begins), len(p.items), len(p.ends))
	}
	if p.items[1].pattern2 == nil || p.items[1].action != nil {
		t.Errorf("range item not parsed as range without action")
	}
	f := p.funcs["f"]
	if f == nil || len(f.params) != 2 {
		t.Fatalf("function f = %+v", f)
	}
	ret := f.body.list[0].(*ReturnStmt).e.(*BinaryExpr)
	if l := ret.l.(*VarRef); l.scope != scopeLocal || l.idx != 0 {
		t.Errorf("p resolved as %+v", l)
	}
	if r := ret.r.(*VarRef); r.scope != scopeGlobal || r.idx < nSpecial {
		t.Errorf("g resolved as %+v", r)
	}
}

func TestParsePrecedence(t *testing.T) {
	// Render the tree with explicit parentheses.
	var show func(e Expr) string
	show = func(e Expr) string {
		switch e := e.(type) {
		case *NumLit:
			return numToStr(e.val, "%.6g")
		case *StrLit:
			return `"` + e.val + `"`
		case *VarRef:
			return e.name
		case *FieldExpr:
			return "$" + show(e.index)
		case *GroupExpr:
			return show(e.e)
		case *BinaryExpr:
			return "(" + show(e.l) + " " + tokNames[e.op] + " " + show(e.r) + ")"
		case *UnaryExpr:
			return "(" + tokNames[e.op] + show(e.e) + ")"
		case *ConcatExpr:
			return "(" + show(e.l) + " . " + show(e.r) + ")"
		case *AssignExpr:
			return "(" + show(e.lhs) + " " + tokNames[e.op] + " " + show(e.rhs) + ")"
		case *CondExpr:
			return "(" + show(e.cond) + " ? " + show(e.yes) + " : " + show(e.no) + ")"
		case *MatchExpr:
			return "(" + show(e.l) + " ~ " + show(e.re) + ")"
		case *InExpr:
			return "(" + show(e.index[0]) + " in " + e.arr.name + ")"
		case *IncDecExpr:
			if e.pre {
				return "(++" + show(e.lv) + ")"
			}
			return "(" + show(e.lv) + "++)"
		case *RegexLit:
			return "/" + e.src + "/"
		}
		return "?"
	}
	cases := []struct{ src, want string }{
		{"1 + 2 * 3", "(1 + (2 * 3))"},
		{"2 ^ 3 ^ 2", "(2 ^ (3 ^ 2))"},
		{"-2 ^ 2", "(-(2 ^ 2))"},
		{"2 ^ -1", "(2 ^ (-1))"},
		{"a b c", "((a . b) . c)"},
		{"a 1 + 2", "(a . (1 + 2))"},
		{"a < b c", "(a < (b . c))"},
		{"a ~ b && c", "((a ~ b) && c)"},
		{"!a && b || c", "(((!a) && b) || c)"},
		{"x = y = 3", "(x = (y = 3))"},
		{"a ? b : c ? d : e", "(a ? b : (c ? d : e))"},
		{"$i++", "($i++)"},
		{"$NF - 1", "($NF - 1)"},
		{"k in a && 1", "((k in a) && 1)"},
		{"x += 2 * 3", "(x += (2 * 3))"},
		{"a == b == c", "?"},
		{"-x * y", "((-x) * y)"},
		{"x \" \" -1", "(x . (\" \" - 1))"},
		{"a - -b", "(a - (-b))"},
		{"!x ~ y", "((!x) ~ y)"},
	}
	for _, tc := range cases {
		p, err := parseProgram("BEGIN { " + tc.src + " }")
		if tc.want == "?" {
			if err == nil {
				t.Errorf("%q: expected syntax error (non-associative)", tc.src)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q: %v", tc.src, err)
			continue
		}
		got := show(p.begins[0].list[0].(*ExprStmt).e)
		if got != tc.want {
			t.Errorf("%q parsed as %s, want %s", tc.src, got, tc.want)
		}
	}
}

func TestTranslateERE(t *testing.T) {
	cases := []struct {
		re      string
		match   []string
		nomatch []string
	}{
		{`a.c`, []string{"abc", "a\nc"}, []string{"ac"}},
		{`^[[:alpha:]]+$`, []string{"abc"}, []string{"ab1"}},
		{`[[:digit:][:space:]]`, []string{"1", " "}, []string{"a"}},
		{`[]a]`, []string{"]", "a"}, []string{"b"}},
		{`[^]a]`, []string{"b"}, []string{"]", "a"}},
		{`[a\]]`, []string{"]"}, []string{"b"}},
		{`a\.b`, []string{"a.b"}, []string{"axb"}},
		{`\/`, []string{"/"}, nil},
		{`\t`, []string{"\t"}, []string{"t"}},
		{`[\t]`, []string{"\t"}, []string{"t"}},
		{`\101`, []string{"A"}, nil},
		{`\x41`, []string{"A"}, nil},
		{`\yfoo\y`, []string{"a foo b"}, []string{"afoob"}},
		{`\<foo\>`, []string{"foo"}, []string{"food"}},
		{`*a`, []string{"*a"}, []string{"a"}},
		{`a|*b`, []string{"*b", "a"}, []string{"b"}},
		{`a{2}`, []string{"aa"}, []string{"a"}},
		{`a{2,}`, []string{"aaa"}, []string{"a"}},
		{`a{`, []string{"a{"}, []string{"a"}},
		{`{x}`, []string{"{x}"}, nil},
		{`a**`, []string{"aaa", ""}, nil},
		{`(ab)+c`, []string{"ababc"}, []string{"c"}},
		{`[a-c]+`, []string{"b"}, []string{"d"}},
		{`\$`, []string{"$"}, []string{"a"}},
		{`a$`, []string{"ba"}, []string{"ab"}},
		{`\b`, []string{"\b"}, []string{"a b"}},
	}
	for _, tc := range cases {
		re, err := compileRegex(tc.re)
		if err != nil {
			t.Errorf("compile %q: %v", tc.re, err)
			continue
		}
		for _, s := range tc.match {
			if !re.MatchString(s) {
				t.Errorf("/%s/ (%s) should match %q", tc.re, re, s)
			}
		}
		for _, s := range tc.nomatch {
			if re.MatchString(s) {
				t.Errorf("/%s/ (%s) should not match %q", tc.re, re, s)
			}
		}
	}
	for _, bad := range []string{`a(`, `(a`, `a{2,1}`} {
		if _, err := compileRegex(bad); err == nil {
			t.Errorf("compile %q: no error", bad)
		}
	}
}

func TestLooksNumeric(t *testing.T) {
	yes := map[string]float64{"1": 1, " 12 ": 12, "-3.5": -3.5, "+2": 2, "1e3": 1000, ".5": 0.5, "5.": 5, "\t7\n": 7, "1E-2": 0.01}
	for s, want := range yes {
		if n, ok := looksNumeric(s); !ok || n != want {
			t.Errorf("looksNumeric(%q) = %v, %v", s, n, ok)
		}
	}
	for _, s := range []string{"", " ", "abc", "1a", "0x10", ".", "-", "1e", "1 2", "e5"} {
		if _, ok := looksNumeric(s); ok {
			t.Errorf("looksNumeric(%q) = true", s)
		}
	}
	if n := strToNum("12abc"); n != 12 {
		t.Errorf("strToNum = %v", n)
	}
	if n := strToNum("+inf"); !math.IsInf(n, 1) {
		t.Errorf("strToNum(+inf) = %v", n)
	}
}

func TestNumToStr(t *testing.T) {
	cases := []struct {
		n    float64
		f    string
		want string
	}{
		{1, "%.6g", "1"}, {-0.0, "%.6g", "0"}, {1.5, "%.6g", "1.5"}, {1.0 / 3, "%.6g", "0.333333"},
		{1e6, "%.6g", "1000000"}, {1e20, "%.6g", "100000000000000000000"}, {1e100, "%.6g", "1e+100"},
		{0.000001, "%.6g", "1e-06"}, {3.14159, "%.2f", "3.14"}, {math.Inf(1), "%.6g", "inf"},
		{math.NaN(), "%.6g", "nan"}, {123456.7, "%.6g", "123457"}, {1234567.5, "%.6g", "1.23457e+06"},
	}
	for _, tc := range cases {
		if got := numToStr(tc.n, tc.f); got != tc.want {
			t.Errorf("numToStr(%v, %q) = %q, want %q", tc.n, tc.f, got, tc.want)
		}
	}
}

func TestSubstrUnit(t *testing.T) {
	inf := math.Inf(1)
	cases := []struct {
		s    string
		m, n float64
		want string
	}{
		{"hello", 1, inf, "hello"}, {"hello", 2, 3, "ell"}, {"hello", 0, 2, "h"}, {"hello", -1, 3, "h"},
		{"hello", 5, 10, "o"}, {"hello", 6, 1, ""}, {"hello", 2, 0, ""}, {"hello", 2, -1, ""},
		{"héllo", 2, 2, "él"}, {"", 1, 1, ""}, {"abc", math.NaN(), 1, ""},
	}
	for _, tc := range cases {
		if got := substr(tc.s, tc.m, tc.n); got != tc.want {
			t.Errorf("substr(%q, %v, %v) = %q, want %q", tc.s, tc.m, tc.n, got, tc.want)
		}
	}
}

func TestFormatPrintfUnit(t *testing.T) {
	cases := []struct {
		f    string
		args []value
		want string
	}{
		{"%d|%5.1f|%s", []value{num(3), num(2.25), str("x")}, "3|  2.2|x"},
		{"%-3s|", []value{str("é")}, "é  |"},
		{"%c", []value{strnum("65")}, "6"},
		{"%c", []value{num(65)}, "A"},
		{"%5%|", nil, "    %|"},
		{"%", nil, "%"},
		{"abc", []value{num(1)}, "abc"},
		{"%.0e", []value{num(12345)}, "1e+04"},
		{"%G", []value{num(0.00001234)}, "1.234E-05"},
		{"%i", []value{str("42abc")}, "42"},
		{"%x", []value{num(-1)}, "ffffffffffffffff"},
	}
	for _, tc := range cases {
		if got := formatPrintf(tc.f, tc.args, "%.6g"); got != tc.want {
			t.Errorf("formatPrintf(%q) = %q, want %q", tc.f, got, tc.want)
		}
	}
}

func TestSplitter(t *testing.T) {
	cases := []struct {
		fs, s string
		para  bool
		want  []string
	}{
		{" ", "  a\tb \n c ", false, []string{"a", "b", "c"}},
		{",", "a,,b,", false, []string{"a", "", "b", ""}},
		{"ab", "1ab2ab3", false, []string{"1", "2", "3"}},
		{"[0-9]", "a1b2", false, []string{"a", "b", ""}},
		{"", "héj", false, []string{"h", "é", "j"}},
		{":", "a:b\nc", true, []string{"a", "b", "c"}},
		{"\\", `a\b`, false, []string{"a", "b"}},
		{",", "", false, nil},
	}
	for _, tc := range cases {
		var got []string
		newSplitter(tc.fs, tc.para).split(tc.s, func(f string) { got = append(got, f) })
		if strings.Join(got, "|") != strings.Join(tc.want, "|") || len(got) != len(tc.want) {
			t.Errorf("split(%q, FS=%q, para=%v) = %q, want %q", tc.s, tc.fs, tc.para, got, tc.want)
		}
	}
}

func TestRecordReader(t *testing.T) {
	in := &interp{}
	read := func(rs, data string) []string {
		in.setRS(rs)
		rr := newRecordReader(strings.NewReader(data))
		var out []string
		for {
			rec, ok := rr.read(in)
			if !ok {
				return out
			}
			out = append(out, rec)
		}
	}
	cases := []struct {
		rs, data string
		want     []string
	}{
		{"\n", "a\r\nb\nc", []string{"a", "b", "c"}},
		{"\n", "", nil},
		{"\n", "\n\n", []string{"", ""}},
		{";", "a;b;", []string{"a", "b"}},
		{"", "\n\na\nb\n\n\nc\n", []string{"a\nb", "c"}},
		{"", "\r\n\r\na\r\nb\r\n\r\nc", []string{"a\nb", "c"}},
		{"x+", "1xx2x3", []string{"1", "2", "3"}},
		{"\n\n+", "a\n\n\nb", []string{"a", "b"}},
	}
	for _, tc := range cases {
		got := read(tc.rs, tc.data)
		if strings.Join(got, "|") != strings.Join(tc.want, "|") || len(got) != len(tc.want) {
			t.Errorf("RS=%q on %q = %q, want %q", tc.rs, tc.data, got, tc.want)
		}
	}
	// a long input crosses buffer boundaries
	var b strings.Builder
	for i := 0; i < 50000; i++ {
		b.WriteString("line----------\n")
	}
	if got := read("\n", b.String()); len(got) != 50000 || got[49999] != "line----------" {
		t.Errorf("long input: %d records", len(got))
	}
	if got := read("-+\n", b.String()); len(got) != 50000 || got[0] != "line" {
		t.Errorf("long input regex RS: %d records", len(got))
	}
}
