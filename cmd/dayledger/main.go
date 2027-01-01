// Command dayledger is a local-first journal with timestamps, tags and todos.
package main

import (
	"os"
	"os/signal"
	"syscall"

	"github.com/Hout/dayledger/internal/cli"
)

func main() {
	// Listening makes a write to a closed pipe fail instead of ending the program,
	// so that it can clean up and exit 1. Ignoring would carry over to the editor.
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
	os.Exit(cli.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
