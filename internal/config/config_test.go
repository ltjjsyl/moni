package config

import (
	"os"
	"strings"
	"testing"

	"github.com/ltjjsyl/moni/internal/model"
)

func TestManager_SaveLoadRedactedExportImport(t *testing.T) {
	dir := t.TempDir()
	mgr := NewManager(dir)

	cfg, err := mgr.Load()
	if err != nil {
		t.Fatalf("Load missing file should succeed with defaults: %v", err)
	}
	if cfg.Preferences.RefreshPreset != model.Refresh15s {
		t.Fatalf("unexpected default refresh preset: %s", cfg.Preferences.RefreshPreset)
	}

	h := model.NewSSHHostConfig("host_1", "prod-web", "10.0.0.1", "deploy", 22)
	h.CredentialID = "cred_secret_1"
	h.Tags = []string{"云端", "prod"}
	cfg.Hosts = append(cfg.Hosts, h)
	cfg.Alerts.WebhookURL = "https://user:pass@hooks.example.com/alert"
	if err := mgr.Save(cfg); err == nil {
		t.Fatalf("expected Save to reject embedded credentials in webhook_url")
	}

	cfg.Alerts.WebhookURL = "https://hooks.example.com/alert?token=abc"
	cfg.Alerts.WebhookCredentialID = "cred_wh_1"
	cfg.Preferences.LicenseTier = model.LicenseTierPro
	cfg.Preferences.LicenseKeyMasked = "MONI-PRO-****-****-1234"

	if err := mgr.Save(cfg); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	info, err := os.Stat(mgr.Path())
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 config.json, got %o", info.Mode().Perm())
	}

	expBytes, err := mgr.ExportRedactedJSON()
	if err != nil {
		t.Fatalf("ExportRedactedJSON failed: %v", err)
	}
	expStr := string(expBytes)
	for _, forbidden := range []string{"cred_secret_1", "cred_wh_1", "MONI-PRO-", "token=abc"} {
		if strings.Contains(expStr, forbidden) {
			t.Fatalf("redacted export leaked %q: %s", forbidden, expStr)
		}
	}

	// Merge import must preserve local CredentialID & LicenseTier
	merged, err := mgr.Import(expBytes, model.ImportModeMerge)
	if err != nil {
		t.Fatalf("Import merge failed: %v", err)
	}
	if len(merged.Hosts) != 1 || merged.Hosts[0].CredentialID != "cred_secret_1" {
		t.Fatalf("merge import should preserve local credential_id: %+v", merged.Hosts)
	}
	if merged.Preferences.LicenseTier != model.LicenseTierPro {
		t.Fatalf("merge import should preserve local license tier")
	}

	// Reject plaintext secret fields on import
	badJSON := []byte(`{"schema_version":1,"hosts":[{"id":"h2","alias":"x","kind":"ssh","hostname":"1.2.3.4","port":22,"username":"u","auth_method":"password","password":"leaked"}]}`)
	if _, err := mgr.Import(badJSON, model.ImportModeMerge); err == nil {
		t.Fatalf("expected error rejecting plaintext password in import")
	}
}
