// gzip - compress or expand files (GNU gzip style). Invoked as gunzip it
// decompresses; invoked as zcat it decompresses to standard output.
package main

import (
	"bufio"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"wintools/internal/fsutil"
)

const usage = `Usage: gzip [OPTION]... [FILE]...
Compress or uncompress FILEs (by default, compress FILES in-place).

Mandatory arguments to long options are mandatory for short options too.

  -c, --stdout      write on standard output, keep original files unchanged
  -d, --decompress  decompress
  -f, --force       force overwrite of output file and compress links
  -h, --help        give this help
  -k, --keep        keep (don't delete) input files
  -l, --list        list compressed file contents
  -n, --no-name     do not save or restore the original name and timestamp
  -N, --name        save or restore the original name and timestamp
  -q, --quiet       suppress all warnings
  -r, --recursive   operate recursively on directories
  -S, --suffix=SUF  use suffix SUF on compressed files
  -t, --test        test compressed file integrity
  -v, --verbose     verbose mode
  -V, --version     display version number
  -1, --fast        compress faster
  -9, --best        compress better

With no FILE, or when FILE is -, read standard input.

The output file gets the modification time of the input file. Invoked as
gunzip the default is -d; invoked as zcat it is -d -c. Wildcards in FILE
are expanded.
`

type options struct {
	stdout, decompress, force, keep bool
	list, test, recursive           bool
	noName, name                    bool
	quiet, verbose                  bool
	level                           int
	suffix                          string
}

// exit statuses: 0 ok, 1 error, 2 warning.
var status = 0

func warn(format string, args ...any) {
	if status == 0 {
		status = 2
	}
	if !opts.quiet {
		fmt.Fprintf(os.Stderr, "gzip: "+format+"\n", args...)
	}
}

func fail(format string, args ...any) {
	status = 1
	fmt.Fprintf(os.Stderr, "gzip: "+format+"\n", args...)
}

var opts = options{level: gzip.DefaultCompression, suffix: ".gz"}

func main() {
	prog := strings.ToLower(strings.TrimSuffix(filepath.Base(os.Args[0]), filepath.Ext(os.Args[0])))
	switch prog {
	case "gunzip":
		opts.decompress = true
	case "zcat", "gzcat":
		opts.decompress, opts.stdout = true, true
	}
	o := &opts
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
			case "--stdout", "--to-stdout":
				o.stdout = true
			case "--decompress", "--uncompress":
				o.decompress = true
			case "--force":
				o.force = true
			case "--keep":
				o.keep = true
			case "--list":
				o.list = true
			case "--no-name":
				o.noName, o.name = true, false
			case "--name":
				o.name, o.noName = true, false
			case "--quiet":
				o.quiet, o.verbose = true, false
			case "--verbose":
				o.verbose, o.quiet = true, false
			case "--recursive":
				o.recursive = true
			case "--test":
				o.test = true
			case "--fast":
				o.level = 1
			case "--best":
				o.level = 9
			case "--suffix":
				if !hasVal {
					if len(args) == 0 {
						fatalUsage("option '--suffix' requires an argument")
					}
					val, args = args[0], args[1:]
				}
				setSuffix(val)
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("gzip (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			short := arg[1:]
			for i := 0; i < len(short); i++ {
				switch c := short[i]; c {
				case 'c':
					o.stdout = true
				case 'd':
					o.decompress = true
				case 'f':
					o.force = true
				case 'h':
					fmt.Print(usage)
					return
				case 'k':
					o.keep = true
				case 'l':
					o.list = true
				case 'n':
					o.noName, o.name = true, false
				case 'N':
					o.name, o.noName = true, false
				case 'q':
					o.quiet, o.verbose = true, false
				case 'r':
					o.recursive = true
				case 't':
					o.test = true
				case 'v':
					o.verbose, o.quiet = true, false
				case 'V':
					fmt.Println("gzip (wintools) 0.1")
					return
				case '1', '2', '3', '4', '5', '6', '7', '8', '9':
					o.level = int(c - '0')
				case 'S':
					v := short[i+1:]
					if v == "" {
						if len(args) == 0 {
							fatalUsage("option requires an argument -- 'S'")
						}
						v, args = args[0], args[1:]
					}
					setSuffix(v)
					i = len(short)
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", c))
				}
			}
		}
	}
	if o.list || o.test {
		o.decompress = true
	}

	if len(files) == 0 {
		files = []string{"-"}
	}
	files = fsutil.ExpandArgs(files)
	var lister *listing
	if o.list {
		lister = &listing{}
	}
	for _, f := range files {
		if f == "-" {
			doStdin(lister)
			continue
		}
		doPath(f, true, lister)
	}
	if lister != nil {
		lister.finish()
	}
	os.Exit(status)
}

func setSuffix(s string) {
	if s == "" || strings.ContainsAny(s, `/\`) {
		fmt.Fprintf(os.Stderr, "gzip: invalid suffix '%s'\n", s)
		os.Exit(1)
	}
	opts.suffix = s
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "gzip: %s\nTry 'gzip --help' for more information.\n", msg)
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
	case errors.Is(err, gzip.ErrHeader):
		return "not in gzip format"
	case errors.Is(err, gzip.ErrChecksum):
		return "invalid compressed data--crc error"
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "unexpected end of file"
	}
	return err.Error()
}

func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&fs.ModeCharDevice != 0
}

func doStdin(l *listing) {
	o := &opts
	switch {
	case o.list:
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			fail("stdin: %s", reason(err))
			return
		}
		l.add("stdout", data)
	case o.test:
		if err := decompress(os.Stdin, io.Discard); err != nil {
			fail("stdin: %s", reason(err))
		} else if o.verbose {
			fmt.Fprintln(os.Stderr, "stdin:\t OK")
		}
	case o.decompress:
		if isTerminal(os.Stdin) && !o.force {
			fail("compressed data not read from a terminal. Use -f to force decompression.")
			return
		}
		w := bufio.NewWriterSize(os.Stdout, 64*1024)
		err := decompress(os.Stdin, w)
		if ferr := w.Flush(); err == nil {
			err = ferr
		}
		if err != nil {
			fail("stdin: %s", reason(err))
		}
	default:
		if isTerminal(os.Stdout) && !o.force {
			fail("compressed data not written to a terminal. Use -f to force compression.\nFor help, type: gzip -h")
			return
		}
		w := bufio.NewWriterSize(os.Stdout, 64*1024)
		_, err := compress(os.Stdin, w, "", time.Time{})
		if ferr := w.Flush(); err == nil {
			err = ferr
		}
		if err != nil {
			fail("stdin: %s", reason(err))
		}
	}
}

// stripSuffix reports whether name ends in a recognised compressed suffix and
// returns the name without it.
func stripSuffix(name string) (string, bool) {
	lower := strings.ToLower(name)
	base := filepath.Base(lower)
	for _, s := range []string{strings.ToLower(opts.suffix), ".gz", "-gz", ".z", "-z", "_z"} {
		if strings.HasSuffix(lower, s) && len(base) > len(s) {
			return name[:len(name)-len(s)], true
		}
	}
	for _, s := range []string{".tgz", ".taz"} {
		if strings.HasSuffix(lower, s) && len(base) > len(s) {
			return name[:len(name)-len(s)] + ".tar", true
		}
	}
	return name, false
}

func doPath(name string, top bool, l *listing) {
	o := &opts
	fi, err := os.Lstat(name)
	if err != nil && o.decompress && top && errors.Is(err, fs.ErrNotExist) {
		// gunzip foo finds foo.gz
		if alt, aerr := os.Lstat(name + o.suffix); aerr == nil {
			name, fi, err = name+o.suffix, alt, nil
		}
	}
	if err != nil {
		fail("%s: %s", name, reason(err))
		return
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		if !o.force && !o.stdout {
			warn("%s is not a directory or a regular file - ignored", name)
			return
		}
		if fi, err = os.Stat(name); err != nil {
			fail("%s: %s", name, reason(err))
			return
		}
	}
	if fi.IsDir() {
		if !o.recursive {
			warn("%s is a directory -- ignored", name)
			return
		}
		ents, err := os.ReadDir(name)
		if err != nil {
			fail("%s: %s", name, reason(err))
			return
		}
		for _, e := range ents {
			doPath(filepath.Join(name, e.Name()), false, l)
		}
		return
	}
	if !fi.Mode().IsRegular() {
		warn("%s is not a directory or a regular file - ignored", name)
		return
	}
	switch {
	case o.list:
		listFile(name, l)
	case o.test:
		testFile(name)
	case o.decompress:
		decompressFile(name, fi, top)
	default:
		compressFile(name, fi, top)
	}
}

// countingWriter counts bytes written through it.
type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// compress gzips r into w and returns the number of input bytes.
func compress(r io.Reader, w io.Writer, name string, mtime time.Time) (int64, error) {
	zw, err := gzip.NewWriterLevel(w, opts.level)
	if err != nil {
		return 0, err
	}
	if !opts.noName {
		zw.Name = name
		zw.ModTime = mtime
	}
	zw.OS = 11 // NTFS file system
	n, err := io.Copy(zw, r)
	if cerr := zw.Close(); err == nil {
		err = cerr
	}
	return n, err
}

// decompress gunzips r into w. With -f -c, data without a gzip header is
// copied through unchanged (like zcat -f).
func decompress(r io.Reader, w io.Writer) error {
	br := bufio.NewReaderSize(r, 64*1024)
	head, _ := br.Peek(2)
	if len(head) < 2 || head[0] != 0x1f || head[1] != 0x8b {
		if opts.force && opts.stdout && !opts.test {
			_, err := io.Copy(w, br)
			return err
		}
		if len(head) == 0 {
			return io.ErrUnexpectedEOF
		}
		return gzip.ErrHeader
	}
	zr, err := gzip.NewReader(br)
	if err != nil {
		if err == io.EOF {
			return gzip.ErrHeader
		}
		return err
	}
	defer zr.Close()
	_, err = io.Copy(w, zr)
	return err
}

func ratio(in, out int64) float64 {
	if in == 0 {
		return 0
	}
	return 100 * float64(in-out) / float64(in)
}

func compressFile(name string, fi fs.FileInfo, top bool) {
	o := &opts
	if _, has := stripSuffix(name); has && !o.stdout {
		if top || o.verbose {
			warn("%s already has %s suffix -- unchanged", name, o.suffix)
		}
		return
	}
	in, err := os.Open(name)
	if err != nil {
		fail("%s: %s", name, reason(err))
		return
	}
	defer in.Close()
	base := filepath.Base(name)
	if o.stdout {
		w := bufio.NewWriterSize(os.Stdout, 64*1024)
		cw := &countingWriter{w: w}
		n, err := compress(in, cw, base, fi.ModTime())
		if ferr := w.Flush(); err == nil {
			err = ferr
		}
		if err != nil {
			fail("%s: %s", name, reason(err))
			return
		}
		if o.verbose {
			fmt.Fprintf(os.Stderr, "%s:\t%5.1f%%\n", name, ratio(n, cw.n))
		}
		return
	}
	outName := name + o.suffix
	n, written, ok := writeOutput(name, outName, func(w io.Writer) (int64, error) {
		return compress(in, w, base, fi.ModTime())
	}, fi)
	if !ok {
		return
	}
	in.Close()
	finish(name, outName, fi)
	if o.verbose {
		fmt.Fprintf(os.Stderr, "%s:\t%5.1f%% -- %s %s\n", name, ratio(n, written), replacedWord(), outName)
	}
}

func replacedWord() string {
	if opts.keep {
		return "created"
	}
	return "replaced with"
}

// writeOutput creates outName (refusing to overwrite without -f), fills it
// with produce, and removes it again on failure. It returns produce's count
// and the number of bytes written.
func writeOutput(inName, outName string, produce func(io.Writer) (int64, error), src fs.FileInfo) (int64, int64, bool) {
	if ofi, err := os.Stat(outName); err == nil {
		if os.SameFile(ofi, src) {
			fail("%s: input and output are the same file", outName)
			return 0, 0, false
		}
		if !opts.force {
			warn("%s already exists; not overwritten", outName)
			return 0, 0, false
		}
	}
	out, err := os.Create(outName)
	if err != nil {
		fail("%s: %s", outName, reason(err))
		return 0, 0, false
	}
	bw := bufio.NewWriterSize(out, 64*1024)
	cw := &countingWriter{w: bw}
	n, err := produce(cw)
	if err == nil {
		err = bw.Flush()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(outName)
		fail("%s: %s", inName, reason(err))
		return n, cw.n, false
	}
	return n, cw.n, true
}

// finish copies the input's timestamps to the output and removes the input
// unless -k was given.
func finish(inName, outName string, fi fs.FileInfo) {
	os.Chtimes(outName, fsutil.AccessTime(fi), fi.ModTime())
	if !opts.keep {
		if err := os.Remove(inName); err != nil {
			fail("%s: %s", inName, reason(err))
		}
	}
}

func decompressFile(name string, fi fs.FileInfo, top bool) {
	o := &opts
	outName, has := stripSuffix(name)
	if !has && !o.stdout {
		if top || o.verbose {
			warn("%s: unknown suffix -- ignored", name)
		}
		return
	}
	in, err := os.Open(name)
	if err != nil {
		fail("%s: %s", name, reason(err))
		return
	}
	defer in.Close()
	if o.stdout {
		w := bufio.NewWriterSize(os.Stdout, 64*1024)
		err := decompress(in, w)
		if ferr := w.Flush(); err == nil {
			err = ferr
		}
		if err != nil {
			fail("%s: %s", name, reason(err))
		}
		return
	}
	var hdr gzip.Header
	if o.name {
		if zr, err := gzip.NewReader(in); err == nil {
			hdr = zr.Header
			if hdr.Name != "" {
				outName = filepath.Join(filepath.Dir(name), filepath.Base(filepath.FromSlash(hdr.Name)))
			}
		}
		in.Seek(0, io.SeekStart)
	}
	_, written, ok := writeOutput(name, outName, func(w io.Writer) (int64, error) {
		return 0, decompress(in, w)
	}, fi)
	if !ok {
		return
	}
	in.Close()
	finish(name, outName, fi)
	if o.name && !hdr.ModTime.IsZero() {
		os.Chtimes(outName, hdr.ModTime, hdr.ModTime)
	}
	if o.verbose {
		fmt.Fprintf(os.Stderr, "%s:\t%5.1f%% -- %s %s\n", name, ratio(written, fi.Size()), replacedWord(), outName)
	}
}

func testFile(name string) {
	f, err := os.Open(name)
	if err != nil {
		fail("%s: %s", name, reason(err))
		return
	}
	defer f.Close()
	if err := decompress(f, io.Discard); err != nil {
		fail("%s: %s", name, reason(err))
		return
	}
	if opts.verbose {
		fmt.Fprintf(os.Stderr, "%s:\t OK\n", name)
	}
}

// listing accumulates gzip -l output.
type listing struct {
	count          int
	totalC, totalU int64
	headerPrinted  bool
}

func listFile(name string, l *listing) {
	data, err := os.ReadFile(name)
	if err != nil {
		fail("%s: %s", name, reason(err))
		return
	}
	stripped, _ := stripSuffix(name)
	l.add(stripped, data)
}

func (l *listing) add(name string, data []byte) {
	if len(data) < 18 || data[0] != 0x1f || data[1] != 0x8b {
		fail("%s: not in gzip format", name)
		return
	}
	// The trailer holds the uncompressed size modulo 2^32 (of the last
	// member, as in GNU gzip).
	usize := int64(uint32(data[len(data)-4]) | uint32(data[len(data)-3])<<8 | uint32(data[len(data)-2])<<16 | uint32(data[len(data)-1])<<24)
	csize := int64(len(data))
	if !l.headerPrinted {
		fmt.Println("         compressed        uncompressed  ratio uncompressed_name")
		l.headerPrinted = true
	}
	fmt.Printf("%19d %19d %5.1f%% %s\n", csize, usize, listRatio(csize, usize), name)
	l.count++
	l.totalC += csize
	l.totalU += usize
}

// listRatio is GNU's compression ratio for -l (header bytes count against).
func listRatio(c, u int64) float64 {
	if u == 0 {
		return 0
	}
	return 100 * float64(u-c) / float64(u)
}

func (l *listing) finish() {
	if l.count > 1 {
		fmt.Printf("%19d %19d %5.1f%% (totals)\n", l.totalC, l.totalU, listRatio(l.totalC, l.totalU))
	}
}
