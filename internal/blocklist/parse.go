package blocklist

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"

	"netsieve/internal/config"
)

// ParseStats records what a source contributed and, just as importantly, what
// it did not. Skipped counts are surfaced in the UI so a list that is mostly
// cosmetic rules cannot look like it is doing more than it is.
type ParseStats struct {
	Deny        int
	Allow       int
	Cosmetic    int
	Unsupported int
	Invalid     int
	Truncated   bool
}

// Total is the number of enforceable rules parsed.
func (stats ParseStats) Total() int { return stats.Deny + stats.Allow }

// Parse reads rules from a source in hosts, Adblock, or plain-domain format.
// The formats are detected per line, because published lists mix them freely.
//
// Reading stops at MaxBlockSourceBytes or MaxBlockSourceRules and sets
// Truncated; a source is never silently cut short.
func Parse(reader io.Reader, source string) ([]Rule, ParseStats, error) {
	var stats ParseStats
	rules := make([]Rule, 0, 1024)

	limited := &countingReader{reader: io.LimitReader(reader, config.MaxBlockSourceBytes+1)}
	scanner := bufio.NewScanner(limited)
	scanner.Buffer(make([]byte, 4096), 1<<20)

	for scanner.Scan() {
		if limited.read > config.MaxBlockSourceBytes {
			stats.Truncated = true
			break
		}
		if len(rules) >= config.MaxBlockSourceRules {
			stats.Truncated = true
			break
		}
		parsed, err := parseLine(scanner.Text(), source)
		switch {
		case err == nil:
			for _, rule := range parsed {
				if rule.Action == ActionAllow {
					stats.Allow++
				} else {
					stats.Deny++
				}
			}
			rules = append(rules, parsed...)
		case errors.Is(err, errNotARule):
			// Comments and blank lines are expected, not skipped content.
		case errors.Is(err, errCosmeticRule):
			stats.Cosmetic++
		case errors.Is(err, ErrUnsupportedRule):
			stats.Unsupported++
		default:
			stats.Invalid++
		}
	}
	if err := scanner.Err(); err != nil {
		return rules, stats, fmt.Errorf("read blocklist %s: %w", source, err)
	}
	return rules, stats, nil
}

// errCosmeticRule marks element-hiding syntax. It is tracked separately because
// it is the one thing users most often expect a DNS filter to do and cannot.
var errCosmeticRule = fmt.Errorf("cosmetic filter: %w", ErrUnsupportedRule)

type countingReader struct {
	reader io.Reader
	read   int64
}

func (counter *countingReader) Read(buffer []byte) (int, error) {
	n, err := counter.reader.Read(buffer)
	counter.read += int64(n)
	return n, err
}

// parseLine converts one line into zero or more rules. A hosts line can carry
// several domains, which is why the result is a slice.
func parseLine(line, source string) ([]Rule, error) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return nil, errNotARule
	}
	// A global cosmetic rule starts with '#', so it is recognised before the
	// comment check; otherwise it would be miscounted as a comment and the
	// report would understate how much of a list cannot be enforced.
	if isCosmeticRule(trimmed) {
		return nil, errCosmeticRule
	}
	if strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "!") || strings.HasPrefix(trimmed, ";") {
		return nil, errNotARule
	}
	if strings.HasPrefix(trimmed, "||") || strings.HasPrefix(trimmed, "@@") || strings.HasPrefix(trimmed, "/") {
		return parseAdblockLine(trimmed, source)
	}
	if fields := strings.Fields(trimmed); len(fields) > 1 && net.ParseIP(fields[0]) != nil {
		return parseHostsLine(fields, trimmed, source)
	}
	return parsePlainLine(trimmed, source)
}

// parsePlainLine handles one-domain-per-line lists, the most common format
// after hosts files.
func parsePlainLine(line, source string) ([]Rule, error) {
	// Strip an inline comment; plain lists often annotate entries.
	if index := strings.IndexAny(line, "#!"); index >= 0 {
		line = strings.TrimSpace(line[:index])
	}
	if line == "" {
		return nil, errNotARule
	}
	if strings.ContainsAny(line, " \t/?=") {
		return nil, fmt.Errorf("%w: not a bare domain", ErrUnsupportedRule)
	}
	domain, err := normalizeDomain(line)
	if err != nil {
		return nil, err
	}
	return []Rule{{Domain: domain, Action: ActionDeny, Source: source, Text: line}}, nil
}
