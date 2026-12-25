// basename - strip directory and suffix from file names (GNU coreutils
// style, Windows-aware).
package main

import (
	"fmt"
	"os"
	"strings"
)

const usage = `Usage: basename NAME [SUFFIX]
  or:  basename OPTION... NAME...
Print NAME with any leading directory components removed.
If specified, also remove a trailing SUFFIX.

  -a, --multiple       support multiple arguments and treat each as a NAME
  -s, --suffix=SUFFIX  remove a trailing SUFFIX; implies -a
  -z, --zero           end each output line with NUL, not newline
      --help           display this help and exit
      --version        output version information and exit

Both '/' and '\' separate components.  A volume prefix (C:, \\server\share)
is never treated as a component: 'C:foo' gives 'foo', and a bare root such
as 'C:', 'C:\', '\' or '\\server\share' is printed unchanged (trailing
separators collapsed to one).  SUFFIX matching is case-sensitive, and the
suffix is not removed when it is the whole name.

Examples:
  basename C:\Windows\notepad.exe       -> "notepad.exe"
  basename C:\Windows\notepad.exe .exe  -> "notepad"
  basename -s .h include/stdio.h        -> "stdio"
  basename -a any\str1 any/str2         -> "str1" followed by "str2"
`

func main() {
	var (
		multiple bool
		suffix   string
		zero     bool
		names    []string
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
			name, val, hasVal := strings.Cut(arg, "=")
			switch name {
			case "--multiple":
				multiple = true
			case "--suffix":
				if !hasVal {
					if len(args) == 0 {
						fatalUsage(fmt.Sprintf("option '%s' requires an argument", name))
					}
					val = args[0]
					args = args[1:]
				}
				suffix, multiple = val, true
			case "--zero":
				zero = true
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("basename (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			short := arg[1:]
			for i := 0; i < len(short); i++ {
				switch ch := short[i]; ch {
				case 'a':
					multiple = true
				case 'z':
					zero = true
				case 's':
					val := short[i+1:]
					if val == "" {
						if len(args) == 0 {
							fatalUsage("option requires an argument -- 's'")
						}
						val = args[0]
						args = args[1:]
					}
					suffix, multiple = val, true
					i = len(short)
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", ch))
				}
			}
		}
	}

	if len(names) == 0 {
		fatalUsage("missing operand")
	}
	if !multiple {
		if len(names) > 2 {
			fatalUsage(fmt.Sprintf("extra operand '%s'", names[2]))
		}
		if len(names) == 2 {
			suffix = names[1]
			names = names[:1]
		}
	}

	end := "\n"
	if zero {
		end = "\x00"
	}
	var sb strings.Builder
	for _, n := range names {
		sb.WriteString(baseName(n, suffix))
		sb.WriteString(end)
	}
	fmt.Print(sb.String())
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "basename: %s\nTry 'basename --help' for more information.\n", msg)
	os.Exit(1)
}

func isSep(c byte) bool { return c == '/' || c == '\\' }

// baseName returns the last component of name with suffix removed (unless
// it is the whole component). See the usage text for root handling.
func baseName(name, suffix string) string {
	vol := name[:volumeLen(name)]
	rest := name[len(vol):]
	end := len(rest)
	for end > 0 && isSep(rest[end-1]) {
		end--
	}
	if end == 0 {
		if rest == "" {
			return vol // "", "C:", "\\server\share"
		}
		return vol + rest[:1] // a root: "\", "C:\", "\\server\share\"
	}
	start := end
	for start > 0 && !isSep(rest[start-1]) {
		start--
	}
	base := rest[start:end]
	if suffix != "" && suffix != base && strings.HasSuffix(base, suffix) {
		base = base[:len(base)-len(suffix)]
	}
	return base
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
