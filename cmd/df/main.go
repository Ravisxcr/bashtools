// df - report file system disk space usage (GNU coreutils style, for
// Windows drives).
package main

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

const usage = `Usage: df [OPTION]... [FILE]...
Show information about the file system on which each FILE resides,
or all drives by default.

Mandatory arguments to long options are mandatory for short options too.
  -a, --all             include drives that are not ready (e.g. empty
                          CD drives)
  -B, --block-size=SIZE  scale sizes by SIZE before printing them; e.g.,
                           '-BM' prints sizes in units of 1,048,576 bytes
  -h, --human-readable  print sizes in powers of 1024 (e.g., 1023M)
  -H, --si              print sizes in powers of 1000 (e.g., 1.1G)
  -k                    like --block-size=1K
  -l, --local           limit listing to local drives (no network drives)
      --total           elide all entries insignificant to available space,
                          and produce a grand total
  -t, --type=TYPE       limit listing to file systems of type TYPE
  -T, --print-type      print file system type
  -x, --exclude-type=TYPE   limit listing to file systems not of type TYPE
      --help            display this help and exit
      --version         output version information and exit

Display values are in units of the first available SIZE from --block-size,
and the DF_BLOCK_SIZE and BLOCK_SIZE environment variables.
Otherwise, units default to 1024 bytes.

SIZE is an integer and optional unit (example: 10M is 10*1024*1024).
Units are K, M, G, T, P, E (powers of 1024) or KB, MB, ... (powers of 1000).

On Windows each drive letter is a file system: 'Filesystem' shows the drive
(C:) and 'Mounted on' its root (C:\). A FILE operand selects the volume that
contains it (which may be a mounted folder).
`

type options struct {
	all, local, total, printType bool
	human                        bool
	base                         float64
	unit                         int64
	unitLabel                    string
	types, exclude               []string
}

var (
	kernel32              = syscall.NewLazyDLL("kernel32.dll")
	procGetLogicalDrives  = kernel32.NewProc("GetLogicalDrives")
	procGetDiskFreeSpace  = kernel32.NewProc("GetDiskFreeSpaceExW")
	procGetVolumeInfo     = kernel32.NewProc("GetVolumeInformationW")
	procGetDriveType      = kernel32.NewProc("GetDriveTypeW")
	procGetVolumePathName = kernel32.NewProc("GetVolumePathNameW")
	procSetErrorMode      = kernel32.NewProc("SetErrorMode")
)

const driveRemote = 4

// volume is one row of output.
type volume struct {
	fs, fstype, mount  string
	total, free, avail uint64
	ready              bool
	remote             bool
}

func main() {
	o := options{unit: 1024, unitLabel: "1K", base: 1024}
	if v := firstEnv("DF_BLOCK_SIZE", "BLOCK_SIZE"); v != "" {
		setBlockSize(&o, v)
	}
	var files []string
	needArg := func(args *[]string, name string, val string, hasVal bool) string {
		if hasVal {
			return val
		}
		if len(*args) == 0 {
			fatalUsage(fmt.Sprintf("option '%s' requires an argument", name))
		}
		v := (*args)[0]
		*args = (*args)[1:]
		return v
	}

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
			switch name {
			case "--all":
				o.all = true
			case "--block-size":
				setBlockSize(&o, needArg(&args, name, val, hasVal))
			case "--human-readable":
				o.human, o.base = true, 1024
			case "--si":
				o.human, o.base = true, 1000
			case "--local":
				o.local = true
			case "--total":
				o.total = true
			case "--type":
				o.types = append(o.types, needArg(&args, name, val, hasVal))
			case "--print-type":
				o.printType = true
			case "--exclude-type":
				o.exclude = append(o.exclude, needArg(&args, name, val, hasVal))
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("df (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			short := arg[1:]
			for i := 0; i < len(short); i++ {
				switch c := short[i]; c {
				case 'a':
					o.all = true
				case 'h':
					o.human, o.base = true, 1024
				case 'H':
					o.human, o.base = true, 1000
				case 'k':
					o.human, o.unit, o.unitLabel = false, 1024, "1K"
				case 'l':
					o.local = true
				case 'T':
					o.printType = true
				case 'B', 't', 'x':
					v := short[i+1:]
					if v == "" {
						if len(args) == 0 {
							fatalUsage(fmt.Sprintf("option requires an argument -- '%c'", c))
						}
						v, args = args[0], args[1:]
					}
					switch c {
					case 'B':
						setBlockSize(&o, v)
					case 't':
						o.types = append(o.types, v)
					case 'x':
						o.exclude = append(o.exclude, v)
					}
					i = len(short)
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", c))
				}
			}
		}
	}
	for _, t := range o.types {
		for _, x := range o.exclude {
			if strings.EqualFold(t, x) {
				fmt.Fprintf(os.Stderr, "df: file system type '%s' both selected and excluded\n", t)
				os.Exit(1)
			}
		}
	}

	// Don't pop up "insert a disk" dialogs for empty removable drives.
	procSetErrorMode.Call(0x0001 | 0x8000) // SEM_FAILCRITICALERRORS|SEM_NOOPENFILEERRORBOX

	status := 0
	var vols []volume
	if len(files) == 0 {
		for _, root := range logicalDrives() {
			v := query(root)
			if !v.ready && !o.all {
				continue
			}
			if !o.selected(v) {
				continue
			}
			vols = append(vols, v)
		}
	} else {
		for _, f := range files {
			if _, err := os.Stat(f); err != nil {
				fmt.Fprintf(os.Stderr, "df: %s: %s\n", f, reason(err))
				status = 1
				continue
			}
			root, err := volumePath(f)
			if err != nil {
				fmt.Fprintf(os.Stderr, "df: %s: %s\n", f, reason(err))
				status = 1
				continue
			}
			v := query(root)
			if !o.selected(v) {
				continue
			}
			vols = append(vols, v)
		}
	}
	if len(vols) == 0 {
		if status == 0 || len(files) == 0 {
			fmt.Fprintln(os.Stderr, "df: no file systems processed")
		}
		os.Exit(1)
	}
	fmt.Print(render(vols, &o))
	os.Exit(status)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "df: %s\nTry 'df --help' for more information.\n", msg)
	os.Exit(1)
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

func firstEnv(names ...string) string {
	for _, n := range names {
		if v := os.Getenv(n); v != "" {
			return v
		}
	}
	return ""
}

func setBlockSize(o *options, s string) {
	switch s {
	case "human-readable":
		o.human, o.base = true, 1024
		return
	case "si":
		o.human, o.base = true, 1000
		return
	}
	n, label, err := parseBlockSize(s)
	if err != nil {
		fmt.Fprintf(os.Stderr, "df: invalid --block-size argument '%s'\n", s)
		os.Exit(1)
	}
	o.human, o.unit, o.unitLabel = false, n, label
}

// parseBlockSize parses [NUM][UNIT] and returns the size and the column
// header label (e.g. "1M" for "M", "1000" for "1000").
func parseBlockSize(s string) (int64, string, error) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	num := int64(1)
	if i > 0 {
		v, err := strconv.ParseInt(s[:i], 10, 64)
		if err != nil || v <= 0 {
			return 0, "", errors.New("invalid")
		}
		num = v
	}
	u := s[i:]
	if u == "" {
		if i == 0 {
			return 0, "", errors.New("invalid")
		}
		return num, s, nil
	}
	exp := strings.IndexByte("KMGTPE", u[0])
	if exp < 0 && u[0] == 'k' {
		exp = 0
	}
	if exp < 0 {
		return 0, "", errors.New("invalid")
	}
	base := int64(1024)
	switch u[1:] {
	case "", "iB":
	case "B":
		base = 1000
	default:
		return 0, "", errors.New("invalid")
	}
	m := int64(1)
	for j := 0; j <= exp; j++ {
		m *= base
	}
	if num > math.MaxInt64/m {
		return 0, "", errors.New("invalid")
	}
	label := s
	if i == 0 {
		label = "1" + s
	}
	return num * m, label, nil
}

func (o *options) selected(v volume) bool {
	if o.local && v.remote {
		return false
	}
	if len(o.types) > 0 {
		ok := false
		for _, t := range o.types {
			if strings.EqualFold(t, v.fstype) {
				ok = true
			}
		}
		if !ok {
			return false
		}
	}
	for _, x := range o.exclude {
		if strings.EqualFold(x, v.fstype) {
			return false
		}
	}
	return true
}

// logicalDrives returns the roots ("C:\") of all drive letters in use.
func logicalDrives() []string {
	mask, _, _ := procGetLogicalDrives.Call()
	var roots []string
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) != 0 {
			roots = append(roots, string(rune('A'+i))+`:\`)
		}
	}
	return roots
}

// volumePath returns the root of the volume containing path.
func volumePath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	p, err := syscall.UTF16PtrFromString(abs)
	if err != nil {
		return "", err
	}
	buf := make([]uint16, syscall.MAX_PATH+1)
	r, _, e := procGetVolumePathName.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if r == 0 {
		return "", e
	}
	return syscall.UTF16ToString(buf), nil
}

// query fills in a volume's sizes and type. Not-ready drives get ready=false.
func query(root string) volume {
	v := volume{mount: root, fs: strings.TrimSuffix(root, `\`), fstype: "-"}
	if len(v.fs) != 2 || v.fs[1] != ':' {
		v.fs = root // mounted folder: show the full path
	}
	p, err := syscall.UTF16PtrFromString(root)
	if err != nil {
		return v
	}
	if t, _, _ := procGetDriveType.Call(uintptr(unsafe.Pointer(p))); t == driveRemote {
		v.remote = true
	}
	r, _, _ := procGetDiskFreeSpace.Call(uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&v.avail)), uintptr(unsafe.Pointer(&v.total)), uintptr(unsafe.Pointer(&v.free)))
	if r == 0 {
		return v
	}
	v.ready = true
	fsName := make([]uint16, 64)
	r, _, _ = procGetVolumeInfo.Call(uintptr(unsafe.Pointer(p)), 0, 0, 0, 0, 0,
		uintptr(unsafe.Pointer(&fsName[0])), uintptr(len(fsName)))
	if r != 0 {
		v.fstype = syscall.UTF16ToString(fsName)
	}
	return v
}

// usePercent is GNU's Use%: used/(used+avail), rounded up.
func usePercent(used, avail uint64) string {
	if used+avail == 0 {
		return "-"
	}
	pct := (used*100 + used + avail - 1) / (used + avail)
	return strconv.FormatUint(pct, 10) + "%"
}

func (o *options) size(n uint64) string {
	if o.human {
		return humanSize(n, o.base)
	}
	u := uint64(o.unit)
	return strconv.FormatUint((n+u-1)/u, 10)
}

// humanSize formats like GNU df -h: rounded up, one decimal below 10.
func humanSize(n uint64, base float64) string {
	v := float64(n)
	if v < base {
		return strconv.FormatUint(n, 10)
	}
	suffix := "KMGTPE"
	i := -1
	for v >= base && i < len(suffix)-1 {
		v /= base
		i++
	}
	s := string(suffix[i])
	if base == 1000 && s == "K" {
		s = "k"
	}
	if v < 10 {
		v = math.Ceil(v*10) / 10
		if v < 10 {
			return fmt.Sprintf("%.1f%s", v, s)
		}
	}
	return fmt.Sprintf("%d%s", int64(math.Ceil(v)), s)
}

func render(vols []volume, o *options) string {
	sizeHdr := o.unitLabel + "-blocks"
	if o.human {
		sizeHdr = "Size"
	}
	header := []string{"Filesystem"}
	if o.printType {
		header = append(header, "Type")
	}
	header = append(header, sizeHdr, "Used", "Avail", "Use%", "Mounted on")
	if !o.human {
		header[len(header)-3] = "Available"
	}
	rows := [][]string{header}
	var tTotal, tUsed, tAvail uint64
	for _, v := range vols {
		row := []string{v.fs}
		if o.printType {
			row = append(row, v.fstype)
		}
		if !v.ready {
			row = append(row, "-", "-", "-", "-", v.mount)
		} else {
			used := v.total - v.free
			tTotal += v.total
			tUsed += used
			tAvail += v.avail
			row = append(row, o.size(v.total), o.size(used), o.size(v.avail), usePercent(used, v.avail), v.mount)
		}
		rows = append(rows, row)
	}
	if o.total {
		row := []string{"total"}
		if o.printType {
			row = append(row, "-")
		}
		row = append(row, o.size(tTotal), o.size(tUsed), o.size(tAvail), usePercent(tUsed, tAvail), "-")
		rows = append(rows, row)
	}

	ncol := len(header)
	widths := make([]int, ncol)
	for _, r := range rows {
		for i, c := range r {
			if len(c) > widths[i] {
				widths[i] = len(c)
			}
		}
	}
	left := map[int]bool{0: true}
	if o.printType {
		left[1] = true
	}
	var b strings.Builder
	for _, r := range rows {
		for i, c := range r {
			switch {
			case i == ncol-1:
				b.WriteString(c)
			case left[i]:
				b.WriteString(c + strings.Repeat(" ", widths[i]-len(c)) + " ")
			default:
				b.WriteString(strings.Repeat(" ", widths[i]-len(c)) + c + " ")
			}
		}
		b.WriteString("\n")
	}
	return b.String()
}
