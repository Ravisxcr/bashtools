// base64 - base64 encode/decode data and print to standard output (GNU
// coreutils style).
package main

import (
	"bufio"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strconv"
	"strings"
)

const usage = `Usage: base64 [OPTION]... [FILE]
Base64 encode or decode FILE, or standard input, to standard output.

With no FILE, or when FILE is -, read standard input.

  -d, --decode          decode data
  -i, --ignore-garbage  when decoding, ignore non-alphabet characters
  -w, --wrap=COLS       wrap encoded lines after COLS character (default 76).
                        Use 0 to disable line wrapping
      --help            display this help and exit
      --version         output version information and exit

The data are encoded as described for the base64 alphabet in RFC 4648.
When decoding, the input may contain newlines (LF or CRLF) in addition to
the bytes of the formal base64 alphabet. Use --ignore-garbage to attempt
to recover from any other non-alphabet bytes in the encoded stream.
`

var errInvalid = errors.New("invalid input")

func main() {
	decode, ignore := false, false
	wrap := 76
	var files []string

	setWrap := func(v string) {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			fmt.Fprintf(os.Stderr, "base64: invalid wrap size: '%s'\n", v)
			os.Exit(1)
		}
		if n > 1<<30 {
			n = 1 << 30
		}
		wrap = int(n)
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
			case "--decode":
				decode = true
			case "--ignore-garbage":
				ignore = true
			case "--wrap":
				if !hasVal {
					if len(args) == 0 {
						fatalUsage("option '--wrap' requires an argument")
					}
					val, args = args[0], args[1:]
				}
				setWrap(val)
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("base64 (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			short := arg[1:]
			for i := 0; i < len(short); i++ {
				switch c := short[i]; c {
				case 'd':
					decode = true
				case 'i':
					ignore = true
				case 'w':
					v := short[i+1:]
					if v == "" {
						if len(args) == 0 {
							fatalUsage("option requires an argument -- 'w'")
						}
						v, args = args[0], args[1:]
					}
					setWrap(v)
					i = len(short)
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", c))
				}
			}
		}
	}
	if len(files) > 1 {
		fatalUsage(fmt.Sprintf("extra operand '%s'", files[1]))
	}

	in := io.Reader(os.Stdin)
	if len(files) == 1 && files[0] != "-" {
		f, err := os.Open(files[0])
		if err != nil {
			fmt.Fprintf(os.Stderr, "base64: %s: %s\n", files[0], reason(err))
			os.Exit(1)
		}
		defer f.Close()
		in = f
	}

	out := bufio.NewWriterSize(os.Stdout, 64*1024)
	var err error
	if decode {
		err = decodeStream(in, out, ignore)
	} else {
		err = encodeStream(in, out, wrap)
	}
	if ferr := out.Flush(); ferr != nil && err == nil {
		err = fmt.Errorf("write error: %s", reason(ferr))
	}
	if err != nil {
		if errors.Is(err, errInvalid) {
			fmt.Fprintln(os.Stderr, "base64: invalid input")
		} else {
			fmt.Fprintf(os.Stderr, "base64: %s\n", reason(err))
		}
		os.Exit(1)
	}
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "base64: %s\nTry 'base64 --help' for more information.\n", msg)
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

// encodeStream base64-encodes r to w, wrapping lines at wrap columns (0 means
// no wrapping and no trailing newline).
func encodeStream(r io.Reader, w io.Writer, wrap int) error {
	buf := make([]byte, 3*1024*16)
	enc := make([]byte, base64.StdEncoding.EncodedLen(len(buf)))
	col := 0
	wrote := false
	pending := 0 // bytes carried over (always < 3)
	for {
		n, err := io.ReadFull(r, buf[pending:])
		n += pending
		pending = 0
		final := err == io.EOF || err == io.ErrUnexpectedEOF
		if err != nil && !final {
			return err
		}
		chunk := buf[:n]
		if !final {
			keep := n % 3
			chunk = buf[:n-keep]
			copy(buf, buf[n-keep:n])
			pending = keep
		}
		if len(chunk) > 0 {
			wrote = true
			m := base64.StdEncoding.EncodedLen(len(chunk))
			base64.StdEncoding.Encode(enc, chunk)
			if err := writeWrapped(w, enc[:m], wrap, &col); err != nil {
				return err
			}
		}
		if final {
			break
		}
	}
	if wrote && wrap > 0 && col > 0 {
		_, err := w.Write([]byte{'\n'})
		return err
	}
	return nil
}

func writeWrapped(w io.Writer, data []byte, wrap int, col *int) error {
	if wrap == 0 {
		_, err := w.Write(data)
		return err
	}
	for len(data) > 0 {
		n := wrap - *col
		if n > len(data) {
			n = len(data)
		}
		if _, err := w.Write(data[:n]); err != nil {
			return err
		}
		data = data[n:]
		*col += n
		if *col == wrap {
			if _, err := w.Write([]byte{'\n'}); err != nil {
				return err
			}
			*col = 0
		}
	}
	return nil
}

func isAlphabet(c byte) bool {
	return 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '+' || c == '/' || c == '='
}

// decodeStream decodes base64 from r to w. Newlines are always skipped; with
// ignore, every byte outside the alphabet is skipped. Data decoded before an
// error is still written, as GNU does.
func decodeStream(r io.Reader, w io.Writer, ignore bool) error {
	br := bufio.NewReaderSize(r, 64*1024)
	var quad [4]byte
	q := 0
	out := make([]byte, 0, 48*1024)
	flush := func() error {
		_, err := w.Write(out)
		out = out[:0]
		return err
	}
	for {
		c, err := br.ReadByte()
		if err == io.EOF {
			break
		}
		if err != nil {
			flush()
			return err
		}
		if c == '\n' || c == '\r' {
			continue
		}
		if !isAlphabet(c) {
			if ignore {
				continue
			}
			flush()
			return errInvalid
		}
		quad[q] = c
		q++
		if q == 4 {
			q = 0
			var dec [3]byte
			n, derr := base64.StdEncoding.Decode(dec[:], quad[:])
			out = append(out, dec[:n]...)
			if derr != nil {
				flush()
				return errInvalid
			}
			if len(out) >= 32*1024 {
				if err := flush(); err != nil {
					return err
				}
			}
		}
	}
	if q > 0 {
		// Trailing partial group: decode what we can, then report it.
		var dec [3]byte
		rest := strings.TrimRight(string(quad[:q]), "=")
		n, _ := base64.RawStdEncoding.Decode(dec[:], []byte(rest))
		out = append(out, dec[:n]...)
		flush()
		return errInvalid
	}
	return flush()
}
