package licensing

import (
	"testing"

	"github.com/ltjjsyl/moni/internal/model"
)

func TestLicensing_FreeVsProMatrixAndKeys(t *testing.T) {
	key := GenerateLicenseKey("test-seed-2026")
	if err := ValidateLicenseKey(key); err != nil {
		t.Fatalf("generated key failed validation: %v", err)
	}
	if err := ValidateLicenseKey("MONI-PRO-AAAA-BBBB-0000"); err == nil {
		t.Fatalf("expected invalid checksum key to fail")
	}

	mgr := NewManager(model.LicenseTierFree, "")
	if err := mgr.CheckHostLimit(0); err != nil {
		t.Fatalf("free tier should allow 1st host: %v", err)
	}
	if err := mgr.CheckHostLimit(1); err == nil {
		t.Fatalf("free tier must block 2nd host")
	}
	if err := mgr.CheckTaskCreate(0, model.TaskSourceProcess); err != nil {
		t.Fatalf("free tier should allow 1st process task: %v", err)
	}
	if err := mgr.CheckTaskCreate(0, model.TaskSourceDocker); err == nil {
		t.Fatalf("free tier must block docker task")
	}
	if err := mgr.CheckTaskCreate(1, model.TaskSourceProcess); err == nil {
		t.Fatalf("free tier must block 2nd process task")
	}
	if err := mgr.CheckGPUDockerView(); err == nil {
		t.Fatalf("free tier must block GPU/Docker full view")
	}

	status, err := mgr.ActivateKey(key)
	if err != nil {
		t.Fatalf("ActivateKey failed: %v", err)
	}
	if status.Tier != model.LicenseTierPro || !status.Activated || status.Limits.MaxHosts != -1 {
		t.Fatalf("unexpected Pro status: %+v", status)
	}
	if err := mgr.CheckHostLimit(50); err != nil {
		t.Fatalf("Pro should allow unlimited hosts: %v", err)
	}
	if err := mgr.CheckTaskCreate(20, model.TaskSourceProbe); err != nil {
		t.Fatalf("Pro should allow unlimited probe tasks: %v", err)
	}
	if err := mgr.CheckGPUDockerView(); err != nil {
		t.Fatalf("Pro should unlock GPU/Docker views: %v", err)
	}
}
