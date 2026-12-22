package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ltjjsyl/moni/internal/actions"
	"github.com/ltjjsyl/moni/internal/alerts"
	"github.com/ltjjsyl/moni/internal/config"
	"github.com/ltjjsyl/moni/internal/licensing"
	"github.com/ltjjsyl/moni/internal/model"
	"github.com/ltjjsyl/moni/internal/prober"
	"github.com/ltjjsyl/moni/internal/scheduler"
	"github.com/ltjjsyl/moni/internal/sshpool"
	"github.com/ltjjsyl/moni/internal/store"
	"github.com/ltjjsyl/moni/internal/tasks"
	"github.com/ltjjsyl/moni/internal/vault"
)

func newTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	cfgMgr := config.NewManager(dir)
	_, _ = cfgMgr.Load()
	kp, err := vault.NewKeyFileProvider(filepath.Join(dir, "vault.key"))
	if err != nil {
		t.Fatal(err)
	}
	v, err := vault.Open(filepath.Join(dir, "vault.enc"), kp)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = v.Close() })
	st := store.New(store.Options{DataDir: dir})
	lic := licensing.NewManager(model.LicenseTierFree, "")
	pool := sshpool.NewPool(filepath.Join(dir, "known_hosts"))
	t.Cleanup(pool.CloseAll)
	pb := prober.New(pool)
	tm := tasks.NewManager(pb, st)
	actExec := actions.NewExecutor(pb)
	hub := NewSSEHub()
	ae := alerts.NewEngine(st, nil, nil)
	sched := scheduler.New(cfgMgr, v, st, pool, pb, tm, ae, hub.Broadcast)

	srv := NewServer(ServerOptions{
		Version:     "test-1.0",
		ConfigMgr:   cfgMgr,
		Vault:       v,
		Store:       st,
		LicenseMgr:  lic,
		Prober:      pb,
		TasksMgr:    tm,
		ActionsExec: actExec,
		AlertsEng:   ae,
		Scheduler:   sched,
		SSEHub:      hub,
	})
	return srv, dir
}

func doReq(t *testing.T, h http.Handler, method, target string, body any, hostHdr, originHdr string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, target, &buf)
	req.Host = hostHdr
	if originHdr != "" {
		req.Header.Set("Origin", originHdr)
	}
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestAPI_SecurityGuardsAndLicensingAndSecrets(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()

	// 1. Cross-origin blocked (403)
	rec := doReq(t, h, http.MethodPost, "/api/refresh", map[string]any{}, "127.0.0.1:18492", "https://evil.example")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin, got %d", rec.Code)
	}

	// 2. Spoofed Host blocked (403)
	rec = doReq(t, h, http.MethodGet, "/api/health", nil, "evil.example", "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for spoofed Host, got %d", rec.Code)
	}

	// 3. Health OK on loopback
	rec = doReq(t, h, http.MethodGet, "/api/health", nil, "127.0.0.1:18492", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"rss_bytes"`) {
		t.Fatalf("unexpected health response: %d %s", rec.Code, rec.Body.String())
	}

	// 4. Create 1st host with secret password -> succeeds, password never returned
	rec = doReq(t, h, http.MethodPost, "/api/hosts", map[string]any{
		"alias":       "prod-01",
		"kind":        "ssh",
		"hostname":    "127.0.0.1",
		"port":        2222,
		"username":    "deploy",
		"auth_method": "password",
		"password":    "UltraSecretPass!999",
	}, "127.0.0.1:18492", "http://127.0.0.1:18492")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create 1st host failed: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "UltraSecretPass!999") {
		t.Fatalf("plaintext password leaked in response!")
	}
	if !strings.Contains(rec.Body.String(), `"has_password":true`) {
		t.Fatalf("expected has_password:true in host response: %s", rec.Body.String())
	}

	// 5. Free tier blocks 2nd host with 403 PRO_REQUIRED
	rec = doReq(t, h, http.MethodPost, "/api/hosts", map[string]any{
		"alias":    "prod-02",
		"kind":     "local",
		"hostname": "127.0.0.1",
	}, "127.0.0.1:18492", "http://127.0.0.1:18492")
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"PRO_REQUIRED"`) {
		t.Fatalf("expected 403 PRO_REQUIRED for 2nd host in Free tier, got %d %s", rec.Code, rec.Body.String())
	}

	// 6. Upgrade to Pro via valid key -> 2nd host now succeeds
	proKey := licensing.GenerateLicenseKey("api-test")
	rec = doReq(t, h, http.MethodPut, "/api/preferences", map[string]any{
		"license_key": proKey,
	}, "127.0.0.1:18492", "http://127.0.0.1:18492")
	if rec.Code != http.StatusOK {
		t.Fatalf("Pro activation failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, h, http.MethodPost, "/api/hosts", map[string]any{
		"alias":    "local-mac",
		"kind":     "local",
		"hostname": "127.0.0.1",
	}, "127.0.0.1:18492", "http://127.0.0.1:18492")
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 2nd host to succeed in Pro tier, got %d %s", rec.Code, rec.Body.String())
	}
	var host2 model.HostAPIView
	_ = json.Unmarshal(rec.Body.Bytes(), &host2)

	// 7. Create non-read-only Quick Action & verify Q3 400 CONFIRMATION_REQUIRED
	rec = doReq(t, h, http.MethodPost, "/api/actions", map[string]any{
		"name":         "Echo Test",
		"command":      "echo hi",
		"scope_type":   "all",
		"is_read_only": false,
	}, "127.0.0.1:18492", "http://127.0.0.1:18492")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create action failed: %d %s", rec.Code, rec.Body.String())
	}
	var act model.QuickActionConfig
	_ = json.Unmarshal(rec.Body.Bytes(), &act)

	rec = doReq(t, h, http.MethodPost, "/api/hosts/"+host2.ID+"/actions/"+act.ID+"/run", map[string]any{
		"confirmed": false,
	}, "127.0.0.1:18492", "http://127.0.0.1:18492")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"CONFIRMATION_REQUIRED"`) {
		t.Fatalf("expected 400 CONFIRMATION_REQUIRED, got %d %s", rec.Code, rec.Body.String())
	}

	// Confirmed with exact host alias succeeds
	rec = doReq(t, h, http.MethodPost, "/api/hosts/"+host2.ID+"/actions/"+act.ID+"/run", map[string]any{
		"confirmed":        true,
		"target_host_name": "local-mac",
	}, "127.0.0.1:18492", "http://127.0.0.1:18492")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "hi") {
		t.Fatalf("expected confirmed run to succeed, got %d %s", rec.Code, rec.Body.String())
	}

	// 8. Lifecycle network_offline banner
	rec = doReq(t, h, http.MethodPost, "/api/system/lifecycle", map[string]any{
		"event": "network_offline",
	}, "127.0.0.1:18492", "http://127.0.0.1:18492")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "本机离线/网络切换中") {
		t.Fatalf("expected local_offline banner, got %d %s", rec.Code, rec.Body.String())
	}
}
