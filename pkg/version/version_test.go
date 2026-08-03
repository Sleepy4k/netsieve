package version

import "testing"

func TestCurrent(t *testing.T) {
	info := Current()
	if info.Name != Name || info.Version != Version || info.Commit != Commit || info.BuildDate != BuildDate {
		t.Fatalf("Current() = %#v, want package build values", info)
	}
}

func TestInfoString(t *testing.T) {
	info := Info{Name: Name, Version: "v1.2.3", Commit: "abc123"}
	if got, want := info.String(), "Netsieve v1.2.3 (abc123)"; got != want {
		t.Fatalf("Info.String() = %q, want %q", got, want)
	}
}
