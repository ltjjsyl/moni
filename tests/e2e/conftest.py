from __future__ import annotations

import os
from pathlib import Path
import pytest

from helpers.api_client import MoniAPIClient
from helpers.moni_process import (
    MockSSHProcess,
    MoniProcess,
    resolve_mockssh_bin,
    resolve_moni_bin,
)
from helpers.sshd_fixture import SSHDInstance
from helpers.webhook_server import WebhookReceiver

REPO_ROOT = Path(__file__).resolve().parents[2]


@pytest.fixture(scope="session")
def repo_root() -> Path:
    return REPO_ROOT


@pytest.fixture(scope="session")
def moni_bin(repo_root: Path) -> Path:
    return resolve_moni_bin(repo_root)


@pytest.fixture(scope="session")
def mockssh_bin(repo_root: Path) -> Path:
    return resolve_mockssh_bin(repo_root)


@pytest.fixture()
def mockssh_farm(mockssh_bin: Path, tmp_path: Path):
    farm = MockSSHProcess(mockssh_bin, work_dir=tmp_path / "mockssh")
    farm.start()
    try:
        yield farm
    finally:
        farm.stop()


@pytest.fixture()
def sshd_server(tmp_path: Path):
    inst = SSHDInstance(tmp_path / "sshd")
    inst.start()
    try:
        yield inst
    finally:
        inst.stop()


@pytest.fixture()
def webhook_receiver():
    srv = WebhookReceiver()
    srv.start()
    try:
        yield srv
    finally:
        srv.stop()


@pytest.fixture()
def moni_factory(moni_bin: Path, tmp_path: Path):
    started: list[MoniProcess] = []

    def _spawn(
        name: str = "moni",
        *,
        ssh_config_text: str | None = None,
        extra_args: tuple[str, ...] = (),
    ) -> tuple[MoniProcess, MoniAPIClient]:
        work = tmp_path / name
        work.mkdir(parents=True, exist_ok=True)
        ssh_cfg = work / "ssh_config"
        if ssh_config_text is not None:
            ssh_cfg.write_text(ssh_config_text, encoding="utf-8")
        proc = MoniProcess(
            moni_bin,
            work_dir=work,
            ssh_config_path=ssh_cfg,
            extra_args=extra_args,
        )
        proc.start()
        started.append(proc)
        client = MoniAPIClient(proc.base_url)
        return proc, client

    yield _spawn

    for p in started:
        p.stop()


@pytest.fixture(scope="session")
def playwright_browser():
    from playwright.sync_api import sync_playwright

    os.environ.setdefault("PLAYWRIGHT_BROWSERS_PATH", "/opt/ms-playwright")
    with sync_playwright() as p:
        launch_kwargs = {
            "headless": True,
            "args": ["--no-sandbox", "--disable-dev-shm-usage"],
        }
        chrome_fallback = Path("/usr/bin/google-chrome")
        try:
            browser = p.chromium.launch(**launch_kwargs)
        except Exception:
            if chrome_fallback.is_file():
                launch_kwargs["executable_path"] = str(chrome_fallback)
                browser = p.chromium.launch(**launch_kwargs)
            else:
                raise
        try:
            yield browser
        finally:
            browser.close()
