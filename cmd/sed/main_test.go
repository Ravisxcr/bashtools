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
	bin = testutil.MustBuild("sed")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

type tcase struct {
	name  string
	args  []string
	in    string
	want  string
	code  int
	stder string // substring expected in stderr ("" = stderr must be empty)
}

func runCases(t *testing.T, dir string, cases []tcase) {
	t.Helper()
	for _, c := range cases {
		r := bin.Run(t, testutil.Opts{Dir: dir, Stdin: c.in}, c.args...)
		if r.Stdout != c.want || r.Code != c.code {
			t.Errorf("%s: sed %q\n got  %q (code %d, stderr %q)\n want %q (code %d)",
				c.name, c.args, r.Stdout, r.Code, r.Stderr, c.want, c.code)
			continue
		}
		if c.stder == "" && r.Stderr != "" {
			t.Errorf("%s: unexpected stderr %q", c.name, r.Stderr)
		}
		if c.stder != "" && !strings.Contains(r.Stderr, c.stder) {
			t.Errorf("%s: stderr %q, want it to contain %q", c.name, r.Stderr, c.stder)
		}
	}
}

const nums = "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n"

func a(s ...string) []string { return s }

func TestAddresses(t *testing.T) {
	runCases(t, "", []tcase{
		{"line", a("-n", "3p"), nums, "3\n", 0, ""},
		{"last", a("-n", "$p"), nums, "10\n", 0, ""},
		{"range", a("-n", "2,4p"), nums, "2\n3\n4\n", 0, ""},
		{"range to last", a("-n", "8,$p"), nums, "8\n9\n10\n", 0, ""},
		{"backwards range", a("-n", "5,2p"), nums, "5\n", 0, ""},
		{"step", a("-n", "1~3p"), nums, "1\n4\n7\n10\n", 0, ""},
		{"step zero first", a("-n", "0~4p"), nums, "4\n8\n", 0, ""},
		{"step zero", a("-n", "2~0p"), nums, "2\n", 0, ""},
		{"plus", a("-n", "/4/,+2p"), nums, "4\n5\n6\n", 0, ""},
		{"plus zero", a("-n", "3,+0p"), nums, "3\n", 0, ""},
		{"multiple", a("-n", "5,~4p"), nums, "5\n6\n7\n8\n", 0, ""},
		{"multiple on boundary", a("-n", "4,~4p"), nums, "4\n", 0, ""},
		{"regex", a("-n", "/^1/p"), nums, "1\n10\n", 0, ""},
		{"regex range", a("-n", "/2/,/4/p"), nums, "2\n3\n4\n", 0, ""},
		{"regex range restarts", a("-n", "/[15]/,/[26]/p"), nums, "1\n2\n5\n6\n10\n", 0, ""},
		{"regex range unterminated", a("-n", "/9/,/x/p"), nums, "9\n10\n", 0, ""},
		{"regex end not checked on start line", a("-n", "/1/,/1/p"), "1\n2\n1\n3\n", "1\n2\n1\n", 0, ""},
		{"zero address", a("-n", "0,/1/p"), "1\n2\n1\n3\n", "1\n", 0, ""},
		{"one address vs zero", a("-n", "1,/1/p"), "1\n2\n1\n3\n", "1\n2\n1\n", 0, ""},
		{"custom delim", a("-n", `\%5%p`), nums, "5\n", 0, ""},
		{"custom delim escaped", a("-n", `\,a\,b,p`), "a,b\nab\n", "a,b\n", 0, ""},
		{"I flag", a("-n", "/abc/Ip"), "ABC\nabc\nx\n", "ABC\nabc\n", 0, ""},
		{"M flag", a("-n", "N;/^b$/Mp"), "a\nb\n", "a\nb\n", 0, ""},
		{"without M", a("-n", "N;/^b$/p"), "a\nb\n", "", 0, ""},
		{"negate", a("-n", "2,9!p"), nums, "1\n10\n", 0, ""},
		{"negate spaces", a("-n", "1,9 ! p"), nums, "10\n", 0, ""},
		{"negate last", a("$!d"), nums, "10\n", 0, ""},
		{"empty regex reuses", a("-n", "/3/{//p}"), nums, "3\n", 0, ""},
		{"empty regex in s", a("/[24]/s//X/"), "1\n2\n4\n", "1\nX\nX\n", 0, ""},
		{"range line end then regex", a("-n", "2,3p;/5/,/7/p"), nums, "2\n3\n5\n6\n7\n", 0, ""},
		{"space before command", a("-n", "3 p"), nums, "3\n", 0, ""},
		{"space around comma", a("-n", "3 , 4p"), nums, "3\n4\n", 0, ""},
	})
}

func TestCommands(t *testing.T) {
	runCases(t, "", []tcase{
		{"p", a("p"), "a\nb\n", "a\na\nb\nb\n", 0, ""},
		{"n flag", a("-n", "p"), "a\nb\n", "a\nb\n", 0, ""},
		{"quiet long", a("--quiet", "p"), "a\n", "a\n", 0, ""},
		{"silent long", a("--silent", "p"), "a\n", "a\n", 0, ""},
		{"#n", a("#n\np"), "a\n", "a\n", 0, ""},
		{"#n only on first line", a("p\n#n"), "a\n", "a\na\n", 0, ""},
		{"#no is a comment", a("#no\np"), "a\n", "a\na\n", 0, ""},
		{"d", a("2d"), "a\nb\nc\n", "a\nc\n", 0, ""},
		{"D", a("$!N;P;D"), "1\n2\n3\n", "1\n2\n3\n", 0, ""},
		{"D no newline", a("D"), "a\nb\n", "", 0, ""},
		{"D uniq", a("$!N;/^\\(.*\\)\\n\\1$/!P;D"), "", "", 1, "backreferences in regex are not supported"},
		{"n", a("n;d"), "1\n2\n3\n4\n5\n", "1\n3\n5\n", 0, ""},
		{"n quiet", a("-n", "n;p"), "1\n2\n3\n4\n5\n", "2\n4\n", 0, ""},
		{"N", a("N;s/\\n/-/"), "1\n2\n3\n4\n", "1-2\n3-4\n", 0, ""},
		{"N at EOF prints", a("N;s/\\n/-/"), "1\n2\n3\n", "1-2\n3\n", 0, ""},
		{"N at EOF posix", a("--posix", "N;s/\\n/-/"), "1\n2\n3\n", "1-2\n", 0, ""},
		{"P", a("-n", "N;P"), "a\nb\n", "a\n", 0, ""},
		{"g G h H x", a("-n", "1h;2H;3{x;p;g;G;p}"), "a\nb\nc\n", "a\nb\nc\nc\n", 0, ""},
		{"x swap", a("x;$!d;x;G"), "a\nb\n", "b\na\n", 0, ""},
		{"G empty hold", a("G"), "a\nb\n", "a\n\nb\n\n", 0, ""},
		{"equals", a("="), "a\nb\n", "1\na\n2\nb\n", 0, ""},
		{"equals last", a("-n", "$="), nums, "10\n", 0, ""},
		{"a one-liner", a("1a hello"), "x\ny\n", "x\nhello\ny\n", 0, ""},
		{"a classic", a("1a\\\nhello\\\nworld"), "x\ny\n", "x\nhello\nworld\ny\n", 0, ""},
		{"a backslash text", a(`1a\  hi`), "x\n", "x\n  hi\n", 0, ""},
		{"a across -e", a("-e", `1a\`, "-e", "foo"), "x\n", "x\nfoo\n", 0, ""},
		{"a with -n", a("-n", "a X"), "x\n", "X\n", 0, ""},
		{"a then q", a("1{a X\nq}"), "x\ny\n", "x\nX\n", 0, ""},
		{"i one-liner", a("2i hello"), "x\ny\n", "x\nhello\ny\n", 0, ""},
		{"i classic", a("i\\\nA\\\nB"), "x\n", "A\nB\nx\n", 0, ""},
		{"c single", a("2c\\\nnew"), "a\nb\nc\n", "a\nnew\nc\n", 0, ""},
		{"c range", a("2,3c gone"), "a\nb\nc\nd\n", "a\ngone\nd\n", 0, ""},
		{"c negated", a("2!c X"), "a\nb\nc\n", "X\nb\nX\n", 0, ""},
		{"c last", a("$c END"), "a\nb\n", "a\nEND\n", 0, ""},
		{"a i c order", a("2{i I\na A\n}"), "1\n2\n3\n", "1\nI\n2\nA\n3\n", 0, ""},
		{"$a\\ adds missing newline", a(`$a\`), "a\nb", "a\nb\n", 0, ""},
		{"$a\\ keeps newline", a(`$a\`), "a\nb\n", "a\nb\n", 0, ""},
		{"q", a("2q"), "a\nb\nc\n", "a\nb\n", 0, ""},
		{"q exit code", a("2q5"), "a\nb\nc\n", "a\nb\n", 5, ""},
		{"q space exit code", a("q 3"), "a\nb\n", "a\n", 3, ""},
		{"Q", a("2Q"), "a\nb\nc\n", "a\n", 0, ""},
		{"Q exit code", a("Q7"), "a\n", "", 7, ""},
		{"q with -n", a("-n", "2{p;q}"), "a\nb\nc\n", "b\n", 0, ""},
		{"l", a("-n", "l"), "a\tb\\c\x01\n", "a\\tb\\\\c\\001$\n", 0, ""},
		{"l utf8", a("-n", "l"), "h\u00e9\n", "h\\303\\251$\n", 0, ""},
		{"l newline", a("-n", "N;l"), "a\nb\n", "a\\nb$\n", 0, ""},
		{"l wrap", a("-n", "l 5"), "abcdefghij\n", "abcd\\\nefgh\\\nij$\n", 0, ""},
		{"l no wrap", a("-n", "l 0"), strings.Repeat("x", 100) + "\n", strings.Repeat("x", 100) + "$\n", 0, ""},
		{"l default wrap", a("-n", "l"), strings.Repeat("x", 75) + "\n", strings.Repeat("x", 69) + "\\\n" + "xxxxxx$\n", 0, ""},
		{"l -l option", a("-l", "4", "-n", "l"), "abcdef\n", "abc\\\ndef$\n", 0, ""},
		{"l escapes not split", a("-n", "l 4"), "a\tb\n", "a\\t\\\nb$\n", 0, ""},
		{"y", a("y/abc/xyz/"), "aabbcc\n", "xxyyzz\n", 0, ""},
		{"y escapes", a(`y/\/\n/|_/`), "a/b\n", "a|b\n", 0, ""},
		{"y newline", a(`N;y/\n/ /`), "a\nb\n", "a b\n", 0, ""},
		{"y utf8", a("y/\u00e9a/eA/"), "\u00e9a\n", "eA\n", 0, ""},
		{"y upper", a("y/abcdefghijklmnopqrstuvwxyz/ABCDEFGHIJKLMNOPQRSTUVWXYZ/"), "Hello\n", "HELLO\n", 0, ""},
		{"z", a("z;s/^$/empty/"), "abc\n", "empty\n", 0, ""},
		{"F stdin", a("F"), "a\n", "-\na\n", 0, ""},
		{"b to end", a("/a/b;s/./X/"), "a\nb\n", "a\nX\n", 0, ""},
		{"b label", a("/a/bskip;s/./X/;:skip;s/$/!/"), "a\nb\n", "a!\nX!\n", 0, ""},
		{"t", a("s/a/A/;ta;s/$/ no/;b;:a;s/$/ yes/"), "a\nb\n", "A yes\nb no\n", 0, ""},
		{"t loop", a(":a;s/x//;ta"), "xxxy\n", "y\n", 0, ""},
		{"T", a("s/a/A/;Tno;s/$/ yes/;b;:no;s/$/ no/"), "a\nb\n", "A yes\nb no\n", 0, ""},
		{"t flag reset per line", a("2s/./X/;3tz;b;:z;s/$/!/"), "a\nb\nc\n", "a\nX\nc\n", 0, ""},
		{"label space", a(": top\ns/aa/a/\nt top"), "aaaa\n", "a\n", 0, ""},
		{"branch in block", a("-n", "/x/{s/x/y/;b};p"), "x\nz\n", "z\n", 0, ""},
		{"block", a("-n", "/b/{s/b/B/;p}"), "a\nb\n", "B\n", 0, ""},
		{"nested block", a("-n", "1,3{/2/!{p}}"), "1\n2\n3\n4\n", "1\n3\n", 0, ""},
		{"negated block", a("2!{s/./X/}"), "a\nb\nc\n", "X\nb\nX\n", 0, ""},
		{"block multiline", a("/b/{\n  s/b/B/\n  p\n}"), "b\n", "B\nB\n", 0, ""},
		{"comment", a("# hello\np # print\n"), "a\n", "a\na\n", 0, ""},
		{"semicolons", a(";;p;;"), "a\n", "a\na\n", 0, ""},
		{"v accepted", a("v 4.2\np"), "a\n", "a\na\n", 0, ""},
		{"multiple -e", a("-e", "s/a/b/", "-e", "s/b/c/"), "a\n", "c\n", 0, ""},
		{"block across -e", a("-n", "-e", "/a/{", "-e", "p", "-e", "}"), "a\nb\n", "a\n", 0, ""},
		{"expression long", a("--expression=s/a/b/", "--expression", "p"), "a\n", "b\nb\n", 0, ""},
		{"-e attached", a("-es/a/b/"), "a\n", "b\n", 0, ""},
		{"-ne cluster", a("-ne", "2p"), "a\nb\n", "b\n", 0, ""},
		{"no trailing newline", a("s/b/B/"), "a\nb", "a\nB", 0, ""},
		{"no trailing newline p", a("p"), "a", "a\na", 0, ""},
		{"no trailing newline G", a("$G"), "a", "a\n", 0, ""},
		{"empty input", a("p"), "", "", 0, ""},
		{"-u", a("-u", "p"), "a\n", "a\na\n", 0, ""},
		{"-z", a("-z", "s/^./X/"), "ab\x00cd\x00", "Xb\x00Xd\x00", 0, ""},
		{"-z newline in data", a("-z", "s/\\n/,/g"), "a\nb\n", "a,b,", 0, ""},
		{"-z N uses NUL", a("-z", "N;s/\\x00/+/"), "a\x00b\x00", "a+b\x00", 0, ""},
		{"-z keeps CR", a("-z", "s/\\r/R/"), "a\r\n", "aR\n", 0, ""},
		{"-s with $", a("-s", "-n", "$p", "-"), "a\nb\n", "b\n", 0, ""},
	})
}

func TestSubstitute(t *testing.T) {
	runCases(t, "", []tcase{
		{"basic", a("s/a/b/"), "aaa\n", "baa\n", 0, ""},
		{"global", a("s/a/b/g"), "aaa\n", "bbb\n", 0, ""},
		{"nth", a("s/a/b/2"), "aaa\n", "aba\n", 0, ""},
		{"nth global", a("s/a/b/2g"), "aaaa\n", "abbb\n", 0, ""},
		{"nth beyond", a("s/a/b/5"), "aaa\n", "aaa\n", 0, ""},
		{"p flag", a("-n", "s/a/b/p"), "a\nc\n", "b\n", 0, ""},
		{"p flag without -n", a("s/a/b/p"), "a\n", "b\nb\n", 0, ""},
		{"I flag", a("s/abc/x/I"), "ABC\n", "x\n", 0, ""},
		{"i flag", a("s/abc/x/ig"), "aBc abc\n", "x x\n", 0, ""},
		{"M flag", a("N;s/^/>/Mg"), "a\nb\n", ">a\n>b\n", 0, ""},
		{"m and $", a("N;s/$/</mg"), "a\nb\n", "a<\nb<\n", 0, ""},
		{"buffer anchors", a("N;s/a\\`/X/;s/^/[/;s/$/]/"), "a\nb\n", "[a\nb]\n", 0, ""},
		{"ampersand", a("s/[0-9]*/<&>/"), "123abc\n", "<123>abc\n", 0, ""},
		{"escaped ampersand", a(`s/a/\&/`), "a\n", "&\n", 0, ""},
		{"groups", a(`s/\(.*\)-\(.*\)/\2-\1/`), "ab-cd\n", "cd-ab\n", 0, ""},
		{"group 0", a(`s/b/[\0]/`), "abc\n", "a[b]c\n", 0, ""},
		{"ere groups", a("-E", `s/(\w+) (\w+)/\2 \1/`), "hello world\n", "world hello\n", 0, ""},
		{"-r", a("-r", `s/a+/X/`), "caaat\n", "cXt\n", 0, ""},
		{"regexp-extended", a("--regexp-extended", `s/(a|b){2}/X/`), "zabz\n", "zXz\n", 0, ""},
		{"newline in replacement", a(`s/ /\n/g`), "a b c\n", "a\nb\nc\n", 0, ""},
		{"escaped newline repl", a("s/ /\\\n/"), "a b\n", "a\nb\n", 0, ""},
		{"tab", a(`s/ /\t/`), "a b\n", "a\tb\n", 0, ""},
		{"tab in regex", a(`s/\t/T/`), "a\tb\n", "aTb\n", 0, ""},
		{"upper", a(`s/\w\+/\U&/`), "hello world\n", "HELLO world\n", 0, ""},
		{"lower", a(`s/.*/\L&/`), "HeLLo\n", "hello\n", 0, ""},
		{"upper first", a(`s/\w\+/\u&/g`), "hello world\n", "Hello World\n", 0, ""},
		{"lower first", a(`s/.*/\l&/`), "HELLO\n", "hELLO\n", 0, ""},
		{"upper then E", a("-E", `s/(a)(b)(c)/\U\1\E\2\3/`), "abc\n", "Abc\n", 0, ""},
		{"u with L", a("-E", `s/.*/\u\L&/`), "hELLO\n", "Hello\n", 0, ""},
		{"case mixed literal", a(`s/x/\Uab\Ecd/`), "x\n", "ABcd\n", 0, ""},
		{"other delim", a("s|/usr|/opt|"), "/usr/bin\n", "/opt/bin\n", 0, ""},
		{"escaped delim", a(`s/\//_/g`), "a/b/c\n", "a_b_c\n", 0, ""},
		{"escaped delim repl", a(`s,a,\,,`), "a\n", ",\n", 0, ""},
		{"empty match global", a("s/x*/-/g"), "abc\n", "-a-b-c-\n", 0, ""},
		{"empty match after match", a("s/b*/x/g"), "abc\n", "xaxcx\n", 0, ""},
		{"longest alternation", a("-E", "s/a|ab/X/"), "abc\n", "Xc\n", 0, ""},
		{"longest bre", a(`s/a\|ab/X/`), "abc\n", "Xc\n", 0, ""},
		{"w stdout", a("-n", "s/a/b/w /dev/stdout"), "a\nc\n", "b\n", 0, ""},
		{"hex escape", a(`s/\x41/b/`), "A\n", "b\n", 0, ""},
		{"octal escape repl", a(`s/a/\o102/`), "a\n", "B\n", 0, ""},
		{"decimal escape", a(`s/\d65/z/`), "A\n", "z\n", 0, ""},
		{"control escape", a(`s/a/\cA/`), "a\n", "\x01\n", 0, ""},
		{"spaces before ;", a("s/a/b/g ;p"), "a\n", "b\nb\n", 0, ""},
		{"s in block close", a("-n", "/a/{s/a/b/p}"), "a\n", "b\n", 0, ""},
		{"t after s with g", a("s/a/b/g;tx;s/$/-/;:x"), "aa\nc\n", "bb\nc-\n", 0, ""},
		{"utf8", a("s/\u00e9/e/g"), "caf\u00e9 \u00e9\n", "cafe e\n", 0, ""},
		{"upper utf8", a(`s/.*/\U&/`), "\u00e9t\u00e9\n", "\u00c9T\u00c9\n", 0, ""},
		{"dot matches newline", a("N;s/a.b/X/"), "a\nb\n", "X\n", 0, ""},
		{"negated class newline", a("N;s/a[^x]b/X/"), "a\nb\n", "X\n", 0, ""},
	})
}

func TestRegexSyntax(t *testing.T) {
	runCases(t, "", []tcase{
		{"bre literal plus", a("s/a+/X/"), "a+ aa\n", "X aa\n", 0, ""},
		{"bre plus", a(`s/a\+/X/`), "caa\n", "cX\n", 0, ""},
		{"bre question", a(`s/ab\?c/X/g`), "ac abc\n", "X X\n", 0, ""},
		{"bre interval", a(`s/a\{2\}/X/`), "aaa\n", "Xa\n", 0, ""},
		{"bre interval range", a(`s/a\{2,3\}/X/`), "aaaa\n", "Xa\n", 0, ""},
		{"bre interval open", a(`s/a\{2,\}/X/`), "aaaaa\n", "X\n", 0, ""},
		{"bre interval upto", a(`s/a\{,2\}/X/`), "aaa\n", "Xa\n", 0, ""},
		{"bre literal braces", a("s/{x}/Y/"), "{x}\n", "Y\n", 0, ""},
		{"bre literal parens", a("s/(x)/Y/"), "(x)\n", "Y\n", 0, ""},
		{"bre literal pipe", a("s/a|b/Y/"), "a|b\n", "Y\n", 0, ""},
		{"bre leading star", a("s/*a/Y/"), "*a\n", "Y\n", 0, ""},
		{"bre star after group", a(`s/\(*\)/Y/`), "*\n", "Y\n", 0, ""},
		{"bre star after anchor", a("s/^*/Y/"), "*a\n", "Ya\n", 0, ""},
		{"bre double star", a("s/a**/Y/"), "aaab\n", "Yb\n", 0, ""},
		{"bre middle caret", a("s/a^b/Y/"), "a^b\n", "Y\n", 0, ""},
		{"bre middle dollar", a("s/a$b/Y/"), "a$b\n", "Y\n", 0, ""},
		{"bre anchor in group", a(`s/\(^a\)/Y/`), "aa\n", "Ya\n", 0, ""},
		{"bre alternation anchors", a(`s/^a\|b$/Y/g`), "aab\n", "YaY\n", 0, ""},
		{"ere literal escapes", a("-E", `s/\(a\)/Y/`), "(a)\n", "Y\n", 0, ""},
		{"ere plus", a("-E", "s/a+/Y/"), "caa\n", "cY\n", 0, ""},
		{"ere interval", a("-E", "s/a{2}/Y/"), "aaa\n", "Ya\n", 0, ""},
		{"ere bad interval literal", a("-E", "s/a{x/Y/"), "a{x\n", "Y\n", 0, ""},
		{"ere caret", a("-E", "s/^a|b$/Y/g"), "aab\n", "YaY\n", 0, ""},
		{"ere leading star", a("-E", "s/*a/Y/"), "*a\n", "Y\n", 0, ""},
		{"bracket class", a("s/[[:digit:]]\\+/N/g"), "a12b3\n", "aNbN\n", 0, ""},
		{"bracket alpha", a("s/[[:alpha:]]//g"), "a1b2\n", "12\n", 0, ""},
		{"bracket negated class", a("s/[^[:space:]]/x/g"), "a b\n", "x x\n", 0, ""},
		{"bracket upper lower", a("s/[[:upper:][:lower:]]/x/g"), "aB1\n", "xx1\n", 0, ""},
		{"bracket close first", a("s/[]]/x/"), "a]\n", "ax\n", 0, ""},
		{"bracket negated close first", a("s/[^]]/x/g"), "a]\n", "x]\n", 0, ""},
		{"bracket backslash literal", a(`s/[\.]/x/g`), `a\b.` + "\n", "axbx\n", 0, ""},
		{"bracket newline", a(`N;s/[\n]/+/`), "a\nb\n", "a+b\n", 0, ""},
		{"bracket range", a("s/[a-c]/x/g"), "abcd\n", "xxxd\n", 0, ""},
		{"bracket dash last", a("s/[a-]/x/g"), "a-b\n", "xxb\n", 0, ""},
		{"bracket specials", a("s/[.*^$[]/x/g"), "a.*^$[\n", "axxxxx\n", 0, ""},
		{"bracket equivalence", a("s/[[=a=]]/x/g"), "aba\n", "xbx\n", 0, ""},
		{"bracket collating", a("s/[[.-.]]/x/g"), "a-b\n", "axb\n", 0, ""},
		{"word escapes", a(`s/\w\+/W/g;s/\s/_/g`), "ab cd\n", "W_W\n", 0, ""},
		{"non word", a(`s/\W/_/g`), "a-b\n", "a_b\n", 0, ""},
		{"non space", a(`s/\S\+/x/`), "  ab\n", "  x\n", 0, ""},
		{"word boundary", a(`s/\bx/Y/g`), "x ax x\n", "Y ax Y\n", 0, ""},
		{"word start end", a(`s/\<a/Y/g;s/b\>/Z/g`), "ab ba\n", "YZ ba\n", 0, ""},
		{"escaped dot", a(`s/a\.b/Y/`), "axb a.b\n", "axb Y\n", 0, ""},
		{"escaped star", a(`s/a\*/Y/`), "a*\n", "Y\n", 0, ""},
		{"escaped bracket", a(`s/\[x\]/Y/`), "[x]\n", "Y\n", 0, ""},
		{"escaped backslash", a(`s/\\/Y/`), `a\b` + "\n", "aYb\n", 0, ""},
	})
}

func TestClassicOneLiners(t *testing.T) {
	runCases(t, "", []tcase{
		{"number lines", a("=", "-"), "a\nb\n", "1\na\n2\nb\n", 0, ""},
		{"number lines joined", a("=", "-"), "x\n", "1\nx\n", 0, ""},
		{"number lines side", a("-n", "=;p"), "a\n", "1\na\n", 0, ""},
		{"number aligned", a("=;s/^/ /", "-"), "a\n", "1\n a\n", 0, ""},
		{"tac", a("1!G;h;$!d"), "1\n2\n3\n", "3\n2\n1\n", 0, ""},
		{"tac -n", a("-n", "1!G;h;$p"), "1\n2\n3\n", "3\n2\n1\n", 0, ""},
		{"join lines", a(":a;N;$!ba;s/\\n/ /g"), "a\nb\nc\n", "a b c\n", 0, ""},
		{"join backslash lines", a("-e", ":a", "-e", `/\\$/N; s/\\\n//; ta`), "a\\\nb\nc\n", "ab\nc\n", 0, ""},
		{"delete trailing blanks", a(`s/[ \t]*$//`), "a  \nb\t\nc\n", "a\nb\nc\n", 0, ""},
		{"delete leading blanks", a(`s/^[ \t]*//`), "  a\n\tb\n", "a\nb\n", 0, ""},
		{"delete blank lines", a("/^$/d"), "a\n\nb\n\n", "a\nb\n", 0, ""},
		{"squeeze blank lines", a("/^$/N;/\\n$/D"), "a\n\n\n\nb\n", "a\n\nb\n", 0, ""},
		{"print paragraph", a("-e", "/./{H;$!d;}", "-e", "x;/foo/!d"), "a\nb\n\nfoo\nc\n\nd\n", "\nfoo\nc\n", 0, ""},
		{"rev chars", a(`/\n/!G;s/\(.\)\(.*\n\)/&\2\1/;//D;s/.//`), "abc\n", "cba\n", 0, ""},
		{"rev chars ere-free", a("-E", `/\n/!G;s/(.)(.*\n)/&\2\1/;//D;s/.//`), "abc\n", "cba\n", 0, ""},
		{"head", a("3q"), nums, "1\n2\n3\n", 0, ""},
		{"tail -1", a("$!d"), nums, "10\n", 0, ""},
		{"tail -2", a("$!N;$!D"), nums, "9\n10\n", 0, ""},
		{"count lines", a("-n", "$="), "a\nb\nc\n", "3\n", 0, ""},
		{"double space", a("G"), "a\nb\n", "a\n\nb\n\n", 0, ""},
		{"undouble space", a("n;d"), "a\n\nb\n\n", "a\nb\n", 0, ""},
		{"grep", a("-n", "/b/p"), "abc\nxyz\nb\n", "abc\nb\n", 0, ""},
		{"grep -v", a("/b/d"), "abc\nxyz\n", "xyz\n", 0, ""},
		{"line before match", a("-n", "/c/{g;1!p;};h"), "a\nb\nc\n", "b\n", 0, ""},
		{"strip html", a("-e", ":a", "-e", "s/<[^>]*>//g;/</N;//ba"), "<b>x</b>\n", "x\n", 0, ""},
		{"commify", a("-e", ":a", "-e", `s/\([0-9]\)\([0-9]\{3\}\)\($\|,\)/\1,\2\3/;ta`), "1234567\n", "1,234,567\n", 0, ""},
		{"center-ish prefix", a(`s/^/    /`), "x\n", "    x\n", 0, ""},
		{"dos2unix with -b", a("-b", `s/\r$//`), "a\r\nb\r\n", "a\nb\n", 0, ""},
		{"unix2dos via -b", a("-b", `s/$/\r/`), "a\n", "a\r\n", 0, ""},
	})
}

func TestCRLF(t *testing.T) {
	runCases(t, "", []tcase{
		{"anchor on crlf", a("s/x$/y/"), "ax\r\nbx\r\n", "ay\r\nby\r\n", 0, ""},
		{"crlf preserved", a("p"), "a\r\n", "a\r\na\r\n", 0, ""},
		{"lf stays lf", a("s/a/b/"), "a\n", "b\n", 0, ""},
		{"mixed", a("s/$/!/"), "a\r\nb\n", "a!\r\nb!\n", 0, ""},
		{"N on crlf", a("N;s/\\n/+/"), "a\r\nb\r\n", "a+b\r\n", 0, ""},
		{"newline in output", a(`s/ /\n/`), "a b\r\n", "a\r\nb\r\n", 0, ""},
		{"append on crlf", a("a X"), "a\r\n", "a\r\nX\r\n", 0, ""},
		{"equals on crlf", a("="), "a\r\n", "1\r\na\r\n", 0, ""},
		{"no newline at end", a("s/a/b/"), "a\r\na", "b\r\nb", 0, ""},
		{"-b keeps cr", a("-b", "s/a$/b/"), "a\r\n", "a\r\n", 0, ""},
		{"-b matches cr", a("-b", `s/\r$/!/`), "a\r\n", "a!\n", 0, ""},
		{"binary long", a("--binary", "l"), "a\r\n", "a\\r$\na\r\n", 0, ""},
		{"l on crlf", a("-n", "l"), "a\r\n", "a$\r\n", 0, ""},
	})
}

func TestErrors(t *testing.T) {
	runCases(t, "", []tcase{
		{"unterminated s", a("s/a/b"), "", "", 1, "sed: -e expression #1, char 5: unterminated `s' command"},
		{"unterminated s newline", a("s/a/b\n/"), "", "", 1, "unterminated `s' command"},
		{"unknown command", a("k"), "", "", 1, "sed: -e expression #1, char 1: unknown command: `k'"},
		{"unknown option to s", a("s/a/b/q"), "", "", 1, "sed: -e expression #1, char 7: unknown option to `s'"},
		{"s option after space", a("s/a/b/ x"), "", "", 1, "unknown option to `s'"},
		{"missing label", a("b foo"), "", "", 1, "sed: can't find label for jump to `foo'"},
		{"missing label t", a("tbar"), "", "", 1, "can't find label for jump to `bar'"},
		{"missing command", a("1"), "", "", 1, "sed: -e expression #1, char 1: missing command"},
		{"extra characters", a("pq"), "", "", 1, "sed: -e expression #1, char 2: extra characters after command"},
		{"unmatched brace", a("1{p"), "", "", 1, "sed: -e expression #1, char 0: unmatched `{'"},
		{"unexpected brace", a("}"), "", "", 1, "sed: -e expression #1, char 1: unexpected `}'"},
		{"unterminated address", a("/abc"), "", "", 1, "sed: -e expression #1, char 4: unterminated address regex"},
		{"unexpected comma", a("1,p"), "", "", 1, "unexpected `,'"},
		{"line zero", a("0p"), "", "", 1, "invalid usage of line address 0"},
		{"line zero range", a("0,5p"), "", "", 1, "invalid usage of line address 0"},
		{"multiple !", a("1!!p"), "", "", 1, "multiple `!'s"},
		{"colon address", a("1:a"), "", "", 1, ": doesn't want any addresses"},
		{"colon no label", a(":"), "", "", 1, "\":\" lacks a label"},
		{"q two addresses", a("1,2q"), "", "", 1, "command only uses one address"},
		{"y lengths", a("y/abc/de/"), "", "", 1, "strings for `y' command are different lengths"},
		{"y unterminated", a("y/abc/def"), "", "", 1, "unterminated `y' command"},
		{"multiple g", a("s/a/b/gg"), "", "", 1, "multiple `g' options to `s' command"},
		{"multiple p", a("s/a/b/pp"), "", "", 1, "multiple `p' options to `s' command"},
		{"multiple number", a("s/a/b/2g3"), "", "", 1, "multiple number options to `s' command"},
		{"zero number", a("s/a/b/0"), "", "", 1, "number option to `s' command may not be zero"},
		{"invalid reference", a(`s/a/\1/`), "", "", 1, "invalid reference \\1 on `s' command's RHS"},
		{"backreference", a(`s/\(a\)\1/x/`), "", "", 1, "sed: -e expression #1, char 12: backreferences in regex are not supported"},
		{"backreference ere", a("-E", `/(a)\1/p`), "", "", 1, "backreferences in regex are not supported"},
		{"unmatched paren", a(`s/\(a/x/`), "", "", 1, `Unmatched ( or \(`},
		{"unmatched paren ere", a("-E", `s/(a/x/`), "", "", 1, `Unmatched ( or \(`},
		{"unmatched close ere", a("-E", `s/a)/x/`), "", "", 1, `Unmatched ) or \)`},
		{"unmatched bracket", a(`s/[a/x/`), "", "", 1, "Unmatched [, [^, [:, [., or [="},
		{"bad class", a(`s/[[:foo:]]/x/`), "", "", 1, "Invalid character class name"},
		{"bad interval", a(`s/a\{x\}/y/`), "", "", 1, `Invalid content of \{\}`},
		{"no previous regex", a("//p"), "", "", 1, "no previous regular expression"},
		{"a without text", a("a"), "", "", 1, "expected \\ after `a', `c' or `i'"},
		{"r without file", a("r"), "", "", 1, "missing filename in r/R/w/W commands"},
		{"second expression", a("-e", "p", "-e", "k"), "", "", 1, "sed: -e expression #2, char 1: unknown command: `k'"},
		{"no script", nil, "", "", 1, "sed: no script specified\nTry 'sed --help' for more information."},
		{"bad option", a("-k", "p"), "", "", 1, "sed: invalid option -- 'k'\nTry 'sed --help' for more information."},
		{"bad long option", a("--bogus", "p"), "", "", 1, "sed: unrecognized option '--bogus'"},
		{"missing -e arg", a("-e"), "", "", 1, "option requires an argument -- 'e'"},
		{"missing -f file", a("-f", "nofile.sed"), "", "", 1, "sed: couldn't open file nofile.sed: No such file or directory"},
		{"in-place no files", a("-i", "p"), "", "", 1, "sed: no input files"},
		{"in-place stdin", a("-i", "p", "-"), "", "", 4, "sed: couldn't edit -: not a regular file"},
	})
}

func TestOptions(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: sed") || !strings.Contains(r.Stdout, "CRLF") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "sed (wintools) 0.1\n" {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Stdin: "a\n"}, "-n", "--posix", "-u", "--", "p")
	if r.Code != 0 || r.Stdout != "a\n" {
		t.Errorf("--posix -u --: code %d, %q, %q", r.Code, r.Stdout, r.Stderr)
	}
}

func TestFiles(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "f1.txt", "a\nb\n")
	testutil.WriteFile(t, dir, "f2.txt", "c\nd\n")
	testutil.WriteFile(t, dir, "noeol.txt", "x")
	testutil.WriteFile(t, dir, "ins.txt", "INS1\nINS2\n")
	testutil.WriteFile(t, dir, "script.sed", "# comment\r\ns/a/A/\r\n/c/{\r\n  s/c/C/\r\n}\r\n")
	testutil.WriteFile(t, dir, "quiet.sed", "#n\n2p\n")
	testutil.WriteFile(t, dir, "bad.sed", "p\n\nk\n")
	testutil.WriteFile(t, dir, "sub/g.txt", "g\n")

	runCases(t, dir, []tcase{
		{"continuous", a("-n", "$=", "f1.txt", "f2.txt"), "", "4\n", 0, ""},
		{"continuous last", a("$d", "f1.txt", "f2.txt"), "", "a\nb\nc\n", 0, ""},
		{"separate", a("-s", "$d", "f1.txt", "f2.txt"), "", "a\nc\n", 0, ""},
		{"separate long line numbers", a("--separate", "-n", "1p", "f1.txt", "f2.txt"), "", "a\nc\n", 0, ""},
		{"stdin dash", a("p", "-"), "z\n", "z\nz\n", 0, ""},
		{"mixed stdin", a("-n", "p", "f1.txt", "-"), "z\n", "a\nb\nz\n", 0, ""},
		{"F", a("-n", "1F;3F", "f1.txt", "f2.txt"), "", "f1.txt\nf2.txt\n", 0, ""},
		{"wildcard", a("-n", "1p", "f*.txt"), "", "a\n", 0, ""},
		{"wildcard separate", a("-s", "-n", "1p", "f*.txt"), "", "a\nc\n", 0, ""},
		{"missing file continues", a("p", "nofile", "f1.txt"), "", "a\na\nb\nb\n", 2, "sed: can't read nofile: No such file or directory"},
		{"missing last file", a("-n", "$p", "f1.txt", "nofile"), "", "b\n", 2, "can't read nofile"},
		{"directory input", a("p", "sub"), "", "", 4, "read error on sub: Is a directory"},
		{"noeol between files", a("p", "noeol.txt", "f1.txt"), "", "x\nx\na\na\nb\nb\n", 0, ""},
		{"script file crlf", a("-f", "script.sed", "f1.txt", "f2.txt"), "", "A\nb\nC\nd\n", 0, ""},
		{"script file long", a("--file=script.sed", "f1.txt"), "", "A\nb\n", 0, ""},
		{"script file #n", a("-f", "quiet.sed", "f1.txt"), "", "b\n", 0, ""},
		{"script file and -e", a("-e", "1d", "-f", "script.sed", "f1.txt"), "", "b\n", 0, ""},
		{"script file error", a("-f", "bad.sed"), "", "", 1, "sed: file bad.sed line 3: unknown command: `k'"},
		{"script from stdin", a("-f", "-", "f1.txt"), "s/b/B/\n", "a\nB\n", 0, ""},
		{"r", a("1r ins.txt", "f1.txt"), "", "a\nINS1\nINS2\nb\n", 0, ""},
		{"r last", a("$r ins.txt", "f1.txt"), "", "a\nb\nINS1\nINS2\n", 0, ""},
		{"r missing", a("r nofile", "f1.txt"), "", "a\nb\n", 0, ""},
		{"r with semicolon in name", a("r ins.txt;p", "f1.txt"), "", "a\nb\n", 0, ""},
		{"R", a("R ins.txt", "f1.txt", "f2.txt"), "", "a\nINS1\nb\nINS2\nc\nd\n", 0, ""},
		{"r before a order", a("1{r ins.txt\na X\n}", "f1.txt"), "", "a\nINS1\nINS2\nX\nb\n", 0, ""},
		{"r on noeol", a("r ins.txt", "noeol.txt"), "", "x\nINS1\nINS2\n", 0, ""},
		{"w stderr", a("w /dev/stderr", "f1.txt"), "", "a\nb\n", 0, "a\nb\n"},
		{"i on file", a("1i top", "f2.txt"), "", "top\nc\nd\n", 0, ""},
	})

	r := bin.Run(t, testutil.Opts{Dir: dir}, "-n", "/[ac]/w out.txt\n$w out.txt", "f1.txt", "f2.txt")
	if r.Code != 0 || r.Stdout != "" {
		t.Errorf("w: code %d, %q, %q", r.Code, r.Stdout, r.Stderr)
	}
	if got := testutil.ReadFile(t, filepath.Join(dir, "out.txt")); got != "a\nc\nd\n" {
		t.Errorf("w file = %q", got)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "s/b/B/w sout.txt", "f1.txt")
	if r.Stdout != "a\nB\n" || testutil.ReadFile(t, filepath.Join(dir, "sout.txt")) != "B\n" {
		t.Errorf("s///w: %q, file %q", r.Stdout, testutil.ReadFile(t, filepath.Join(dir, "sout.txt")))
	}
	r = bin.Run(t, testutil.Opts{Dir: dir, Stdin: "a\nb\n"}, "N;W wout.txt")
	if got := testutil.ReadFile(t, filepath.Join(dir, "wout.txt")); got != "a\n" {
		t.Errorf("W file = %q", got)
	}
	// w file is created even if never written
	bin.Run(t, testutil.Opts{Dir: dir}, "/zzz/w empty.txt", "f1.txt")
	if got := testutil.ReadFile(t, filepath.Join(dir, "empty.txt")); got != "" {
		t.Errorf("empty w file = %q", got)
	}
}

func TestInPlace(t *testing.T) {
	dir := t.TempDir()
	p := testutil.WriteFile(t, dir, "a.txt", "hello\nworld\n")
	r := bin.Run(t, testutil.Opts{Dir: dir}, "-i", "s/o/0/g", "a.txt")
	if r.Code != 0 || r.Stdout != "" || r.Stderr != "" {
		t.Fatalf("-i: code %d, %q, %q", r.Code, r.Stdout, r.Stderr)
	}
	if got := testutil.ReadFile(t, p); got != "hell0\nw0rld\n" {
		t.Errorf("-i content = %q", got)
	}
	assertNoTemp(t, dir, "a.txt")

	// backup suffix
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-i.bak", "1d", "a.txt")
	if r.Code != 0 {
		t.Fatalf("-i.bak: %d %q", r.Code, r.Stderr)
	}
	if got := testutil.ReadFile(t, p); got != "w0rld\n" {
		t.Errorf("-i.bak content = %q", got)
	}
	if got := testutil.ReadFile(t, p+".bak"); got != "hell0\nw0rld\n" {
		t.Errorf("backup = %q", got)
	}

	// --in-place=SUFFIX and a backup directory with '*'
	if err := os.Mkdir(filepath.Join(dir, "bak"), 0o755); err != nil {
		t.Fatal(err)
	}
	testutil.WriteFile(t, dir, "b.txt", "one\r\ntwo\r\n")
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-ibak/*", "s/one$/1/", "b.txt")
	if r.Code != 0 {
		t.Fatalf("-i bak/*: %d %q", r.Code, r.Stderr)
	}
	if got := testutil.ReadFile(t, filepath.Join(dir, "b.txt")); got != "1\r\ntwo\r\n" {
		t.Errorf("CRLF in-place = %q", got)
	}
	if got := testutil.ReadFile(t, filepath.Join(dir, "bak", "b.txt")); got != "one\r\ntwo\r\n" {
		t.Errorf("bak/* backup = %q", got)
	}

	r = bin.Run(t, testutil.Opts{Dir: dir}, "--in-place=old_*", "s/two/2/", "b.txt")
	if r.Code != 0 || testutil.ReadFile(t, filepath.Join(dir, "old_b.txt")) != "1\r\ntwo\r\n" ||
		testutil.ReadFile(t, filepath.Join(dir, "b.txt")) != "1\r\n2\r\n" {
		t.Errorf("--in-place=old_*: code %d %q", r.Code, r.Stderr)
	}

	// multiple files are separate: line numbers and $ restart
	testutil.WriteFile(t, dir, "m1.txt", "a\nb\n")
	testutil.WriteFile(t, dir, "m2.txt", "c\nd\n")
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-i", "-e", "1s/^/>/", "-e", "$s/$/</", "m1.txt", "m2.txt")
	if r.Code != 0 || testutil.ReadFile(t, filepath.Join(dir, "m1.txt")) != ">a\nb<\n" ||
		testutil.ReadFile(t, filepath.Join(dir, "m2.txt")) != ">c\nd<\n" {
		t.Errorf("-i multiple: %d %q %q %q", r.Code, r.Stderr,
			testutil.ReadFile(t, filepath.Join(dir, "m1.txt")), testutil.ReadFile(t, filepath.Join(dir, "m2.txt")))
	}

	// -n -i keeps only printed lines; w /dev/stdout goes to the terminal
	testutil.WriteFile(t, dir, "n.txt", "a\nb\nc\n")
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-n", "-i", "/b/p;/c/w /dev/stdout", "n.txt")
	if r.Stdout != "c\n" || testutil.ReadFile(t, filepath.Join(dir, "n.txt")) != "b\n" {
		t.Errorf("-n -i: stdout %q file %q", r.Stdout, testutil.ReadFile(t, filepath.Join(dir, "n.txt")))
	}

	// missing file: error, other files still edited, exit 2
	testutil.WriteFile(t, dir, "c.txt", "x\n")
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-i", "s/x/y/", "nofile", "c.txt")
	if r.Code != 2 || !strings.Contains(r.Stderr, "sed: can't read nofile: No such file or directory") ||
		testutil.ReadFile(t, filepath.Join(dir, "c.txt")) != "y\n" {
		t.Errorf("-i missing: %d %q", r.Code, r.Stderr)
	}

	// q stops: the file keeps only the output so far, later files untouched
	testutil.WriteFile(t, dir, "q1.txt", "1\n2\n3\n")
	testutil.WriteFile(t, dir, "q2.txt", "x\n")
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-i", "2q", "q1.txt", "q2.txt")
	if r.Code != 0 || testutil.ReadFile(t, filepath.Join(dir, "q1.txt")) != "1\n2\n" ||
		testutil.ReadFile(t, filepath.Join(dir, "q2.txt")) != "x\n" {
		t.Errorf("-i q: %d %q", r.Code, testutil.ReadFile(t, filepath.Join(dir, "q1.txt")))
	}

	// no trailing newline preserved
	testutil.WriteFile(t, dir, "e.txt", "abc")
	bin.Run(t, testutil.Opts{Dir: dir}, "-i", "s/b/B/", "e.txt")
	if got := testutil.ReadFile(t, filepath.Join(dir, "e.txt")); got != "aBc" {
		t.Errorf("noeol in-place = %q", got)
	}

	// read-only bit kept
	ro := testutil.WriteFile(t, dir, "ro.txt", "a\n")
	if err := os.Chmod(ro, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(ro, 0o644) })
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-i", "s/a/b/", "ro.txt")
	fi, err := os.Stat(ro)
	if r.Code != 0 || err != nil || fi.Mode().Perm()&0o200 != 0 || testutil.ReadFile(t, ro) != "b\n" {
		t.Errorf("read-only in-place: code %d %q, err %v, content %q", r.Code, r.Stderr, err, testutil.ReadFile(t, ro))
	}

	// directory operand
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-i", "p", "bak")
	if r.Code != 4 || !strings.Contains(r.Stderr, "couldn't edit bak: not a regular file") {
		t.Errorf("-i dir: %d %q", r.Code, r.Stderr)
	}
}

func assertNoTemp(t *testing.T, dir string, keep ...string) {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), "sed") && !e.IsDir() {
			t.Errorf("leftover temp file %s", e.Name())
		}
	}
}

// ---- unit tests ----

func TestTranslateRegex(t *testing.T) {
	cases := []struct {
		in   string
		ere  bool
		want string
	}{
		{`abc`, false, `abc`},
		{`a\(b\)c`, false, `a(b)c`},
		{`a(b)c`, false, `a\(b\)c`},
		{`a\{2,3\}`, false, `a{2,3}`},
		{`a\{,3\}`, false, `a{0,3}`},
		{`a{2}`, false, `a\{2\}`},
		{`a\+b\?`, false, `a+b?`},
		{`a+b?`, false, `a\+b\?`},
		{`a\|b`, false, `a|b`},
		{`a|b`, false, `a\|b`},
		{`*a`, false, `\*a`},
		{`^*`, false, `^\*`},
		{`\(*\)`, false, `(\*)`},
		{`a**`, false, `(?:a*)*`},
		{`\(ab\)*`, false, `(ab)*`},
		{`a^b$c`, false, `a\^b\$c`},
		{`^a$`, false, `^a$`},
		{`\(^a$\)`, false, `(^a$)`},
		{`.`, false, `.`},
		{`\.`, false, `\.`},
		{`\n\t`, false, `\n\t`},
		{`\w\W\s\S`, false, `\w\W\s\S`},
		{`\<a\>`, false, `\ba\b`},
		{"\\`a\\'", false, `\Aa\z`},
		{`[abc]`, false, `[abc]`},
		{`[^a-z]`, false, `[^a-z]`},
		{`[]a]`, false, `[\]a]`},
		{`[^]a]`, false, `[^\]a]`},
		{`[[:alpha:]_]`, false, `[[:alpha:]_]`},
		{`[.*^$[]`, false, `[.*\^$\[]`},
		{`[\n]`, false, `[\n]`},
		{`[\.]`, false, `[\\.]`},
		{`[[=a=]]`, false, `[a]`},
		{`(a|b)+`, true, `(a|b)+`},
		{`\(a\)`, true, `\(a\)`},
		{`a{2}`, true, `a{2}`},
		{`a{x`, true, `a\{x`},
		{`a^b`, true, `a^b`},
		{`*a`, true, `\*a`},
		{`a+?`, true, `(?:a+)?`},
		{`\x41`, false, `A`},
		{`\o101\d65`, false, `AA`},
		{`\cA`, false, "\x01"},
		{`\/`, false, `/`},
	}
	for _, c := range cases {
		got, err := translateRegex(c.in, c.ere)
		if err != nil || got != c.want {
			t.Errorf("translateRegex(%q, ere=%v) = %q, %v; want %q", c.in, c.ere, got, err, c.want)
		}
	}
	errs := []struct {
		in   string
		ere  bool
		want string
	}{
		{`\(a\)\1`, false, "backreferences in regex are not supported"},
		{`(a)\2`, true, "backreferences in regex are not supported"},
		{`\(a`, false, `Unmatched ( or \(`},
		{`a\)`, false, `Unmatched ) or \)`},
		{`(a`, true, `Unmatched ( or \(`},
		{`[a`, false, "Unmatched [, [^, [:, [., or [="},
		{`[[:nope:]]`, false, "Invalid character class name"},
		{`a\{1`, false, `Invalid content of \{\}`},
		{`a\{3,1\}`, false, `Invalid content of \{\}`},
		{`\{1\}`, false, "Invalid preceding regular expression"},
		{`a\`, false, "Trailing backslash"},
	}
	for _, c := range errs {
		_, err := translateRegex(c.in, c.ere)
		if err == nil || err.Error() != c.want {
			t.Errorf("translateRegex(%q, ere=%v) error = %v; want %q", c.in, c.ere, err, c.want)
		}
	}
}

func TestCompileRegexLongest(t *testing.T) {
	re, err := compileRegex(`x*\(a\|ab\)`, false, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := re.FindString("xabc"); got != "xab" {
		t.Errorf("leftmost-longest match = %q, want xab", got)
	}
	re, _ = compileRegex(`ABC`, false, true, false)
	if !re.MatchString("abc") {
		t.Error("icase did not match")
	}
	re, _ = compileRegex(`^b`, false, false, true)
	if !re.MatchString("a\nb") {
		t.Error("multiline did not match")
	}
}

func noW(string) (*output, error) { return &output{}, nil }

func TestParseScript(t *testing.T) {
	prog, perr := parseScript("1,/x/!{s/a/b/2gp;y/ab/cd/};$q5;:l;bl;3~2a\\\nfoo\\\nbar\n/re/I,+3c text", false, noW)
	if perr != nil {
		t.Fatalf("parse error: %+v", *perr)
	}
	names := ""
	for _, c := range prog {
		names += string(c.name)
	}
	if names != "{sy}q:bac" {
		t.Fatalf("commands = %q", names)
	}
	blk := prog[0]
	if blk.a1.kind != addrLine || blk.a1.n != 1 || blk.a2.kind != addrRegex || !blk.negate || blk.blockEnd != 3 {
		t.Errorf("block = %+v", blk)
	}
	s := prog[1]
	if !s.global || !s.sprint || s.occur != 2 || len(s.repl) != 1 || s.repl[0].lit != "b" {
		t.Errorf("s = %+v", s)
	}
	if prog[2].ymap['a'] != 'c' || prog[2].ymap['b'] != 'd' {
		t.Errorf("y map = %v", prog[2].ymap)
	}
	if q := prog[4]; q.a1.kind != addrLast || q.num != 5 || !q.hasNum {
		t.Errorf("q = %+v", q)
	}
	if b := prog[6]; b.jump != 5 {
		t.Errorf("b jump = %d", b.jump)
	}
	if ap := prog[7]; ap.text != "foo\nbar\n" || ap.a1.kind != addrStep || ap.a1.n != 3 || ap.a1.step != 2 {
		t.Errorf("a = %+v", ap)
	}
	if c := prog[8]; c.text != "text\n" || c.a2.kind != addrPlus || c.a2.n != 3 || !c.a1.re.re.MatchString("RE") {
		t.Errorf("c = %+v", c)
	}

	prog, _ = parseScript(`s/\(x\)\(y\)/[\2&\1]\n\U\E/`, false, noW)
	repl := prog[0].repl
	if len(repl) != 7 || repl[1].kind != replGroup || repl[1].group != 2 || repl[2].group != 0 ||
		repl[5].kind != replCase || repl[5].op != 'U' || repl[4].lit != "]\n" {
		t.Errorf("replacement parts = %+v", repl)
	}

	errs := map[string]parseError{
		"s/a/b":     {5, "unterminated `s' command"},
		"k":         {1, "unknown command: `k'"},
		"s/a/b/q":   {7, "unknown option to `s'"},
		"bx":        {-1, "can't find label for jump to `x'"},
		"{":         {0, "unmatched `{'"},
		"p;}":       {3, "unexpected `}'"},
		"2,":        {2, "unexpected `,'"},
		"/a/{p} x":  {8, "extra characters after command"},
		":a\n:a":    {5, "duplicate label `a'"},
		"y/a/bc/":   {7, "strings for `y' command are different lengths"},
		"s/x/\\2/":  {7, "invalid reference \\2 on `s' command's RHS"},
		"/a/,/b/:x": {8, ": doesn't want any addresses"},
	}
	for src, want := range errs {
		_, perr := parseScript(src, false, noW)
		if want.msg == "" {
			if perr != nil {
				t.Errorf("parse %q: unexpected error %+v", src, *perr)
			}
			continue
		}
		if perr == nil || *perr != want {
			t.Errorf("parse %q = %+v, want %+v", src, perr, want)
		}
	}
}

func TestLocation(t *testing.T) {
	pieces := []scriptPiece{{text: "p", expr: 1}, {text: "s/a/b", expr: 2}, {text: "x\nk", file: "f.sed"}}
	cases := map[int]string{
		-1: "",
		0:  "file f.sed line 2: ",
		1:  "-e expression #1, char 1: ",
		2:  "-e expression #1, char 1: ", // the joining newline
		7:  "-e expression #2, char 5: ",
		10: "file f.sed line 1: ",
		11: "file f.sed line 2: ",
		9:  "file f.sed line 1: ",
	}
	for pos, want := range cases {
		if got := location(pieces, pos); got != want {
			t.Errorf("location(%d) = %q, want %q", pos, got, want)
		}
	}
}

func TestBackupName(t *testing.T) {
	sep := string(filepath.Separator)
	cases := []struct{ name, suffix, want string }{
		{"a.txt", ".bak", "a.txt.bak"},
		{filepath.Join("d", "a.txt"), "~", filepath.Join("d", "a.txt~")},
		{filepath.Join("d", "a.txt"), "old_*", filepath.Join("d", "old_a.txt")},
		{filepath.Join("d", "a.txt"), "bak/*", "bak" + sep + "a.txt"},
		{"a.txt", "*.orig", "a.txt.orig"},
	}
	for _, c := range cases {
		if got := backupName(c.name, c.suffix); got != c.want {
			t.Errorf("backupName(%q, %q) = %q, want %q", c.name, c.suffix, got, c.want)
		}
	}
}
