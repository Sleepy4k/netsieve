package config

import (
	"bufio"
	"os"
	"path/filepath"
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

func TestReadDotEnvReturnsValuesWithoutMutatingProcess(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte("NETSIEVE_DOH_URL=https://dotenv.example/dns-query\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	const key = "NETSIEVE_DOH_URL"
	previous, existed := os.LookupEnv(key)
	if err := os.Unsetenv(key); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if existed {
			_ = os.Setenv(key, previous)
		} else {
			_ = os.Unsetenv(key)
		}
	})

	values, err := ReadDotEnv(path)
	if err != nil {
		t.Fatalf("ReadDotEnv: %v", err)
	}
	if got := values[key]; got != "https://dotenv.example/dns-query" {
		t.Fatalf("dotenv value = %q", got)
	}
	if _, exists := os.LookupEnv(key); exists {
		t.Fatal("ReadDotEnv mutated the process environment")
	}
}
