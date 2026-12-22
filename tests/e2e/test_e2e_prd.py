from __future__ import annotations

import hashlib
import hmac
import json
import os
from pathlib import Path
import time
import pytest

from helpers.moni_process import (
    profile_auth_fail_host,
    profile_docker_perm_denied_host,
    profile_dual_rtx4090_gpu_host,
    profile_healthy_web_host,
    profile_large_log_host,
    profile_minimal_host,
    profile_timeout_hang_host,
    read_proc_rss_bytes,
)


def wait_until(predicate, timeout: float = 15.0, interval: float = 0.25, desc: str = "condition"):
    deadline = time.monotonic() + timeout
    last_val = None
    while time.monotonic() < deadline:
        last_val = predicate()
        if last_val:
            return last_val
        time.sleep(interval)
    raise AssertionError(f"Timed out waiting for {desc} (last={last_val!r})")


def upgrade_to_pro(client):
    res = client.request("PUT", "/api/preferences", json_body={"license_tier": "pro"})
    res.require_ok()


@pytest.mark.tier4
def test_ac1_real_sshd_discovery_onboarding_and_live_metrics(moni_factory, sshd_server):
    """AC1 + H1 + H4 + P3: Discover real OpenSSH sshd from ssh_config, probe, import, and verify real metrics."""
    ssh_cfg_text = (
        f"Host real-linux-box\n"
        f"    HostName {sshd_server.host}\n"
        f"    Port {sshd_server.port}\n"
        f"    User {sshd_server.username}\n"
        f"    IdentityFile {sshd_server.client_key_path}\n"
    )
    proc, client = moni_factory("ac1_sshd", ssh_config_text=ssh_cfg_text)

    # H1: Discover candidate
    disc = client.discover_ssh_config().require_ok()
    cands = disc["candidates"]
    assert len(cands) == 1
    assert cands[0]["alias"] == "real-linux-box"
    assert cands[0]["port"] == sshd_server.port

    # H4 Step 2: Live connectivity test + capability detect
    test_res = client.test_host({
        "kind": "ssh",
        "hostname": sshd_server.host,
        "port": sshd_server.port,
        "username": sshd_server.username,
        "auth_method": "key_file",
        "key_path": str(sshd_server.client_key_path),
    }).require_ok()
    assert test_res["ok"] is True
    assert test_res["capabilities"]["base"] is True
    assert test_res["fingerprint"].startswith("SHA256:")
    assert "Linux" in test_res["os"]

    # Import host & confirm live snapshot arrives
    created = client.create_host({
        "alias": "real-linux-box",
        "kind": "ssh",
        "hostname": sshd_server.host,
        "port": sshd_server.port,
        "username": sshd_server.username,
        "auth_method": "key_file",
        "key_path": str(sshd_server.client_key_path),
        "tags": ["本地"],
    }).require_ok()
    host_id = created["id"]

    rt = wait_until(
        lambda: (
            st if (st := client.get_state().require_ok()["runtime"].get(host_id, {})).get("status") == "online"
            and st.get("last_snapshot")
            else None
        ),
        desc="real sshd host online with live metrics",
    )
    snap = rt["last_snapshot"]
    assert snap["cpu_cores"] >= 1
    assert snap["memory"]["total_bytes"] > 0
    assert len(snap["disks"]) >= 1
    assert len(snap["processes"]) >= 1

    # NFR1: Check real daemon RSS < 80 MB
    rss_bytes = read_proc_rss_bytes(proc.pid)
    assert rss_bytes < 80 * 1024 * 1024, f"RSS too high: {rss_bytes / (1024*1024):.1f} MB"


@pytest.mark.tier2
def test_nfr2_multiplexed_ssh_zero_auth_spam(moni_factory, mockssh_farm):
    """NFR2: Multiple polls reuse 1 persistent SSH transport (auth_handshakes == 1, exec_sessions >= 3)."""
    node = mockssh_farm.create_node(profile_healthy_web_host(name="mux-node"))
    _, client = moni_factory("mux")
    created = client.create_host(node.to_host_payload(alias="mux-node")).require_ok()
    host_id = created["id"]

    wait_until(
        lambda: client.get_state().require_ok()["runtime"].get(host_id, {}).get("status") == "online",
        desc="mux-node initial online",
    )
    for _ in range(3):
        client.trigger_refresh(host_id).require_ok()
        time.sleep(0.4)

    stats = wait_until(
        lambda: s if (s := mockssh_farm.get_node_stats("mux-node")).exec_sessions >= 3 else None,
        desc=">=3 exec sessions on mux-node",
    )
    assert stats.auth_handshakes == 1, f"Expected 1 SSH handshake (multiplexed), got {stats.auth_handshakes}"


@pytest.mark.tier2
def test_p8_ec3_ec4_ec6_h3_fault_isolation_and_stale_cache(moni_factory, mockssh_farm, tmp_path):
    """P8 + EC3 + EC4 + EC6 + H3: Stale cache preserved on outage, auto-recover, Docker perm isolated, hostkey & key perm errors."""
    gpu_node = mockssh_farm.create_node(profile_dual_rtx4090_gpu_host(name="gpu-01"))
    perm_node = mockssh_farm.create_node(profile_docker_perm_denied_host(name="perm-01"))
    min_node = mockssh_farm.create_node(profile_minimal_host(name="min-01"))
    auth_node = mockssh_farm.create_node(profile_auth_fail_host(name="auth-01"))
    hang_node = mockssh_farm.create_node(profile_timeout_hang_host(name="hang-01", hang_ms=15000))

    _, client = moni_factory("faults")
    upgrade_to_pro(client)

    h_gpu = client.create_host(gpu_node.to_host_payload(alias="gpu-01", tags=["GPU"])).require_ok()["id"]
    h_perm = client.create_host(perm_node.to_host_payload(alias="perm-01", tags=["测试"])).require_ok()["id"]
    h_min = client.create_host(min_node.to_host_payload(alias="min-01", tags=["云端"])).require_ok()["id"]
    h_auth = client.create_host(auth_node.to_host_payload(alias="auth-01")).require_ok()["id"]
    client.create_host(hang_node.to_host_payload(alias="hang-01")).require_ok()

    # Healthy nodes MUST reach online promptly even while hang-01 hangs (EC6)!
    def _ready_state():
        st = client.get_state().require_ok()
        if all(st["runtime"].get(hid, {}).get("status") == "online" for hid in (h_gpu, h_perm, h_min)) and st["runtime"].get(h_auth, {}).get("status") == "auth_failed":
            return st
        return None

    state = wait_until(
        _ready_state,
        timeout=12.0,
        desc="healthy hosts online + auth_failed isolated despite hang-01",
    )

    # P5 GPU metrics present on gpu-01, unsupported on min-01 (EC3)
    assert state["runtime"][h_gpu]["last_snapshot"]["gpu"]["state"] == "ok"
    assert len(state["runtime"][h_gpu]["last_snapshot"]["gpu"]["devices"]) == 2
    assert state["runtime"][h_min]["last_snapshot"]["gpu"]["state"] == "unsupported"
    assert state["runtime"][h_min]["last_snapshot"]["docker"]["state"] == "unsupported"

    # EC4: perm-01 stays online with Docker module-scoped permission_denied
    assert state["runtime"][h_perm]["status"] == "online"
    assert state["runtime"][h_perm]["last_snapshot"]["docker"]["state"] == "permission_denied"

    # H3: auth-01 has readable error message & hint
    assert state["runtime"][h_auth]["error"]["code"] == "ERR_AUTH_FAILED"
    assert state["runtime"][h_auth]["error"]["hint_zh"] != ""

    # P8: Take min-01 offline -> status becomes unreachable, last_snapshot MUST NOT be zeroed!
    prev_cpu = state["runtime"][h_min]["last_snapshot"]["cpu_percent"]
    assert prev_cpu > 0
    mockssh_farm.client.set_offline("min-01", True)
    client.trigger_refresh(h_min).require_ok()

    rt_off = wait_until(
        lambda: (
            rt if (rt := client.get_state().require_ok()["runtime"].get(h_min, {})).get("status") == "unreachable"
            else None
        ),
        desc="min-01 unreachable",
    )
    assert rt_off["last_snapshot"] is not None
    assert rt_off["last_snapshot"]["cpu_percent"] == prev_cpu

    # Bring min-01 back online -> auto-recovers
    mockssh_farm.client.set_offline("min-01", False)
    client.trigger_refresh(h_min).require_ok()
    wait_until(
        lambda: client.get_state().require_ok()["runtime"].get(h_min, {}).get("status") == "online",
        desc="min-01 recovered to online",
    )

    # H3: Host key rotation triggers ERR_HOST_KEY_MISMATCH
    mockssh_farm.client.rotate_host_key("min-01")
    client.trigger_refresh(h_min).require_ok()
    rt_hk = wait_until(
        lambda: (
            rt if (rt := client.get_state().require_ok()["runtime"].get(h_min, {})).get("error")
            and rt["error"].get("code") == "ERR_HOST_KEY_MISMATCH"
            else None
        ),
        desc="ERR_HOST_KEY_MISMATCH after host key rotation",
    )
    assert rt_hk["status"] == "auth_failed"

    # H3: Overly permissive key file (0644) returns ERR_KEY_PERMISSIONS
    bad_key = tmp_path / "bad_id_ed25519"
    bad_key.write_text("dummy-key", encoding="utf-8")
    os.chmod(bad_key, 0o644)
    perm_test = client.test_host({
        "kind": "ssh",
        "hostname": min_node.host,
        "port": min_node.port,
        "username": min_node.username,
        "auth_method": "key_file",
        "key_path": str(bad_key),
    }).require_ok()
    assert perm_test["ok"] is False
    assert perm_test["error"]["code"] == "ERR_KEY_PERMISSIONS"


@pytest.mark.tier1
def test_t1_to_t6_tasks_progress_log_tail_and_history(moni_factory, mockssh_farm):
    """T1–T6 + EC5: Process, Docker, Probe tasks, progress bar parsing, 5000-line log tail, completion history."""
    node = mockssh_farm.create_node(profile_dual_rtx4090_gpu_host(name="ml-01"))
    log_node = mockssh_farm.create_node(profile_large_log_host(name="log-01", line_count=5000))
    _, client = moni_factory("tasks_e2e")
    upgrade_to_pro(client)

    h_ml = client.create_host(node.to_host_payload(alias="ml-01")).require_ok()["id"]
    h_log = client.create_host(log_node.to_host_payload(alias="log-01")).require_ok()["id"]
    wait_until(
        lambda: client.get_state().require_ok()["runtime"].get(h_ml, {}).get("status") == "online",
        desc="ml-01 online",
    )

    # Process task
    t_proc = client.request("POST", "/api/tasks", json_body={
        "name": "PyTorch Train",
        "host_id": h_ml,
        "source_type": "process",
        "match_pattern": "train.py",
        "log_path": "/var/log/train.log",
    }).require_ok()["id"]

    # Docker task
    t_dock = client.request("POST", "/api/tasks", json_body={
        "name": "Container pytorch-train",
        "host_id": h_ml,
        "source_type": "docker",
        "container_name": "pytorch-train",
    }).require_ok()["id"]

    # Custom probe task with progress output ("Step 420/1000 (42%)")
    t_probe = client.request("POST", "/api/tasks", json_body={
        "name": "Train Progress Probe",
        "host_id": h_ml,
        "source_type": "probe",
        "probe_command": "cat /tmp/train.status",
        "log_path": "/var/log/train.log",
    }).require_ok()["id"]

    # Large log task
    t_biglog = client.request("POST", "/api/tasks", json_body={
        "name": "Batch Worker",
        "host_id": h_log,
        "source_type": "process",
        "match_pattern": "batch_worker.py",
        "log_path": "/var/log/moni-job.log",
    }).require_ok()["id"]

    client.trigger_refresh().require_ok()

    def _tasks_ready():
        s = client.get_state().require_ok()
        if (
            s["task_runtime"].get(t_proc, {}).get("state") == "running"
            and s["task_runtime"].get(t_dock, {}).get("state") == "running"
            and s["task_runtime"].get(t_probe, {}).get("progress_percent") == 42.0
        ):
            return s
        return None

    st = wait_until(
        _tasks_ready,
        desc="all 3 tasks running with 42% progress",
    )
    assert st["task_runtime"][t_probe]["state"] == "running"

    # T4 + EC5: Fetch last 50 lines of 5000-line log
    log_resp = client.request("GET", f"/api/tasks/{t_biglog}/logs", params={"lines": 50}).require_ok()
    assert len(log_resp["lines"]) == 50
    assert "LINE 5000:" in log_resp["lines"][-1]

    # T5: Finish process -> transitions to succeeded + recorded in /api/tasks/history
    mockssh_farm.client.update_profile("ml-01", {"processes": []})
    client.trigger_refresh(h_ml).require_ok()
    wait_until(
        lambda: client.get_state().require_ok()["task_runtime"].get(t_proc, {}).get("state") == "succeeded",
        desc="process task succeeded",
    )
    hist = client.request("GET", "/api/tasks/history").require_ok()
    assert any(h["task_id"] == t_proc and h["final_state"] == "succeeded" for h in hist)


@pytest.mark.tier2
def test_alerts_webhook_q3_guardrail_licensing_and_secret_audit(
    moni_factory, mockssh_farm, webhook_receiver
):
    """AC4 + AC5 + A1–A6 + Q3 + EC1–EC2 + §5 Licensing + Origin/Host security guards."""
    node = mockssh_farm.create_node(profile_healthy_web_host(name="prod-sec-01"))
    proc, client = moni_factory("sec_and_alerts")

    # 1. Security: Cross-origin & Spoofed Host rejected with 403
    assert client.send_cross_origin("POST", "/api/refresh", json_body={}).status == 403
    assert client.send_with_spoofed_host("GET", "/api/health").status == 403

    # 2. Free tier gating (§5): 1st host allowed, 2nd host -> 403 PRO_REQUIRED
    secret_pw = node.password
    h1 = client.create_host(node.to_host_payload(alias="prod-sec-01")).require_ok()["id"]
    res_h2 = client.create_host({"alias": "second", "kind": "local", "hostname": "127.0.0.1"})
    assert res_h2.status == 403
    assert res_h2.json()["error"] == "PRO_REQUIRED"

    # Free tier blocks custom actions & config export
    assert client.request("POST", "/api/actions", json_body={
        "name": "Restart", "command": "echo restarted", "scope_type": "all", "is_read_only": False,
    }).status == 403
    assert client.request("GET", "/api/config/export").status == 403

    # 3. Upgrade to Pro & verify Q3 backend confirmation guardrail
    upgrade_to_pro(client)
    act = client.request("POST", "/api/actions", json_body={
        "name": "Restart Nginx",
        "command": "echo ok",
        "scope_type": "all",
        "is_read_only": False,
    }).require_ok()
    assert act["require_confirmation"] is True

    unconfirmed = client.request(
        "POST", f"/api/hosts/{h1}/actions/{act['id']}/run", json_body={"confirmed": False}
    )
    assert unconfirmed.status == 400
    assert unconfirmed.json()["error"] == "CONFIRMATION_REQUIRED"

    confirmed = client.request(
        "POST",
        f"/api/hosts/{h1}/actions/{act['id']}/run",
        json_body={"confirmed": True, "target_host_name": "prod-sec-01"},
    ).require_ok()
    assert confirmed["exit_code"] == 0
    assert "ok" in confirmed["stdout"]

    # 4. Sustained CPU alert + HMAC-signed Webhook delivery (A1, A3, A6)
    wh_secret = "whsec_MoniTestSecret_2026!"
    client.request("PUT", "/api/alerts/rules", json_body={
        "cpu_threshold": 50,
        "sustained_duration_sec": 1,
        "cooldown_sec": 300,
        "webhook_enabled": True,
        "webhook_url": webhook_receiver.url,
        "webhook_secret": wh_secret,
    }).require_ok()

    mockssh_farm.client.update_profile("prod-sec-01", {"cpu_percent": 92.5})
    client.trigger_refresh(h1).require_ok()
    time.sleep(1.3)
    client.trigger_refresh(h1).require_ok()

    req = wait_until(
        lambda: (reqs[-1] if (reqs := webhook_receiver.requests()) else None),
        timeout=10.0,
        desc="HMAC-signed webhook delivery",
    )
    sig_hdr = req.headers_lower.get("x-moni-signature", "")
    expected_sig = "sha256=" + hmac.new(wh_secret.encode(), req.raw_body, hashlib.sha256).hexdigest()
    assert sig_hdr == expected_sig

    # 5. EC1 & EC2: Local offline & sleep/wake banners
    off_sys = client.request("POST", "/api/system/lifecycle", json_body={"event": "network_offline"}).require_ok()
    assert off_sys["local_offline"] is True
    assert "本机离线" in off_sys["banner_zh"]
    client.request("POST", "/api/system/lifecycle", json_body={"event": "network_online"}).require_ok()

    # 6. AC5 Secret-Leak Audit across config.json, export, state, and diagnostics!
    export_text = client.request("GET", "/api/config/export").text
    state_text = client.get_state().text
    diag_text = client.request("GET", "/api/diagnostics").text
    config_disk = (proc.data_dir / "config.json").read_text(encoding="utf-8")

    for secret in (secret_pw, wh_secret):
        assert secret not in export_text, "Secret leaked in config export!"
        assert secret not in state_text, "Secret leaked in /api/state!"
        assert secret not in diag_text, "Secret leaked in /api/diagnostics!"
        assert secret not in config_disk, "Secret leaked in config.json on disk!"


@pytest.mark.tier3
def test_playwright_ui_full_interactive_flows(moni_factory, mockssh_farm, playwright_browser):
    """Real Chromium UI test on 127.0.0.1: MenuBar, right-click menu, Host GPU/Docker/Sparklines, Tasks/Logs, Q3 Modal, Settings."""
    gpu_node = mockssh_farm.create_node(profile_dual_rtx4090_gpu_host(name="gpu-train-01"))
    web_node = mockssh_farm.create_node(profile_healthy_web_host(name="prod-web-01"))
    _, client = moni_factory("pw_ui")
    upgrade_to_pro(client)

    h_gpu = client.create_host(gpu_node.to_host_payload(alias="gpu-train-01", tags=["GPU"], pinned=True)).require_ok()["id"]
    client.create_host(web_node.to_host_payload(alias="prod-web-01", tags=["云端"])).require_ok()
    t_probe = client.request("POST", "/api/tasks", json_body={
        "name": "LLM Fine-Tune",
        "host_id": h_gpu,
        "source_type": "probe",
        "probe_command": "cat /tmp/train.status",
        "log_path": "/var/log/train.log",
    }).require_ok()["id"]
    act = client.request("POST", "/api/actions", json_body={
        "name": "Flush Cache",
        "command": "echo flushed",
        "scope_type": "all",
        "is_read_only": False,
        "show_output": True,
    }).require_ok()["id"]

    client.request("PUT", "/api/preferences", json_body={"onboarding_completed": True}).require_ok()
    client.trigger_refresh().require_ok()
    wait_until(
        lambda: client.get_state().require_ok()["runtime"].get(h_gpu, {}).get("status") == "online",
        desc="gpu-train-01 online before UI test",
    )

    console_errors: list[str] = []
    page_errors: list[str] = []

    ctx = playwright_browser.new_context(viewport={"width": 1280, "height": 800}, device_scale_factor=2)
    page = ctx.new_page()
    page.on("console", lambda msg: console_errors.append(msg.text) if msg.type == "error" else None)
    page.on("pageerror", lambda err: page_errors.append(str(err)))

    try:
        page.goto(client.base_url, wait_until="networkidle")
        page.get_by_test_id("moni-popover").wait_for(state="visible", timeout=10000)

        # Expand GPU host card and assert GPU & Docker visible
        page.get_by_test_id(f"host-toggle-{h_gpu}").click()
        page.get_by_test_id(f"host-gpu-{h_gpu}").wait_for(state="visible")
        assert "RTX 4090" in page.get_by_test_id(f"host-gpu-{h_gpu}").inner_text()

        # Trigger Q3 Confirmation Modal & confirm execution
        page.get_by_test_id(f"custom-action-{h_gpu}-{act}").click()
        page.get_by_test_id("confirm-action-modal").wait_for(state="visible")
        assert "gpu-train-01" in page.get_by_test_id("confirm-target-host").inner_text()
        page.get_by_test_id("confirm-action-submit").click()
        page.get_by_test_id(f"action-output-{h_gpu}-{act}").wait_for(state="visible")
        assert "flushed" in page.get_by_test_id(f"action-output-{h_gpu}-{act}").inner_text()

        # Switch to Tasks tab, verify 42% progress bar, open Log Viewer
        page.get_by_test_id("tab-tasks").click()
        page.get_by_test_id(f"task-progress-{t_probe}").wait_for(state="visible")
        page.get_by_test_id(f"task-logs-btn-{t_probe}").click()
        page.get_by_test_id("log-viewer-modal").wait_for(state="visible")
        assert "Step 420/1000" in page.get_by_test_id("log-content-pre").inner_text()
        page.get_by_test_id("log-close-btn").click()

        # Right-click MenuBar Status Item -> 5-item quick menu (M4)
        page.get_by_test_id("menubar-status-item").click(button="right")
        page.get_by_test_id("menubar-context-menu").wait_for(state="visible")
        page.get_by_test_id("ctx-preferences").click()
        page.get_by_test_id("settings-modal").wait_for(state="visible")

        # Verify License tab renders 8-row comparison matrix
        page.get_by_test_id("settings-nav-license").click()
        page.get_by_test_id("settings-tab-license").wait_for(state="visible")
        assert "可监控主机数" in page.get_by_test_id("settings-tab-license").inner_text()

        assert not page_errors, f"Uncaught page errors: {page_errors}"
        assert not console_errors, f"Console errors: {console_errors}"
    finally:
        ctx.close()
