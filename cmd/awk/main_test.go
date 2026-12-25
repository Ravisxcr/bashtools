package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("awk")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

// e2e is one end-to-end case: the binary runs in a fresh temp dir that
// contains files, with stdin as standard input.
type e2e struct {
	name  string
	args  []string
	stdin string
	files map[string]string
	want  string
	code  int
}

func runCases(t *testing.T, cases []e2e) {
	t.Helper()
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			for name, content := range tc.files {
				testutil.WriteFile(t, dir, name, content)
			}
			r := bin.Run(t, testutil.Opts{Dir: dir, Stdin: tc.stdin}, tc.args...)
			if r.Stdout != tc.want || r.Code != tc.code {
				t.Errorf("awk %q\n got: %q (code %d, stderr %q)\nwant: %q (code %d)",
					tc.args, r.Stdout, r.Code, r.Stderr, tc.want, tc.code)
			}
		})
	}
}

func prog(p string, rest ...string) []string { return append([]string{p}, rest...) }

const people = "alice 30 paris\nbob 25 london\ncarol 35 paris\ndave 40 rome\n"

func TestOneLiners(t *testing.T) {
	runCases(t, []e2e{
		{name: "print all", args: prog("{ print }"), stdin: "a\nb\n", want: "a\nb\n"},
		{name: "pattern only", args: prog("/o/"), stdin: people, want: "bob 25 london\ncarol 35 paris\ndave 40 rome\n"},
		{name: "sum column", args: prog("{ s += $2 } END { print s }"), stdin: people, want: "130\n"},
		{name: "average", args: prog("{ s += $2 } END { print s / NR }"), stdin: people, want: "32.5\n"},
		{name: "count lines words chars", args: prog("{ w += NF; c += length + 1 } END { print NR, w, c }"), stdin: "one two\nthree\n", want: "2 3 14\n"},
		{name: "print last field", args: prog("{ print $NF }"), stdin: people, want: "paris\nlondon\nparis\nrome\n"},
		{name: "second to last", args: prog("{ print $(NF-1) }"), stdin: "a b c\n", want: "b\n"},
		{name: "reverse fields", args: prog(`{ for (i = NF; i > 0; i--) printf "%s%s", $i, (i > 1 ? OFS : ORS) }`), stdin: "1 2 3\n", want: "3 2 1\n"},
		{name: "reverse lines", args: prog("{ a[NR] = $0 } END { for (i = NR; i > 0; i--) print a[i] }"), stdin: "1\n2\n3\n", want: "3\n2\n1\n"},
		{name: "dedupe", args: prog("!seen[$0]++"), stdin: "a\nb\na\nc\nb\n", want: "a\nb\nc\n"},
		{name: "count occurrences", args: prog("{ n[$3]++ } END { for (c in n) print c, n[c] }"), stdin: people, want: "london 1\nparis 2\nrome 1\n"},
		{name: "default FS ignores colons", args: prog("{ print $1, $3 }", "-"), stdin: "root:x:0:0\n", want: "root:x:0:0 \n"},
		{name: "-F colon", args: []string{"-F:", "{ print $1, $3 }"}, stdin: "root:x:0:0\n", want: "root 0\n"},
		{name: "-F separate arg", args: []string{"-F", ":", "{ print $2 }"}, stdin: "a:b\n", want: "b\n"},
		{name: "-F regex", args: []string{"-F", "[,;]+", "{ print $3 }"}, stdin: "a,b;;c\n", want: "c\n"},
		{name: "-F tab escape", args: []string{"-F", `\t`, "{ print $2 }"}, stdin: "a b\tc d\n", want: "c d\n"},
		{name: "-Ft is tab", args: []string{"-Ft", "{ print $2 }"}, stdin: "a b\tc d\n", want: "c d\n"},
		{name: "-v var", args: []string{"-v", "n=3", "BEGIN { print n * 2 }"}, want: "6\n"},
		{name: "-v attached", args: []string{"-vn=3", "-v", "m=4", "BEGIN { print n + m }"}, want: "7\n"},
		{name: "-v escapes", args: []string{"-v", `s=a\tb`, "BEGIN { print s }"}, want: "a\tb\n"},
		{name: "-v strnum", args: []string{"-v", "x=10", "BEGIN { print (x < 9) }"}, want: "0\n"},
		{name: "line numbers", args: prog(`{ printf "%3d: %s\n", NR, $0 }`), stdin: "a\nb\n", want: "  1: a\n  2: b\n"},
		{name: "longest line", args: prog("length > max { max = length; l = $0 } END { print max, l }"), stdin: "ab\nabcd\nabc\n", want: "4 abcd\n"},
		{name: "skip blank lines", args: prog("NF"), stdin: "a\n\n  \nb\n", want: "a\nb\n"},
		{name: "even lines", args: prog("NR % 2 == 0"), stdin: "1\n2\n3\n4\n", want: "2\n4\n"},
		{name: "range NR", args: prog("NR==2, NR==3"), stdin: "1\n2\n3\n4\n", want: "2\n3\n"},
		{name: "range regex", args: prog("/start/,/end/"), stdin: "a\nstart\nb\nend\nc\nstart\nd\n", want: "start\nb\nend\nstart\nd\n"},
		{name: "range same line", args: prog("/x/,/x/ { print NR }"), stdin: "x\ny\nx\n", want: "1\n3\n"},
		{name: "swap fields", args: prog("{ t = $1; $1 = $2; $2 = t; print }"), stdin: "a b c\n", want: "b a c\n"},
		{name: "join lines", args: prog(`{ s = s (NR > 1 ? "," : "") $0 } END { print s }`), stdin: "a\nb\nc\n", want: "a,b,c\n"},
		{name: "max column", args: prog("NR == 1 || $2 > m { m = $2; who = $1 } END { print who, m }"), stdin: people, want: "dave 40\n"},
		{name: "grep -c like", args: prog("/paris/ { n++ } END { print n + 0 }"), stdin: people, want: "2\n"},
		{name: "print if field matches", args: prog("$3 ~ /^l/ { print $1 }"), stdin: people, want: "bob\n"},
		{name: "not match", args: prog("$3 !~ /paris/ { print $1 }"), stdin: people, want: "bob\ndave\n"},
		{name: "head -2", args: prog("NR > 2 { exit } { print }"), stdin: "1\n2\n3\n", want: "1\n2\n"},
		{name: "tail via array", args: prog("{ l[NR % 2] = $0 } END { print l[(NR + 1) % 2]; print l[NR % 2] }"), stdin: "1\n2\n3\n", want: "2\n3\n"},
		{name: "upper case", args: prog("{ print toupper($0) }"), stdin: "Hello\n", want: "HELLO\n"},
		{name: "rebuild with OFS", args: []string{"-v", "OFS=-", "{ $1 = $1; print }"}, stdin: "a  b   c\n", want: "a-b-c\n"},
		{name: "csv to tsv", args: []string{"BEGIN { FS = \",\"; OFS = \"\\t\" } { $1 = $1 } 1"}, stdin: "a,b,c\n", want: "a\tb\tc\n"},
		{name: "word frequency", args: prog(`{ for (i = 1; i <= NF; i++) f[tolower($i)]++ } END { for (w in f) print w, f[w] }`), stdin: "The cat the\nCAT dog\n", want: "cat 2\ndog 1\nthe 2\n"},
	})
}

func TestBeginEndAndPatterns(t *testing.T) {
	runCases(t, []e2e{
		{name: "BEGIN only does not read input", args: prog(`BEGIN { print "hi" }`), stdin: "x\n", want: "hi\n"},
		{name: "END reads input", args: prog("END { print NR }"), stdin: "a\nb\n", want: "2\n"},
		{name: "multiple BEGIN END", args: prog(`BEGIN { printf "a" } END { print "d" } BEGIN { printf "b" } END { printf "c" }`), stdin: "", want: "abd\nc"},
		{name: "END keeps last record", args: prog("END { print $0, NF }"), stdin: "x\nlast one\n", want: "last one 2\n"},
		{name: "action only", args: prog("{ print NR }"), stdin: "a\nb\n", want: "1\n2\n"},
		{name: "pattern newline action is two rules", args: prog("/a/\n{ print \"x\" }"), stdin: "a\nb\n", want: "a\nx\nx\n"},
		{name: "semicolon separated rules", args: prog("NR==1; NR==2 { print \"two\" }"), stdin: "1\n2\n", want: "1\ntwo\n"},
		{name: "regex and regex", args: prog("/a/ && /b/"), stdin: "ab\na\nb\nba\n", want: "ab\nba\n"},
		{name: "negated regex", args: prog("!/a/"), stdin: "ab\nb\n", want: "b\n"},
		{name: "expression pattern", args: prog("$1 > 2"), stdin: "1\n3\n10\n", want: "3\n10\n"},
		{name: "exit in BEGIN runs END", args: prog(`BEGIN { exit 3 } END { print "end" }`), want: "end\n", code: 3},
		{name: "exit in main runs END", args: prog(`{ exit 4 } END { print NR }`), stdin: "a\nb\n", want: "1\n", code: 4},
		{name: "exit in END keeps status", args: prog(`{ exit 5 } END { exit }`), stdin: "a\n", code: 5},
		{name: "exit in END stops", args: prog(`END { print 1; exit 2; print 3 }`), want: "1\n", code: 2},
		{name: "exit status masked", args: prog(`BEGIN { exit -1 }`), code: 255},
		{name: "next", args: prog(`/skip/ { next } { print }`), stdin: "a\nskip\nb\n", want: "a\nb\n"},
		{name: "nextfile", args: prog(`FNR == 2 { nextfile } { print FILENAME, $0 }`, "a.txt", "b.txt"), files: map[string]string{"a.txt": "a1\na2\na3\n", "b.txt": "b1\nb2\n"}, want: "a.txt a1\nb.txt b1\n"},
	})
}

func TestStatements(t *testing.T) {
	runCases(t, []e2e{
		{name: "if else", args: prog(`BEGIN { if (1) print "y"; else print "n"; if (0) print "y"; else print "n" }`), want: "y\nn\n"},
		{name: "if else newlines", args: prog("BEGIN {\n if (0)\n  print \"a\"\n else if (1)\n  print \"b\"\n else\n  print \"c\"\n}"), want: "b\n"},
		{name: "while", args: prog(`BEGIN { i = 0; while (i < 3) { printf "%d", i; i++ } print "" }`), want: "012\n"},
		{name: "do while", args: prog(`BEGIN { i = 5; do { printf "%d", i } while (i++ < 3); print "" }`), want: "5\n"},
		{name: "for", args: prog(`BEGIN { for (i = 1; i <= 3; i++) printf "%d ", i; print "" }`), want: "1 2 3 \n"},
		{name: "for empty parts", args: prog(`BEGIN { for (;;) if (++n == 4) break; print n }`), want: "4\n"},
		{name: "for in", args: prog(`BEGIN { a["x"] = 1; a["y"] = 2; for (k in a) s = s k a[k]; print s }`), want: "x1y2\n"},
		{name: "for in numeric order", args: prog(`BEGIN { for (i = 12; i >= 1; i--) a[i]; for (k in a) printf "%s ", k; print "" }`), want: "1 2 3 4 5 6 7 8 9 10 11 12 \n"},
		{name: "break continue", args: prog(`BEGIN { for (i = 0; i < 10; i++) { if (i % 2) continue; if (i > 6) break; printf "%d", i } print "" }`), want: "0246\n"},
		{name: "nested loops break inner", args: prog(`BEGIN { for (i = 0; i < 3; i++) for (j = 0; j < 3; j++) { if (j == 1) break; printf "%d%d ", i, j } print "" }`), want: "00 10 20 \n"},
		{name: "delete element", args: prog(`BEGIN { a[1]; a[2]; delete a[1]; for (k in a) print k }`), want: "2\n"},
		{name: "delete array", args: prog(`BEGIN { a[1]; a[2]; delete a; print length(a) }`), want: "0\n"},
		{name: "delete in loop", args: prog(`BEGIN { for (i = 0; i < 5; i++) a[i]; for (k in a) delete a[k]; print length(a) }`), want: "0\n"},
		{name: "block and semicolons", args: prog(`BEGIN { ; { x = 1 ; } ; ; print x }`), want: "1\n"},
		{name: "line continuation", args: prog("BEGIN { x = 1 + \\\n 2; print x }"), want: "3\n"},
		{name: "comments", args: prog("# leading\nBEGIN { print 1 # trailing\n # alone\n print 2 }"), want: "1\n2\n"},
		{name: "newline after && || comma", args: prog("BEGIN { if (1 &&\n 1 ||\n 0) print 1,\n 2 }"), want: "1 2\n"},
		{name: "empty if body", args: prog(`BEGIN { if (1) ; else print "no"; print "ok" }`), want: "ok\n"},
		{name: "while empty body", args: prog(`BEGIN { while (i++ < 5) ; print i }`), want: "6\n"},
	})
}

func TestExpressions(t *testing.T) {
	runCases(t, []e2e{
		{name: "arithmetic", args: prog(`BEGIN { print 1 + 2 * 3, (1 + 2) * 3, 7 % 3, -7 % 3, 7 / 2 }`), want: "7 9 1 -1 3.5\n"},
		{name: "power right assoc", args: prog(`BEGIN { print 2 ^ 3 ^ 2, 2 ** 3, -2 ^ 2, 2 ^ -1 }`), want: "512 8 -4 0.5\n"},
		{name: "unary", args: prog(`BEGIN { print -"3" + 1, +"4x", !0, !1, !"", !"a", - -2 }`), want: "-2 4 1 0 1 0 2\n"},
		{name: "increment", args: prog(`BEGIN { x = 5; print x++, x, ++x, x--, --x }`), want: "5 6 7 7 5\n"},
		{name: "increment expression", args: prog(`BEGIN { x = 1; print x++ + ++x }`), want: "4\n"},
		{name: "assignment ops", args: prog(`BEGIN { x = 10; x += 5; print x; x -= 3; print x; x *= 2; print x; x /= 4; print x; x %= 4; print x; x ^= 3; print x; x **= 2; print x }`), want: "15\n12\n24\n6\n2\n8\n64\n"},
		{name: "chained assignment", args: prog(`BEGIN { a = b = c = 7; print a, b, c }`), want: "7 7 7\n"},
		{name: "assignment value", args: prog(`BEGIN { print (x = 3) + 1, x }`), want: "4 3\n"},
		{name: "concatenation", args: prog(`BEGIN { x = "a" "b" 1 + 2 "c"; print x }`), want: "ab3c\n"},
		{name: "concat vs minus", args: prog(`BEGIN { x = 3; print x " " x-1; print x" "-1 }`), want: "3 2\n3-1\n"},
		{name: "concat precedence with compare", args: prog(`BEGIN { print ("a" "b" == "ab"), 1 " " 2 < 3 }`), want: "1 1\n"},
		{name: "ternary", args: prog(`BEGIN { x = 5; print (x > 3 ? "big" : "small"); print (x < 3 ? "a" : x < 6 ? "b" : "c") }`), want: "big\nb\n"},
		{name: "logical short circuit", args: prog(`BEGIN { if (0 && (x = 1)) ; if (1 || (y = 1)) ; print x + 0, y + 0, (2 && "a"), (0 || "") }`), want: "0 0 1 0\n"},
		{name: "in operator", args: prog(`BEGIN { a["k"]; print ("k" in a), ("z" in a), length(a) }`), want: "1 0 1\n"},
		{name: "multi-dim in", args: prog(`BEGIN { a[1, 2] = 3; print ((1, 2) in a), ((2, 1) in a); for (k in a) { split(k, p, SUBSEP); print p[1] "-" p[2] } }`), want: "1 0\n1-2\n"},
		{name: "SUBSEP change", args: prog(`BEGIN { SUBSEP = ":"; a["x", "y"]; for (k in a) print k }`), want: "x:y\n"},
		{name: "reference creates element", args: prog(`BEGIN { if (a["x"] == "") ; print length(a), ("x" in a) }`), want: "1 1\n"},
		{name: "regex match ops", args: prog(`BEGIN { print ("abc" ~ /b/), ("abc" ~ "^a"), ("abc" !~ /z/), ("a.c" ~ "a\\.c"), ("abc" ~ "a\\.c") }`), want: "1 1 1 1 0\n"},
		{name: "regex literal as value", args: prog(`{ x = /b/; print x }`), stdin: "abc\nxyz\n", want: "1\n0\n"},
		{name: "dynamic regex from field", args: prog(`{ print ($2 ~ $1) }`), stdin: "a+ aaa\n^b abc\n", want: "1\n0\n"},
		{name: "division regex ambiguity", args: prog(`{ a = 4 / 2 / 1; print a, $1/2, (6)/3, NR/1 }`), stdin: "8\n", want: "2 4 2 1\n"},
		{name: "grouping in print", args: prog(`BEGIN { print (1, 2); print (1)(2); print (1 > 2) }`), want: "1 2\n12\n0\n"},
		{name: "uninitialized", args: prog(`BEGIN { print x + 0, "[" x "]", length(x), (x == 0), (x == ""), (!x) }`), want: "0 [] 0 1 1 1\n"},
		{name: "number output", args: prog(`BEGIN { print 1.0, 0.1 + 0.2, 1e6, 1e3, 100000 * 10, 3.0 * 2, 1/3, 123456789012, 1e300 * 1e300, -1e300 * 1e300 }`), want: "1 0.3 1000000 1000 1000000 6 0.333333 123456789012 inf -inf\n"},
		{name: "number constants", args: prog(`BEGIN { print .5, 5., 1e2, 1E-2, 0x10, 011 }`), want: "0.5 5 100 0.01 16 11\n"},
		{name: "OFMT CONVFMT", args: prog(`BEGIN { x = 3.14159; OFMT = "%.2f"; print x; CONVFMT = "%.3f"; y = x ""; print y; print 17 "", 1e20 "" }`), want: "3.14\n3.142\n17 100000000000000000000\n"},
		{name: "integer array keys", args: prog(`BEGIN { a[1] = "x"; print a["1"], a[1.0], a[2/2]; CONVFMT = "%.2f"; a[0.1] = "y"; for (k in a) printf "%s ", k; print "" }`), want: "x x x\n0.10 1 \n"},
		{name: "string escapes", args: prog(`BEGIN { print "a\tb\\c\"d\/e\052\x41" }`), want: "a\tb\\c\"d/e*A\n"},
		{name: "string to number", args: prog(`BEGIN { print "3x" + 1, " 12 " + 0, "1e3" * 1, ".5" + 0, "abc" + 0, "+5" - 0, "-" + 0 }`), want: "4 12 1000 0.5 0 5 0\n"},
		{name: "NaN comparisons", args: prog(`BEGIN { n = log(-1); print (n == n) }`), want: "0\n"},
	})
}

func TestComparisons(t *testing.T) {
	runCases(t, []e2e{
		{name: "fields numeric", args: prog(`{ print ($1 < $2) }`), stdin: "10 9\n2 10\n", want: "0\n1\n"},
		{name: "fields strnum equal", args: prog(`{ print ($1 == $2), ($1 == 3), ($1 == "3.0") , ($1 == "3") }`), stdin: "3.0 3\n", want: "1 1 1 0\n"},
		{name: "field vs string constant", args: prog(`{ print ($1 < "9") }`), stdin: "10\n", want: "1\n"},
		{name: "string constants", args: prog(`BEGIN { print ("10" < "9"), (10 < 9), ("abc" < "abd"), ("" < "a") }`), want: "1 0 1 1\n"},
		{name: "constant string vs number", args: prog(`BEGIN { a = "10"; b = 9; print (a < b) }`), want: "1\n"},
		{name: "non-numeric field is string", args: prog(`{ print ($1 < $2) }`), stdin: "abc 10\n", want: "0\n"},
		{name: "field copied keeps strnum", args: prog(`{ a = $1; b = $2; print (a < b) }`), stdin: "10 9\n", want: "0\n"},
		{name: "concat makes string", args: prog(`{ print ($1 "" < $2 "") }`), stdin: "10 9\n", want: "1\n"},
		{name: "plus zero makes number", args: prog(`{ print ($1 + 0 == $2 + 0) }`), stdin: "1e1 10\n", want: "1\n"},
		{name: "leading trailing blanks numeric", args: prog(`BEGIN { FS = ":" } { print ($1 == 5) }`), stdin: " 5 :x\n", want: "1\n"},
		{name: "hex string is not numeric", args: prog(`{ print ($1 == 16), $1 + 0 }`), stdin: "0x10\n", want: "0 0\n"},
		{name: "uninit vs empty and zero", args: prog(`BEGIN { print (u == 0), (u == ""), (u < 1), (u < "a") }`), want: "1 1 1 1\n"},
		{name: "getline var strnum", args: prog(`BEGIN { getline v; print (v < 9) }`), stdin: "10\n", want: "0\n"},
		{name: "split elements strnum", args: prog(`BEGIN { split("10 9", a); print (a[1] < a[2]) }`), want: "0\n"},
		{name: "for in keys strnum", args: prog(`BEGIN { a[10]; for (k in a) print (k < 9) }`), want: "0\n"},
		{name: "print strnum keeps text", args: prog(`{ print $1, $1 + 0 }`), stdin: "0.10\n", want: "0.10 0.1\n"},
	})
}

func TestFieldsAndRecords(t *testing.T) {
	runCases(t, []e2e{
		{name: "default splitting", args: prog(`{ print NF, "[" $1 "]", "[" $3 "]" }`), stdin: "  a \t b   c  \n", want: "3 [a] [c]\n"},
		{name: "empty line", args: prog(`{ print NF }`), stdin: "\n", want: "0\n"},
		{name: "single char FS keeps empty", args: prog(`BEGIN { FS = "," } { print NF, "[" $3 "]" }`), stdin: "a,b,,c\n", want: "4 []\n"},
		{name: "pipe FS literal", args: []string{"-F|", "{ print $2 }"}, stdin: "a|b|c\n", want: "b\n"},
		{name: "dot FS literal", args: []string{"-F.", "{ print $2 }"}, stdin: "a.b.c\n", want: "b\n"},
		{name: "regex FS", args: []string{"-F", "[0-9]+", "{ print NF, $2 }"}, stdin: "a1b22c\n", want: "3 b\n"},
		{name: "regex FS leading sep", args: []string{"-F", ":+", "{ print NF, \"[\" $1 \"]\" }"}, stdin: "::a::b\n", want: "3 []\n"},
		{name: "tab FS", args: prog(`BEGIN { FS = "\t" } { print $2 }`), stdin: "a b\tc d\n", want: "c d\n"},
		{name: "empty FS splits chars", args: prog(`BEGIN { FS = "" } { print NF, $2 }`), stdin: "abc\n", want: "3 b\n"},
		{name: "FS change affects next record", args: prog(`{ FS = ":"; print $1 }`), stdin: "a:b\nc:d\n", want: "a:b\nc\n"},
		{name: "assign $0 resplits", args: prog(`{ $0 = "x y z"; print NF, $3 }`), stdin: "a\n", want: "3 z\n"},
		{name: "assign field rebuilds", args: prog(`{ $2 = "X"; print; print NF }`), stdin: "a b c\n", want: "a X c\n3\n"},
		{name: "assign beyond NF extends", args: prog(`{ $5 = "e"; print; print NF }`), stdin: "a b\n", want: "a b   e\n5\n"},
		{name: "NF truncate", args: prog(`{ NF = 2; print; print $3 "|" }`), stdin: "a b c d\n", want: "a b\n|\n"},
		{name: "NF extend", args: prog(`BEGIN { OFS = "-" } { NF = 4; print }`), stdin: "a b\n", want: "a-b--\n"},
		{name: "NF decrement", args: prog(`{ NF--; print }`), stdin: "a b c\n", want: "a b\n"},
		{name: "NF zero", args: prog(`{ NF = 0; print "[" $0 "]" }`), stdin: "a b\n", want: "[]\n"},
		{name: "$1=$1 squeezes", args: prog(`{ $1 = $1; print }`), stdin: "  a   b  \n", want: "a b\n"},
		{name: "field number from expression", args: prog(`{ i = 1; print $(i + 1), $NF, $NF - 1 }`), stdin: "a b 5\n", want: "b 5 4\n"},
		{name: "field increment", args: prog(`{ $2++; print; print $1++ + 0, $1 }`), stdin: "3 4\n", want: "3 5\n3 4\n"},
		{name: "numeric field assignment", args: prog(`{ $2 = 1.5 * 2; print; print ($2 == 3) }`), stdin: "a b\n", want: "a 3\n1\n"},
		{name: "fields in BEGIN", args: prog(`BEGIN { $0 = "p q"; print NF, $2; $3 = "r"; print }`), want: "2 q\np q r\n"},
		{name: "nonexistent field", args: prog(`{ print "[" $9 "]", NF }`), stdin: "a\n", want: "[] 1\n"},
		{name: "NR FNR FILENAME", args: prog(`{ print FILENAME, NR, FNR }`, "a", "b"), files: map[string]string{"a": "1\n2\n", "b": "3\n"}, want: "a 1 1\na 2 2\nb 3 1\n"},
		{name: "assign NR", args: prog(`NR == 2 { NR = 10 } { print NR }`), stdin: "a\nb\nc\n", want: "1\n10\n11\n"},
		{name: "OFS ORS", args: prog(`BEGIN { OFS = "-"; ORS = "|" } { print $1, $2 }`), stdin: "a b\nc d\n", want: "a-b|c-d|"},
		{name: "RS single char", args: prog(`BEGIN { RS = ";" } { print NR ":" $0 }`), stdin: "a;b;c", want: "1:a\n2:b\n3:c\n"},
		{name: "RS single char trailing newline", args: []string{"-v", "RS=,", "{ print \"[\" $0 \"]\" }"}, stdin: "a,b\n", want: "[a]\n[b\n]\n"},
		{name: "RS regex", args: prog(`BEGIN { RS = "[0-9]+" } { print NR, $0 }`), stdin: "a1b22c333d", want: "1 a\n2 b\n3 c\n4 d\n"},
		{name: "RS multi-char literal", args: prog(`BEGIN { RS = "--" } { print $0 }`), stdin: "x--y--z", want: "x\ny\nz\n"},
		{name: "paragraph mode", args: prog(`BEGIN { RS = "" } { print NR ": " $1 "-" $NF " NF=" NF }`), stdin: "\n\na b\nc\n\n\n\nd e\nf\n\n", want: "1: a-c NF=3\n2: d-f NF=3\n"},
		{name: "paragraph mode newline is FS", args: prog(`BEGIN { RS = ""; FS = ":" } { print NF, $2 }`), stdin: "a:b\nc\n\nd\n", want: "3 b\n1 \n"},
		{name: "paragraph mode -v RS=", args: []string{"-v", "RS=", "{ n++ } END { print n }"}, stdin: "a\n\nb\n\n\nc", want: "3\n"},
		{name: "paragraph mode CRLF", args: prog(`BEGIN { RS = "" } { print NR, NF, "[" $NF "]" }`), stdin: "a b\r\nc\r\n\r\nd\r\n", want: "1 3 [c]\n2 1 [d]\n"},
		{name: "last line without newline", args: prog(`{ print NR ":" $0 }`), stdin: "a\nb", want: "1:a\n2:b\n"},
		{name: "CRLF stripped", args: prog(`{ print $NF "|" length($0) }`), stdin: "a b\r\nc d\r\n", want: "b|3\nd|3\n"},
		{name: "CRLF last line", args: prog(`{ print $0 "|" }`), stdin: "x\r\ny\r", want: "x|\ny|\n"},
		{name: "lone CR kept inside", args: prog(`{ print length($0) }`), stdin: "a\rb\n", want: "3\n"},
	})
}

func TestBuiltinFunctions(t *testing.T) {
	runCases(t, []e2e{
		{name: "length forms", args: prog(`{ print length, length(), length($0), length("héllo"), length(12345) }`), stdin: "abc\n", want: "3 3 3 5 5\n"},
		{name: "length of array", args: prog(`BEGIN { a[1]; a[2]; print length(a) }`), want: "2\n"},
		{name: "length of array param", args: prog(`function f(x) { return length(x) } BEGIN { a[1]; a[2]; a[3]; print f(a) }`), want: "3\n"},
		{name: "substr", args: prog(`BEGIN { s = "hello"; print substr(s, 2, 3), substr(s, 2), substr(s, 0, 2), substr(s, -1, 3) "|", substr(s, 10) "|", substr(s, 1.5, 2.3), substr(s, 2, -1) "|" }`), want: "ell ello h h| | el |\n"},
		{name: "substr unicode", args: prog(`BEGIN { print substr("日本語です", 2, 2) }`), want: "本語\n"},
		{name: "index", args: prog(`BEGIN { print index("foobar", "bar"), index("foo", "z"), index("日本語", "語"), index("abc", "") }`), want: "4 0 3 0\n"},
		{name: "split default", args: prog(`BEGIN { n = split("  a b   c ", p); print n, p[1], p[3] }`), want: "3 a c\n"},
		{name: "split string sep", args: prog(`BEGIN { n = split("a.b.c", p, "."); print n, p[2] }`), want: "3 b\n"},
		{name: "split regex sep", args: prog(`BEGIN { n = split("a1b22c", p, /[0-9]+/); print n, p[3]; n = split("a:b;c", q, "[:;]"); print n, q[3] }`), want: "3 c\n3 c\n"},
		{name: "split empty", args: prog(`BEGIN { p[9] = 1; n = split("", p); print n, length(p) }`), want: "0 0\n"},
		{name: "split uses FS", args: prog(`BEGIN { FS = ","; n = split("x,y", p); print n, p[2] }`), want: "2 y\n"},
		{name: "split clears array", args: prog(`BEGIN { split("a b c", p); split("x", p); print length(p), p[1] }`), want: "1 x\n"},
		{name: "sub", args: prog(`BEGIN { s = "aaa"; n = sub(/a/, "b", s); print n, s }`), want: "1 baa\n"},
		{name: "gsub", args: prog(`BEGIN { s = "hello world"; n = gsub(/o/, "0", s); print n, s }`), want: "2 hell0 w0rld\n"},
		{name: "gsub ampersand", args: prog(`BEGIN { s = "abc"; gsub(/b/, "[&]", s); print s; t = "abc"; gsub(/b/, "\\&", t); print t; u = "abc"; gsub(/b/, "\\\\&", u); print u }`), want: "a[b]c\na&c\na\\bc\n"},
		{name: "gsub empty matches", args: prog(`BEGIN { s = "abc"; n = gsub(/x*/, "-", s); print n, s; t = "abc"; gsub(/b*/, "-", t); print t }`), want: "4 -a-b-c-\n-a-c-\n"},
		{name: "gsub anchored", args: prog(`BEGIN { s = "aaa"; gsub(/^a/, "b", s); print s }`), want: "baa\n"},
		{name: "gsub on $0 resplits", args: prog(`{ n = gsub(/x/, "y z"); print n, NF, $0 }`), stdin: "x x\n", want: "2 4 y z y z\n"},
		{name: "sub on field rebuilds", args: prog(`{ sub(/b/, "B", $2); print }`), stdin: "a  b  c\n", want: "a B c\n"},
		{name: "sub on array element", args: prog(`BEGIN { a["k"] = "foo"; sub(/o+/, "0", a["k"]); print a["k"] }`), want: "f0\n"},
		{name: "sub dynamic regex", args: prog(`BEGIN { s = "a.b.c"; gsub(".", "-", s); print s; t = "a.b.c"; gsub("\\.", "-", t); print t }`), want: "-----\na-b-c\n"},
		{name: "match", args: prog(`BEGIN { print match("foobar", /o+/), RSTART, RLENGTH; print match("abc", /z/), RSTART, RLENGTH }`), want: "2 2 2\n0 0 -1\n"},
		{name: "match longest", args: prog(`BEGIN { match("xabcabcy", /(abc)+/); print RSTART, RLENGTH; match("ab", /a|ab/); print RLENGTH }`), want: "2 6\n2\n"},
		{name: "match unicode", args: prog(`BEGIN { print match("日本語", /語/), RLENGTH }`), want: "3 1\n"},
		{name: "math", args: prog(`BEGIN { printf "%.4f %.4f %.4f %.4f %.4f %.4f\n", sin(1), cos(0), atan2(0, -1), exp(1), log(10), sqrt(2) }`), want: "0.8415 1.0000 3.1416 2.7183 2.3026 1.4142\n"},
		{name: "int", args: prog(`BEGIN { print int(3.9), int(-3.9), int("4.5abc"), int("x") }`), want: "3 -3 4 0\n"},
		{name: "rand srand", args: prog(`BEGIN { srand(7); a = rand(); srand(7); b = rand(); print (a == b), (a >= 0 && a < 1), srand(9), srand(1) }`), want: "1 1 7 9\n"},
		{name: "rand default seed deterministic", args: prog(`BEGIN { x = rand(); y = rand(); print (x != y) }`), want: "1\n"},
		{name: "tolower toupper", args: prog(`BEGIN { print tolower("MiXeD 1"), toupper("abc é") }`), want: "mixed 1 ABC É\n"},
		{name: "sprintf", args: prog(`BEGIN { s = sprintf("%03d-%s", 7, "x"); print s, length(s) }`), want: "007-x 5\n"},
	})
}

func TestPrintf(t *testing.T) {
	runCases(t, []e2e{
		{name: "integers", args: prog(`BEGIN { printf "%d %i %5d|%-5d|%05d|%+d|% d|%.3d\n", 42.9, -42.9, 42, 42, 42, 42, 42, 7 }`), want: "42 -42    42|42   |00042|+42| 42|007\n"},
		{name: "bases", args: prog(`BEGIN { printf "%o %x %X %#o %#x %u\n", 8, 255, 255, 8, 255, 42 }`), want: "10 ff FF 010 0xff 42\n"},
		{name: "chars", args: prog(`BEGIN { printf "%c%c%c|%3c|%-3c|\n", 65, "hello", 256, "x", "y" }`), want: "AhĀ|  x|y  |\n"},
		{name: "strings", args: prog(`BEGIN { printf "%s|%5s|%-5s|%.2s|%5.1s|\n", "abc", "abc", "abc", "abc", "abc" }`), want: "abc|  abc|abc  |ab|    a|\n"},
		{name: "floats", args: prog(`BEGIN { printf "%f %.2f %8.3f|%-8.1f|%e %.2E %g %G %g %g\n", 3.14159, 3.14159, 3.14159, 2.5, 12345.678, 0.000123, 0.0001, 1e-10, 1234567, 100000 }`), want: "3.141590 3.14    3.142|2.5     |1.234568e+04 1.23E-04 0.0001 1E-10 1.23457e+06 100000\n"},
		{name: "float flags", args: prog(`BEGIN { printf "%+.1f % .1f %08.2f %#.0f %#g\n", 1.25, 1.25, -3.14159, 3, 1.5 }`), want: "+1.2  1.2 -0003.14 3. 1.50000\n"},
		{name: "star width precision", args: prog(`BEGIN { printf "%*d|%-*s|%.*f|%*s|\n", 5, 42, 4, "ab", 2, 3.14159, -4, "x" }`), want: "   42|ab  |3.14|x   |\n"},
		{name: "percent and unknown", args: prog(`BEGIN { printf "100%% %z %q\n" }`), want: "100% %z %q\n"},
		{name: "missing args", args: prog(`BEGIN { printf "%s-%d-%s|\n", "a" }`), want: "a-0-|\n"},
		{name: "strnum and string args", args: prog(`{ printf "%d %s %.1f\n", $1, $1, $2 }`), stdin: "12abc 2.25\n", want: "12 12abc 2.2\n"},
		{name: "large numbers", args: prog(`BEGIN { printf "%d %d\n", 2^53, 1e20 }`), want: "9007199254740992 100000000000000000000\n"},
		{name: "inf nan", args: prog(`BEGIN { x = 1e300 * 1e300; printf "%f %d %e %5.1f|\n", x, -x, log(-1), x }`), want: "inf -inf nan   inf|\n"},
		{name: "printf with parens", args: prog(`BEGIN { printf("%s=%d\n", "x", 3) }`), want: "x=3\n"},
		{name: "printf no newline", args: prog(`{ printf "%s,", $0 } END { print "" }`), stdin: "a\nb\n", want: "a,b,\n"},
		{name: "printf length modifiers ignored", args: prog(`BEGIN { printf "%ld %lld %hd\n", 1, 2, 3 }`), want: "1 2 3\n"},
	})
}

func TestUserFunctions(t *testing.T) {
	runCases(t, []e2e{
		{name: "factorial recursion", args: prog(`function fact(n) { return n <= 1 ? 1 : n * fact(n - 1) } BEGIN { print fact(5), fact(10), fact(20) }`), want: "120 3628800 2432902008176640000\n"},
		{name: "fibonacci", args: prog(`function fib(n) { if (n < 2) return n; return fib(n-1) + fib(n-2) } BEGIN { for (i = 0; i < 10; i++) printf "%d ", fib(i); print "" }`), want: "0 1 1 2 3 5 8 13 21 34 \n"},
		{name: "deep recursion", args: prog(`function d(n) { return n == 0 ? 0 : 1 + d(n - 1) } BEGIN { print d(20000) }`), want: "20000\n"},
		{name: "defined after use", args: prog(`BEGIN { print twice(4) } function twice(x) { return 2 * x }`), want: "8\n"},
		{name: "func keyword", args: prog(`func f() { return "ok" } BEGIN { print f() }`), want: "ok\n"},
		{name: "scalars by value", args: prog(`function g(s) { s = "changed" } BEGIN { v = "orig"; g(v); print v }`), want: "orig\n"},
		{name: "arrays by reference", args: prog(`function f(arr) { arr["y"] = 2; arr["x"]++ } BEGIN { a["x"] = 1; f(a); print a["x"], a["y"] }`), want: "2 2\n"},
		{name: "untyped arg becomes array", args: prog(`function h(arr) { arr[1] = "one" } BEGIN { h(newarr); print newarr[1], length(newarr) }`), want: "one 1\n"},
		{name: "untyped arg through two calls", args: prog(`function h2(a) { h3(a) } function h3(b) { b["k"] = 7 } BEGIN { h2(z); print z["k"] }`), want: "7\n"},
		{name: "locals", args: prog(`function f(x,   i, tmp) { tmp = x * 2; i = 5; return tmp + i } BEGIN { i = 1; print f(3), i, "[" tmp "]" }`), want: "11 1 []\n"},
		{name: "local array", args: prog(`function f(n,   a, i) { for (i = 0; i < n; i++) a[i]; return length(a) } BEGIN { print f(3), f(2) }`), want: "3 2\n"},
		{name: "missing args are uninit", args: prog(`function f(a, b) { return "[" a "][" b "]" } BEGIN { print f(1) }`), want: "[1][]\n"},
		{name: "return without value", args: prog(`function f() { return } BEGIN { x = f(); print "[" x "]", length(x) }`), want: "[] 0\n"},
		{name: "fall off end", args: prog(`function f() { y = 1 } BEGIN { print "[" f() "]", y }`), want: "[] 1\n"},
		{name: "function modifies globals", args: prog(`function inc() { count++ } { inc() } END { print count }`), stdin: "a\nb\nc\n", want: "3\n"},
		{name: "next inside function", args: prog(`function skip() { next } /b/ { skip() } { print }`), stdin: "a\nb\nc\n", want: "a\nc\n"},
		{name: "exit inside function", args: prog(`function bye() { exit 7 } { print; bye() } END { print "end" }`), stdin: "a\nb\n", want: "a\nend\n", code: 7},
		{name: "recursive array walk", args: prog(`function sum(a, n) { return n == 0 ? 0 : a[n] + sum(a, n - 1) } BEGIN { for (i = 1; i <= 4; i++) v[i] = i; print sum(v, 4) }`), want: "10\n"},
		{name: "newlines in call args", args: prog("function f(a, b) { return a + b } BEGIN { print f(1,\n 2) }"), want: "3\n"},
		{name: "string append in loop", args: prog(`BEGIN { for (i = 0; i < 5; i++) s = s i; t = s; s = s "x"; print s, t }`), want: "01234x 01234\n"},
	})
}

func TestGetlineAndRedirection(t *testing.T) {
	files := map[string]string{"in.txt": "l1\nl2\nl3\n", "other.txt": "o1\no2\n"}
	runCases(t, []e2e{
		{name: "plain getline", args: prog(`{ getline; print }`), stdin: "1\n2\n3\n4\n", want: "2\n4\n"},
		{name: "getline sets NR", args: prog(`NR == 1 { getline; print NR, $0 }`), stdin: "a\nb\n", want: "2 b\n"},
		{name: "getline var", args: prog(`{ getline nxt; print $0 "+" nxt, NR }`), stdin: "a\nb\n", want: "a+b 2\n"},
		{name: "getline at EOF", args: prog(`END { r = getline; print r, $0 }`), stdin: "x\n", want: "0 x\n"},
		{name: "getline in BEGIN", args: prog(`BEGIN { while ((getline line) > 0) n++; print n, NR }`), stdin: "a\nb\nc\n", want: "3 3\n"},
		{name: "getline from file", args: prog(`BEGIN { while ((getline line < "in.txt") > 0) n++; print n, line, NR }`), files: files, want: "3 l3 0\n"},
		{name: "getline file to $0", args: prog(`BEGIN { getline < "in.txt"; print $0, NF, NR }`), files: files, want: "l1 1 0\n"},
		{name: "getline file concat name", args: prog(`BEGIN { f = "in"; getline x < (f ".txt"); print x }`), files: files, want: "l1\n"},
		{name: "getline missing file", args: prog(`BEGIN { print (getline x < "nope.txt") }`), want: "-1\n"},
		{name: "close and reread", args: prog(`BEGIN { getline a < "in.txt"; close("in.txt"); getline b < "in.txt"; print a, b }`), files: files, want: "l1 l1\n"},
		{name: "merge two files", args: prog(`{ getline o < "other.txt"; print $0, o }`, "in.txt"), files: files, want: "l1 o1\nl2 o2\nl3 o2\n"},
		{name: "cmd getline", args: prog(`BEGIN { "echo hello world" | getline; print $2, NF, NR }`), want: "world 2 1\n"},
		{name: "cmd getline var", args: prog(`BEGIN { "echo hi" | getline x; print x, NR }`), want: "hi 1\n"},
		{name: "cmd getline loop", args: prog(`BEGIN { while (("type in.txt" | getline line) > 0) n++; print n }`), files: files, want: "3\n"},
		{name: "cmd getline compare", args: prog(`BEGIN { if (("echo x" | getline v) > 0) print "got", v }`), want: "got x\n"},
		{name: "print to file", args: prog(`BEGIN { print "a" > "out.txt"; print "b" > "out.txt"; close("out.txt"); while ((getline l < "out.txt") > 0) print "r", l }`), want: "r a\nr b\n"},
		{name: "append to file", args: prog(`BEGIN { print "new" >> "in.txt"; close("in.txt"); while ((getline l < "in.txt") > 0) n++; print n, l }`), files: files, want: "4 new\n"},
		{name: "truncate on first open", args: prog(`BEGIN { print "only" > "in.txt"; close("in.txt"); getline l < "in.txt"; print l }`), files: files, want: "only\n"},
		{name: "print to file per field", args: prog(`{ print $2 > ($1 ".out") } END { close("x.out"); close("y.out"); getline a < "x.out"; getline b < "y.out"; print a, b }`), stdin: "x 1\ny 2\n", want: "1 2\n"},
		{name: "printf to file", args: prog(`BEGIN { printf("%s-%s\n", "a", "b") > "o.txt"; close("o.txt"); getline l < "o.txt"; print l }`), want: "a-b\n"},
		{name: "print to pipe", args: prog(`{ print | "sort" } END { close("sort"); print "done" }`), stdin: "c\na\nb\n", want: "a\nb\nc\ndone\n"},
		{name: "pipe with redirect", args: prog(`BEGIN { print "x" | "findstr x"; r = close("findstr x"); print "status", r }`), want: "x\nstatus 0\n"},
		{name: "pipe close status", args: prog(`BEGIN { print "x" | "findstr zzz"; print close("findstr zzz") }`), want: "1\n"},
		{name: "close not open", args: prog(`BEGIN { print close("nothing") }`), want: "-1\n"},
		{name: "dev stdout", args: prog(`BEGIN { print "a" > "/dev/stdout"; print "b" > "-"; print "c" }`), want: "a\nb\nc\n"},
		{name: "system", args: prog(`BEGIN { printf "before "; r = system("echo inside"); print "after", r }`), want: "before inside\r\nafter 0\n"},
		{name: "system exit status", args: prog(`BEGIN { print system("exit 3") }`), want: "3\n"},
		{name: "fflush", args: prog(`BEGIN { printf "x"; fflush(); system(""); print fflush("nope") }`), want: "x-1\n"},
		{name: "getline from stdin file", args: prog(`BEGIN { getline a < "-"; getline b < "/dev/stdin"; print a b }`), stdin: "1\n2\n", want: "12\n"},
	})
}

func TestArgv(t *testing.T) {
	files := map[string]string{"a.txt": "A\n", "b.txt": "B\n", "c.log": "C\n"}
	runCases(t, []e2e{
		{name: "ARGV ARGC", args: prog(`BEGIN { for (i = 0; i < ARGC; i++) print i, ARGV[i] }`, "x", "y z", "v=1"), want: "0 awk\n1 x\n2 y z\n3 v=1\n"},
		{name: "operand assignment", args: prog(`{ print v, $0 }`, "v=1", "a.txt", "v=2", "b.txt"), files: files, want: "1 A\n2 B\n"},
		{name: "assignment after files in END", args: prog(`END { print v }`, "a.txt", "v=9"), files: files, want: "9\n"},
		{name: "assignment only reads stdin", args: prog(`{ print v, $0 }`, "v=5"), stdin: "in\n", want: "5 in\n"},
		{name: "modify ARGV", args: prog(`BEGIN { ARGV[1] = "b.txt" } { print }`, "a.txt"), files: files, want: "B\n"},
		{name: "add to ARGV", args: prog(`BEGIN { ARGV[ARGC++] = "b.txt" } { print }`, "a.txt"), files: files, want: "A\nB\n"},
		{name: "delete ARGV", args: prog(`BEGIN { delete ARGV[1] } { print }`, "a.txt", "b.txt"), files: files, want: "B\n"},
		{name: "ARGV empty string skipped", args: prog(`BEGIN { ARGV[1] = "" } { print }`, "a.txt"), stdin: "S\n", want: "S\n"},
		{name: "dash is stdin", args: prog(`{ print FILENAME ":" $0 }`, "a.txt", "-"), files: files, stdin: "S\n", want: "a.txt:A\n-:S\n"},
		{name: "wildcard expansion", args: prog(`{ print FILENAME }`, "*.txt"), files: files, want: "a.txt\nb.txt\n"},
		{name: "double dash", args: []string{"--", `BEGIN { print "dd" }`}, want: "dd\n"},
		{name: "ENVIRON", args: prog(`BEGIN { print (length(ENVIRON["PATH"]) > 0), ("PATH" in ENVIRON) }`), want: "1 1\n"},
	})
}

func TestProgramFiles(t *testing.T) {
	runCases(t, []e2e{
		{name: "-f", args: []string{"-f", "p.awk"}, files: map[string]string{"p.awk": "BEGIN { print \"from file\" }\n"}, want: "from file\n"},
		{name: "-f repeated", args: []string{"-f", "lib.awk", "-f", "main.awk", "data"}, files: map[string]string{
			"lib.awk":  "function sq(x) { return x * x }\n",
			"main.awk": "{ print sq($1) }\n",
			"data":     "3\n4\n",
		}, want: "9\n16\n"},
		{name: "-f attached", args: []string{"-fp.awk"}, files: map[string]string{"p.awk": "BEGIN { print 1 }"}, want: "1\n"},
		{name: "-f CRLF source", args: []string{"-f", "p.awk"}, files: map[string]string{"p.awk": "BEGIN {\r\n  x = 1 + \\\r\n  2\r\n  print x\r\n}\r\n"}, want: "3\n"},
		{name: "-f stdin", args: []string{"-f", "-", "d"}, stdin: "{ print \"S\" $0 }", files: map[string]string{"d": "x\n"}, want: "Sx\n"},
		{name: "-f missing", args: []string{"-f", "nope.awk"}, code: 2},
	})
}

func TestErrors(t *testing.T) {
	cases := []struct {
		name   string
		args   []string
		stderr string
		stdout string
	}{
		{"syntax error", prog("BEGIN { x = = 1 }"), "awk: syntax error at source line 1", ""},
		{"syntax error line", prog("BEGIN {\n x = 1\n y = )\n}"), "syntax error at source line 3", ""},
		{"syntax error context", prog("BEGIN { x = ) }"), "context is\n\tBEGIN { x =  >>> ) <<<  }", ""},
		{"missing brace", prog("BEGIN { print 1"), "syntax error", ""},
		{"unterminated string", prog(`BEGIN { print "abc }`), "non-terminated string", ""},
		{"unterminated regex", prog(`/abc { print }`), "non-terminated regular expression", ""},
		{"bad regex", prog(`/a(/`), "invalid regular expression", ""},
		{"undefined function", prog(`BEGIN { nosuch(1) }`), "calling undefined function nosuch", ""},
		{"too many args", prog(`function f(a) { } BEGIN { f(1, 2) }`), "called with 2 args", ""},
		{"next in BEGIN", prog(`BEGIN { next }`), "next used in BEGIN or END", ""},
		{"break outside loop", prog(`BEGIN { break }`), "not allowed outside a loop", ""},
		{"return outside function", prog(`BEGIN { return 1 }`), "return not in function", ""},
		{"BEGIN without action", prog(`BEGIN`), "BEGIN and END need an action", ""},
		{"builtin arg count", prog(`BEGIN { substr("a") }`), "substr: wrong number of arguments", ""},
		{"division by zero", prog(`BEGIN { print "a"; print 1 / 0 }`), "awk: division by zero\n", "a\n"},
		{"modulo by zero", prog(`BEGIN { x = 0; print 1 % x }`), "awk: division by zero in %", ""},
		{"divide assign by zero", prog(`BEGIN { x = 1; x /= 0 }`), "awk: division by zero", ""},
		{"array as scalar", prog(`BEGIN { a[1] = 1; print a }`), "attempt to use array a in a scalar context", ""},
		{"assign to array", prog(`BEGIN { a[1] = 1; a = 2 }`), "can't assign to a; it's an array name", ""},
		{"scalar as array", prog(`BEGIN { x = 1; x[1] = 2 }`), "can't use scalar x as array", ""},
		{"negative field", prog(`BEGIN { print $(-1) }`), "attempt to access field -1", ""},
		{"no program", nil, "no program text", ""},
		{"bad option", []string{"-z", "1"}, "invalid option -- 'z'", ""},
		{"bad long option", []string{"--bogus"}, "unrecognized option '--bogus'", ""},
		{"missing -v arg", []string{"-v"}, "option requires an argument -- 'v'", ""},
		{"bad -v", []string{"-v", "1x=2", "BEGIN{}"}, "invalid -v argument", ""},
		{"redirect to bad path", prog(`BEGIN { print "x" > "no/such/dir/f" }`), `can't redirect to "no/such/dir/f"`, ""},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := bin.Run(t, testutil.Opts{Dir: t.TempDir()}, tc.args...)
			if r.Code != 2 || !strings.Contains(r.Stderr, tc.stderr) || r.Stdout != tc.stdout {
				t.Errorf("awk %q: code %d, stdout %q, stderr %q; want code 2, stderr containing %q", tc.args, r.Code, r.Stdout, r.Stderr, tc.stderr)
			}
		})
	}
}

func TestMissingFileContinues(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "a.txt", "A\n")
	r := bin.Run(t, testutil.Opts{Dir: dir}, "{ print } END { print NR }", "nope.txt", "a.txt")
	if r.Code != 2 || r.Stdout != "A\n1\n" || !strings.Contains(r.Stderr, `awk: cannot open "nope.txt" (No such file or directory)`) {
		t.Errorf("code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "{ print }", ".")
	if r.Code != 2 || !strings.Contains(r.Stderr, "Is a directory") {
		t.Errorf("directory operand: code %d, stderr %q", r.Code, r.Stderr)
	}
}

func TestStderrOutput(t *testing.T) {
	r := bin.Run(t, testutil.Opts{Dir: t.TempDir()}, `BEGIN { print "err" > "/dev/stderr"; printf "e2\n" > "/dev/stderr"; print "out" }`)
	if r.Code != 0 || r.Stdout != "out\n" || r.Stderr != "err\ne2\n" {
		t.Errorf("code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
}

func TestPipeToCommandWritesFile(t *testing.T) {
	dir := t.TempDir()
	r := bin.Run(t, testutil.Opts{Dir: dir, Stdin: "b\na\n"}, `{ print | "sort > sorted.txt" }`)
	if r.Code != 0 {
		t.Fatalf("code %d, stderr %q", r.Code, r.Stderr)
	}
	got := strings.ReplaceAll(testutil.ReadFile(t, filepath.Join(dir, "sorted.txt")), "\r\n", "\n")
	if got != "a\nb\n" {
		t.Errorf("sorted.txt = %q", got)
	}
}

func TestLargeInput(t *testing.T) {
	dir := t.TempDir()
	var b strings.Builder
	for i := 0; i < 200000; i++ {
		b.WriteString("x ")
		b.WriteString(strings.Repeat("y", i%7+1))
		b.WriteString(" 1\n")
	}
	p := testutil.WriteFile(t, dir, "big.txt", b.String())
	r := bin.Run(t, testutil.Opts{Dir: dir}, `{ s += $3; n += length($2) } END { print NR, s, n }`, p)
	if r.Code != 0 || r.Stdout != "200000 200000 799994\n" {
		t.Errorf("code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
}

func TestOptions(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: awk") || !strings.Contains(r.Stdout, "ComSpec") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "awk (wintools) 0.1\n" {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
}
