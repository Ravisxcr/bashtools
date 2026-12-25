package main

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
)

// errBackref is returned for \1..\9 inside a regex: Go's RE2 engine cannot
// match backreferences, and silently treating them as something else would
// give wrong results.
var errBackref = errors.New("backreferences in regex are not supported")

var posixClasses = map[string]bool{
	"alpha": true, "digit": true, "alnum": true, "upper": true, "lower": true,
	"space": true, "blank": true, "punct": true, "print": true, "graph": true,
	"cntrl": true, "xdigit": true,
}

// compileRegex translates a sed regex and compiles it with POSIX
// leftmost-longest semantics. As in GNU sed, '.' matches a newline inside
// the pattern space; ^ and $ match only at its ends unless multiline is set.
func compileRegex(pat string, ere, icase, multiline bool) (*regexp.Regexp, error) {
	goPat, err := translateRegex(pat, ere)
	if err != nil {
		return nil, err
	}
	flags := "s"
	if icase {
		flags += "i"
	}
	if multiline {
		flags += "m"
	}
	re, err := regexp.Compile("(?" + flags + ")" + goPat)
	if err != nil {
		msg := strings.TrimPrefix(err.Error(), "error parsing regexp: ")
		return nil, errors.New(msg)
	}
	re.Longest()
	return re, nil
}

// translateRegex converts a POSIX basic (ere=false) or extended regular
// expression, as GNU sed understands it, into Go regexp syntax.
//
// In a BRE, \( \) \{ \} \+ \? \| are operators and the bare characters are
// literals; in an ERE it is the other way round. A '*' (or other repetition)
// with nothing to repeat is literal. GNU escapes \n \t \w \W \s \S \b \B are
// kept, \< and \> become \b, \` and \' become \A and \z.
func translateRegex(pat string, ere bool) (string, error) {
	var out []byte
	var groups []int // output offsets of open groups
	atom := -1       // output offset where the last atom starts; -1 = none
	quantified := false
	n := len(pat)

	emitAtom := func(s string) {
		atom = len(out)
		quantified = false
		out = append(out, s...)
	}
	emitLiteral := func(c byte) {
		if c == '\n' {
			emitAtom(`\n`)
			return
		}
		emitAtom(regexp.QuoteMeta(string([]byte{c})))
	}
	// quant applies a repetition operator to the previous atom.
	quant := func(q string, lit byte) {
		if atom < 0 {
			if lit != 0 {
				emitLiteral(lit)
			} else {
				emitAtom(regexp.QuoteMeta(q))
			}
			return
		}
		if quantified {
			// a** and the like: Go rejects nested repetition, so group first.
			wrapped := append([]byte("(?:"), out[atom:]...)
			wrapped = append(wrapped, ')')
			out = append(out[:atom], wrapped...)
		}
		out = append(out, q...)
		quantified = true
	}
	openGroup := func() {
		groups = append(groups, len(out))
		out = append(out, '(')
		atom = -1
	}
	closeGroup := func() error {
		if len(groups) == 0 {
			return errors.New(`Unmatched ) or \)`)
		}
		start := groups[len(groups)-1]
		groups = groups[:len(groups)-1]
		out = append(out, ')')
		atom = start
		quantified = false
		return nil
	}
	alternate := func() {
		out = append(out, '|')
		atom = -1
	}
	// interval parses "m,n}" (ERE) or "m,n\}" (BRE) starting at i.
	interval := func(i int) (string, int, bool) {
		j := i
		for j < n && pat[j] >= '0' && pat[j] <= '9' {
			j++
		}
		lo := pat[i:j]
		hi, comma := "", false
		if j < n && pat[j] == ',' {
			comma = true
			j++
			k := j
			for j < n && pat[j] >= '0' && pat[j] <= '9' {
				j++
			}
			hi = pat[k:j]
		}
		if ere {
			if j >= n || pat[j] != '}' {
				return "", 0, false
			}
			j++
		} else {
			if j+1 >= n || pat[j] != '\\' || pat[j+1] != '}' {
				return "", 0, false
			}
			j += 2
		}
		if lo == "" && !comma {
			return "", 0, false
		}
		if lo == "" {
			lo = "0"
		}
		if hi != "" {
			a, _ := strconv.Atoi(lo)
			b, _ := strconv.Atoi(hi)
			if a > b {
				return "", 0, false
			}
		}
		q := "{" + lo
		if comma {
			q += "," + hi
		}
		return q + "}", j, true
	}
	// eol reports whether a BRE '$' at i is an anchor.
	eol := func(i int) bool {
		if i == n-1 {
			return true
		}
		return i+2 < n && pat[i+1] == '\\' && (pat[i+2] == ')' || pat[i+2] == '|')
	}

	// afterOpen: at the start of the RE or just after \( or \|, where a BRE
	// '^' is an anchor.
	afterOpen := true
	for i := 0; i < n; i++ {
		c := pat[i]
		bol := afterOpen
		afterOpen = false
		switch c {
		case '\\':
			if i+1 >= n {
				return "", errors.New("Trailing backslash")
			}
			i++
			d := pat[i]
			switch d {
			case '(', ')', '{', '}', '+', '?', '|':
				if ere {
					emitLiteral(d)
					continue
				}
				switch d {
				case '(':
					openGroup()
					afterOpen = true
				case ')':
					if err := closeGroup(); err != nil {
						return "", err
					}
				case '|':
					alternate()
					afterOpen = true
				case '+', '?':
					quant(string(d), d)
				case '{':
					q, j, ok := interval(i + 1)
					if !ok {
						if atom < 0 {
							return "", errors.New("Invalid preceding regular expression")
						}
						return "", errors.New(`Invalid content of \{\}`)
					}
					if atom < 0 {
						return "", errors.New("Invalid preceding regular expression")
					}
					quant(q, 0)
					i = j - 1
				case '}':
					emitLiteral('}')
				}
			case '1', '2', '3', '4', '5', '6', '7', '8', '9':
				return "", errBackref
			case 'n':
				emitAtom(`\n`)
			case 't':
				emitAtom(`\t`)
			case 'r':
				emitAtom(`\r`)
			case 'f':
				emitAtom(`\f`)
			case 'v':
				emitAtom(`\v`)
			case 'a':
				emitAtom(`\x07`)
			case 'w', 'W', 's', 'S':
				emitAtom(`\` + string(d))
			case 'b', 'B':
				out = append(out, '\\', d)
				atom = -1
			case '<', '>':
				out = append(out, `\b`...)
				atom = -1
			case '`':
				out = append(out, `\A`...)
				atom = -1
			case '\'':
				out = append(out, `\z`...)
				atom = -1
			case 'o', 'd', 'x', 'c':
				v, used := numEscape(pat[i+1:], d)
				if used == 0 {
					emitLiteral(d)
				} else {
					emitLiteral(v)
					i += used
				}
			default:
				emitLiteral(d)
			}
		case '[':
			cls, j, err := translateBracket(pat, i)
			if err != nil {
				return "", err
			}
			emitAtom(cls)
			i = j - 1
		case '.':
			emitAtom(".")
		case '*':
			quant("*", '*')
		case '^':
			if ere || bol {
				out = append(out, '^')
				atom = -1
			} else {
				emitLiteral('^')
			}
		case '$':
			if ere || eol(i) {
				out = append(out, '$')
				atom = -1
			} else {
				emitLiteral('$')
			}
		case '(', ')', '|', '+', '?', '{':
			if !ere {
				emitLiteral(c)
				continue
			}
			switch c {
			case '(':
				openGroup()
			case ')':
				if err := closeGroup(); err != nil {
					return "", err
				}
			case '|':
				alternate()
			case '+', '?':
				quant(string(c), c)
			case '{':
				q, j, ok := interval(i + 1)
				if !ok || atom < 0 {
					emitLiteral('{')
					continue
				}
				quant(q, 0)
				i = j - 1
			}
		default:
			emitLiteral(c)
		}
	}
	if len(groups) > 0 {
		return "", errors.New(`Unmatched ( or \(`)
	}
	return string(out), nil
}

// translateBracket converts the bracket expression starting at pat[i] == '['
// and returns the Go class and the index just past the closing ']'.
func translateBracket(pat string, i int) (string, int, error) {
	unmatched := errors.New("Unmatched [, [^, [:, [., or [=")
	n := len(pat)
	b := []byte{'['}
	j := i + 1
	if j < n && pat[j] == '^' {
		b = append(b, '^')
		j++
	}
	lit := func(c byte) {
		switch {
		case c == '\n':
			b = append(b, `\n`...)
		case c == '\t':
			b = append(b, `\t`...)
		case c == '\\' || c == '[' || c == ']' || c == '^':
			b = append(b, '\\', c)
		default:
			b = append(b, c)
		}
	}
	first := true
	for {
		if j >= n {
			return "", 0, unmatched
		}
		c := pat[j]
		if c == ']' && !first {
			j++
			break
		}
		first = false
		if c == '[' && j+1 < n && (pat[j+1] == ':' || pat[j+1] == '=' || pat[j+1] == '.') {
			d := pat[j+1]
			end := strings.Index(pat[j+2:], string(d)+"]")
			if end < 0 {
				return "", 0, unmatched
			}
			name := pat[j+2 : j+2+end]
			j += 2 + end + 2
			if d == ':' {
				if !posixClasses[name] {
					return "", 0, errors.New("Invalid character class name")
				}
				b = append(b, "[:"+name+":]"...)
			} else {
				for k := 0; k < len(name); k++ {
					lit(name[k])
				}
			}
			continue
		}
		if c == '\\' && j+1 < n {
			switch pat[j+1] {
			case 'n':
				lit('\n')
				j += 2
				continue
			case 't':
				lit('\t')
				j += 2
				continue
			case '\\':
				lit('\\')
				j += 2
				continue
			}
		}
		if c == '-' {
			b = append(b, '-')
		} else {
			lit(c)
		}
		j++
	}
	return string(append(b, ']')), j, nil
}

// numEscape decodes the argument of a GNU \oNNN, \dNNN, \xHH or \cX escape
// from the start of s. It returns the byte and how many bytes of s it used
// (0 if s does not start with a valid argument).
func numEscape(s string, kind byte) (byte, int) {
	if kind == 'c' {
		if s == "" {
			return 0, 0
		}
		c := s[0]
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		return c ^ 0x40, 1
	}
	base, max := 8, 3
	switch kind {
	case 'd':
		base = 10
	case 'x':
		base, max = 16, 2
	}
	j := 0
	for j < len(s) && j < max && digitVal(s[j]) < base {
		j++
	}
	if j == 0 {
		return 0, 0
	}
	v, err := strconv.ParseUint(s[:j], base, 16)
	if err != nil || v > 255 {
		// too large for a byte: use one digit fewer
		if j > 1 {
			v, _ = strconv.ParseUint(s[:j-1], base, 16)
			return byte(v), j - 1
		}
		return 0, 0
	}
	return byte(v), j
}

func digitVal(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return 99
}
