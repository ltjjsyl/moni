"""Opaque-box subprocess lifecycle manager for `moni` and `mockssh` binaries.

Strictly derived from `.agents/teamwork/ORIGINAL_REQUEST.md` and `PROJECT.md` public
CLI and HTTP control contracts. Uses Python 3.12 standard library ONLY.
"""

from __future__ import annotations

import atexit
import copy
from dataclasses import dataclass, field
import http.client
import json
import os
from pathlib import Path
import re
import signal
import socket
import subprocess
import time
from typing import Any, BinaryIO, Callable, Mapping, Sequence
from urllib.parse import quote, urlparse
import weakref

_VM_RSS_RE = re.compile(r"^VmRSS:\s+(\d+)\s+kB$", re.MULTILINE)
_ACTIVE_MANAGED_PROCESSES: weakref.WeakSet[Any] = weakref.WeakSet()


def _cleanup_active_processes() -> None:
    for proc in list(_ACTIVE_MANAGED_PROCESSES):
        try:
            proc.stop()
        except Exception:
            pass


atexit.register(_cleanup_active_processes)


class BinaryNotFoundError(FileNotFoundError):
    """Raised when `MONI_BIN` or `MOCKSSH_BIN` is missing or not executable."""


class ProcessStartupError(RuntimeError):
    """Raised when a managed daemon exits prematurely or fails readiness checks."""


@dataclass(frozen=True)
class RSSReport:
    """Comparison of OS `/proc/<pid>/status` VmRSS and `GET /api/health` `rss_bytes`."""

    pid: int
    proc_rss_bytes: int
    api_rss_bytes: int | None
    delta_bytes: int | None
    proc_rss_mb: float
    api_rss_mb: float | None


def get_timeout_scale() -> float:
    """Read `MONI_E2E_TIMEOUT_SCALE` env var (default `1.0`, must be > 0)."""
    raw = os.environ.get("MONI_E2E_TIMEOUT_SCALE", "1.0").strip()
    if not raw:
        return 1.0
    try:
        value = float(raw)
    except ValueError as exc:
        raise ValueError(f"Invalid MONI_E2E_TIMEOUT_SCALE={raw!r}: must be a positive float") from exc
    if value <= 0:
        raise ValueError(f"Invalid MONI_E2E_TIMEOUT_SCALE={raw!r}: must be > 0")
    return value


def scale_timeout(seconds: float) -> float:
    """Scale *seconds* by `MONI_E2E_TIMEOUT_SCALE`, clamped to at least 0.1s."""
    return max(0.1, float(seconds) * get_timeout_scale())


def resolve_binary(
    env_var: str,
    default_rel_path: str,
    repo_root: Path,
    build_hint: str,
) -> Path:
    """Resolve and validate an executable binary path, raising `BinaryNotFoundError` if missing."""
    env_override = os.environ.get(env_var, "").strip()
    if env_override:
        candidate = Path(env_override).expanduser()
        if not candidate.is_absolute():
            candidate = (Path(repo_root) / candidate).resolve()
        else:
            candidate = candidate.resolve()
    else:
        candidate = (Path(repo_root) / default_rel_path).resolve()

    if not candidate.is_file():
        raise BinaryNotFoundError(
            f"Required binary not found at {candidate} (env {env_var}={env_override!r}). "
            f"{build_hint}"
        )
    if not os.access(candidate, os.X_OK):
        raise BinaryNotFoundError(
            f"Binary at {candidate} is not executable (env {env_var}={env_override!r}). "
            f"Run `chmod +x {candidate}` or rebuild. {build_hint}"
        )
    return candidate


def resolve_moni_bin(repo_root: Path) -> Path:
    """Resolve `MONI_BIN` or `<repo_root>/bin/moni`."""
    return resolve_binary(
        "MONI_BIN",
        "bin/moni",
        repo_root,
        "Build with `go build -o bin/moni ./cmd/moni` (or `make build`) or set MONI_BIN.",
    )


def resolve_mockssh_bin(repo_root: Path) -> Path:
    """Resolve `MOCKSSH_BIN` or `<repo_root>/bin/mockssh`."""
    return resolve_binary(
        "MOCKSSH_BIN",
        "bin/mockssh",
        repo_root,
        "Build with `go build -o bin/mockssh ./cmd/mockssh` or set MOCKSSH_BIN.",
    )


def _parse_port_text(raw_text: str) -> int | None:
    text = raw_text.strip()
    if not text:
        return None
    if ":" in text:
        text = text.rsplit(":", 1)[-1].strip()
    if not text.isdigit():
        return None
    port = int(text)
    if 1 <= port <= 65535:
        return port
    return None


def read_port_file(
    port_file: Path,
    *,
    timeout: float = 15.0,
    poll_interval: float = 0.05,
    proc: subprocess.Popen[bytes] | None = None,
    log_reader: Callable[[], str] | None = None,
) -> int:
    """Poll *port_file* until it contains a valid TCP port (bare int or `host:port`)."""
    port_file = Path(port_file)
    deadline = time.monotonic() + scale_timeout(timeout)
    last_text = ""

    while time.monotonic() < deadline:
        if proc is not None and proc.poll() is not None:
            logs = log_reader() if log_reader is not None else ""
            raise ProcessStartupError(
                f"Process exited early (returncode={proc.returncode}) before writing port file "
                f"{port_file}.\n{logs}"
            )
        if port_file.is_file():
            try:
                last_text = port_file.read_text(encoding="utf-8", errors="replace")
            except OSError:
                last_text = ""
            parsed = _parse_port_text(last_text)
            if parsed is not None:
                return parsed
        time.sleep(poll_interval)

    logs = log_reader() if log_reader is not None else ""
    raise ProcessStartupError(
        f"Timed out after {scale_timeout(timeout):.2f}s waiting for valid port in {port_file} "
        f"(last content={last_text!r}).\n{logs}"
    )


def read_proc_rss_bytes(pid: int) -> int:
    """Read `/proc/<pid>/status` and parse `VmRSS` (kB) into exact bytes (`* 1024`)."""
    status_path = Path(f"/proc/{pid}/status")
    text = status_path.read_text(encoding="utf-8", errors="replace")
    match = _VM_RSS_RE.search(text)
    if not match:
        raise ValueError(f"VmRSS field not found in {status_path}")
    return int(match.group(1)) * 1024


# Ergonomic alias
read_process_rss_bytes = read_proc_rss_bytes


def wait_for_tcp_port(
    host: str,
    port: int,
    *,
    timeout: float = 10.0,
    poll_interval: float = 0.05,
    proc: subprocess.Popen[bytes] | None = None,
    log_reader: Callable[[], str] | None = None,
) -> None:
    """Wait until TCP `(host, port)` accepts connections, failing fast if *proc* dies."""
    deadline = time.monotonic() + scale_timeout(timeout)
    last_err = ""
    while time.monotonic() < deadline:
        if proc is not None and proc.poll() is not None:
            logs = log_reader() if log_reader is not None else ""
            raise ProcessStartupError(
                f"Process exited early (returncode={proc.returncode}) before listening on "
                f"{host}:{port}.\n{logs}"
            )
        try:
            with socket.create_connection((host, port), timeout=0.5):
                return
        except OSError as exc:
            last_err = str(exc)
        time.sleep(poll_interval)

    logs = log_reader() if log_reader is not None else ""
    raise ProcessStartupError(
        f"Timed out after {scale_timeout(timeout):.2f}s waiting for TCP {host}:{port} "
        f"(last error: {last_err}).\n{logs}"
    )


def wait_for_http_health(
    host: str,
    port: int,
    path: str = "/api/health",
    *,
    timeout: float = 15.0,
    poll_interval: float = 0.1,
    proc: subprocess.Popen[bytes] | None = None,
    log_reader: Callable[[], str] | None = None,
) -> dict[str, Any]:
    """Poll `GET http://<host>:<port><path>` until HTTP 200 with a JSON object payload."""
    deadline = time.monotonic() + scale_timeout(timeout)
    last_err = ""
    while time.monotonic() < deadline:
        if proc is not None and proc.poll() is not None:
            logs = log_reader() if log_reader is not None else ""
            raise ProcessStartupError(
                f"Process exited early (returncode={proc.returncode}) before {path} became healthy.\n"
                f"{logs}"
            )
        conn: http.client.HTTPConnection | None = None
        try:
            conn = http.client.HTTPConnection(host, port, timeout=1.0)
            conn.request(
                "GET",
                path,
                headers={"Host": f"{host}:{port}", "Accept": "application/json"},
            )
            resp = conn.getresponse()
            body = resp.read()
            if resp.status == 200:
                parsed = json.loads(body.decode("utf-8", errors="replace"))
                if isinstance(parsed, dict):
                    return parsed
                last_err = f"HTTP 200 non-dict JSON: {parsed!r}"
            else:
                last_err = f"HTTP {resp.status}: {body[:200]!r}"
        except (OSError, http.client.HTTPException, json.JSONDecodeError) as exc:
            last_err = str(exc)
        finally:
            if conn is not None:
                try:
                    conn.close()
                except Exception:
                    pass
        time.sleep(poll_interval)

    logs = log_reader() if log_reader is not None else ""
    raise ProcessStartupError(
        f"Timed out after {scale_timeout(timeout):.2f}s waiting for HTTP 200 at "
        f"http://{host}:{port}{path} (last error: {last_err}).\n{logs}"
    )


def terminate_process(
    proc: subprocess.Popen[bytes],
    *,
    graceful_timeout: float = 5.0,
    kill_timeout: float = 3.0,
) -> int | None:
    """Terminate *proc* cleanly via process-group `SIGTERM`, escalating to `SIGKILL` if needed."""
    if proc.poll() is not None:
        return proc.returncode

    try:
        os.killpg(os.getpgid(proc.pid), signal.SIGTERM)
    except OSError:
        try:
            proc.terminate()
        except OSError:
            pass

    try:
        return proc.wait(timeout=scale_timeout(graceful_timeout))
    except subprocess.TimeoutExpired:
        pass

    if proc.poll() is None:
        try:
            os.killpg(os.getpgid(proc.pid), signal.SIGKILL)
        except OSError:
            try:
                proc.kill()
            except OSError:
                pass
        try:
            return proc.wait(timeout=max(0.5, kill_timeout))
        except subprocess.TimeoutExpired:
            pass

    return proc.poll()


def _read_tail_file(path: Path, max_bytes: int) -> str:
    if not path.is_file():
        return ""
    try:
        with open(path, "rb") as fh:
            fh.seek(0, os.SEEK_END)
            size = fh.tell()
            if size > max_bytes:
                fh.seek(size - max_bytes)
            else:
                fh.seek(0)
            return fh.read().decode("utf-8", errors="replace")
    except OSError:
        return ""


class MoniProcess:
    """Managed `moni` daemon process with isolated `HOME`, `--data-dir`, and `--ssh-config`."""

    def __init__(
        self,
        binary_path: Path | str,
        *,
        work_dir: Path | str,
        data_dir: Path | str | None = None,
        ssh_config_path: Path | str | None = None,
        port_file: Path | str | None = None,
        web_dir: Path | str | None = None,
        listen: str = "127.0.0.1:0",
        demo_seed: bool = False,
        extra_args: Sequence[str] = (),
        env: Mapping[str, str] | None = None,
        startup_timeout: float = 15.0,
        graceful_timeout: float = 5.0,
    ) -> None:
        self.binary_path = Path(binary_path)
        self.work_dir = Path(work_dir)
        self.work_dir.mkdir(parents=True, exist_ok=True)

        self.data_dir = Path(data_dir) if data_dir is not None else (self.work_dir / "data")
        self.ssh_config_path = (
            Path(ssh_config_path) if ssh_config_path is not None else (self.work_dir / "ssh_config")
        )
        self.port_file = Path(port_file) if port_file is not None else (self.work_dir / "moni.port")
        self.web_dir = Path(web_dir) if web_dir is not None else None
        self.listen = listen
        self.demo_seed = demo_seed
        self.extra_args = tuple(extra_args)
        self._env_overrides = dict(env) if env is not None else {}
        self.startup_timeout = startup_timeout
        self.graceful_timeout = graceful_timeout

        self.stdout_log_path = self.work_dir / "moni.stdout.log"
        self.stderr_log_path = self.work_dir / "moni.stderr.log"
        self._home_dir = self.work_dir / "home"

        self._cmd: list[str] = []
        self._proc: subprocess.Popen[bytes] | None = None
        self._stdout_fh: BinaryIO | None = None
        self._stderr_fh: BinaryIO | None = None
        self._port: int = 0
        self._initial_health: dict[str, Any] | None = None

    @property
    def port(self) -> int:
        if self._port <= 0:
            raise RuntimeError("MoniProcess has not been started yet")
        return self._port

    @property
    def base_url(self) -> str:
        return f"http://127.0.0.1:{self.port}"

    @property
    def pid(self) -> int:
        if self._proc is None:
            raise RuntimeError("MoniProcess has not been started yet")
        return self._proc.pid

    @property
    def returncode(self) -> int | None:
        return self._proc.poll() if self._proc is not None else None

    def is_running(self) -> bool:
        return self._proc is not None and self._proc.poll() is None

    def start(self) -> MoniProcess:
        """Start `moni`, wait for `--port-file` and `GET /api/health` 200 OK."""
        if self.is_running():
            return self

        self.work_dir.mkdir(parents=True, exist_ok=True)
        self._home_dir.mkdir(parents=True, exist_ok=True)
        os.chmod(self._home_dir, 0o700)

        if self.port_file.exists():
            self.port_file.unlink()
        self.port_file.parent.mkdir(parents=True, exist_ok=True)

        cmd = [
            str(self.binary_path),
            "--listen",
            self.listen,
            "--port-file",
            str(self.port_file),
            "--data-dir",
            str(self.data_dir),
            "--ssh-config",
            str(self.ssh_config_path),
        ]
        if self.web_dir is not None:
            cmd.extend(["--web-dir", str(self.web_dir)])
        if self.demo_seed:
            cmd.append("--demo-seed")
        cmd.extend(self.extra_args)
        self._cmd = cmd

        proc_env = os.environ.copy()
        proc_env["HOME"] = str(self._home_dir)
        proc_env["MONI_SSH_CONFIG_PATH"] = str(self.ssh_config_path)
        proc_env.update(self._env_overrides)

        self._stdout_fh = open(self.stdout_log_path, "ab")
        self._stderr_fh = open(self.stderr_log_path, "ab")
        try:
            self._proc = subprocess.Popen(
                cmd,
                stdout=self._stdout_fh,
                stderr=self._stderr_fh,
                env=proc_env,
                start_new_session=True,
            )
            _ACTIVE_MANAGED_PROCESSES.add(self)
            self._port = read_port_file(
                self.port_file,
                timeout=self.startup_timeout,
                proc=self._proc,
                log_reader=self.format_logs_for_error,
            )
            self._initial_health = wait_for_http_health(
                "127.0.0.1",
                self._port,
                "/api/health",
                timeout=self.startup_timeout,
                proc=self._proc,
                log_reader=self.format_logs_for_error,
            )
        except Exception:
            self.stop()
            raise

        return self

    def get_rss_bytes(self) -> int:
        """Read live `/proc/<pid>/status` VmRSS in bytes."""
        return read_proc_rss_bytes(self.pid)

    def get_health(self, timeout: float = 5.0) -> dict[str, Any]:
        """Perform `GET /api/health` and return the parsed JSON dictionary."""
        conn = http.client.HTTPConnection("127.0.0.1", self.port, timeout=scale_timeout(timeout))
        try:
            conn.request(
                "GET",
                "/api/health",
                headers={"Host": f"127.0.0.1:{self.port}", "Accept": "application/json"},
            )
            resp = conn.getresponse()
            body = resp.read()
            if resp.status != 200:
                raise RuntimeError(
                    f"GET /api/health returned HTTP {resp.status}: {body.decode('utf-8', 'replace')}"
                )
            data = json.loads(body.decode("utf-8", errors="replace"))
            if not isinstance(data, dict):
                raise ValueError(f"Expected JSON object from /api/health, got {type(data).__name__}")
            return data
        finally:
            conn.close()

    def get_rss_report(self, timeout: float = 5.0) -> RSSReport:
        """Read `/proc/<pid>/status` VmRSS and compare against `GET /api/health` `rss_bytes`."""
        health = self.get_health(timeout=timeout)
        proc_rss = self.get_rss_bytes()
        raw_api_rss = health.get("rss_bytes")
        api_rss: int | None = None
        if isinstance(raw_api_rss, (int, float)) and not isinstance(raw_api_rss, bool):
            api_rss = int(raw_api_rss)
        delta = abs(proc_rss - api_rss) if api_rss is not None else None
        return RSSReport(
            pid=self.pid,
            proc_rss_bytes=proc_rss,
            api_rss_bytes=api_rss,
            delta_bytes=delta,
            proc_rss_mb=proc_rss / (1024.0 * 1024.0),
            api_rss_mb=(api_rss / (1024.0 * 1024.0)) if api_rss is not None else None,
        )

    def wait_exit(self, timeout: float = 5.0) -> int | None:
        """Wait for the managed `moni` process to self-exit (e.g., after lifecycle `quit`)."""
        if self._proc is None:
            return None
        try:
            return self._proc.wait(timeout=scale_timeout(timeout))
        except subprocess.TimeoutExpired:
            return None

    def read_logs(self, max_bytes: int = 32768) -> tuple[str, str]:
        """Return `(stdout_tail, stderr_tail)` safely even while the daemon is running."""
        for fh in (self._stdout_fh, self._stderr_fh):
            if fh is not None:
                try:
                    fh.flush()
                except OSError:
                    pass
        return (
            _read_tail_file(self.stdout_log_path, max_bytes),
            _read_tail_file(self.stderr_log_path, max_bytes),
        )

    def format_logs_for_error(self) -> str:
        """Format command line, PID, return code, and stdout/stderr tails for diagnostics."""
        stdout_text, stderr_text = self.read_logs()
        pid_str = str(self._proc.pid) if self._proc is not None else "None"
        rc_str = str(self.returncode)
        return (
            f"[MoniProcess] cmd={self._cmd!r} pid={pid_str} returncode={rc_str}\n"
            f"--- STDOUT ({self.stdout_log_path}) ---\n{stdout_text}\n"
            f"--- STDERR ({self.stderr_log_path}) ---\n{stderr_text}"
        )

    def stop(self) -> int | None:
        """Idempotently terminate the daemon (`SIGTERM -> wait -> SIGKILL`) and close log handles."""
        rc: int | None = None
        if self._proc is not None:
            rc = terminate_process(self._proc, graceful_timeout=self.graceful_timeout)
        for attr in ("_stdout_fh", "_stderr_fh"):
            fh = getattr(self, attr, None)
            if fh is not None:
                try:
                    fh.flush()
                    fh.close()
                except OSError:
                    pass
                setattr(self, attr, None)
        return rc

    def __enter__(self) -> MoniProcess:
        if not self.is_running():
            self.start()
        return self

    def __exit__(self, *exc: object) -> None:
        self.stop()

    @staticmethod
    def run_version(binary_path: Path | str, timeout: float = 5.0) -> subprocess.CompletedProcess[str]:
        """Execute `<binary> --version` and return its completed process."""
        return subprocess.run(
            [str(binary_path), "--version"],
            capture_output=True,
            text=True,
            timeout=scale_timeout(timeout),
            check=False,
        )


@dataclass(frozen=True)
class NodeStats:
    """Telemetry reported by `mockssh` `GET /nodes/:name/stats`."""

    name: str
    auth_handshakes: int
    exec_sessions: int
    commands_executed: int
    raw: dict[str, Any] = field(default_factory=dict)


@dataclass
class MockSSHNode:
    """Descriptor for a live SSH server node spawned via `mockssh` `POST /nodes`."""

    name: str
    host: str
    port: int
    username: str
    password: str | None = None
    authorized_key: str | None = None
    host_key_fingerprint: str | None = None
    raw: dict[str, Any] = field(default_factory=dict)

    def to_host_payload(
        self,
        *,
        alias: str | None = None,
        tags: list[str] | None = None,
        auth_method: str | None = None,
        key_path: str | None = None,
        private_key: str | None = None,
        passphrase: str | None = None,
        host_key_policy: str = "tofu",
        refresh_interval_sec: int = 0,
        pinned: bool = False,
        modules: dict[str, bool] | None = None,
        watched_mounts: list[str] | None = None,
        selected_mount: str = "/",
    ) -> dict[str, Any]:
        """Build a `HostConfig` create/test payload conforming to `PROJECT.md §2`."""
        if auth_method is None:
            if private_key is not None:
                inferred_auth = "key_inline"
            elif key_path is not None:
                inferred_auth = "key_file"
            elif self.password is not None:
                inferred_auth = "password"
            else:
                inferred_auth = "auto"
        else:
            inferred_auth = auth_method

        payload: dict[str, Any] = {
            "alias": alias or self.name,
            "kind": "ssh",
            "hostname": self.host,
            "port": self.port,
            "username": self.username,
            "auth_method": inferred_auth,
            "host_key_policy": host_key_policy,
            "tags": list(tags) if tags is not None else [],
            "pinned": bool(pinned),
            "enabled": True,
            "paused": False,
            "muted": False,
            "refresh_interval_sec": int(refresh_interval_sec),
            "watched_mounts": list(watched_mounts) if watched_mounts is not None else ["/"],
            "selected_mount": selected_mount,
            "modules": dict(modules)
            if modules is not None
            else {"disk": True, "network": True, "gpu": True, "docker": True},
        }
        if key_path is not None:
            payload["key_path"] = str(key_path)
        if private_key is not None:
            payload["private_key"] = private_key
        if passphrase is not None:
            payload["passphrase"] = passphrase
        if self.password is not None and inferred_auth in ("password", "auto"):
            payload["password"] = self.password
        return payload

    def to_ssh_config_block(
        self,
        *,
        alias: str | None = None,
        identity_file: str | None = None,
    ) -> str:
        """Render an OpenSSH config `Host` block for `H1`/`H4` discovery tests."""
        lines = [
            f"Host {alias or self.name}",
            f"    HostName {self.host}",
            f"    Port {self.port}",
            f"    User {self.username}",
        ]
        if identity_file:
            lines.append(f"    IdentityFile {identity_file}")
            lines.append("    IdentitiesOnly yes")
        return "\n".join(lines) + "\n"


class MockSSHClient:
    """Pure-stdlib HTTP JSON client for the `mockssh` control plane (`PROJECT.md §1`)."""

    def __init__(self, control_url: str, *, default_timeout: float = 10.0) -> None:
        parsed = urlparse(control_url)
        if not parsed.hostname or not parsed.port:
            raise ValueError(f"Invalid mockssh control URL: {control_url!r}")
        self.control_url = control_url.rstrip("/")
        self.host = parsed.hostname
        self.port = int(parsed.port)
        self.default_timeout = default_timeout

    def _request_json(
        self,
        method: str,
        path: str,
        payload: dict[str, Any] | None = None,
        *,
        timeout: float | None = None,
    ) -> dict[str, Any]:
        eff_timeout = scale_timeout(self.default_timeout if timeout is None else timeout)
        body_bytes = json.dumps(payload).encode("utf-8") if payload is not None else b""
        headers = {
            "Host": f"{self.host}:{self.port}",
            "Accept": "application/json",
        }
        if payload is not None:
            headers["Content-Type"] = "application/json"
            headers["Content-Length"] = str(len(body_bytes))

        conn = http.client.HTTPConnection(self.host, self.port, timeout=eff_timeout)
        try:
            conn.request(method, path, body=body_bytes if body_bytes else None, headers=headers)
            resp = conn.getresponse()
            raw = resp.read()
            text = raw.decode("utf-8", errors="replace")
            if not (200 <= resp.status < 300):
                raise RuntimeError(
                    f"mockssh {method} {path} failed with HTTP {resp.status}: {text}"
                )
            if not text.strip():
                return {}
            parsed = json.loads(text)
            return parsed if isinstance(parsed, dict) else {"data": parsed}
        finally:
            conn.close()

    def create_node(self, payload: dict[str, Any]) -> MockSSHNode:
        """Spawn a real SSH listener via `POST /nodes`."""
        data = self._request_json("POST", "/nodes", payload)
        name = str(data.get("name") or payload.get("name") or "mock-node")
        host = str(data.get("host") or data.get("hostname") or "127.0.0.1")
        port_raw = data.get("port")
        if port_raw is None:
            addr = str(data.get("addr") or data.get("listen_addr") or "")
            port_raw = _parse_port_text(addr)
        if port_raw is None:
            raise ValueError(f"mockssh POST /nodes response missing port: {data!r}")
        username = str(data.get("username") or payload.get("username") or "deploy")
        password = payload.get("password")
        authorized_key = payload.get("authorized_key")
        fingerprint = data.get("host_key_fingerprint") or data.get("fingerprint")
        return MockSSHNode(
            name=name,
            host=host,
            port=int(port_raw),
            username=username,
            password=password if isinstance(password, str) else None,
            authorized_key=authorized_key if isinstance(authorized_key, str) else None,
            host_key_fingerprint=str(fingerprint) if fingerprint else None,
            raw=data,
        )

    def update_node(self, name: str, patch: dict[str, Any]) -> dict[str, Any]:
        """Update live metrics or fault flags via `PATCH /nodes/:name`."""
        return self._request_json("PATCH", f"/nodes/{quote(name, safe='')}", patch)

    def get_node_stats(self, name: str) -> NodeStats:
        """Query telemetry via `GET /nodes/:name/stats`."""
        data = self._request_json("GET", f"/nodes/{quote(name, safe='')}/stats")
        return NodeStats(
            name=name,
            auth_handshakes=int(data.get("auth_handshakes", 0)),
            exec_sessions=int(data.get("exec_sessions", 0)),
            commands_executed=int(data.get("commands_executed", 0)),
            raw=data,
        )

    def set_offline(self, name: str, offline: bool = True) -> dict[str, Any]:
        return self.update_node(name, {"offline": bool(offline)})

    def set_hang(self, name: str, hang_ms: int) -> dict[str, Any]:
        return self.update_node(name, {"hang_ms": int(hang_ms)})

    def set_auth_fail(self, name: str, auth_fail: bool = True) -> dict[str, Any]:
        return self.update_node(name, {"auth_fail": bool(auth_fail)})

    def rotate_host_key(self, name: str) -> dict[str, Any]:
        return self.update_node(name, {"rotate_host_key": True})

    def set_docker_permission_denied(self, name: str, denied: bool = True) -> dict[str, Any]:
        return self.update_node(name, {"docker_permission_denied": bool(denied)})

    def set_gpu_absent(self, name: str, absent: bool = True) -> dict[str, Any]:
        return self.update_node(name, {"gpu_absent": bool(absent)})

    def update_profile(self, name: str, profile_patch: dict[str, Any]) -> dict[str, Any]:
        return self.update_node(name, {"profile": dict(profile_patch)})


class MockSSHProcess:
    """Managed `mockssh` multi-node SSH server farm subprocess."""

    def __init__(
        self,
        binary_path: Path | str,
        *,
        work_dir: Path | str,
        control_listen: str = "127.0.0.1:0",
        control_port_file: Path | str | None = None,
        extra_args: Sequence[str] = (),
        startup_timeout: float = 15.0,
        graceful_timeout: float = 5.0,
    ) -> None:
        self.binary_path = Path(binary_path)
        self.work_dir = Path(work_dir)
        self.work_dir.mkdir(parents=True, exist_ok=True)
        self.control_listen = control_listen
        self.control_port_file = (
            Path(control_port_file)
            if control_port_file is not None
            else (self.work_dir / "mockssh.port")
        )
        self.extra_args = tuple(extra_args)
        self.startup_timeout = startup_timeout
        self.graceful_timeout = graceful_timeout

        self.stdout_log_path = self.work_dir / "mockssh.stdout.log"
        self.stderr_log_path = self.work_dir / "mockssh.stderr.log"

        self._cmd: list[str] = []
        self._proc: subprocess.Popen[bytes] | None = None
        self._stdout_fh: BinaryIO | None = None
        self._stderr_fh: BinaryIO | None = None
        self._control_port: int = 0
        self._client: MockSSHClient | None = None

    @property
    def control_port(self) -> int:
        if self._control_port <= 0:
            raise RuntimeError("MockSSHProcess has not been started yet")
        return self._control_port

    @property
    def control_url(self) -> str:
        return f"http://127.0.0.1:{self.control_port}"

    @property
    def pid(self) -> int:
        if self._proc is None:
            raise RuntimeError("MockSSHProcess has not been started yet")
        return self._proc.pid

    @property
    def client(self) -> MockSSHClient:
        if self._client is None:
            raise RuntimeError("MockSSHProcess has not been started yet")
        return self._client

    @property
    def returncode(self) -> int | None:
        return self._proc.poll() if self._proc is not None else None

    def is_running(self) -> bool:
        return self._proc is not None and self._proc.poll() is None

    def start(self) -> MockSSHProcess:
        """Start `mockssh` and wait for control port-file and TCP readiness."""
        if self.is_running():
            return self

        self.work_dir.mkdir(parents=True, exist_ok=True)
        if self.control_port_file.exists():
            self.control_port_file.unlink()
        self.control_port_file.parent.mkdir(parents=True, exist_ok=True)

        cmd = [
            str(self.binary_path),
            "--control-listen",
            self.control_listen,
            "--control-port-file",
            str(self.control_port_file),
            *self.extra_args,
        ]
        self._cmd = cmd

        self._stdout_fh = open(self.stdout_log_path, "ab")
        self._stderr_fh = open(self.stderr_log_path, "ab")
        try:
            self._proc = subprocess.Popen(
                cmd,
                stdout=self._stdout_fh,
                stderr=self._stderr_fh,
                start_new_session=True,
            )
            _ACTIVE_MANAGED_PROCESSES.add(self)
            self._control_port = read_port_file(
                self.control_port_file,
                timeout=self.startup_timeout,
                proc=self._proc,
                log_reader=self.format_logs_for_error,
            )
            wait_for_tcp_port(
                "127.0.0.1",
                self._control_port,
                timeout=self.startup_timeout,
                proc=self._proc,
                log_reader=self.format_logs_for_error,
            )
            self._client = MockSSHClient(self.control_url)
        except Exception:
            self.stop()
            raise

        return self

    def create_node(self, payload: dict[str, Any]) -> MockSSHNode:
        return self.client.create_node(payload)

    def update_node(self, name: str, patch: dict[str, Any]) -> dict[str, Any]:
        return self.client.update_node(name, patch)

    def get_node_stats(self, name: str) -> NodeStats:
        return self.client.get_node_stats(name)

    def read_logs(self, max_bytes: int = 32768) -> tuple[str, str]:
        for fh in (self._stdout_fh, self._stderr_fh):
            if fh is not None:
                try:
                    fh.flush()
                except OSError:
                    pass
        return (
            _read_tail_file(self.stdout_log_path, max_bytes),
            _read_tail_file(self.stderr_log_path, max_bytes),
        )

    def format_logs_for_error(self) -> str:
        stdout_text, stderr_text = self.read_logs()
        pid_str = str(self._proc.pid) if self._proc is not None else "None"
        rc_str = str(self.returncode)
        return (
            f"[MockSSHProcess] cmd={self._cmd!r} pid={pid_str} returncode={rc_str}\n"
            f"--- STDOUT ({self.stdout_log_path}) ---\n{stdout_text}\n"
            f"--- STDERR ({self.stderr_log_path}) ---\n{stderr_text}"
        )

    def stop(self) -> int | None:
        rc: int | None = None
        if self._proc is not None:
            rc = terminate_process(self._proc, graceful_timeout=self.graceful_timeout)
        for attr in ("_stdout_fh", "_stderr_fh"):
            fh = getattr(self, attr, None)
            if fh is not None:
                try:
                    fh.flush()
                    fh.close()
                except OSError:
                    pass
                setattr(self, attr, None)
        return rc

    def __enter__(self) -> MockSSHProcess:
        if not self.is_running():
            self.start()
        return self

    def __exit__(self, *exc: object) -> None:
        self.stop()


# ---------------------------------------------------------------------------
# 7 Reusable MockSSH Node Profile Builders (PROJECT.md §1 & §2)
# ---------------------------------------------------------------------------

def _deep_merge(base: dict[str, Any], overrides: Mapping[str, Any] | None) -> dict[str, Any]:
    merged = copy.deepcopy(base)
    if not overrides:
        return merged
    for key, val in overrides.items():
        if isinstance(val, Mapping) and isinstance(merged.get(key), dict):
            merged[key] = _deep_merge(merged[key], val)
        else:
            merged[key] = copy.deepcopy(val)
    return merged


def _build_node_payload(
    *,
    name: str,
    username: str,
    password: str | None,
    authorized_key: str | None,
    profile: dict[str, Any],
    faults: dict[str, Any] | None = None,
    profile_overrides: Mapping[str, Any] | None = None,
    fault_overrides: Mapping[str, Any] | None = None,
) -> dict[str, Any]:
    payload: dict[str, Any] = {
        "name": name,
        "username": username,
        "profile": _deep_merge(profile, profile_overrides),
    }
    if password is not None:
        payload["password"] = password
    if authorized_key is not None:
        payload["authorized_key"] = authorized_key

    effective_faults = dict(faults or {})
    if fault_overrides:
        effective_faults.update(fault_overrides)
    payload.update(effective_faults)
    return payload


def profile_healthy_web_host(
    *,
    name: str = "prod-web-01",
    username: str = "deploy",
    password: str | None = "MoniWebPass!2026",
    authorized_key: str | None = None,
    profile_overrides: Mapping[str, Any] | None = None,
    fault_overrides: Mapping[str, Any] | None = None,
) -> dict[str, Any]:
    """Profile 1: Healthy web node with base metrics, 2 disks, Docker, processes, logs."""
    profile: dict[str, Any] = {
        "os": "Linux 6.8.0-45-generic x86_64",
        "cpu_percent": 34.2,
        "cpu_cores": 8,
        "memory": {
            "used_bytes": 4 * 1024**3,
            "total_bytes": 16 * 1024**3,
            "percent": 25.0,
        },
        "swap": {
            "used_bytes": 0,
            "total_bytes": 4 * 1024**3,
            "percent": 0.0,
        },
        "load": {"load1": 0.82, "load5": 0.65, "load15": 0.51},
        "uptime_sec": 1221720,
        "disks": [
            {
                "mount": "/",
                "filesystem": "/dev/sda1",
                "used_bytes": 20 * 1024**3,
                "total_bytes": 100 * 1024**3,
                "percent": 20.0,
            },
            {
                "mount": "/var/log",
                "filesystem": "/dev/sdb1",
                "used_bytes": 45 * 1024**3,
                "total_bytes": 100 * 1024**3,
                "percent": 45.0,
            },
        ],
        "network": {"rx_bytes_per_sec": 125000, "tx_bytes_per_sec": 48000},
        "gpu": {"state": "unsupported", "devices": []},
        "docker": {
            "state": "ok",
            "running": 3,
            "stopped": 1,
            "abnormal": 0,
            "containers": [
                {
                    "id": "c01nginx",
                    "name": "nginx",
                    "image": "nginx:1.27",
                    "state": "running",
                    "status": "Up 3 days (healthy)",
                    "running_for": "3 days",
                    "abnormal": False,
                },
                {
                    "id": "c02api",
                    "name": "api",
                    "image": "moni/api:latest",
                    "state": "running",
                    "status": "Up 2 days (healthy)",
                    "running_for": "2 days",
                    "abnormal": False,
                },
                {
                    "id": "c03redis",
                    "name": "redis",
                    "image": "redis:7-alpine",
                    "state": "running",
                    "status": "Up 5 days",
                    "running_for": "5 days",
                    "abnormal": False,
                },
                {
                    "id": "c04backup",
                    "name": "backup-old",
                    "image": "alpine:3.20",
                    "state": "exited",
                    "status": "Exited (0) 2 hours ago",
                    "running_for": "0s",
                    "abnormal": False,
                },
            ],
        },
        "processes": [
            {
                "pid": 1012,
                "cpu_percent": 4.5,
                "mem_percent": 1.2,
                "elapsed_sec": 86400,
                "comm": "nginx",
                "args": "nginx: worker process",
            },
            {
                "pid": 2048,
                "cpu_percent": 14.8,
                "mem_percent": 6.4,
                "elapsed_sec": 14400,
                "comm": "node",
                "args": "node server.js --port 8080",
            },
        ],
        "logs": {
            "/var/log/app.log": "\n".join(
                [
                    "2026-12-21T15:58:01Z INFO server listening on :8080",
                    "2026-12-21T15:59:10Z INFO healthcheck ok latency_ms=2",
                    "2026-12-21T16:00:00Z INFO request completed status=200",
                ]
            )
        },
        "custom_commands": {
            "echo ok": {"stdout": "ok\n", "stderr": "", "exit_code": 0},
            "uptime": {
                "stdout": " 16:00:00 up 14 days, 3:22,  1 user,  load average: 0.82, 0.65, 0.51\n",
                "stderr": "",
                "exit_code": 0,
            },
        },
    }
    return _build_node_payload(
        name=name,
        username=username,
        password=password,
        authorized_key=authorized_key,
        profile=profile,
        faults={"gpu_absent": True},
        profile_overrides=profile_overrides,
        fault_overrides=fault_overrides,
    )


def profile_dual_rtx4090_gpu_host(
    *,
    name: str = "gpu-train-01",
    username: str = "mlops",
    password: str | None = "MoniGpuPass!2026",
    authorized_key: str | None = None,
    profile_overrides: Mapping[str, Any] | None = None,
    fault_overrides: Mapping[str, Any] | None = None,
) -> dict[str, Any]:
    """Profile 2: Dual NVIDIA RTX 4090 ML training node with active training process & log."""
    profile: dict[str, Any] = {
        "os": "Linux 6.8.0-45-generic x86_64",
        "cpu_percent": 62.5,
        "cpu_cores": 32,
        "memory": {
            "used_bytes": 64 * 1024**3,
            "total_bytes": 128 * 1024**3,
            "percent": 50.0,
        },
        "swap": {
            "used_bytes": 2 * 1024**3,
            "total_bytes": 16 * 1024**3,
            "percent": 12.5,
        },
        "load": {"load1": 12.4, "load5": 11.8, "load15": 10.9},
        "uptime_sec": 432000,
        "disks": [
            {
                "mount": "/",
                "filesystem": "/dev/nvme0n1p2",
                "used_bytes": 180 * 1024**3,
                "total_bytes": 500 * 1024**3,
                "percent": 36.0,
            },
            {
                "mount": "/data",
                "filesystem": "/dev/nvme1n1",
                "used_bytes": 1400 * 1024**3,
                "total_bytes": 2000 * 1024**3,
                "percent": 70.0,
            },
        ],
        "network": {"rx_bytes_per_sec": 2400000, "tx_bytes_per_sec": 920000},
        "gpu": {
            "state": "ok",
            "devices": [
                {
                    "index": 0,
                    "name": "NVIDIA GeForce RTX 4090",
                    "util_percent": 78,
                    "vram_used_mb": 18432,
                    "vram_total_mb": 24576,
                    "temp_c": 71,
                    "power_w": 320,
                    "power_limit_w": 450,
                },
                {
                    "index": 1,
                    "name": "NVIDIA GeForce RTX 4090",
                    "util_percent": 84,
                    "vram_used_mb": 20480,
                    "vram_total_mb": 24576,
                    "temp_c": 74,
                    "power_w": 355,
                    "power_limit_w": 450,
                },
            ],
        },
        "docker": {
            "state": "ok",
            "running": 2,
            "stopped": 0,
            "abnormal": 0,
            "containers": [
                {
                    "id": "g01train",
                    "name": "pytorch-train",
                    "image": "pytorch/pytorch:2.5-cuda12.4",
                    "state": "running",
                    "status": "Up 6 hours (healthy)",
                    "running_for": "6 hours",
                    "abnormal": False,
                },
                {
                    "id": "g02tb",
                    "name": "tensorboard",
                    "image": "tensorflow/tensorflow:latest",
                    "state": "running",
                    "status": "Up 6 hours",
                    "running_for": "6 hours",
                    "abnormal": False,
                },
            ],
        },
        "processes": [
            {
                "pid": 8841,
                "cpu_percent": 41.2,
                "mem_percent": 28.5,
                "elapsed_sec": 21600,
                "comm": "python3",
                "args": "python3 train.py --epochs 100 --batch-size 64",
            },
        ],
        "logs": {
            "/var/log/train.log": "\n".join(
                [
                    "2026-12-21T15:55:00Z Epoch 40/100 loss=0.312",
                    "2026-12-21T15:58:00Z Epoch 41/100 loss=0.298",
                    "2026-12-21T16:00:00Z Step 420/1000 (42%) loss=0.284",
                ]
            )
        },
        "custom_commands": {
            "cat /tmp/train.status": {
                "stdout": "Step 420/1000 (42%) loss=0.284\n",
                "stderr": "",
                "exit_code": 0,
            },
        },
    }
    return _build_node_payload(
        name=name,
        username=username,
        password=password,
        authorized_key=authorized_key,
        profile=profile,
        faults={"gpu_absent": False},
        profile_overrides=profile_overrides,
        fault_overrides=fault_overrides,
    )


def profile_docker_perm_denied_host(
    *,
    name: str = "staging-app-01",
    username: str = "appuser",
    password: str | None = "MoniStagePass!2026",
    authorized_key: str | None = None,
    profile_overrides: Mapping[str, Any] | None = None,
    fault_overrides: Mapping[str, Any] | None = None,
) -> dict[str, Any]:
    """Profile 3: Healthy host where Docker returns permission denied (EC4 isolation)."""
    profile: dict[str, Any] = {
        "os": "Linux 6.8.0-45-generic x86_64",
        "cpu_percent": 22.0,
        "cpu_cores": 4,
        "memory": {
            "used_bytes": 2400 * 1024**2,
            "total_bytes": 8000 * 1024**2,
            "percent": 30.0,
        },
        "swap": {
            "used_bytes": 0,
            "total_bytes": 2 * 1024**3,
            "percent": 0.0,
        },
        "load": {"load1": 0.42, "load5": 0.38, "load15": 0.31},
        "uptime_sec": 604800,
        "disks": [
            {
                "mount": "/",
                "filesystem": "/dev/vda1",
                "used_bytes": 35 * 1024**3,
                "total_bytes": 100 * 1024**3,
                "percent": 35.0,
            }
        ],
        "network": {"rx_bytes_per_sec": 42000, "tx_bytes_per_sec": 19500},
        "gpu": {"state": "unsupported", "devices": []},
        "docker": {
            "state": "permission_denied",
            "error_zh": "当前用户无权访问 Docker 守护进程（/var/run/docker.sock 权限不足）",
            "error_en": "Permission denied while connecting to Docker daemon socket",
            "running": 0,
            "stopped": 0,
            "abnormal": 0,
            "containers": [],
        },
        "processes": [
            {
                "pid": 510,
                "cpu_percent": 3.1,
                "mem_percent": 2.4,
                "elapsed_sec": 72000,
                "comm": "gunicorn",
                "args": "gunicorn app:wsgi -w 4",
            }
        ],
    }
    return _build_node_payload(
        name=name,
        username=username,
        password=password,
        authorized_key=authorized_key,
        profile=profile,
        faults={"gpu_absent": True, "docker_permission_denied": True},
        profile_overrides=profile_overrides,
        fault_overrides=fault_overrides,
    )


def profile_minimal_host(
    *,
    name: str = "minimal-vps-01",
    username: str = "ubuntu",
    password: str | None = "MoniMinPass!2026",
    authorized_key: str | None = None,
    profile_overrides: Mapping[str, Any] | None = None,
    fault_overrides: Mapping[str, Any] | None = None,
) -> dict[str, Any]:
    """Profile 4: Minimal VPS with no GPU and no Docker installed (EC3 graceful degradation)."""
    profile: dict[str, Any] = {
        "os": "Linux 6.1.0-26-cloud-amd64 x86_64",
        "cpu_percent": 12.0,
        "cpu_cores": 2,
        "memory": {
            "used_bytes": 368 * 1024**2,
            "total_bytes": 2048 * 1024**2,
            "percent": 18.0,
        },
        "swap": {
            "used_bytes": 0,
            "total_bytes": 1024 * 1024**2,
            "percent": 0.0,
        },
        "load": {"load1": 0.15, "load5": 0.10, "load15": 0.08},
        "uptime_sec": 259200,
        "disks": [
            {
                "mount": "/",
                "filesystem": "/dev/vda1",
                "used_bytes": 6 * 1024**3,
                "total_bytes": 40 * 1024**3,
                "percent": 15.0,
            }
        ],
        "network": {"rx_bytes_per_sec": 8500, "tx_bytes_per_sec": 4200},
        "gpu": {"state": "unsupported", "devices": []},
        "docker": {"state": "unsupported", "running": 0, "stopped": 0, "abnormal": 0, "containers": []},
        "processes": [
            {
                "pid": 301,
                "cpu_percent": 0.5,
                "mem_percent": 1.0,
                "elapsed_sec": 259000,
                "comm": "caddy",
                "args": "caddy run --config /etc/caddy/Caddyfile",
            }
        ],
    }
    return _build_node_payload(
        name=name,
        username=username,
        password=password,
        authorized_key=authorized_key,
        profile=profile,
        faults={"gpu_absent": True, "docker_absent": True},
        profile_overrides=profile_overrides,
        fault_overrides=fault_overrides,
    )


def profile_timeout_hang_host(
    *,
    name: str = "hang-edge-01",
    username: str = "edge",
    password: str | None = "MoniHangPass!2026",
    authorized_key: str | None = None,
    hang_ms: int = 30000,
    profile_overrides: Mapping[str, Any] | None = None,
    fault_overrides: Mapping[str, Any] | None = None,
) -> dict[str, Any]:
    """Profile 5: Host that hangs on SSH exec by `hang_ms` (recoverable when cleared to 0)."""
    base = profile_minimal_host(
        name=name,
        username=username,
        password=password,
        authorized_key=authorized_key,
        profile_overrides=profile_overrides,
    )
    base["hang_ms"] = int(hang_ms)
    if fault_overrides:
        base.update(fault_overrides)
    return base


def profile_auth_fail_host(
    *,
    name: str = "auth-fail-01",
    username: str = "locked",
    password: str | None = "WrongOrRejected!2026",
    authorized_key: str | None = None,
    profile_overrides: Mapping[str, Any] | None = None,
    fault_overrides: Mapping[str, Any] | None = None,
) -> dict[str, Any]:
    """Profile 6: Host that deterministically rejects SSH authentication (`P8`, `H3`)."""
    base = profile_minimal_host(
        name=name,
        username=username,
        password=password,
        authorized_key=authorized_key,
        profile_overrides=profile_overrides,
    )
    base["auth_fail"] = True
    if fault_overrides:
        base.update(fault_overrides)
    return base


def profile_large_log_host(
    *,
    name: str = "log-heavy-01",
    username: str = "logger",
    password: str | None = "MoniLogPass!2026",
    authorized_key: str | None = None,
    line_count: int = 5000,
    log_path: str = "/var/log/moni-job.log",
    profile_overrides: Mapping[str, Any] | None = None,
    fault_overrides: Mapping[str, Any] | None = None,
) -> dict[str, Any]:
    """Profile 7: Healthy host with a deterministic 5000-line log file (`T4`, `EC5`)."""
    width = max(4, len(str(line_count)))
    log_text = "\n".join(
        f"LINE {i:0{width}d}: moni batch worker processed record batch_id={i} status=ok"
        for i in range(1, line_count + 1)
    )
    overrides: dict[str, Any] = {
        "logs": {log_path: log_text},
        "processes": [
            {
                "pid": 4400,
                "cpu_percent": 19.5,
                "mem_percent": 7.8,
                "elapsed_sec": 3600,
                "comm": "python3",
                "args": f"python3 batch_worker.py --log {log_path}",
            }
        ],
    }
    if profile_overrides:
        overrides = _deep_merge(overrides, profile_overrides)

    return profile_healthy_web_host(
        name=name,
        username=username,
        password=password,
        authorized_key=authorized_key,
        profile_overrides=overrides,
        fault_overrides=fault_overrides,
    )
