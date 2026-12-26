# MultiWAN Personal

A lightweight, zero-dependency Windows GUI app written in Go for combining and managing multiple network connections (Dual Wi-Fi, USB Tethering, LAN) locally without requiring a VPN or VPS.

## Features

- **Dual-WAN Local Proxy & Auto-Failover**
  - `127.0.0.1:8888` — HTTP/HTTPS Proxy (follows selected mode; default **Smart Sticky** per root domain so login/banking/AI sites never break)
  - `127.0.0.1:8889` — **Turbo HTTP/HTTPS Proxy** (per-connection Smooth Weighted Round-Robin for IDM / multi-part downloads)
  - `127.0.0.1:1080` — **SOCKS5 Proxy** (for torrent clients and SOCKS5-capable apps)
- **3 Routing Modes**
  - **Smart Sticky:** Pins each root domain to 1 healthy interface for 30 minutes (prevents session kicks on Cloudflare/AI/banking sites) while still balancing across domains and failing over automatically.
  - **Turbo Balance:** Alternates every connection across enabled interfaces using Smooth Weighted Round-Robin (`1–10` ratio).
  - **Failover:** Uses the highest-weight interface as primary and switches to backup only when primary goes offline.
- **Auto-Sync & Health Monitoring**
  - Automatically detects IP/SSID/signal changes every 5 seconds (e.g. phone hotspot reconnects or waking from sleep) with 2-strike hysteresis to prevent false offline alerts.
- **Safe Isolated Browsing + Editable Bypass List**
  - One-click **Launch Dual-WAN Chrome / Edge** (isolated browser profile, zero impact on Windows System Proxy).
  - Optional **Windows System Proxy** toggle with 50+ curated default bypass domains (Antigravity/Google API, Claude, ChatGPT, Microsoft Store/UWP, Thai banks, LINE, Discord, Zoom) and automatic proxy restore on exit.
- **Built-in Wi-Fi Channel Analyzer**
  - Live SVG spectrum graphs for **5 GHz** and **2.4 GHz** with automatic channel conflict detection.
- **Native Windows GUI & System Tray**
  - Runs without a console window (`-H windowsgui`), minimizes to the Windows System Tray, persists settings in `config.json`, and supports Windows Startup (`--minimized`).

## Project Structure

```text
multiwan-app/
├── main.go                          # Entrypoint, HTTP API & lifecycle
├── go.mod                           # Zero external Go dependencies
└── internal/
    ├── autostart/                   # Windows HKCU Run startup registry toggle
    ├── balancer/                    # Smooth Weighted Round-Robin, Smart Sticky & health checks
    ├── config/                      # Persistent JSON config & default bypass list
    ├── launcher/                    # Standalone App Window & isolated Chrome/Edge launchers
    ├── netif/                       # IPv4 interface discovery, WLAN SSID & channel scanner
    ├── proxy/                       # HTTP/HTTPS CONNECT & SOCKS5 proxy servers
    ├── sysproxy/                    # Windows System Proxy registry & WinINet refresh
    ├── tray/                        # Native Win32 System Tray icon & menu
    └── ui/                          # Embedded Dashboard HTML & custom icons
```

## Build & Test

Requires Go 1.21+ on Windows:

```powershell
# Run all unit tests
go test -v ./...

# Build standalone Windows GUI executable (no console window)
go build -ldflags="-H windowsgui" -o multiwan.exe .
```

## Usage

1. Double-click `multiwan.exe` to open the dashboard (or run `multiwan.exe --minimized` to start silently in the System Tray).
2. Use **Launch Dual-WAN Chrome / Edge**, configure **IDM** with `127.0.0.1:8889`, or use **ZeroOmega** in your existing browser with `127.0.0.1:8888` / `8889`.
3. Close the window (`X`) to keep running in the System Tray; click **Shutdown** or right-click the tray icon to exit and restore Windows proxy settings cleanly.
