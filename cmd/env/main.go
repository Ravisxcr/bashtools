// env - run a program in a modified environment, or print the environment
// (GNU coreutils style).
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

const usage = `Usage: env [OPTION]... [-] [NAME=VALUE]... [COMMAND [ARG]...]
Set each NAME to VALUE in the environment and run COMMAND.

  -i, --ignore-environment  start with an empty environment
  -0, --null                end each output line with NUL, not newline
  -u, --unset=NAME          remove variable from the environment
  -C, --chdir=DIR           change working directory to DIR
      --help                display this help and exit
      --version             output version information and exit

A mere - implies -i.  If no COMMAND, print the resulting environment.
Variable names are case-insensitive on Windows.
`

func main() {
	var (
		ignoreEnv bool
		null      bool
		unset     []string
		chdir     string
		rest      []string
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

opts:
	for len(args) > 0 {
		arg := args[0]
		switch {
		case arg == "-":
			ignoreEnv = true
			args = args[1:]
		case arg == "--":
			args = args[1:]
			break opts
		case strings.HasPrefix(arg, "--"):
			args = args[1:]
			name, val, hasVal := strings.Cut(arg[2:], "=")
			need := func() string {
				if hasVal {
					return val
				}
				return next(name)
			}
			switch name {
			case "ignore-environment":
				ignoreEnv = true
			case "null":
				null = true
			case "unset":
				unset = append(unset, need())
			case "chdir":
				chdir = need()
			case "help":
				fmt.Print(usage)
				return
			case "version":
				fmt.Println("env (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		case strings.HasPrefix(arg, "-"):
			args = args[1:]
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
				case 'i':
					ignoreEnv = true
				case '0':
					null = true
				case 'u':
					unset = append(unset, value())
				case 'C':
					chdir = value()
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", optc))
				}
			}
		default:
			break opts
		}
	}

	origPath := os.Getenv("PATH")
	origSysRoot := os.Getenv("SYSTEMROOT")
	if ignoreEnv {
		os.Clearenv()
	}
	for _, name := range unset {
		if name == "" || strings.Contains(name, "=") {
			fatalUsage(fmt.Sprintf("cannot unset '%s': Invalid argument", name))
		}
		os.Unsetenv(name)
	}

	// Leading NAME=VALUE operands.
	for len(args) > 0 {
		name, val, ok := strings.Cut(args[0], "=")
		if !ok || name == "" {
			break
		}
		os.Setenv(name, val)
		args = args[1:]
	}
	rest = args

	if chdir != "" {
		if err := os.Chdir(chdir); err != nil {
			fmt.Fprintf(os.Stderr, "env: cannot change directory to '%s': No such file or directory\n", chdir)
			os.Exit(125)
		}
	}

	if len(rest) == 0 {
		end := "\n"
		if null {
			end = "\x00"
		}
		for _, kv := range os.Environ() {
			if strings.HasPrefix(kv, "=") { // Windows per-drive cwd entries
				continue
			}
			fmt.Print(kv, end)
		}
		return
	}

	if null {
		fatalUsage("cannot specify --null (-0) with command")
	}

	// Like execvp, fall back to the original PATH if the new env has none.
	path, err := lookPath(rest[0], origPath)
	if err != nil && !errors.Is(err, exec.ErrDot) {
		fmt.Fprintf(os.Stderr, "env: '%s': No such file or directory\n", rest[0])
		os.Exit(127)
	}
	if path == "" {
		path = rest[0]
	}

	cmd := exec.Command(path, rest[1:]...)
	// lookPath accepted a program found in the current directory (as cmd.exe
	// does unless NoDefaultCurrentDirectoryInExePath is set); exec.Command
	// re-flags that as ErrDot and would refuse to start it.
	if errors.Is(cmd.Err, exec.ErrDot) {
		cmd.Err = nil
	}
	// Windows programs need SystemRoot (e.g. for Winsock). Go only re-adds it
	// from the current process, which -i has already cleared, so pass the
	// original value ourselves when the new environment lacks it.
	cmd.Env = os.Environ()
	if _, ok := os.LookupEnv("SYSTEMROOT"); !ok && origSysRoot != "" {
		cmd.Env = append(cmd.Env, "SYSTEMROOT="+origSysRoot)
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			os.Exit(ee.ExitCode())
		}
		fmt.Fprintf(os.Stderr, "env: cannot run '%s': %v\n", rest[0], err)
		os.Exit(126)
	}
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "env: %s\nTry 'env --help' for more information.\n", msg)
	os.Exit(125)
}

func lookPath(name, fallbackPath string) (string, error) {
	path, err := exec.LookPath(name)
	if err != nil && !errors.Is(err, exec.ErrDot) && os.Getenv("PATH") == "" {
		os.Setenv("PATH", fallbackPath)
		path, err = exec.LookPath(name)
		os.Unsetenv("PATH")
	}
	return path, err
}
