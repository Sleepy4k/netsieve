# NetSieve

NetSieve is a cross-platform terminal DNS proxy. It accepts local DNS queries,
filters them against local blocklists, answers what it can from an in-memory
cache, forwards the rest through a pinned DNS-over-HTTPS transport, and can
temporarily point the active network adapter at its own listener.

The terminal interface is session-only: query rows live in memory and are
discarded when the process exits. Nothing about a query is ever written to disk.

## Build and verification

Go 1.22 or newer is required.

```bash
make verify          # vet, tests, race tests, go.mod tidiness, cross-compile
make build           # ./netsieve
```

Or without `make`:

```bash
GOCACHE="$PWD/.cache/go-build" go test ./...
GOCACHE="$PWD/.cache/go-build" go test -race ./...
GOCACHE="$PWD/.cache/go-build" go vet ./...
go build -buildvcs=false -trimpath -o netsieve ./cmd/netsieve
```

## Layout

```text
cmd/netsieve/        entry point
internal/app/        flags, .env loading, signals, and Bubble Tea bootstrap
internal/blocklist/  rule syntaxes, matcher, and blocklist sources
internal/config/     runtime defaults and dotenv parsing
internal/dns/        DNS wire parsing, filtering, cache, listeners, DoH forwarding
internal/proxy/      lifecycle controller and per-platform DNS transactions
internal/storage/    settings validation and atomic JSON persistence
internal/ui/         Bubble Tea/Lip Gloss model, views, and interactions
pkg/version/         build metadata
pkg/platform/        OS, shell, path, adapter, and privilege helpers
pkg/output/          shared terminal theme, styles, and responsive layout
```

`pkg/` intentionally contains only `version`, `platform`, and `output`.

## Filtering

NetSieve filters at the DNS layer. A blocked name is answered locally and never
reaches the network, which stops a page from loading the host that serves an ad,
a tracker, or a pop-up script in the first place.

**It cannot hide page elements.** NetSieve only ever sees DNS questions; page
content travels over TLS between the browser and the origin and never passes
through this process. Element hiding and pop-up suppression require a browser
extension or an HTTPS intercepting proxy with its own root certificate. When a
blocklist contains cosmetic rules (`example.com##.ad-banner`), NetSieve counts
them and reports them as skipped in `/status` rather than dropping them silently.

Supported rule formats, detected per line because published lists mix them:

```text
0.0.0.0 ads.example.com          hosts format (0.0.0.0, 127.0.0.1, ::, ::1)
||ads.example.com^               Adblock domain anchor
@@||cdn.example.com^             Adblock exception
ads.example.com                  plain domain list
```

A rule matches the domain and all of its subdomains. Parents are checked from
most specific to least and the first match wins, so an allow rule on
`cdn.example.com` carves an exception out of a deny on `example.com`, while a
deny on `ads.example.com` still applies under an allow on `example.com`. Your own
`/allow` entries always beat a downloaded list.

Block modes:

```text
nxdomain   answer "no such domain" (default; clients stop retrying)
zeroip     answer 0.0.0.0 / :: so the connection fails instead of the lookup
refused    answer REFUSED (some resolvers then try their next server)
```

Sources are capped at 5 MB and 500,000 rules each; truncation is reported, never
silent. A source that fails to load is reported and the remaining rules still
apply — losing one list never disables filtering.

## Caching

Responses are cached in memory, keyed on the question and the DNSSEC OK bit, and
served with TTLs decremented by the time the entry has been held. Truncated and
zero-TTL responses are never cached; negative answers use the SOA minimum from
the authority section, capped at five minutes. Hit rates appear in `/status`.

## Listeners

By default NetSieve binds UDP **and** TCP on `127.0.0.1:53` and `[::1]:53`.
Serving both address families matters: a dual-stack client that only found an
IPv6 resolver would otherwise bypass the proxy entirely. TCP matters because a
response larger than the client's advertised EDNS0 buffer comes back with the
truncated bit set, and the client retries over TCP.

If one address cannot be bound — an IPv6 loopback on a host with IPv6 disabled,
for example — NetSieve reports it and keeps running on the rest. Losing every
address is an error.

## Configuration

Settings are resolved in this order, each layer overriding the ones before it:

1. built-in defaults;
2. `~/.netsieve/settings.json` (or `%USERPROFILE%\.netsieve\settings.json`);
3. an optional `.env` in the current working directory;
4. process environment variables;
5. explicitly supplied command-line flags.

Defaults:

```text
DoH endpoint       https://dns.thebamfams.web.id
Latency interval   10s
Latency host       hole.thebamfams.web.id
Latency API path   /api/info/login
Local listeners    127.0.0.1:53,[::1]:53
Bootstrap DNS      1.1.1.1:53, 9.9.9.9:53
Filtering          enabled, nxdomain mode, no sources
Blocklist refresh  24h
```

Copy [`.env.example`](./.env.example) to `.env` for development. Supported
variables: `NETSIEVE_DOH_URL`, `NETSIEVE_LATENCY_INTERVAL`,
`NETSIEVE_LATENCY_DOMAIN`, `NETSIEVE_LATENCY_PATH`, `NETSIEVE_LISTEN_ADDR`,
`NETSIEVE_SETTINGS_PATH`, `NETSIEVE_BOOTSTRAP_DNS`, `NETSIEVE_BLOCK_ENABLED`,
`NETSIEVE_BLOCK_MODE`, `NETSIEVE_BLOCK_SOURCES`,
`NETSIEVE_BLOCK_REFRESH_INTERVAL`, `NETSIEVE_ASCII`, and `NETSIEVE_BACKGROUND`.
The legacy `NETSIEVE_HEALTH_DOMAIN` name is accepted as an alias for the
latency host.

Flags:

```text
-doh URL
-latency-interval DURATION
-latency-domain HOST       ( -health-domain is a legacy alias )
-latency-path PATH
-listen ADDRESS[,ADDRESS]
-bootstrap-dns IP[,IP]
-settings PATH
-version
```

The JSON store is created with a private directory (`0700`) and file (`0600`)
and is written atomically. Settings use schema version 2; a version 1 file left
by an older build is migrated in place on first load.

## Bootstrap resolution

Resolving the DoH endpoint through the system resolver fails in exactly the
situation where it matters most: once system DNS points at NetSieve's own
listener, or after a crash leaves it there. NetSieve therefore falls back to a
pinned plain-UDP bootstrap resolver, which is also what remote blocklist
downloads use. Override it with `-bootstrap-dns` or `NETSIEVE_BOOTSTRAP_DNS`.

## Latency checks

Latency checks are lightweight HTTP `GET` requests to the configured host and
path (default `/api/info/login`). NetSieve validates the JSON response's
`dns: true` field and reports the client-side round-trip time. No DNS question is
built for a health check, and the DNS root (`.`) is never queried by this path,
avoiding unnecessary Pi-hole/upstream blocklist noise.

## Safe lifecycle and network recovery

On connect, NetSieve captures the adapter's current DNS configuration before
installing loopback DNS. On disconnect, `/quit`, `q`, `Ctrl+C` confirmation, and
`SIGTERM`, it restores that configuration before stopping the listeners. A failed
restoration leaves the listeners available and keeps the UI open so the operation
can be retried.

The original adapter state is also written to a private recovery journal before
redirection. If the process is killed or crashes before its defer/signal path can
run, the next launch validates that journal and restores from it before starting
the proxy.

When the active adapter changes (Wi-Fi to Ethernet, say), a background listener
detects it, restores the old adapter, refreshes pinned upstream transports, and
redirects the new adapter. Failed transitions leave the new adapter on its
original DNS configuration and retry on the next observation.

Changing DNS requires administrator/root privileges. Platform commands:

```text
Linux    resolvectl   (systemd-resolved)
macOS    networksetup
Windows  netsh        (both the ipv4 and ipv6 families)
```

## TUI controls

```text
j/k or arrows       scroll the live query log
PgUp / PgDn         scroll by one viewport
/                   focus the slash command bar
Up / Down           select and scroll command suggestions
Tab / Enter         complete the highlighted command suggestion
?                   toggle the command reference
q                   initiate immediate safe shutdown
Ctrl+C              open "Are you sure you want to exit? (y/N)"
```

Commands:

```text
/connect            start the proxy and route system DNS
/disconnect         stop the proxy and restore the original DNS
/settings           edit endpoint, latency, and filter settings
/refresh            measure endpoint latency now
/status             open usage charts and runtime details
/block DOMAIN       block a domain and its subdomains
/allow DOMAIN       exempt a domain and its subdomains
/blocklist          show filter sources and reload them now
/clear              reset logs, reports, messages, and usage totals
/help               show the command reference
/quit               restore DNS and exit
```

`/status` opens a scrollable report with runtime details, controller totals,
traffic and latency summaries, filtering and cache effectiveness, blocklist
source health, query-type and outcome charts, and top blocked domains, domains,
and clients. `/clear` returns to the live log and resets logs, report totals,
messages, forms, help/status pages, and the visible query counter. It does not
disconnect the proxy or overwrite saved settings.

## Responsive layout

The interface reflows from one set of breakpoints in
[`pkg/output`](./pkg/output/layout.go): the query table reveals latency at 62
columns, the client at 86, payload sizes at 124, and the answer source at 150;
the full ASCII logo appears at 92 and stacks below 34. On wide terminals the
`SOURCE` column shows whether an answer came from a blocklist rule, the cache, or
the upstream resolver.

Colors are adaptive, so the interface stays readable on light-background
terminals. The background is taken from `NETSIEVE_BACKGROUND` (`dark` or
`light`) or from `COLORFGBG`, and defaults to dark; both are resolved from the
environment rather than by querying the terminal, which would otherwise block
the first frame. `NO_COLOR` and `TERM=dumb` are honoured, and `NETSIEVE_ASCII=1`
switches to a plain-ASCII border set for terminals or fonts that cannot render
box-drawing characters. The UI tokens are documented in
[`docs/color-palette.md`](./docs/color-palette.md).
