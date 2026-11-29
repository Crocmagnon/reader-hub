package main

import (
	"fmt"
	"os"
)

const usage = `usage: reader-hub <command>

commands:
  serve        run the sync server
  device-add   register a device and print its token
`

func main() {
	// Both subcommands are stubs until the server and the device store exist.
	if len(os.Args) > 1 && (os.Args[1] == "serve" || os.Args[1] == "device-add") {
		fmt.Fprintf(os.Stderr, "reader-hub %s: not implemented\n\n", os.Args[1])
	}
	fmt.Fprint(os.Stderr, usage)
	os.Exit(1)
}
