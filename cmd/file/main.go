// file - determine file type (a subset of the Unix file(1) command).
package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"unicode/utf8"

	"wintools/internal/fsutil"
)

const usage = `Usage: file [OPTION...] [FILE...]
Determine type of FILEs.

  -b, --brief                do not prepend filenames to output lines
  -E                         on filesystem errors (file not found etc), issue
                               an error message and exit
  -h, --no-dereference       don't follow symlinks (default)
  -i, --mime                 output MIME type strings (--mime-type and
                               --mime-encoding)
      --mime-type            output the MIME type
      --mime-encoding        output the MIME encoding
  -L, --dereference          follow symlinks
  -N, --no-pad               do not pad output
  -F, --separator=STRING     use string as separator instead of ':'
      --help                 display this help and exit
      --version              output version information and exit

FILE '-' reads standard input (reported as /dev/stdin).

This is a built-in subset of file(1) magic: directories, symlinks, empty
files, PE (EXE/DLL) and ELF binaries, MS-DOS executables, PDF, PNG, JPEG,
GIF, BMP, ZIP (and Office Open XML documents), gzip, bzip2, xz, 7-zip, tar,
and text (ASCII, UTF-8, UTF-16 with BOM, ISO-8859) with its line terminators.
Anything else is reported as 'data'. Wildcards in FILE are expanded.
`

const sniffLen = 1 << 20

type options struct {
	brief, deref, noPad, exitOnErr bool
	mimeType, mimeEnc              bool
	sep                            string
}

func main() {
	o := options{sep: ":"}
	var files []string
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
			case "--brief":
				o.brief = true
			case "--no-dereference":
				o.deref = false
			case "--dereference":
				o.deref = true
			case "--mime":
				o.mimeType, o.mimeEnc = true, true
			case "--mime-type":
				o.mimeType = true
			case "--mime-encoding":
				o.mimeEnc = true
			case "--no-pad":
				o.noPad = true
			case "--separator":
				if !hasVal {
					if len(args) == 0 {
						fatalUsage("option '--separator' requires an argument")
					}
					val, args = args[0], args[1:]
				}
				o.sep = val
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("file (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			short := arg[1:]
			for i := 0; i < len(short); i++ {
				switch c := short[i]; c {
				case 'b':
					o.brief = true
				case 'E':
					o.exitOnErr = true
				case 'h':
					o.deref = false
				case 'i':
					o.mimeType, o.mimeEnc = true, true
				case 'L':
					o.deref = true
				case 'N':
					o.noPad = true
				case 'F':
					v := short[i+1:]
					if v == "" {
						if len(args) == 0 {
							fatalUsage("option requires an argument -- 'F'")
						}
						v, args = args[0], args[1:]
					}
					o.sep = v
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
	files = fsutil.ExpandArgs(files)

	width := 0
	for _, f := range files {
		if n := utf8.RuneCountInString(displayName(f)); n > width {
			width = n
		}
	}
	for _, f := range files {
		res, err := identifyPath(f, o.deref)
		if err != nil && o.exitOnErr {
			fmt.Fprintf(os.Stderr, "file: %s\n", res.desc)
			os.Exit(1)
		}
		line := res.format(&o)
		if !o.brief {
			name := displayName(f)
			pad := ""
			if !o.noPad {
				pad = strings.Repeat(" ", width-utf8.RuneCountInString(name))
			}
			line = name + o.sep + pad + " " + line
		}
		fmt.Println(line)
	}
}

func displayName(f string) string {
	if f == "-" {
		return "/dev/stdin"
	}
	return f
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "file: %s\nTry 'file --help' for more information.\n", msg)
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

// result is a file's identification.
type result struct {
	desc    string // human-readable description
	mime    string // MIME type
	charset string // MIME encoding
}

func (r result) format(o *options) string {
	switch {
	case r.mime == "": // error message
		return r.desc
	case o.mimeType && o.mimeEnc:
		return r.mime + "; charset=" + r.charset
	case o.mimeType:
		return r.mime
	case o.mimeEnc:
		return r.charset
	}
	return r.desc
}

func identifyPath(name string, deref bool) (result, error) {
	if name == "-" {
		data, err := io.ReadAll(io.LimitReader(os.Stdin, sniffLen))
		if err != nil {
			return result{desc: fmt.Sprintf("cannot read `/dev/stdin' (%s)", reason(err)), charset: "binary"}, err
		}
		return identify(data), nil
	}
	var fi fs.FileInfo
	var err error
	if deref {
		fi, err = os.Stat(name)
	} else {
		fi, err = os.Lstat(name)
	}
	if err != nil {
		return result{desc: fmt.Sprintf("cannot open `%s' (%s)", name, reason(err)), charset: "binary"}, err
	}
	switch {
	case fi.Mode()&fs.ModeSymlink != 0:
		target, _ := os.Readlink(name)
		r := result{desc: "symbolic link to " + target, mime: "inode/symlink", charset: "binary"}
		if _, err := os.Stat(name); err != nil {
			r.desc = "broken symbolic link to " + target
		}
		return r, nil
	case fi.IsDir():
		return result{desc: "directory", mime: "inode/directory", charset: "binary"}, nil
	case !fi.Mode().IsRegular():
		return result{desc: "special", mime: "inode/x-special", charset: "binary"}, nil
	}
	f, err := os.Open(name)
	if err != nil {
		return result{desc: fmt.Sprintf("cannot open `%s' (%s)", name, reason(err)), charset: "binary"}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, sniffLen))
	if err != nil {
		return result{desc: fmt.Sprintf("cannot read `%s' (%s)", name, reason(err)), charset: "binary"}, err
	}
	return identify(data), nil
}

func opaque(desc, mime string) result { return result{desc: desc, mime: mime, charset: "binary"} }

// identify classifies file content.
func identify(b []byte) result {
	if len(b) == 0 {
		return opaque("empty", "inode/x-empty")
	}
	if r, ok := magic(b); ok {
		return r
	}
	return text(b)
}

func magic(b []byte) (result, bool) {
	has := func(off int, sig string) bool {
		return len(b) >= off+len(sig) && string(b[off:off+len(sig)]) == sig
	}
	switch {
	case has(0, "MZ"):
		return exe(b), true
	case has(0, "\x7fELF"):
		return elf(b), true
	case has(0, "%PDF-"):
		v := ""
		if len(b) >= 8 {
			v = ", version " + strings.TrimRight(string(b[5:8]), "\r\n ")
		}
		return opaque("PDF document"+v, "application/pdf"), true
	case has(0, "\x89PNG\r\n\x1a\n"):
		return png(b), true
	case has(0, "\xff\xd8\xff"):
		return opaque("JPEG image data", "image/jpeg"), true
	case has(0, "GIF87a"), has(0, "GIF89a"):
		d := "GIF image data, version " + string(b[3:6])
		if len(b) >= 10 {
			d += fmt.Sprintf(", %d x %d", binary.LittleEndian.Uint16(b[6:]), binary.LittleEndian.Uint16(b[8:]))
		}
		return opaque(d, "image/gif"), true
	case has(0, "BM") && len(b) >= 26 && isDIBHeader(binary.LittleEndian.Uint32(b[14:])):
		d := fmt.Sprintf("PC bitmap, %d x %d", int32(binary.LittleEndian.Uint32(b[18:])), int32(binary.LittleEndian.Uint32(b[22:])))
		return opaque(d, "image/bmp"), true
	case has(0, "PK\x03\x04"), has(0, "PK\x05\x06"):
		return zipType(b), true
	case has(0, "\x1f\x8b"):
		return gzipType(b), true
	case has(0, "BZh"):
		return opaque("bzip2 compressed data", "application/x-bzip2"), true
	case has(0, "\xfd7zXZ\x00"):
		return opaque("XZ compressed data", "application/x-xz"), true
	case has(0, "7z\xbc\xaf\x27\x1c"):
		return opaque("7-zip archive data", "application/x-7z-compressed"), true
	case has(257, "ustar\x0000"):
		return opaque("POSIX tar archive", "application/x-tar"), true
	case has(257, "ustar  \x00"):
		return opaque("POSIX tar archive (GNU)", "application/x-tar"), true
	}
	return result{}, false
}

func isDIBHeader(n uint32) bool {
	return n == 40 || n == 52 || n == 56 || n == 108 || n == 124
}

// exe identifies MZ executables: PE32/PE32+ images or plain MS-DOS programs.
func exe(b []byte) result {
	dos := opaque("MS-DOS executable", "application/x-dosexec")
	if len(b) < 0x40 {
		return dos
	}
	off := int(binary.LittleEndian.Uint32(b[0x3c:]))
	if off <= 0 || off+24 > len(b) || string(b[off:off+4]) != "PE\x00\x00" {
		return dos
	}
	coff := b[off+4:]
	machine := binary.LittleEndian.Uint16(coff[0:])
	chars := binary.LittleEndian.Uint16(coff[18:])
	optSize := int(binary.LittleEndian.Uint16(coff[16:]))
	opt := coff[20:]
	kind := "PE32"
	subsystem := uint16(0)
	if optSize >= 70 && len(opt) >= 70 {
		if binary.LittleEndian.Uint16(opt[0:]) == 0x20b {
			kind = "PE32+"
		}
		subsystem = binary.LittleEndian.Uint16(opt[68:])
	}
	d := kind + " executable"
	if chars&0x2000 != 0 {
		d += " (DLL)"
	}
	switch subsystem {
	case 2:
		d += " (GUI)"
	case 3:
		d += " (console)"
	case 1:
		d += " (native)"
	case 10, 11, 12:
		d += " (EFI application)"
	}
	arch := map[uint16]string{0x14c: "Intel 80386", 0x8664: "x86-64", 0xaa64: "Aarch64", 0x1c0: "ARM", 0x1c4: "ARMv7 Thumb", 0x200: "Intel Itanium"}[machine]
	if arch == "" {
		arch = fmt.Sprintf("unknown machine 0x%x", machine)
	}
	d += " " + arch
	if hasCLR(opt, kind == "PE32+", optSize) {
		d += " Mono/.Net assembly"
	}
	d += ", for MS Windows"
	return opaque(d, "application/x-dosexec")
}

// hasCLR reports whether the optional header has a CLR runtime directory.
func hasCLR(opt []byte, plus bool, size int) bool {
	base := 96
	if plus {
		base = 112
	}
	idx := base + 14*8
	if size < idx+8 || len(opt) < idx+8 {
		return false
	}
	return binary.LittleEndian.Uint32(opt[idx:]) != 0
}

func elf(b []byte) result {
	if len(b) < 20 {
		return opaque("ELF", "application/octet-stream")
	}
	class := map[byte]string{1: "32-bit", 2: "64-bit"}[b[4]]
	var order binary.ByteOrder = binary.LittleEndian
	endian := "LSB"
	if b[5] == 2 {
		order, endian = binary.BigEndian, "MSB"
	}
	typ := order.Uint16(b[16:])
	machine := order.Uint16(b[18:])
	kinds := map[uint16][2]string{
		1: {"relocatable", "application/x-object"},
		2: {"executable", "application/x-executable"},
		3: {"shared object", "application/x-sharedlib"},
		4: {"core file", "application/x-coredump"},
	}
	k, ok := kinds[typ]
	if !ok {
		k = [2]string{"unknown type", "application/octet-stream"}
	}
	arch := map[uint16]string{3: "Intel 80386", 62: "x86-64", 183: "ARM aarch64", 40: "ARM", 243: "UCB RISC-V", 8: "MIPS", 20: "PowerPC", 21: "64-bit PowerPC"}[machine]
	if arch == "" {
		arch = fmt.Sprintf("unknown arch 0x%x", machine)
	}
	return opaque(fmt.Sprintf("ELF %s %s %s, %s, version %d (SYSV)", class, endian, k[0], arch, b[6]), k[1])
}

func png(b []byte) result {
	d := "PNG image data"
	if len(b) >= 29 && string(b[12:16]) == "IHDR" {
		w := binary.BigEndian.Uint32(b[16:])
		h := binary.BigEndian.Uint32(b[20:])
		depth, color, interlace := b[24], b[25], b[28]
		colors := map[byte]string{0: " grayscale", 2: "/color RGB", 3: " colormap", 4: " gray+alpha", 6: "/color RGBA"}
		c, ok := colors[color]
		if !ok {
			c = " unknown color type"
		}
		il := "non-interlaced"
		if interlace == 1 {
			il = "interlaced"
		}
		d += fmt.Sprintf(", %d x %d, %d-bit%s, %s", w, h, depth, c, il)
	}
	return opaque(d, "image/png")
}

// zipType distinguishes Office Open XML documents and Java archives from
// plain ZIP files by the member names near the start of the archive.
func zipType(b []byte) result {
	if bytes.Contains(b, []byte("[Content_Types].xml")) || bytes.Contains(b, []byte("_rels/.rels")) {
		switch {
		case bytes.Contains(b, []byte("word/")):
			return opaque("Microsoft Word 2007+", "application/vnd.openxmlformats-officedocument.wordprocessingml.document")
		case bytes.Contains(b, []byte("xl/")):
			return opaque("Microsoft Excel 2007+", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
		case bytes.Contains(b, []byte("ppt/")):
			return opaque("Microsoft PowerPoint 2007+", "application/vnd.openxmlformats-officedocument.presentationml.presentation")
		}
	}
	if bytes.Contains(b, []byte("META-INF/MANIFEST.MF")) {
		return opaque("Java archive data (JAR)", "application/java-archive")
	}
	return opaque("Zip archive data", "application/zip")
}

func gzipType(b []byte) result {
	d := "gzip compressed data"
	if len(b) >= 10 && b[3]&0x08 != 0 { // FNAME
		p := 10
		if b[3]&0x04 != 0 && len(b) >= 12 { // FEXTRA
			p += 2 + int(binary.LittleEndian.Uint16(b[10:]))
		}
		if p < len(b) {
			if end := bytes.IndexByte(b[p:], 0); end >= 0 {
				d += fmt.Sprintf(", was \"%s\"", b[p:p+end])
			}
		}
	}
	return opaque(d, "application/gzip")
}

// text classifies content that matched no magic number.
func text(b []byte) result {
	switch {
	case bytes.HasPrefix(b, []byte{0xef, 0xbb, 0xbf}):
		if !looksText(b[3:], true) {
			break
		}
		return result{"Unicode text, UTF-8 (with BOM) text" + terminators(b[3:]), "text/plain", "utf-8"}
	case bytes.HasPrefix(b, []byte{0xff, 0xfe}):
		return result{"Unicode text, UTF-16, little-endian text" + terminators(utf16Bytes(b[2:], binary.LittleEndian)), "text/plain", "utf-16le"}
	case bytes.HasPrefix(b, []byte{0xfe, 0xff}):
		return result{"Unicode text, UTF-16, big-endian text" + terminators(utf16Bytes(b[2:], binary.BigEndian)), "text/plain", "utf-16be"}
	}
	ascii := true
	for _, c := range b {
		if c >= 0x80 {
			ascii = false
			break
		}
	}
	switch {
	case ascii && looksText(b, false):
		return result{"ASCII text" + terminators(b), "text/plain", "us-ascii"}
	case !ascii && utf8Valid(b) && looksText(b, true):
		return result{"Unicode text, UTF-8 text" + terminators(b), "text/plain", "utf-8"}
	case !ascii && looksText(b, true) && latin1(b):
		return result{"ISO-8859 text" + terminators(b), "text/plain", "iso-8859-1"}
	}
	return opaque("data", "application/octet-stream")
}

// utf8Valid is utf8.Valid but tolerates a sequence cut off by the sniff limit.
func utf8Valid(b []byte) bool {
	if utf8.Valid(b) {
		return true
	}
	if len(b) < sniffLen {
		return false
	}
	for i := 1; i < 4 && i < len(b); i++ {
		if utf8.Valid(b[:len(b)-i]) {
			return true
		}
	}
	return false
}

// looksText reports whether b has only text control characters (BEL..CR,
// ESC) besides printable bytes; high bytes are allowed when high is set.
func looksText(b []byte, high bool) bool {
	for _, c := range b {
		switch {
		case c >= 0x20 && c < 0x7f:
		case c >= 0x07 && c <= 0x0d, c == 0x1b:
		case c >= 0x80 && high:
		default:
			return false
		}
	}
	return true
}

func latin1(b []byte) bool {
	for _, c := range b {
		if c >= 0x80 && c < 0xa0 {
			return false
		}
	}
	return true
}

// utf16Bytes extracts the low byte of each ASCII code unit, enough for
// line terminator detection.
func utf16Bytes(b []byte, order binary.ByteOrder) []byte {
	out := make([]byte, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		u := order.Uint16(b[i:])
		if u < 0x80 {
			out = append(out, byte(u))
		} else {
			out = append(out, 'x')
		}
	}
	return out
}

// terminators describes the line endings like file(1).
func terminators(b []byte) string {
	var crlf, lf, cr int
	for i := 0; i < len(b); i++ {
		switch b[i] {
		case '\r':
			if i+1 < len(b) && b[i+1] == '\n' {
				crlf++
				i++
			} else {
				cr++
			}
		case '\n':
			lf++
		}
	}
	var kinds []string
	if crlf > 0 {
		kinds = append(kinds, "CRLF")
	}
	if cr > 0 {
		kinds = append(kinds, "CR")
	}
	if lf > 0 && len(kinds) > 0 {
		kinds = append(kinds, "LF")
	}
	switch {
	case len(kinds) > 0:
		return ", with " + strings.Join(kinds, ", ") + " line terminators"
	case lf == 0:
		return ", with no line terminators"
	}
	return ""
}
