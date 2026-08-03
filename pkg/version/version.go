// Package version exposes build metadata for Netsieve.
package version

import "fmt"

const Name = "Netsieve"

// These values may be replaced at build time with -ldflags, for example:
//
//	-X netsieve/pkg/version.Version=v1.2.3
//	-X netsieve/pkg/version.Commit=abc1234
//	-X netsieve/pkg/version.BuildDate=2026-08-02T12:00:00Z
var (
	Version   = "dev"
	Commit    = "unknown"
	BuildDate = "unknown"
)

// Info is a snapshot of the application's build metadata.
type Info struct {
	Name      string `json:"name"`
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildDate string `json:"build_date"`
}

// Current returns the current application's build metadata.
func Current() Info {
	return Info{
		Name:      Name,
		Version:   Version,
		Commit:    Commit,
		BuildDate: BuildDate,
	}
}

// String returns concise human-readable build information.
func (info Info) String() string {
	if info.Commit == "" || info.Commit == "unknown" {
		return fmt.Sprintf("%s %s", info.Name, info.Version)
	}
	return fmt.Sprintf("%s %s (%s)", info.Name, info.Version, info.Commit)
}

// String returns concise human-readable metadata for the current build.
func String() string {
	return Current().String()
}
