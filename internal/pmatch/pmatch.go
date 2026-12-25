// Package pmatch implements process selection and signalling shared by pgrep
// and pkill (procps style). Matching and argument parsing are platform
// independent; signal delivery and command-line lookup live in
// pmatch_windows.go.
package pmatch

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"wintools/internal/proc"
)

// Exit codes shared by pgrep and pkill.
const (
	ExitMatch   = 0
	ExitNone    = 1
	ExitSyntax  = 2
	ExitFatal   = 3
	defaultTerm = 15
)

// Signals known by name, with their conventional Linux numbers.
var Signals = []struct {
	Name string
	Num  int
}{
	{"HUP", 1}, {"INT", 2}, {"QUIT", 3}, {"ILL", 4}, {"TRAP", 5}, {"ABRT", 6},
	{"BUS", 7}, {"FPE", 8}, {"KILL", 9}, {"USR1", 10}, {"SEGV", 11}, {"USR2", 12},
	{"PIPE", 13}, {"ALRM", 14}, {"TERM", 15},
}

// SigNum parses a signal name (TERM, SIGTERM, term) or number (0-64).
func SigNum(s string) (int, bool) {
	if n, err := strconv.Atoi(s); err == nil {
		if n >= 0 && n <= 64 && !strings.HasPrefix(s, "+") && !strings.HasPrefix(s, "-") {
			return n, true
		}
		return 0, false
	}
	u := strings.TrimPrefix(strings.ToUpper(s), "SIG")
	for _, sg := range Signals {
		if sg.Name == u {
			return sg.Num, true
		}
	}
	return 0, false
}

// SigName returns the name of signal n without the SIG prefix, or "".
func SigName(n int) string {
	for _, sg := range Signals {
		if sg.Num == n {
			return sg.Name
		}
	}
	return ""
}

// Config is a parsed pgrep/pkill command line.
type Config struct {
	Pattern     string
	HasPattern  bool
	Full        bool // -f: match the full command line
	IgnoreCase  bool // -i
	Exact       bool // -x
	Invert      bool // -v
	Newest      bool // -n
	Oldest      bool // -o
	Users       []string
	Parents     []uint32
	Count       bool   // -c
	ListName    bool   // -l (pgrep)
	ListFull    bool   // -a (pgrep)
	Delim       string // -d (pgrep)
	Echo        bool   // -e (pkill)
	Signal      int    // pkill
	Help        bool
	Version     bool
	re          *regexp.Regexp
	excludeAnc  bool
	selfPID     uint32
	commandLine func(pid uint32) string
}

// UsageError is a command-line syntax error (exit status 2).
type UsageError struct{ Msg string }

func (e *UsageError) Error() string { return e.Msg }

func usageErr(format string, a ...any) error { return &UsageError{fmt.Sprintf(format, a...)} }

// Parse parses the arguments of pgrep (kill == false) or pkill.
func Parse(kill bool, args []string) (Config, error) {
	c := Config{Delim: "\n", Signal: defaultTerm}
	var operands []string

	addList := func(opt, v string, users bool) error {
		for _, f := range proc.SplitList(v) {
			if users {
				c.Users = append(c.Users, f)
				continue
			}
			n, err := strconv.ParseUint(f, 10, 32)
			if err != nil {
				return usageErr("invalid argument '%s' for '%s'", f, opt)
			}
			c.Parents = append(c.Parents, uint32(n))
		}
		if v == "" || len(proc.SplitList(v)) == 0 {
			return usageErr("invalid argument '%s' for '%s'", v, opt)
		}
		return nil
	}
	setSignal := func(s string) error {
		n, ok := SigNum(s)
		if !ok {
			return usageErr("Unknown signal \"%s\".", s)
		}
		c.Signal = n
		return nil
	}

	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		next := func(opt string) (string, error) {
			if len(args) == 0 {
				return "", usageErr("option requires an argument -- '%s'", opt)
			}
			v := args[0]
			args = args[1:]
			return v, nil
		}
		switch {
		case arg == "--":
			operands = append(operands, args...)
			args = nil
		case arg == "-" || !strings.HasPrefix(arg, "-"):
			operands = append(operands, arg)
		case strings.HasPrefix(arg, "--"):
			name, val, hasVal := strings.Cut(arg[2:], "=")
			need := func() (string, error) {
				if hasVal {
					return val, nil
				}
				if len(args) == 0 {
					return "", usageErr("option '--%s' requires an argument", name)
				}
				v := args[0]
				args = args[1:]
				return v, nil
			}
			noVal := func() error {
				if hasVal {
					return usageErr("option '--%s' doesn't allow an argument", name)
				}
				return nil
			}
			var err error
			var v string
			switch name {
			case "full":
				c.Full, err = true, noVal()
			case "ignore-case":
				c.IgnoreCase, err = true, noVal()
			case "exact":
				c.Exact, err = true, noVal()
			case "inverse":
				c.Invert, err = true, noVal()
			case "newest":
				c.Newest, err = true, noVal()
			case "oldest":
				c.Oldest, err = true, noVal()
			case "count":
				c.Count, err = true, noVal()
			case "euid", "uid":
				if v, err = need(); err == nil {
					err = addList("--"+name, v, true)
				}
			case "parent":
				if v, err = need(); err == nil {
					err = addList("--"+name, v, false)
				}
			case "list-name", "list-full", "delimiter":
				if kill {
					return c, usageErr("unrecognized option '%s'", arg)
				}
				switch name {
				case "list-name":
					c.ListName, err = true, noVal()
				case "list-full":
					c.ListFull, err = true, noVal()
				default:
					c.Delim, err = need()
				}
			case "echo", "signal":
				if !kill {
					return c, usageErr("unrecognized option '%s'", arg)
				}
				if name == "echo" {
					c.Echo, err = true, noVal()
				} else if v, err = need(); err == nil {
					err = setSignal(v)
				}
			case "help":
				c.Help = true
				return c, nil
			case "version":
				c.Version = true
				return c, nil
			default:
				return c, usageErr("unrecognized option '%s'", arg)
			}
			if err != nil {
				return c, err
			}
		default:
			// pkill -SIGNAL (only when the whole word is a signal).
			if kill {
				if n, ok := SigNum(arg[1:]); ok {
					c.Signal = n
					continue
				}
			}
			short := arg[1:]
			for i := 0; i < len(short); i++ {
				ch := short[i]
				value := func() (string, error) {
					v := short[i+1:]
					i = len(short)
					if v == "" {
						return next(string(ch))
					}
					return v, nil
				}
				var err error
				var v string
				switch ch {
				case 'f':
					c.Full = true
				case 'i':
					c.IgnoreCase = true
				case 'x':
					c.Exact = true
				case 'v':
					c.Invert = true
				case 'n':
					c.Newest = true
				case 'o':
					c.Oldest = true
				case 'c':
					c.Count = true
				case 'h':
					c.Help = true
					return c, nil
				case 'V':
					c.Version = true
					return c, nil
				case 'u', 'U':
					if v, err = value(); err == nil {
						err = addList("-"+string(ch), v, true)
					}
				case 'P':
					if v, err = value(); err == nil {
						err = addList("-P", v, false)
					}
				case 'l', 'a', 'd':
					if kill {
						return c, usageErr("invalid option -- '%c'", ch)
					}
					switch ch {
					case 'l':
						c.ListName = true
					case 'a':
						c.ListFull = true
					default:
						c.Delim, err = value()
					}
				case 'e':
					if !kill {
						return c, usageErr("invalid option -- '%c'", ch)
					}
					c.Echo = true
				default:
					return c, usageErr("invalid option -- '%c'", ch)
				}
				if err != nil {
					return c, err
				}
			}
		}
	}

	switch {
	case len(operands) > 1:
		return c, usageErr("only one pattern can be provided")
	case len(operands) == 1:
		c.Pattern, c.HasPattern = operands[0], true
	case len(c.Users) == 0 && len(c.Parents) == 0:
		return c, usageErr("no matching criteria specified")
	}
	if c.Newest && c.Oldest {
		return c, usageErr("-n and -o are mutually exclusive")
	}
	if err := c.compile(); err != nil {
		return c, err
	}
	c.excludeAnc = kill
	return c, nil
}

func (c *Config) compile() error {
	if !c.HasPattern {
		return nil
	}
	p := c.Pattern
	if c.Exact {
		p = "^(?:" + p + ")$"
	}
	if c.IgnoreCase {
		p = "(?i)" + p
	}
	re, err := regexp.Compile(p)
	if err != nil {
		return usageErr("invalid pattern '%s': %v", c.Pattern, strings.TrimPrefix(err.Error(), "error parsing regexp: "))
	}
	c.re = re
	return nil
}

// MatchName reports whether re matches the image name either as is
// ("notepad.exe") or without a trailing ".exe" ("notepad").
func MatchName(re *regexp.Regexp, name string) bool {
	if re.MatchString(name) {
		return true
	}
	if len(name) > 4 && strings.EqualFold(name[len(name)-4:], ".exe") {
		return re.MatchString(name[:len(name)-4])
	}
	return false
}

func userMatch(users []string, u string) bool {
	if u == "" {
		return false
	}
	for _, want := range users {
		if i := strings.LastIndexByte(want, '\\'); i >= 0 {
			want = want[i+1:]
		}
		if strings.EqualFold(want, u) {
			return true
		}
	}
	return false
}

// cmdline returns the command line used for -f and -a.
func (c *Config) cmdline(p *proc.Info) string {
	if c.commandLine != nil {
		if s := c.commandLine(p.PID); s != "" {
			return s
		}
	}
	return p.Cmd()
}

// matches applies the selection criteria (before -v).
func (c *Config) matches(p *proc.Info) bool {
	if c.re != nil {
		if c.Full {
			if !c.re.MatchString(c.cmdline(p)) {
				return false
			}
		} else if !MatchName(c.re, p.Name) {
			return false
		}
	}
	if len(c.Users) > 0 && !userMatch(c.Users, p.User) {
		return false
	}
	if len(c.Parents) > 0 {
		ok := false
		for _, pp := range c.Parents {
			if p.PPID == pp {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

// Ancestors returns the parent chain of pid. A parent is only followed if it
// started before its child, so a reused PPID does not extend the chain.
func Ancestors(list []proc.Info, pid uint32) map[uint32]bool {
	byPID := make(map[uint32]*proc.Info, len(list))
	for i := range list {
		byPID[list[i].PID] = &list[i]
	}
	out := map[uint32]bool{}
	cur, ok := byPID[pid]
	for ok && cur.PPID != 0 && !out[cur.PPID] && cur.PPID != cur.PID {
		parent, found := byPID[cur.PPID]
		if !found {
			break
		}
		if !parent.Start.IsZero() && !cur.Start.IsZero() && parent.Start.After(cur.Start) {
			break
		}
		out[parent.PID] = true
		cur, ok = parent, true
	}
	return out
}

// Select returns the processes chosen by c from list, sorted by PID. The
// calling process (selfPID) and PID 0 are never selected; for pkill the
// caller's ancestors are excluded too.
func (c *Config) Select(list []proc.Info) []proc.Info {
	var skip map[uint32]bool
	if c.excludeAnc {
		skip = Ancestors(list, c.selfPID)
	}
	var out []proc.Info
	for i := range list {
		p := &list[i]
		if p.PID == 0 || p.PID == c.selfPID || skip[p.PID] {
			continue
		}
		if c.matches(p) != c.Invert {
			out = append(out, *p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PID < out[j].PID })
	if (c.Newest || c.Oldest) && len(out) > 1 {
		best := 0
		for i := 1; i < len(out); i++ {
			a, b := out[i].Start, out[best].Start
			if c.Newest && a.After(b) || c.Oldest && (b.IsZero() && !a.IsZero() || !a.IsZero() && a.Before(b)) {
				best = i
			}
		}
		out = out[best : best+1]
	}
	return out
}

// Main runs pgrep or pkill and returns the exit status.
func Main(prog, usage string, args []string, stdout, stderr io.Writer) int {
	kill := prog == "pkill"
	c, err := Parse(kill, args)
	if err != nil {
		fmt.Fprintf(stderr, "%s: %s\nTry '%s --help' for more information.\n", prog, err, prog)
		return ExitSyntax
	}
	if c.Help {
		fmt.Fprint(stdout, usage)
		return 0
	}
	if c.Version {
		fmt.Fprintf(stdout, "%s (wintools) 0.1\n", prog)
		return 0
	}
	list, err := proc.List()
	if err != nil {
		fmt.Fprintf(stderr, "%s: cannot enumerate processes: %v\n", prog, err)
		return ExitFatal
	}
	c.selfPID = uint32(os.Getpid())
	c.commandLine = func(pid uint32) string { s, _ := CommandLine(pid); return s }
	sel := c.Select(list)

	if !kill {
		if c.Count {
			fmt.Fprintln(stdout, len(sel))
		} else if len(sel) > 0 {
			items := make([]string, len(sel))
			for i := range sel {
				p := &sel[i]
				s := strconv.Itoa(int(p.PID))
				switch {
				case c.ListFull:
					s += " " + c.cmdline(p)
				case c.ListName:
					s += " " + p.Name
				}
				items[i] = s
			}
			fmt.Fprintln(stdout, strings.Join(items, c.Delim))
		}
		if len(sel) == 0 {
			return ExitNone
		}
		return ExitMatch
	}

	sent := 0
	for i := range sel {
		p := &sel[i]
		if err := Send(p.PID, c.Signal); err != nil {
			fmt.Fprintf(stderr, "%s: killing pid %d failed: %s\n", prog, p.PID, err)
			continue
		}
		sent++
		if c.Echo {
			fmt.Fprintf(stdout, "%s killed (pid %d)\n", p.Name, p.PID)
		}
	}
	if c.Count {
		fmt.Fprintln(stdout, sent)
	}
	switch {
	case len(sel) == 0:
		return ExitNone
	case sent == 0:
		return ExitFatal
	}
	return ExitMatch
}
