// zip - package and compress (archive) files (a subset of Info-ZIP zip).
package main

import (
	"archive/zip"
	"compress/flate"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"wintools/internal/fsutil"
)

const usage = `Usage: zip [OPTION]... ARCHIVE [FILE]...
Create or update the zip ARCHIVE with FILEs (a subset of Info-ZIP zip).
If ARCHIVE has no extension, .zip is appended.

  -r, --recurse-paths   travel the directory structure recursively
  -j, --junk-paths      store just the file name, not the directory path
  -D, --no-dir-entries  do not add entries for directories
  -0                    store only (no compression)
  -1 .. -9              compress faster (-1) to better (-9); default -6
  -d, --delete          delete the entries matching FILE patterns from ARCHIVE
  -u, --update          only add files that are new or newer than in ARCHIVE
  -T, --test            test the archive (after updating it, if FILEs given)
  -q, --quiet           quiet operation
      --sf, --show-files  list the entries of ARCHIVE
      --help            display this help and exit
      --version         output version information and exit

Entry names use forward slashes; drive letters, leading slashes and '..'
components are removed. Modification times are stored. Existing entries
named again are replaced in place ("updating:"). Patterns for -d use
path.Match syntax, and a directory name also deletes everything under it.
Wildcards in FILE are expanded. Reading FILE from standard input ('-'),
extraction (use unzip or tar -xf) and encryption are not supported.

Exit status: 0 success, 3 invalid archive, 12 nothing to do, 15 could not
create the archive, 16 bad option, 18 some FILE could not be read.
`

const (
	exitForm   = 3
	exitNone   = 12
	exitCreate = 15
	exitParms  = 16
	exitOpen   = 18
)

type options struct {
	recurse, junk, noDirs, del, update, test, quiet, show bool
	level                                                 int
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "zip: %s\nTry 'zip --help' for more information.\n", msg)
	os.Exit(exitParms)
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

func run(args []string) int {
	o := options{level: flate.DefaultCompression}
	var operands []string
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "--":
			operands = append(operands, args...)
			args = nil
		case arg == "-" || !strings.HasPrefix(arg, "-"):
			operands = append(operands, arg)
		case arg == "-sf":
			o.show = true
		case strings.HasPrefix(arg, "--"):
			switch arg {
			case "--recurse-paths":
				o.recurse = true
			case "--junk-paths":
				o.junk = true
			case "--no-dir-entries":
				o.noDirs = true
			case "--delete":
				o.del = true
			case "--update":
				o.update = true
			case "--test":
				o.test = true
			case "--quiet":
				o.quiet = true
			case "--sf", "--show-files":
				o.show = true
			case "--help":
				fmt.Print(usage)
				return 0
			case "--version":
				fmt.Println("zip (wintools) 0.1")
				return 0
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			for _, c := range arg[1:] {
				switch c {
				case 'r':
					o.recurse = true
				case 'j':
					o.junk = true
				case 'D':
					o.noDirs = true
				case 'd':
					o.del = true
				case 'u':
					o.update = true
				case 'T':
					o.test = true
				case 'q':
					o.quiet = true
				case '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
					o.level = int(c - '0')
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", c))
				}
			}
		}
	}
	if len(operands) == 0 {
		fatalUsage("missing archive operand")
	}
	if o.del && o.update {
		fatalUsage("-d and -u cannot be used together")
	}
	archive := operands[0]
	if filepath.Ext(archive) == "" {
		archive += ".zip"
	}
	files := operands[1:]

	if o.show {
		return showFiles(archive)
	}
	if len(files) == 0 {
		if o.test && !o.del {
			return testArchive(archive, archive, o.quiet)
		}
		fmt.Fprintf(os.Stderr, "\nzip error: Nothing to do! (%s)\n", archive)
		return exitNone
	}

	// Read the existing archive, if any.
	var existing []*zip.File
	var rc *zip.ReadCloser
	if _, err := os.Stat(archive); err == nil {
		rc, err = zip.OpenReader(archive)
		if err != nil {
			fmt.Fprintf(os.Stderr, "zip error: Zip file structure invalid (%s)\n", archive)
			return exitForm
		}
		defer func() {
			if rc != nil {
				rc.Close()
			}
		}()
		existing = rc.File
	} else if o.del {
		fmt.Fprintf(os.Stderr, "\tzip warning: %s not found or empty\n\nzip error: Nothing to do! (%s)\n", archive, archive)
		return exitNone
	}

	status := 0
	z := &zipper{o: &o}
	if o.del {
		deleted := 0
		for _, pat := range files {
			n := 0
			for _, f := range existing {
				if matchEntry(pat, f.Name) {
					n++
				}
			}
			if n == 0 {
				fmt.Fprintf(os.Stderr, "\tzip warning: name not matched: %s\n", pat)
			}
			deleted += n
		}
		if deleted == 0 {
			fmt.Fprintf(os.Stderr, "\nzip error: Nothing to do! (%s)\n", archive)
			return exitNone
		}
		z.deletes = files
	} else {
		archAbs := absPath(archive)
		for _, f := range fsutil.ExpandArgs(files) {
			if !z.collect(f, archAbs) {
				status = exitOpen
			}
		}
		if len(z.sources) == 0 {
			fmt.Fprintf(os.Stderr, "\nzip error: Nothing to do! (%s)\n", archive)
			return exitNone
		}
	}

	dir := filepath.Dir(archive)
	tmp, err := os.CreateTemp(dir, "zi*.tmp")
	if err != nil {
		fmt.Fprintf(os.Stderr, "zip error: Could not create output file (%s): %s\n", archive, reason(err))
		return exitCreate
	}
	tmpName := tmp.Name()
	entries, err := z.write(tmp, existing)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmpName)
		fmt.Fprintf(os.Stderr, "zip error: %s\n", err)
		return exitCreate
	}
	if o.test {
		if code := testArchive(tmpName, archive, o.quiet); code != 0 {
			os.Remove(tmpName)
			return code
		}
	}
	if rc != nil {
		rc.Close()
		rc = nil
	}
	if entries == 0 {
		os.Remove(tmpName)
		os.Remove(archive)
		fmt.Fprintf(os.Stderr, "\tzip warning: zip file empty\n")
		return status
	}
	if err := os.Rename(tmpName, archive); err != nil {
		os.Remove(tmpName)
		fmt.Fprintf(os.Stderr, "zip error: Could not create output file (%s): %s\n", archive, reason(err))
		return exitCreate
	}
	return status
}

// matchEntry reports whether a -d pattern selects entry name.
func matchEntry(pat, name string) bool {
	pat = filepath.ToSlash(pat)
	trimmed := strings.TrimSuffix(name, "/")
	if ok, _ := path.Match(pat, name); ok {
		return true
	}
	if ok, _ := path.Match(pat, trimmed); ok {
		return true
	}
	p := strings.TrimSuffix(pat, "/")
	return strings.HasPrefix(name, p+"/")
}

// entryName turns a file path into a zip entry name.
func entryName(p string, isDir, junk bool) string {
	p = filepath.Clean(p)
	p = strings.TrimPrefix(p, filepath.VolumeName(p))
	p = filepath.ToSlash(p)
	p = strings.TrimLeft(p, "/")
	for p == ".." || strings.HasPrefix(p, "../") {
		p = strings.TrimPrefix(strings.TrimPrefix(p, ".."), "/")
	}
	if p == "." {
		p = ""
	}
	if junk {
		p = path.Base(p)
		if p == "." || p == "/" {
			p = ""
		}
	}
	if p != "" && isDir {
		p += "/"
	}
	return p
}

type source struct {
	path string
	name string
	fi   fs.FileInfo
}

type zipper struct {
	o       *options
	sources []source
	byName  map[string]int
	deletes []string
}

func (z *zipper) add(p string, fi fs.FileInfo) {
	name := entryName(p, fi.IsDir(), z.o.junk)
	if name == "" || (fi.IsDir() && (z.o.noDirs || z.o.junk)) {
		return
	}
	if z.byName == nil {
		z.byName = map[string]int{}
	}
	if i, ok := z.byName[name]; ok {
		z.sources[i] = source{p, name, fi}
		return
	}
	z.byName[name] = len(z.sources)
	z.sources = append(z.sources, source{p, name, fi})
}

// collect gathers one operand (recursively with -r). It reports false if
// something could not be read.
func (z *zipper) collect(p, archAbs string) bool {
	fi, err := os.Stat(p)
	if err != nil {
		fmt.Fprintf(os.Stderr, "\tzip warning: name not matched: %s\n", p)
		return false
	}
	if strings.EqualFold(absPath(p), archAbs) {
		return true
	}
	z.add(p, fi)
	if !fi.IsDir() || !z.o.recurse {
		return true
	}
	ok := true
	filepath.WalkDir(p, func(q string, d fs.DirEntry, err error) error {
		if err != nil {
			fmt.Fprintf(os.Stderr, "\tzip warning: could not open for reading: %s\n", q)
			ok = false
			return nil
		}
		if q == p {
			return nil
		}
		qa := absPath(q)
		if strings.EqualFold(qa, archAbs) {
			return nil
		}
		if strings.HasPrefix(d.Name(), "zi") && strings.HasSuffix(d.Name(), ".tmp") && strings.EqualFold(filepath.Dir(qa), filepath.Dir(archAbs)) {
			return nil // our own temporary file
		}
		info, err := os.Stat(q)
		if err != nil {
			fmt.Fprintf(os.Stderr, "\tzip warning: could not open for reading: %s\n", q)
			ok = false
			return nil
		}
		z.add(q, info)
		return nil
	})
	return ok
}

func absPath(p string) string {
	a, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	return a
}

type countingWriter struct {
	w io.Writer
	n *int64
}

func (c countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	*c.n += int64(n)
	return n, err
}

// pending is an entry whose compressed size is known only once the next
// entry starts (the zip writer closes the compressor then).
type pending struct {
	verb   string
	name   string
	usize  int64
	method uint16
	csize  *int64
}

func (z *zipper) report(p *pending) {
	if p == nil || z.o.quiet {
		return
	}
	if p.method == zip.Store || p.usize == 0 {
		fmt.Printf("%s %s (stored 0%%)\n", p.verb, p.name)
		return
	}
	pct := 100 - (*p.csize*100+p.usize/2)/p.usize
	if pct < 0 {
		pct = 0
	}
	fmt.Printf("%s %s (deflated %d%%)\n", p.verb, p.name, pct)
}

// write produces the new archive: existing entries in order (replaced or
// deleted as requested), then new entries. It returns the entry count.
func (z *zipper) write(out io.Writer, existing []*zip.File) (int, error) {
	zw := zip.NewWriter(out)
	var cur *int64
	level := z.o.level
	zw.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) {
		n := new(int64)
		cur = n
		return flate.NewWriter(countingWriter{w, n}, level)
	})
	var last *pending
	count := 0
	done := map[string]bool{}

	addSource := func(s source, verb string) error {
		p, err := z.writeSource(zw, s, verb, &cur)
		z.report(last)
		last = p
		if err != nil {
			return err
		}
		count++
		return nil
	}

	for _, f := range existing {
		if z.deletes != nil {
			del := false
			for _, pat := range z.deletes {
				if matchEntry(pat, f.Name) {
					del = true
				}
			}
			if del {
				z.report(last)
				last = nil
				if !z.o.quiet {
					fmt.Printf("deleting: %s\n", f.Name)
				}
				continue
			}
		}
		if i, ok := z.byName[f.Name]; ok {
			s := z.sources[i]
			done[f.Name] = true
			if !(z.o.update && !newer(s.fi, f)) {
				if err := addSource(s, "updating:"); err != nil {
					return 0, err
				}
				continue
			}
		}
		if err := zw.Copy(f); err != nil {
			return 0, fmt.Errorf("%s: %s", f.Name, err)
		}
		z.report(last)
		last = nil
		count++
	}
	for _, s := range z.sources {
		if done[s.name] {
			continue
		}
		if err := addSource(s, "  adding:"); err != nil {
			return 0, err
		}
	}
	err := zw.Close()
	z.report(last)
	return count, err
}

// newer reports whether the file is newer than the archive entry, at the
// one-second resolution of the stored extended timestamp.
func newer(fi fs.FileInfo, f *zip.File) bool {
	if fi.IsDir() {
		return false
	}
	return fi.ModTime().Truncate(time.Second).After(f.Modified)
}

func (z *zipper) writeSource(zw *zip.Writer, s source, verb string, cur **int64) (*pending, error) {
	hdr, err := zip.FileInfoHeader(s.fi)
	if err != nil {
		return nil, err
	}
	hdr.Name = s.name
	hdr.Modified = s.fi.ModTime()
	if s.fi.IsDir() || s.fi.Size() == 0 || z.o.level == 0 {
		hdr.Method = zip.Store
	} else {
		hdr.Method = zip.Deflate
	}
	p := &pending{verb: verb, name: s.name, method: hdr.Method}
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		return nil, err
	}
	p.csize = *cur
	if s.fi.IsDir() {
		return p, nil
	}
	f, err := os.Open(s.path)
	if err != nil {
		return nil, fmt.Errorf("could not open %s: %s", s.path, reason(err))
	}
	defer f.Close()
	n, err := io.Copy(w, f)
	p.usize = n
	if err != nil {
		return nil, fmt.Errorf("error reading %s: %s", s.path, reason(err))
	}
	return p, nil
}

// testArchive verifies every entry's data and CRC. display is the name
// shown in messages.
func testArchive(file, display string, quiet bool) int {
	rc, err := zip.OpenReader(file)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(os.Stderr, "\nzip error: Nothing to do! (%s)\n", display)
			return exitNone
		}
		fmt.Printf("test of %s FAILED\n", display)
		fmt.Fprintf(os.Stderr, "\nzip error: Zip file invalid (%s): %s\n", display, err)
		return exitForm
	}
	defer rc.Close()
	for _, f := range rc.File {
		if err := checkEntry(f); err != nil {
			fmt.Printf("test of %s FAILED\n", display)
			fmt.Fprintf(os.Stderr, "\nzip error: Zip file invalid (%s): %s: %s\n", display, f.Name, err)
			return exitForm
		}
	}
	if !quiet {
		fmt.Printf("test of %s OK\n", display)
	}
	return 0
}

func checkEntry(f *zip.File) error {
	r, err := f.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	_, err = io.Copy(io.Discard, r)
	return err
}

func showFiles(archive string) int {
	rc, err := zip.OpenReader(archive)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(os.Stderr, "\nzip error: Nothing to do! (%s)\n", archive)
			return exitNone
		}
		fmt.Fprintf(os.Stderr, "zip error: Zip file structure invalid (%s)\n", archive)
		return exitForm
	}
	defer rc.Close()
	fmt.Println("Archive contains:")
	var total uint64
	for _, f := range rc.File {
		fmt.Printf("  %s\n", f.Name)
		total += f.UncompressedSize64
	}
	fmt.Printf("Total %d entries (%d bytes)\n", len(rc.File), total)
	return 0
}
