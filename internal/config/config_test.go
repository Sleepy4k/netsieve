package config

import (
	"bufio"
	"strings"
	"testing"
)

func TestParseDotEnv(t *testing.T) {
	scanner := bufio.NewScanner(strings.NewReader(`
# comment
NETSIEVE_DOH_URL=https://example.com/dns-query
export NETSIEVE_LATENCY_INTERVAL="15s"
NETSIEVE_HEALTH_DOMAIN='example.org'
PLAIN=value # comment
`))
	values, err := parseDotEnvReader(scanner)
	if err != nil {
		t.Fatalf("parseDotEnvReader: %v", err)
	}

	want := map[string]string{
		"NETSIEVE_DOH_URL":          "https://example.com/dns-query",
		"NETSIEVE_LATENCY_INTERVAL": "15s",
		"NETSIEVE_HEALTH_DOMAIN":    "example.org",
		"PLAIN":                     "value",
	}
	for key, expected := range want {
		if got := values[key]; got != expected {
			t.Errorf("values[%q] = %q, want %q", key, got, expected)
		}
	}
}

func TestParseDotEnvRejectsInvalidAssignment(t *testing.T) {
	_, err := parseDotEnvReader(bufio.NewScanner(strings.NewReader("NOT VALID=value\n")))
	if err == nil {
		t.Fatal("parseDotEnvReader accepted an invalid key")
	}
}
