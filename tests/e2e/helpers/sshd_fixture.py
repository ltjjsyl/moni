"""Non-root OpenSSH daemon (`sshd`) loopback fixture for real SSH E2E testing.

Runs `/usr/sbin/sshd` strictly as the current non-root user on `127.0.0.1:<ephemeral_port>`
with isolated ephemeral Ed25519 keys, isolated `AuthorizedKeysFile`, and zero mutation of
the user's real `~/.ssh/` directory.
"""

from __future__ import annotations

import atexit
from dataclasses import dataclass, field
import getpass
import os
from pathlib import Path
import re
import shutil
import signal
import socket
import subprocess
import tempfile
import time
from typing import IO, Optional, Sequence
import weakref

_ACTIVE_SSHD_INSTANCES: weakref.WeakSet[SSHDInstance] = weakref.WeakSet()
_FINGERPRINT_RE = re.compile(r"\b(SHA256:[A-Za-z0-9+/=]+)\b")


def _cleanup_active_sshd_instances() -> None:
    for inst in list(_ACTIVE_SSHD_INSTANCES):
        try:
            inst.stop()
        except Exception:
            pass


atexit.register(_cleanup_active_sshd_instances)


def pick_free_port(host: str = "127.0.0.1") -> int:
    """Bind an ephemeral TCP socket on *host* and return an available port."""
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as sock:
        sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        sock.bind((host, 0))
        return int(sock.getsockname()[1])


def generate_ed25519_keypair(key_path: Path, comment: str = "moni-e2e") -> tuple[Path, Path]:
    """Generate an unencrypted Ed25519 keypair at *key_path* and return (priv, pub)."""
    key_path = Path(key_path)
    pub_path = Path(f"{key_path}.pub")
    for p in (key_path, pub_path):
        if p.exists():
            p.unlink()

    res = subprocess.run(
        [
            "ssh-keygen",
            "-q",
            "-t",
            "ed25519",
            "-N",
            "",
            "-f",
            str(key_path),
            "-C",
            comment,
        ],
        capture_output=True,
        text=True,
        check=False,
    )
    if res.returncode != 0:
        raise RuntimeError(
            f"ssh-keygen failed (rc={res.returncode}): {res.stderr.strip() or res.stdout.strip()}"
        )

    os.chmod(key_path, 0o600)
    os.chmod(pub_path, 0o644)
    return key_path, pub_path


def get_key_fingerprint(pub_key_path: Path) -> str:
    """Return the `SHA256:...` fingerprint of an SSH public or private key file."""
    res = subprocess.run(
        ["ssh-keygen", "-lf", str(pub_key_path)],
        capture_output=True,
        text=True,
        check=False,
    )
    if res.returncode != 0:
        raise RuntimeError(
            f"ssh-keygen -lf failed for {pub_key_path}: {res.stderr.strip() or res.stdout.strip()}"
        )
    match = _FINGERPRINT_RE.search(res.stdout)
    if not match:
        raise ValueError(f"Could not parse SHA256 fingerprint from: {res.stdout!r}")
    return match.group(1)


@dataclass
class SSHConfigHostEntry:
    """Single `Host` stanza for generating `~/.ssh/config`-compatible files."""

    alias: str
    hostname: str = "127.0.0.1"
    port: int = 22
    user: str = ""
    identity_file: Optional[Path] = None
    identities_only: bool = True
    extra_options: dict[str, str] = field(default_factory=dict)


class SSHDInstance:
    """Managed non-root OpenSSH daemon listening on `127.0.0.1`."""

    def __init__(
        self,
        base_dir: Path | None = None,
        sshd_binary: str = "/usr/sbin/sshd",
        alias: str = "local-sshd",
        port: int | None = None,
    ) -> None:
        self.sshd_binary = sshd_binary
        self.host = "127.0.0.1"
        self.alias = alias
        self.username = getpass.getuser()
        self._requested_port = port
        self.port: int = port or 0

        if base_dir is None:
            self._owned_work_dir = True
            self.work_dir = Path(tempfile.mkdtemp(prefix="moni-sshd-"))
        else:
            self._owned_work_dir = False
            self.work_dir = Path(base_dir) / "sshd"
            self.work_dir.mkdir(parents=True, exist_ok=True)
        os.chmod(self.work_dir, 0o700)

        self.host_key_path = self.work_dir / "ssh_host_ed25519_key"
        self.host_pub_key_path = self.work_dir / "ssh_host_ed25519_key.pub"
        self.host_fingerprint: str = ""

        self.client_key_path = self.work_dir / "client_ed25519"
        self.client_pub_key_path = self.work_dir / "client_ed25519.pub"
        self.bad_perms_key_path = self.work_dir / "client_bad_perms_ed25519"
        self.untrusted_client_key_path = self.work_dir / "client_untrusted_ed25519"
        self.untrusted_client_pub_key_path = self.work_dir / "client_untrusted_ed25519.pub"

        self.authorized_keys_path = self.work_dir / "authorized_keys"
        self.sshd_config_path = self.work_dir / "sshd_config"
        self.pid_file_path = self.work_dir / "sshd.pid"
        self.log_path = self.work_dir / "sshd.log"
        self.ssh_config_path = self.work_dir / "ssh_config"

        self._proc: subprocess.Popen[str] | None = None
        self._log_fh: IO[str] | None = None
        self._keys_initialized = False

    @property
    def pid(self) -> int | None:
        return self._proc.pid if self._proc is not None else None

    def is_running(self) -> bool:
        return self._proc is not None and self._proc.poll() is None

    def _init_keys(self) -> None:
        if self._keys_initialized:
            return
        self.work_dir.mkdir(parents=True, exist_ok=True)
        os.chmod(self.work_dir, 0o700)

        generate_ed25519_keypair(self.host_key_path, comment="moni-sshd-host")
        self.host_fingerprint = get_key_fingerprint(self.host_pub_key_path)

        generate_ed25519_keypair(self.client_key_path, comment="moni-sshd-client")
        shutil.copyfile(self.client_pub_key_path, self.authorized_keys_path)
        os.chmod(self.authorized_keys_path, 0o600)

        shutil.copyfile(self.client_key_path, self.bad_perms_key_path)
        os.chmod(self.bad_perms_key_path, 0o644)

        generate_ed25519_keypair(self.untrusted_client_key_path, comment="moni-sshd-untrusted")
        self._keys_initialized = True

    def _write_sshd_config(self, port: int) -> None:
        config_text = "\n".join(
            [
                f"Port {port}",
                f"ListenAddress {self.host}",
                f"HostKey {self.host_key_path}",
                f"PidFile {self.pid_file_path}",
                f"AuthorizedKeysFile {self.authorized_keys_path}",
                "StrictModes no",
                "UsePAM no",
                "UseDNS no",
                "PasswordAuthentication no",
                "KbdInteractiveAuthentication no",
                "PubkeyAuthentication yes",
                f"AllowUsers {self.username}",
                "PermitRootLogin no",
                "X11Forwarding no",
                "AllowTcpForwarding no",
                "PrintMotd no",
                "PrintLastLog no",
                "MaxSessions 64",
                "MaxStartups 32:50:100",
                "ClientAliveInterval 30",
                "ClientAliveCountMax 3",
                "Subsystem sftp internal-sftp",
                "LogLevel INFO",
                "",
            ]
        )
        self.sshd_config_path.write_text(config_text, encoding="utf-8")
        os.chmod(self.sshd_config_path, 0o600)

    def _wait_for_ssh_banner(self, port: int, timeout: float) -> None:
        deadline = time.monotonic() + max(0.5, timeout)
        last_err: str = ""
        while time.monotonic() < deadline:
            if self._proc is not None and self._proc.poll() is not None:
                raise RuntimeError(
                    f"sshd exited early with code {self._proc.returncode}.\n"
                    f"--- sshd.log ---\n{self.read_log()}"
                )
            try:
                with socket.create_connection((self.host, port), timeout=0.5) as sock:
                    sock.settimeout(0.5)
                    banner = sock.recv(128)
                    if banner.startswith(b"SSH-2.0-"):
                        return
                    last_err = f"unexpected banner: {banner!r}"
            except OSError as exc:
                last_err = str(exc)
            time.sleep(0.05)

        raise RuntimeError(
            f"Timed out waiting for sshd banner on {self.host}:{port} "
            f"(last error: {last_err}).\n--- sshd.log ---\n{self.read_log()}"
        )

    def _launch_daemon(self, port: int, timeout: float) -> None:
        self._write_sshd_config(port)

        check = subprocess.run(
            [self.sshd_binary, "-t", "-f", str(self.sshd_config_path)],
            capture_output=True,
            text=True,
            check=False,
        )
        if check.returncode != 0:
            raise RuntimeError(
                f"sshd config validation failed (rc={check.returncode}): "
                f"{check.stderr.strip() or check.stdout.strip()}"
            )

        self._log_fh = open(self.log_path, "a", encoding="utf-8", buffering=1)
        self._proc = subprocess.Popen(
            [self.sshd_binary, "-D", "-e", "-f", str(self.sshd_config_path)],
            stdout=self._log_fh,
            stderr=subprocess.STDOUT,
            text=True,
            start_new_session=True,
        )
        _ACTIVE_SSHD_INSTANCES.add(self)
        self._wait_for_ssh_banner(port, timeout=timeout)

    def start(self, timeout: float = 5.0) -> SSHDInstance:
        """Initialize ephemeral keys, validate config, and start sshd on loopback."""
        if self.is_running():
            return self
        if not Path(self.sshd_binary).is_file():
            raise FileNotFoundError(f"sshd binary not found at {self.sshd_binary}")

        self._init_keys()

        attempts = 1 if self._requested_port is not None else 3
        last_exc: Exception | None = None
        for _ in range(attempts):
            candidate_port = (
                self._requested_port if self._requested_port is not None else pick_free_port(self.host)
            )
            self.port = candidate_port
            try:
                self._launch_daemon(candidate_port, timeout=timeout)
                self.write_ssh_config()
                return self
            except Exception as exc:
                last_exc = exc
                self._stop_process_only()

        raise RuntimeError(f"Failed to start sshd after {attempts} attempt(s): {last_exc}") from last_exc

    def _stop_process_only(self) -> None:
        proc = self._proc
        self._proc = None
        if proc is not None:
            if proc.poll() is None:
                try:
                    os.killpg(os.getpgid(proc.pid), signal.SIGTERM)
                except OSError:
                    try:
                        proc.terminate()
                    except OSError:
                        pass
                try:
                    proc.wait(timeout=3.0)
                except subprocess.TimeoutExpired:
                    try:
                        os.killpg(os.getpgid(proc.pid), signal.SIGKILL)
                    except OSError:
                        try:
                            proc.kill()
                        except OSError:
                            pass
                    try:
                        proc.wait(timeout=2.0)
                    except subprocess.TimeoutExpired:
                        pass

        if self._log_fh is not None:
            try:
                self._log_fh.flush()
                self._log_fh.close()
            except OSError:
                pass
            self._log_fh = None

    def stop(self) -> None:
        """Idempotently stop sshd, close logs, and remove owned temp directory."""
        self._stop_process_only()
        if self._owned_work_dir and self.work_dir.exists():
            shutil.rmtree(self.work_dir, ignore_errors=True)

    def rotate_host_key(self, timeout: float = 5.0) -> str:
        """Regenerate the server Ed25519 host key and restart sshd on the same port."""
        if self.port <= 0:
            raise RuntimeError("Cannot rotate host key before sshd has been started")
        old_fp = self.host_fingerprint
        self._stop_process_only()
        generate_ed25519_keypair(self.host_key_path, comment="moni-sshd-host-rotated")
        self.host_fingerprint = get_key_fingerprint(self.host_pub_key_path)
        if self.host_fingerprint == old_fp:
            raise RuntimeError("Rotated host key unexpectedly matched previous fingerprint")
        self._launch_daemon(self.port, timeout=timeout)
        return self.host_fingerprint

    def write_ssh_config(
        self,
        path: Path | None = None,
        entries: Sequence[SSHConfigHostEntry] | None = None,
        include_paths: Sequence[Path] | None = None,
        include_wildcard_defaults: bool = False,
    ) -> Path:
        """Write an OpenSSH client config file suitable for `moni --ssh-config` or `ssh -F`."""
        dest = Path(path) if path is not None else self.ssh_config_path
        dest.parent.mkdir(parents=True, exist_ok=True)

        lines: list[str] = ["# Generated by Moni E2E sshd_fixture"]
        if include_paths:
            for inc in include_paths:
                lines.append(f"Include {inc}")
            lines.append("")

        effective_entries: Sequence[SSHConfigHostEntry]
        if entries is None:
            effective_entries = [
                SSHConfigHostEntry(
                    alias=self.alias,
                    hostname=self.host,
                    port=self.port,
                    user=self.username,
                    identity_file=self.client_key_path,
                    identities_only=True,
                )
            ]
        else:
            effective_entries = entries

        for entry in effective_entries:
            lines.append(f"Host {entry.alias}")
            lines.append(f"    HostName {entry.hostname}")
            lines.append(f"    Port {entry.port}")
            if entry.user:
                lines.append(f"    User {entry.user}")
            if entry.identity_file is not None:
                lines.append(f"    IdentityFile {entry.identity_file}")
            if entry.identities_only:
                lines.append("    IdentitiesOnly yes")
            for opt_k, opt_v in entry.extra_options.items():
                lines.append(f"    {opt_k} {opt_v}")
            lines.append("")

        if include_wildcard_defaults:
            lines.extend(
                [
                    "Host *",
                    f"    User {self.username}",
                    "    ServerAliveInterval 30",
                    "    ServerAliveCountMax 3",
                    "",
                ]
            )

        dest.write_text("\n".join(lines), encoding="utf-8")
        os.chmod(dest, 0o600)
        return dest

    def run_ssh_command(
        self,
        command: str,
        *,
        key_path: Path | None = None,
        ssh_config: Path | None = None,
        target: str | None = None,
        timeout: float = 10.0,
    ) -> subprocess.CompletedProcess[str]:
        """Run a real `/usr/bin/ssh` command against this sshd instance."""
        cmd: list[str] = [
            "/usr/bin/ssh",
            "-o",
            "StrictHostKeyChecking=no",
            "-o",
            "UserKnownHostsFile=/dev/null",
            "-o",
            "IdentitiesOnly=yes",
            "-o",
            "BatchMode=yes",
            "-o",
            "ConnectTimeout=5",
        ]
        if ssh_config is not None:
            cmd.extend(["-F", str(ssh_config)])
            dest = target or self.alias
        else:
            effective_key = key_path if key_path is not None else self.client_key_path
            cmd.extend(["-i", str(effective_key), "-p", str(self.port)])
            dest = target or f"{self.username}@{self.host}"

        cmd.extend([dest, command])
        return subprocess.run(
            cmd,
            capture_output=True,
            text=True,
            timeout=timeout,
            check=False,
        )

    def read_log(self) -> str:
        """Return captured `sshd -e` stderr log contents."""
        if self._log_fh is not None:
            try:
                self._log_fh.flush()
            except OSError:
                pass
        if not self.log_path.exists():
            return ""
        return self.log_path.read_text(encoding="utf-8", errors="replace")

    def accepted_pubkey_count(self) -> int:
        """Count `Accepted publickey` auth lines recorded by sshd."""
        return self.read_log().count("Accepted publickey")

    def __enter__(self) -> SSHDInstance:
        return self.start()

    def __exit__(self, *exc: object) -> None:
        self.stop()


# Convenience alias matching alternate fixture naming
SSHDServer = SSHDInstance
