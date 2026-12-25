// md5sum - compute and check MD5 message digests (GNU coreutils style).
package main

import (
	"crypto/md5"
	"os"

	"wintools/internal/checksum"
)

var algo = checksum.Algo{Cmd: "md5sum", Tag: "MD5", Bits: 128, New: md5.New}

func main() {
	os.Exit(checksum.Main(algo, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
