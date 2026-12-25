// ps - report a snapshot of the current processes (procps style).
package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"wintools/internal/proc"
)

const usage = `Usage: ps [OPTION]...
Display a one-time list of processes.

  -e, -A, -a, -x        select all processes (the default; -a and -x are
                        accepted and ignored)
  -f                    full format: USER PID PPID THREADS START TIME CMD
  -u USER[,USER...]     select processes owned by USER (wildcards ok)
  -p PID[,PID...]       select by process ID
  -C NAME[,NAME...]     select by image name (wildcards ok, ".exe" optional)
  -o COLUMNS            user-defined output columns, comma separated:
                          pid ppid user name time rss vsz threads start cmd
                        (aliases: comm, cpu, nlwp; "col=HEADER" renames)
      --sort=[-]KEY     sort by KEY (same names as columns, plus pcpu);
                        a leading '-' sorts descending; comma separated
      --no-headers      do not print the header line
      --help            display this help and exit
      --version         output version information and exit

Several selection options (-u, -p, -C) are ORed together. The default output
is PID and NAME. Windows has no controlling terminal, so there is no TTY
column. TIME is cumulative CPU time (HH:MM:SS), RSS is the working set and
VSZ the private (committed) bytes, both in KiB. Details of processes that
cannot be opened (protected or owned by other users) are left blank.
Exit status is 1 if no process was selected.
`

type column struct {
	header string
	right  bool
	get    func(p *proc.Info, now time.Time) string
}

func kib(n uint64, ok bool) string {
	if !ok {
		return ""
	}
	return strconv.FormatUint(n/1024, 10)
}

var columns = map[string]column{
	"pid":  {"PID", true, func(p *proc.Info, _ time.Time) string { return strconv.Itoa(int(p.PID)) }},
	"ppid": {"PPID", true, func(p *proc.Info, _ time.Time) string { return strconv.Itoa(int(p.PPID)) }},
	"user": {"USER", false, func(p *proc.Info, _ time.Time) string { return p.User }},
	"name": {"NAME", false, func(p *proc.Info, _ time.Time) string { return p.Name }},
	"cpu": {"TIME", true, func(p *proc.Info, _ time.Time) string {
		if !p.Access {
			return ""
		}
		return proc.FormatCPUTime(p.CPUTime)
	}},
	"rss":     {"RSS", true, func(p *proc.Info, _ time.Time) string { return kib(p.WorkingSet, p.Access) }},
	"vsz":     {"VSZ", true, func(p *proc.Info, _ time.Time) string { return kib(p.Private, p.Access) }},
	"threads": {"THREADS", true, func(p *proc.Info, _ time.Time) string { return strconv.Itoa(int(p.Threads)) }},
	"start":   {"START", true, func(p *proc.Info, now time.Time) string { return proc.FormatStart(p.Start, now) }},
	"cmd":     {"CMD", false, func(p *proc.Info, _ time.Time) string { return p.Cmd() }},
}

// columnKey maps column names and aliases to the columns map key.
func columnKey(s string) (string, bool) {
	s = strings.ToLower(s)
	switch s {
	case "comm":
		s = "name"
	case "time", "cputime":
		s = "cpu"
	case "nlwp", "thcount":
		s = "threads"
	case "stime":
		s = "start"
	case "args", "command":
		s = "cmd"
	}
	_, ok := columns[s]
	return s, ok
}

// parseColumns turns -o specs ("pid,name=Image") into output columns.
func parseColumns(specs []string) ([]column, error) {
	var out []column
	for _, spec := range specs {
		for _, item := range proc.SplitList(spec) {
			name, header, renamed := strings.Cut(item, "=")
			key, ok := columnKey(name)
			if !ok {
				return nil, fmt.Errorf("unknown output column '%s'", name)
			}
			c := columns[key]
			if renamed {
				c.header = header
			}
			out = append(out, c)
		}
	}
	return out, nil
}

func buildTable(list []proc.Info, cols []column, now time.Time, noHeaders bool) string {
	headers := make([]string, len(cols))
	right := make([]bool, len(cols))
	for i, c := range cols {
		headers[i], right[i] = c.header, c.right
	}
	rows := make([][]string, len(list))
	for i := range list {
		row := make([]string, len(cols))
		for j, c := range cols {
			row[j] = c.get(&list[i], now)
		}
		rows[i] = row
	}
	return proc.FormatTable(headers, rows, right, noHeaders)
}

func fatal(msg string) {
	fmt.Fprintf(os.Stderr, "ps: %s\n", msg)
	fmt.Fprintln(os.Stderr, "Try 'ps --help' for more information.")
	os.Exit(1)
}

func main() {
	var (
		full      bool
		noHeaders bool
		oSpecs    []string
		filter    proc.Filter
		sortKeys  = []proc.SortKey{{Field: "pid"}}
	)
	args := os.Args[1:]

	addPIDs := func(v string) {
		pids, err := proc.ParsePIDs(v)
		if err != nil {
			fatal(err.Error())
		}
		filter.AddPIDs(pids)
	}
	setSort := func(v string) {
		k, err := proc.ParseSort(v)
		if err != nil {
			fatal(err.Error())
		}
		sortKeys = k
	}
	// value fetches an option argument from the next word.
	value := func(opt string) string {
		if len(args) == 0 {
			fatal(fmt.Sprintf("option requires an argument -- '%s'", opt))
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
			if len(args) > 0 {
				fatal(fmt.Sprintf("unexpected argument '%s'", args[0]))
			}
		case arg == "--help":
			fmt.Print(usage)
			return
		case arg == "--version":
			fmt.Println("ps (wintools) 0.1")
			return
		case arg == "--no-headers" || arg == "--no-heading":
			noHeaders = true
		case arg == "--sort":
			setSort(value("sort"))
		case strings.HasPrefix(arg, "--sort="):
			setSort(strings.TrimPrefix(arg, "--sort="))
		case strings.HasPrefix(arg, "--pid="):
			addPIDs(strings.TrimPrefix(arg, "--pid="))
		case strings.HasPrefix(arg, "--user="):
			filter.Users = append(filter.Users, proc.SplitList(strings.TrimPrefix(arg, "--user="))...)
		case strings.HasPrefix(arg, "--format="):
			oSpecs = append(oSpecs, strings.TrimPrefix(arg, "--format="))
		case strings.HasPrefix(arg, "--"):
			fatal(fmt.Sprintf("unrecognized option '%s'", arg))
		case strings.HasPrefix(arg, "-") && len(arg) > 1:
			cluster := arg[1:]
			for i := 0; i < len(cluster); i++ {
				c := cluster[i]
				switch c {
				case 'e', 'A', 'a', 'x':
				case 'f':
					full = true
				case 'u', 'p', 'C', 'o':
					v := cluster[i+1:]
					if v == "" {
						v = value(string(c))
					}
					switch c {
					case 'u':
						filter.Users = append(filter.Users, proc.SplitList(v)...)
					case 'p':
						addPIDs(v)
					case 'C':
						filter.Names = append(filter.Names, proc.SplitList(v)...)
					case 'o':
						oSpecs = append(oSpecs, v)
					}
					i = len(cluster)
				default:
					fatal(fmt.Sprintf("invalid option -- '%c'", c))
				}
			}
		default:
			fatal(fmt.Sprintf("unexpected argument '%s'", arg))
		}
	}

	switch {
	case len(oSpecs) == 0 && full:
		oSpecs = []string{"user,pid,ppid,threads,start,time,cmd"}
	case len(oSpecs) == 0:
		oSpecs = []string{"pid,name"}
	}
	cols, err := parseColumns(oSpecs)
	if err != nil {
		fatal(err.Error())
	}

	list, err := proc.List()
	if err != nil {
		fmt.Fprintf(os.Stderr, "ps: cannot enumerate processes: %v\n", err)
		os.Exit(1)
	}
	list = filter.Apply(list)
	proc.Sort(list, sortKeys)
	if len(list) == 0 {
		if !noHeaders {
			fmt.Print(buildTable(nil, cols, time.Now(), false))
		}
		os.Exit(1)
	}
	fmt.Print(buildTable(list, cols, time.Now(), noHeaders))
}
