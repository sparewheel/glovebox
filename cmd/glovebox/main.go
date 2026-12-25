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
		if !printBanner(os.Stdout, versionRows()...) {
			fmt.Println("glovebox", version)
		}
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
  glovebox server [-addr host:port] [-dir path] [-fsync always|everysec|no]
                  [-push-buffer MiB] [-password-file path]
                  [-tls-cert path -tls-key path] [-allow-plaintext]
                  [-max-memory MiB] [-eviction none|lru]
                  [-metrics-addr host:port] [-metrics-public]
  glovebox cli [-addr host:port] [-password-file path] [-tls] [-tls-ca path]
               [command [args]]
  glovebox version

The password comes from -password-file or $GLOVEBOX_PASSWORD. To listen on
other than loopback addresses the server needs a password and TLS;
-allow-plaintext lifts the need for TLS, for private networks only.

Without -dir the server keeps the data in memory only. With it, every change
goes to a journal in that directory before the answer; -fsync says when the
journal is synced to the disk (default everysec).

A subscriber that falls behind by more than -push-buffer MiB of messages is
disconnected, so that it cannot hold up the publishers (default 8).

CLI commands:
`)
	b.WriteString(commandHelp())
	b.WriteString(`
Durations look like 10s, 1h30m or 250ms. Without a command, cli starts an
interactive session; quote values with spaces there as in a shell:
set greeting "hello world". subscribe prints a CHANNEL<TAB>MESSAGE line per
message until Ctrl+C. exec runs commands separated by a ";" word as one
atomic batch: exec set a 1 ; incr n. In a shell, quote the ";".
`)

	return b.String()
}
