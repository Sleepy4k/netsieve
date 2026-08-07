package ui

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"

	"netsieve/internal/config"
	"netsieve/internal/dns"
	"netsieve/internal/storage"

	tea "github.com/charmbracelet/bubbletea"
)

func (model *Model) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	switch message := message.(type) {
	case tea.WindowSizeMsg:
		model.width, model.height = message.Width, message.Height
		model.clampSelection()
		return model, nil

	case InterruptMsg:
		if model.mode != modeConfirmExit {
			model.returnMode = model.mode
			model.mode = modeConfirmExit
			model.err = nil
		}
		return model, nil

	case TerminateMsg:
		if model.busy || model.checking {
			model.pendingTerminate = true
			model.status = "Finishing the current operation before terminating safely..."
			return model, nil
		}
		return model, model.startShutdown(true, "Terminating safely")

	case TrayConnectMsg:
		if !model.busy && !model.checking {
			return model, model.startOperation("connect", model.controller.Connect)
		}
		return model, nil

	case TrayDisconnectMsg:
		if !model.busy && !model.checking {
			return model, model.startOperation("disconnect", model.controller.Disconnect)
		}
		return model, nil

	case TrayQuitMsg:
		if model.busy || model.checking {
			model.pendingTerminate = true
			model.status = "Finishing the current operation before quitting safely..."
			return model, nil
		}
		return model, model.startShutdown(true, "Quitting safely")

	case queryMsg:
		event := dns.QueryEvent(message)
		if event.ID <= model.eventBaseline {
			model.snapshot = model.controller.Snapshot()
			return model, waitForQuery(model.controller.Events())
		}
		model.upsertQuery(event)
		model.snapshot = model.controller.Snapshot()
		model.queryLogger.LogQuery(event)
		return model, waitForQuery(model.controller.Events())

	case queryStreamClosedMsg:
		return model, nil

	case controllerErrorMsg:
		model.snapshot = model.controller.Snapshot()
		model.err = message.err
		model.status = "The proxy reported a lifecycle failure."
		model.statusLogger.LogError(message.err)
		return model, waitForControllerError(model.controller.Errors())

	case controllerErrorStreamClosedMsg:
		return model, nil

	case snapshotTickMsg:
		model.snapshot = model.controller.Snapshot()
		return model, snapshotTimer()

	case latencyTickMsg:
		if message.generation != model.latencyGeneration ||
			model.snapshot.Settings.LatencyInterval <= 0 {
			return model, nil
		}
		commands := []tea.Cmd{latencyTimer(
			model.snapshot.Settings.LatencyInterval,
			model.latencyGeneration,
		)}
		if !model.checking && !model.busy {
			model.checking = true
			model.busy = true
			model.operation = "Refreshing latency"
			commands = append(commands, runOperation(
				model.controller, "refresh", false, model.latencyGeneration,
				model.controller.RefreshLatency,
			))
		}
		return model, tea.Batch(commands...)

	case operationDoneMsg:
		return model.handleOperationDone(message)

	case tea.KeyMsg:
		if message.Type == tea.KeyCtrlC || message.String() == "ctrl+c" {
			if model.mode != modeConfirmExit {
				model.returnMode = model.mode
				model.mode = modeConfirmExit
				model.err = nil
			}
			return model, nil
		}
		return model.handleKey(message)
	}
	return model, nil
}

func (model *Model) handleOperationDone(message operationDoneMsg) (tea.Model, tea.Cmd) {
	model.busy = false
	model.checking = false
	model.operation = ""
	model.snapshot = message.snapshot
	if model.pendingTerminate && message.name != "shutdown" {
		model.pendingTerminate = false
		return model, model.startShutdown(true, "Terminating safely")
	}
	if message.err != nil {
		model.err = message.err
		model.status = fmt.Sprintf("%s failed. Resolve the error and retry.", title(message.name))
		model.statusLogger.LogError(message.err)
		model.quitOnDone = false
		return model, nil
	}

	model.err = nil
	switch message.name {
	case "connect":
		model.status = "Connected. System DNS now routes through Netsieve."
	case "disconnect":
		model.status = "Disconnected. The original system DNS configuration was restored."
	case "refresh":
		model.status = "Endpoint latency refreshed."
	case "settings":
		model.mode = modeHome
		model.status = "Settings applied and saved on this device."
		model.latencyGeneration++
		if model.snapshot.Settings.LatencyInterval > 0 {
			return model, latencyTimer(model.snapshot.Settings.LatencyInterval, model.latencyGeneration)
		}
	case "block":
		model.status = fmt.Sprintf("Blocking %s and its subdomains.", model.pendingRule)
		model.pendingRule = ""
	case "allow":
		model.status = fmt.Sprintf("Allowing %s and its subdomains.", model.pendingRule)
		model.pendingRule = ""
	case "shutdown":
		model.status = "System DNS restored. Netsieve stopped safely."
	}

	if message.quit || model.quitOnDone {
		model.quitOnDone = false
		return model, tea.Quit
	}
	return model, nil
}

func (model *Model) handleKey(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	if model.mode == modeHome && key.String() == "q" && model.busy {
		model.pendingTerminate = true
		model.status = "Finishing the current operation before quitting safely..."
		return model, nil
	}
	if model.mode == modeHome && key.String() == "q" && model.checking {
		return model, model.startShutdown(true, "Quitting safely")
	}
	if model.busy || model.checking {
		return model, nil
	}
	switch model.mode {
	case modeConfirmExit:
		return model.handleConfirmKey(key)
	case modeCommand:
		return model.handleCommandKey(key)
	case modeSettings:
		return model.handleSettingsKey(key)
	case modeStatus:
		return model.handleStatusKey(key)
	default:
		return model.handleHomeKey(key)
	}
}

func (model *Model) handleHomeKey(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "ctrl+c":
		model.returnMode = modeHome
		model.mode = modeConfirmExit
	case "q":
		return model, model.startShutdown(true, "Quitting safely")
	case "/":
		model.focusCommand(modeHome)
	case "up", "k":
		model.scroll(-1)
	case "down", "j":
		model.scroll(1)
	case "pgup":
		model.scroll(-model.logViewportHeight())
	case "pgdown":
		model.scroll(model.logViewportHeight())
	case "home", "g":
		if len(model.logs) > 0 {
			model.selected = 0
			model.followTail = false
		}
	case "end", "G":
		model.selectTail()
	case "?":
		model.helpOpen = !model.helpOpen
	}
	return model, nil
}

func (model *Model) handleConfirmKey(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch strings.ToLower(key.String()) {
	case "y":
		return model, model.startShutdown(true, "Restoring system DNS before exit")
	case "n", "esc", "enter", "ctrl+c":
		model.mode = model.returnMode
		model.status = "Exit canceled."
	}
	return model, nil
}

func (model *Model) handleCommandKey(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch key.Type {
	case tea.KeyEsc:
		model.mode = model.commandReturn
		model.command = textBuffer{}
		return model, nil
	case tea.KeyEnter:
		if suggestion, ok := model.commandSuggestion(); ok && strings.TrimSpace(model.command.String()) != suggestion.name {
			model.command = newTextBuffer(completionFor(suggestion))
			return model, nil
		}
		command := model.command.String()
		model.mode = model.commandReturn
		model.command = textBuffer{}
		return model.executeCommand(command)
	case tea.KeyBackspace:
		model.command.backspace()
		model.suggestion = 0
	case tea.KeyDelete:
		model.command.delete()
		model.suggestion = 0
	case tea.KeyLeft:
		model.command.move(-1)
	case tea.KeyRight:
		model.command.move(1)
	case tea.KeyHome:
		model.command.cursor = 0
	case tea.KeyEnd:
		model.command.cursor = len(model.command.runes)
	case tea.KeySpace:
		model.command.insert(' ')
	case tea.KeyRunes:
		model.command.insert(key.Runes...)
		model.suggestion = 0
	case tea.KeyTab:
		if suggestion, ok := model.commandSuggestion(); ok {
			model.command = newTextBuffer(completionFor(suggestion))
		}
	case tea.KeyUp:
		model.moveSuggestion(-1)
	case tea.KeyDown:
		model.moveSuggestion(1)
	}
	return model, nil
}

// completionFor leaves the cursor after a trailing space when the command still
// needs an argument, so /block completes into a position ready for the domain.
func completionFor(option commandOption) string {
	if option.argument == "" {
		return option.name
	}
	return option.name + " "
}

func (model *Model) handleStatusKey(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "q":
		return model, model.startShutdown(true, "Quitting safely")
	case "/":
		model.focusCommand(modeStatus)
	case "esc":
		model.mode = modeHome
	case "up", "k":
		model.scrollStatus(-1)
	case "down", "j":
		model.scrollStatus(1)
	case "pgup":
		model.scrollStatus(-model.statusViewportHeight())
	case "pgdown":
		model.scrollStatus(model.statusViewportHeight())
	case "home", "g":
		model.statusScroll = 0
	case "end", "G":
		model.statusScroll = model.statusScrollMaximum()
	case "?":
		model.helpOpen = !model.helpOpen
	}
	return model, nil
}

func (model *Model) focusCommand(returnTo mode) {
	model.commandReturn = returnTo
	if returnTo == modeStatus {
		model.statusScroll = 0
	}
	model.mode = modeCommand
	model.command = newTextBuffer("/")
	model.suggestion = 0
	model.err = nil
}

func (model *Model) scrollStatus(delta int) {
	model.statusScroll += delta
	if model.statusScroll < 0 {
		model.statusScroll = 0
	}
	maximum := model.statusScrollMaximum()
	if model.statusScroll > maximum {
		model.statusScroll = maximum
	}
}

func (model *Model) statusScrollMaximum() int {
	screen := model.measureFrame()
	return max(0, len(model.statusLines(screen.width))-model.statusRowCapacity(screen))
}

// statusViewportHeight is the page-scroll step inside the /status report.
func (model *Model) statusViewportHeight() int {
	return model.statusRowCapacity(model.measureFrame())
}

func (model *Model) commandMatches() []commandOption {
	prefix := strings.ToLower(strings.TrimSpace(model.command.String()))
	if prefix == "" || !strings.HasPrefix(prefix, "/") {
		return nil
	}
	matches := make([]commandOption, 0, len(commandOptions))
	for _, option := range commandOptions {
		if strings.HasPrefix(option.name, prefix) {
			matches = append(matches, option)
		}
	}
	return matches
}

func (model *Model) commandSuggestion() (commandOption, bool) {
	matches := model.commandMatches()
	if len(matches) == 0 {
		return commandOption{}, false
	}
	index := model.suggestion
	if index < 0 || index >= len(matches) {
		index = 0
	}
	return matches[index], true
}

func (model *Model) moveSuggestion(delta int) {
	matches := model.commandMatches()
	if len(matches) < 2 {
		model.suggestion = 0
		return
	}
	model.suggestion = (model.suggestion + delta) % len(matches)
	if model.suggestion < 0 {
		model.suggestion += len(matches)
	}
}

func (model *Model) executeCommand(raw string) (tea.Model, tea.Cmd) {
	command, argument, _ := strings.Cut(strings.TrimSpace(raw), " ")
	command = strings.ToLower(command)
	argument = strings.TrimSpace(argument)
	switch command {
	case "/block", "/allow":
		return model.executeRuleCommand(command, argument)
	case "/blocklist":
		model.controller.RefreshBlocklist()
		model.mode = modeStatus
		model.statusScroll = 0
		model.snapshot = model.controller.Snapshot()
		model.status = "Reloading blocklist sources; the report updates as they finish."
		return model, nil
	case "/connect":
		return model, model.startOperation("connect", model.controller.Connect)
	case "/disconnect":
		return model, model.startOperation("disconnect", model.controller.Disconnect)
	case "/refresh":
		model.checking = true
		return model, model.startOperation("refresh", model.controller.RefreshLatency)
	case "/settings":
		model.settings = newSettingsForm(model.snapshot.Settings)
		model.mode = modeSettings
		model.status = "Edit settings; Ctrl+S applies and saves, Esc cancels."
		return model, nil
	case "/clear":
		model.resetPresentation()
		return model, nil
	case "/help":
		model.helpOpen = !model.helpOpen
		return model, nil
	case "/status":
		model.snapshot = model.controller.Snapshot()
		model.mode = modeStatus
		model.statusScroll = 0
		model.status = "Live usage report refreshed."
		return model, nil
	case "/quit":
		return model, model.startShutdown(true, "Quitting safely")
	case "", "/":
		return model, nil
	default:
		model.err = fmt.Errorf("unknown command %q", raw)
		model.status = "Use /help to see available commands."
		return model, nil
	}
}

// executeRuleCommand handles /block and /allow, which take a domain argument.
func (model *Model) executeRuleCommand(command, domain string) (tea.Model, tea.Cmd) {
	if domain == "" {
		model.err = fmt.Errorf("%s needs a domain, for example %s ads.example.com", command, command)
		return model, nil
	}
	blocking := command == "/block"
	name := "allow"
	action := model.controller.Allow
	if blocking {
		name, action = "block", model.controller.Block
	}
	model.pendingRule = domain
	return model, model.startOperation(name, func(ctx context.Context) error {
		return action(ctx, domain)
	})
}

func (model *Model) resetPresentation() {
	model.snapshot = model.controller.Snapshot()
	model.logs = nil
	model.selected = -1
	model.followTail = true
	model.mode = modeHome
	model.returnMode = modeHome
	model.commandReturn = modeHome
	model.command = textBuffer{}
	model.suggestion = 0
	model.settings = settingsForm{}
	model.helpOpen = false
	model.statusScroll = 0
	model.pendingRule = ""
	model.status = ""
	model.err = nil
	model.statsBaseline = model.snapshot.Stats
	model.eventBaseline = model.snapshot.QueryTotal
	model.usage = newUsageSummary(time.Now())
}

func (model *Model) handleSettingsKey(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	if key.String() == "ctrl+c" {
		model.returnMode = modeSettings
		model.mode = modeConfirmExit
		return model, nil
	}
	if key.String() == "ctrl+s" {
		value, err := model.settingsValue()
		if err != nil {
			model.err = err
			return model, nil
		}
		model.busy = true
		model.operation = "Saving settings"
		model.err = nil
		return model, runOperation(model.controller, "settings", false,
			model.latencyGeneration, func(ctx context.Context) error {
				return model.controller.ApplySettings(ctx, value)
			})
	}

	switch key.Type {
	case tea.KeyEsc:
		model.mode = modeHome
		model.status = "Settings changes canceled."
		return model, nil
	case tea.KeyTab:
		model.settings.moveField(1)
		return model, nil
	case tea.KeyShiftTab:
		model.settings.moveField(-1)
		return model, nil
	}

	field := model.settings.field()
	if field == nil {
		return model, nil
	}
	switch key.Type {
	case tea.KeyBackspace:
		field.backspace()
	case tea.KeyDelete:
		field.delete()
	case tea.KeyLeft:
		field.move(-1)
	case tea.KeyRight:
		field.move(1)
	case tea.KeyHome:
		field.cursor = 0
	case tea.KeyEnd:
		field.cursor = len(field.runes)
	case tea.KeySpace:
		field.insert(' ')
	case tea.KeyRunes:
		field.insert(key.Runes...)
	}
	return model, nil
}

func (model *Model) settingsValue() (storage.Settings, error) {
	value := storage.Settings{SchemaVersion: storage.CurrentSchemaVersion}
	for index, field := range settingsFields {
		if index >= len(model.settings.values) {
			break
		}
		if err := field.apply(&value, strings.TrimSpace(model.settings.values[index].String())); err != nil {
			return storage.Settings{}, err
		}
	}
	if err := value.Validate(); err != nil {
		return storage.Settings{}, err
	}
	return value, nil
}

func (model *Model) startOperation(name string, operation func(context.Context) error) tea.Cmd {
	model.busy = true
	model.operation = title(name)
	model.err = nil
	return runOperation(model.controller, name, false, model.latencyGeneration, operation)
}

func (model *Model) startShutdown(quit bool, label string) tea.Cmd {
	model.busy = true
	model.checking = false
	model.operation = label
	model.err = nil
	model.quitOnDone = quit
	model.latencyGeneration++
	return runOperation(model.controller, "shutdown", quit,
		model.latencyGeneration, model.controller.Shutdown)
}

func (model *Model) upsertQuery(event dns.QueryEvent) {
	if event.ID <= model.eventBaseline {
		return
	}
	model.usage.record(event)
	for index := len(model.logs) - 1; index >= 0; index-- {
		if model.logs[index].ID == event.ID {
			model.logs[index] = event
			return
		}
	}
	model.logs = append(model.logs, event)
	if len(model.logs) > config.MaxLogEntries {
		drop := len(model.logs) - config.MaxLogEntries
		removed := model.logs[:drop]
		model.logs = append([]dns.QueryEvent(nil), model.logs[drop:]...)
		for _, removedEvent := range removed {
			delete(model.usage.finished, removedEvent.ID)
		}
		if model.selected >= 0 {
			model.selected -= drop
		}
	}
	if model.followTail {
		model.selectTail()
	}
}

func (model *Model) scroll(delta int) {
	if len(model.logs) == 0 {
		return
	}
	if model.selected < 0 {
		model.selected = len(model.logs) - 1
	}
	model.selected += delta
	model.clampSelection()
	model.followTail = model.selected == len(model.logs)-1
}

func (model *Model) clampSelection() {
	if len(model.logs) == 0 {
		model.selected = -1
		return
	}
	if model.selected < 0 {
		model.selected = 0
	}
	if model.selected >= len(model.logs) {
		model.selected = len(model.logs) - 1
	}
}

func (model *Model) selectTail() {
	model.selected = len(model.logs) - 1
	model.followTail = true
}

func title(value string) string {
	if value == "" {
		return "Operation"
	}
	runes := []rune(value)
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}

// contentWidth and contentHeight fall back to a conventional terminal size for
// the frames rendered before the first tea.WindowSizeMsg arrives.
func (model *Model) contentWidth() int {
	if model.width > 0 {
		return model.width
	}
	return defaultTerminalWidth
}

func (model *Model) contentHeight() int {
	if model.height > 0 {
		return model.height
	}
	return defaultTerminalHeight
}
