// tee - read from standard input and write to standard output and files.
package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"strings"
)

const usage = `Usage: tee [OPTION]... [FILE]...
Copy standard input to each FILE, and also to standard output.

  -a, --append              append to the given FILEs, do not overwrite
  -i, --ignore-interrupts   ignore interrupt signals
  -p                        accepted for compatibility (no effect)
      --help                display this help and exit
      --version             output version information and exit

Output file names are used literally (no wildcard expansion).
`

func main() {
	var files []string
	appendMode, ignoreInt := false, false

	args := os.Args[1:]
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "--":
			files = append(files, args...)
			args = nil
		case arg == "-" || !strings.HasPrefix(arg, "-"):
			files = append(files, arg)
		case strings.HasPrefix(arg, "--"):
			switch arg {
			case "--append":
				appendMode = true
			case "--ignore-interrupts":
				ignoreInt = true
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("tee (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			for _, opt := range arg[1:] {
				switch opt {
				case 'a':
					appendMode = true
				case 'i':
					ignoreInt = true
				case 'p':
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", opt))
				}
			}
		}
	}

	if ignoreInt {
		signal.Ignore(os.Interrupt)
	}

	flags := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	if appendMode {
		flags = os.O_WRONLY | os.O_CREATE | os.O_APPEND
	}

	status := 0
	writers := []io.Writer{os.Stdout}
	var closers []*os.File
	names := []string{"standard output"}
	seen := map[string]bool{}
	for _, name := range files {
		if seen[name] {
			continue
		}
		seen[name] = true
		f, err := os.OpenFile(name, flags, 0o666)
		if err != nil {
			fmt.Fprintf(os.Stderr, "tee: %s: %s\n", name, reason(err))
			status = 1
			continue
		}
		closers = append(closers, f)
		writers = append(writers, f)
		names = append(names, name)
	}

	err := copyAll(os.Stdin, writers, names, &status)
	if err != nil {
		fmt.Fprintf(os.Stderr, "tee: read error: %s\n", reason(err))
		status = 1
	}
	for _, f := range closers {
		if cerr := f.Close(); cerr != nil {
			fmt.Fprintf(os.Stderr, "tee: %s: %s\n", f.Name(), reason(cerr))
			status = 1
		}
	}
	os.Exit(status)
}

// copyAll copies r to every writer. A writer that fails is reported once and
// dropped; status is set to 1. If standard output (index 0) fails, copying stops.
func copyAll(r io.Reader, ws []io.Writer, names []string, status *int) error {
	ws = append([]io.Writer(nil), ws...)
	buf := make([]byte, 32*1024)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			for i, w := range ws {
				if w == nil {
					continue
				}
				if _, werr := w.Write(buf[:n]); werr != nil {
					fmt.Fprintf(os.Stderr, "tee: %s: %s\n", names[i], reason(werr))
					*status = 1
					ws[i] = nil
					if i == 0 {
						return nil
					}
				}
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "tee: %s\nTry 'tee --help' for more information.\n", msg)
	os.Exit(2)
}

func reason(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	if errors.Is(err, fs.ErrNotExist) {
		return "No such file or directory"
	}
	return err.Error()
}
