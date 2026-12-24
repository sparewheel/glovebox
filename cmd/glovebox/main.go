/*
Command glovebox runs the server and a command-line client.
*/
package main

import (
	"fmt"
	"os"
	"strings"
)

const defaultAddr = "127.0.0.1:7461"

/*
version is set at build time: go build -ldflags "-X main.version=v0.1.0".
*/
var version = "dev"

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage())
		os.Exit(2)
	}

	var err error

	switch args := os.Args[2:]; os.Args[1] {
	case "server":
		err = runServer(args)
	case "cli":
		err = runCLI(args)
	case "version":
		fmt.Println("glovebox", version)
	case "help", "-h", "-help", "--help":
		fmt.Print(usage())
	default:
		fmt.Fprint(os.Stderr, usage())
		os.Exit(2)
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, "glovebox:", err)
		os.Exit(1)
	}
}

/*
@usage is the help text. The list of CLI commands comes from the commands table, so it cannot go stale.
*/
func usage() string {
	var b strings.Builder

	b.WriteString(`Usage:
  glovebox server [-addr host:port]
  glovebox cli [-addr host:port] [command [args]]
  glovebox version

CLI commands:
`)
	b.WriteString(commandHelp())
	b.WriteString(`
Durations look like 10s, 1h30m or 250ms. Without a command, cli starts an
interactive session; quote values with spaces there as in a shell:
set greeting "hello world".
`)

	return b.String()
}
