// Command netsieve runs the NetSieve terminal DNS proxy.
package main

import (
	"fmt"
	"os"

	"netsieve/internal/app"
)

func main() {
	if err := app.Run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "netsieve: %v\n", err)
		os.Exit(1)
	}
}
