// dirname - strip the last component from file names (GNU coreutils style,
// Windows-aware).
package main

import (
	"fmt"
	"os"
	"strings"
)

const usage = `Usage: dirname [OPTION] NAME...
Output each NAME with its last non-slash component and trailing slashes
removed; if NAME contains no slashes, output '.' (meaning the current
directory).

  -z, --zero     end each output line with NUL, not newline
      --help     display this help and exit
      --version  output version information and exit

Both '/' and '\' separate components, and the separators in NAME are kept
as given.  A volume prefix is kept whole: 'C:foo' gives 'C:' (the current
directory on drive C), 'C:\foo' gives 'C:\', and '\\server\share\dir' gives
'\\server\share\'.  A bare root (C:, C:\, \, \\server\share) is its own
dirname.

Examples:
  dirname C:\Windows\System32   -> "C:\Windows"
  dirname dir1/str dir2\str     -> "dir1" followed by "dir2"
  dirname stdio.h               -> "."
`

func main() {
	var (
		zero  bool
		names []string
	)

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
			case "--zero":
				zero = true
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("dirname (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			for i := 1; i < len(arg); i++ {
				switch arg[i] {
				case 'z':
					zero = true
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", arg[i]))
				}
			}
		}
	}

	if len(names) == 0 {
		fatalUsage("missing operand")
	}
	end := "\n"
	if zero {
		end = "\x00"
	}
	var sb strings.Builder
	for _, n := range names {
		sb.WriteString(dirName(n))
		sb.WriteString(end)
	}
	fmt.Print(sb.String())
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "dirname: %s\nTry 'dirname --help' for more information.\n", msg)
	os.Exit(1)
}

func isSep(c byte) bool { return c == '/' || c == '\\' }

// dirName returns name without its last component.
func dirName(name string) string {
	vol := name[:volumeLen(name)]
	rest := name[len(vol):]
	end := len(rest)
	for end > 0 && isSep(rest[end-1]) {
		end--
	}
	if end == 0 { // name is a root or a bare volume
		switch {
		case rest != "":
			return vol + rest[:1]
		case vol != "":
			return vol
		}
		return "."
	}
	for end > 0 && !isSep(rest[end-1]) {
		end--
	}
	if end == 0 { // a single relative component
		if vol != "" {
			return vol
		}
		return "."
	}
	sep := rest[end-1]
	for end > 0 && isSep(rest[end-1]) {
		end--
	}
	if end == 0 {
		return vol + string(sep)
	}
	return vol + rest[:end]
}

// volumeLen returns the length of the volume prefix of name: a drive "C:" or
// a UNC share "\\server\share" (either separator). Device paths such as
// \\?\C:\ are treated as UNC with server "?".
func volumeLen(name string) int {
	if len(name) >= 2 && name[1] == ':' && ('a' <= name[0]|0x20 && name[0]|0x20 <= 'z') {
		return 2
	}
	if len(name) < 3 || !isSep(name[0]) || !isSep(name[1]) || isSep(name[2]) {
		return 0
	}
	i := 2
	for i < len(name) && !isSep(name[i]) {
		i++
	}
	if i+1 >= len(name) || isSep(name[i+1]) {
		return 0 // no share name
	}
	i++
	for i < len(name) && !isSep(name[i]) {
		i++
	}
	return i
}
