package blocklist

import (
	"fmt"
	"net"
	"strings"
)

// nullSinks are the addresses a hosts-format blocklist uses to mean "do not
// resolve this". An entry pointing anywhere else is a genuine host mapping —
// someone's real /etc/hosts — and must not be turned into a block rule.
var nullSinks = map[string]struct{}{
	"0.0.0.0":   {},
	"127.0.0.1": {},
	"::":        {},
	"::1":       {},
}

// localHostnames are the entries every /etc/hosts carries. Blocking them would
// break local name resolution.
var localHostnames = map[string]struct{}{
	"localhost":              {},
	"localhost.localdomain":  {},
	"local":                  {},
	"broadcasthost":          {},
	"ip6-localhost":          {},
	"ip6-loopback":           {},
	"ip6-localnet":           {},
	"ip6-mcastprefix":        {},
	"ip6-allnodes":           {},
	"ip6-allrouters":         {},
	"ip6-allhosts":           {},
	"0.0.0.0":                {},
	"localhost.localdomain.": {},
}

// parseHostsLine reads "0.0.0.0 ads.example.com tracker.example.com".
func parseHostsLine(fields []string, line, source string) ([]Rule, error) {
	address := fields[0]
	if net.ParseIP(address) == nil {
		return nil, fmt.Errorf("%q is not an IP address", address)
	}
	if _, isSink := nullSinks[strings.ToLower(address)]; !isSink {
		return nil, errNotARule
	}

	rules := make([]Rule, 0, len(fields)-1)
	for _, field := range fields[1:] {
		if strings.HasPrefix(field, "#") {
			break
		}
		candidate := strings.ToLower(strings.TrimSpace(field))
		if _, isLocal := localHostnames[candidate]; isLocal {
			continue
		}
		domain, err := normalizeDomain(candidate)
		if err != nil {
			continue
		}
		rules = append(rules, Rule{
			Domain: domain,
			Action: ActionDeny,
			Source: source,
			Text:   line,
		})
	}
	if len(rules) == 0 {
		return nil, errNotARule
	}
	return rules, nil
}
