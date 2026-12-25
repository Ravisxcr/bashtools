// sha256sum - compute and check SHA256 message digests (GNU coreutils style).
package main

import (
	"crypto/sha256"
	"os"

	"wintools/internal/checksum"
)

var algo = checksum.Algo{Cmd: "sha256sum", Tag: "SHA256", Bits: 256, New: sha256.New}

func main() {
	os.Exit(checksum.Main(algo, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
