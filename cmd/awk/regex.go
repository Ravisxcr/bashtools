package main

import (
	"fmt"
	"regexp"
	"regexp/syntax"
	"strings"
)

// compileRegex translates a POSIX ERE (as written in awk, with awk escape
// sequences) to Go syntax and compiles it with leftmost-longest semantics.
func compileRegex(src string) (*regexp.Regexp, error) {
	goSrc := translateERE(src)
	re, err := regexp.Compile("(?s)" + goSrc)
	if err != nil {
		msg := err.Error()
		if e, ok := err.(*syntax.Error); ok {
			msg = string(e.Code)
		}
		return nil, fmt.Errorf("invalid regular expression /%s/: %s", src, msg)
	}
	re.Longest()
	return re, nil
}

func isOctal(c byte) bool { return c >= '0' && c <= '7' }

// translateERE converts awk ERE syntax to RE2 syntax:
//   - awk escapes (\n \t \/ \" \ooo \b=backspace ...) become literal chars
//   - gawk word operators \y \< \> become \b, \` \' become \A \z
//   - unknown escapes of ordinary characters become the quoted character
//   - a repetition operator with nothing to repeat is literal
//   - '{' that does not start a valid interval is literal
func translateERE(s string) string {
	var b strings.Builder
	atomStart := true // nothing to repeat yet
	writeLit := func(c byte) {
		b.WriteString(regexp.QuoteMeta(string([]byte{c})))
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '\\':
			if i+1 >= len(s) {
				b.WriteString(`\\`)
				atomStart = false
				continue
			}
			i++
			d := s[i]
			switch d {
			case 'n':
				b.WriteString(`\n`)
			case 't':
				b.WriteString(`\t`)
			case 'r':
				b.WriteString(`\r`)
			case 'f':
				b.WriteString(`\f`)
			case 'v':
				b.WriteString(`\v`)
			case 'a':
				b.WriteString(`\x07`)
			case 'b':
				b.WriteString(`\x08`)
			case 'y', '<', '>':
				b.WriteString(`\b`)
			case 'B':
				b.WriteString(`\B`)
			case '`':
				b.WriteString(`\A`)
			case '\'':
				b.WriteString(`\z`)
			case 's', 'S', 'w', 'W':
				b.WriteByte('\\')
				b.WriteByte(d)
			case 'x':
				n, j := 0, i+1
				for j < len(s) && j < i+3 && isHex(s[j]) {
					n = n*16 + hexVal(s[j])
					j++
				}
				if j == i+1 {
					b.WriteByte('x')
				} else {
					i = j - 1
					fmt.Fprintf(&b, `\x{%x}`, n)
				}
			case '0', '1', '2', '3', '4', '5', '6', '7':
				n, j := 0, i
				for j < len(s) && j < i+3 && isOctal(s[j]) {
					n = n*8 + int(s[j]-'0')
					j++
				}
				i = j - 1
				fmt.Fprintf(&b, `\x{%x}`, n&0xff)
			default:
				writeLit(d)
			}
			atomStart = false
		case '[':
			end := bracketEnd(s, i)
			if end < 0 {
				writeLit('[')
			} else {
				b.WriteString(translateBracket(s[i : end+1]))
				i = end
			}
			atomStart = false
		case '*', '+', '?':
			if atomStart {
				writeLit(c)
				atomStart = false
			} else {
				b.WriteByte(c)
				// a second repetition operator (a**) is not valid RE2
				for i+1 < len(s) && (s[i+1] == '*' || s[i+1] == '+' || s[i+1] == '?') {
					i++
				}
			}
		case '{':
			if !atomStart && validInterval(s[i:]) {
				j := strings.IndexByte(s[i:], '}')
				b.WriteString(s[i : i+j+1])
				i += j
			} else {
				writeLit('{')
				atomStart = false
			}
		case '}':
			writeLit('}')
			atomStart = false
		case '(':
			b.WriteByte(c)
			atomStart = true
		case '|':
			b.WriteByte(c)
			atomStart = true
		case '^':
			b.WriteByte(c)
			atomStart = true
		default:
			b.WriteByte(c)
			atomStart = false
		}
	}
	return b.String()
}

func validInterval(s string) bool {
	// s starts with '{'
	j := strings.IndexByte(s, '}')
	if j < 0 {
		return false
	}
	body := s[1:j]
	lo, hi, comma := body, "", false
	if k := strings.IndexByte(body, ','); k >= 0 {
		lo, hi, comma = body[:k], body[k+1:], true
	}
	allDigits := func(t string) bool {
		for i := 0; i < len(t); i++ {
			if !isDigit(t[i]) {
				return false
			}
		}
		return true
	}
	if lo == "" || !allDigits(lo) || !allDigits(hi) {
		return false
	}
	_ = comma
	return len(lo) < 4 && len(hi) < 4
}

// bracketEnd returns the index of the ']' closing the bracket expression
// starting at s[i] == '[', or -1.
func bracketEnd(s string, i int) int {
	j := i + 1
	if j < len(s) && s[j] == '^' {
		j++
	}
	if j < len(s) && s[j] == ']' {
		j++
	}
	for j < len(s) {
		switch {
		case s[j] == '\\' && j+1 < len(s):
			j += 2
			continue
		case s[j] == '[' && j+1 < len(s) && (s[j+1] == ':' || s[j+1] == '.' || s[j+1] == '='):
			end := strings.Index(s[j+2:], string(s[j+1])+"]")
			if end >= 0 {
				j += 2 + end + 2
				continue
			}
		case s[j] == ']':
			return j
		}
		j++
	}
	return -1
}

// translateBracket converts a bracket expression: awk escapes inside are
// decoded, a leading ']' is escaped, character classes pass through.
func translateBracket(s string) string {
	var b strings.Builder
	b.WriteByte('[')
	i := 1
	if i < len(s) && s[i] == '^' {
		b.WriteByte('^')
		i++
	}
	if i < len(s) && s[i] == ']' {
		b.WriteString(`\]`)
		i++
	}
	end := len(s) - 1
	for i < end {
		c := s[i]
		switch {
		case c == '\\' && i+1 < end:
			d := s[i+1]
			i += 2
			switch d {
			case 'n':
				b.WriteString(`\n`)
			case 't':
				b.WriteString(`\t`)
			case 'r':
				b.WriteString(`\r`)
			case 'f':
				b.WriteString(`\f`)
			case 'v':
				b.WriteString(`\v`)
			case 'a':
				b.WriteString(`\x07`)
			case 'b':
				b.WriteString(`\x08`)
			case 's', 'S', 'w', 'W', 'd', 'D':
				b.WriteByte('\\')
				b.WriteByte(d)
			case 'x':
				n, j := 0, i
				for j < end && j < i+2 && isHex(s[j]) {
					n = n*16 + hexVal(s[j])
					j++
				}
				if j == i {
					b.WriteByte('x')
				} else {
					i = j
					fmt.Fprintf(&b, `\x{%x}`, n)
				}
			case '0', '1', '2', '3', '4', '5', '6', '7':
				n, j := 0, i-1
				for j < end && j < i+2 && isOctal(s[j]) {
					n = n*8 + int(s[j]-'0')
					j++
				}
				i = j
				fmt.Fprintf(&b, `\x{%x}`, n&0xff)
			default:
				if isNameStart(d) || isDigit(d) {
					b.WriteByte(d)
				} else {
					b.WriteByte('\\')
					b.WriteByte(d)
				}
			}
		case c == '[' && i+1 < end && (s[i+1] == ':' || s[i+1] == '.' || s[i+1] == '='):
			delim := s[i+1]
			e := strings.Index(s[i+2:], string(delim)+"]")
			if e < 0 {
				b.WriteString(`\[`)
				i++
				continue
			}
			inner := s[i+2 : i+2+e]
			switch delim {
			case ':':
				b.WriteString("[:" + inner + ":]")
			default:
				// collating symbols/equivalence classes: use the literal text
				b.WriteString(regexp.QuoteMeta(inner))
			}
			i += 2 + e + 2
		case c == '[':
			b.WriteString(`\[`)
			i++
		default:
			b.WriteByte(c)
			i++
		}
	}
	b.WriteByte(']')
	return b.String()
}
