// Package blocklist implements NetSieve's local DNS filtering: the rule
// syntaxes it understands, the matcher, and the sources rules are loaded from.
//
// Filtering happens at the DNS layer, so it stops a page from ever reaching an
// ad or tracking host. It cannot hide elements that a page has already
// downloaded from a domain it is allowed to use; cosmetic filter rules are
// therefore recognised, counted, and skipped rather than silently discarded.
package blocklist

import (
	"errors"
	"fmt"
	"strings"
)

// Mode selects the answer NetSieve returns for a blocked name.
type Mode string

const (
	// ModeNXDomain answers "no such domain". Clients cache the negative answer
	// and stop retrying, which is why it is the default.
	ModeNXDomain Mode = "nxdomain"
	// ModeZeroIP answers 0.0.0.0 / :: so the client fails to connect rather
	// than failing to resolve. Useful when software misbehaves on NXDOMAIN.
	ModeZeroIP Mode = "zeroip"
	// ModeRefused answers REFUSED, which some resolvers treat as a signal to
	// try the next configured server, so it is rarely what you want.
	ModeRefused Mode = "refused"
)

// DefaultMode is used when no mode is configured.
const DefaultMode = ModeNXDomain

// ParseMode validates a configured block mode.
func ParseMode(value string) (Mode, error) {
	switch mode := Mode(strings.ToLower(strings.TrimSpace(value))); mode {
	case "":
		return DefaultMode, nil
	case ModeNXDomain, ModeZeroIP, ModeRefused:
		return mode, nil
	default:
		return "", fmt.Errorf("unknown block mode %q (want nxdomain, zeroip, or refused)", value)
	}
}

// Action is what a rule does to a matching name.
type Action uint8

const (
	// ActionDeny blocks the name and its subdomains.
	ActionDeny Action = iota
	// ActionAllow exempts the name and its subdomains. The most specific rule
	// wins, so an allow rule can carve an exception out of a broader deny.
	ActionAllow
)

// Rule is one parsed filtering rule. Domain is normalized to lower case with no
// trailing dot; it matches that name and every subdomain of it.
type Rule struct {
	Domain string
	Action Action
	Source string
	Text   string
}

// ErrUnsupportedRule marks syntax NetSieve understands but cannot enforce, such
// as cosmetic element-hiding rules or URL-path rules. It is distinct from a
// parse failure so sources can report the two separately.
var ErrUnsupportedRule = errors.New("rule cannot be enforced by a DNS filter")

// errNotARule marks lines with nothing to enforce: comments, blank lines, and
// hosts entries that do not point at a null sink.
var errNotARule = errors.New("line contains no rule")

// normalizeDomain lower-cases a domain and strips a trailing dot, a leading
// wildcard, and a URL scheme, then checks that what remains is a plausible DNS
// name. Rules always match subdomains, so "*.example.com" and "example.com" are
// the same rule.
func normalizeDomain(value string) (string, error) {
	domain := strings.ToLower(strings.TrimSpace(value))
	domain = strings.TrimPrefix(domain, "*.")
	domain = strings.TrimSuffix(domain, ".")
	if domain == "" {
		return "", errors.New("domain is empty")
	}
	if len(domain) > 253 {
		return "", errors.New("domain is longer than 253 characters")
	}
	for _, label := range strings.Split(domain, ".") {
		if label == "" {
			return "", errors.New("domain contains an empty label")
		}
		if len(label) > 63 {
			return "", errors.New("domain contains a label longer than 63 characters")
		}
		for _, char := range label {
			switch {
			case char >= 'a' && char <= 'z',
				char >= '0' && char <= '9',
				char == '-', char == '_':
			default:
				return "", fmt.Errorf("domain contains invalid character %q", char)
			}
		}
	}
	return domain, nil
}

// parentDomains yields domain and each of its parents, most specific first, so
// a single pass can honour "most specific rule wins".
func parentDomains(domain string) []string {
	if domain == "" {
		return nil
	}
	names := make([]string, 0, strings.Count(domain, ".")+1)
	for {
		names = append(names, domain)
		dot := strings.IndexByte(domain, '.')
		if dot < 0 {
			return names
		}
		domain = domain[dot+1:]
	}
}
