package main

import (
	"errors"
	"flag"
	"fmt"
	"os"

	"netsieve/pkg/config"
	"netsieve/pkg/tui"

	tea "github.com/charmbracelet/bubbletea"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "Error running Netsieve: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	dohURL := flag.String(
		"doh",
		config.DefaultDoHURL,
		"RFC 8484 DNS-over-HTTPS endpoint",
	)
	flag.Parse()

	initialModel := tui.NewModel(*dohURL)
	cleaned := false
	defer func() {
		if !cleaned {
			_ = initialModel.Cleanup()
		}
	}()

	program := tea.NewProgram(initialModel, tea.WithAltScreen())
	finalModel, runErr := program.Run()

	cleanupModel := &initialModel
	switch model := finalModel.(type) {
	case tui.Model:
		cleanupModel = &model
	case *tui.Model:
		cleanupModel = model
	}
	cleanupErr := cleanupModel.Cleanup()
	cleaned = true

	return errors.Join(runErr, cleanupErr)
}
