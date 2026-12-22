# Moni E2E Test Infrastructure (`TEST_INFRA.md`)

> Opaque-box, requirement-driven 4-tier E2E test harness for **Moni** (`ltjjsyl/moni`), derived strictly from `.agents/teamwork/ORIGINAL_REQUEST.md` and the frozen public contracts in `PROJECT.md`.

## 1. Verified Runtime & Tooling Environment
- **Python (`python3`)**: `Python 3.12.16` (`/opt/pyenv/shims/python3` -> `/opt/pyenv/versions/3.12.16/bin/python3`) with `playwright 1.65.2`, `cryptography 50.0.2`, `pillow 13.0.0`, `urllib3 2.8.0` installed in `/opt/pyenv/versions/3.12.16/lib/python3.12/site-packages`.
- **Test Runner (`pytest`)**: `pytest 9.2.0` installed via pipx at `/opt/pipx/bin/pytest` (`/opt/pipx/venvs/pytest`, Python 3.12.3, on `PATH`).
  - `tests/e2e/pytest.ini` configures `pythonpath = . /opt/pyenv/versions/3.12.16/lib/python3.12/site-packages` so `pytest -c tests/e2e/pytest.ini ...` works out of the box with zero extra environment variables AND imports `playwright 1.65.2` cleanly.
  - Bare `python3 -m pytest` requires `PYTHONPATH=/opt/pipx/venvs/pytest/lib/python3.12/site-packages`.
- **Standard-Library-Only Harness Policy**: `requests`, `httpx`, `pytest-playwright`, `pytest-timeout`, and `pytest-xdist` are NOT installed; all HTTP/REST/SSE/webhook/SSH/process/security helpers use Python 3.12 standard library only, and Playwright is managed directly via `playwright.sync_api.sync_playwright()`.
- **Browser Automation**: Playwright `1.65.2` with `PLAYWRIGHT_BROWSERS_PATH=/opt/ms-playwright`, bundled Chromium (`/opt/ms-playwright/chromium-1255/chrome-linux64/chrome`), system fallback `CHROME_EXECUTABLE=/usr/bin/google-chrome` (`Google Chrome 158.0.8127.36`), launch args `["--no-sandbox", "--disable-dev-shm-usage"]`, `@2x` DPR support, and 37 installed CJK fonts (`Noto Sans CJK SC`, `Noto Serif CJK SC`, `WenQuanYi Zen Hei`).
- **Real SSH Daemon**: Non-root `/usr/sbin/sshd` (`OpenSSH_9.6p1 Ubuntu-3ubuntu13.20`) bound exclusively to `127.0.0.1:<ephemeral_port>` with `UsePAM no`, `StrictModes no`, `UseDNS no`, `MaxSessions 64`, ephemeral Ed25519 host/client keys, and isolated `AuthorizedKeysFile` (zero touch to user `~/.ssh/`).
- **Mock SSH Server Farm**: Compiled Go binary `bin/mockssh` (`--control-listen 127.0.0.1:0 --control-port-file <path>`) providing real `golang.org/x/crypto/ssh` listeners with deterministic metric/fault injection.
- **Target Application**: Compiled Go binary `bin/moni` (`--listen 127.0.0.1:0 --port-file <path> --data-dir <tmp> --ssh-config <tmp>`).
- **Loopback Access**: Direct access to `127.0.0.1` is explicitly permitted; tests NEVER make external internet calls.

## 2. Directory Layout (`tests/e2e/`)
- `tests/e2e/pytest.ini` — Pytest configuration, `pythonpath`, and strict markers (`selftest`, `tier1`, `tier2`, `tier3`, `tier4`)
- `tests/e2e/conftest.py` — Session/function fixtures (`moni_bin`, `mockssh_bin`, `isolated_data_dir`, `mockssh_farm`, `sshd_server`, `webhook_receiver`, `moni_server`, `moni_server_factory`, `api_client`, `playwright_browser`, `browser_context`, `moni_page`)
- `tests/e2e/helpers/` — Pure-stdlib process runners (`moni_process.py`), REST/SSE API client (`api_client.py`), non-root `sshd` fixture launcher (`sshd_fixture.py`), loopback HTTP webhook server (`webhook_server.py`), Playwright UI helpers & security/secret-leak scanner (`ui_and_security.py`)
- `tests/e2e/test_harness_selftest.py` — Standalone harness self-tests (`-m selftest`) that run live without `bin/moni` / `bin/mockssh`
- `tests/e2e/test_tier1_*.py` — **Tier 1 (`-m tier1`)**: Isolated feature coverage across all 8 major areas (`M1–M5`, `P1–P8`, `T1–T6`, `A1–A6`, `Q1–Q3`, `H1–H4`, `S1–S4`, `LIC1–8`), `>=5` tests per major area
- `tests/e2e/test_tier2_*.py` — **Tier 2 (`-m tier2`)**: Boundary, edge, error, security, and resilience corner cases (`EC1–EC7`, `P8`, `H3`, `Q3`, `A1/A3/A5`, `S3/S4/AC5`, `NFR2`)
- `tests/e2e/test_tier3_*.py` — **Tier 3 (`-m tier3`)**: Cross-feature pairwise and multi-module combinations
- `tests/e2e/test_tier4_*.py` — **Tier 4 (`-m tier4`)**: 5 complete real-world end-to-end application scenarios (AC1 real `sshd` onboarding, ML GPU training watch, 6-host Prod Ops fault isolation, AC2 laptop commute soak, AC5 security/privacy/portability audit)

## 3. Canonical Invocation Commands

### Before `bin/moni` and `bin/mockssh` exist (Track Verification)
```bash
# Syntax check all test & helper modules
python3 -m py_compile $(find tests/e2e -name '*.py')

# Verify clean pytest collection & tier markers (primary)
pytest -c tests/e2e/pytest.ini --collect-only tests/e2e

# Run live harness self-tests (sshd, webhook, secret scanner, process/API/SSE, Playwright Chromium)
pytest -c tests/e2e/pytest.ini -m selftest -v tests/e2e

# Alternative invocation using pyenv python3 directly
PYTHONPATH=/opt/pipx/venvs/pytest/lib/python3.12/site-packages python3 -m pytest -c tests/e2e/pytest.ini -m selftest -v tests/e2e
```

### Against Compiled `bin/moni` and `bin/mockssh` (Final Milestone M5)
```bash
# Binary paths default to ./bin/moni and ./bin/mockssh (overrideable via MONI_BIN / MOCKSSH_BIN)
pytest -c tests/e2e/pytest.ini -m tier1 -v tests/e2e
pytest -c tests/e2e/pytest.ini -m tier2 -v tests/e2e
pytest -c tests/e2e/pytest.ini -m tier3 -v tests/e2e
pytest -c tests/e2e/pytest.ini -m tier4 -v tests/e2e

# Full E2E suite
pytest -c tests/e2e/pytest.ini -m "tier1 or tier2 or tier3 or tier4" -v tests/e2e
```

## 4. Environment Variables
- `MONI_BIN`: Path to compiled `moni` binary (default: `<repo_root>/bin/moni`)
- `MOCKSSH_BIN`: Path to compiled `mockssh` binary (default: `<repo_root>/bin/mockssh`)
- `MONI_WEB_DIR`: Optional `--web-dir` override when testing unembedded frontend builds
- `PLAYWRIGHT_BROWSERS_PATH`: Path to Playwright browser cache (default: `/opt/ms-playwright`)
- `CHROME_EXECUTABLE`: Optional Chromium/Chrome binary fallback (default: `/usr/bin/google-chrome`)
- `PLAYWRIGHT_HEADLESS`: `"1"` (default) or `"0"`
- `MONI_E2E_TIMEOUT_SCALE`: Float multiplier (default `"1.0"`) for polling/wait timeouts

## 5. Minimum Coverage Thresholds
- **Harness Self-Test (`-m selftest`)**: `>= 8` live verification tests passing independently of `bin/moni`
- **Tier 1 (`-m tier1`)**: `>= 45` isolated feature tests (`>= 5` per major feature area across all 8 areas)
- **Tier 2 (`-m tier2`)**: `>= 18` boundary/error/security/resilience tests covering `EC1–EC7`, `P8`, `H3`, `Q3`, `A1/A3/A5`, `S3/S4/AC5`, `NFR2`
- **Tier 3 (`-m tier3`)**: `>= 6` cross-feature combination tests
- **Tier 4 (`-m tier4`)**: `>= 5` complete real-world end-to-end application scenarios
