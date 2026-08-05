# Changelog

All notable changes to NetSieve are recorded here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and versions follow
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- **Local blocklist engine** (`internal/blocklist`): hosts-format and
  Adblock-syntax domain rules, wildcard matching, allowlist precedence, and
  file/HTTPS sources with size caps. Blocked lookups are answered locally and
  never reach the network.
- `/block`, `/allow`, and `/blocklist` slash commands; `TOP BLOCKED` chart and
  block-rate reporting in `/status`.
- **Response cache** with per-record TTL accounting, TTL rewriting on hits, and
  bounded negative caching. Cache counters appear in `/status`.
- **Bootstrap resolver** so the DoH endpoint can be resolved even when system DNS
  is already pointed at the loopback listener or is broken after a crash.
- **Dual-stack listeners**: UDP and TCP on both `127.0.0.1:53` and `[::1]:53`,
  with EDNS0-aware truncation and TCP fallback.
- Settings schema v2 with in-place migration from v1.
- `Makefile`, `.golangci.yml`, and GitHub Actions CI covering lint, race tests,
  a cross-compile matrix, and per-OS test runs.

### Changed

- Adopted the standard Go project layout: `cmd/netsieve/main.go` is the entry
  point and the bootstrap moved from `cmd/` to `internal/app/`. Build with
  `go build ./cmd/netsieve`.
- Terminal styles use adaptive colors so the interface stays readable on
  light-background terminals, and errors are visually distinct from success.
- Responsive layout breakpoints are named constants shared by every view.

### Fixed

- Windows: the adapter's IPv6 DNS servers were never redirected, so a dual-stack
  host could keep resolving through its original servers while the UI reported
  `ACTIVE`.
- Windows: a truncated or edited recovery journal could panic the process during
  startup restoration.
- macOS: the recovery journal's process-liveness check always read `/proc`, which
  does not exist on macOS, so a recycled PID could block DNS restoration.
- A recoverable UDP read error terminated the whole listener instead of being
  retried.
- Possible negative slice index in the DoH dialer on 32-bit architectures.
- Unbounded growth of the pending-query map when completion events were dropped
  by the nonblocking event stream.
- `go.mod` recorded `golang.org/x/sys` as indirect although it is imported
  directly.
- Permission and missing-tool failures now explain that elevated privileges (or
  systemd-resolved on Linux) are required. A timed-out platform command says so
  too, since that is almost always an authorization prompt NetSieve cannot
  answer rather than a slow command.
- Interrupt and termination signals are captured before startup work begins.
  Previously a Ctrl+C or SIGTERM sent while the terminal was still being probed
  killed the process outright instead of reaching the safe-shutdown path.
- The terminal colour profile and background are resolved from the environment
  rather than discovered lazily, so styling never triggers a blocking terminal
  query.
- `Snapshot` reported zero blocked queries and no cache activity, because the
  counter accumulator was never extended for the new fields.
