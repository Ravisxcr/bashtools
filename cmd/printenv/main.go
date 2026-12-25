// printenv - print all or part of the environment (GNU coreutils style).
package main

import (
	"fmt"
	"os"
	"strings"
)

const usage = `Usage: printenv [OPTION]... [VARIABLE]...
Print the values of the specified environment VARIABLE(s).
If no VARIABLE is specified, print name and value pairs for them all.

  -0, --null     end each output line with NUL, not newline
      --help     display this help and exit
      --version  output version information and exit

Variable names are case-insensitive on Windows. Exit status is 1 if any
VARIABLE is not set.
`

func main() {
	end := "\n"
	var names []string

	args := os.Args[1:]
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "--":
			names = append(names, args...)
			args = nil
		case arg == "-" || !strings.HasPrefix(arg, "-"):
			names = append(names, arg)
		case strings.HasPrefix(arg, "--"):
			switch arg {
			case "--null":
				end = "\x00"
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("printenv (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			for _, opt := range arg[1:] {
				if opt != '0' {
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", opt))
				}
				end = "\x00"
			}
		}
	}

	if len(names) == 0 {
		for _, kv := range os.Environ() {
			if strings.HasPrefix(kv, "=") { // Windows per-drive cwd entries
				continue
			}
			fmt.Print(kv, end)
		}
		return
	}

	status := 0
	for _, name := range names {
		val, ok := os.LookupEnv(name)
		if !ok || name == "" || strings.Contains(name, "=") {
			status = 1
			continue
		}
		fmt.Print(val, end)
	}
	os.Exit(status)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "printenv: %s\nTry 'printenv --help' for more information.\n", msg)
	os.Exit(2)
}
