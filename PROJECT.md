# Project: Moni

> Lightweight, agentless macOS menu-bar remote server & background task monitor (`ltjjsyl/moni`).
> Derived strictly from `.agents/teamwork/ORIGINAL_REQUEST.md`.

## Architecture

### Core Stack
- **Backend Engine (`cmd/moni`, `internal/**`)**: Pure Go `1.24` (`CGO_ENABLED=0`), single static binary, cross-compilable to `darwin/arm64`, `darwin/amd64`, and `linux/amd64`. Uses `golang.org/x/crypto/ssh` for single-transport multiplexed SSH sessions (`NewSession()` per poll — zero auth-log spam, zero remote agent). Target footprint: `< 1%` idle CPU, `15–25 MB` daemon RSS (`40–80 MB` combined with macOS WebView at 3–5 hosts).
- **Frontend UI (`web/**`)**: React 19 + TypeScript + Vite + Tailwind CSS, compiled to static assets and embedded into `cmd/moni` via `//go:embed` (`internal/webui/dist`) AND optionally overrideable via `--web-dir`. Served on `127.0.0.1` with dual render modes:
  - **Default Browser / Preview Mode (`http://127.0.0.1:<port>/`)**: Authentic macOS top Menu Bar (`28px`) with live Status Item (`M1–M3`), left-click Popover (`396px × <=640px` internal scroll), right-click 5-item Quick Menu (`M4`), top-right clickable macOS Notification Toast stack (`A4`), Onboarding Wizard (`H4`), Log Tail Viewer (`T4`), Settings Sheet (`§2.7`), and Free/Pro License Switcher (`§5`).
  - **Native macOS WebView Mode (`?mode=native`)**: Hides simulated menu bar strip so `WKWebView` fills `NSPopover` edge-to-edge while Swift handles native AppKit surfaces.
- **Native macOS Shell (`macos/**`)**: SwiftPM 5.9+ AppKit wrapper (`NSStatusItem`, `NSPopover`, `NSMenu`, `LSUIElement` Hide Dock, `UNUserNotificationCenter`, `NSWorkspace` sleep/wake, `NWPathMonitor`, `IOPSCopyPowerSourcesInfo` battery status, Keychain master key bridge, `Terminal.app`/`iTerm2` launcher, and `macos/scripts/build-app.sh`).
- **Storage & Security**:
  - `config.json` (`0600` in `0700` data dir): atomic JSON persistence; contains ONLY opaque `credential_id` references — **NEVER** plaintext passwords, private keys, passphrases, or webhook secrets.
  - `vault.enc` (`0600`): AES-256-GCM authenticated ciphertext (fresh 96-bit nonce per write, AAD bound to envelope version & key provider) with `keychain`, `passphrase` (scrypt), and `keyfile` (`0600` `vault.key` excluded from exports) providers.
  - Bounded in-memory ring buffers (`internal/store`) for trend history (30m–24h), task completion history, alert events, and diagnostic logs, flushed atomically with zero unbounded memory growth.
- **Real SSH Test Server Farm (`cmd/mockssh`)**: In-process `golang.org/x/crypto/ssh` server farm with HTTP control API for deterministic GPU/Docker/auth-failure/hostkey-mismatch/permission-denied/timeout/CPU-spike E2E scenarios, paired with real non-root `/usr/sbin/sshd` loopback tests.

### Explicit Non-Goals (Hard Boundaries)
- **NG1**: No full embedded interactive SSH terminal emulator (Q1 launches system terminal / copies SSH command).
- **NG2**: No heavy enterprise SRE long-term historical dashboard (trends capped at 30m–24h).
- **NG3**: No mandatory remote monitoring daemon/agent installed on monitored hosts.
- **NG4**: No Phase 1 multi-user collaboration, cloud account sync, or mobile app.

---

## Code Layout & Exclusive Milestone Ownership

| Path / Directory | Owner Milestone | Purpose |
|------------------|-----------------|---------|
| `.gitignore`, `go.mod`, `go.sum` | M1 | Repo ignore rules (MUST exclude `.agents/`), Go module deps (`golang.org/x/crypto`, `golang.org/x/sys`) |
| `internal/model/**` | M1 | Canonical shared domain types, DTOs, error codes, enums |
| `internal/config/**` | M1 | Config schema, defaults, validation, atomic JSON load/save, redacted export/import |
| `internal/vault/**` | M1 | AES-256-GCM encrypted credential store (`0600`), keyfile/passphrase/keychain providers |
| `internal/store/**` | M1 | Bounded ring buffers (trends, task history, alert history, diagnostic logs) + atomic flush |
| `internal/sshconfig/**` | M1 | `~/.ssh/config` parser (`Include`, `Host` inheritance, `HostName`, `Port`, `User`, `IdentityFile`) |
| `internal/licensing/**` | M1 | Free vs Pro entitlement matrix & limit enforcement |
| `internal/sshpool/**` | M2 | Persistent multiplexed `*ssh.Client` pool, keepalive, backoff, TOFU/strict known_hosts, typed H3 errors, `LimitedTailBuffer` |
| `internal/prober/**` | M2 | Single-round-trip POSIX/Linux + Darwin probe script, parsers, local host prober (`local_linux.go`, `local_darwin.go`) |
| `internal/tasks/**` | M2 | 4-source task evaluators, 5-state machine, progress parser, bounded read-only log tail, retention/history |
| `internal/actions/**` | M2 | Built-in actions (Q1), custom quick commands (Q2), POSIX shell quoting, backend-enforced Q3 confirmation guardrail |
| `cmd/mockssh/**` | M2 | Real `golang.org/x/crypto/ssh` multi-host test server farm + HTTP scenario control API |
| `internal/alerts/**` | M3 | Sustained-duration rules, task alerts, cooldown, recovery, per-item mute, DND/quiet hours, rich context, Webhook sender |
| `internal/scheduler/**` | M3 | Per-host isolated workers (`inFlight` guard), stale-cache invariant, sleep/wake grace, local offline pause, battery & popover cadence |
| `internal/api/**` | M3 | Loopback REST + SSE server, Origin/Host guard, zero-secret serialization, sanitized diagnostic log export |
| `internal/webui/**` | M3 (stub) / M5 (sync dist) | `//go:embed` static asset holder (`dist/`) |
| `cmd/moni/**` | M3 | Main daemon/server entrypoint (`--listen`, `--data-dir`, `--ssh-config`, `--web-dir`, `--vault-key-mode`, `--version`) |
| `web/**` | M4 | React 19 + TypeScript + Vite + Tailwind macOS Menu Bar + Popover + Onboarding + Tasks + Logs + Alerts + Settings UI |
| `macos/**` | M4 | Native macOS SwiftPM 5.9+ MenuBar/WKWebView/Keychain/Notification wrapper & `build-app.sh` |
| `Makefile`, `README.md` | M4 (init) / M5 (final docs/screenshots) | Unified build, test, darwin cross-compile, E2E, screenshot targets & documentation |
| `TEST_INFRA.md`, `TEST_READY.md`, `tests/e2e/**` | E2E Testing Track | Opaque-box 4-tier E2E test harness & suite (Python `pytest` + Playwright + real `moni` + `mockssh` + `sshd`) |
| `docs/screenshots/**` | M5 (Final Milestone) | High-DPI (`@2x`) Playwright verification screenshots proving full PRD compliance |

---

## Feature Inventory

Every requirement from `ORIGINAL_REQUEST.md` is assigned to a milestone (zero unassigned items).

| # | ID | Feature | Priority | Milestone(s) | Source |
|---|----|---------|----------|--------------|--------|
| 1 | M1 | Menu bar presence & display modes (`icon_only`, `icon_metric`, `icon_running_tasks`) | P0 | M1, M3, M4 | PRD §2.1 L32 |
| 2 | M2 | Global visual status badges (`all_normal`, `warning`, `error_offline`, `tasks_running`, `paused_muted`) with precedence | P0 | M3, M4 | PRD §2.1 L33 |
| 3 | M3 | Compact/notch menu bar formatting (`%` toggle, compact numbers, multi-host aggregate/rotate) | P1 | M1, M3, M4 | PRD §2.1 L34 |
| 4 | M4 | Left-click popover toggle; Right-click 5-item quick menu (Refresh, Pause 1h/Resume, Mute, Preferences, Quit) | P0 | M3, M4 | PRD §2.1 L35 |
| 5 | M5 | Optional Hide Dock icon toggle (`hide_dock_icon` pref + macOS `LSUIElement`) | P0 | M1, M4 | PRD §2.1 L36 |
| 6 | P1 | Popover top global bar (online/offline counts, running tasks, last refresh, refresh btn, DND, settings) | P0 | M3, M4 | PRD §2.2 L41 |
| 7 | P2 | Host card list: expand/collapse, drag-and-drop reorder (persisted), pin/unpin to top | P0 | M1, M3, M4 | PRD §2.2 L42 |
| 8 | P3 | Base metrics: CPU%, Mem (used/total/%), Swap%, Load (1/5/15m), Disk + mountpoint switcher, Uptime | P0 | M2, M4 | PRD §2.2 L43 |
| 9 | P4 | Network ↑/↓ rates & lightweight CPU/Mem mini sparklines (15m–1h view) | P1 | M1, M2, M3, M4 | PRD §2.2 L44 |
| 10 | P5 | GPU metrics (VRAM, util%, temp, power) auto-shown when present, silently hidden when absent | P1 | M2, M4 | PRD §2.2 L45 |
| 11 | P6 | Docker container summary (running/stopped/abnormal) & expandable container list | P1 | M2, M4 | PRD §2.2 L46 |
| 12 | P7 | Tag grouping & keyword search filter (prominent when >5 hosts or tags exist) | P1 | M1, M4 | PRD §2.2 L47 |
| 13 | P8 | Data state feedback (`fetching`, `cached`+age, `auth_failed`, `timeout`, `unreachable`) — NEVER zero metrics on failure | P0 | M2, M3, M4 | PRD §2.2 L48 |
| 14 | T1 | 4 background task sources (`process`, `docker`, `rule` lockfile/log-marker/status-file, `probe` custom command) | P0/P1 | M2, M3, M4 | PRD §2.3 L53–58 |
| 15 | T2 | 5 unified task states (`running`, `succeeded`, `failed`, `timed_out`, `unreachable`) | P0 | M2, M4 | PRD §2.3 L59 |
| 16 | T3 | Task card (name, host, state, elapsed, output summary) + progress bar parser (`%`, `X/Y`, `progress=N`) | P0/P1 | M2, M4 | PRD §2.3 L60 |
| 17 | T4 | Read-only log tail preview (50–200 lines), 1-click Copy, Refresh, truncation banner | P1 | M2, M3, M4 | PRD §2.3 L61 |
| 18 | T5 | Finished task retention (configurable duration or manual Acknowledge/Clear) & completion history | P1 | M1, M2, M3, M4 | PRD §2.3 L62 |
| 19 | T6 | 1-click "Add to Task Monitor" beside live running processes & Docker containers | P1 | M3, M4 | PRD §2.3 L63 |
| 20 | A1 | Host offline/recovery & sustained-duration CPU/Mem/Disk threshold alerts (spike resistant) | P0 | M3, M4 | PRD §2.4 L68 |
| 21 | A2 | Task alerts: abnormal, succeeded, failed, overtime (`elapsed > expected_duration_sec`) | P0 | M3, M4 | PRD §2.4 L69 |
| 22 | A3 | Anti-spam: alert cooldown (default 15m), recovery toggle, per-host & per-task mute | P0 | M3, M4 | PRD §2.4 L70 |
| 23 | A4 | Clickable notifications focusing exact host/task + rich contextual copy (never generic error) | P1 | M3, M4 | PRD §2.4 L71 |
| 24 | A5 | Do-Not-Disturb: global pause + scheduled quiet hours (with overnight wrap e.g. 23:00–08:00) | P1 | M3, M4 | PRD §2.4 L72 |
| 25 | A6 | Optional Webhook alert forwarding for high-priority alerts + encrypted secret + test button | P2 | M1, M3, M4 | PRD §2.4 L73 |
| 26 | Q1 | Built-in quick actions: copy address/SSH cmd, open default terminal launcher, pause/resume host | P0 | M2, M3, M4 | PRD §2.5 L78 |
| 27 | Q2 | Custom quick commands per host/tag-group (name, command, timeout, showOutput, isReadOnly) | P1 | M2, M3, M4 | PRD §2.5 L79 |
| 28 | Q3 | Safety guardrail: confirmation toggle (default ON for non-read-only), modal shows target host name, backend enforced | P1 | M2, M3, M4 | PRD §2.5 L80 |
| 29 | H1 | Auto-scan `~/.ssh/config` + candidate list + connectivity test + 1-click import | P0 | M1, M3, M4 | PRD §2.6 L85 |
| 30 | H2 | Manual Host CRUD (add/edit/duplicate/disable/delete; alias, host, port, user, tags, interval, module toggles) | P0 | M1, M3, M4 | PRD §2.6 L86 |
| 31 | H3 | Auth compatibility (agent/keyfile/password in encrypted vault) + readable error causes (timeout/hostkey/perms/auth) | P0 | M1, M2, M4 | PRD §2.6 L87 |
| 32 | H4 | 3-step first-launch onboarding wizard (<2 min to live data: import/add → connectivity+capability detect → alerts) | P0 | M3, M4 | PRD §2.6 L88 |
| 33 | S1 | General prefs: launch at login, theme (system/light/dark), i18n (简体中文/English), units (℃/℉, GB/GiB) | P0 | M1, M4 | PRD §2.7 L92 |
| 34 | S2 | Refresh strategy: presets (5s/15s/30s/60s/manual), per-host override, battery downclock, popover open/close cadence | P0/P1 | M1, M3, M4 | PRD §2.7 L93 |
| 35 | S3 | Trend retention (30m–24h) & redacted Config Import/Export (zero secrets exported) | P1 | M1, M3, M4 | PRD §2.7 L94 |
| 36 | S4 | Sanitized Diagnostic Log Export with explicit pre-export privacy notice | P1 | M1, M3, M4 | PRD §4 L116 |
| 37 | EC1 | Laptop sleep/wake: pause probing/alerts on sleep; 15–30s grace window after wake | P0 | M3, M4 | PRD §3.1 L100 |
| 38 | EC2 | Network switch / VPN drop: pause offline counters + display `"本机离线/网络切换中"` banner | P0 | M3, M4 | PRD §3.2 L101 |
| 39 | EC3 | Node differences & graceful degradation: hide absent GPU, mark missing Docker unsupported, keep base metrics | P0 | M2, M4 | PRD §3.3 L102 |
| 40 | EC4 | Permission denied isolation: module-scoped Docker/log warning while host remains online/green | P0 | M2, M4 | PRD §3.4 L103 |
| 41 | EC5 | Command timeouts & huge output tail truncation (`"仅展示最新部分"`) | P0 | M2, M4 | PRD §3.5 L104 |
| 42 | EC6 | Single-host failure isolation: independent concurrent per-host pollers | P0 | M2, M3 | PRD §3.6 L105 |
| 43 | EC7 | Multi-host & small-screen fit: bounded popover max-height + scroll + text ellipsis & hover tooltip | P0 | M4 | PRD §3.7 L106 |
| 44 | NFR1–6 | Lightweight (<1% CPU, 40–80MB RSS), multiplexed zero-agent SSH, instant cached popover, encrypted vault, darwin cross-compile | P0 | M1, M2, M3, M4, M5 | PRD §4 L110–116 |
| 45 | LIC1–8 | Free vs Pro commercial feature gating (8-row matrix + Settings tier activation/switcher) | P0/P1 | M1, M3, M4 | PRD §5 L118–131 |
| 46 | MAC1 | Native macOS SwiftPM shell (`macos/`) + verified `GOOS=darwin` arm64/amd64 cross-compile | P0 | M4, M5 | PRD §4 L115 |
| 47 | AC1–5 | Pre-launch acceptance verification, 20-state `@2x` screenshots on `127.0.0.1`, secret-leak audit, clean GitHub push | P0 | M5, E2E | PRD L4, L134–140 |

---

## Milestones

| # | Name | Scope | Dependencies | Status |
|---|------|-------|--------------|--------|
| M1 | Foundations, Vault & Config | `.gitignore`, `go.mod`, `internal/model`, `internal/config`, `internal/vault`, `internal/store`, `internal/sshconfig`, `internal/licensing` | none | IN_PROGRESS (`54ba9c0ebdbcae6d0a0809553a5e0dea`) |
| M2 | SSH Pool, Prober, Tasks, Actions & MockSSH | `internal/sshpool`, `internal/prober`, `internal/tasks`, `internal/actions`, `cmd/mockssh` + real `sshd` integration tests | M1 | PLANNED |
| M3 | Alerts, Resilience Scheduler & Loopback API | `internal/alerts`, `internal/scheduler`, `internal/api`, `internal/webui` (stub), `cmd/moni` | M2 | PLANNED |
| M4 | Web UI, macOS Swift Wrapper & Build Tooling | `web/**`, `macos/**`, `Makefile`, `README.md` | M1 (frozen API contract) | IN_PROGRESS (`aa0689d79a5fc8c74aa365e41a509fc4`) |
| M5 | Final Milestone: E2E Tiers 1–4, Tier 5 Hardening, Screenshots & Push | Embed `web/dist`, pass 100% E2E Tiers 1–4, Tier 5 adversarial hardening, capture & verify `@2x` screenshots, darwin cross-compile, secret/RSS audit, clean push to `ltjjsyl/moni` | M3, M4, E2E (`TEST_READY.md`) | PLANNED |
| E2E | E2E Testing Track (Parallel) | `TEST_INFRA.md`, opaque-box `tests/e2e/**` (Tiers 1–4 covering all features), publish `TEST_READY.md` | none | IN_PROGRESS (`78e827ebbcd55dc045ae105b92d37334`) |

---

## Interface Contracts

### 1. CLI Entrypoints
- **`moni` (`cmd/moni`)**:
  - `--listen` (default `127.0.0.1:18492`): HTTP/SSE loopback bind address (supports `:0` with `--port-file <path>` for tests).
  - `--data-dir` (default `~/.config/moni`): config, `vault.enc`, `known_hosts`, persisted ring state.
  - `--ssh-config` (default `~/.ssh/config`, also env `MONI_SSH_CONFIG_PATH`): SSH config discovery path.
  - `--web-dir` (optional): serve frontend assets from directory instead of embedded `dist/`.
  - `--demo-seed` (optional bool, default `false`): optional demo fixture mode (tests always use real hosts/mockssh, NOT fake data).
  - `--version`: print version & exit 0.
- **`mockssh` (`cmd/mockssh`)**:
  - `--control-listen` (default `127.0.0.1:0`, supports `--control-port-file <path>`): HTTP JSON control plane for E2E tests.
  - Supports spawning multiple real `golang.org/x/crypto/ssh` listeners dynamically via `POST /nodes` (configuring `username`, `password`, `authorized_key`, `profile` metrics for CPU/RAM/Swap/Load/Uptime/Disks/Net/Processes/GPU/Docker/Logs/CustomCommands, fault injection: `hang_ms`, `auth_fail`, `rotate_host_key`, `docker_permission_denied`, `gpu_absent`, `offline`), updating live node state via `PATCH /nodes/:name`, and querying telemetry (`auth_handshakes`, `exec_sessions`, `commands_executed`) via `GET /nodes/:name/stats`.

### 2. Core JSON Domain Models (`internal/model` & `web/src/types/api.ts`)
- **HostConfig**:
  ```json
  {
    "id": "host_1",
    "alias": "prod-web-01",
    "kind": "ssh", // "local" | "ssh"
    "hostname": "127.0.0.1",
    "port": 2222,
    "username": "deploy",
    "auth_method": "auto", // "auto" | "agent" | "key_file" | "key_inline" | "password"
    "key_path": "/path/to/id_ed25519",
    "credential_id": "cred_xxx", // NEVER returned as raw secret; API adds has_password, has_passphrase, has_private_key
    "host_key_policy": "tofu", // "tofu" | "strict"
    "tags": ["云端", "prod"],
    "pinned": false,
    "sort_order": 0,
    "enabled": true,
    "paused": false,
    "muted": false,
    "refresh_interval_sec": 0, // 0 = inherit global
    "watched_mounts": ["/"],
    "selected_mount": "/",
    "modules": { "disk": true, "network": true, "gpu": true, "docker": true }
  }
  ```
- **HostRuntimeState** (strictly separates `status` from `last_snapshot` — NEVER zeroes `last_snapshot` on failure!):
  ```json
  {
    "host_id": "host_1",
    "status": "online", // "online" | "fetching" | "cached" | "auth_failed" | "timeout" | "unreachable" | "paused" | "local_offline" | "sleep_grace"
    "fetching": false,
    "last_good_at": "2026-12-21T16:00:00Z",
    "last_attempt_at": "2026-12-21T16:00:00Z",
    "error": null, // { "code": "ERR_AUTH_FAILED", "message_zh": "...", "message_en": "...", "hint_zh": "...", "hint_en": "..." }
    "last_snapshot": {
      "collected_at": "2026-12-21T16:00:00Z",
      "os": "Linux 6.8.0 x86_64",
      "cpu_percent": 34.2,
      "cpu_cores": 8,
      "memory": { "used_bytes": 4294967296, "total_bytes": 17179869184, "percent": 25.0 },
      "swap": { "used_bytes": 0, "total_bytes": 4294967296, "percent": 0.0 },
      "load": { "load1": 0.82, "load5": 0.65, "load15": 0.51 },
      "uptime_sec": 1221720,
      "disks": [{ "mount": "/", "filesystem": "/dev/sda1", "used_bytes": 21474836480, "total_bytes": 107374182400, "percent": 20.0 }],
      "network": { "rx_bytes_per_sec": 125000, "tx_bytes_per_sec": 48000 },
      "gpu": { "state": "ok", "devices": [{ "index": 0, "name": "RTX 4090", "util_percent": 72, "vram_used_mb": 14200, "vram_total_mb": 24576, "temp_c": 68, "power_w": 295, "power_limit_w": 450 }] },
      "docker": { "state": "ok", "error_zh": "", "error_en": "", "running": 3, "stopped": 1, "abnormal": 0, "containers": [{ "id": "abc", "name": "nginx", "image": "nginx:1.27", "state": "running", "status": "Up 3 days (healthy)", "running_for": "3 days", "abnormal": false }] },
      "processes": [{ "pid": 1234, "cpu_percent": 18.5, "mem_percent": 4.2, "elapsed_sec": 3600, "comm": "python3", "args": "python3 train.py" }]
    }
  }
  ```
  *(Note: `gpu.state` in `"ok" | "unsupported" | "error" | "disabled"`; `docker.state` in `"ok" | "unsupported" | "permission_denied" | "daemon_stopped" | "error" | "disabled"`.)*
- **TaskConfig & TaskRuntimeState**:
  - `source_type`: `"process" | "docker" | "rule" | "probe"`
  - `state`: `"running" | "succeeded" | "failed" | "timed_out" | "unreachable"`
  - Fields: `id`, `name`, `host_id`, `source_type`, `match_pattern`, `container_name`, `lock_file`, `log_path`, `done_marker`, `fail_marker`, `status_file`, `probe_command`, `expected_duration_sec`, `retention_sec`, `muted`, `enabled`.
  - Runtime: `state`, `started_at`, `ended_at`, `elapsed_sec`, `cpu_percent`, `mem_percent`, `summary`, `progress_percent` (nullable float), `progress_label`, `dismissed`, `last_checked_at`.
- **AlertRuleConfig & AlertEvent**:
  - Global + per-rule settings: `host_offline_enabled`, `cpu_threshold` (default 85), `mem_threshold` (default 90), `disk_threshold` (default 90), `sustained_duration_sec` (default 60), `cooldown_sec` (default 900), `recovery_enabled` (default true), `task_abnormal_enabled`, `task_complete_enabled`, `task_fail_enabled`, `task_overtime_enabled`, `dnd_enabled`, `quiet_hours_enabled`, `quiet_start` (`"23:00"`), `quiet_end` (`"08:00"`), `webhook_enabled`, `webhook_url`, `has_webhook_secret`.
  - `AlertEvent`: `id`, `timestamp`, `severity` (`info|warning|critical`), `category` (`host_offline|host_recovery|cpu|memory|disk|task_abnormal|task_succeeded|task_failed|task_overtime`), `host_id`, `host_alias`, `task_id`, `task_name`, `title_zh`, `title_en`, `body_zh`, `body_en`, `suppressed_reason` (`"" | "dnd" | "quiet_hours" | "muted" | "cooldown" | "sleep_grace" | "local_offline"`), `webhook_sent`.
- **QuickActionConfig**:
  - `id`, `name`, `command`, `scope_type` (`host|tag|all`), `scope_target`, `timeout_sec` (default 15), `show_output` (bool), `is_read_only` (bool), `require_confirmation` (bool — backend defaults to `true` whenever `is_read_only == false`).
- **Preferences**:
  - `menu_bar_mode` (`"icon_only" | "icon_metric" | "icon_running_tasks"`), `menu_bar_metric` (`"max_cpu" | "max_load" | "pinned_host"`), `menu_bar_compact` (bool), `menu_bar_show_unit` (bool), `menu_bar_rotate` (bool), `menu_bar_rotate_sec` (int), `hide_dock_icon` (bool), `launch_at_login` (bool), `theme` (`"system" | "light" | "dark"`), `language` (`"zh-CN" | "en-US"`), `temp_unit` (`"C" | "F"`), `capacity_unit` (`"GB" | "GiB"`), `refresh_preset` (`"5s" | "15s" | "30s" | "60s" | "manual"`), `battery_downclock` (bool), `popover_adaptive_refresh` (bool), `history_retention_min` (int, `30`–`1440`), `wake_grace_sec` (int, `15`–`30`, default `20`), `onboarding_completed` (bool), `license_tier` (`"free" | "pro"`), `license_key_masked` (string).

### 3. REST & SSE Endpoints (`internal/api`)
All mutating routes validate loopback `Origin`/`Host`. Feature-gated Pro requests return `403` with `{"error": "PRO_REQUIRED", "feature": "<feature_key>", "message_zh": "...", "message_en": "..."}`.

| Method & Path | Description |
|---------------|-------------|
| `GET /api/health` | Liveness + version + `rss_bytes` |
| `GET /api/state` | Full cached state snapshot (`hosts`, `runtime`, `tasks`, `task_runtime`, `alerts_unread`, `system`, `menubar_summary`, `preferences`, `license`) |
| `GET /api/events` | SSE stream (`state_sync`, `host_updated`, `task_updated`, `alert_fired`, `alert_resolved`, `system_state`, `summary_updated`) |
| `POST /api/refresh` | Trigger async refresh (`{"host_id": "..."}` optional; omit for all) |
| `GET /api/ssh-config/discover` | Scan configured SSH config file -> candidate hosts list (`H1`) |
| `POST /api/hosts/test` | Test connectivity & detect capabilities (`base`, `docker`, `gpu`, `fingerprint`, typed error) (`H4`) |
| `GET /api/hosts`, `POST /api/hosts`, `PUT /api/hosts/:id`, `DELETE /api/hosts/:id`, `POST /api/hosts/:id/duplicate` | Host CRUD (`H2`) + credential ingestion into vault (write-only fields `password`, `passphrase`, `private_key`) |
| `PUT /api/hosts/order` | Persist drag-and-drop host order (`{"ids": [...]}`) (`P2`) |
| `POST /api/hosts/:id/pause`, `POST /api/hosts/:id/resume` | Pause/resume single host (`Q1`) |
| `GET /api/hosts/:id/trends?range=1h` | Bounded CPU/Mem/Net time-series points (`P4`) |
| `GET /api/hosts/:id/ssh-command` | Return copyable `ssh` command & macOS terminal launch payload (`Q1`) |
| `GET /api/tasks`, `POST /api/tasks`, `PUT /api/tasks/:id`, `DELETE /api/tasks/:id` | Background task CRUD (`T1`, `T6`) |
| `POST /api/tasks/:id/dismiss` | Acknowledge/clear finished task (`T5`) |
| `GET /api/tasks/history` | Recent task completion records (`T5`) |
| `GET /api/tasks/:id/logs?lines=100` | Read-only bounded log tail (`50–200` lines, `truncated`, permission error) (`T4`) |
| `GET /api/alerts/rules`, `PUT /api/alerts/rules` | Alert rules, cooldown, DND, quiet hours, webhook config (`A1–A6`) |
| `GET /api/alerts/events`, `POST /api/alerts/events/read` | Alert event feed (`A4`) |
| `POST /api/alerts/test-webhook` | Send test webhook payload (`A6`) |
| `GET /api/actions`, `POST /api/actions`, `PUT /api/actions/:id`, `DELETE /api/actions/:id` | Custom Quick Actions CRUD (`Q2`) |
| `POST /api/hosts/:id/actions/:actionId/run` | Execute quick action; enforces `400 CONFIRMATION_REQUIRED` if `require_confirmation && (!confirmed \|\| target_host_name != host.alias)` (`Q2–Q3`) |
| `GET /api/preferences`, `PUT /api/preferences` | Preferences + license activation/tier switch (`§2.7`, `§5`) |
| `POST /api/system/lifecycle` | Lifecycle events: `sleep`, `wake`, `network_offline`, `network_online`, `power_battery`, `power_ac`, `pause_1h`, `resume`, `quit` (`M4`, `EC1–EC2`, `S2`) |
| `POST /api/system/popover` | Popover visibility (`{"open": true|false}`) for adaptive cadence (`S2`) |
| `GET /api/config/export`, `POST /api/config/import` | Redacted JSON config export/import (`S3`) |
| `GET /api/diagnostics` | Redacted diagnostic bundle + privacy notice (`S4`) |
