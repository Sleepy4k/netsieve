## Filtering Android devices through a Windows laptop

This setup lets a phone use NetSieve as its DNS server so the same ad and
tracker blocking that works in the desktop browser also applies to mobile apps
and browsers.

**Tested on:** Windows laptop connected via Ethernet, Windows Mobile Hotspot
enabled on the laptop, phone connected to the laptop's hotspot. The phone uses
the laptop's **Ethernet IP** as its DNS server — not the hotspot adapter IP.

## Requirements

- Windows laptop connected to the internet via Ethernet
- Administrator access (required to bind port 53 and redirect DNS)
- Windows Mobile Hotspot enabled (Settings → Network & Internet → Mobile Hotspot)
- Phone connected to the laptop's hotspot

## Step 1 — find your laptop's IP

Run in PowerShell or CMD:

```
ipconfig
```

The output looks like this. Find the **Ethernet adapter** section and copy its
**IPv4 Address** — use this as the DNS IP on your phone. Do **not** use the
hotspot adapter IP (`192.168.137.1`), it will not work.

```
Windows IP Configuration

  Ethernet adapter vEthernet (WSL):        <-- ignore, internal WSL adapter
      IPv4 Address: 172.23.48.1

  Wireless LAN adapter Wi-Fi:              <-- ignore if disconnected
      Media State: Media disconnected

  Wireless LAN adapter Local Area Connection* 1:
      Media State: Media disconnected

  Ethernet adapter Ethernet:               <-- USE THIS ONE
      IPv4 Address. . . . : 192.168.1.16   <-- copy this IP  ✓
      Subnet Mask . . . . : 255.255.255.0
      Default Gateway . . : 192.168.1.1

  Wireless LAN adapter Local Area Connection* 2:
      IPv4 Address: 192.168.137.1          <-- hotspot adapter, do NOT use
```

In this example the correct IP is `192.168.1.16`.

## Step 2 — allow port 53 through Windows Firewall

Run in PowerShell as Administrator:

```powershell
New-NetFirewallRule -DisplayName "NetSieve DNS" -Direction Inbound -Protocol UDP -LocalPort 53 -Action Allow
New-NetFirewallRule -DisplayName "NetSieve DNS TCP" -Direction Inbound -Protocol TCP -LocalPort 53 -Action Allow
```

## Step 3 — start NetSieve listening on all interfaces

```
./netsieve --listen 0.0.0.0:53
```

Then run `/connect` inside the UI. The status bar should show **ACTIVE** and
the listener should show `0.0.0.0:53`.

## Step 4 — point your phone at NetSieve

On Android 13 / One UI 5:

Settings → Connections → Wi-Fi → tap the gear icon on your Wi-Fi network → **Manage network
settings** → enable **Show advanced options** → change **IP settings** to
**Static** → set **DNS 1** to your laptop's IP from step 1 (e.g.
`192.168.1.16`) → **Save** → reconnect to the network.

## Step 5 — verify

Open a browser or YouTube on your phone then navigate to `https://ads-blocker.com/testing/`. If there are no ads, blocking is working. You should also see DNS queries
arriving from your phone's IP in the NetSieve query log.

## Notes

- NetSieve must be running and connected on the laptop whenever the phone is in use.
- The phone must be on the same LAN as the laptop for DNS to route through NetSieve.
- YouTube pre-roll and mid-roll video ads are served from separate ad domains and are blocked. Sponsored video listings on the YouTube homepage are served from `youtube.com` itself and cannot be blocked at the DNS layer.
- Element hiding and pop-up suppression require a browser extension; NetSieve only blocks at the DNS level.
