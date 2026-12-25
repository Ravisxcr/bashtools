// false - do nothing, unsuccessfully (GNU coreutils style).
package main

import (
	"fmt"
	"os"
)

const usage = `Usage: false [ignored command line arguments]
  or:  false OPTION
Exit with a status code indicating failure.

      --help     display this help and exit
      --version  output version information and exit

Like GNU false, --help and --version are recognized only as the sole
argument (and still exit with status 1); any other arguments are ignored.
`

func main() {
	if len(os.Args) == 2 {
		switch os.Args[1] {
		case "--help":
			fmt.Print(usage)
		case "--version":
			fmt.Println("false (wintools) 0.1")
		}
	}
	os.Exit(1)
}
