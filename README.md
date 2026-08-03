# NetSieve

NetSieve is a cross-platform terminal DNS proxy. It accepts local UDP DNS
queries, forwards them through a pinned DNS-over-HTTPS transport, and can
temporarily point the active network adapter at the local listener.

The terminal interface is intentionally session-only: query rows stay in
memory and are discarded when the process exits.

## Build and verification

Go 1.22 or newer is required.

```bash
GOCACHE="$PWD/.cache/go-build" go test ./...
GOCACHE="$PWD/.cache/go-build" go test -race ./...
GOCACHE="$PWD/.cache/go-build" go vet ./...
go build -buildvcs=false -trimpath -o netsieve .
```

The entry point is [`main.go`](./main.go), at the repository root beside
`go.mod` and `go.sum`.

## Configuration

Settings are resolved in this order:

1. built-in defaults;
2. `~/.netsieve/settings.json` (or `%USERPROFILE%\\.netsieve\\settings.json`);
3. an optional `.env` in the current working directory;
4. process environment variables;
5. explicitly supplied command-line flags.

Each layer overrides the layers before it. This means `.env` values override
both built-in and saved settings, while process environment variables and
explicit flags remain authoritative for deployments and one-off runs.

The default settings are:

```text
DoH endpoint       https://dns.thebamfams.web.id
Latency interval   10s
Latency host       hole.thebamfams.web.id
Latency API path   /api/info/login
Local listener     127.0.0.1:53
```

Copy [`.env.example`](./.env.example) to `.env` for development. Supported
variables are `NETSIEVE_DOH_URL`, `NETSIEVE_LATENCY_INTERVAL`,
`NETSIEVE_LATENCY_DOMAIN`, `NETSIEVE_LATENCY_PATH`,
`NETSIEVE_LISTEN_ADDR`, and `NETSIEVE_SETTINGS_PATH`. The legacy
`NETSIEVE_HEALTH_DOMAIN` name is accepted as a compatibility alias.

The JSON store is created with a private directory (`0700`) and file (`0600`)
and is written atomically. The settings screen can edit the endpoint, interval,
latency host, and API path; setting the interval to `0` disables scheduled
checks.

Flags:

```text
-doh URL
-latency-interval DURATION
-latency-domain HOST       ( -health-domain is a legacy alias )
-latency-path PATH
-listen ADDRESS
-settings PATH
-version
```

## Latency checks

Latency checks are lightweight HTTP `GET` requests to the configured host and
path (the default is `/api/info/login`). NetSieve validates the JSON response's
`dns: true` field and reports the client-side round-trip time. No DNS question
is built for a health check, and the DNS root (`.`) is never queried by this
path, avoiding unnecessary Pi-hole/upstream blocklist noise.

## Safe lifecycle and network recovery

On connect, NetSieve captures the adapter's current DNS configuration before
installing `127.0.0.1`. On disconnect, `/quit`, `q`, `Ctrl+C` confirmation, and
`SIGTERM`, it restores that configuration before stopping the UDP listener. A
failed restoration leaves the listener available and keeps the UI open so the
operation can be retried.

The original adapter state is also written to a private recovery journal before
redirection. If the process is killed or crashes before its defer/signal path
can run, the next launch attempts restoration before starting the proxy.

When the active adapter changes (for example Wi-Fi to Ethernet), a background
listener detects it, restores the old adapter, refreshes pinned upstream
transports, and redirects the new adapter. Failed transitions leave the new
adapter on its original DNS configuration and retry on the next observation.

Changing DNS requires administrator/root privileges. Platform commands are:

```text
Linux    resolvectl
macOS    networksetup
Windows  netsh
```

## TUI controls

```text
j/k or arrows       scroll the live query log
/                   focus the slash command bar
Up / Down           select and scroll command suggestions
Tab / Enter         complete the highlighted command suggestion
q                   initiate immediate safe shutdown
Ctrl+C              open “Are you sure you want to exit? (y/N)”
```

Available slash commands include `/connect`, `/disconnect`, `/settings`,
`/refresh`, `/status`, `/clear`, `/help`, and `/quit`. `/quit` performs the
same safe shutdown without opening the confirmation modal.

On wide terminals the header uses the full NetSieve ASCII logo; narrower
terminals switch to the compact `NS` logo. Runtime information begins directly
after the logo in a left-aligned grid, with consistent gutters between paired
status fields. The status report, runtime strip, settings form, suggestions,
and query table reuse the same spacing system. The main table consumes the
available terminal width and adds client and request / response-size details
when space permits. Notifications are rendered immediately above the
bottom-pinned command input.

`/status` opens a scrollable report with runtime details, controller totals,
traffic and latency summaries, query-type and outcome charts, top domains, and
top clients. `/clear` returns to the live log and resets logs, report totals,
messages, forms, help/status pages, and the visible query counter. It does not
disconnect the proxy or overwrite saved settings. Query data is never persisted.

## Layout

```text
main.go              root entry point
cmd/                 flags, .env loading, signals, and Bubble Tea bootstrap
internal/config/     runtime defaults and dotenv parsing
internal/dns/        DNS wire parsing, DoH forwarding, and HTTP health probes
internal/proxy/      lifecycle controller and per-platform DNS transactions
internal/storage/    settings validation and atomic JSON persistence
internal/ui/         Bubble Tea/Lip Gloss model, views, and interactions
pkg/version/         build metadata
pkg/platform/        OS, shell, path, and adapter helpers
pkg/output/          shared terminal styles and responsive layout helpers
```

`pkg/` intentionally contains only `version`, `platform`, and `output`.

The UI tokens are documented in [`color-pallete.md`](./color-pallete.md):
Crail `#C15F3C`, Cloudy `#B1ADA1`, Pampas `#F4F3EE`, and White `#FFFFFF`.
