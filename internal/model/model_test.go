package model_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/ltjjsyl/moni/internal/model"
)

func TestHostConfigAndRuntimeJSONContract(t *testing.T) {
	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)

	host := model.NewSSHHostConfig("host_1", "prod-web-01", "127.0.0.1", "deploy", 2222)
	host.KeyPath = "/path/to/id_ed25519"
	host.CredentialID = "cred_abc"
	host.Tags = []string{"云端", "prod"}

	view := model.HostAPIView{
		HostConfig: host,
		CredentialFlags: model.CredentialFlags{
			HasPassword:   true,
			HasPassphrase: false,
			HasPrivateKey: true,
		},
	}

	raw, err := json.Marshal(view)
	if err != nil {
		t.Fatalf("marshal HostAPIView: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal to map: %v", err)
	}

	requiredKeys := []string{
		"id", "alias", "kind", "hostname", "port", "username",
		"auth_method", "key_path", "credential_id", "host_key_policy",
		"tags", "pinned", "sort_order", "enabled", "paused", "muted",
		"refresh_interval_sec", "watched_mounts", "selected_mount", "modules",
		"has_password", "has_passphrase", "has_private_key",
	}
	for _, k := range requiredKeys {
		if _, ok := m[k]; !ok {
			t.Errorf("expected key %q in HostAPIView JSON, got: %s", k, string(raw))
		}
	}

	var decoded model.HostAPIView
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal HostAPIView: %v", err)
	}
	if decoded.ID != host.ID || decoded.Port != 2222 || !decoded.HasPassword || !decoded.HasPrivateKey {
		t.Fatalf("HostAPIView round-trip mismatch: %+v", decoded)
	}

	// HostRuntimeState with full snapshot & error
	rt := model.HostRuntimeState{
		HostID:        "host_1",
		Status:        model.HostStatusOnline,
		Fetching:      false,
		LastGoodAt:    &now,
		LastAttemptAt: &now,
		Error:         nil,
		LastSnapshot: &model.HostMetricsSnapshot{
			CollectedAt: now,
			OS:          "Linux 6.8.0 x86_64",
			CPUPercent:  34.2,
			CPUCores:    8,
			Memory:      model.MemoryMetrics{UsedBytes: 4294967296, TotalBytes: 17179869184, Percent: 25.0},
			Swap:        model.SwapMetrics{UsedBytes: 0, TotalBytes: 4294967296, Percent: 0.0},
			Load:        model.LoadMetrics{Load1: 0.82, Load5: 0.65, Load15: 0.51},
			UptimeSec:   1221720,
			Disks:       []model.DiskMetrics{{Mount: "/", Filesystem: "/dev/sda1", UsedBytes: 21474836480, TotalBytes: 107374182400, Percent: 20.0}},
			Network:     model.NetworkMetrics{RxBytesPerSec: 125000, TxBytesPerSec: 48000},
			GPU: model.GPUMetrics{
				State: model.GPUStateOK,
				Devices: []model.GPUDevice{{
					Index: 0, Name: "RTX 4090", UtilPercent: 72,
					VRAMUsedMB: 14200, VRAMTotalMB: 24576, TempC: 68, PowerW: 295, PowerLimitW: 450,
				}},
			},
			Docker: model.DockerMetrics{
				State: model.DockerStateOK, Running: 3, Stopped: 1, Abnormal: 0,
				Containers: []model.DockerContainer{{
					ID: "abc", Name: "nginx", Image: "nginx:1.27", State: "running",
					Status: "Up 3 days (healthy)", RunningFor: "3 days", Abnormal: false,
				}},
			},
			Processes: []model.ProcessInfo{{
				PID: 1234, CPUPercent: 18.5, MemPercent: 4.2, ElapsedSec: 3600,
				Comm: "python3", Args: "python3 train.py",
			}},
		},
	}

	rtBytes, err := json.Marshal(rt)
	if err != nil {
		t.Fatalf("marshal HostRuntimeState: %v", err)
	}
	var rtOut model.HostRuntimeState
	if err := json.Unmarshal(rtBytes, &rtOut); err != nil {
		t.Fatalf("unmarshal HostRuntimeState: %v", err)
	}
	if rtOut.LastSnapshot == nil || rtOut.LastSnapshot.GPU.Devices[0].Name != "RTX 4090" {
		t.Fatalf("HostRuntimeState round-trip mismatch: %+v", rtOut)
	}

	local := model.NewLocalHostConfig("local_1", "")
	if local.Kind != model.HostKindLocal || local.Alias != "localhost" || local.Port != 0 {
		t.Fatalf("unexpected local host defaults: %+v", local)
	}
}

func TestQuickActionConfigConfirmationDefault(t *testing.T) {
	// Constructor defaults
	mutAction := model.NewQuickActionConfig("a1", "Restart Nginx", "sudo systemctl restart nginx", model.ActionScopeHost, "h1", false)
	if !mutAction.RequireConfirmation {
		t.Fatal("non-read-only QuickActionConfig must default RequireConfirmation=true")
	}
	roAction := model.NewQuickActionConfig("a2", "Tail Syslog", "tail -n 20 /var/log/syslog", model.ActionScopeHost, "h1", true)
	if roAction.RequireConfirmation {
		t.Fatal("read-only QuickActionConfig should default RequireConfirmation=false")
	}

	// JSON unmarshal: omitted require_confirmation on non-read-only MUST default to true (Q3)
	var omittedMut model.QuickActionConfig
	err := json.Unmarshal([]byte(`{
		"id": "a3",
		"name": "Clean Cache",
		"command": "rm -rf /tmp/cache/*",
		"scope_type": "all",
		"is_read_only": false
	}`), &omittedMut)
	if err != nil {
		t.Fatalf("unmarshal omittedMut: %v", err)
	}
	if !omittedMut.RequireConfirmation {
		t.Fatal("omitted require_confirmation with is_read_only=false must default to true")
	}
	if omittedMut.TimeoutSec != 15 {
		t.Fatalf("omitted timeout_sec must default to 15, got %d", omittedMut.TimeoutSec)
	}

	// Explicit require_confirmation=false MUST still be honored
	var explicitFalse model.QuickActionConfig
	err = json.Unmarshal([]byte(`{
		"id": "a4",
		"name": "Restart Dev",
		"command": "systemctl restart dev",
		"scope_type": "host",
		"scope_target": "dev1",
		"timeout_sec": 30,
		"is_read_only": false,
		"require_confirmation": false
	}`), &explicitFalse)
	if err != nil {
		t.Fatalf("unmarshal explicitFalse: %v", err)
	}
	if explicitFalse.RequireConfirmation {
		t.Fatal("explicit require_confirmation=false should be respected")
	}
	if explicitFalse.TimeoutSec != 30 {
		t.Fatalf("expected timeout 30, got %d", explicitFalse.TimeoutSec)
	}

	// Omitted require_confirmation on read-only defaults to false
	var omittedRO model.QuickActionConfig
	err = json.Unmarshal([]byte(`{
		"id": "a5",
		"name": "Uptime",
		"command": "uptime",
		"scope_type": "all",
		"is_read_only": true
	}`), &omittedRO)
	if err != nil {
		t.Fatalf("unmarshal omittedRO: %v", err)
	}
	if omittedRO.RequireConfirmation {
		t.Fatal("omitted require_confirmation with is_read_only=true should default to false")
	}
}

func TestTypedErrorAndProRequiredError(t *testing.T) {
	constructors := []*model.TypedError{
		model.NewAuthFailedError("ssh: unable to authenticate"),
		model.NewHostKeyMismatchError("prod-1", "SHA256:abc"),
		model.NewHostKeyUnknownError("prod-1"),
		model.NewKeyPermissionsError("~/.ssh/id_rsa", "0644"),
		model.NewKeyInvalidError("cannot decode"),
		model.NewAgentUnavailableError("SSH_AUTH_SOCK unset"),
		model.NewConnectionTimeoutError("prod-1", 10),
		model.NewConnectionRefusedError("prod-1", 22),
		model.NewHostUnreachableError("prod-1", "no route"),
		model.NewLocalOfflineError(),
		model.NewPermissionDeniedError("Docker", "permission denied"),
		model.NewCommandTimeoutError(15),
		model.NewConfirmationRequiredError("prod-1"),
		model.NewVaultDecryptFailedError("cipher auth failed"),
		model.NewVaultCorruptError("bad json"),
		model.NewVaultLockedError(),
		model.NewCredentialNotFoundError("cred_1"),
		model.NewConfigInvalidError("端口无效", "invalid port"),
		model.NewConfigSecretForbiddenError("password"),
		model.NewConfigImportInvalidError("bad schema"),
		model.NewLicenseInvalidError("bad checksum"),
	}

	for _, te := range constructors {
		if te.Code == "" || te.MessageZH == "" || te.MessageEN == "" || te.HintZH == "" || te.HintEN == "" {
			t.Errorf("TypedError missing bilingual fields: %+v", te)
		}
		if !strings.Contains(te.Error(), string(te.Code)) {
			t.Errorf("TypedError.Error() should include code %s, got %q", te.Code, te.Error())
		}
		b, err := json.Marshal(te)
		if err != nil {
			t.Fatalf("marshal TypedError %s: %v", te.Code, err)
		}
		var out model.TypedError
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatalf("unmarshal TypedError %s: %v", te.Code, err)
		}
		if out != *te {
			t.Errorf("TypedError round-trip mismatch: got %+v want %+v", out, *te)
		}
	}

	proErr := model.NewProRequiredError("gpu_docker_views", "升级 Pro 解锁 GPU 与 Docker 视图", "Upgrade to Pro to unlock GPU & Docker views")
	b, err := json.Marshal(proErr)
	if err != nil {
		t.Fatalf("marshal ProRequiredError: %v", err)
	}
	var m map[string]string
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal ProRequiredError map: %v", err)
	}
	if m["error"] != "PRO_REQUIRED" || m["feature"] != "gpu_docker_views" || m["message_zh"] == "" || m["message_en"] == "" {
		t.Fatalf("ProRequiredError wire contract mismatch: %s", string(b))
	}
	if !strings.Contains(proErr.Error(), "PRO_REQUIRED") {
		t.Fatalf("ProRequiredError.Error() = %q", proErr.Error())
	}
}

func TestAlertRuleAPIViewHidesCredentialID(t *testing.T) {
	view := model.AlertRuleAPIView{
		AlertRuleConfig: model.AlertRuleConfig{
			HostOfflineEnabled:  true,
			CPUThreshold:        85,
			WebhookEnabled:      true,
			WebhookURL:          "https://hooks.example.com/alert",
			WebhookCredentialID: "cred_secret_ref",
		},
		HasWebhookSecret: true,
	}
	b, err := json.Marshal(view)
	if err != nil {
		t.Fatalf("marshal AlertRuleAPIView: %v", err)
	}
	s := string(b)
	if strings.Contains(s, "cred_secret_ref") || strings.Contains(s, "webhook_credential_id") {
		t.Fatalf("AlertRuleAPIView MUST NOT serialize webhook_credential_id: %s", s)
	}
	if !strings.Contains(s, `"has_webhook_secret":true`) {
		t.Fatalf("AlertRuleAPIView must serialize has_webhook_secret: %s", s)
	}
}

func TestEnumsAndBundleRoundTrips(t *testing.T) {
	if !model.HostKindSSH.Valid() || model.HostKind("bad").Valid() {
		t.Fatal("HostKind.Valid failed")
	}
	if !model.AuthMethodKeyInline.Valid() || model.AuthMethod("bad").Valid() {
		t.Fatal("AuthMethod.Valid failed")
	}
	if !model.HostKeyPolicyTOFU.Valid() || model.HostKeyPolicy("bad").Valid() {
		t.Fatal("HostKeyPolicy.Valid failed")
	}
	if !model.TaskSourceProbe.Valid() || model.TaskSourceType("bad").Valid() {
		t.Fatal("TaskSourceType.Valid failed")
	}
	if !model.TaskStateTimedOut.Valid() || model.TaskState("bad").Valid() {
		t.Fatal("TaskState.Valid failed")
	}
	if !model.AlertSeverityCritical.Valid() || model.AlertSeverity("bad").Valid() {
		t.Fatal("AlertSeverity.Valid failed")
	}
	if !model.AlertCategoryTaskOvertime.Valid() || model.AlertCategory("bad").Valid() {
		t.Fatal("AlertCategory.Valid failed")
	}
	if model.Refresh15s.IntervalSec() != 15 || model.RefreshManual.IntervalSec() != 0 {
		t.Fatal("RefreshPreset.IntervalSec failed")
	}
	if !model.ImportModeMerge.Valid() || !model.ImportModeReplace.Valid() || model.ImportMode("bad").Valid() {
		t.Fatal("ImportMode.Valid failed")
	}

	now := time.Now().UTC().Truncate(time.Second)
	bundle := model.DiagnosticBundle{
		GeneratedAt:     now,
		AppVersion:      "0.1.0",
		Redacted:        true,
		PrivacyNoticeZH: "已脱敏",
		PrivacyNoticeEN: "Redacted",
		EntryCount:      1,
		Entries: []model.DiagnosticLogEntry{{
			Timestamp: now,
			Level:     "info",
			Component: "sshpool",
			HostID:    "h1",
			Message:   "connected",
			Fields:    map[string]string{"latency_ms": "12"},
		}},
	}
	b, err := json.Marshal(bundle)
	if err != nil {
		t.Fatalf("marshal DiagnosticBundle: %v", err)
	}
	var out model.DiagnosticBundle
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("unmarshal DiagnosticBundle: %v", err)
	}
	if !out.Redacted || out.EntryCount != 1 || out.PrivacyNoticeZH != "已脱敏" {
		t.Fatalf("DiagnosticBundle round-trip mismatch: %+v", out)
	}
}
