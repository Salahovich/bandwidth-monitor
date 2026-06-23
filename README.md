# Bandwidth Monitor

A small floating Windows widget that tracks how much data your home internet
connection is actually consuming, scraped live from your router so you can
verify your ISP isn't over-counting your quota.

Targets the **Huawei EchoLife HG8145V5** GPON ONT (typical WE Egypt /
TeData / Etisalat unit), but the router client is isolated behind a small
interface so other Huawei firmwares should be easy to add.

![architecture](https://img.shields.io/badge/backend-Go-blue) ![ui](https://img.shields.io/badge/ui-Electron-teal) ![storage](https://img.shields.io/badge/storage-SQLite-lightgrey)

## What it does

- Logs into the router's web admin every 30 seconds and pulls the live WAN
  byte counters from `/html/bbsp/waninfo/waninfo.asp`.
- Stores raw counter snapshots in SQLite. Deltas (and 32-bit counter wraps)
  are resolved at query time, so the history is never destructively
  rewritten.
- Exposes a small JSON API on `http://127.0.0.1:8765`.
- Ships a frameless, always-on-top Electron widget showing **Today** and
  **Last 3 hours** at the top, plus an expandable picker for yesterday /
  last 7 days / this month / last 30 days / a custom date+time range.

## Architecture

```
   ┌────────────────────────┐ HTTPS ┌─────────────────────────┐
   │ Huawei HG8145V5 ONT    │◀──────│ Go backend              │
   │ 192.168.100.1          │       │  router/  → scrape+auth │
   └────────────────────────┘       │  store/   → SQLite WAL  │
                                    │  poller/  → 30s loop    │
                                    │  api/     → :8765 JSON  │
                                    └─────────────────────────┘
                                                ▲
                                                │ fetch
                                                │
                                    ┌─────────────────────────┐
                                    │ Electron widget         │
                                    │  always-on-top, 360px   │
                                    │  per-digit odometer     │
                                    └─────────────────────────┘
```

The two processes are decoupled — the backend can run headless without the
widget, and the widget auto-detects an already-running backend before
spawning its own.

## Prerequisites

- Windows 10/11
- [Go](https://go.dev/dl/) 1.21+ (pure-Go SQLite driver, no CGO required)
- [Node.js](https://nodejs.org/) 18+ (for the Electron widget)
- A Huawei HG8145V5 router accessible at `https://192.168.100.1` (or change
  it in `backend/config.json`)

## Setup

```powershell
git clone https://github.com/Salahovich/bandwidth-monitor.git
cd bandwidth-monitor

# 1. Build the Go backend
cd backend
go build -o bandwidth-monitor.exe .

# 2. Create your config (copy the example, fill in router password)
copy config.example.json config.json
notepad config.json

# 3. Install Electron
cd ..\app
npm install
```

### `backend/config.json` reference

```json
{
  "router": {
    "base_url": "https://192.168.100.1",
    "username": "admin",
    "password": "<your-router-admin-password>",
    "insecure_skip_tls_verify": true
  },
  "poll_interval_seconds": 30,
  "api": {
    "listen_addr": "127.0.0.1:8765"
  },
  "db_path": "",
  "download_from": "rx"
}
```

| Field | Notes |
|---|---|
| `router.base_url` | LAN address of the router admin. |
| `router.password` | The password printed on the sticker (or whatever you set). |
| `router.insecure_skip_tls_verify` | The router uses a self-signed cert; leave this `true`. |
| `poll_interval_seconds` | 30 is safe for any home line up to ~1 Gbps. Lower polls miss less, but stress the router. |
| `api.listen_addr` | Where the widget connects. |
| `db_path` | Empty = `%APPDATA%\bandwidth-monitor\usage.db`. Override to pin elsewhere. |
| `download_from` | `"rx"` for the standard WAN convention (rx = download). Flip to `"tx"` if your firmware reports them swapped — verify by streaming a video and watching which counter spikes. |

## Running manually

In two terminals:

```powershell
# Terminal A — backend
cd backend
.\bandwidth-monitor.exe
```

```powershell
# Terminal B — widget
cd app
npm start
```

The backend logs each poll and the API listening address. The widget will
detect the running backend on `:8765` and skip spawning a duplicate.

### Quick sanity probe

```powershell
.\bandwidth-monitor.exe --probe
```

Logs in once, prints the current snapshot, and exits. Useful for verifying
credentials without committing to a long-running daemon.

### Hitting the API directly

```powershell
curl http://127.0.0.1:8765/api/health
curl 'http://127.0.0.1:8765/api/usage?range=today'
curl 'http://127.0.0.1:8765/api/usage?range=week'
curl 'http://127.0.0.1:8765/api/usage?from=1782162000&to=1782205200'
curl 'http://127.0.0.1:8765/api/series?bucket=hour&range=today'
```

Range shortcuts: `today`, `yesterday`, `week`, `month`, `30days`, `all`,
`custom` (with `from=&to=`).

## Auto-start at Windows login

Two scheduled tasks (one for the backend daemon, one for the widget). Open
PowerShell (no admin needed) and run:

```powershell
cd installer
.\install-autostart.ps1
```

This registers:

- **BandwidthMonitorBackend** — runs `backend\bandwidth-monitor.exe`
  hidden at logon
- **BandwidthMonitorUI** — runs the Electron widget at logon

Both restart up to 3 times if they crash, and start immediately so you
don't have to log out.

To remove:

```powershell
.\uninstall-autostart.ps1
```

## How accuracy works

- The router reports **32-bit cumulative byte counters** per WAN
  connection (PPPoE / WAN-IP / VoIP / IPTV). They reset on reboot and
  wrap at ~4 GiB.
- The poller stores raw counter values; nothing is destructively
  decremented.
- At query time, deltas between consecutive samples are computed. A
  decrease is treated as a counter wrap and adjusted by `2^32`. A router
  reboot in the middle of a delta period is misclassified as a wrap and
  over-counts by up to one wrap's worth — a known limitation tracked
  for a future fix.
- Usage between two samples that straddle a window boundary (e.g., the
  midnight tick when computing "today") is prorated linearly by time.
- Historical data **before** the daemon was running can't be
  reconstructed — the router doesn't expose history, only current
  counters. That's why auto-starting at login matters.

## Known limitations

- Tested on **Huawei EchoLife HG8145V5** with WE Egypt firmware
  (`TEDATA2`). Other Huawei firmware variants will need the
  `WANStats(...)` parser verified.
- The TX/RX labels can be swapped on certain firmwares. The
  `download_from` setting is the override.
- A router reboot mid-poll is misclassified as a wrap (see "How
  accuracy works").
- The widget is dev-build only; not yet packaged with
  `electron-builder` into a single `.exe`.

## Project layout

```
bandwidth-monitor/
├── backend/                            Go daemon
│   ├── main.go, config.go
│   ├── router/huawei.go                login + scrape waninfo.asp
│   ├── store/store.go                  samples table + wrap-aware deltas
│   ├── poller/poller.go                30s polling loop
│   ├── api/server.go                   localhost:8765 JSON API
│   └── config.example.json
├── app/                                Electron widget
│   ├── main.js, preload.js
│   ├── index.html, renderer.js, styles.css
│   └── package.json
└── installer/
    ├── install-autostart.ps1
    └── uninstall-autostart.ps1
```

## License

MIT
