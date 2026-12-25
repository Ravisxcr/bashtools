package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	stdpng "image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("file")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

// fakePE builds a minimal PE image header.
func fakePE(plus, dll bool, subsystem uint16, machine uint16) []byte {
	b := make([]byte, 512)
	copy(b, "MZ")
	binary.LittleEndian.PutUint32(b[0x3c:], 0x80)
	copy(b[0x80:], "PE\x00\x00")
	coff := b[0x84:]
	binary.LittleEndian.PutUint16(coff[0:], machine)
	optSize := uint16(224)
	magic := uint16(0x10b)
	if plus {
		optSize, magic = 240, 0x20b
	}
	binary.LittleEndian.PutUint16(coff[16:], optSize)
	chars := uint16(0x0002)
	if dll {
		chars |= 0x2000
	}
	binary.LittleEndian.PutUint16(coff[18:], chars)
	opt := coff[20:]
	binary.LittleEndian.PutUint16(opt[0:], magic)
	binary.LittleEndian.PutUint16(opt[68:], subsystem)
	return b
}

func fakeELF(class, typ, machine byte) []byte {
	b := make([]byte, 64)
	copy(b, "\x7fELF")
	b[4], b[5], b[6] = class, 1, 1
	b[16], b[18] = typ, machine
	return b
}

func encodeImage(t *testing.T, kind string) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 3, 2))
	img.Set(0, 0, color.RGBA{255, 0, 0, 128})
	var buf bytes.Buffer
	var err error
	switch kind {
	case "png":
		err = stdpng.Encode(&buf, img)
	case "jpeg":
		err = jpeg.Encode(&buf, img, nil)
	case "gif":
		err = gif.Encode(&buf, img, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func zipBytes(t *testing.T, names ...string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, n := range names {
		w, _ := zw.Create(n)
		w.Write([]byte("content"))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestIdentifyUnit(t *testing.T) {
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	zw.Name = "orig.txt"
	zw.Write([]byte("hello"))
	zw.Close()

	var tb bytes.Buffer
	tw := tar.NewWriter(&tb)
	tw.WriteHeader(&tar.Header{Name: "a", Mode: 0o644, Size: 1, Format: tar.FormatUSTAR})
	tw.Write([]byte("x"))
	tw.Close()
	var gnu bytes.Buffer
	tw = tar.NewWriter(&gnu)
	tw.WriteHeader(&tar.Header{Name: "a", Mode: 0o644, Size: 1, Format: tar.FormatGNU})
	tw.Write([]byte("x"))
	tw.Close()

	bmp := make([]byte, 60)
	copy(bmp, "BM")
	binary.LittleEndian.PutUint32(bmp[14:], 40)
	binary.LittleEndian.PutUint32(bmp[18:], 4)
	binary.LittleEndian.PutUint32(bmp[22:], 5)

	cases := []struct {
		name string
		data []byte
		desc string
		mime string
		cs   string
	}{
		{"empty", nil, "empty", "inode/x-empty", "binary"},
		{"pe32+ console", fakePE(true, false, 3, 0x8664), "PE32+ executable (console) x86-64, for MS Windows", "application/x-dosexec", "binary"},
		{"pe32 gui", fakePE(false, false, 2, 0x14c), "PE32 executable (GUI) Intel 80386, for MS Windows", "application/x-dosexec", "binary"},
		{"dll", fakePE(true, true, 2, 0x8664), "PE32+ executable (DLL) (GUI) x86-64, for MS Windows", "application/x-dosexec", "binary"},
		{"arm64", fakePE(true, false, 3, 0xaa64), "PE32+ executable (console) Aarch64, for MS Windows", "application/x-dosexec", "binary"},
		{"dos", append([]byte("MZ"), make([]byte, 100)...), "MS-DOS executable", "application/x-dosexec", "binary"},
		{"elf exec", fakeELF(2, 2, 62), "ELF 64-bit LSB executable, x86-64, version 1 (SYSV)", "application/x-executable", "binary"},
		{"elf so", fakeELF(1, 3, 3), "ELF 32-bit LSB shared object, Intel 80386, version 1 (SYSV)", "application/x-sharedlib", "binary"},
		{"elf rel", fakeELF(2, 1, 183), "ELF 64-bit LSB relocatable, ARM aarch64, version 1 (SYSV)", "application/x-object", "binary"},
		{"pdf", []byte("%PDF-1.7\n%..."), "PDF document, version 1.7", "application/pdf", "binary"},
		{"png", encodeImage(t, "png"), "PNG image data, 3 x 2, 8-bit/color RGBA, non-interlaced", "image/png", "binary"},
		{"jpeg", encodeImage(t, "jpeg"), "JPEG image data", "image/jpeg", "binary"},
		{"gif", encodeImage(t, "gif"), "GIF image data, version 89a, 3 x 2", "image/gif", "binary"},
		{"bmp", bmp, "PC bitmap, 4 x 5", "image/bmp", "binary"},
		{"zip", zipBytes(t, "a.txt"), "Zip archive data", "application/zip", "binary"},
		{"docx", zipBytes(t, "[Content_Types].xml", "word/document.xml"), "Microsoft Word 2007+", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", "binary"},
		{"xlsx", zipBytes(t, "[Content_Types].xml", "xl/workbook.xml"), "Microsoft Excel 2007+", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", "binary"},
		{"pptx", zipBytes(t, "[Content_Types].xml", "ppt/presentation.xml"), "Microsoft PowerPoint 2007+", "application/vnd.openxmlformats-officedocument.presentationml.presentation", "binary"},
		{"jar", zipBytes(t, "META-INF/MANIFEST.MF"), "Java archive data (JAR)", "application/java-archive", "binary"},
		{"gzip", gz.Bytes(), `gzip compressed data, was "orig.txt"`, "application/gzip", "binary"},
		{"bzip2", []byte("BZh91AY&SY"), "bzip2 compressed data", "application/x-bzip2", "binary"},
		{"xz", []byte("\xfd7zXZ\x00\x00"), "XZ compressed data", "application/x-xz", "binary"},
		{"7z", []byte("7z\xbc\xaf\x27\x1c\x00\x04"), "7-zip archive data", "application/x-7z-compressed", "binary"},
		{"tar", tb.Bytes(), "POSIX tar archive", "application/x-tar", "binary"},
		{"gnu tar", gnu.Bytes(), "POSIX tar archive (GNU)", "application/x-tar", "binary"},
		{"ascii", []byte("hello\nworld\n"), "ASCII text", "text/plain", "us-ascii"},
		{"crlf", []byte("hello\r\nworld\r\n"), "ASCII text, with CRLF line terminators", "text/plain", "us-ascii"},
		{"cr", []byte("hello\rworld\r"), "ASCII text, with CR line terminators", "text/plain", "us-ascii"},
		{"mixed", []byte("a\r\nb\n"), "ASCII text, with CRLF, LF line terminators", "text/plain", "us-ascii"},
		{"noterm", []byte("hello"), "ASCII text, with no line terminators", "text/plain", "us-ascii"},
		{"utf8", []byte("héllo\n"), "Unicode text, UTF-8 text", "text/plain", "utf-8"},
		{"utf8 bom", []byte("\xef\xbb\xbfhi\r\n"), "Unicode text, UTF-8 (with BOM) text, with CRLF line terminators", "text/plain", "utf-8"},
		{"utf16le", []byte("\xff\xfeh\x00i\x00\r\x00\n\x00"), "Unicode text, UTF-16, little-endian text, with CRLF line terminators", "text/plain", "utf-16le"},
		{"utf16be", []byte("\xfe\xff\x00h\x00i\x00\n"), "Unicode text, UTF-16, big-endian text", "text/plain", "utf-16be"},
		{"latin1", []byte("caf\xe9\n"), "ISO-8859 text", "text/plain", "iso-8859-1"},
		{"data", []byte{0, 1, 2, 3, 0xff}, "data", "application/octet-stream", "binary"},
	}
	for _, c := range cases {
		r := identify(c.data)
		if r.desc != c.desc || r.mime != c.mime || r.charset != c.cs {
			t.Errorf("%s: got %q %q %q, want %q %q %q", c.name, r.desc, r.mime, r.charset, c.desc, c.mime, c.cs)
		}
	}
}

func TestTerminators(t *testing.T) {
	for in, want := range map[string]string{"a\n": "", "a": ", with no line terminators", "a\r\n": ", with CRLF line terminators", "a\r": ", with CR line terminators"} {
		if got := terminators([]byte(in)); got != want {
			t.Errorf("terminators(%q) = %q", in, got)
		}
	}
}

func TestCommandLine(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "a.txt", "hello\n")
	testutil.WriteFile(t, dir, "longer.dat", "\x00\x01")
	os.Mkdir(filepath.Join(dir, "sub"), 0o755)
	testutil.WriteFile(t, dir, "empty", "")

	r := bin.Run(t, testutil.Opts{Dir: dir}, "a.txt", "longer.dat", "sub", "empty")
	want := "a.txt:      ASCII text\nlonger.dat: data\nsub:        directory\nempty:      empty\n"
	if r.Code != 0 || r.Stdout != want {
		t.Errorf("padded:\n%q\nwant\n%q", r.Stdout, want)
	}
	for _, a := range []string{"-N", "--no-pad"} {
		r = bin.Run(t, testutil.Opts{Dir: dir}, a, "a.txt", "longer.dat")
		if r.Stdout != "a.txt: ASCII text\nlonger.dat: data\n" {
			t.Errorf("%s: %q", a, r.Stdout)
		}
	}
	for _, a := range []string{"-b", "--brief"} {
		r = bin.Run(t, testutil.Opts{Dir: dir}, a, "a.txt")
		if r.Stdout != "ASCII text\n" {
			t.Errorf("%s: %q", a, r.Stdout)
		}
	}
	for _, a := range []string{"-i", "--mime"} {
		r = bin.Run(t, testutil.Opts{Dir: dir}, a, "a.txt")
		if r.Stdout != "a.txt: text/plain; charset=us-ascii\n" {
			t.Errorf("%s: %q", a, r.Stdout)
		}
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "--mime-type", "-b", "sub")
	if r.Stdout != "inode/directory\n" {
		t.Errorf("--mime-type: %q", r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "--mime-encoding", "a.txt")
	if r.Stdout != "a.txt: us-ascii\n" {
		t.Errorf("--mime-encoding: %q", r.Stdout)
	}
	for _, args := range [][]string{{"-F", "#"}, {"-F#"}, {"--separator=#"}, {"--separator", "#"}} {
		r = bin.Run(t, testutil.Opts{Dir: dir}, append(args, "a.txt")...)
		if r.Stdout != "a.txt# ASCII text\n" {
			t.Errorf("%q: %q", args, r.Stdout)
		}
	}
	r = bin.Run(t, testutil.Opts{Dir: dir, Stdin: "\x89PNG\r\n\x1a\n"}, "-")
	if r.Stdout != "/dev/stdin: PNG image data\n" {
		t.Errorf("stdin: %q", r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "*.txt")
	if r.Stdout != "a.txt: ASCII text\n" {
		t.Errorf("wildcard: %q", r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "--", "a.txt")
	if r.Stdout != "a.txt: ASCII text\n" {
		t.Errorf("--: %q", r.Stdout)
	}
}

func TestOwnBinary(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "-b", bin.Path)
	arch := map[string]string{"amd64": "x86-64", "386": "Intel 80386", "arm64": "Aarch64"}[runtime.GOARCH]
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "PE32") || !strings.Contains(r.Stdout, "(console) "+arch) ||
		!strings.HasSuffix(r.Stdout, "for MS Windows\n") {
		t.Errorf("own binary: %q", r.Stdout)
	}
}

func TestSymlinks(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "target.txt", "hi\n")
	if err := os.Symlink("target.txt", filepath.Join(dir, "link")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	os.Symlink("nothing", filepath.Join(dir, "broken"))
	for _, args := range [][]string{{"link"}, {"-h", "link"}, {"--no-dereference", "link"}} {
		r := bin.Run(t, testutil.Opts{Dir: dir}, args...)
		if r.Stdout != "link: symbolic link to target.txt\n" {
			t.Errorf("%q: %q", args, r.Stdout)
		}
	}
	for _, args := range [][]string{{"-L", "link"}, {"--dereference", "link"}} {
		r := bin.Run(t, testutil.Opts{Dir: dir}, args...)
		if r.Stdout != "link: ASCII text\n" {
			t.Errorf("%q: %q", args, r.Stdout)
		}
	}
	r := bin.Run(t, testutil.Opts{Dir: dir}, "-b", "--mime-type", "link")
	if r.Stdout != "inode/symlink\n" {
		t.Errorf("symlink mime: %q", r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "broken")
	if r.Stdout != "broken: broken symbolic link to nothing\n" {
		t.Errorf("broken: %q", r.Stdout)
	}
}

func TestErrors(t *testing.T) {
	dir := t.TempDir()
	r := bin.Run(t, testutil.Opts{Dir: dir}, "missing")
	if r.Code != 0 || r.Stdout != "missing: cannot open `missing' (No such file or directory)\n" {
		t.Errorf("missing: %d %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-i", "missing")
	if r.Stdout != "missing: cannot open `missing' (No such file or directory)\n" {
		t.Errorf("missing -i: %q", r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-E", "missing")
	if r.Code != 1 || r.Stderr != "file: cannot open `missing' (No such file or directory)\n" {
		t.Errorf("-E: %d %q", r.Code, r.Stderr)
	}
	for _, c := range []struct {
		args []string
		msg  string
	}{
		{nil, "missing operand"},
		{[]string{"-Q", "x"}, "invalid option -- 'Q'"},
		{[]string{"--bogus", "x"}, "unrecognized option '--bogus'"},
		{[]string{"-F"}, "option requires an argument -- 'F'"},
		{[]string{"--separator"}, "option '--separator' requires an argument"},
	} {
		r = bin.Run(t, testutil.Opts{Dir: dir}, c.args...)
		if r.Code != 1 || !strings.Contains(r.Stderr, c.msg) || !strings.Contains(r.Stderr, "Try 'file --help'") {
			t.Errorf("%q: %d %q", c.args, r.Code, r.Stderr)
		}
	}
	r = bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: file") {
		t.Errorf("--help: %d %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "file (wintools) 0.1\n" {
		t.Errorf("--version: %d %q", r.Code, r.Stdout)
	}
}
