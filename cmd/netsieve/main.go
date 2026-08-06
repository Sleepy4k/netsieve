// Command netsieve runs the NetSieve terminal DNS proxy.
package main

import (
	"fmt"
	"os"

	"netsieve/internal/app"
	"netsieve/internal/tray"
)

func main() {
	// Capture the terminal window handle before the TUI takes focus.
	// This must be the very first thing that runs.
	tray.Init()

	if err := app.Run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "netsieve: %v\n", err)
		os.Exit(1)
	}
}
