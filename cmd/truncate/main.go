// truncate - shrink or extend the size of a file (GNU coreutils style).
package main

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"strconv"
	"strings"

	"wintools/internal/fsutil"
)

const usage = `Usage: truncate OPTION... FILE...
Shrink or extend the size of each FILE to the specified size

A FILE argument that does not exist is created.

If a FILE is larger than the specified size, the extra data is lost.
If a FILE is shorter, it is extended and the sparse extended part (hole)
reads as zero bytes.

Mandatory arguments to long options are mandatory for short options too.
  -c, --no-create        do not create any files
  -o, --io-blocks        treat SIZE as number of IO blocks (4096 bytes)
                         instead of bytes
  -r, --reference=RFILE  base size on RFILE
  -s, --size=SIZE        set or adjust the file size by SIZE bytes
      --help             display this help and exit
      --version          output version information and exit

The SIZE argument is an integer and optional unit (example: 10K is 10*1024).
Units are K,M,G,T,P,E (powers of 1024) or KB,MB,... (powers of 1000).
Binary prefixes can be used, too: KiB=K, MiB=M, and so on.

SIZE may also be prefixed by one of the following modifying characters:
'+' extend by, '-' reduce by, '<' at most, '>' at least,
'/' round down to multiple of, '%' round up to multiple of.
`

const ioBlock = 4096

// sizeSpec is a parsed --size argument.
type sizeSpec struct {
	op byte // 0 (absolute), '+', '-', '<', '>', '/', '%'
	n  int64
}

func main() {
	var (
		noCreate, ioBlocks bool
		ref                string
		sizeArg            string
		haveSize           bool
		files              []string
	)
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
			name, val, hasVal := strings.Cut(arg, "=")
			needVal := func() string {
				if hasVal {
					return val
				}
				if len(args) == 0 {
					fatalUsage(fmt.Sprintf("option '%s' requires an argument", name))
				}
				v := args[0]
				args = args[1:]
				return v
			}
			switch name {
			case "--no-create":
				noCreate = true
			case "--io-blocks":
				ioBlocks = true
			case "--reference":
				ref = needVal()
			case "--size":
				sizeArg, haveSize = needVal(), true
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("truncate (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			short := arg[1:]
			for i := 0; i < len(short); i++ {
				switch c := short[i]; c {
				case 'c':
					noCreate = true
				case 'o':
					ioBlocks = true
				case 'r', 's':
					v := short[i+1:]
					if v == "" {
						if len(args) == 0 {
							fatalUsage(fmt.Sprintf("option requires an argument -- '%c'", c))
						}
						v, args = args[0], args[1:]
					}
					if c == 'r' {
						ref = v
					} else {
						sizeArg, haveSize = v, true
					}
					i = len(short)
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", c))
				}
			}
		}
	}

	var spec sizeSpec
	if haveSize {
		var err error
		spec, err = parseSize(sizeArg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "truncate: Invalid number: '%s'\n", sizeArg)
			os.Exit(1)
		}
		if ioBlocks {
			if spec.n > math.MaxInt64/ioBlock {
				fmt.Fprintf(os.Stderr, "truncate: Invalid number: '%s'\n", sizeArg)
				os.Exit(1)
			}
			spec.n *= ioBlock
		}
		if (spec.op == '/' || spec.op == '%') && spec.n == 0 {
			fmt.Fprintln(os.Stderr, "truncate: division by zero")
			os.Exit(1)
		}
	}
	if ref == "" && !haveSize {
		fatalUsage("you must specify either '--size' or '--reference'")
	}
	if ref != "" && haveSize && spec.op == 0 {
		fatalUsage("you must specify a relative '--size' with '--reference'")
	}
	if ioBlocks && !haveSize {
		fatalUsage("'--io-blocks' was specified but '--size' was not")
	}
	if len(files) == 0 {
		fatalUsage("missing file operand")
	}

	refSize := int64(-1)
	if ref != "" {
		fi, err := os.Stat(ref)
		if err != nil {
			fmt.Fprintf(os.Stderr, "truncate: cannot stat '%s': %s\n", ref, reason(err))
			os.Exit(1)
		}
		refSize = fi.Size()
		if !haveSize {
			spec = sizeSpec{n: refSize}
		}
	}

	status := 0
	for _, name := range fsutil.ExpandArgs(files) {
		if err := truncateOne(name, spec, refSize, noCreate); err != nil {
			fmt.Fprintf(os.Stderr, "truncate: %s\n", err)
			status = 1
		}
	}
	os.Exit(status)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "truncate: %s\nTry 'truncate --help' for more information.\n", msg)
	os.Exit(1)
}

func reason(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "No such file or directory"
	case errors.Is(err, fs.ErrPermission):
		return "Permission denied"
	}
	return err.Error()
}

func truncateOne(name string, spec sizeSpec, refSize int64, noCreate bool) error {
	flag := os.O_WRONLY
	if !noCreate {
		flag |= os.O_CREATE
	}
	if fi, err := os.Stat(name); err == nil && fi.IsDir() {
		return fmt.Errorf("cannot open '%s' for writing: Is a directory", name)
	}
	f, err := os.OpenFile(name, flag, 0o666)
	if err != nil {
		if noCreate && errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("cannot open '%s' for writing: %s", name, reason(err))
	}
	defer f.Close()
	cur := refSize
	if cur < 0 {
		fi, err := f.Stat()
		if err != nil {
			return fmt.Errorf("cannot fstat '%s': %s", name, reason(err))
		}
		cur = fi.Size()
	}
	size, err := newSize(cur, spec)
	if err != nil {
		return fmt.Errorf("%s: %s", name, err)
	}
	if err := f.Truncate(size); err != nil {
		return fmt.Errorf("failed to truncate '%s' at %d bytes: %s", name, size, reason(err))
	}
	return nil
}

// newSize applies spec to the current size cur.
func newSize(cur int64, spec sizeSpec) (int64, error) {
	n := spec.n
	switch spec.op {
	case 0:
		return n, nil
	case '+':
		if cur > math.MaxInt64-n {
			return 0, errors.New("overflow extending size of file")
		}
		return cur + n, nil
	case '-':
		if n > cur {
			return 0, nil
		}
		return cur - n, nil
	case '<':
		return min(cur, n), nil
	case '>':
		return max(cur, n), nil
	case '/':
		return cur / n * n, nil
	case '%':
		r := (cur + n - 1) / n * n
		if r < cur {
			return 0, errors.New("overflow rounding up size of file")
		}
		return r, nil
	}
	return 0, fmt.Errorf("bad operator %q", spec.op)
}

// parseSize parses [+-<>/%]NUM[UNIT].
func parseSize(s string) (sizeSpec, error) {
	var sp sizeSpec
	s = strings.TrimLeft(s, " \t")
	if s != "" && strings.ContainsRune("+-<>/%", rune(s[0])) {
		sp.op = s[0]
		s = strings.TrimLeft(s[1:], " \t")
	}
	if s == "" || s[0] == '+' || s[0] == '-' {
		return sp, errors.New("invalid number")
	}
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 {
		return sp, errors.New("invalid number")
	}
	v, err := strconv.ParseInt(s[:i], 10, 64)
	if err != nil {
		return sp, err
	}
	mult, err := unitMultiplier(s[i:])
	if err != nil {
		return sp, err
	}
	if mult != 1 && v > math.MaxInt64/mult {
		return sp, errors.New("value too large")
	}
	sp.n = v * mult
	return sp, nil
}

// unitMultiplier maps K, KiB (1024) and KB (1000) style suffixes.
func unitMultiplier(u string) (int64, error) {
	if u == "" {
		return 1, nil
	}
	// As in GNU, lowercase is accepted for k, m, g and t only.
	exp := strings.IndexByte("KMGTPE", u[0])
	if exp < 0 {
		exp = strings.IndexByte("kmgt", u[0])
	}
	if exp < 0 {
		return 0, errors.New("invalid suffix")
	}
	base := int64(1024)
	switch u[1:] {
	case "":
	case "B":
		base = 1000
	case "iB":
	default:
		return 0, errors.New("invalid suffix")
	}
	m := int64(1)
	for j := 0; j <= exp; j++ {
		m *= base
	}
	return m, nil
}
