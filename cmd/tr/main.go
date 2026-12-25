// tr - translate, squeeze, and/or delete characters (GNU coreutils style).
//
// Like GNU tr, this works on bytes: a multibyte UTF-8 character in a SET is
// treated as its individual bytes. tr reads only standard input. Carriage
// returns get no special treatment; use '\r' in a SET to handle CRLF input.
package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

const usage = `Usage: tr [OPTION]... STRING1 [STRING2]
Translate, squeeze, and/or delete characters from standard input,
writing to standard output.  STRING1 and STRING2 specify arrays of
characters ARRAY1 and ARRAY2 that control the action.

  -c, -C, --complement    use the complement of ARRAY1
  -d, --delete            delete characters in ARRAY1, do not translate
  -s, --squeeze-repeats   replace each sequence of a repeated character
                            that is listed in the last specified ARRAY,
                            with a single occurrence of that character
  -t, --truncate-set1     first truncate ARRAY1 to length of ARRAY2
      --help              display this help and exit
      --version           output version information and exit

ARRAYs are specified as strings of characters.  Most represent themselves.
Interpreted sequences are:

  \NNN            character with octal value NNN (1 to 3 octal digits)
  \\              backslash
  \a              audible BEL
  \b              backspace
  \f              form feed
  \n              new line
  \r              return
  \t              horizontal tab
  \v              vertical tab
  CHAR1-CHAR2     all characters from CHAR1 to CHAR2 in ascending order
  [CHAR*]         in ARRAY2, copies of CHAR until length of ARRAY1
  [CHAR*REPEAT]   REPEAT copies of CHAR, REPEAT octal if starting with 0
  [:alnum:]       all letters and digits
  [:alpha:]       all letters
  [:blank:]       all horizontal whitespace
  [:cntrl:]       all control characters
  [:digit:]       all digits
  [:graph:]       all printable characters, not including space
  [:lower:]       all lower case letters
  [:print:]       all printable characters, including space
  [:punct:]       all punctuation characters
  [:space:]       all horizontal or vertical whitespace
  [:upper:]       all upper case letters
  [:xdigit:]      all hexadecimal digits
  [=CHAR=]        all characters which are equivalent to CHAR

Translation occurs if -d is not given and both STRING1 and STRING2 appear.
-t may be used only when translating.  ARRAY2 is extended to length of
ARRAY1 by repeating its last character as necessary.  Excess characters
of ARRAY2 are ignored.  Character classes expand in unspecified order;
while translating, [:lower:] and [:upper:] may be used in pairs to
specify case conversion.  Squeezing occurs after translation or deletion.
`

type options struct {
	complement, del, squeeze, truncate bool
}

func main() {
	var o options
	var operands []string

	args := os.Args[1:]
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "--":
			operands = append(operands, args...)
			args = nil
		case arg == "-" || !strings.HasPrefix(arg, "-"):
			operands = append(operands, arg)
		case strings.HasPrefix(arg, "--"):
			switch arg {
			case "--complement":
				o.complement = true
			case "--delete":
				o.del = true
			case "--squeeze-repeats":
				o.squeeze = true
			case "--truncate-set1":
				o.truncate = true
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("tr (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			for _, ch := range arg[1:] {
				switch ch {
				case 'c', 'C':
					o.complement = true
				case 'd':
					o.del = true
				case 's':
					o.squeeze = true
				case 't':
					o.truncate = true
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", ch))
				}
			}
		}
	}

	translating := !o.del && len(operands) == 2
	switch {
	case len(operands) == 0:
		fatalUsage("missing operand")
	case o.del && o.squeeze && len(operands) == 1:
		fatalUsage(fmt.Sprintf("missing operand after '%s'\nTwo strings must be given when both deleting and squeezing repeats.", operands[0]))
	case !o.del && !o.squeeze && len(operands) == 1:
		fatalUsage(fmt.Sprintf("missing operand after '%s'\nTwo strings must be given when translating.", operands[0]))
	case o.del && !o.squeeze && len(operands) > 1:
		fatalUsage(fmt.Sprintf("extra operand '%s'\nOnly one string may be given when deleting without squeezing repeats.", operands[1]))
	case len(operands) > 2:
		fatalUsage(fmt.Sprintf("extra operand '%s'", operands[2]))
	}

	set1, err := expandSet(operands[0], false, 0)
	if err != nil {
		fatal(err.Error())
	}
	if o.complement {
		set1 = complementSet(set1)
	}
	var set2 []byte
	if len(operands) == 2 {
		n := 0
		if translating {
			n = len(set1)
		}
		set2, err = expandSet(operands[1], translating, n)
		if err != nil {
			fatal(err.Error())
		}
	}

	var t translator
	if translating {
		if len(set2) == 0 {
			fatal("when not truncating set1, string2 must be non-empty")
		}
		if o.truncate && len(set1) > len(set2) {
			set1 = set1[:len(set2)]
		}
		t.mapping = buildMap(set1, set2)
	}
	if o.del {
		t.del = membership(set1)
	}
	if o.squeeze {
		if len(operands) == 2 {
			t.squeeze = membership(set2)
		} else {
			t.squeeze = membership(set1)
		}
	}

	out := bufio.NewWriterSize(os.Stdout, 64*1024)
	err = t.run(bufio.NewReaderSize(os.Stdin, 64*1024), out)
	if ferr := out.Flush(); err == nil {
		err = ferr
	}
	if err != nil {
		fatal(reason(err))
	}
}

func fatal(msg string) {
	fmt.Fprintf(os.Stderr, "tr: %s\n", msg)
	os.Exit(1)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "tr: %s\nTry 'tr --help' for more information.\n", msg)
	os.Exit(1)
}

func reason(err error) string {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

var classes = map[string]func(c byte) bool{
	"alnum":  func(c byte) bool { return isAlpha(c) || isDigit(c) },
	"alpha":  isAlpha,
	"blank":  func(c byte) bool { return c == ' ' || c == '\t' },
	"cntrl":  func(c byte) bool { return c < 32 || c == 127 },
	"digit":  isDigit,
	"graph":  func(c byte) bool { return c > 32 && c < 127 },
	"lower":  func(c byte) bool { return c >= 'a' && c <= 'z' },
	"print":  func(c byte) bool { return c >= 32 && c < 127 },
	"punct":  func(c byte) bool { return c > 32 && c < 127 && !isAlpha(c) && !isDigit(c) },
	"space":  func(c byte) bool { return c == ' ' || (c >= '\t' && c <= '\r') },
	"upper":  func(c byte) bool { return c >= 'A' && c <= 'Z' },
	"xdigit": func(c byte) bool { return isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') },
}

func isAlpha(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }
func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// unescape decodes one possibly-escaped byte at s[i:], returning the byte,
// the number of input bytes consumed and whether it was escaped.
func unescape(s string, i int) (byte, int, bool) {
	if s[i] != '\\' || i+1 >= len(s) {
		return s[i], 1, false
	}
	c := s[i+1]
	switch c {
	case 'a':
		return '\a', 2, true
	case 'b':
		return '\b', 2, true
	case 'f':
		return '\f', 2, true
	case 'n':
		return '\n', 2, true
	case 'r':
		return '\r', 2, true
	case 't':
		return '\t', 2, true
	case 'v':
		return '\v', 2, true
	}
	if c >= '0' && c <= '7' {
		v, j := 0, i+1
		for j < len(s) && j < i+4 && s[j] >= '0' && s[j] <= '7' && v*8+int(s[j]-'0') <= 255 {
			v = v*8 + int(s[j]-'0')
			j++
		}
		return byte(v), j - i, true
	}
	return c, 2, true
}

// expandSet expands a SET string into its array of bytes. In SET2 when
// translating (isSet2), [c*] fills up to len1 entries.
func expandSet(s string, isSet2 bool, len1 int) ([]byte, error) {
	var out []byte
	fillAt := -1
	var fillChar byte
	for i := 0; i < len(s); {
		if s[i] == '[' && i+1 < len(s) {
			// [:class:]
			if s[i+1] == ':' {
				if end := strings.Index(s[i+2:], ":]"); end >= 0 {
					name := s[i+2 : i+2+end]
					fn, ok := classes[name]
					if !ok {
						return nil, fmt.Errorf("invalid character class '%s'", name)
					}
					for c := 0; c < 256; c++ {
						if fn(byte(c)) {
							out = append(out, byte(c))
						}
					}
					i += 2 + end + 2
					continue
				}
			}
			// [=c=]
			if s[i+1] == '=' {
				c, n, _ := unescape(s, i+2)
				if strings.HasPrefix(s[i+2+n:], "=]") {
					out = append(out, c)
					i += 2 + n + 2
					continue
				}
			}
			// [c*] and [c*n]
			if c, n, _ := unescape(s, i+1); i+1+n < len(s) && s[i+1+n] == '*' {
				rest := s[i+1+n+1:]
				if end := strings.IndexByte(rest, ']'); end >= 0 && strings.Trim(rest[:end], "0123456789") == "" {
					if !isSet2 {
						return nil, fmt.Errorf("the [c*] repeat construct may not appear in string1")
					}
					num := rest[:end]
					if num == "" || strings.Trim(num, "0") == "" {
						if fillAt >= 0 {
							return nil, fmt.Errorf("only one [c*] repeat construct may appear in string2")
						}
						fillAt, fillChar = len(out), c
					} else {
						base := 10
						if num[0] == '0' {
							base = 8
						}
						v, err := strconv.ParseInt(num, base, 32)
						if err != nil {
							return nil, fmt.Errorf("invalid repeat count '%s' in [c*n] construct", num)
						}
						for k := int64(0); k < v; k++ {
							out = append(out, c)
						}
					}
					i += 1 + n + 1 + end + 1
					continue
				}
			}
		}
		c, n, _ := unescape(s, i)
		// range c-d
		if i+n+1 < len(s) && s[i+n] == '-' {
			d, m, _ := unescape(s, i+n+1)
			if d < c {
				return nil, fmt.Errorf("range-endpoints of '%s' are in reverse collating sequence order", s[i:i+n+1+m])
			}
			for x := int(c); x <= int(d); x++ {
				out = append(out, byte(x))
			}
			i += n + 1 + m
			continue
		}
		out = append(out, c)
		i += n
	}
	if fillAt >= 0 {
		k := len1 - len(out)
		if k < 0 {
			k = 0
		}
		fill := make([]byte, k)
		for j := range fill {
			fill[j] = fillChar
		}
		out = append(out[:fillAt], append(fill, out[fillAt:]...)...)
	}
	return out, nil
}

// complementSet returns all bytes not in set, ascending.
func complementSet(set []byte) []byte {
	in := membership(set)
	var out []byte
	for c := 0; c < 256; c++ {
		if !in[c] {
			out = append(out, byte(c))
		}
	}
	return out
}

func membership(set []byte) *[256]bool {
	var m [256]bool
	for _, c := range set {
		m[c] = true
	}
	return &m
}

// buildMap maps set1[i] to set2[i], padding set2 with its last byte. When a
// byte appears more than once in set1, the last mapping wins (as in GNU).
func buildMap(set1, set2 []byte) *[256]byte {
	var m [256]byte
	for c := range m {
		m[c] = byte(c)
	}
	for i, c := range set1 {
		if i < len(set2) {
			m[c] = set2[i]
		} else {
			m[c] = set2[len(set2)-1]
		}
	}
	return &m
}

type translator struct {
	mapping *[256]byte
	del     *[256]bool
	squeeze *[256]bool
}

func (t *translator) run(r io.Reader, w *bufio.Writer) error {
	buf := make([]byte, 64*1024)
	last, haveLast := byte(0), false
	for {
		n, err := r.Read(buf)
		for _, c := range buf[:n] {
			if t.del != nil && t.del[c] {
				continue
			}
			if t.mapping != nil {
				c = t.mapping[c]
			}
			if t.squeeze != nil && haveLast && c == last && t.squeeze[c] {
				continue
			}
			last, haveLast = c, true
			w.WriteByte(c)
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
