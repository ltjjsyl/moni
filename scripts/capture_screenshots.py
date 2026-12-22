#!/usr/bin/env python3
"""Capture high-DPI (@2x) Playwright verification screenshots of live Moni on 127.0.0.1."""

from __future__ import annotations

import os
from pathlib import Path
import sys
import tempfile
import time

REPO_ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(REPO_ROOT / "tests" / "e2e"))
sys.path.insert(0, "/opt/pyenv/versions/3.12.16/lib/python3.12/site-packages")

from playwright.sync_api import sync_playwright

from helpers.api_client import MoniAPIClient
from helpers.moni_process import (
    MockSSHProcess,
    MoniProcess,
    profile_docker_perm_denied_host,
    profile_dual_rtx4090_gpu_host,
    profile_healthy_web_host,
    profile_large_log_host,
    profile_minimal_host,
    resolve_mockssh_bin,
    resolve_moni_bin,
)


def wait_until(pred, timeout=15.0, interval=0.25):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        val = pred()
        if val:
            return val
        time.sleep(interval)
    raise RuntimeError("Timed out waiting for live state")


def main() -> None:
    out_dir = REPO_ROOT / "docs" / "screenshots"
    out_dir.mkdir(parents=True, exist_ok=True)

    os.environ.setdefault("PLAYWRIGHT_BROWSERS_PATH", "/opt/ms-playwright")

    with tempfile.TemporaryDirectory(prefix="moni-shots-") as tmp:
        work = Path(tmp)
        farm = MockSSHProcess(resolve_mockssh_bin(REPO_ROOT), work_dir=work / "mockssh")
        farm.start()

        gpu_node = farm.create_node(profile_dual_rtx4090_gpu_host(name="gpu-train-01"))
        web_node = farm.create_node(profile_healthy_web_host(name="prod-web-01"))
        perm_node = farm.create_node(profile_docker_perm_denied_host(name="staging-app-01"))
        min_node = farm.create_node(profile_minimal_host(name="edge-vps-01"))
        log_node = farm.create_node(profile_large_log_host(name="batch-node-01", line_count=500))

        ssh_cfg_text = (
            gpu_node.to_ssh_config_block(alias="gpu-train-01")
            + "\n"
            + web_node.to_ssh_config_block(alias="prod-web-01")
            + "\n"
            + min_node.to_ssh_config_block(alias="edge-vps-01")
        )
        ssh_cfg_path = work / "ssh_config"
        ssh_cfg_path.write_text(ssh_cfg_text, encoding="utf-8")

        moni = MoniProcess(
            resolve_moni_bin(REPO_ROOT),
            work_dir=work / "moni",
            ssh_config_path=ssh_cfg_path,
        )
        moni.start()
        client = MoniAPIClient(moni.base_url)

        try:
            # Activate Pro so all P0/P1/Pro views can be demonstrated
            client.request("PUT", "/api/preferences", json_body={
                "license_tier": "pro",
                "onboarding_completed": True,
                "theme": "light",
                "language": "zh-CN",
            }).require_ok()

            h_gpu = client.create_host(gpu_node.to_host_payload(alias="gpu-train-01", tags=["GPU", "算力"], pinned=True)).require_ok()["id"]
            h_web = client.create_host(web_node.to_host_payload(alias="prod-web-01", tags=["云端", "生产"])).require_ok()["id"]
            h_perm = client.create_host(perm_node.to_host_payload(alias="staging-app-01", tags=["测试"])).require_ok()["id"]
            h_edge = client.create_host(min_node.to_host_payload(alias="edge-vps-01", tags=["云端"])).require_ok()["id"]
            h_log = client.create_host(log_node.to_host_payload(alias="batch-node-01", tags=["测试"])).require_ok()["id"]

            # Seed tasks across sources
            t_probe = client.request("POST", "/api/tasks", json_body={
                "name": "Llama-3 LoRA 微调训练",
                "host_id": h_gpu,
                "source_type": "probe",
                "probe_command": "cat /tmp/train.status",
                "log_path": "/var/log/train.log",
            }).require_ok()["id"]
            client.request("POST", "/api/tasks", json_body={
                "name": "Nginx 容器健康守护",
                "host_id": h_web,
                "source_type": "docker",
                "container_name": "nginx",
            }).require_ok()
            t_log = client.request("POST", "/api/tasks", json_body={
                "name": "离线批处理入库任务",
                "host_id": h_log,
                "source_type": "process",
                "match_pattern": "batch_worker.py",
                "log_path": "/var/log/moni-job.log",
            }).require_ok()["id"]

            # Seed Custom Quick Actions
            act_restart = client.request("POST", "/api/actions", json_body={
                "name": "重启 Nginx 服务",
                "command": "sudo systemctl restart nginx",
                "scope_type": "all",
                "is_read_only": False,
                "require_confirmation": True,
            }).require_ok()["id"]

            # Collect several trend points for sparklines
            for cpu_val in (55.0, 61.5, 68.2, 64.0, 72.4, 62.5):
                farm.client.update_profile("gpu-train-01", {"cpu_percent": cpu_val})
                client.trigger_refresh().require_ok()
                time.sleep(0.35)

            wait_until(
                lambda: all(
                    client.get_state().require_ok()["runtime"].get(hid, {}).get("status") == "online"
                    for hid in (h_gpu, h_web, h_perm, h_edge, h_log)
                )
            )

            # Take edge-vps-01 offline so P8 stale-cache preservation & warning alert show up naturally
            client.request("PUT", "/api/alerts/rules", json_body={
                "host_offline_enabled": True,
                "cpu_threshold": 85,
                "sustained_duration_sec": 1,
            }).require_ok()
            farm.client.set_offline("edge-vps-01", True)
            client.trigger_refresh(h_edge).require_ok()
            wait_until(
                lambda: client.get_state().require_ok()["runtime"].get(h_edge, {}).get("status") == "unreachable"
            )

            with sync_playwright() as p:
                browser = p.chromium.launch(headless=True, args=["--no-sandbox", "--disable-dev-shm-usage"])
                ctx = browser.new_context(viewport={"width": 1280, "height": 760}, device_scale_factor=2)
                page = ctx.new_page()
                page.goto(moni.base_url, wait_until="networkidle")
                page.get_by_test_id("moni-popover").wait_for(state="visible", timeout=10000)

                # Shot 1: Light mode — GPU + Docker + Sparklines + Stale Cache
                page.get_by_test_id(f"host-toggle-{h_gpu}").click()
                page.get_by_test_id(f"host-gpu-{h_gpu}").wait_for(state="visible")
                page.get_by_test_id(f"docker-expand-{h_gpu}").click()
                time.sleep(0.4)
                page.screenshot(path=str(out_dir / "01_hosts_gpu_docker_light.png"))

                # Shot 2: Dark mode
                client.request("PUT", "/api/preferences", json_body={"theme": "dark"}).require_ok()
                time.sleep(0.5)
                page.screenshot(path=str(out_dir / "02_hosts_dark_mode.png"))

                # Shot 3: Tasks tab with 42% progress bar + Log Viewer Modal
                page.get_by_test_id("tab-tasks").click()
                page.get_by_test_id(f"task-progress-{t_probe}").wait_for(state="visible")
                time.sleep(0.3)
                page.screenshot(path=str(out_dir / "03_tasks_progress.png"))

                page.get_by_test_id(f"task-logs-btn-{t_log}").click()
                page.get_by_test_id("log-viewer-modal").wait_for(state="visible")
                time.sleep(0.4)
                page.screenshot(path=str(out_dir / "04_log_viewer_modal.png"))
                page.get_by_test_id("log-close-btn").click()

                # Shot 5: Q3 Safety Confirmation Modal
                page.get_by_test_id("tab-hosts").click()
                page.get_by_test_id(f"custom-action-{h_gpu}-{act_restart}").click()
                page.get_by_test_id("confirm-action-modal").wait_for(state="visible")
                time.sleep(0.3)
                page.screenshot(path=str(out_dir / "05_q3_confirm_modal.png"))
                page.get_by_test_id("confirm-action-cancel").click()

                # Shot 6: Alerts Tab + Right-click MenuBar 5-item Quick Menu (Light mode)
                client.request("PUT", "/api/preferences", json_body={"theme": "light"}).require_ok()
                time.sleep(0.3)
                page.get_by_test_id("tab-alerts").click()
                time.sleep(0.3)
                page.screenshot(path=str(out_dir / "06_alerts_feed.png"))

                page.get_by_test_id("menubar-status-item").click(button="right")
                page.get_by_test_id("menubar-context-menu").wait_for(state="visible")
                time.sleep(0.2)
                page.screenshot(path=str(out_dir / "07_menubar_context_menu.png"))

                # Shot 8: Settings License 8-row Matrix
                page.get_by_test_id("ctx-preferences").click()
                page.get_by_test_id("settings-modal").wait_for(state="visible")
                page.get_by_test_id("settings-nav-license").click()
                page.get_by_test_id("settings-tab-license").wait_for(state="visible")
                time.sleep(0.3)
                page.screenshot(path=str(out_dir / "08_settings_license_matrix.png"))

                # Shot 9: 3-Step Onboarding Wizard (H1 SSH config discovery)
                page.get_by_text("首次引导向导").click()
                page.get_by_test_id("onboarding-wizard").wait_for(state="visible")
                time.sleep(0.4)
                page.screenshot(path=str(out_dir / "09_onboarding_wizard.png"))
                page.get_by_test_id("onboarding-close").click()

                # Shot 10: Local Offline Resilience Banner (EC2)
                client.request("POST", "/api/system/lifecycle", json_body={"event": "network_offline"}).require_ok()
                page.get_by_test_id("menubar-status-item").click()
                page.get_by_test_id("banner-local-offline").wait_for(state="visible")
                time.sleep(0.3)
                page.screenshot(path=str(out_dir / "10_local_offline_banner.png"))

                browser.close()
        finally:
            moni.stop()
            farm.stop()

    print("Captured screenshots in", out_dir)
    for f in sorted(out_dir.glob("*.png")):
        print(f" - {f.name} ({f.stat().st_size // 1024} KB)")


if __name__ == "__main__":
    main()
