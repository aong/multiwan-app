# Privacy Policy — MultiWAN Personal

**Last Updated:** December 30, 2026

MultiWAN Personal is designed to operate **100% locally** on your Windows computer.

## 1. Data Collection
**We do not collect, transmit, store, or sell any personal data.**
- No analytics or telemetry
- No crash reporting to external servers
- No user accounts, sign-in, or cloud synchronization
- No third-party VPN or remote proxy servers

## 2. Local Processing & Network Access
MultiWAN Personal performs all operations locally on `127.0.0.1`:
- **Local Proxy & Load Balancing:** Routes your local browser or application traffic directly through your own network adapters (Wi-Fi, Ethernet, USB Tethering).
- **Latency Probing:** Sends lightweight local TCP reachability probes (e.g., to `1.1.1.1:443`) solely to determine whether each network adapter is online and measure ping latency.
- **Wi-Fi Channel Analyzer:** Uses Windows `netsh wlan` locally to display nearby Wi-Fi channels and detect channel overlaps. Scan results are displayed only in your local UI and are never uploaded anywhere.

## 3. Local Storage
User preferences (routing mode, interface weights, language, and proxy bypass domains) and WebView2 runtime cache are stored strictly on your device under:
`%LOCALAPPDATA%\MultiWAN\`

## 4. Contact
If you have questions about this Privacy Policy, please open an issue on the project repository:
https://github.com/aong/multiwan-app
