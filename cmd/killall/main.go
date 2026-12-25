// killall - kill processes by name (psmisc style, Windows mapping).
package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"wintools/internal/pmatch"
	"wintools/internal/proc"
)

const usage = `Usage: killall [OPTION]... [--] NAME...
       killall -l, --list
       killall -V, --version

  -e, --exact         require exact match for very long names (always the
                      case here: names are never truncated)
  -I, --ignore-case   case insensitive process name match
  -i, --interactive   ask for confirmation before killing
  -l, --list          list all known signal names
  -q, --quiet         don't print complaints
  -r, --regexp        interpret NAME as an extended regular expression
                      (Go RE2 syntax, unanchored)
  -s, --signal SIGNAL, -SIGNAL
                      send this signal instead of SIGTERM
  -u, --user USER     kill only process(es) running as USER
  -v, --verbose       report if the signal was successfully sent
  -w, --wait          wait for processes to die
  -V, --version       display version information
      --help          display this help and exit

NAME is matched against the whole image name, with or without ".exe"
("notepad" and "notepad.exe" both select notepad.exe); case-sensitive unless
-I. A NAME containing '\' or '/' is compared to the full executable path
(case-insensitively, as Windows paths are).

Windows mapping (same as kill and pkill):
  KILL (9)   TerminateProcess (exit code 137).
  0          existence check only; nothing is sent.
  any other  WM_CLOSE is posted to the process's top-level windows. A process
  signal     without windows is NOT killed and an error is printed; use -9.

killall never signals itself, PID 0, or any of its ancestors.

Exit status: 0 if at least one process was killed for each NAME, 1 otherwise
(including usage errors).
`

type options struct {
	ignoreCase, interactive, quiet, regex, verbose, wait bool
	signal                                               int
	users                                                []string
	names                                                []string
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

type exitErr struct {
	msg  string
	code int
	out  bool // message goes to stdout
}

func parseArgs(args []string) (options, *exitErr) {
	o := options{signal: 15}
	bad := func(format string, a ...any) *exitErr {
		return &exitErr{msg: "killall: " + fmt.Sprintf(format, a...) + "\nTry 'killall --help' for more information.\n", code: 1}
	}
	setSig := func(s string) *exitErr {
		n, ok := pmatch.SigNum(s)
		if !ok {
			return &exitErr{msg: fmt.Sprintf("killall: %s: unknown signal; killall -l lists signals.\n", s), code: 1}
		}
		o.signal = n
		return nil
	}
	list := false
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "--":
			o.names = append(o.names, args...)
			args = nil
		case arg == "-" || !strings.HasPrefix(arg, "-"):
			o.names = append(o.names, arg)
		case strings.HasPrefix(arg, "--"):
			name, val, hasVal := strings.Cut(arg[2:], "=")
			if hasVal && name != "signal" && name != "user" {
				return o, bad("option '--%s' doesn't allow an argument", name)
			}
			need := func() (string, *exitErr) {
				if hasVal {
					return val, nil
				}
				if len(args) == 0 {
					return "", bad("option '--%s' requires an argument", name)
				}
				v := args[0]
				args = args[1:]
				return v, nil
			}
			switch name {
			case "exact":
			case "ignore-case":
				o.ignoreCase = true
			case "interactive":
				o.interactive = true
			case "list":
				list = true
			case "quiet":
				o.quiet = true
			case "regexp":
				o.regex = true
			case "verbose":
				o.verbose = true
			case "wait":
				o.wait = true
			case "signal", "user":
				v, e := need()
				if e != nil {
					return o, e
				}
				if name == "signal" {
					if e := setSig(v); e != nil {
						return o, e
					}
				} else {
					o.users = append(o.users, v)
				}
			case "help":
				return o, &exitErr{msg: usage, out: true}
			case "version":
				return o, &exitErr{msg: "killall (wintools) 0.1\n", out: true}
			default:
				return o, bad("unrecognized option '%s'", arg)
			}
		default:
			if n, ok := pmatch.SigNum(arg[1:]); ok {
				o.signal = n
				continue
			}
			short := arg[1:]
			for i := 0; i < len(short); i++ {
				ch := short[i]
				switch ch {
				case 'e':
				case 'I':
					o.ignoreCase = true
				case 'i':
					o.interactive = true
				case 'l':
					list = true
				case 'q':
					o.quiet = true
				case 'r':
					o.regex = true
				case 'v':
					o.verbose = true
				case 'w':
					o.wait = true
				case 'V':
					return o, &exitErr{msg: "killall (wintools) 0.1\n", out: true}
				case 's', 'u':
					v := short[i+1:]
					i = len(short)
					if v == "" {
						if len(args) == 0 {
							return o, bad("option requires an argument -- '%c'", ch)
						}
						v, args = args[0], args[1:]
					}
					if ch == 's' {
						if e := setSig(v); e != nil {
							return o, e
						}
					} else {
						o.users = append(o.users, v)
					}
				default:
					return o, bad("invalid option -- '%c'", ch)
				}
			}
		}
	}
	if list {
		return o, &exitErr{msg: signalList(), out: true}
	}
	if len(o.names) == 0 {
		return o, &exitErr{msg: usage, code: 1}
	}
	return o, nil
}

// signalList returns the names known to -s, wrapped like psmisc.
func signalList() string {
	var sb strings.Builder
	col := 0
	for _, s := range pmatch.Signals {
		if col > 0 && col+1+len(s.Name) > 79 {
			sb.WriteByte('\n')
			col = 0
		}
		if col > 0 {
			sb.WriteByte(' ')
			col++
		}
		sb.WriteString(s.Name)
		col += len(s.Name)
	}
	sb.WriteByte('\n')
	return sb.String()
}

// matcher selects processes for one NAME.
type matcher struct {
	re   *regexp.Regexp
	path string // non-empty: compare with the full image path
}

func newMatcher(name string, o *options) (*matcher, error) {
	if !o.regex && strings.ContainsAny(name, `\/`) {
		return &matcher{path: filepath.Clean(name)}, nil
	}
	p := name
	if !o.regex {
		p = "^(?:" + regexp.QuoteMeta(name) + ")$"
	}
	if o.ignoreCase {
		p = "(?i)" + p
	}
	re, err := regexp.Compile(p)
	if err != nil {
		return nil, err
	}
	return &matcher{re: re}, nil
}

func (m *matcher) match(p *proc.Info) bool {
	if m.path != "" {
		if p.Path == "" {
			return false
		}
		return strings.EqualFold(p.Path, m.path) || strings.EqualFold(p.Path, m.path+".exe")
	}
	return pmatch.MatchName(m.re, p.Name)
}

func userMatch(users []string, u string) bool {
	if len(users) == 0 {
		return true
	}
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

// candidates returns the processes of list that may be signalled: not PID 0,
// not self and not an ancestor of self.
func candidates(list []proc.Info, self uint32) []proc.Info {
	skip := pmatch.Ancestors(list, self)
	var out []proc.Info
	for _, p := range list {
		if p.PID == 0 || p.PID == self || skip[p.PID] {
			continue
		}
		out = append(out, p)
	}
	return out
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	o, e := parseArgs(args)
	if e != nil {
		if e.out {
			fmt.Fprint(stdout, e.msg)
		} else {
			fmt.Fprint(stderr, e.msg)
		}
		return e.code
	}
	matchers := make([]*matcher, len(o.names))
	for i, n := range o.names {
		m, err := newMatcher(n, &o)
		if err != nil {
			fmt.Fprintf(stderr, "killall: Bad regular expression: %s\n", strings.TrimPrefix(err.Error(), "error parsing regexp: "))
			return 1
		}
		matchers[i] = m
	}
	list, err := proc.List()
	if err != nil {
		fmt.Fprintf(stderr, "killall: cannot enumerate processes: %v\n", err)
		return 1
	}
	procs := candidates(list, uint32(os.Getpid()))
	in := bufio.NewReader(stdin)

	status := 0
	killed := map[uint32]bool{}
	var waitFor []uint32
	for i, m := range matchers {
		found, ok := 0, 0
		for j := range procs {
			p := &procs[j]
			if !m.match(p) || !userMatch(o.users, p.User) {
				continue
			}
			found++
			if killed[p.PID] {
				ok++
				continue
			}
			if o.interactive {
				fmt.Fprintf(stdout, "Kill %s(%d) ? (y/N) ", p.Name, p.PID)
				line, _ := in.ReadString('\n')
				ans := strings.TrimSpace(line)
				if ans != "y" && ans != "Y" {
					continue
				}
			}
			if err := pmatch.Send(p.PID, o.signal); err != nil {
				if !o.quiet {
					fmt.Fprintf(stderr, "%s(%d): %s\n", p.Name, p.PID, err)
				}
				continue
			}
			ok++
			killed[p.PID] = true
			waitFor = append(waitFor, p.PID)
			if o.verbose {
				fmt.Fprintf(stdout, "Killed %s(%d) with signal %d\n", p.Name, p.PID, o.signal)
			}
		}
		if found == 0 && !o.quiet {
			fmt.Fprintf(stderr, "%s: no process found\n", o.names[i])
		}
		if ok == 0 {
			status = 1
		}
	}
	if o.wait && o.signal != 0 {
		waitDead(waitFor)
	}
	return status
}

// waitDead polls until every pid has exited.
func waitDead(pids []uint32) {
	for len(pids) > 0 {
		alive := pids[:0]
		for _, pid := range pids {
			if pmatch.Send(pid, 0) == nil {
				alive = append(alive, pid)
			}
		}
		pids = alive
		if len(pids) > 0 {
			time.Sleep(50 * time.Millisecond)
		}
	}
}
