// true - do nothing, successfully (GNU coreutils style).
package main

import (
	"fmt"
	"os"
)

const usage = `Usage: true [ignored command line arguments]
  or:  true OPTION
Exit with a status code indicating success.

      --help     display this help and exit
      --version  output version information and exit

Like GNU true, --help and --version are recognized only as the sole
argument; any other arguments are ignored.
`

func main() {
	if len(os.Args) == 2 {
		switch os.Args[1] {
		case "--help":
			fmt.Print(usage)
		case "--version":
			fmt.Println("true (wintools) 0.1")
		}
	}
	os.Exit(0)
}
