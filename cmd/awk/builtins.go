package main

import (
	"fmt"
	"math"
	"math/rand"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func charLen(s string) int {
	if isASCII(s) {
		return len(s)
	}
	return utf8.RuneCountInString(s)
}

// byteOffset converts a 0-based character offset to a byte offset.
func byteOffset(s string, chars int) int {
	if isASCII(s) {
		if chars > len(s) {
			return len(s)
		}
		return chars
	}
	i := 0
	for n := 0; n < chars && i < len(s); n++ {
		_, w := utf8.DecodeRuneInString(s[i:])
		i += w
	}
	return i
}

// roundHalfEven rounds like C's rint in the default rounding mode.
func roundHalfEven(x float64) float64 { return math.RoundToEven(x) }

func (in *interp) builtin(e *BuiltinCall) value {
	args := e.args
	switch e.name {
	case "length":
		if len(args) == 0 {
			return num(float64(charLen(in.getRecord())))
		}
		a := args[0]
		if g, ok := a.(*GroupExpr); ok {
			a = g.e
		}
		if vr, ok := a.(*VarRef); ok {
			c := in.cellOf(vr)
			if c.arr == nil && c.ref != nil && !c.scalar {
				// an untyped parameter that is an array in the caller
				for r := c.ref; r != nil; r = r.ref {
					if r.arr != nil {
						c.arr = r.arr
						break
					}
				}
			}
			if c.arr != nil {
				return num(float64(len(c.arr.m)))
			}
		}
		return num(float64(charLen(in.eval(a).str(in.convfmt))))
	case "substr":
		s := in.eval(args[0]).str(in.convfmt)
		m := in.eval(args[1]).num()
		n := math.Inf(1)
		if len(args) == 3 {
			n = in.eval(args[2]).num()
		}
		return str(substr(s, m, n))
	case "index":
		s := in.eval(args[0]).str(in.convfmt)
		t := in.eval(args[1]).str(in.convfmt)
		k := strings.Index(s, t)
		if k < 0 || t == "" {
			return num(0)
		}
		return num(float64(charLen(s[:k]) + 1))
	case "split":
		return in.split(args)
	case "sub", "gsub":
		return in.sub(args, e.name == "gsub")
	case "match":
		s := in.eval(args[0]).str(in.convfmt)
		re := in.regexOf(args[1])
		loc := re.FindStringIndex(s)
		start, length := 0, -1
		if loc != nil {
			start = charLen(s[:loc[0]]) + 1
			length = charLen(s[loc[0]:loc[1]])
		}
		in.globals[gRSTART].v = num(float64(start))
		in.globals[gRLENGTH].v = num(float64(length))
		return num(float64(start))
	case "sprintf":
		vals := make([]value, len(args))
		for i, a := range args {
			vals[i] = in.eval(a)
		}
		return str(formatPrintf(vals[0].str(in.convfmt), vals[1:], in.convfmt))
	case "sin":
		return num(math.Sin(in.eval(args[0]).num()))
	case "cos":
		return num(math.Cos(in.eval(args[0]).num()))
	case "atan2":
		y := in.eval(args[0]).num()
		return num(math.Atan2(y, in.eval(args[1]).num()))
	case "exp":
		return num(math.Exp(in.eval(args[0]).num()))
	case "log":
		return num(math.Log(in.eval(args[0]).num()))
	case "sqrt":
		return num(math.Sqrt(in.eval(args[0]).num()))
	case "int":
		return num(math.Trunc(in.eval(args[0]).num()))
	case "rand":
		return num(in.rng.Float64())
	case "srand":
		prev := in.seed
		if len(args) == 0 {
			in.seed = float64(time.Now().Unix())
		} else {
			in.seed = in.eval(args[0]).num()
		}
		in.rng = rand.New(rand.NewSource(int64(in.seed)))
		return num(prev)
	case "tolower":
		return str(strings.ToLower(in.eval(args[0]).str(in.convfmt)))
	case "toupper":
		return str(strings.ToUpper(in.eval(args[0]).str(in.convfmt)))
	case "system":
		return num(float64(in.system(in.eval(args[0]).str(in.convfmt))))
	case "close":
		return num(float64(in.closeStream(in.eval(args[0]).str(in.convfmt))))
	case "fflush":
		if len(args) == 0 {
			in.flushAll()
			return num(0)
		}
		name := in.eval(args[0]).str(in.convfmt)
		if st, ok := in.outputs[name]; ok {
			st.w.Flush()
			return num(0)
		}
		if name == "/dev/stdout" {
			in.out.Flush()
			return num(0)
		}
		return num(-1)
	}
	fatalf("unknown function %s", e.name)
	return value{}
}

// substr implements POSIX substr(s, m, n) with rounding and clamping.
func substr(s string, m, n float64) string {
	length := float64(charLen(s))
	if math.IsNaN(m) || math.IsNaN(n) {
		return ""
	}
	start := roundHalfEven(m)
	var end float64
	if math.IsInf(n, 1) {
		end = length + 1
	} else {
		end = start + roundHalfEven(n)
	}
	if start < 1 {
		start = 1
	}
	if end > length+1 {
		end = length + 1
	}
	if end <= start {
		return ""
	}
	b0 := byteOffset(s, int(start)-1)
	b1 := b0 + byteOffset(s[b0:], int(end-start))
	return s[b0:b1]
}

func (in *interp) split(args []Expr) value {
	s := in.eval(args[0]).str(in.convfmt)
	var sp *splitter
	if len(args) == 3 {
		if r, ok := args[2].(*RegexLit); ok {
			sp = &splitter{mode: spRegex, re: r.re}
		} else {
			fs := in.eval(args[2]).str(in.convfmt)
			if fs == " " || fs == "" || len([]rune(fs)) == 1 && fs != "\\" {
				sp = newSplitter(fs, false)
			} else {
				sp = &splitter{mode: spRegex, re: in.dynRegex(fs)}
			}
		}
	} else if in.paragraph {
		sp = in.fsPara
	} else {
		sp = in.fsSplit
	}
	arr := in.arrayOf(args[1].(*VarRef))
	arr.m = map[string]value{}
	n := 0
	sp.split(s, func(f string) {
		n++
		arr.m[strconv.Itoa(n)] = strnum(f)
	})
	return num(float64(n))
}

func (in *interp) sub(args []Expr, global bool) value {
	re := in.regexOf(args[0])
	repl := in.eval(args[1]).str(in.convfmt)
	var target Expr = &FieldExpr{index: &NumLit{val: 0}}
	if len(args) == 3 {
		target = args[2]
	}
	r := in.lvalue(target)
	s := in.lget(r).str(in.convfmt)

	var matches [][]int
	if global {
		matches = re.FindAllStringIndex(s, -1)
	} else if m := re.FindStringIndex(s); m != nil {
		matches = [][]int{m}
	}
	if len(matches) == 0 {
		return num(0)
	}
	var b strings.Builder
	prev := 0
	for _, m := range matches {
		b.WriteString(s[prev:m[0]])
		matched := s[m[0]:m[1]]
		for i := 0; i < len(repl); i++ {
			c := repl[i]
			switch {
			case c == '\\' && i+1 < len(repl) && (repl[i+1] == '&' || repl[i+1] == '\\'):
				b.WriteByte(repl[i+1])
				i++
			case c == '&':
				b.WriteString(matched)
			default:
				b.WriteByte(c)
			}
		}
		prev = m[1]
	}
	b.WriteString(s[prev:])
	in.lset(r, str(b.String()))
	return num(float64(len(matches)))
}

// formatPrintf implements printf/sprintf formatting.
func formatPrintf(format string, args []value, convfmt string) string {
	var b strings.Builder
	ai := 0
	next := func() value {
		if ai < len(args) {
			ai++
			return args[ai-1]
		}
		return value{}
	}
	for i := 0; i < len(format); i++ {
		c := format[i]
		if c != '%' {
			b.WriteByte(c)
			continue
		}
		start := i
		j := i + 1
		if j < len(format) && format[j] == '%' {
			b.WriteByte('%')
			i = j
			continue
		}
		var flags []byte
		for j < len(format) && strings.IndexByte("-+ #0", format[j]) >= 0 {
			flags = append(flags, format[j])
			j++
		}
		width, hasWidth := 0, false
		if j < len(format) && format[j] == '*' {
			w := int(next().num())
			if w < 0 {
				flags = append(flags, '-')
				w = -w
			}
			width, hasWidth = w, true
			j++
		} else {
			for j < len(format) && isDigit(format[j]) {
				width = width*10 + int(format[j]-'0')
				hasWidth = true
				j++
			}
		}
		prec, hasPrec := 0, false
		if j < len(format) && format[j] == '.' {
			hasPrec = true
			j++
			if j < len(format) && format[j] == '*' {
				prec = int(next().num())
				if prec < 0 {
					hasPrec = false
					prec = 0
				}
				j++
			} else {
				for j < len(format) && isDigit(format[j]) {
					prec = prec*10 + int(format[j]-'0')
					j++
				}
			}
		}
		for j < len(format) && strings.IndexByte("hlLqjzt", format[j]) >= 0 {
			j++
		}
		if j >= len(format) {
			b.WriteString(format[start:])
			break
		}
		verb := format[j]
		i = j
		spec := func(v byte, withPrec bool) string {
			var sb strings.Builder
			sb.WriteByte('%')
			sb.Write(flags)
			if hasWidth {
				sb.WriteString(strconv.Itoa(width))
			}
			if withPrec && hasPrec {
				sb.WriteByte('.')
				sb.WriteString(strconv.Itoa(prec))
			}
			sb.WriteByte(v)
			return sb.String()
		}
		hasFlag := func(f byte) bool {
			for _, x := range flags {
				if x == f {
					return true
				}
			}
			return false
		}
		pad := func(s string) string {
			n := charLen(s)
			if !hasWidth || n >= width {
				return s
			}
			fill := strings.Repeat(" ", width-n)
			if hasFlag('-') {
				return s + fill
			}
			return fill + s
		}
		nanInfStr := func(x float64, upper bool) string {
			s := nanInf(x)
			if s[0] != '-' {
				if hasFlag('+') {
					s = "+" + s
				} else if hasFlag(' ') {
					s = " " + s
				}
			}
			if upper {
				s = strings.ToUpper(s)
			}
			return pad(s)
		}
		switch verb {
		case 'd', 'i':
			x := math.Trunc(next().num())
			switch {
			case math.IsNaN(x) || math.IsInf(x, 0):
				b.WriteString(nanInfStr(x, false))
			case x >= -9.2e18 && x <= 9.2e18:
				b.WriteString(fmt.Sprintf(spec('d', true), int64(x)))
			default:
				hasPrec, prec = true, 0
				b.WriteString(fmt.Sprintf(spec('f', true), x))
			}
		case 'o', 'x', 'X', 'u':
			x := math.Trunc(next().num())
			if math.IsNaN(x) || math.IsInf(x, 0) {
				b.WriteString(nanInfStr(x, verb == 'X'))
				break
			}
			var u uint64
			switch {
			case x < 0 && x >= -9.2e18:
				u = uint64(int64(x))
			case x >= 1.8e19:
				hasPrec, prec = true, 0
				b.WriteString(fmt.Sprintf(spec('f', true), x))
				continue
			default:
				u = uint64(x)
			}
			v := verb
			if v == 'u' {
				v = 'd'
			}
			b.WriteString(fmt.Sprintf(spec(v, true), u))
		case '%':
			b.WriteString(pad("%"))
		case 'c':
			a := next()
			var s string
			if a.kind == kNum {
				s = string(rune(int(a.n)))
			} else {
				t := a.str(convfmt)
				if t != "" {
					r, w := utf8.DecodeRuneInString(t)
					if r == utf8.RuneError {
						s = t[:w]
					} else {
						s = string(r)
					}
				}
			}
			b.WriteString(pad(s))
		case 's':
			s := next().str(convfmt)
			if hasPrec && prec < charLen(s) {
				s = s[:byteOffset(s, prec)]
			}
			b.WriteString(pad(s))
		case 'e', 'E', 'f', 'F', 'g', 'G':
			x := next().num()
			if math.IsNaN(x) || math.IsInf(x, 0) {
				b.WriteString(nanInfStr(x, verb == 'E' || verb == 'F' || verb == 'G'))
				break
			}
			if !hasPrec {
				hasPrec, prec = true, 6
			}
			v := verb
			if v == 'F' {
				v = 'f'
			}
			b.WriteString(fmt.Sprintf(spec(v, true), x))
		default:
			b.WriteString(format[start : j+1])
		}
	}
	return b.String()
}

func sprintfNums(format string, n float64) string {
	return formatPrintf(format, []value{num(n)}, "%.6g")
}
