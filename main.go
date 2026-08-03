package main

import (
	"fmt"
	"os"

	"netsieve/cmd"
)

func main() {
	if err := cmd.Run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "netsieve: %v\n", err)
		os.Exit(1)
	}
}
