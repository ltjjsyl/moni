# Moni

> 常驻 macOS 菜单栏、零远端侵入、轻量克制的远程服务器与后台任务监控面板。
>
> A lightweight, agentless macOS menu-bar remote server & background task monitor (`ltjjsyl/moni`).

## Core Highlights

- **Menu Bar Native Experience (M1–M5)**: Lives in the macOS menu bar with configurable display modes (`icon_only`, `icon_metric`, `icon_running_tasks`), 5-state visual status badge, notch/compact abbreviations, multi-host summary rotation, left-click popover, 5-item right-click quick menu, and optional Hide Dock icon (`LSUIElement`).
- **Zero-Agent Multiplexed SSH (NFR2)**: Single static Pure-Go (`CGO_ENABLED=0`) backend using persistent multiplexed `golang.org/x/crypto/ssh` channels (`NewSession()` per poll) — no remote daemon installation and zero auth-log spam.
- **Rich Host Telemetry (P1–P8)**: CPU%, RAM/Swap, 1/5/15m Load, Disk with interactive mountpoint switcher, Uptime, Network ↑/↓ rates, lightweight CPU/RAM mini sparklines, auto-detected NVIDIA GPU metrics (VRAM/util/temp/power, silently hidden when absent), Docker container summary & list, tag grouping & keyword search, and strict **stale-cache preservation** (never zeroes metrics on failure).
- **Background Task Monitoring (T1–T6)**: Supports 4 task sources (`process`, `docker`, `rule` lockfile/log-marker/status-file, custom `probe`), 5 unified states (`running`, `succeeded`, `failed`, `timed_out`, `unreachable`), automatic progress bar parsing, bounded read-only log tail preview (`50–200` lines with truncation banner), 1-click "Watch" beside live processes/containers, and completion history.
- **Noise-Reduced Alerts & Native Notifications (A1–A6)**: Sustained-duration threshold window (spike resistant), cooldown, recovery notifications, per-host/per-task mute, clickable notifications focusing exact host/task, DND & overnight quiet hours (`23:00–08:00`), and optional HMAC-SHA256 signed Webhook forwarding.
- **Quick Actions & Q3 Safety Guardrail (Q1–Q3)**: Built-in Copy SSH / Open Terminal / Pause host, plus custom host/tag-scoped commands with backend-enforced confirmation modal highlighting target host alias.
- **Security & Resilience (EC1–EC7, NFR4)**:
  - AES-256-GCM encrypted credential vault (`vault.enc`, `0600`) — zero plaintext passwords, private keys, or webhook secrets in `config.json`, exports, or diagnostics.
  - Loopback-only HTTP/SSE server (`127.0.0.1`) with strict `Host` and `Origin` validation.
  - Laptop sleep/wake grace window (15–30s), local network offline/switching pause (`本机离线/网络切换中`), per-host worker fault isolation, and isolated Docker/log permission warnings.

## Verification Screenshots

| Light Mode (GPU + Docker + Sparklines + Stale Cache) | Dark Mode |
|---|---|
| ![Light Mode](docs/screenshots/01_hosts_gpu_docker_light.png) | ![Dark Mode](docs/screenshots/02_hosts_dark_mode.png) |

| Background Tasks & Progress Bar | Read-Only Bounded Log Viewer |
|---|---|
| ![Tasks Progress](docs/screenshots/03_tasks_progress.png) | ![Log Viewer](docs/screenshots/04_log_viewer_modal.png) |

| Q3 Safety Confirmation Guardrail | Right-Click MenuBar Quick Menu |
|---|---|
| ![Q3 Confirm](docs/screenshots/05_q3_confirm_modal.png) | ![MenuBar Context Menu](docs/screenshots/07_menubar_context_menu.png) |

| 3-Step SSH Config Onboarding Wizard | Free vs Pro License Matrix (§5) |
|---|---|
| ![Onboarding Wizard](docs/screenshots/09_onboarding_wizard.png) | ![License Matrix](docs/screenshots/08_settings_license_matrix.png) |

## Architecture

- `cmd/moni` & `internal/**`: Pure-Go `1.24` (`CGO_ENABLED=0`) backend engine (SSH pool, POSIX/Linux/macOS prober, task evaluator, alert engine, resilience scheduler, AES-256-GCM vault, loopback REST + SSE API, embedded static UI).
- `web/**`: React 19 + TypeScript + Vite + Tailwind CSS dual-mode UI (browser preview with macOS menu bar & native `?mode=native` WKWebView mode).
- `macos/**`: Native SwiftPM 5.9+ AppKit menu bar shell (`NSStatusItem`, `NSPopover`, `WKWebView`, Keychain master key bridge, `NSWorkspace` sleep/wake, `NWPathMonitor`, `UNUserNotificationCenter`) + `macos/scripts/build-app.sh`.
- `cmd/mockssh` & `tests/e2e/**`: Real `golang.org/x/crypto/ssh` multi-node test farm + non-root `/usr/sbin/sshd` + Playwright E2E test suite.

## Build & Run

```bash
# Build frontend + embed into Go binary (bin/moni & bin/mockssh)
make build

# Run locally on loopback (opens at http://127.0.0.1:18492)
./bin/moni --listen 127.0.0.1:18492 --demo-seed

# Cross-compile static macOS binaries (Apple Silicon & Intel)
make darwin

# Package native macOS Moni.app bundle (on macOS with Xcode/Swift)
./macos/scripts/build-app.sh arm64
```

## Testing

```bash
# Go unit & integration tests with race detector
go test -race ./...

# Frontend typecheck & production build
cd web && npm run build

# Full opaque-box E2E suite (real sshd + mockssh + webhook + Playwright Chromium)
pytest -c tests/e2e/pytest.ini -v tests/e2e/test_e2e_prd.py
```
