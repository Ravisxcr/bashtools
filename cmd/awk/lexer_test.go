package main

import "testing"

func kinds(t *testing.T, src string) []tokKind {
	t.Helper()
	toks, err := lex(src)
	if err != nil {
		t.Fatalf("lex(%q): %v", src, err)
	}
	var ks []tokKind
	for _, tk := range toks {
		ks = append(ks, tk.kind)
	}
	return ks
}

func TestLexKinds(t *testing.T) {
	cases := []struct {
		src  string
		want []tokKind
	}{
		{"a / b / c", []tokKind{tName, tDiv, tName, tDiv, tName, tEOF}},
		{"/a/ { x }", []tokKind{tRegex, tLbrace, tName, tRbrace, tEOF}},
		{"x ~ /=/", []tokKind{tName, tMatch, tRegex, tEOF}},
		{"x /= 2", []tokKind{tName, tDivAssign, tNumber, tEOF}},
		{"(a) / 2", []tokKind{tLparen, tName, tRparen, tDiv, tNumber, tEOF}},
		{"f(x) g (y)", []tokKind{tFuncName, tLparen, tName, tRparen, tName, tLparen, tName, tRparen, tEOF}},
		{"length substr(", []tokKind{tBuiltin, tBuiltin, tLparen, tEOF}},
		{"BEGIN END function func getline in", []tokKind{tBegin, tEnd, tFunction, tFunction, tGetline, tIn, tEOF}},
		{"++ -- ** **= ^= >> >= <= == != !~ && || |", []tokKind{tIncr, tDecr, tPow, tPowAssign, tPowAssign, tAppend, tGE, tLE, tEQ, tNE, tNoMatch, tAnd, tOr, tPipe, tEOF}},
		{"a # comment\nb", []tokKind{tName, tNewline, tName, tEOF}},
		{"a \\\nb", []tokKind{tName, tName, tEOF}},
		{"a \\\r\nb\r\n", []tokKind{tName, tName, tNewline, tEOF}},
		{"$NF", []tokKind{tDollar, tName, tEOF}},
	}
	for _, tc := range cases {
		got := kinds(t, tc.src)
		if len(got) != len(tc.want) {
			t.Errorf("lex(%q) = %v, want %v", tc.src, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("lex(%q) = %v, want %v", tc.src, got, tc.want)
				break
			}
		}
	}
}

func TestLexValues(t *testing.T) {
	toks, err := lex(`"a\tb\"c\101\x42\.", /a\/b[/]c/ 1.5e3 0x1F .25`)
	if err != nil {
		t.Fatal(err)
	}
	if toks[0].text != "a\tb\"cAB\\." {
		t.Errorf("string = %q", toks[0].text)
	}
	if toks[2].kind != tRegex || toks[2].text != "a/b[/]c" {
		t.Errorf("regex = %v %q", toks[2].kind, toks[2].text)
	}
	for i, want := range []float64{1500, 31, 0.25} {
		if tk := toks[3+i]; tk.kind != tNumber || tk.num != want {
			t.Errorf("number %d = %v", i, tk.num)
		}
	}
}

func TestLexErrors(t *testing.T) {
	for _, src := range []string{`"abc`, "\"ab\nc\"", "/abc", "a & b", "a @ b"} {
		if _, err := lex(src); err == nil {
			t.Errorf("lex(%q): no error", src)
		}
	}
}
