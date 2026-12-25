package main

import (
	"fmt"
	"strconv"
	"strings"
)

type tokKind int

const (
	tEOF tokKind = iota
	tNewline
	tNumber
	tString
	tRegex
	tName
	tFuncName // name immediately followed by '('
	tBuiltin

	// keywords
	tBegin
	tEnd
	tFunction
	tGetline
	tIf
	tElse
	tWhile
	tFor
	tDo
	tBreak
	tContinue
	tNext
	tNextfile
	tExit
	tReturn
	tDelete
	tIn
	tPrint
	tPrintf

	// punctuation and operators
	tLbrace
	tRbrace
	tLparen
	tRparen
	tLbracket
	tRbracket
	tSemicolon
	tComma
	tAdd
	tSub
	tMul
	tDiv
	tMod
	tPow
	tNot
	tGreater
	tLess
	tGE
	tLE
	tEQ
	tNE
	tMatch
	tNoMatch
	tAnd
	tOr
	tQuestion
	tColon
	tAssign
	tAddAssign
	tSubAssign
	tMulAssign
	tDivAssign
	tModAssign
	tPowAssign
	tIncr
	tDecr
	tDollar
	tAppend // >>
	tPipe
)

var tokNames = map[tokKind]string{
	tEOF: "end of file", tNewline: "newline", tNumber: "number", tString: "string",
	tRegex: "regular expression", tName: "name", tFuncName: "function name", tBuiltin: "builtin function",
	tLbrace: "{", tRbrace: "}", tLparen: "(", tRparen: ")", tLbracket: "[", tRbracket: "]",
	tSemicolon: ";", tComma: ",", tAdd: "+", tSub: "-", tMul: "*", tDiv: "/", tMod: "%",
	tPow: "^", tNot: "!", tGreater: ">", tLess: "<", tGE: ">=", tLE: "<=", tEQ: "==", tNE: "!=",
	tMatch: "~", tNoMatch: "!~", tAnd: "&&", tOr: "||", tQuestion: "?", tColon: ":",
	tAssign: "=", tAddAssign: "+=", tSubAssign: "-=", tMulAssign: "*=", tDivAssign: "/=",
	tModAssign: "%=", tPowAssign: "^=", tIncr: "++", tDecr: "--", tDollar: "$", tAppend: ">>", tPipe: "|",
}

var keywords = map[string]tokKind{
	"BEGIN": tBegin, "END": tEnd, "function": tFunction, "func": tFunction,
	"getline": tGetline, "if": tIf, "else": tElse, "while": tWhile, "for": tFor,
	"do": tDo, "break": tBreak, "continue": tContinue, "next": tNext,
	"nextfile": tNextfile, "exit": tExit, "return": tReturn, "delete": tDelete,
	"in": tIn, "print": tPrint, "printf": tPrintf,
}

var builtinNames = map[string]bool{
	"length": true, "substr": true, "index": true, "split": true, "sub": true,
	"gsub": true, "match": true, "sprintf": true, "sin": true, "cos": true,
	"atan2": true, "exp": true, "log": true, "sqrt": true, "int": true,
	"rand": true, "srand": true, "tolower": true, "toupper": true,
	"system": true, "close": true, "fflush": true,
}

type token struct {
	kind tokKind
	text string  // name, string value, regex source, or raw text
	num  float64 // for tNumber
	pos  int     // byte offset in source
	end  int     // byte offset just past the token
	line int
}

func (t token) String() string {
	switch t.kind {
	case tName, tFuncName, tBuiltin:
		return t.text
	case tNumber:
		return t.text
	case tString:
		return strconv.Quote(t.text)
	case tRegex:
		return "/" + t.text + "/"
	}
	if s, ok := tokNames[t.kind]; ok {
		return s
	}
	for k, v := range keywords {
		if v == t.kind {
			return k
		}
	}
	return fmt.Sprintf("token(%d)", t.kind)
}

// syntaxError is reported as "awk: syntax error at source line N".
type syntaxError struct {
	line    int
	msg     string
	context string
}

func (e *syntaxError) Error() string {
	s := fmt.Sprintf("syntax error at source line %d", e.line)
	if e.msg != "" {
		s += ": " + e.msg
	}
	if e.context != "" {
		s += "\n context is\n\t" + e.context
	}
	return s
}

type lexer struct {
	src  string
	pos  int
	line int
	toks []token
}

// lex tokenizes the whole program. Whether '/' starts a regex or is the
// division operator depends on the previous token.
func lex(src string) ([]token, error) {
	l := &lexer{src: src, line: 1}
	for {
		t, err := l.next()
		if err != nil {
			return nil, err
		}
		t.end = l.pos
		l.toks = append(l.toks, t)
		if t.kind == tEOF {
			return l.toks, nil
		}
	}
}

func (l *lexer) errAt(pos, line int, msg string) error {
	return &syntaxError{line: line, msg: msg, context: contextAt(l.src, pos, pos+1)}
}

// contextAt returns the source line containing [start,end) with the span
// marked by >>> <<<.
func contextAt(src string, start, end int) string {
	if start > len(src) {
		start = len(src)
	}
	if end > len(src) {
		end = len(src)
	}
	if end < start {
		end = start
	}
	ls := strings.LastIndexByte(src[:start], '\n') + 1
	le := strings.IndexByte(src[end:], '\n')
	if le < 0 {
		le = len(src)
	} else {
		le += end
	}
	if end > le {
		end = le
	}
	return strings.TrimRight(src[ls:start]+" >>> "+src[start:end]+" <<< "+src[end:le], "\r")
}

func (l *lexer) prevAllowsDivision() bool {
	if len(l.toks) == 0 {
		return false
	}
	switch l.toks[len(l.toks)-1].kind {
	case tName, tNumber, tString, tRparen, tRbracket, tDollar, tIncr, tDecr, tBuiltin, tRegex:
		return true
	}
	return false
}

func isNameStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func (l *lexer) next() (token, error) {
	// skip blanks, comments and backslash-newline
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		if c == ' ' || c == '\t' || c == '\r' {
			l.pos++
		} else if c == '\\' && l.pos+1 < len(l.src) && l.src[l.pos+1] == '\n' {
			l.pos += 2
			l.line++
		} else if c == '\\' && l.pos+2 < len(l.src) && l.src[l.pos+1] == '\r' && l.src[l.pos+2] == '\n' {
			l.pos += 3
			l.line++
		} else if c == '#' {
			for l.pos < len(l.src) && l.src[l.pos] != '\n' {
				l.pos++
			}
		} else {
			break
		}
	}
	start := l.pos
	tok := token{pos: start, line: l.line}
	if l.pos >= len(l.src) {
		tok.kind = tEOF
		return tok, nil
	}
	c := l.src[l.pos]
	l.pos++
	two := func(next byte, k2, k1 tokKind) tokKind {
		if l.pos < len(l.src) && l.src[l.pos] == next {
			l.pos++
			return k2
		}
		return k1
	}
	switch {
	case c == '\n':
		tok.kind = tNewline
		l.line++
	case isNameStart(c):
		for l.pos < len(l.src) && (isNameStart(l.src[l.pos]) || isDigit(l.src[l.pos])) {
			l.pos++
		}
		name := l.src[start:l.pos]
		tok.text = name
		if k, ok := keywords[name]; ok {
			tok.kind = k
		} else if builtinNames[name] {
			tok.kind = tBuiltin
		} else if l.pos < len(l.src) && l.src[l.pos] == '(' {
			tok.kind = tFuncName
		} else {
			tok.kind = tName
		}
	case isDigit(c) || (c == '.' && l.pos < len(l.src) && isDigit(l.src[l.pos])):
		l.pos = start
		n, end := scanNumberLiteral(l.src, start)
		l.pos = end
		tok.kind = tNumber
		tok.num = n
		tok.text = l.src[start:end]
	case c == '"':
		s, err := l.scanString()
		if err != nil {
			return tok, err
		}
		tok.kind = tString
		tok.text = s
	case c == '/' && !l.prevAllowsDivision():
		re, err := l.scanRegex()
		if err != nil {
			return tok, err
		}
		tok.kind = tRegex
		tok.text = re
	default:
		switch c {
		case '{':
			tok.kind = tLbrace
		case '}':
			tok.kind = tRbrace
		case '(':
			tok.kind = tLparen
		case ')':
			tok.kind = tRparen
		case '[':
			tok.kind = tLbracket
		case ']':
			tok.kind = tRbracket
		case ';':
			tok.kind = tSemicolon
		case ',':
			tok.kind = tComma
		case '?':
			tok.kind = tQuestion
		case ':':
			tok.kind = tColon
		case '~':
			tok.kind = tMatch
		case '$':
			tok.kind = tDollar
		case '+':
			if l.pos < len(l.src) && l.src[l.pos] == '+' {
				l.pos++
				tok.kind = tIncr
			} else {
				tok.kind = two('=', tAddAssign, tAdd)
			}
		case '-':
			if l.pos < len(l.src) && l.src[l.pos] == '-' {
				l.pos++
				tok.kind = tDecr
			} else {
				tok.kind = two('=', tSubAssign, tSub)
			}
		case '*':
			if l.pos < len(l.src) && l.src[l.pos] == '*' {
				l.pos++
				tok.kind = two('=', tPowAssign, tPow)
			} else {
				tok.kind = two('=', tMulAssign, tMul)
			}
		case '/':
			tok.kind = two('=', tDivAssign, tDiv)
		case '%':
			tok.kind = two('=', tModAssign, tMod)
		case '^':
			tok.kind = two('=', tPowAssign, tPow)
		case '=':
			tok.kind = two('=', tEQ, tAssign)
		case '!':
			if l.pos < len(l.src) && l.src[l.pos] == '=' {
				l.pos++
				tok.kind = tNE
			} else {
				tok.kind = two('~', tNoMatch, tNot)
			}
		case '<':
			tok.kind = two('=', tLE, tLess)
		case '>':
			if l.pos < len(l.src) && l.src[l.pos] == '>' {
				l.pos++
				tok.kind = tAppend
			} else {
				tok.kind = two('=', tGE, tGreater)
			}
		case '&':
			if l.pos < len(l.src) && l.src[l.pos] == '&' {
				l.pos++
				tok.kind = tAnd
			} else {
				return tok, l.errAt(start, tok.line, "unexpected character '&'")
			}
		case '|':
			tok.kind = two('|', tOr, tPipe)
		default:
			return tok, l.errAt(start, tok.line, fmt.Sprintf("unexpected character %q", c))
		}
		tok.text = l.src[start:l.pos]
	}
	return tok, nil
}

// scanNumberLiteral scans a numeric constant in program source (decimal,
// with optional fraction and exponent, or 0x hex).
func scanNumberLiteral(s string, i int) (float64, int) {
	start := i
	if i+1 < len(s) && s[i] == '0' && (s[i+1] == 'x' || s[i+1] == 'X') {
		j := i + 2
		for j < len(s) && strings.IndexByte("0123456789abcdefABCDEF", s[j]) >= 0 {
			j++
		}
		if j > i+2 {
			v, err := strconv.ParseUint(s[i+2:j], 16, 64)
			if err == nil {
				return float64(v), j
			}
		}
	}
	for i < len(s) && isDigit(s[i]) {
		i++
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && isDigit(s[i]) {
			i++
		}
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			j++
		}
		if j < len(s) && isDigit(s[j]) {
			for j < len(s) && isDigit(s[j]) {
				j++
			}
			i = j
		}
	}
	v, _ := strconv.ParseFloat(s[start:i], 64)
	return v, i
}

func (l *lexer) scanString() (string, error) {
	var b strings.Builder
	startLine := l.line
	start := l.pos - 1
	for {
		if l.pos >= len(l.src) || l.src[l.pos] == '\n' {
			return "", l.errAt(start, startLine, "non-terminated string")
		}
		c := l.src[l.pos]
		l.pos++
		if c == '"' {
			return b.String(), nil
		}
		if c != '\\' {
			b.WriteByte(c)
			continue
		}
		if l.pos >= len(l.src) {
			return "", l.errAt(start, startLine, "non-terminated string")
		}
		// backslash-newline continues the string
		if l.src[l.pos] == '\n' {
			l.pos++
			l.line++
			continue
		}
		if l.src[l.pos] == '\r' && l.pos+1 < len(l.src) && l.src[l.pos+1] == '\n' {
			l.pos += 2
			l.line++
			continue
		}
		n := unescapeOne(l.src[l.pos:], &b, true)
		l.pos += n
	}
}

// unescapeOne decodes the escape sequence at the start of s (just after a
// backslash), appends the result to b and returns the bytes consumed.
// Unknown escapes keep the backslash when keepUnknown is set, which keeps
// strings like "\." useful as dynamic regular expressions.
func unescapeOne(s string, b *strings.Builder, keepUnknown bool) int {
	if s == "" {
		b.WriteByte('\\')
		return 0
	}
	c := s[0]
	switch c {
	case 'n':
		b.WriteByte('\n')
	case 't':
		b.WriteByte('\t')
	case 'r':
		b.WriteByte('\r')
	case '\\':
		b.WriteByte('\\')
	case '"':
		b.WriteByte('"')
	case '/':
		b.WriteByte('/')
	case 'a':
		b.WriteByte('\a')
	case 'b':
		b.WriteByte('\b')
	case 'f':
		b.WriteByte('\f')
	case 'v':
		b.WriteByte('\v')
	case 'x':
		n, i := 0, 1
		for i < 3 && i < len(s) && isHex(s[i]) {
			n = n*16 + hexVal(s[i])
			i++
		}
		if i == 1 {
			if keepUnknown {
				b.WriteByte('\\')
			}
			b.WriteByte('x')
			return 1
		}
		b.WriteByte(byte(n))
		return i
	case '0', '1', '2', '3', '4', '5', '6', '7':
		n, i := 0, 0
		for i < 3 && i < len(s) && s[i] >= '0' && s[i] <= '7' {
			n = n*8 + int(s[i]-'0')
			i++
		}
		b.WriteByte(byte(n))
		return i
	default:
		if keepUnknown {
			b.WriteByte('\\')
		}
		b.WriteByte(c)
	}
	return 1
}

// unescapeString processes escapes as in a string literal (used for -v
// assignments, operand assignments and -F).
func unescapeString(s string) string {
	if !strings.Contains(s, "\\") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			b.WriteByte(s[i])
			continue
		}
		i++
		if i >= len(s) {
			b.WriteByte('\\')
			break
		}
		i += unescapeOne(s[i:], &b, true) - 1
	}
	return b.String()
}

// scanRegex reads a regex literal body up to the closing unescaped '/'
// (a '/' inside a bracket expression does not end it). Escapes are kept
// for the regex translator, except "\/" which becomes "/".
func (l *lexer) scanRegex() (string, error) {
	var b strings.Builder
	start := l.pos - 1
	inBracket := false
	for {
		if l.pos >= len(l.src) || l.src[l.pos] == '\n' {
			return "", l.errAt(start, l.line, "non-terminated regular expression")
		}
		c := l.src[l.pos]
		l.pos++
		switch {
		case c == '\\' && l.pos < len(l.src):
			if l.src[l.pos] == '/' {
				b.WriteByte('/')
			} else {
				b.WriteByte('\\')
				b.WriteByte(l.src[l.pos])
			}
			l.pos++
		case c == '[' && !inBracket:
			inBracket = true
			b.WriteByte(c)
			// a leading ^ and/or ] are part of the set
			if l.pos < len(l.src) && l.src[l.pos] == '^' {
				b.WriteByte('^')
				l.pos++
			}
			if l.pos < len(l.src) && l.src[l.pos] == ']' {
				b.WriteByte(']')
				l.pos++
			}
		case c == '[' && inBracket && l.pos < len(l.src) && (l.src[l.pos] == ':' || l.src[l.pos] == '.' || l.src[l.pos] == '='):
			// [:class:], [.coll.], [=equiv=]
			delim := l.src[l.pos]
			end := strings.Index(l.src[l.pos+1:], string(delim)+"]")
			b.WriteByte(c)
			if end >= 0 && !strings.Contains(l.src[l.pos+1:l.pos+1+end], "\n") {
				b.WriteString(l.src[l.pos : l.pos+1+end+2])
				l.pos += 1 + end + 2
			}
		case c == ']' && inBracket:
			inBracket = false
			b.WriteByte(c)
		case c == '/' && !inBracket:
			return b.String(), nil
		default:
			b.WriteByte(c)
		}
	}
}

func isHex(c byte) bool {
	return isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func hexVal(c byte) int {
	switch {
	case isDigit(c):
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	}
	return int(c-'A') + 10
}
