// pgrep - look up processes by name and other attributes (procps style).
package main

import (
	"os"

	"wintools/internal/pmatch"
)

const usage = `Usage: pgrep [OPTION]... [PATTERN]
List the IDs of processes whose name matches the extended regular expression
PATTERN (Go RE2 syntax) and that satisfy all other given criteria.

  -d, --delimiter=STRING    separator printed between IDs (default newline)
  -l, --list-name           list the process name as well as the ID
  -a, --list-full           list the full command line as well as the ID
  -c, --count               print the number of matching processes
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

Windows notes: the name is the image name, and PATTERN is tried against it
both with and without the ".exe" suffix, so "notepad", "notepad.exe" and
"^notepad$" all match notepad.exe. The full command line (-f, -a) is read
with NtQueryInformationProcess; when it is not readable (protected or other
users' processes) the image path, or [name], is used instead. pgrep never
lists itself or PID 0.

Exit status: 0 if one or more processes matched, 1 if none matched, 2 for a
syntax error, 3 for a fatal error.
`

func main() {
	os.Exit(pmatch.Main("pgrep", usage, os.Args[1:], os.Stdout, os.Stderr))
}
