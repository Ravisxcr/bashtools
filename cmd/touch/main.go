// touch - change file timestamps (GNU coreutils style).
package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"time"

	"wintools/internal/fsutil"
)

const usage = `Usage: touch [OPTION]... FILE...
Update the access and modification times of each FILE to the current time.
A FILE argument that does not exist is created empty, unless -c is supplied.

  -a                     change only the access time
  -c, --no-create        do not create any files
  -d, --date=STRING      parse STRING and use it instead of current time
                         (YYYY-MM-DD[ HH:MM[:SS]], RFC 3339, @SECONDS, now)
  -f                     (ignored)
  -m                     change only the modification time
  -r, --reference=FILE   use this file's times instead of current time
  -t STAMP               use [[CC]YY]MMDDhhmm[.ss] instead of current time
      --time=WORD        change the specified time: WORD is access, atime,
                         or use (same as -a), or modify or mtime (same as -m)
      --help             display this help and exit
      --version          output version information and exit

Wildcards in FILE are expanded.
`

type options struct {
	atime, mtime bool // which times to change
	noCreate     bool
	when         time.Time
	haveWhen     bool
	ref          string
}

func main() {
	var o options
	var files []string
	var onlyA, onlyM bool

	args := os.Args[1:]
	next := func(name string) string {
		if len(args) == 0 {
			fatalUsage(fmt.Sprintf("option requires an argument -- '%s'", name))
		}
		v := args[0]
		args = args[1:]
		return v
	}

	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "--":
			files = append(files, args...)
			args = nil
		case arg == "-" || !strings.HasPrefix(arg, "-"):
			files = append(files, arg)
		case strings.HasPrefix(arg, "--"):
			name, val, hasVal := strings.Cut(arg[2:], "=")
			need := func() string {
				if hasVal {
					return val
				}
				return next(name)
			}
			switch name {
			case "no-create":
				o.noCreate = true
			case "date":
				o.when, o.haveWhen = parseDate(need()), true
			case "reference":
				o.ref = need()
			case "time":
				switch w := need(); w {
				case "access", "atime", "use":
					onlyA = true
				case "modify", "mtime":
					onlyM = true
				default:
					fatalUsage(fmt.Sprintf("invalid argument '%s' for '--time'", w))
				}
			case "help":
				fmt.Print(usage)
				return
			case "version":
				fmt.Println("touch (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			for i := 1; i < len(arg); i++ {
				// value for options that take one: rest of arg, or next arg
				optc := arg[i]
				value := func() string {
					v := arg[i+1:]
					i = len(arg)
					if v == "" {
						return next(string(optc))
					}
					return v
				}
				switch optc {
				case 'a':
					onlyA = true
				case 'm':
					onlyM = true
				case 'c':
					o.noCreate = true
				case 'f':
				case 'd':
					o.when, o.haveWhen = parseDate(value()), true
				case 't':
					o.when, o.haveWhen = parseStamp(value()), true
				case 'r':
					o.ref = value()
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", arg[i]))
				}
			}
		}
	}

	// No -a/-m (or both) means change both.
	o.atime = onlyA || !onlyM
	o.mtime = onlyM || !onlyA

	if len(files) == 0 {
		fmt.Fprintln(os.Stderr, "touch: missing file operand\nTry 'touch --help' for more information.")
		os.Exit(1)
	}

	var refA, refM time.Time
	if o.ref != "" {
		fi, err := os.Stat(o.ref)
		if err != nil {
			fmt.Fprintf(os.Stderr, "touch: failed to get attributes of '%s': %s\n", o.ref, reason(err))
			os.Exit(1)
		}
		refA, refM = fsutil.AccessTime(fi), fi.ModTime()
	}

	status := 0
	for _, f := range fsutil.ExpandArgs(files) {
		if err := touch(f, o, refA, refM); err != nil {
			fmt.Fprintf(os.Stderr, "touch: cannot touch '%s': %s\n", f, reason(err))
			status = 1
		}
	}
	os.Exit(status)
}

func touch(path string, o options, refA, refM time.Time) error {
	fi, err := os.Stat(path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if o.noCreate {
			return nil
		}
		fh, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE, 0o666)
		if err != nil {
			return err
		}
		fh.Close()
		if fi, err = os.Stat(path); err != nil {
			return err
		}
	}

	now := time.Now()
	newA, newM := now, now
	switch {
	case o.ref != "":
		newA, newM = refA, refM
	case o.haveWhen:
		newA, newM = o.when, o.when
	}

	a, m := fsutil.AccessTime(fi), fi.ModTime()
	if o.atime {
		a = newA
	}
	if o.mtime {
		m = newM
	}
	return os.Chtimes(path, a, m)
}

func reason(err error) string {
	if errors.Is(err, fs.ErrNotExist) {
		return "No such file or directory"
	}
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "touch: %s\nTry 'touch --help' for more information.\n", msg)
	os.Exit(1)
}

func parseDate(s string) time.Time {
	s = strings.TrimSpace(s)
	if s == "now" || s == "" {
		return time.Now()
	}
	if strings.HasPrefix(s, "@") {
		if sec, err := strconv.ParseFloat(s[1:], 64); err == nil {
			return time.Unix(int64(sec), int64((sec-float64(int64(sec)))*1e9))
		}
	}
	for _, layout := range []string{
		time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02 15:04:05",
		"2006-01-02T15:04", "2006-01-02 15:04", "2006-01-02",
	} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t
		}
	}
	fmt.Fprintf(os.Stderr, "touch: invalid date format '%s'\n", s)
	os.Exit(1)
	return time.Time{}
}

// parseStamp parses [[CC]YY]MMDDhhmm[.ss].
func parseStamp(s string) time.Time {
	main, secs, _ := strings.Cut(s, ".")
	var layout string
	switch len(main) {
	case 8:
		layout, main = "200601021504", fmt.Sprintf("%d%s", time.Now().Year(), main)
	case 10:
		y, _ := strconv.Atoi(main[:2])
		century := "20"
		if y >= 69 {
			century = "19"
		}
		layout, main = "200601021504", century+main
	case 12:
		layout = "200601021504"
	default:
		fmt.Fprintf(os.Stderr, "touch: invalid date format '%s'\n", s)
		os.Exit(1)
	}
	if secs != "" {
		layout, main = layout+"05", main+secs
	}
	t, err := time.ParseInLocation(layout, main, time.Local)
	if err != nil {
		fmt.Fprintf(os.Stderr, "touch: invalid date format '%s'\n", s)
		os.Exit(1)
	}
	return t
}
