package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ltjjsyl/moni/internal/model"
)

func TestStore_BoundedRingsAndPersistence(t *testing.T) {
	dir := t.TempDir()
	st := New(Options{
		DataDir:        dir,
		MaxTrendPoints: 5,
		MaxTaskHistory: 3,
		MaxAlertEvents: 3,
		MaxDiagLogs:    4,
		RetentionMin:   60,
	})

	now := time.Now().UTC()
	for i := 0; i < 8; i++ {
		st.AddTrendPoint("host_1", model.TrendPoint{
			Timestamp:  now.Add(time.Duration(i-7) * time.Minute),
			CPUPercent: float64(10 * i),
			MemPercent: float64(5 * i),
		})
	}
	pts := st.GetTrends("host_1", time.Hour)
	if len(pts) != 5 {
		t.Fatalf("expected 5 bounded trend points, got %d", len(pts))
	}
	if pts[0].CPUPercent != 30 || pts[4].CPUPercent != 70 {
		t.Fatalf("unexpected ring order: first=%.0f last=%.0f", pts[0].CPUPercent, pts[4].CPUPercent)
	}

	for i := 0; i < 5; i++ {
		st.AddTaskHistory(model.TaskHistoryEntry{
			ID:         string(rune('a' + i)),
			TaskID:     "t1",
			TaskName:   "build",
			FinalState: model.TaskStateSucceeded,
			StartedAt:  now.Add(-time.Minute),
			EndedAt:    now,
		})
	}
	hist := st.GetTaskHistory(10)
	if len(hist) != 3 || hist[0].ID != "e" || hist[2].ID != "c" {
		t.Fatalf("unexpected task history: %+v", hist)
	}

	st.AddAlertEvent(model.AlertEvent{ID: "a1", Severity: model.AlertSeverityWarning, Category: model.AlertCategoryCPU})
	st.AddAlertEvent(model.AlertEvent{ID: "a2", Severity: model.AlertSeverityCritical, Category: model.AlertCategoryHostOffline})
	st.AddAlertEvent(model.AlertEvent{ID: "a3", Severity: model.AlertSeverityInfo, Category: model.AlertCategoryHostRecovery, SuppressedReason: model.SuppressDND})
	if got := st.UnreadAlertCount(); got != 2 {
		t.Fatalf("expected 2 unread unsuppressed alerts, got %d", got)
	}
	st.MarkAlertsRead([]string{"a1"}, false)
	if got := st.UnreadAlertCount(); got != 1 {
		t.Fatalf("expected 1 unread after marking a1, got %d", got)
	}

	if err := st.Save(); err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	info, err := os.Stat(filepath.Join(dir, StateFilename))
	if err != nil {
		t.Fatalf("state.json missing: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions, got %o", info.Mode().Perm())
	}

	st2 := New(Options{DataDir: dir, MaxTrendPoints: 5, MaxTaskHistory: 3, MaxAlertEvents: 3})
	if err := st2.Load(); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if len(st2.GetTrends("host_1", time.Hour)) != 5 {
		t.Fatalf("expected 5 trends after reload")
	}
	if len(st2.GetTaskHistory(10)) != 3 {
		t.Fatalf("expected 3 task history entries after reload")
	}
	if st2.UnreadAlertCount() != 1 {
		t.Fatalf("expected 1 unread alert after reload")
	}
}

func TestStore_DiagnosticsRedaction(t *testing.T) {
	st := New(Options{MaxDiagLogs: 10})
	st.AddDiagLog("error", "sshpool", "host_1",
		"connect failed password=SuperSecret123! Authorization: Bearer tok_live_999 https://alice:myPass@hooks.example.com/hook -----BEGIN OPENSSH PRIVATE KEY-----\nSECRETKEYDATA\n-----END OPENSSH PRIVATE KEY-----",
		map[string]string{"password": "raw", "host": "prod-1", "webhook_secret": "whsec_123"},
	)

	bundle := st.BuildDiagnostics("0.1.0")
	if !bundle.Redacted || bundle.PrivacyNoticeZH == "" || bundle.PrivacyNoticeEN == "" {
		t.Fatalf("missing privacy notice or redacted flag")
	}
	if len(bundle.Entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(bundle.Entries))
	}
	msg := bundle.Entries[0].Message
	for _, forbidden := range []string{"SuperSecret123", "tok_live_999", "myPass", "SECRETKEYDATA"} {
		if strings.Contains(msg, forbidden) {
			t.Fatalf("secret leaked in diagnostic message: %q found in %q", forbidden, msg)
		}
	}
	if bundle.Entries[0].Fields["password"] != "[REDACTED]" || bundle.Entries[0].Fields["webhook_secret"] != "[REDACTED]" {
		t.Fatalf("sensitive fields not redacted: %+v", bundle.Entries[0].Fields)
	}
}
