// date - print the date and time (GNU coreutils style). Setting the system
// clock is deliberately not supported.
package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"time"
)

const usage = `Usage: date [OPTION]... [+FORMAT]
Display the current time in the given FORMAT.

  -d, --date=STRING          display time described by STRING, not 'now'
  -f, --file=DATEFILE        like --date; once for each line of DATEFILE
                             ('-' for standard input)
  -I[FMT], --iso-8601[=FMT]  output date/time in ISO 8601 format.
                             FMT='date' for date only (the default),
                             'hours', 'minutes', 'seconds', or 'ns'
                             for date and time to the indicated precision.
                             Example: 2026-12-25T10:15:00+05:30
  -r, --reference=FILE       display the last modification time of FILE
  -R, --rfc-email            output date and time in RFC 5322 format.
                             Example: Thu, 25 Dec 2026 10:15:00 +0530
      --rfc-3339=FMT         output date/time in RFC 3339 format.
                             FMT='date', 'seconds', or 'ns'
  -u, --utc, --universal     print or interpret times in UTC
      --help                 display this help and exit
      --version              output version information and exit

FORMAT controls the output. Interpreted sequences are:
  %%   a literal %                 %n   a newline        %t   a tab
  %a   abbreviated weekday (Sun)   %A   full weekday name (Sunday)
  %b   abbreviated month (Jan)     %B   full month name (January)   %h  = %b
  %c   date and time (Thu Dec 25 10:15:00 2026)
  %C   century (20)                %y   last two digits of year (00..99)
  %Y   year                        %G   ISO week-based year   %g  its last 2
  %d   day of month (01)           %e   day of month, space padded ( 1)
  %D   = %m/%d/%y                  %F   = %Y-%m-%d
  %H   hour (00..23)               %I   hour (01..12)
  %k   hour, space padded ( 0..23) %l   hour, space padded ( 1..12)
  %j   day of year (001..366)      %m   month (01..12)
  %M   minute (00..59)             %S   second (00..60)
  %N   nanoseconds (000000000..999999999); %3N milliseconds etc.
  %p   AM or PM                    %P   am or pm
  %q   quarter of year (1..4)      %r   = %I:%M:%S %p
  %R   = %H:%M                     %T   = %H:%M:%S
  %s   seconds since 1970-01-01 00:00:00 UTC
  %u   day of week (1..7); 1 is Monday
  %w   day of week (0..6); 0 is Sunday
  %U   week of year, Sunday first (00..53)
  %W   week of year, Monday first (00..53)
  %V   ISO week number (01..53)
  %x   = %m/%d/%y                  %X   = %H:%M:%S
  %z   +hhmm zone (-0400)          %:z  +hh:mm    %::z  +hh:mm:ss
  %:::z  numeric zone with minimal precision (+05:30, -04)
  %Z   alphabetic time zone abbreviation (IST)

After any %, these optional flags may follow:
  -  (hyphen) do not pad the field     _  (underscore) pad with spaces
  0  (zero) pad with zeros             ^  use upper case if possible
  #  use opposite case if possible
then an optional field width, then an optional E or O modifier (ignored).

DATE STRING (for -d and -f) may be:
  now, today, yesterday, tomorrow, midnight, noon, or empty (today 00:00)
  @SECONDS[.FRACTION]                    seconds since the epoch
  YYYY-MM-DD[THH:MM[:SS[.frac]]][Z|+hh:mm] and the same with a space
  MM/DD/YYYY, HH:MM[:SS]                 a date, or a time today
  the output of date itself, or of date -R
followed or preceded by relative items: [+|-]N UNIT [ago], next UNIT,
last UNIT, where UNIT is sec, min, hour, day, week, fortnight, month or year
(singular or plural). 'ago' negates the item it follows. A trailing UTC, GMT
or Z interprets the date in UTC. Weekday names and other free-form GNU
phrases are not recognized.

Setting the system clock (date -s, date MMDDhhmm...) is not supported: this
date never changes the system time.
`

func main() {
	var (
		utc       bool
		dateStr   string
		haveDate  bool
		ref       string
		file      string
		outFmt    string
		haveOut   bool
		operands  []string
		setClock  bool
		dateSrcs  int
		outFormat = func(f string) {
			if haveOut {
				fail("multiple output formats specified")
			}
			outFmt, haveOut = f, true
		}
	)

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
			operands = append(operands, args...)
			args = nil
		case arg == "-" || !strings.HasPrefix(arg, "-"):
			operands = append(operands, arg)
		case strings.HasPrefix(arg, "--"):
			name, val, hasVal := strings.Cut(arg[2:], "=")
			need := func() string {
				if hasVal {
					return val
				}
				if len(args) == 0 {
					fatalUsage(fmt.Sprintf("option '--%s' requires an argument", name))
				}
				v := args[0]
				args = args[1:]
				return v
			}
			switch name {
			case "date":
				dateStr, haveDate = need(), true
				dateSrcs++
			case "file":
				file = need()
				dateSrcs++
			case "reference":
				ref = need()
				dateSrcs++
			case "set":
				need()
				setClock = true
			case "utc", "universal":
				utc = true
			case "rfc-email", "rfc-822", "rfc-2822":
				outFormat(rfcEmail)
			case "iso-8601":
				f, err := isoFormat(val)
				if err != nil {
					badArg(val, "--iso-8601", isoArgs)
				}
				outFormat(f)
			case "rfc-3339":
				f, err := rfc3339Format(need())
				if err != nil {
					badArg(val, "--rfc-3339", rfcArgs)
				}
				outFormat(f)
			case "help":
				os.Stdout.WriteString(usage)
				return
			case "version":
				fmt.Println("date (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			for i := 1; i < len(arg); i++ {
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
				case 'u':
					utc = true
				case 'R':
					outFormat(rfcEmail)
				case 'I':
					v := arg[i+1:]
					i = len(arg)
					f, err := isoFormat(v)
					if err != nil {
						badArg(v, "--iso-8601", isoArgs)
					}
					outFormat(f)
				case 'd':
					dateStr, haveDate = value(), true
					dateSrcs++
				case 'f':
					file = value()
					dateSrcs++
				case 'r':
					ref = value()
					dateSrcs++
				case 's':
					value()
					setClock = true
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", optc))
				}
			}
		}
	}

	if dateSrcs > 1 {
		fail("the options to specify dates for printing are mutually exclusive")
	}
	for i, op := range operands {
		if strings.HasPrefix(op, "+") && i == 0 {
			if haveOut {
				fail("multiple output formats specified")
			}
			outFmt, haveOut = op[1:], true
			continue
		}
		if i == 0 {
			setClock = true
			continue
		}
		fatalUsage(fmt.Sprintf("extra operand '%s'", op))
	}
	if setClock {
		fail("setting the system clock is not supported (wintools date never changes the system time)")
	}
	if !haveOut {
		outFmt = defaultFormat
	}

	loc := time.Local
	if utc {
		loc = time.UTC
	}
	out := bufio.NewWriter(os.Stdout)
	defer out.Flush()
	emit := func(t time.Time) {
		out.WriteString(strftime(outFmt, t.In(loc)))
		out.WriteByte('\n')
	}

	switch {
	case haveDate:
		t, err := parseDate(dateStr, time.Now(), loc)
		if err != nil {
			fail(fmt.Sprintf("invalid date '%s'", dateStr))
		}
		emit(t)
	case ref != "":
		fi, err := os.Stat(ref)
		if err != nil {
			fail(fmt.Sprintf("%s: %s", ref, reason(err)))
		}
		emit(fi.ModTime())
	case file != "":
		var r io.Reader = os.Stdin
		if file != "-" {
			fh, err := os.Open(file)
			if err != nil {
				fail(fmt.Sprintf("%s: %s", file, reason(err)))
			}
			defer fh.Close()
			r = fh
		}
		status := 0
		sc := bufio.NewScanner(r)
		for sc.Scan() {
			line := strings.TrimRight(sc.Text(), "\r")
			t, err := parseDate(line, time.Now(), loc)
			if err != nil {
				out.Flush()
				fmt.Fprintf(os.Stderr, "date: invalid date '%s'\n", line)
				status = 1
				continue
			}
			emit(t)
		}
		if status != 0 {
			out.Flush()
			os.Exit(status)
		}
	default:
		emit(time.Now())
	}
}

const (
	defaultFormat = "%a %b %e %H:%M:%S %Z %Y"
	rfcEmail      = "%a, %d %b %Y %H:%M:%S %z"
)

var (
	isoArgs = []string{"hours", "minutes", "date", "seconds", "ns"}
	rfcArgs = []string{"date", "seconds", "ns"}
)

// pickArg resolves v (possibly an unambiguous prefix) against valid.
func pickArg(v string, valid []string) (string, bool) {
	found := ""
	for _, a := range valid {
		if a == v {
			return a, true
		}
		if v != "" && strings.HasPrefix(a, v) {
			if found != "" {
				return "", false
			}
			found = a
		}
	}
	return found, found != ""
}

// isoFormat returns the strftime format for -I/--iso-8601=v.
func isoFormat(v string) (string, error) {
	if v == "" {
		v = "date"
	}
	a, ok := pickArg(v, isoArgs)
	if !ok {
		return "", errors.New("invalid")
	}
	switch a {
	case "hours":
		return "%Y-%m-%dT%H%:z", nil
	case "minutes":
		return "%Y-%m-%dT%H:%M%:z", nil
	case "seconds":
		return "%Y-%m-%dT%H:%M:%S%:z", nil
	case "ns":
		return "%Y-%m-%dT%H:%M:%S,%N%:z", nil
	}
	return "%Y-%m-%d", nil
}

// rfc3339Format returns the strftime format for --rfc-3339=v.
func rfc3339Format(v string) (string, error) {
	a, ok := pickArg(v, rfcArgs)
	if !ok {
		return "", errors.New("invalid")
	}
	switch a {
	case "seconds":
		return "%Y-%m-%d %H:%M:%S%:z", nil
	case "ns":
		return "%Y-%m-%d %H:%M:%S.%N%:z", nil
	}
	return "%Y-%m-%d", nil
}

func badArg(v, opt string, valid []string) {
	var sb strings.Builder
	fmt.Fprintf(&sb, "date: invalid argument '%s' for '%s'\nValid arguments are:\n", v, opt)
	for _, a := range valid {
		fmt.Fprintf(&sb, "  - '%s'\n", a)
	}
	sb.WriteString("Try 'date --help' for more information.\n")
	os.Stderr.WriteString(sb.String())
	os.Exit(1)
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

func fail(msg string) {
	fmt.Fprintf(os.Stderr, "date: %s\n", msg)
	os.Exit(1)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "date: %s\nTry 'date --help' for more information.\n", msg)
	os.Exit(1)
}

// ---- formatting ----

var (
	weekdays = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}
	months   = []string{"January", "February", "March", "April", "May", "June", "July",
		"August", "September", "October", "November", "December"}
)

// strftime formats t like GNU date's +FORMAT (C locale).
func strftime(format string, t time.Time) string {
	var sb strings.Builder
	for i := 0; i < len(format); i++ {
		c := format[i]
		if c != '%' {
			sb.WriteByte(c)
			continue
		}
		start := i
		i++
		// flags
		var pad byte // 0 = default, '-', '_', '0'
		upper, swap := false, false
		for ; i < len(format); i++ {
			switch format[i] {
			case '-', '_', '0':
				pad = format[i]
				continue
			case '^':
				upper = true
				continue
			case '#':
				swap = true
				continue
			}
			break
		}
		width := -1
		for ; i < len(format) && format[i] >= '0' && format[i] <= '9'; i++ {
			if width < 0 {
				width = 0
			}
			if width < 1024 {
				width = width*10 + int(format[i]-'0')
			}
		}
		colons := 0
		for ; i < len(format) && format[i] == ':'; i++ {
			colons++
		}
		if i < len(format) && (format[i] == 'E' || format[i] == 'O') && colons == 0 {
			i++
		}
		if i >= len(format) {
			sb.WriteString(format[start:])
			break
		}
		conv := format[i]
		if colons > 0 && conv != 'z' {
			sb.WriteString(format[start : i+1])
			continue
		}
		f := field{pad: pad, width: width, upper: upper, swap: swap}
		if !f.convert(&sb, conv, colons, t) {
			sb.WriteString(format[start : i+1])
		}
	}
	return sb.String()
}

type field struct {
	pad         byte
	width       int
	upper, swap bool
}

// num writes n with default width w and default pad character dpad.
func (f field) num(sb *strings.Builder, n int64, w int, dpad byte) {
	neg := n < 0
	if neg {
		n = -n
	}
	digits := strconv.FormatInt(n, 10)
	padc := dpad
	switch f.pad {
	case '-':
		padc = 0
	case '_':
		padc = ' '
	case '0':
		padc = '0'
	}
	if f.width >= 0 {
		w = f.width
	}
	if neg {
		w--
	}
	if padc == '0' && neg {
		sb.WriteByte('-')
	}
	if padc != 0 {
		for k := len(digits); k < w; k++ {
			sb.WriteByte(padc)
		}
	}
	if padc != '0' && neg {
		sb.WriteByte('-')
	}
	sb.WriteString(digits)
}

// str writes s, applying case flags and padding to the requested width.
// swapLower says what "#" (opposite case) means for this conversion.
func (f field) str(sb *strings.Builder, s string, swapLower bool) {
	switch {
	case f.upper:
		s = strings.ToUpper(s)
	case f.swap && swapLower:
		s = strings.ToLower(s)
	case f.swap:
		s = strings.ToUpper(s)
	}
	padc := byte(' ')
	if f.pad == '0' {
		padc = '0'
	}
	if f.pad != '-' {
		for k := len(s); k < f.width; k++ {
			sb.WriteByte(padc)
		}
	}
	sb.WriteString(s)
}

// zone formats the UTC offset in seconds for %z with the given colons.
func zone(off, colons int) string {
	sign := byte('+')
	if off < 0 {
		sign, off = '-', -off
	}
	h, m, s := off/3600, off/60%60, off%60
	switch colons {
	case 0:
		return fmt.Sprintf("%c%02d%02d", sign, h, m)
	case 1:
		return fmt.Sprintf("%c%02d:%02d", sign, h, m)
	case 2:
		return fmt.Sprintf("%c%02d:%02d:%02d", sign, h, m, s)
	}
	switch {
	case s != 0:
		return fmt.Sprintf("%c%02d:%02d:%02d", sign, h, m, s)
	case m != 0:
		return fmt.Sprintf("%c%02d:%02d", sign, h, m)
	}
	return fmt.Sprintf("%c%02d", sign, h)
}

func (f field) convert(sb *strings.Builder, conv byte, colons int, t time.Time) bool {
	hour12 := t.Hour() % 12
	if hour12 == 0 {
		hour12 = 12
	}
	sub := func(format string) { f.str(sb, strftime(format, t), false) }
	switch conv {
	case '%':
		f.str(sb, "%", false)
	case 'n':
		f.str(sb, "\n", false)
	case 't':
		f.str(sb, "\t", false)
	case 'a':
		f.str(sb, weekdays[t.Weekday()][:3], false)
	case 'A':
		f.str(sb, weekdays[t.Weekday()], false)
	case 'b', 'h':
		f.str(sb, months[t.Month()-1][:3], false)
	case 'B':
		f.str(sb, months[t.Month()-1], false)
	case 'p':
		ap := "AM"
		if t.Hour() >= 12 {
			ap = "PM"
		}
		f.str(sb, ap, true)
	case 'P':
		ap := "am"
		if t.Hour() >= 12 {
			ap = "pm"
		}
		f.str(sb, ap, false)
	case 'Z':
		name, _ := t.Zone()
		f.str(sb, name, true)
	case 'z':
		_, off := t.Zone()
		f.str(sb, zone(off, colons), false)
	case 'c':
		sub("%a %b %e %H:%M:%S %Y")
	case 'D', 'x':
		sub("%m/%d/%y")
	case 'F':
		sub("%Y-%m-%d")
	case 'T', 'X':
		sub("%H:%M:%S")
	case 'R':
		sub("%H:%M")
	case 'r':
		sub("%I:%M:%S %p")
	case 'Y':
		f.num(sb, int64(t.Year()), 4, '0')
	case 'C':
		f.num(sb, int64(floorDiv(t.Year(), 100)), 2, '0')
	case 'y':
		f.num(sb, int64((t.Year()%100+100)%100), 2, '0')
	case 'G':
		y, _ := t.ISOWeek()
		f.num(sb, int64(y), 4, '0')
	case 'g':
		y, _ := t.ISOWeek()
		f.num(sb, int64((y%100+100)%100), 2, '0')
	case 'V':
		_, w := t.ISOWeek()
		f.num(sb, int64(w), 2, '0')
	case 'm':
		f.num(sb, int64(t.Month()), 2, '0')
	case 'd':
		f.num(sb, int64(t.Day()), 2, '0')
	case 'e':
		f.num(sb, int64(t.Day()), 2, ' ')
	case 'H':
		f.num(sb, int64(t.Hour()), 2, '0')
	case 'k':
		f.num(sb, int64(t.Hour()), 2, ' ')
	case 'I':
		f.num(sb, int64(hour12), 2, '0')
	case 'l':
		f.num(sb, int64(hour12), 2, ' ')
	case 'M':
		f.num(sb, int64(t.Minute()), 2, '0')
	case 'S':
		f.num(sb, int64(t.Second()), 2, '0')
	case 'j':
		f.num(sb, int64(t.YearDay()), 3, '0')
	case 'u':
		wd := int(t.Weekday())
		if wd == 0 {
			wd = 7
		}
		f.num(sb, int64(wd), 1, '0')
	case 'w':
		f.num(sb, int64(t.Weekday()), 1, '0')
	case 'U':
		f.num(sb, int64((t.YearDay()-1+7-int(t.Weekday()))/7), 2, '0')
	case 'W':
		f.num(sb, int64((t.YearDay()-1+7-(int(t.Weekday())+6)%7)/7), 2, '0')
	case 'q':
		f.num(sb, int64((t.Month()-1)/3+1), 1, '0')
	case 's':
		f.num(sb, t.Unix(), 1, '0')
	case 'N':
		digits := fmt.Sprintf("%09d", t.Nanosecond())
		w := 9
		if f.width > 0 {
			w = f.width
		}
		if w <= 9 {
			digits = digits[:w]
		} else {
			digits += strings.Repeat("0", w-9)
		}
		if f.pad == '-' {
			if trimmed := strings.TrimRight(digits, "0"); trimmed != "" {
				digits = trimmed
			} else {
				digits = "0"
			}
		}
		sb.WriteString(digits)
	default:
		return false
	}
	return true
}

func floorDiv(a, b int) int {
	q := a / b
	if (a%b != 0) && (a < 0) != (b < 0) {
		q--
	}
	return q
}

// ---- parsing ----

var absLayouts = []string{
	time.RFC3339Nano,
	"2006-01-02T15:04:05.999999999",
	"2006-01-02 15:04:05.999999999Z07:00",
	"2006-01-02 15:04:05.999999999 -0700",
	"2006-01-02 15:04:05.999999999",
	"2006-01-02T15:04Z07:00",
	"2006-01-02 15:04Z07:00",
	"2006-01-02T15:04",
	"2006-01-02 15:04",
	"2006-01-02",
	"01/02/2006 15:04:05",
	"01/02/2006 15:04",
	"01/02/2006",
	"Mon Jan _2 15:04:05 MST 2006",
	"Mon Jan _2 15:04:05 2006",
	"Mon, 02 Jan 2006 15:04:05 -0700",
	"Mon, _2 Jan 2006 15:04:05 -0700",
}

// parseAbs tries the absolute layouts on s.
func parseAbs(s string, loc *time.Location) (time.Time, bool) {
	for _, layout := range absLayouts {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

var units = map[string]struct {
	months, days int
	dur          time.Duration
}{
	"sec": {dur: time.Second}, "second": {dur: time.Second},
	"min": {dur: time.Minute}, "minute": {dur: time.Minute},
	"hour": {dur: time.Hour},
	"day":  {days: 1}, "week": {days: 7}, "fortnight": {days: 14},
	"month": {months: 1}, "year": {months: 12},
}

func unitOf(w string) (string, bool) {
	if _, ok := units[w]; ok {
		return w, true
	}
	if s := strings.TrimSuffix(w, "s"); s != w {
		if _, ok := units[s]; ok {
			return s, true
		}
	}
	return "", false
}

// splitNumUnit splits "+3days" into "+3", "days".
func splitNumUnit(tok string) []string {
	j := 0
	if j < len(tok) && (tok[j] == '+' || tok[j] == '-') {
		j++
	}
	k := j
	for k < len(tok) && tok[k] >= '0' && tok[k] <= '9' {
		k++
	}
	if k > j && k < len(tok) && tok[k] >= 'a' && tok[k] <= 'z' {
		return []string{tok[:k], tok[k:]}
	}
	return []string{tok}
}

func parseEpoch(s string) (time.Time, bool) {
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimLeft(s, "+-")
	ip, fp, _ := strings.Cut(s, ".")
	if ip == "" && fp == "" {
		return time.Time{}, false
	}
	sec := int64(0)
	if ip != "" {
		n, err := strconv.ParseInt(ip, 10, 64)
		if err != nil {
			return time.Time{}, false
		}
		sec = n
	}
	var nsec int64
	if fp != "" {
		for _, c := range fp {
			if c < '0' || c > '9' {
				return time.Time{}, false
			}
		}
		if len(fp) > 9 {
			fp = fp[:9]
		}
		nsec, _ = strconv.ParseInt(fp+strings.Repeat("0", 9-len(fp)), 10, 64)
	}
	if neg {
		sec, nsec = -sec, -nsec
	}
	return time.Unix(sec, nsec), true
}

// parseDate interprets a date string relative to now, in loc.
func parseDate(s string, now time.Time, loc *time.Location) (time.Time, error) {
	bad := fmt.Errorf("invalid date '%s'", s)
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "@") {
		if t, ok := parseEpoch(s[1:]); ok {
			return t, nil
		}
		return time.Time{}, bad
	}
	now = now.In(loc)
	if s == "" {
		return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc), nil
	}
	if t, ok := parseAbs(s, loc); ok {
		return t, nil
	}

	var toks []string
	for _, f := range strings.Fields(strings.ToLower(s)) {
		toks = append(toks, splitNumUnit(f)...)
	}
	// A trailing zone designator selects UTC.
	if n := len(toks); n > 0 {
		switch toks[n-1] {
		case "utc", "gmt", "z", "ut":
			loc, toks = time.UTC, toks[:n-1]
			now = now.In(loc)
		}
	}

	type rel struct {
		unit string
		n    int
	}
	var (
		rels          []rel
		hh, mm, ss    int
		nsec          int
		haveTime      bool
		lastRelIdx    = -1
		absTime       time.Time
		haveAbs       bool
		pendingNumber *int
	)
	for i := 0; i < len(toks); i++ {
		tok := toks[i]
		if pendingNumber != nil {
			u, ok := unitOf(tok)
			if !ok {
				return time.Time{}, bad
			}
			rels = append(rels, rel{u, *pendingNumber})
			lastRelIdx = len(rels) - 1
			pendingNumber = nil
			continue
		}
		switch tok {
		case "now", "today":
			continue
		case "yesterday":
			rels = append(rels, rel{"day", -1})
			lastRelIdx = -1
			continue
		case "tomorrow":
			rels = append(rels, rel{"day", 1})
			lastRelIdx = -1
			continue
		case "midnight":
			hh, mm, ss, nsec, haveTime = 0, 0, 0, 0, true
			continue
		case "noon":
			hh, mm, ss, nsec, haveTime = 12, 0, 0, 0, true
			continue
		case "ago":
			if lastRelIdx < 0 {
				return time.Time{}, bad
			}
			rels[lastRelIdx].n = -rels[lastRelIdx].n
			lastRelIdx = -1
			continue
		case "next", "last", "this":
			if i+1 >= len(toks) {
				return time.Time{}, bad
			}
			u, ok := unitOf(toks[i+1])
			if !ok {
				return time.Time{}, bad
			}
			n := map[string]int{"next": 1, "last": -1, "this": 0}[tok]
			rels = append(rels, rel{u, n})
			lastRelIdx = len(rels) - 1
			i++
			continue
		}
		if u, ok := unitOf(tok); ok {
			rels = append(rels, rel{u, 1})
			lastRelIdx = len(rels) - 1
			continue
		}
		if n, err := strconv.Atoi(tok); err == nil {
			if i+1 < len(toks) {
				if _, ok := unitOf(toks[i+1]); ok {
					pendingNumber = &n
					continue
				}
			}
			return time.Time{}, bad
		}
		if t, ok := parseAbs(strings.ToUpper(tok), loc); ok {
			absTime, haveAbs = t, true
			continue
		}
		if t, ok := parseClock(tok); ok {
			hh, mm, ss, nsec, haveTime = t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), true
			continue
		}
		return time.Time{}, bad
	}
	if pendingNumber != nil {
		return time.Time{}, bad
	}

	t := now
	if haveAbs {
		t = absTime
	}
	if haveTime {
		t = time.Date(t.Year(), t.Month(), t.Day(), hh, mm, ss, nsec, t.Location())
	}
	var months, days int
	var dur time.Duration
	for _, r := range rels {
		u := units[r.unit]
		months += u.months * r.n
		days += u.days * r.n
		dur += u.dur * time.Duration(r.n)
	}
	if months != 0 || days != 0 {
		t = t.AddDate(0, months, days)
	}
	return t.Add(dur), nil
}

// parseClock parses HH:MM[:SS[.frac]].
func parseClock(s string) (time.Time, bool) {
	for _, layout := range []string{"15:04:05.999999999", "15:04:05", "15:04"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}
