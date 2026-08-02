# Netsieve

Netsieve is a small cross-platform terminal application that listens for
local UDP DNS traffic on 127.0.0.1:53, forwards each query through an RFC
8484 DNS-over-HTTPS endpoint, and points the active network adapter at the
local proxy.

## Build

Go 1.22 or newer is required.

~~~bash
CGO_ENABLED=0 go build -buildvcs=false -trimpath -ldflags="-s -w" \
  -o netsieve ./cmd/netsieve
~~~

Run the test suite with:

~~~bash
go test ./...
go test -race ./...
~~~

## Run

Binding port 53 and changing adapter DNS normally require an elevated shell.

~~~bash
sudo ./netsieve
sudo ./netsieve -doh https://example.com/dns-query
~~~

On Windows, start Netsieve from an Administrator terminal instead of using
sudo. Use the arrow keys or j/k to navigate, Enter to select, and q to quit.

Netsieve automatically detects the primary IPv4 adapter. It uses:

- resolvectl on Linux
- networksetup on macOS
- netsh on Windows

The DoH hostname is resolved and pinned before system DNS is redirected,
preventing the upstream HTTPS connection from recursively resolving through
the local proxy.

## DNS recovery

Normal exits, Ctrl+C, and SIGTERM restore the adapter's managed DNS
configuration. A forced termination such as SIGKILL, power loss, or a
process crash cannot run cleanup. If DNS still points to loopback afterward,
restore it manually:

~~~bash
# Linux
sudo resolvectl revert ADAPTER

# macOS
sudo networksetup -setdnsservers "NETWORK SERVICE" Empty

# Windows (Administrator terminal)
netsh interface ip set dns name="ADAPTER" dhcp
~~~

Another DNS service already bound to 127.0.0.1:53 must be stopped or
reconfigured before Netsieve can start.
