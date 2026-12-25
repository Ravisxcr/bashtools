// htop - interactive process viewer (htop style).
package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"

	"wintools/internal/proc"
)

const usage = `Usage: htop [OPTION]...
Interactive process viewer: CPU and memory meters, a sortable process list
or tree, incremental search, filtering, tagging and killing.

  -d, --delay=DELAY        update every DELAY tenths of a second (default 15)
  -u, --user=USER[,...]    show only processes of USER (wildcards allowed)
  -p, --pid=PID[,...]      show only the given process IDs
  -s, --sort-key=COLUMN    sort by COLUMN: PID USER NLWP M_VIRT M_RESIDENT
                           PERCENT_CPU PERCENT_MEM TIME COMM (or a column
                           title such as CPU% MEM% RES TIME+)
  -t, --tree               start in tree view
  -C, --no-color           monochrome display
  -M, --no-mouse           do not use the mouse
  -h, --help               display this help and exit
  -V, --version            output version information and exit

Keys: arrows/PgUp/PgDn/Home/End move, F3 or / search, F4 or \ filter,
F5 or t tree, F6 or < > sort column, P M T sort by CPU/MEM/TIME, I invert,
u user, Space tag, F9 or k kill (asks for confirmation), F1 or h help,
F10 or q quit. Mouse: click a row to select, a column title to sort.

Per-CPU bars come from NtQuerySystemInformation (first 64 CPUs). The load
average is shown as N/A because Windows has none. A graceful kill (15)
posts WM_CLOSE to the process's windows; 9 calls TerminateProcess.
`

type options struct {
	delay   time.Duration
	users   string
	pids    map[uint32]bool
	sortCol int
	tree    bool
	noColor bool
	noMouse bool
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "htop: %s\nTry 'htop --help' for more information.\n", msg)
	os.Exit(2)
}

func parseArgs(args []string) options {
	o := options{delay: 1500 * time.Millisecond, sortCol: colCPU}
	apply := func(opt, v string) {
		switch opt {
		case "d":
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 36000 {
				fatalUsage(fmt.Sprintf("invalid delay '%s'", v))
			}
			o.delay = time.Duration(n) * 100 * time.Millisecond
		case "u":
			o.users = v
		case "p":
			pids, err := proc.ParsePIDs(v)
			if err != nil {
				fatalUsage(fmt.Sprintf("invalid PID list '%s'", v))
			}
			if o.pids == nil {
				o.pids = map[uint32]bool{}
			}
			for _, p := range pids {
				o.pids[p] = true
			}
		case "s":
			c, ok := sortColumn(v)
			if !ok {
				fatalUsage(fmt.Sprintf("invalid sort column '%s'", v))
			}
			o.sortCol = c
		}
	}
	long := map[string]string{"delay": "d", "user": "u", "pid": "p", "sort-key": "s"}
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "--help":
			fmt.Print(usage)
			os.Exit(0)
		case arg == "--version":
			fmt.Println("htop (wintools) 0.1")
			os.Exit(0)
		case arg == "--tree":
			o.tree = true
		case arg == "--no-color" || arg == "--no-colour":
			o.noColor = true
		case arg == "--no-mouse":
			o.noMouse = true
		case strings.HasPrefix(arg, "--"):
			name, v, hasV := strings.Cut(arg[2:], "=")
			short, ok := long[name]
			if !ok {
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
			if !hasV {
				if len(args) == 0 {
					fatalUsage(fmt.Sprintf("option '--%s' requires an argument", name))
				}
				v, args = args[0], args[1:]
			}
			apply(short, v)
		case strings.HasPrefix(arg, "-") && len(arg) > 1:
			cl := arg[1:]
			for i := 0; i < len(cl); i++ {
				switch c := cl[i]; c {
				case 'h':
					fmt.Print(usage)
					os.Exit(0)
				case 'V':
					fmt.Println("htop (wintools) 0.1")
					os.Exit(0)
				case 't':
					o.tree = true
				case 'C':
					o.noColor = true
				case 'M':
					o.noMouse = true
				case 'd', 'u', 'p', 's':
					v := cl[i+1:]
					if v == "" {
						if len(args) == 0 {
							fatalUsage(fmt.Sprintf("option requires an argument -- '%c'", c))
						}
						v, args = args[0], args[1:]
					}
					apply(string(c), v)
					i = len(cl)
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", c))
				}
			}
		default:
			fatalUsage(fmt.Sprintf("unexpected argument '%s'", arg))
		}
	}
	return o
}

func main() {
	o := parseArgs(os.Args[1:])
	os.Exit(run(o))
}

func run(o options) int {
	smp := newSampler()
	first, err := smp.sample()
	if err != nil {
		fmt.Fprintf(os.Stderr, "htop: cannot enumerate processes: %v\n", err)
		return 1
	}
	s, err := tcell.NewScreen()
	if err == nil {
		err = s.Init()
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "htop: cannot open the console: %v\n", err)
		return 1
	}
	defer s.Fini()
	if !o.noMouse {
		s.EnableMouse(tcell.MouseButtonEvents)
	}
	w, h := s.Size()
	m := newModel(w, h)
	m.users, m.pids, m.sortCol, m.tree, m.color = o.users, o.pids, o.sortCol, o.tree, !o.noColor
	m.self = uint32(os.Getpid())
	m.kill = sendSignal
	m.setSnapshot(first)

	// Background refresh: a short first interval so CPU% appears quickly.
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		wait := 300 * time.Millisecond
		if o.delay < wait {
			wait = o.delay
		}
		for {
			select {
			case <-stop:
				return
			case <-time.After(wait):
			}
			if snap, err := smp.sample(); err == nil {
				s.PostEvent(tcell.NewEventInterrupt(snap))
			}
			wait = o.delay
		}
	}()

	for !m.quit {
		m.draw(s)
		if m.sync {
			m.sync = false
			s.Sync()
		} else {
			s.Show()
		}
		switch ev := s.PollEvent().(type) {
		case nil:
			return 0
		case *tcell.EventResize:
			m.resize(ev.Size())
			m.sync = true
		case *tcell.EventKey:
			m.handleKey(ev)
		case *tcell.EventMouse:
			m.handleMouse(ev)
		case *tcell.EventInterrupt:
			if snap, ok := ev.Data().(*snapshot); ok {
				m.setSnapshot(snap)
			}
		}
	}
	return 0
}
