// split - split a file into pieces (GNU coreutils style).
package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"strconv"
	"strings"
)

const usage = `Usage: split [OPTION]... [FILE [PREFIX]]
Output pieces of FILE to PREFIXaa, PREFIXab, ...;
default size is 1000 lines, and default PREFIX is 'x'.

With no FILE, or when FILE is -, read standard input.

Mandatory arguments to long options are mandatory for short options too.
  -a, --suffix-length=N   generate suffixes of length N (default 2)
      --additional-suffix=SUFFIX  append an additional SUFFIX to file names
  -b, --bytes=SIZE        put SIZE bytes per output file
  -d                      use numeric suffixes starting at 0, not alphabetic
      --numeric-suffixes[=FROM]  same as -d, but allow setting the start value
  -x                      use hex suffixes starting at 0, not alphabetic
      --hex-suffixes[=FROM]  same as -x, but allow setting the start value
  -e, --elide-empty-files  do not generate empty output files with '-n'
  -l, --lines=NUMBER      put NUMBER lines/records per output file
  -n, --number=CHUNKS     generate CHUNKS output files; see explanation below
      --verbose           print a diagnostic just before each
                            output file is opened
      --help              display this help and exit
      --version           output version information and exit

The SIZE argument is an integer and optional unit (example: 10K is 10*1024).
Units are K,M,G,T,P,E (powers of 1024) or KB,MB,... (powers of 1000).
Binary prefixes can be used, too: KiB=K, MiB=M, and so on.

CHUNKS may be:
  N       split into N files based on size of input
  K/N     output Kth of N to stdout
  l/N     split into N files without splitting lines/records
  l/K/N   output Kth of N to stdout without splitting lines/records
  r/N     like 'l' but use round robin distribution
  r/K/N   likewise but only output Kth of N to stdout

When -a is not given and -n is not used, the suffix length grows as needed
(xyz is followed by xzaaa), as in GNU split.
`

type mode int

const (
	byLines mode = iota
	byBytes
	byChunks
)

type options struct {
	mode       mode
	lines      int64
	bytes      int64
	chunkKind  byte // 0 (bytes), 'l', 'r'
	chunkK     int64
	chunkN     int64
	suffixLen  int
	lenFixed   bool
	alphabet   string
	start      int64
	addSuffix  string
	elide      bool
	verbose    bool
	prefix     string
	modeChosen bool
}

func main() {
	o := options{mode: byLines, lines: 1000, suffixLen: 2, alphabet: alphaLower, prefix: "x"}
	var operands []string

	setMode := func(m mode) {
		if o.modeChosen && o.mode != m {
			fatalUsage("cannot split in more than one way")
		}
		o.mode, o.modeChosen = m, true
	}
	apply := func(opt, val string) {
		switch opt {
		case "a":
			n, err := strconv.Atoi(val)
			if err != nil || n <= 0 || n > 1000 {
				fmt.Fprintf(os.Stderr, "split: %s: invalid suffix length\n", val)
				os.Exit(1)
			}
			o.suffixLen, o.lenFixed = n, true
		case "b":
			setMode(byBytes)
			n, err := parseSize(val)
			if err != nil || n <= 0 {
				fmt.Fprintf(os.Stderr, "split: invalid number of bytes: '%s'\n", val)
				os.Exit(1)
			}
			o.bytes = n
		case "l":
			setMode(byLines)
			n, err := parseSize(val)
			if err != nil || n <= 0 {
				fmt.Fprintf(os.Stderr, "split: invalid number of lines: '%s'\n", val)
				os.Exit(1)
			}
			o.lines = n
		case "n":
			setMode(byChunks)
			kind, k, n, err := parseChunks(val)
			if err != nil {
				fmt.Fprintf(os.Stderr, "split: invalid number of chunks: '%s'\n", val)
				os.Exit(1)
			}
			o.chunkKind, o.chunkK, o.chunkN = kind, k, n
		case "d", "x":
			o.alphabet = digits10
			if opt == "x" {
				o.alphabet = digits16
			}
			if val != "" {
				base := 10
				if opt == "x" {
					base = 16
				}
				n, err := strconv.ParseInt(val, base, 64)
				if err != nil || n < 0 {
					fmt.Fprintf(os.Stderr, "split: %s: invalid start value for numerical suffix\n", val)
					os.Exit(1)
				}
				o.start = n
			}
		}
	}

	args := os.Args[1:]
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "--":
			operands = append(operands, args...)
			args = nil
		case arg == "-" || !strings.HasPrefix(arg, "-"):
			operands = append(operands, arg)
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
			case "--suffix-length":
				apply("a", needVal())
			case "--bytes":
				apply("b", needVal())
			case "--lines":
				apply("l", needVal())
			case "--number":
				apply("n", needVal())
			case "--numeric-suffixes":
				apply("d", val)
			case "--hex-suffixes":
				apply("x", val)
			case "--additional-suffix":
				o.addSuffix = needVal()
				if strings.ContainsAny(o.addSuffix, `/\`) {
					fmt.Fprintf(os.Stderr, "split: invalid suffix '%s', contains directory separator\n", o.addSuffix)
					os.Exit(1)
				}
			case "--elide-empty-files":
				o.elide = true
			case "--verbose":
				o.verbose = true
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("split (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			short := arg[1:]
			for i := 0; i < len(short); i++ {
				switch c := short[i]; c {
				case 'd', 'x':
					apply(string(c), "")
				case 'e':
					o.elide = true
				case 'a', 'b', 'l', 'n':
					v := short[i+1:]
					if v == "" {
						if len(args) == 0 {
							fatalUsage(fmt.Sprintf("option requires an argument -- '%c'", c))
						}
						v, args = args[0], args[1:]
					}
					apply(string(c), v)
					i = len(short)
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", c))
				}
			}
		}
	}

	if len(operands) > 2 {
		fatalUsage(fmt.Sprintf("extra operand '%s'", operands[2]))
	}
	input := "-"
	if len(operands) > 0 {
		input = operands[0]
	}
	if len(operands) > 1 {
		o.prefix = operands[1]
	}

	if o.mode == byChunks {
		// The suffix must be able to name every chunk.
		need := 1
		for v := int64(len(o.alphabet)); v < o.chunkN+o.start; v *= int64(len(o.alphabet)) {
			need++
		}
		if need > o.suffixLen {
			if o.lenFixed {
				fmt.Fprintln(os.Stderr, "split: output file suffixes exhausted")
				os.Exit(1)
			}
			o.suffixLen = need
		}
		o.lenFixed = true
	}

	var in io.Reader = os.Stdin
	var size int64 = -1
	if input != "-" {
		f, err := os.Open(input)
		if err != nil {
			fmt.Fprintf(os.Stderr, "split: cannot open '%s' for reading: %s\n", input, reason(err))
			os.Exit(1)
		}
		defer f.Close()
		if fi, err := f.Stat(); err == nil {
			if fi.IsDir() {
				fmt.Fprintf(os.Stderr, "split: read error: Is a directory\n")
				os.Exit(1)
			}
			size = fi.Size()
		}
		in = f
	}

	s := &splitter{o: &o, names: newSuffixer(o.alphabet, o.suffixLen, o.lenFixed, o.start)}
	var err error
	switch o.mode {
	case byLines:
		err = s.splitLines(in)
	case byBytes:
		err = s.splitBytes(in)
	case byChunks:
		if size < 0 || o.chunkKind == 'r' {
			var data []byte
			if data, err = io.ReadAll(in); err == nil {
				in, size = bytes.NewReader(data), int64(len(data))
			}
		}
		if err == nil {
			err = s.splitChunks(in, size)
		}
	}
	if cerr := s.closeCur(); err == nil {
		err = cerr
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "split: %s\n", err)
		os.Exit(1)
	}
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "split: %s\nTry 'split --help' for more information.\n", msg)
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

// parseSize parses NUM[UNIT] with K/KiB (1024), KB (1000) and b (512) units.
func parseSize(s string) (int64, error) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 {
		return 0, errors.New("invalid number")
	}
	v, err := strconv.ParseInt(s[:i], 10, 64)
	if err != nil {
		return 0, err
	}
	u := s[i:]
	mult := int64(1)
	if u == "b" {
		mult = 512
	} else if u != "" {
		exp := strings.IndexByte("KMGTPE", u[0])
		if exp < 0 {
			exp = strings.IndexByte("kmgt", u[0])
		}
		if exp < 0 {
			return 0, errors.New("invalid suffix")
		}
		base := int64(1024)
		switch u[1:] {
		case "", "iB":
		case "B":
			base = 1000
		default:
			return 0, errors.New("invalid suffix")
		}
		for j := 0; j <= exp; j++ {
			mult *= base
		}
	}
	if v > math.MaxInt64/mult {
		return 0, errors.New("value too large")
	}
	return v * mult, nil
}

// parseChunks parses N, K/N, l/N, l/K/N, r/N, r/K/N. K is 0 when absent.
func parseChunks(s string) (kind byte, k, n int64, err error) {
	if strings.HasPrefix(s, "l/") || strings.HasPrefix(s, "r/") {
		kind = s[0]
		s = s[2:]
	}
	parts := strings.Split(s, "/")
	if len(parts) > 2 {
		return 0, 0, 0, errors.New("invalid chunks")
	}
	n, err = strconv.ParseInt(parts[len(parts)-1], 10, 64)
	if err != nil || n <= 0 {
		return 0, 0, 0, errors.New("invalid chunks")
	}
	if len(parts) == 2 {
		k, err = strconv.ParseInt(parts[0], 10, 64)
		if err != nil || k <= 0 || k > n {
			return 0, 0, 0, errors.New("invalid chunk number")
		}
	}
	return kind, k, n, nil
}

const (
	alphaLower = "abcdefghijklmnopqrstuvwxyz"
	digits10   = "0123456789"
	digits16   = "0123456789abcdef"
)

// suffixer generates output file suffixes. When the length is not fixed it
// widens like GNU: after "yz" comes "zaaa", after "zyzz" comes "zzaaaa".
type suffixer struct {
	alphabet string
	idx      []int
	fixed    bool
	ext      string // widened prefix of last-letter characters
	started  bool
}

func newSuffixer(alphabet string, length int, fixed bool, start int64) *suffixer {
	s := &suffixer{alphabet: alphabet, idx: make([]int, length), fixed: fixed}
	base := int64(len(alphabet))
	for i := length - 1; i >= 0 && start > 0; i-- {
		s.idx[i] = int(start % base)
		start /= base
	}
	return s
}

// next returns the next suffix, or false when they are exhausted.
func (s *suffixer) next() (string, bool) {
	if s.started {
		i := len(s.idx) - 1
		for ; i >= 0; i-- {
			s.idx[i]++
			if s.idx[i] < len(s.alphabet) {
				break
			}
			s.idx[i] = 0
		}
		if i < 0 {
			return "", false
		}
		if !s.fixed && s.idx[0] == len(s.alphabet)-1 {
			s.ext += s.alphabet[len(s.alphabet)-1:]
			s.idx = make([]int, len(s.idx)+1)
		}
	}
	s.started = true
	b := []byte(s.ext)
	for _, i := range s.idx {
		b = append(b, s.alphabet[i])
	}
	return string(b), true
}

type splitter struct {
	o     *options
	names *suffixer
	cur   *os.File
	w     *bufio.Writer
}

// open starts the next output file.
func (s *splitter) open() error {
	if err := s.closeCur(); err != nil {
		return err
	}
	suf, ok := s.names.next()
	if !ok {
		return errors.New("output file suffixes exhausted")
	}
	name := s.o.prefix + suf + s.o.addSuffix
	if s.o.verbose {
		fmt.Printf("creating file '%s'\n", name)
	}
	f, err := os.Create(name)
	if err != nil {
		return fmt.Errorf("%s: %s", name, reason(err))
	}
	s.cur, s.w = f, bufio.NewWriterSize(f, 64*1024)
	return nil
}

func (s *splitter) closeCur() error {
	if s.cur == nil {
		return nil
	}
	err := s.w.Flush()
	if cerr := s.cur.Close(); err == nil {
		err = cerr
	}
	name := s.cur.Name()
	s.cur, s.w = nil, nil
	if err != nil {
		return fmt.Errorf("%s: %s", name, reason(err))
	}
	return nil
}

func (s *splitter) write(p []byte) error {
	if _, err := s.w.Write(p); err != nil {
		return fmt.Errorf("%s: %s", s.cur.Name(), reason(err))
	}
	return nil
}

func (s *splitter) splitLines(r io.Reader) error {
	br := bufio.NewReaderSize(r, 64*1024)
	var n int64
	for {
		chunk, err := br.ReadSlice('\n')
		if len(chunk) > 0 {
			if s.cur == nil || n == s.o.lines {
				if oerr := s.open(); oerr != nil {
					return oerr
				}
				n = 0
			}
			if werr := s.write(chunk); werr != nil {
				return werr
			}
			if err == nil {
				n++
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil && !errors.Is(err, bufio.ErrBufferFull) {
			return fmt.Errorf("read error: %s", reason(err))
		}
	}
}

func (s *splitter) splitBytes(r io.Reader) error {
	buf := make([]byte, 64*1024)
	var n int64
	for {
		m, err := r.Read(buf)
		p := buf[:m]
		for len(p) > 0 {
			if s.cur == nil || n == s.o.bytes {
				if oerr := s.open(); oerr != nil {
					return oerr
				}
				n = 0
			}
			take := int64(len(p))
			if take > s.o.bytes-n {
				take = s.o.bytes - n
			}
			if werr := s.write(p[:take]); werr != nil {
				return werr
			}
			p = p[take:]
			n += take
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read error: %s", reason(err))
		}
	}
}

// chunkBounds returns the byte range [start, end) of chunk i (0-based) of n
// for an input of size bytes; the last chunk takes the remainder.
func chunkBounds(size, n, i int64) (int64, int64) {
	per := size / n
	start := i * per
	end := start + per
	if i == n-1 {
		end = size
	}
	return start, end
}

func (s *splitter) splitChunks(r io.Reader, size int64) error {
	o := s.o
	if ra, ok := r.(io.ReaderAt); ok && o.chunkKind == 0 {
		// Byte chunks are read directly at their offsets.
		for i := int64(0); i < o.chunkN; i++ {
			if o.chunkK != 0 && i != o.chunkK-1 {
				continue
			}
			start, end := chunkBounds(size, o.chunkN, i)
			sec := io.NewSectionReader(ra, start, end-start)
			if err := s.emitChunk(sec, end-start); err != nil {
				return err
			}
		}
		return nil
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return fmt.Errorf("read error: %s", reason(err))
	}
	chunks := make([][][]byte, o.chunkN) // per chunk, list of pieces
	switch o.chunkKind {
	case 0:
		for i := int64(0); i < o.chunkN; i++ {
			start, end := chunkBounds(int64(len(data)), o.chunkN, i)
			chunks[i] = [][]byte{data[start:end]}
		}
	case 'l':
		// GNU: a chunk ends at the first line end at or after its nominal
		// end boundary.
		pos := int64(0)
		for i := int64(0); i < o.chunkN; i++ {
			_, end := chunkBounds(int64(len(data)), o.chunkN, i)
			if i == o.chunkN-1 {
				end = int64(len(data))
			} else if end > pos {
				if j := bytes.IndexByte(data[end-1:], '\n'); j >= 0 {
					end = end + int64(j)
				} else {
					end = int64(len(data))
				}
			} else {
				end = pos
			}
			chunks[i] = [][]byte{data[pos:end]}
			pos = end
		}
	case 'r':
		i := int64(0)
		for len(data) > 0 {
			j := bytes.IndexByte(data, '\n')
			line := data
			if j >= 0 {
				line = data[:j+1]
			}
			chunks[i%o.chunkN] = append(chunks[i%o.chunkN], line)
			data = data[len(line):]
			i++
		}
	}
	for i, pieces := range chunks {
		if o.chunkK != 0 && int64(i) != o.chunkK-1 {
			continue
		}
		joined := bytes.Join(pieces, nil)
		if err := s.emitChunk(bytes.NewReader(joined), int64(len(joined))); err != nil {
			return err
		}
	}
	return nil
}

// emitChunk writes one chunk to stdout (K/N forms) or to the next file.
func (s *splitter) emitChunk(r io.Reader, n int64) error {
	if s.o.chunkK != 0 {
		_, err := io.Copy(os.Stdout, r)
		return err
	}
	if n == 0 && s.o.elide {
		return nil
	}
	if err := s.open(); err != nil {
		return err
	}
	if _, err := io.Copy(s.w, r); err != nil {
		return fmt.Errorf("%s: %s", s.cur.Name(), reason(err))
	}
	return nil
}
