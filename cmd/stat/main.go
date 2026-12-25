// stat - display file status (GNU coreutils style, adapted to Windows).
package main

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"wintools/internal/fsutil"
)

const usage = `Usage: stat [OPTION]... FILE...
Display file status.

Mandatory arguments to long options are mandatory for short options too.
  -L, --dereference     follow links
  -c  --format=FORMAT   use the specified FORMAT instead of the default;
                          output a newline after each use of FORMAT
      --printf=FORMAT   like --format, but interpret backslash escapes,
                          and do not output a mandatory trailing newline;
                          if you want a newline, include \n in FORMAT
  -t, --terse           print the information in terse form
      --help            display this help and exit
      --version         output version information and exit

The valid format sequences for files:

  %a   permission bits in octal
  %A   permission bits and file type in human readable form
  %b   number of blocks allocated (see %B)
  %B   the size in bytes of each block reported by %b
  %d   device number (volume serial number) in decimal
  %D   device number (volume serial number) in hex
  %f   raw Windows file attributes in hex
  %F   file type
  %g   group ID of owner (always 0)
  %G   group name of owner (always -)
  %h   number of hard links
  %i   inode number (NTFS file index)
  %n   file name
  %N   quoted file name with dereference if symbolic link
  %o   optimal I/O transfer size hint
  %s   total size, in bytes
  %u   user ID of owner (the owner SID)
  %U   user name of owner (DOMAIN\name)
  %w   time of file birth, human-readable; - if unknown
  %W   time of file birth, seconds since Epoch; 0 if unknown
  %x   time of last access, human-readable
  %X   time of last access, seconds since Epoch
  %y   time of last data modification, human-readable
  %Y   time of last data modification, seconds since Epoch
  %z   time of last status change, human-readable
  %Z   time of last status change, seconds since Epoch

Windows notes: Change is the NTFS change time (metadata change) when it can
be read, otherwise the modification time; Birth is the creation time.
Permission bits are derived from the read-only attribute. Blocks are the
size rounded up to 4096-byte clusters, in 512-byte units (an estimate).
The -f (file system) mode is not supported. Wildcards in FILE are expanded.
`

const terseFormat = "%n %s %b %f %u %g %D %i %h %t %T %X %Y %Z %W %o"

func main() {
	var (
		deref     bool
		format    string
		hasFormat bool
		escapes   bool
		terse     bool
		files     []string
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
			case "--dereference":
				deref = true
			case "--format":
				format, hasFormat, escapes = needVal()+"\n", true, false
			case "--printf":
				format, hasFormat, escapes = needVal(), true, true
			case "--terse":
				terse = true
			case "--file-system":
				fmt.Fprintln(os.Stderr, "stat: the --file-system option is not supported on Windows")
				os.Exit(1)
			case "--help":
				os.Stdout.WriteString(usage)
				return
			case "--version":
				fmt.Println("stat (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			short := arg[1:]
			for i := 0; i < len(short); i++ {
				switch c := short[i]; c {
				case 'L':
					deref = true
				case 't':
					terse = true
				case 'f':
					fmt.Fprintln(os.Stderr, "stat: the --file-system option is not supported on Windows")
					os.Exit(1)
				case 'c':
					v := short[i+1:]
					if v == "" {
						if len(args) == 0 {
							fatalUsage("option requires an argument -- 'c'")
						}
						v, args = args[0], args[1:]
					}
					format, hasFormat, escapes = v+"\n", true, false
					i = len(short)
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", c))
				}
			}
		}
	}
	if len(files) == 0 {
		fatalUsage("missing operand")
	}
	if !hasFormat && terse {
		format = terseFormat + "\n"
	}

	out := bufio.NewWriter(os.Stdout)
	status := 0
	for _, name := range fsutil.ExpandArgs(files) {
		info, err := statFile(name, deref)
		if err != nil {
			out.Flush()
			fmt.Fprintf(os.Stderr, "stat: cannot stat '%s': %s\n", name, reason(err))
			status = 1
			continue
		}
		if format == "" {
			out.WriteString(defaultOutput(info))
		} else {
			out.WriteString(expand(format, info, escapes))
		}
	}
	out.Flush()
	os.Exit(status)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "stat: %s\nTry 'stat --help' for more information.\n", msg)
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

// fileInfo is everything stat reports about one file.
type fileInfo struct {
	name       string
	fi         fs.FileInfo
	target     string // symlink target
	attrs      uint32
	size       int64
	atime      time.Time
	mtime      time.Time
	ctime      time.Time
	btime      time.Time // zero if unknown
	links      uint32
	volSerial  uint32
	index      uint64
	haveHandle bool
}

var (
	kernel32          = syscall.NewLazyDLL("kernel32.dll")
	advapi32          = syscall.NewLazyDLL("advapi32.dll")
	procGetFileInfoEx = kernel32.NewProc("GetFileInformationByHandleEx")
	procGetNamedSec   = advapi32.NewProc("GetNamedSecurityInfoW")
	procLocalFree     = kernel32.NewProc("LocalFree")
)

// fileBasicInfo mirrors FILE_BASIC_INFO.
type fileBasicInfo struct {
	CreationTime, LastAccessTime, LastWriteTime, ChangeTime int64
	FileAttributes                                          uint32
	_                                                       uint32
}

func filetime(v int64) time.Time {
	ft := syscall.Filetime{LowDateTime: uint32(v), HighDateTime: uint32(uint64(v) >> 32)}
	return time.Unix(0, ft.Nanoseconds())
}

func statFile(name string, deref bool) (*fileInfo, error) {
	var fi fs.FileInfo
	var err error
	if deref {
		fi, err = os.Stat(name)
	} else {
		fi, err = os.Lstat(name)
	}
	if err != nil {
		return nil, err
	}
	info := &fileInfo{name: name, fi: fi, size: fi.Size(), mtime: fi.ModTime(), links: 1}
	info.atime = fsutil.AccessTime(fi)
	info.ctime = info.mtime
	if d, ok := fi.Sys().(*syscall.Win32FileAttributeData); ok {
		info.attrs = d.FileAttributes
		info.btime = time.Unix(0, d.CreationTime.Nanoseconds())
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		info.target, _ = os.Readlink(name)
	}

	p, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return info, nil
	}
	flags := uint32(syscall.FILE_FLAG_BACKUP_SEMANTICS)
	if !deref {
		flags |= syscall.FILE_FLAG_OPEN_REPARSE_POINT
	}
	const fileReadAttributes = 0x80
	h, err := syscall.CreateFile(p, fileReadAttributes,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil, syscall.OPEN_EXISTING, flags, 0)
	if err != nil {
		return info, nil // keep what Lstat gave us
	}
	defer syscall.CloseHandle(h)
	var bhi syscall.ByHandleFileInformation
	if syscall.GetFileInformationByHandle(h, &bhi) == nil {
		info.haveHandle = true
		info.links = bhi.NumberOfLinks
		info.volSerial = bhi.VolumeSerialNumber
		info.index = uint64(bhi.FileIndexHigh)<<32 | uint64(bhi.FileIndexLow)
		info.attrs = bhi.FileAttributes
	}
	var basic fileBasicInfo
	if r, _, _ := procGetFileInfoEx.Call(uintptr(h), 0 /* FileBasicInfo */, uintptr(unsafe.Pointer(&basic)), unsafe.Sizeof(basic)); r != 0 {
		if basic.ChangeTime != 0 {
			info.ctime = filetime(basic.ChangeTime)
		}
		if basic.CreationTime != 0 {
			info.btime = filetime(basic.CreationTime)
		}
		info.atime = filetime(basic.LastAccessTime)
		info.mtime = filetime(basic.LastWriteTime)
	}
	return info, nil
}

// owner returns the owner as (SID string, DOMAIN\name), or "-" values.
func owner(path string) (string, string) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return "-", "-"
	}
	const seFileObject, ownerSecInfo = 1, 1
	var sid *syscall.SID
	var sd uintptr
	r, _, _ := procGetNamedSec.Call(uintptr(unsafe.Pointer(p)), seFileObject, ownerSecInfo,
		uintptr(unsafe.Pointer(&sid)), 0, 0, 0, uintptr(unsafe.Pointer(&sd)))
	if r != 0 {
		return "-", "-"
	}
	defer procLocalFree.Call(sd)
	s, err := sid.String()
	if err != nil {
		s = "-"
	}
	acct, dom, _, err := sid.LookupAccount("")
	if err != nil {
		return s, s
	}
	if dom != "" {
		return s, dom + `\` + acct
	}
	return s, acct
}

const (
	attrReadonly = 0x1
	attrHidden   = 0x2
	attrSystem   = 0x4
	attrDir      = 0x10
	attrArchive  = 0x20
	attrReparse  = 0x400
)

// fileType returns the GNU %F description.
func fileType(fi fs.FileInfo) string {
	m := fi.Mode()
	switch {
	case m&fs.ModeSymlink != 0:
		return "symbolic link"
	case m.IsDir():
		return "directory"
	case m&fs.ModeNamedPipe != 0:
		return "fifo"
	case m&fs.ModeCharDevice != 0:
		return "character special file"
	case m&fs.ModeDevice != 0:
		return "block special file"
	case m&fs.ModeSocket != 0:
		return "socket"
	case m.IsRegular() && fi.Size() == 0:
		return "regular empty file"
	case m.IsRegular():
		return "regular file"
	}
	return "weird file"
}

// modeString renders the file type and permission bits like ls -l.
func modeString(m fs.FileMode) string {
	t := byte('-')
	switch {
	case m&fs.ModeSymlink != 0:
		t = 'l'
	case m.IsDir():
		t = 'd'
	case m&fs.ModeNamedPipe != 0:
		t = 'p'
	case m&fs.ModeCharDevice != 0:
		t = 'c'
	case m&fs.ModeDevice != 0:
		t = 'b'
	case m&fs.ModeSocket != 0:
		t = 's'
	}
	b := []byte{t}
	const rwx = "rwxrwxrwx"
	for i := 0; i < 9; i++ {
		if m&(1<<uint(8-i)) != 0 {
			b = append(b, rwx[i])
		} else {
			b = append(b, '-')
		}
	}
	return string(b)
}

// attrNames lists the set Windows attributes.
func attrNames(a uint32) string {
	var n []string
	for _, x := range []struct {
		bit  uint32
		name string
	}{{attrReadonly, "READONLY"}, {attrHidden, "HIDDEN"}, {attrSystem, "SYSTEM"}, {attrDir, "DIRECTORY"},
		{attrArchive, "ARCHIVE"}, {attrReparse, "REPARSE_POINT"}, {0x800, "COMPRESSED"}, {0x4000, "ENCRYPTED"},
		{0x200, "SPARSE"}, {0x1000, "OFFLINE"}, {0x2000, "NOT_INDEXED"}} {
		if a&x.bit != 0 {
			n = append(n, x.name)
		}
	}
	if len(n) == 0 {
		return "NORMAL"
	}
	return strings.Join(n, ",")
}

func blocks(size int64) int64 {
	return (size + 4095) / 4096 * 8
}

// humanTime formats like GNU: 2006-01-02 15:04:05.000000000 -0700.
func humanTime(t time.Time) string {
	return t.Format("2006-01-02 15:04:05.000000000 -0700")
}

func quoteName(info *fileInfo) string {
	q := "'" + strings.ReplaceAll(info.name, "'", `'\''`) + "'"
	if info.target != "" {
		q += " -> '" + strings.ReplaceAll(info.target, "'", `'\''`) + "'"
	}
	return q
}

func defaultOutput(info *fileInfo) string {
	var b strings.Builder
	name := info.name
	if info.target != "" {
		name = name + " -> " + info.target
	}
	perm := info.fi.Mode().Perm()
	sid, user := owner(info.name)
	fmt.Fprintf(&b, "  File: %s\n", name)
	fmt.Fprintf(&b, "  Size: %-10d\tBlocks: %-10d IO Block: %-6d %s\n", info.size, blocks(info.size), 4096, fileType(info.fi))
	fmt.Fprintf(&b, "Device: %xh/%dd\tInode: %-11d Links: %d\n", info.volSerial, info.volSerial, info.index, info.links)
	fmt.Fprintf(&b, "Access: (%04o/%s)  Uid: (%s)  Owner: (%s)\n", perm, modeString(info.fi.Mode()), sid, user)
	fmt.Fprintf(&b, "Attrs: %s\n", attrNames(info.attrs))
	fmt.Fprintf(&b, "Access: %s\n", humanTime(info.atime))
	fmt.Fprintf(&b, "Modify: %s\n", humanTime(info.mtime))
	fmt.Fprintf(&b, "Change: %s\n", humanTime(info.ctime))
	birth := "-"
	if !info.btime.IsZero() {
		birth = humanTime(info.btime)
	}
	fmt.Fprintf(&b, " Birth: %s\n", birth)
	return b.String()
}

// expand interprets a --format/--printf string for one file.
func expand(format string, info *fileInfo, escapes bool) string {
	var b strings.Builder
	for i := 0; i < len(format); i++ {
		c := format[i]
		if c == '\\' && escapes {
			n, s := unescape(format[i:])
			b.WriteString(s)
			i += n - 1
			continue
		}
		if c != '%' {
			b.WriteByte(c)
			continue
		}
		// %[flags][width][.precision]directive
		j := i + 1
		for j < len(format) && strings.IndexByte("-+ #0'", format[j]) >= 0 {
			j++
		}
		for j < len(format) && (format[j] >= '0' && format[j] <= '9' || format[j] == '.') {
			j++
		}
		if j == len(format) {
			b.WriteString(format[i:])
			break
		}
		spec := format[i+1 : j]
		d := format[j]
		i = j
		if d == '%' {
			b.WriteByte('%')
			continue
		}
		val, numeric, ok := directive(d, info)
		if !ok {
			b.WriteString("?")
			continue
		}
		if spec == "" {
			b.WriteString(val)
			continue
		}
		if numeric {
			if n, err := strconv.ParseInt(val, 10, 64); err == nil {
				b.WriteString(fmt.Sprintf("%"+spec+"d", n))
				continue
			}
		}
		b.WriteString(fmt.Sprintf("%"+spec+"s", val))
	}
	return b.String()
}

// directive returns the value of one format directive and whether it is a
// decimal number (so width flags apply numerically).
func directive(d byte, info *fileInfo) (string, bool, bool) {
	unix := func(t time.Time) string { return strconv.FormatInt(t.Unix(), 10) }
	switch d {
	case 'a':
		return strconv.FormatUint(uint64(info.fi.Mode().Perm()), 8), false, true
	case 'A':
		return modeString(info.fi.Mode()), false, true
	case 'b':
		return strconv.FormatInt(blocks(info.size), 10), true, true
	case 'B':
		return "512", true, true
	case 'd':
		return strconv.FormatUint(uint64(info.volSerial), 10), true, true
	case 'D':
		return strconv.FormatUint(uint64(info.volSerial), 16), false, true
	case 'f':
		return strconv.FormatUint(uint64(info.attrs), 16), false, true
	case 'F':
		return fileType(info.fi), false, true
	case 'g':
		return "0", true, true
	case 'G':
		return "-", false, true
	case 'h':
		return strconv.FormatUint(uint64(info.links), 10), true, true
	case 'i':
		return strconv.FormatUint(info.index, 10), true, true
	case 'n':
		return info.name, false, true
	case 'N':
		return quoteName(info), false, true
	case 'o':
		return "4096", true, true
	case 's':
		return strconv.FormatInt(info.size, 10), true, true
	case 't', 'T':
		return "0", false, true
	case 'u':
		sid, _ := owner(info.name)
		return sid, false, true
	case 'U':
		_, user := owner(info.name)
		return user, false, true
	case 'w':
		if info.btime.IsZero() {
			return "-", false, true
		}
		return humanTime(info.btime), false, true
	case 'W':
		if info.btime.IsZero() {
			return "0", true, true
		}
		return unix(info.btime), true, true
	case 'x':
		return humanTime(info.atime), false, true
	case 'X':
		return unix(info.atime), true, true
	case 'y':
		return humanTime(info.mtime), false, true
	case 'Y':
		return unix(info.mtime), true, true
	case 'z':
		return humanTime(info.ctime), false, true
	case 'Z':
		return unix(info.ctime), true, true
	}
	return "", false, false
}

// unescape decodes one backslash escape at the start of s, returning the
// number of bytes consumed and the result.
func unescape(s string) (int, string) {
	if len(s) < 2 {
		return 1, `\`
	}
	switch s[1] {
	case 'n':
		return 2, "\n"
	case 't':
		return 2, "\t"
	case 'r':
		return 2, "\r"
	case 'a':
		return 2, "\a"
	case 'b':
		return 2, "\b"
	case 'f':
		return 2, "\f"
	case 'v':
		return 2, "\v"
	case 'e':
		return 2, "\x1b"
	case '\\':
		return 2, `\`
	case '"':
		return 2, `"`
	case 'x':
		j := 2
		for j < len(s) && j < 4 && strings.IndexByte("0123456789abcdefABCDEF", s[j]) >= 0 {
			j++
		}
		if j == 2 {
			return 2, `\x`
		}
		v, _ := strconv.ParseUint(s[2:j], 16, 8)
		return j, string([]byte{byte(v)})
	case '0', '1', '2', '3', '4', '5', '6', '7':
		j := 1
		for j < len(s) && j < 4 && s[j] >= '0' && s[j] <= '7' {
			j++
		}
		v, _ := strconv.ParseUint(s[1:j], 8, 16)
		return j, string([]byte{byte(v)})
	}
	return 2, s[:2]
}
