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
- **Native Windows Frameless GUI, 7 Languages & System Tray**
  - Native Win32 Frameless WebView2 window (`-H windowsgui`), Dark NOC Telemetry dashboard with live 60s Throughput/Latency/Traffic-Share charts, 7 languages (`EN / TH / JA / DE / FR / ES / PT`), `%LOCALAPPDATA%\MultiWAN` storage, and Windows Startup (`--minimized`).
- **Companion Browser Extension (`extension/`)**
  - Official Manifest V3 extension for Microsoft Edge and Google Chrome — switch between Direct / Smart Sticky / Turbo right from your main browser profile without touching Windows System Proxy, with automatic bypass sync and fail-safe revert.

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
2. **Main Browser (Recommended):** Load the companion extension from `extension/` in Edge (`edge://extensions`) or Chrome (`chrome://extensions`) with Developer Mode enabled — or install from Edge Add-ons once published.
3. **IDM / Torrent:** Configure **IDM** with `127.0.0.1:8889` (Turbo Port) or SOCKS5 apps with `127.0.0.1:1080`.
4. **MSIX Store Package:** Run `powershell -ExecutionPolicy Bypass -File packaging\msix\build-msix.ps1` to generate `dist\MultiWANPersonal_1.2.0.0_x64.msix`.
