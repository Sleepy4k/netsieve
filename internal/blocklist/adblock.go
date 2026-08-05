package blocklist

import (
	"fmt"
	"strings"
)

// parseAdblockLine handles the Adblock Plus syntax subset a DNS filter can
// enforce: domain anchors (||example.com^) and their exceptions
// (@@||example.com^).
//
// Everything else is recognised and rejected with a specific reason. Cosmetic
// rules (example.com##.ad-banner) are the important case: they hide page
// elements and pop-ups, which requires seeing the page. NetSieve only ever sees
// DNS questions, so those rules are counted and reported instead of being
// dropped without a trace.
func parseAdblockLine(line, source string) ([]Rule, error) {
	if isCosmeticRule(line) {
		return nil, errCosmeticRule
	}

	action := ActionDeny
	rule := line
	if strings.HasPrefix(rule, "@@") {
		action = ActionAllow
		rule = rule[2:]
	}
	if !strings.HasPrefix(rule, "||") {
		// Path, regex, and unanchored substring rules all need the URL, which a
		// DNS filter never sees.
		return nil, fmt.Errorf("%w: only ||domain^ anchors are supported", ErrUnsupportedRule)
	}
	rule = rule[2:]

	// Options after '$' modify how a rule applies to a request (third-party,
	// script, and so on). None of them are decidable from a DNS question, so a
	// rule is applied to the domain unconditionally or not at all.
	if index := strings.IndexByte(rule, '$'); index >= 0 {
		if !domainOnlyOptions(rule[index+1:]) {
			return nil, fmt.Errorf("%w: request-scoped options need URL context", ErrUnsupportedRule)
		}
		rule = rule[:index]
	}
	rule = strings.TrimSuffix(rule, "^")
	rule = strings.TrimSuffix(rule, "|")
	if rule == "" {
		return nil, fmt.Errorf("%w: anchor has no domain", ErrUnsupportedRule)
	}
	if strings.ContainsAny(rule, "/*?=:") {
		return nil, fmt.Errorf("%w: anchor is not a bare domain", ErrUnsupportedRule)
	}

	domain, err := normalizeDomain(rule)
	if err != nil {
		return nil, err
	}
	return []Rule{{Domain: domain, Action: action, Source: source, Text: line}}, nil
}

// isCosmeticRule reports element-hiding syntax. The selector must follow the
// marker immediately: hosts files routinely use "## Section heading" as a
// comment, and counting those as skipped cosmetic rules would misreport how much
// of a list NetSieve cannot enforce.
func isCosmeticRule(line string) bool {
	for _, marker := range []string{"#@#", "#?#", "#$#", "#%#", "##"} {
		index := strings.Index(line, marker)
		if index < 0 {
			continue
		}
		selector := line[index+len(marker):]
		if selector != "" && !strings.HasPrefix(selector, " ") && !strings.HasPrefix(selector, "\t") {
			return true
		}
	}
	return false
}

// domainOnlyOptions reports whether every option is one a DNS filter can honour
// unconditionally. "important" and "all" do not narrow which requests match, so
// the rule still applies to the whole domain.
func domainOnlyOptions(options string) bool {
	for _, option := range strings.Split(options, ",") {
		switch strings.TrimSpace(strings.ToLower(option)) {
		case "", "all", "important", "document", "doc":
		default:
			return false
		}
	}
	return true
}
