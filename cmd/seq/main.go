// seq - print a sequence of numbers (GNU coreutils style).
package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"syscall"
)

const usage = `Usage: seq [OPTION]... LAST
  or:  seq [OPTION]... FIRST LAST
  or:  seq [OPTION]... FIRST INCREMENT LAST
Print numbers from FIRST to LAST, in steps of INCREMENT.

  -f, --format=FORMAT      use printf style floating-point FORMAT
  -s, --separator=STRING   use STRING to separate numbers (default: \n)
  -w, --equal-width        equalize width by padding with leading zeroes
      --help               display this help and exit
      --version            output version information and exit

If FIRST or INCREMENT is omitted, it defaults to 1.  That is, an
omitted INCREMENT defaults to 1 even when LAST is smaller than FIRST.
The sequence of numbers ends when the sum of the current number and
INCREMENT would become greater than LAST.
FIRST, INCREMENT, and LAST are interpreted as floating point values.
INCREMENT is usually positive if FIRST is smaller than LAST, and
INCREMENT is usually negative if FIRST is greater than LAST.
INCREMENT must not be 0; none of FIRST, INCREMENT and LAST may be NaN.
FORMAT must be suitable for printing one argument of type 'double';
it defaults to %.PRECf if FIRST, INCREMENT, and LAST are all fixed point
decimal numbers with maximum precision PREC, and to %g otherwise.

FORMAT accepts one of the conversions %a %A %e %E %f %F %g %G with the
flags -+ #0' (the ' grouping flag is accepted and ignored), a width and a
precision; %% is a literal percent sign.  Values are double precision
(not long double); integer-only sequences are computed exactly with 64-bit
integers.
`

// operand is a parsed numeric argument. prec is the number of fraction
// digits it implies (1.25e1 -> 1, 1e-2 -> 2), or -1 when that is not
// meaningful (hex floats, inf).
type operand struct {
	v     float64
	prec  int
	isInt bool // plain integer literal (no '.', exponent or hex)
	text  string
}

func main() {
	var (
		format    string
		hasFormat bool
		sep       = "\n"
		width     bool
		operands  []string
	)

	args := os.Args[1:]
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case isNegNumber(arg):
			// Like GNU seq, a negative number ends option processing.
			operands = append(operands, arg)
			operands = append(operands, args...)
			args = nil
		case arg == "--":
			operands = append(operands, args...)
			args = nil
		case arg == "-" || !strings.HasPrefix(arg, "-"):
			operands = append(operands, arg)
		case strings.HasPrefix(arg, "--"):
			name, val, hasVal := strings.Cut(arg, "=")
			needVal := func() string {
				if hasVal {
					return val
				}
				if len(args) == 0 {
					fatalUsage(fmt.Sprintf("option '%s' requires an argument", name))
				}
				v := args[0]
				args = args[1:]
				return v
			}
			switch name {
			case "--format":
				format, hasFormat = needVal(), true
			case "--separator":
				sep = needVal()
			case "--equal-width":
				width = true
			case "--help":
				io.WriteString(os.Stdout, usage)
				return
			case "--version":
				fmt.Println("seq (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			short := arg[1:]
			for i := 0; i < len(short); i++ {
				ch := short[i]
				switch ch {
				case 'w':
					width = true
				case 'f', 's':
					val := short[i+1:]
					if val == "" {
						if len(args) == 0 {
							fatalUsage(fmt.Sprintf("option requires an argument -- '%c'", ch))
						}
						val = args[0]
						args = args[1:]
					}
					if ch == 'f' {
						format, hasFormat = val, true
					} else {
						sep = val
					}
					i = len(short)
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", ch))
				}
			}
		}
	}

	switch {
	case len(operands) == 0:
		fatalUsage("missing operand")
	case len(operands) > 3:
		fatalUsage(fmt.Sprintf("extra operand '%s'", operands[3]))
	}
	if hasFormat && width {
		fatalUsage("format string may not be specified when printing equal width strings")
	}

	nums := make([]operand, len(operands))
	for i, s := range operands {
		n, err := parseOperand(s)
		if err != nil {
			fatalUsage(err.Error())
		}
		nums[i] = n
	}
	first, inc, last := operand{v: 1, prec: 0, isInt: true, text: "1"}, operand{v: 1, prec: 0, isInt: true, text: "1"}, nums[len(nums)-1]
	if len(nums) >= 2 {
		first = nums[0]
	}
	if len(nums) == 3 {
		inc = nums[1]
		if inc.v == 0 {
			fatalUsage(fmt.Sprintf("invalid Zero increment value: '%s'", inc.text))
		}
	}

	var f *spec
	if hasFormat {
		var err error
		if f, err = parseFormat(format); err != nil {
			fmt.Fprintf(os.Stderr, "seq: %v\n", err)
			os.Exit(1)
		}
	}

	out := bufio.NewWriterSize(stdoutWriter{}, 64*1024)
	defer out.Flush()

	if f == nil && first.isInt && inc.isInt && last.isInt {
		if a, err1 := strconv.ParseInt(first.text, 10, 64); err1 == nil {
			if b, err2 := strconv.ParseInt(inc.text, 10, 64); err2 == nil {
				if c, err3 := strconv.ParseInt(last.text, 10, 64); err3 == nil {
					w := 0
					if width {
						w = max(len(strconv.FormatInt(a, 10)), len(strconv.FormatInt(c, 10)))
					}
					seqInt(out, a, b, c, sep, w)
					return
				}
			}
		}
	}

	if f == nil {
		f = defaultFormat(first, inc, last, width)
	}
	seqFloat(out, first.v, inc.v, last.v, sep, f)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "seq: %s\nTry 'seq --help' for more information.\n", msg)
	os.Exit(1)
}

func isNegNumber(s string) bool {
	return len(s) >= 2 && s[0] == '-' && (s[1] == '.' || s[1] >= '0' && s[1] <= '9')
}

// parseOperand parses a number the way strtold would (decimal, exponent,
// hex float, inf/infinity) and records its precision like GNU seq.
func parseOperand(s string) (operand, error) {
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	bad := fmt.Errorf("invalid floating point argument: '%s'", s)
	if t == "" || strings.Contains(t, "_") {
		return operand{}, bad
	}
	v, err := strconv.ParseFloat(t, 64)
	if err != nil {
		if ne, ok := err.(*strconv.NumError); !ok || ne.Err != strconv.ErrRange {
			return operand{}, bad
		}
	}
	if math.IsNaN(v) {
		return operand{}, fmt.Errorf("invalid 'not-a-number' argument: '%s'", s)
	}
	n := operand{v: v, text: t}
	body := strings.TrimLeft(t, "+-")
	lower := strings.ToLower(body)
	switch {
	case math.IsInf(v, 0), strings.HasPrefix(lower, "0x"):
		n.prec = -1
		return n, nil
	}
	mant, exp, hasExp := strings.Cut(lower, "e")
	if _, frac, ok := strings.Cut(mant, "."); ok {
		n.prec = len(frac)
	}
	if hasExp {
		e, _ := strconv.Atoi(exp)
		if e < 0 {
			n.prec -= e
		} else {
			n.prec -= min(n.prec, e)
		}
	}
	n.isInt = !hasExp && !strings.Contains(mant, ".")
	return n, nil
}

// defaultFormat is %.PRECf (zero padded with -w), or %g when a precision is
// not meaningful.
func defaultFormat(first, inc, last operand, width bool) *spec {
	if first.prec < 0 || inc.prec < 0 || last.prec < 0 {
		return &spec{verb: 'g', prec: -1}
	}
	s := &spec{verb: 'f', prec: max(first.prec, inc.prec)}
	if width {
		s.width = max(len(s.format(first.v)), len(s.format(last.v)))
		s.zero = true
	}
	return s
}

func seqInt(out *bufio.Writer, first, inc, last int64, sep string, width int) {
	buf := make([]byte, 0, 32)
	for x := first; inc > 0 && x <= last || inc < 0 && x >= last; {
		if x != first {
			out.WriteString(sep)
		}
		buf = strconv.AppendInt(buf[:0], x, 10)
		if pad := width - len(buf); pad > 0 {
			if x < 0 {
				out.WriteByte('-')
				buf = buf[1:]
			}
			out.WriteString(strings.Repeat("0", pad))
		}
		out.Write(buf)
		next := x + inc
		if (inc > 0) != (next > x) { // would overflow: last reached
			break
		}
		x = next
		if !(inc > 0 && x <= last || inc < 0 && x >= last) {
			break
		}
	}
	if inc > 0 && first <= last || inc < 0 && first >= last {
		out.WriteString("\n")
	}
}

// seqFloat prints first + i*inc (computed fresh each step so error does not
// accumulate) until it passes last. A value past last by no more than
// floating-point noise (as in "seq 0.1 0.1 0.3") still counts as last.
func seqFloat(out *bufio.Writer, first, inc, last float64, sep string, f *spec) {
	slack := math.Abs(inc) * 1e-9
	past := func(x float64) bool {
		if inc > 0 {
			return x > last+slack
		}
		return x < last-slack
	}
	if past(first) {
		return
	}
	for i := 0; ; i++ {
		x := first + float64(i)*inc
		if i > 0 && past(x) {
			break
		}
		if i > 0 {
			out.WriteString(sep)
		}
		out.WriteString(f.format(x))
		if math.IsInf(x, 0) {
			break // an infinite FIRST or INCREMENT: print once, not forever
		}
	}
	out.WriteString("\n")
}

// spec is one parsed printf floating-point conversion plus surrounding text.
type spec struct {
	prefix, suffix                string
	minus, plus, space, zero, alt bool
	width                         int
	prec                          int // -1 = default
	verb                          byte
}

// parseFormat validates FORMAT: exactly one floating-point directive.
func parseFormat(format string) (*spec, error) {
	s := &spec{prec: -1}
	var text strings.Builder
	found := false
	for i := 0; i < len(format); i++ {
		c := format[i]
		if c != '%' {
			text.WriteByte(c)
			continue
		}
		if i+1 < len(format) && format[i+1] == '%' {
			text.WriteByte('%')
			i++
			continue
		}
		if found {
			return nil, fmt.Errorf("format '%s' has too many %% directives", format)
		}
		found = true
		s.prefix = text.String()
		text.Reset()
		j := i + 1
	flags:
		for ; j < len(format); j++ {
			switch format[j] {
			case '-':
				s.minus = true
			case '+':
				s.plus = true
			case ' ':
				s.space = true
			case '0':
				s.zero = true
			case '#':
				s.alt = true
			case '\'':
			default:
				break flags
			}
		}
		for ; j < len(format) && format[j] >= '0' && format[j] <= '9'; j++ {
			s.width = s.width*10 + int(format[j]-'0')
		}
		if j < len(format) && format[j] == '.' {
			j++
			s.prec = 0
			for ; j < len(format) && format[j] >= '0' && format[j] <= '9'; j++ {
				s.prec = s.prec*10 + int(format[j]-'0')
			}
		}
		if j < len(format) && format[j] == 'L' {
			j++
		}
		if j >= len(format) {
			return nil, fmt.Errorf("format '%s' ends in %%", format)
		}
		switch v := format[j]; v {
		case 'a', 'A', 'e', 'E', 'f', 'F', 'g', 'G':
			s.verb = v
		default:
			return nil, fmt.Errorf("format '%s' has unknown %%%c directive", format, v)
		}
		i = j
	}
	if !found {
		return nil, fmt.Errorf("format '%s' has no %% directive", format)
	}
	s.suffix = text.String()
	return s, nil
}

// format renders v like C printf would with this conversion.
func (s *spec) format(v float64) string {
	return s.prefix + s.number(v) + s.suffix
}

func (s *spec) number(v float64) string {
	upper := s.verb >= 'A' && s.verb <= 'Z'
	sign := ""
	switch {
	case math.Signbit(v):
		sign = "-"
	case s.plus:
		sign = "+"
	case s.space:
		sign = " "
	}
	a := math.Abs(v)
	var body string
	finite := !math.IsInf(a, 0) && !math.IsNaN(a)
	if !finite {
		body = "inf"
		if math.IsNaN(a) {
			body = "nan"
		}
	} else {
		body = s.body(a)
	}
	if upper {
		body = strings.ToUpper(body)
	}
	prefixLen := 0
	if finite && (s.verb == 'a' || s.verb == 'A') {
		prefixLen = 2 // keep "0x" before zero padding
	}
	pad := s.width - len(sign) - len(body)
	if pad <= 0 {
		return sign + body
	}
	switch {
	case s.minus:
		return sign + body + strings.Repeat(" ", pad)
	case s.zero && finite:
		return sign + body[:prefixLen] + strings.Repeat("0", pad) + body[prefixLen:]
	}
	return strings.Repeat(" ", pad) + sign + body
}

// body formats a finite non-negative value without sign or padding.
func (s *spec) body(a float64) string {
	prec := s.prec
	switch s.verb {
	case 'f', 'F':
		if prec < 0 {
			prec = 6
		}
		r := strconv.FormatFloat(a, 'f', prec, 64)
		if s.alt && prec == 0 {
			r += "."
		}
		return r
	case 'e', 'E':
		if prec < 0 {
			prec = 6
		}
		return s.expForm(a, prec)
	case 'a', 'A':
		r := strconv.FormatFloat(a, 'x', prec, 64)
		// Go writes at least two exponent digits; C writes the minimum.
		if k := strings.IndexByte(r, 'p'); k >= 0 {
			e := r[k+2:]
			for len(e) > 1 && e[0] == '0' {
				e = e[1:]
			}
			r = r[:k+2] + e
		}
		return r
	}
	// g, G: C semantics (precision = significant digits, default 6).
	if prec < 0 {
		prec = 6
	}
	if prec == 0 {
		prec = 1
	}
	exp := 0
	if a != 0 {
		e := strconv.FormatFloat(a, 'e', prec-1, 64)
		exp, _ = strconv.Atoi(e[strings.IndexByte(e, 'e')+1:])
	}
	var r string
	if exp < -4 || exp >= prec {
		r = s.expForm(a, prec-1)
		if !s.alt {
			k := strings.IndexByte(r, 'e')
			r = trimZeros(r[:k]) + r[k:]
		}
	} else {
		r = strconv.FormatFloat(a, 'f', prec-1-exp, 64)
		if !s.alt {
			r = trimZeros(r)
		} else if !strings.Contains(r, ".") {
			r += "."
		}
	}
	return r
}

func (s *spec) expForm(a float64, prec int) string {
	r := strconv.FormatFloat(a, 'e', prec, 64)
	if s.alt && prec == 0 {
		k := strings.IndexByte(r, 'e')
		r = r[:k] + "." + r[k:]
	}
	return r
}

// trimZeros removes trailing fraction zeros and a dangling decimal point.
func trimZeros(s string) string {
	if !strings.Contains(s, ".") {
		return s
	}
	s = strings.TrimRight(s, "0")
	return strings.TrimSuffix(s, ".")
}

// stdoutWriter writes to standard output and ends the process when a write
// fails, so an endless sequence stops once the reader goes away. A broken
// pipe exits quietly (as SIGPIPE would on Unix).
type stdoutWriter struct{}

func (stdoutWriter) Write(p []byte) (int, error) {
	n, err := os.Stdout.Write(p)
	if err != nil {
		if isBrokenPipe(err) {
			os.Exit(0)
		}
		fmt.Fprintf(os.Stderr, "seq: write error: %v\n", err)
		os.Exit(1)
	}
	return n, nil
}

// isBrokenPipe reports whether err is ERROR_BROKEN_PIPE (109),
// ERROR_NO_DATA (232) or EPIPE.
func isBrokenPipe(err error) bool {
	var errno syscall.Errno
	return errors.As(err, &errno) && (errno == syscall.EPIPE || errno == 109 || errno == 232)
}
