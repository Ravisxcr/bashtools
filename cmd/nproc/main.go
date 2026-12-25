// nproc - print the number of processing units available (GNU coreutils
// style).
package main

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

const usage = `Usage: nproc [OPTION]...
Print the number of processing units available to the current process,
which may be less than the number of online processors.

      --all       print the number of installed processors
      --ignore=N  if possible, exclude N processing units
      --help      display this help and exit
      --version   output version information and exit

Like GNU nproc, the OMP_NUM_THREADS and OMP_THREAD_LIMIT environment
variables override and cap the result (unless --all is given). The
available count honours the process's CPU affinity mask; --all counts the
logical processors in all processor groups. The result is never below 1.
`

var procGetActiveProcessorCount = syscall.NewLazyDLL("kernel32.dll").NewProc("GetActiveProcessorCount")

const allProcessorGroups = 0xFFFF

// installed returns the number of logical processors in all groups.
func installed() int {
	if procGetActiveProcessorCount.Find() == nil {
		if r, _, _ := procGetActiveProcessorCount.Call(allProcessorGroups); r > 0 {
			return int(r)
		}
	}
	return runtime.NumCPU()
}

// ompValue parses the first element of an OpenMP list such as "4,2,1".
// It returns 0 if the value is unset or invalid.
func ompValue(s string) int {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, ','); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	n, err := strconv.ParseUint(s, 10, 31)
	if err != nil {
		return 0
	}
	return int(n)
}

// count computes the result from the raw processor counts, the OMP
// environment values and the --ignore amount.
func count(all bool, available, total int, ompThreads, ompLimit string, ignore uint64) int {
	n := available
	if all {
		n = total
	} else {
		if v := ompValue(ompThreads); v > 0 {
			n = v
		}
		if l := ompValue(ompLimit); l > 0 && n > l {
			n = l
		}
	}
	if uint64(n) <= ignore {
		return 1
	}
	n -= int(ignore)
	if n < 1 {
		n = 1
	}
	return n
}

func main() {
	all := false
	var ignore uint64
	args := os.Args[1:]
	setIgnore := func(v string) {
		n, err := strconv.ParseUint(strings.TrimSpace(v), 10, 64)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nproc: invalid number: '%s'\n", v)
			os.Exit(1)
		}
		ignore = n
	}
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "--":
			if len(args) > 0 {
				fatalUsage(fmt.Sprintf("extra operand '%s'", args[0]))
			}
		case strings.HasPrefix(arg, "--"):
			name, val, hasVal := strings.Cut(arg[2:], "=")
			switch name {
			case "all":
				if hasVal {
					fatalUsage("option '--all' doesn't allow an argument")
				}
				all = true
			case "ignore":
				if !hasVal {
					if len(args) == 0 {
						fatalUsage("option '--ignore' requires an argument")
					}
					val, args = args[0], args[1:]
				}
				setIgnore(val)
			case "help":
				fmt.Print(usage)
				return
			case "version":
				fmt.Println("nproc (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		case strings.HasPrefix(arg, "-") && arg != "-":
			fatalUsage(fmt.Sprintf("invalid option -- '%c'", arg[1]))
		default:
			fatalUsage(fmt.Sprintf("extra operand '%s'", arg))
		}
	}
	fmt.Println(count(all, runtime.NumCPU(), installed(), os.Getenv("OMP_NUM_THREADS"), os.Getenv("OMP_THREAD_LIMIT"), ignore))
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "nproc: %s\nTry 'nproc --help' for more information.\n", msg)
	os.Exit(1)
}
