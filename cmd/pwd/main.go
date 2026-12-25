// pwd - print name of current/working directory (GNU coreutils style).
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const usage = `Usage: pwd [OPTION]...
Print the full filename of the current working directory.

  -L, --logical    use PWD from environment, even if it contains symlinks
  -P, --physical   avoid all symlinks
      --help       display this help and exit
      --version    output version information and exit

If no option is specified, -P is assumed.
`

func main() {
	logical := false // POSIXLY_CORRECT would make -L the default; GNU default is -P
	if os.Getenv("POSIXLY_CORRECT") != "" {
		logical = true
	}

	args := os.Args[1:]
	for len(args) > 0 {
		flag := args[0]
		if flag == "--" {
			args = args[1:]
			break
		}
		if !strings.HasPrefix(flag, "-") || flag == "-" {
			break
		}
		args = args[1:]
		if strings.HasPrefix(flag, "--") {
			switch flag {
			case "--logical":
				logical = true
			case "--physical":
				logical = false
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("pwd (wintools) 0.1")
				return
			default:
				badOption(flag)
			}
			continue
		}
		for _, opt := range flag[1:] {
			switch opt {
			case 'L':
				logical = true
			case 'P':
				logical = false
			default:
				badOption("-" + string(opt))
			}
		}
	}

	if len(args) > 0 {
		fmt.Fprintln(os.Stderr, "pwd: ignoring non-option arguments")
	}

	dir, err := currentDir(logical)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pwd: %v\n", err)
		os.Exit(1)
	}
	fmt.Println(dir)
}

func badOption(opt string) {
	fmt.Fprintf(os.Stderr, "pwd: invalid option -- '%s'\nTry 'pwd --help' for more information.\n", strings.TrimLeft(opt, "-"))
	os.Exit(2)
}

// currentDir returns the working directory. In logical mode, $PWD is used if
// it is absolute and names the same directory as ".".
func currentDir(logical bool) (string, error) {
	if logical {
		if p := os.Getenv("PWD"); filepath.IsAbs(p) {
			a, errA := os.Stat(p)
			b, errB := os.Stat(".")
			if errA == nil && errB == nil && os.SameFile(a, b) {
				return p, nil
			}
		}
	}
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	if !logical {
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			dir = real
		}
	}
	return dir, nil
}
