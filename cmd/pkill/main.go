// pkill - signal processes selected by name and other attributes (procps
// style).
package main

import (
	"os"

	"wintools/internal/pmatch"
)

const usage = `Usage: pkill [-SIGNAL] [OPTION]... [PATTERN]
Send a signal (default TERM) to every process whose name matches the extended
regular expression PATTERN (Go RE2 syntax) and that satisfies all other
given criteria.

  -SIGNAL, --signal=SIGNAL  signal to send, by name (TERM, SIGKILL, hup) or
                            number
  -e, --echo                display what is killed
  -c, --count               print the number of processes signalled
  -f, --full                match PATTERN against the full command line
  -i, --ignore-case         match case-insensitively
  -x, --exact               PATTERN must match the whole name (or command line)
  -n, --newest              select only the most recently started process
  -o, --oldest              select only the least recently started process
  -v, --inverse             negate the matching
  -u, --euid=USER[,...]     only processes owned by USER (name, domain optional)
  -U, --uid=USER[,...]      same as -u (Windows has no separate real user)
  -P, --parent=PPID[,...]   only processes whose parent is PPID
  -h, --help                display this help and exit
  -V, --version             output version information and exit

Windows mapping (same as kill):
  KILL (9)   TerminateProcess (exit code 137).
  0          existence check only; nothing is sent.
  any other  WM_CLOSE is posted to the process's top-level windows. A process
  signal     without windows is NOT killed and an error is printed; use -9.

Matching works as in pgrep: PATTERN is tried against the image name with and
without ".exe"; -f uses the full command line where readable. pkill never
signals itself, PID 0, or any of its ancestors (the shell or script that
started it).

Exit status: 0 if at least one process was signalled, 1 if none matched, 2
for a syntax error, 3 if processes matched but none could be signalled or on
another fatal error.
`

func main() {
	os.Exit(pmatch.Main("pkill", usage, os.Args[1:], os.Stdout, os.Stderr))
}
