package main

import (
	"math"
	"strconv"
	"strings"
)

type valKind uint8

const (
	kUninit valKind = iota // never assigned: "" and 0 at once
	kNum
	kStr
	kStrNum // input string that looks numeric: compares as a number
)

type value struct {
	kind valKind
	n    float64
	s    string
}

func num(n float64) value  { return value{kind: kNum, n: n} }
func str(s string) value   { return value{kind: kStr, s: s} }
func boolVal(b bool) value { return value{kind: kNum, n: b2f(b)} }

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// strnum makes a value from input data (fields, getline, split, ARGV,
// ENVIRON, -v): if it looks numeric it compares numerically.
func strnum(s string) value {
	if n, ok := looksNumeric(s); ok {
		return value{kind: kStrNum, s: s, n: n}
	}
	return value{kind: kStr, s: s}
}

// isNumeric reports whether v takes part in a numeric comparison.
func (v value) isNumeric() bool { return v.kind != kStr }

func (v value) bool() bool {
	switch v.kind {
	case kNum, kStrNum:
		return v.n != 0
	case kStr:
		return v.s != ""
	}
	return false
}

func (v value) num() float64 {
	switch v.kind {
	case kNum, kStrNum:
		return v.n
	case kStr:
		return strToNum(v.s)
	}
	return 0
}

// str converts v to a string, formatting non-integer numbers with convfmt.
func (v value) str(convfmt string) string {
	if v.kind == kNum {
		return numToStr(v.n, convfmt)
	}
	return v.s
}

func numToStr(n float64, format string) string {
	if n == math.Trunc(n) {
		if n >= -1e15 && n <= 1e15 {
			return strconv.FormatInt(int64(n), 10)
		}
		if math.IsInf(n, 0) {
			if n > 0 {
				return "inf"
			}
			return "-inf"
		}
		if math.Abs(n) < 1e30 {
			return strconv.FormatFloat(n, 'f', 0, 64)
		}
	}
	if math.IsNaN(n) {
		return "nan"
	}
	if format == "%.6g" {
		return formatG(n, 6)
	}
	return sprintfNums(format, n)
}

// formatG is C's %.<prec>g.
func formatG(n float64, prec int) string {
	if math.IsInf(n, 0) || math.IsNaN(n) {
		return nanInf(n)
	}
	if prec == 0 {
		prec = 1
	}
	return strconv.FormatFloat(n, 'g', prec, 64)
}

func nanInf(n float64) string {
	switch {
	case math.IsNaN(n):
		if math.Signbit(n) {
			return "-nan"
		}
		return "nan"
	case n > 0:
		return "inf"
	}
	return "-inf"
}

// looksNumeric reports whether s is a numeric string per POSIX: optional
// blanks, a decimal floating constant, optional blanks.
func looksNumeric(s string) (float64, bool) {
	i := 0
	for i < len(s) && isBlank(s[i]) {
		i++
	}
	j := len(s)
	for j > i && isBlank(s[j-1]) {
		j--
	}
	if i == j {
		return 0, false
	}
	t := s[i:j]
	n, end := scanNumPrefix(t)
	if end != len(t) || end == 0 {
		return 0, false
	}
	return n, true
}

func isBlank(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}

// scanNumPrefix parses the longest decimal number prefix of s (sign,
// digits, fraction, exponent). end is 0 when there is none. "+inf"/"-inf"
// and "+nan"/"-nan" are accepted with an explicit sign, as in gawk.
func scanNumPrefix(s string) (float64, int) {
	i := 0
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
		if len(s) >= i+3 {
			w := strings.ToLower(s[i : i+3])
			if w == "inf" || w == "nan" {
				v := math.Inf(1)
				if w == "nan" {
					v = math.NaN()
				}
				if s[0] == '-' {
					v = -v
				}
				end := i + 3
				if w == "inf" && len(s) >= i+8 && strings.ToLower(s[i:i+8]) == "infinity" {
					end = i + 8
				}
				return v, end
			}
		}
	}
	digits := 0
	for i < len(s) && isDigit(s[i]) {
		i++
		digits++
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && isDigit(s[i]) {
			i++
			digits++
		}
	}
	if digits == 0 {
		return 0, 0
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
	v, err := strconv.ParseFloat(s[:i], 64)
	if err != nil {
		// out of range: ParseFloat returns ±Inf or 0 with the error
		if ne, ok := err.(*strconv.NumError); ok && ne.Err == strconv.ErrRange {
			return v, i
		}
		return 0, 0
	}
	return v, i
}

// strToNum converts a string to a number using its leading numeric prefix.
func strToNum(s string) float64 {
	i := 0
	for i < len(s) && isBlank(s[i]) {
		i++
	}
	n, _ := scanNumPrefix(s[i:])
	return n
}
