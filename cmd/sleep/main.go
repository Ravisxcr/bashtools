// sleep - delay for a specified amount of time (GNU coreutils style).
package main

import (
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
)

const usage = `Usage: sleep NUMBER[SUFFIX]...
  or:  sleep OPTION
Pause for NUMBER seconds.  SUFFIX may be 's' for seconds (the default),
'm' for minutes, 'h' for hours or 'd' for days.  NUMBER need not be an
integer.  Given two or more arguments, pause for the amount of time
specified by the sum of their values.  NUMBER may be 'infinity' (or 'inf')
to sleep forever.

      --help     display this help and exit
      --version  output version information and exit
`

func main() {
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
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("sleep (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			fatalUsage(fmt.Sprintf("invalid option -- '%c'", arg[1]))
		}
	}

	if len(operands) == 0 {
		fatalUsage("missing operand")
	}

	total := 0.0
	bad := false
	for _, op := range operands {
		s, err := parseInterval(op)
		if err != nil {
			fmt.Fprintf(os.Stderr, "sleep: invalid time interval '%s'\n", op)
			bad = true
			continue
		}
		total += s
	}
	if bad {
		fmt.Fprintln(os.Stderr, "Try 'sleep --help' for more information.")
		os.Exit(1)
	}
	sleepFor(total)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "sleep: %s\nTry 'sleep --help' for more information.\n", msg)
	os.Exit(1)
}

// parseInterval converts NUMBER[smhd] to seconds. NUMBER is a non-negative
// floating-point value (hex floats and inf/infinity accepted, like strtod).
func parseInterval(s string) (float64, error) {
	mult := 1.0
	num := s
	if n := len(s); n > 0 {
		switch s[n-1] {
		case 's':
			num = s[:n-1]
		case 'm':
			num, mult = s[:n-1], 60
		case 'h':
			num, mult = s[:n-1], 60*60
		case 'd':
			num, mult = s[:n-1], 24*60*60
		}
	}
	// "inf"/"infinity" end in letters that are not suffixes; keep them whole.
	if l := strings.ToLower(s); l == "inf" || l == "infinity" {
		num, mult = s, 1
	}
	if num == "" || strings.ContainsAny(num, "_ \t") {
		return 0, fmt.Errorf("invalid")
	}
	v, err := strconv.ParseFloat(num, 64)
	if err != nil && !isRangeErr(err) {
		return 0, err
	}
	if math.IsNaN(v) || v < 0 {
		return 0, fmt.Errorf("invalid")
	}
	return v * mult, nil
}

func isRangeErr(err error) bool {
	ne, ok := err.(*strconv.NumError)
	return ok && ne.Err == strconv.ErrRange
}

// toDuration converts seconds to a Duration, saturating at the maximum.
func toDuration(sec float64) time.Duration {
	ns := sec * float64(time.Second)
	if ns >= float64(math.MaxInt64) || math.IsInf(ns, 1) {
		return time.Duration(math.MaxInt64)
	}
	return time.Duration(ns)
}

func sleepFor(sec float64) {
	if math.IsInf(sec, 1) {
		for {
			time.Sleep(time.Duration(math.MaxInt64))
		}
	}
	time.Sleep(toDuration(sec))
}
