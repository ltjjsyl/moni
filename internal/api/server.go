package api

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/ltjjsyl/moni/internal/actions"
	"github.com/ltjjsyl/moni/internal/alerts"
	"github.com/ltjjsyl/moni/internal/config"
	"github.com/ltjjsyl/moni/internal/licensing"
	"github.com/ltjjsyl/moni/internal/model"
	"github.com/ltjjsyl/moni/internal/prober"
	"github.com/ltjjsyl/moni/internal/scheduler"
	"github.com/ltjjsyl/moni/internal/sshconfig"
	"github.com/ltjjsyl/moni/internal/store"
	"github.com/ltjjsyl/moni/internal/tasks"
	"github.com/ltjjsyl/moni/internal/vault"
)

type ServerOptions struct {
	Version       string
	SSHConfigPath string
	WebFS         fs.FS
	ConfigMgr     *config.Manager
	Vault         *vault.Vault
	Store         *store.Store
	LicenseMgr    *licensing.Manager
	Prober        *prober.Prober
	TasksMgr      *tasks.Manager
	ActionsExec   *actions.Executor
	AlertsEng     *alerts.Engine
	Scheduler     *scheduler.Scheduler
	SSEHub        *SSEHub
	OnQuit        func()
}

type Server struct {
	opts ServerOptions
	mux  *http.ServeMux
}

func NewServer(opts ServerOptions) *Server {
	s := &Server{
		opts: opts,
		mux:  http.NewServeMux(),
	}
	s.registerRoutes()
	return s
}

func (s *Server) Handler() http.Handler {
	return s.securityMiddleware(s.mux)
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("/api/health", s.handleHealth)
	s.mux.HandleFunc("/api/state", s.handleState)
	s.mux.HandleFunc("/api/events", s.handleEvents)
	s.mux.HandleFunc("/api/refresh", s.handleRefresh)
	s.mux.HandleFunc("/api/ssh-config/discover", s.handleSSHDiscover)

	s.mux.HandleFunc("/api/hosts/test", s.handleHostTest)
	s.mux.HandleFunc("/api/hosts/order", s.handleHostsOrder)
	s.mux.HandleFunc("/api/hosts", s.handleHosts)
	s.mux.HandleFunc("/api/hosts/", s.handleHostSubroutes)

	s.mux.HandleFunc("/api/tasks/history", s.handleTasksHistory)
	s.mux.HandleFunc("/api/tasks", s.handleTasks)
	s.mux.HandleFunc("/api/tasks/", s.handleTaskSubroutes)

	s.mux.HandleFunc("/api/alerts/rules", s.handleAlertRules)
	s.mux.HandleFunc("/api/alerts/events/read", s.handleAlertsRead)
	s.mux.HandleFunc("/api/alerts/events", s.handleAlertEvents)
	s.mux.HandleFunc("/api/alerts/test-webhook", s.handleTestWebhook)

	s.mux.HandleFunc("/api/actions", s.handleActions)
	s.mux.HandleFunc("/api/actions/", s.handleActionByID)

	s.mux.HandleFunc("/api/preferences", s.handlePreferences)
	s.mux.HandleFunc("/api/system/lifecycle", s.handleSystemLifecycle)
	s.mux.HandleFunc("/api/system/popover", s.handleSystemPopover)

	s.mux.HandleFunc("/api/config/export", s.handleConfigExport)
	s.mux.HandleFunc("/api/config/import", s.handleConfigImport)
	s.mux.HandleFunc("/api/diagnostics", s.handleDiagnostics)

	// Static SPA frontend
	s.mux.HandleFunc("/", s.handleStatic)
}

// securityMiddleware enforces loopback Host (anti-DNS-rebinding) on all requests
// and loopback Origin validation on all mutating requests.
func (s *Server) securityMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLoopbackHost(r.Host) {
			writeJSON(w, http.StatusForbidden, map[string]string{
				"error":      "FORBIDDEN_HOST",
				"message_zh": "拒绝非本机回环 Host 访问",
				"message_en": "Forbidden non-loopback Host header",
			})
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			if !isLoopbackOrigin(origin) {
				writeJSON(w, http.StatusForbidden, map[string]string{
					"error":      "FORBIDDEN_ORIGIN",
					"message_zh": "拒绝跨源请求",
					"message_en": "Forbidden non-loopback Origin header",
				})
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
		}
		if r.Method == http.MethodOptions {
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Accept")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isLoopbackHost(hostHeader string) bool {
	if hostHeader == "" {
		return false
	}
	h := hostHeader
	if parsedHost, _, err := net.SplitHostPort(hostHeader); err == nil {
		h = parsedHost
	}
	h = strings.Trim(strings.ToLower(strings.TrimSpace(h)), "[]")
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

func isLoopbackOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	return isLoopbackHost(u.Host)
}

// ---- Health, State, Events, Refresh ----

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":    "ok",
		"version":   s.opts.Version,
		"rss_bytes": currentProcessRSSBytes(),
	})
}

type licenseStatusView struct {
	Tier      model.LicenseTier   `json:"tier"`
	KeyMasked string              `json:"key_masked"`
	Activated bool                `json:"activated"`
	MaxHosts  int                 `json:"max_hosts"`
	MaxTasks  int                 `json:"max_tasks"`
	Limits    model.LicenseLimits `json:"limits"`
	Features  map[string]bool     `json:"features"`
}

func (s *Server) buildLicenseView() licenseStatusView {
	st := s.opts.LicenseMgr.Status()
	isPro := st.Tier == model.LicenseTierPro
	// Merge backend 8-row keys and frontend granular keys cleanly
	feats := make(map[string]bool, len(st.Features)+12)
	for k, v := range st.Features {
		feats[k] = v
	}
	feats["gpu_view"] = isPro
	feats["docker_view"] = isPro
	feats["log_tail"] = isPro
	feats["custom_actions"] = isPro
	feats["advanced_tasks"] = isPro
	feats["advanced_alerts"] = isPro
	feats["tag_grouping"] = isPro
	feats["trends"] = isPro
	feats["battery_downclock"] = isPro
	feats["config_portability"] = isPro
	feats["menubar_compact"] = isPro
	feats["webhook"] = isPro

	return licenseStatusView{
		Tier:      st.Tier,
		KeyMasked: st.KeyMasked,
		Activated: st.Activated,
		MaxHosts:  st.Limits.MaxHosts,
		MaxTasks:  st.Limits.MaxTasks,
		Limits:    st.Limits,
		Features:  feats,
	}
}

func (s *Server) buildHostAPIView(h model.HostConfig) model.HostAPIView {
	var flags model.CredentialFlags
	if s.opts.Vault != nil && h.CredentialID != "" {
		vf := s.opts.Vault.HasFlags(h.CredentialID)
		flags = model.CredentialFlags{
			HasPassword:   vf.HasPassword,
			HasPassphrase: vf.HasPassphrase,
			HasPrivateKey: vf.HasPrivateKey,
		}
	}
	return model.HostAPIView{
		HostConfig:      h,
		CredentialFlags: flags,
	}
}

func (s *Server) buildAlertRuleView(rules model.AlertRuleConfig) model.AlertRuleAPIView {
	hasSec := false
	if s.opts.Vault != nil && rules.WebhookCredentialID != "" {
		hasSec = s.opts.Vault.HasFlags(rules.WebhookCredentialID).HasWebhookSecret
	}
	return model.AlertRuleAPIView{
		AlertRuleConfig:  rules,
		HasWebhookSecret: hasSec,
	}
}

func (s *Server) buildFullState() map[string]any {
	cfg := s.opts.ConfigMgr.Get()
	hosts := make([]model.HostAPIView, len(cfg.Hosts))
	for i, h := range cfg.Hosts {
		hosts[i] = s.buildHostAPIView(h)
	}
	return map[string]any{
		"hosts":           hosts,
		"runtime":         s.opts.Scheduler.AllRuntimes(),
		"tasks":           cfg.Tasks,
		"task_runtime":    s.opts.TasksMgr.AllRuntimes(),
		"alerts_unread":   s.opts.Store.UnreadAlertCount(),
		"recent_alerts":   s.opts.Store.GetAlertEvents(50),
		"actions":         cfg.Actions,
		"alert_rules":     s.buildAlertRuleView(cfg.Alerts),
		"system":          s.opts.Scheduler.SystemState(),
		"menubar_summary": s.opts.Scheduler.MenuBarSummary(),
		"preferences":     cfg.Preferences,
		"license":         s.buildLicenseView(),
	}
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, s.buildFullState())
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	s.opts.SSEHub.ServeHTTP(w, r, s.buildFullState())
}

func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		HostID string `json:"host_id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	s.opts.Scheduler.TriggerRefresh(body.HostID)
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "host_id": body.HostID})
}

// ---- SSH Discovery & Host Test ----

func (s *Server) handleSSHDiscover(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	cfg := s.opts.ConfigMgr.Get()
	existing := make(map[string]bool, len(cfg.Hosts))
	for _, h := range cfg.Hosts {
		existing[h.Alias] = true
	}
	sshPath := s.opts.SSHConfigPath
	if envPath := os.Getenv("MONI_SSH_CONFIG_PATH"); sshPath == "" && envPath != "" {
		sshPath = envPath
	}
	cands, err := sshconfig.Discover(sshPath, existing)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"candidates": cands})
}

func (s *Server) handleHostTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		HostID        string              `json:"host_id"`
		Kind          model.HostKind      `json:"kind"`
		Hostname      string              `json:"hostname"`
		Port          int                 `json:"port"`
		Username      string              `json:"username"`
		AuthMethod    model.AuthMethod    `json:"auth_method"`
		KeyPath       string              `json:"key_path"`
		Password      string              `json:"password"`
		Passphrase    string              `json:"passphrase"`
		PrivateKey    string              `json:"private_key"`
		HostKeyPolicy model.HostKeyPolicy `json:"host_key_policy"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if req.Kind == "" {
		req.Kind = model.HostKindSSH
	}
	if req.Port <= 0 && req.Kind == model.HostKindSSH {
		req.Port = 22
	}
	if req.AuthMethod == "" {
		req.AuthMethod = model.AuthMethodAuto
	}
	if req.HostKeyPolicy == "" {
		req.HostKeyPolicy = model.HostKeyPolicyTOFU
	}

	host := model.HostConfig{
		ID:            req.HostID,
		Alias:         req.Hostname,
		Kind:          req.Kind,
		Hostname:      req.Hostname,
		Port:          req.Port,
		Username:      req.Username,
		AuthMethod:    req.AuthMethod,
		KeyPath:       req.KeyPath,
		HostKeyPolicy: req.HostKeyPolicy,
		Modules:       model.DefaultHostModules(),
	}

	cred := &vault.CredentialEntry{
		Password:   req.Password,
		Passphrase: req.Passphrase,
		PrivateKey: req.PrivateKey,
	}
	// If testing an existing host without re-sending secrets, pull from vault
	if req.HostID != "" && cred.IsEmpty() && s.opts.Vault != nil {
		cfg := s.opts.ConfigMgr.Get()
		for _, h := range cfg.Hosts {
			if h.ID == req.HostID && h.CredentialID != "" {
				if stored, err := s.opts.Vault.Get(h.CredentialID); err == nil {
					cred = &stored
				}
				break
			}
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	out := s.opts.Prober.TestHost(ctx, host, cred)
	writeJSON(w, http.StatusOK, out)
}

// ---- Hosts CRUD ----

type hostUpsertReq struct {
	Alias              *string                  `json:"alias"`
	Kind               *model.HostKind          `json:"kind"`
	Hostname           *string                  `json:"hostname"`
	Port               *int                     `json:"port"`
	Username           *string                  `json:"username"`
	AuthMethod         *model.AuthMethod        `json:"auth_method"`
	KeyPath            *string                  `json:"key_path"`
	HostKeyPolicy      *model.HostKeyPolicy     `json:"host_key_policy"`
	Tags               []string                 `json:"tags"`
	Pinned             *bool                    `json:"pinned"`
	SortOrder          *int                     `json:"sort_order"`
	Enabled            *bool                    `json:"enabled"`
	Paused             *bool                    `json:"paused"`
	Muted              *bool                    `json:"muted"`
	RefreshIntervalSec *int                     `json:"refresh_interval_sec"`
	WatchedMounts      []string                 `json:"watched_mounts"`
	SelectedMount      *string                  `json:"selected_mount"`
	Modules            *model.HostModulesConfig `json:"modules"`
	// Write-only credentials
	Password   *string `json:"password"`
	Passphrase *string `json:"passphrase"`
	PrivateKey *string `json:"private_key"`
}

func (s *Server) handleHosts(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		cfg := s.opts.ConfigMgr.Get()
		views := make([]model.HostAPIView, len(cfg.Hosts))
		for i, h := range cfg.Hosts {
			views[i] = s.buildHostAPIView(h)
		}
		writeJSON(w, http.StatusOK, views)

	case http.MethodPost:
		var req hostUpsertReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		cfg := s.opts.ConfigMgr.Get()

		enabled := true
		if req.Enabled != nil {
			enabled = *req.Enabled
		}
		if enabled {
			enabledCount := 0
			for _, h := range cfg.Hosts {
				if h.Enabled {
					enabledCount++
				}
			}
			if err := s.opts.LicenseMgr.CheckHostLimit(enabledCount); err != nil {
				writeError(w, err)
				return
			}
		}

		kind := model.HostKindSSH
		if req.Kind != nil && req.Kind.Valid() {
			kind = *req.Kind
		}
		id := newID("host")
		var h model.HostConfig
		if kind == model.HostKindLocal {
			alias := "This Mac"
			if req.Alias != nil && *req.Alias != "" {
				alias = *req.Alias
			}
			h = model.NewLocalHostConfig(id, alias)
		} else {
			port := 22
			if req.Port != nil && *req.Port > 0 {
				port = *req.Port
			}
			alias := derefStr(req.Alias)
			hostname := derefStr(req.Hostname)
			if alias == "" {
				alias = hostname
			}
			h = model.NewSSHHostConfig(id, alias, hostname, derefStr(req.Username), port)
		}
		applyHostPatch(&h, req)
		h.SortOrder = len(cfg.Hosts)

		// Store any write-only secrets into AES-256-GCM vault
		if credID, err := s.ingestHostSecrets("", req); err != nil {
			writeError(w, err)
			return
		} else if credID != "" {
			h.CredentialID = credID
		}

		if _, err := s.opts.ConfigMgr.Update(func(c *config.AppConfig) error {
			c.Hosts = append(c.Hosts, h)
			return nil
		}); err != nil {
			writeError(w, err)
			return
		}

		s.opts.Scheduler.TriggerRefresh(h.ID)
		s.opts.SSEHub.Broadcast("state_sync", s.buildFullState())
		writeJSON(w, http.StatusCreated, s.buildHostAPIView(h))

	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleHostsOrder(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		IDs []string `json:"ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if _, err := s.opts.ConfigMgr.Update(func(c *config.AppConfig) error {
		byID := make(map[string]model.HostConfig, len(c.Hosts))
		for _, h := range c.Hosts {
			byID[h.ID] = h
		}
		reordered := make([]model.HostConfig, 0, len(c.Hosts))
		seen := make(map[string]bool)
		for _, id := range body.IDs {
			if h, ok := byID[id]; ok && !seen[id] {
				h.SortOrder = len(reordered)
				reordered = append(reordered, h)
				seen[id] = true
			}
		}
		for _, h := range c.Hosts {
			if !seen[h.ID] {
				h.SortOrder = len(reordered)
				reordered = append(reordered, h)
			}
		}
		c.Hosts = reordered
		return nil
	}); err != nil {
		writeError(w, err)
		return
	}
	s.opts.SSEHub.Broadcast("state_sync", s.buildFullState())
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleHostSubroutes(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/hosts/")
	parts := strings.Split(rest, "/")
	if len(parts) == 0 || parts[0] == "" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	hostID := parts[0]

	if len(parts) == 1 {
		switch r.Method {
		case http.MethodGet:
			h, ok := s.findHost(hostID)
			if !ok {
				writeNotFound(w, "host")
				return
			}
			writeJSON(w, http.StatusOK, s.buildHostAPIView(h))

		case http.MethodPut:
			var req hostUpsertReq
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			existing, ok := s.findHost(hostID)
			if !ok {
				writeNotFound(w, "host")
				return
			}
			// Check per-host mute gating (Pro)
			if req.Muted != nil && *req.Muted && !existing.Muted {
				if err := s.opts.LicenseMgr.CheckAdvancedAlerts(); err != nil {
					writeError(w, err)
					return
				}
			}
			// Check host limit if re-enabling
			if req.Enabled != nil && *req.Enabled && !existing.Enabled {
				cfg := s.opts.ConfigMgr.Get()
				enabledCount := 0
				for _, h := range cfg.Hosts {
					if h.Enabled {
						enabledCount++
					}
				}
				if err := s.opts.LicenseMgr.CheckHostLimit(enabledCount); err != nil {
					writeError(w, err)
					return
				}
			}

			updated := existing
			applyHostPatch(&updated, req)
			if credID, err := s.ingestHostSecrets(updated.CredentialID, req); err != nil {
				writeError(w, err)
				return
			} else if credID != "" {
				updated.CredentialID = credID
			}

			if _, err := s.opts.ConfigMgr.Update(func(c *config.AppConfig) error {
				for i := range c.Hosts {
					if c.Hosts[i].ID == hostID {
						c.Hosts[i] = updated
						return nil
					}
				}
				return model.NewTypedError(model.ErrNotFound, "主机不存在", "host not found", "", "")
			}); err != nil {
				writeError(w, err)
				return
			}
			s.opts.Scheduler.TriggerRefresh(hostID)
			s.opts.SSEHub.Broadcast("state_sync", s.buildFullState())
			writeJSON(w, http.StatusOK, s.buildHostAPIView(updated))

		case http.MethodDelete:
			existing, ok := s.findHost(hostID)
			if !ok {
				writeNotFound(w, "host")
				return
			}
			if _, err := s.opts.ConfigMgr.Update(func(c *config.AppConfig) error {
				filtered := c.Hosts[:0]
				for _, h := range c.Hosts {
					if h.ID != hostID {
						filtered = append(filtered, h)
					}
				}
				c.Hosts = filtered
				// Cascade delete tasks for deleted host
				keptTasks := c.Tasks[:0]
				for _, t := range c.Tasks {
					if t.HostID != hostID {
						keptTasks = append(keptTasks, t)
					} else {
						s.opts.TasksMgr.RemoveTask(t.ID)
					}
				}
				c.Tasks = keptTasks
				return nil
			}); err != nil {
				writeError(w, err)
				return
			}
			if s.opts.Vault != nil && existing.CredentialID != "" {
				_ = s.opts.Vault.Delete(existing.CredentialID)
			}
			s.opts.Scheduler.HostRemoved(hostID)
			s.opts.SSEHub.Broadcast("state_sync", s.buildFullState())
			w.WriteHeader(http.StatusNoContent)

		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
		return
	}

	sub := parts[1]
	switch {
	case sub == "duplicate" && r.Method == http.MethodPost:
		orig, ok := s.findHost(hostID)
		if !ok {
			writeNotFound(w, "host")
			return
		}
		cfg := s.opts.ConfigMgr.Get()
		enabledCount := 0
		for _, h := range cfg.Hosts {
			if h.Enabled {
				enabledCount++
			}
		}
		if err := s.opts.LicenseMgr.CheckHostLimit(enabledCount); err != nil {
			writeError(w, err)
			return
		}
		dup := orig
		dup.ID = newID("host")
		dup.Alias = orig.Alias + " (Copy)"
		dup.Pinned = false
		dup.SortOrder = len(cfg.Hosts)
		// Clone vault credential entry if present
		if s.opts.Vault != nil && orig.CredentialID != "" {
			if entry, err := s.opts.Vault.Get(orig.CredentialID); err == nil {
				if newCredID, err := vault.GenerateID(); err == nil {
					if err := s.opts.Vault.Put(newCredID, entry); err == nil {
						dup.CredentialID = newCredID
					}
				}
			}
		}
		if _, err := s.opts.ConfigMgr.Update(func(c *config.AppConfig) error {
			c.Hosts = append(c.Hosts, dup)
			return nil
		}); err != nil {
			writeError(w, err)
			return
		}
		s.opts.Scheduler.TriggerRefresh(dup.ID)
		s.opts.SSEHub.Broadcast("state_sync", s.buildFullState())
		writeJSON(w, http.StatusCreated, s.buildHostAPIView(dup))

	case sub == "pause" && r.Method == http.MethodPost:
		s.setHostPaused(w, hostID, true)

	case sub == "resume" && r.Method == http.MethodPost:
		s.setHostPaused(w, hostID, false)

	case sub == "trends" && r.Method == http.MethodGet:
		if err := s.opts.LicenseMgr.CheckPowerTrendsExport(); err != nil {
			writeError(w, err)
			return
		}
		if _, ok := s.findHost(hostID); !ok {
			writeNotFound(w, "host")
			return
		}
		win := parseTrendRange(r.URL.Query().Get("range"))
		pts := s.opts.Store.GetTrends(hostID, win)
		writeJSON(w, http.StatusOK, map[string]any{"host_id": hostID, "points": pts})

	case sub == "ssh-command" && r.Method == http.MethodGet:
		h, ok := s.findHost(hostID)
		if !ok {
			writeNotFound(w, "host")
			return
		}
		writeJSON(w, http.StatusOK, actions.BuildSSHCommand(h))

	case sub == "actions" && len(parts) == 4 && parts[3] == "run" && r.Method == http.MethodPost:
		s.handleRunAction(w, r, hostID, parts[2])

	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (s *Server) setHostPaused(w http.ResponseWriter, hostID string, paused bool) {
	if _, ok := s.findHost(hostID); !ok {
		writeNotFound(w, "host")
		return
	}
	if _, err := s.opts.ConfigMgr.Update(func(c *config.AppConfig) error {
		for i := range c.Hosts {
			if c.Hosts[i].ID == hostID {
				c.Hosts[i].Paused = paused
				return nil
			}
		}
		return nil
	}); err != nil {
		writeError(w, err)
		return
	}
	s.opts.Scheduler.SetHostPaused(hostID, paused)
	s.opts.SSEHub.Broadcast("state_sync", s.buildFullState())
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "paused": paused})
}

func (s *Server) handleRunAction(w http.ResponseWriter, r *http.Request, hostID, actionID string) {
	if err := s.opts.LicenseMgr.CheckCustomQuickAction(); err != nil {
		writeError(w, err)
		return
	}
	host, ok := s.findHost(hostID)
	if !ok {
		writeNotFound(w, "host")
		return
	}
	cfg := s.opts.ConfigMgr.Get()
	var act *model.QuickActionConfig
	for i := range cfg.Actions {
		if cfg.Actions[i].ID == actionID {
			act = &cfg.Actions[i]
			break
		}
	}
	if act == nil {
		writeNotFound(w, "action")
		return
	}
	var body struct {
		Confirmed      bool   `json:"confirmed"`
		TargetHostName string `json:"target_host_name"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)

	var cred *vault.CredentialEntry
	if s.opts.Vault != nil && host.CredentialID != "" {
		if c, err := s.opts.Vault.Get(host.CredentialID); err == nil {
			cred = &c
		}
	}

	res, err := s.opts.ActionsExec.Run(r.Context(), host, cred, *act, body.Confirmed, body.TargetHostName)
	if err != nil {
		var te *model.TypedError
		if errors.As(err, &te) && te.Code == model.ErrConfirmationRequired {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":            "CONFIRMATION_REQUIRED",
				"code":             te.Code,
				"target_host_name": host.Alias,
				"message_zh":       te.MessageZH,
				"message_en":       te.MessageEN,
			})
			return
		}
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// ---- Tasks CRUD, Dismiss, History, Logs ----

func (s *Server) handleTasks(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, s.opts.ConfigMgr.Get().Tasks)

	case http.MethodPost:
		var t model.TaskConfig
		if err := json.NewDecoder(r.Body).Decode(&t); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		cfg := s.opts.ConfigMgr.Get()
		if err := s.opts.LicenseMgr.CheckTaskCreate(len(cfg.Tasks), t.SourceType); err != nil {
			writeError(w, err)
			return
		}
		t.ID = newID("task")
		if t.RetentionSec <= 0 {
			t.RetentionSec = 3600
		}
		t.Enabled = true

		if _, err := s.opts.ConfigMgr.Update(func(c *config.AppConfig) error {
			c.Tasks = append(c.Tasks, t)
			return nil
		}); err != nil {
			writeError(w, err)
			return
		}
		s.opts.Scheduler.TriggerRefresh(t.HostID)
		s.opts.SSEHub.Broadcast("state_sync", s.buildFullState())
		writeJSON(w, http.StatusCreated, t)

	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleTasksHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, s.opts.Store.GetTaskHistory(100))
}

func (s *Server) handleTaskSubroutes(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/tasks/")
	parts := strings.Split(rest, "/")
	if len(parts) == 0 || parts[0] == "" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	taskID := parts[0]

	if len(parts) == 1 {
		switch r.Method {
		case http.MethodPut:
			var patch map[string]any
			if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			var updated model.TaskConfig
			if _, err := s.opts.ConfigMgr.Update(func(c *config.AppConfig) error {
				for i := range c.Tasks {
					if c.Tasks[i].ID == taskID {
						raw, _ := json.Marshal(c.Tasks[i])
						var merged map[string]any
						_ = json.Unmarshal(raw, &merged)
						for k, v := range patch {
							if k != "id" {
								merged[k] = v
							}
						}
						b, _ := json.Marshal(merged)
						var next model.TaskConfig
						if err := json.Unmarshal(b, &next); err != nil {
							return err
						}
						if err := s.opts.LicenseMgr.CheckTaskSource(next.SourceType); err != nil {
							return err
						}
						if next.Muted && !c.Tasks[i].Muted {
							if err := s.opts.LicenseMgr.CheckAdvancedAlerts(); err != nil {
								return err
							}
						}
						next.ID = taskID
						c.Tasks[i] = next
						updated = next
						return nil
					}
				}
				return model.NewTypedError(model.ErrNotFound, "任务不存在", "task not found", "", "")
			}); err != nil {
				writeError(w, err)
				return
			}
			s.opts.Scheduler.TriggerRefresh(updated.HostID)
			s.opts.SSEHub.Broadcast("state_sync", s.buildFullState())
			writeJSON(w, http.StatusOK, updated)

		case http.MethodDelete:
			if _, err := s.opts.ConfigMgr.Update(func(c *config.AppConfig) error {
				kept := c.Tasks[:0]
				found := false
				for _, t := range c.Tasks {
					if t.ID == taskID {
						found = true
						continue
					}
					kept = append(kept, t)
				}
				if !found {
					return model.NewTypedError(model.ErrNotFound, "任务不存在", "task not found", "", "")
				}
				c.Tasks = kept
				return nil
			}); err != nil {
				writeError(w, err)
				return
			}
			s.opts.TasksMgr.RemoveTask(taskID)
			s.opts.SSEHub.Broadcast("state_sync", s.buildFullState())
			w.WriteHeader(http.StatusNoContent)

		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
		return
	}

	switch parts[1] {
	case "dismiss":
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		s.opts.TasksMgr.Dismiss(taskID)
		s.opts.SSEHub.Broadcast("state_sync", s.buildFullState())
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})

	case "logs":
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if err := s.opts.LicenseMgr.CheckLogTail(); err != nil {
			writeError(w, err)
			return
		}
		cfg := s.opts.ConfigMgr.Get()
		var task *model.TaskConfig
		for i := range cfg.Tasks {
			if cfg.Tasks[i].ID == taskID {
				task = &cfg.Tasks[i]
				break
			}
		}
		if task == nil {
			writeNotFound(w, "task")
			return
		}
		host, ok := s.findHost(task.HostID)
		if !ok {
			writeNotFound(w, "host")
			return
		}
		lines := tasks.DefaultLogLines
		if rawL := r.URL.Query().Get("lines"); rawL != "" {
			if n, err := strconv.Atoi(rawL); err == nil {
				lines = n
			}
		}
		var cred *vault.CredentialEntry
		if s.opts.Vault != nil && host.CredentialID != "" {
			if c, err := s.opts.Vault.Get(host.CredentialID); err == nil {
				cred = &c
			}
		}
		tail := s.opts.TasksMgr.FetchLogTail(r.Context(), host, cred, *task, lines)
		writeJSON(w, http.StatusOK, tail)

	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// ---- Alerts Rules, Events, Webhook ----

func (s *Server) handleAlertRules(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		cfg := s.opts.ConfigMgr.Get()
		writeJSON(w, http.StatusOK, s.buildAlertRuleView(cfg.Alerts))

	case http.MethodPut:
		var patch map[string]any
		if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		// Extract write-only webhook_secret before applying to config struct
		var webhookSecret *string
		if rawSec, ok := patch["webhook_secret"]; ok {
			if str, ok2 := rawSec.(string); ok2 {
				webhookSecret = &str
			}
			delete(patch, "webhook_secret")
		}
		delete(patch, "has_webhook_secret")
		delete(patch, "webhook_credential_id")

		var updated model.AlertRuleConfig
		if _, err := s.opts.ConfigMgr.Update(func(c *config.AppConfig) error {
			raw, _ := json.Marshal(c.Alerts)
			var merged map[string]any
			_ = json.Unmarshal(raw, &merged)
			for k, v := range patch {
				merged[k] = v
			}
			b, _ := json.Marshal(merged)
			var next model.AlertRuleConfig
			if err := json.Unmarshal(b, &next); err != nil {
				return err
			}
			next.WebhookCredentialID = c.Alerts.WebhookCredentialID

			// Pro gating for advanced alerts (quiet hours, webhook)
			if (next.QuietHoursEnabled && !c.Alerts.QuietHoursEnabled) ||
				(next.WebhookEnabled && !c.Alerts.WebhookEnabled) {
				if err := s.opts.LicenseMgr.CheckAdvancedAlerts(); err != nil {
					return err
				}
			}

			if webhookSecret != nil && s.opts.Vault != nil {
				if *webhookSecret == "" {
					if next.WebhookCredentialID != "" {
						_ = s.opts.Vault.Delete(next.WebhookCredentialID)
						next.WebhookCredentialID = ""
					}
				} else {
					credID := next.WebhookCredentialID
					if credID == "" {
						var err error
						credID, err = vault.GenerateID()
						if err != nil {
							return err
						}
					}
					if err := s.opts.Vault.Put(credID, vault.CredentialEntry{WebhookSecret: *webhookSecret}); err != nil {
						return err
					}
					next.WebhookCredentialID = credID
				}
			}
			c.Alerts = next
			updated = next
			return nil
		}); err != nil {
			writeError(w, err)
			return
		}

		s.opts.SSEHub.Broadcast("state_sync", s.buildFullState())
		writeJSON(w, http.StatusOK, s.buildAlertRuleView(updated))

	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleAlertEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, s.opts.Store.GetAlertEvents(100))
}

func (s *Server) handleAlertsRead(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		IDs []string `json:"ids"`
		All bool     `json:"all"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if !body.All && len(body.IDs) == 0 {
		body.All = true
	}
	marked := s.opts.Store.MarkAlertsRead(body.IDs, body.All)
	s.opts.SSEHub.Broadcast("state_sync", s.buildFullState())
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "marked": marked})
}

func (s *Server) handleTestWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if err := s.opts.LicenseMgr.CheckAdvancedAlerts(); err != nil {
		writeError(w, err)
		return
	}
	cfg := s.opts.ConfigMgr.Get()
	if strings.TrimSpace(cfg.Alerts.WebhookURL) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error":      "WEBHOOK_URL_REQUIRED",
			"message_zh": "请先填写有效的 Webhook URL",
			"message_en": "Configure a valid Webhook URL first",
		})
		return
	}
	ev := model.AlertEvent{
		ID:        newID("al_test"),
		Timestamp: time.Now().UTC(),
		Severity:  model.AlertSeverityInfo,
		Category:  model.AlertCategoryHostRecovery,
		HostAlias: "moni-test",
		TitleZH:   "Moni Webhook 测试通知",
		TitleEN:   "Moni Webhook Test Notification",
		BodyZH:    "这是一条来自 Moni 的测试 Webhook 推送，确认接收通道正常。",
		BodyEN:    "This is a test webhook notification from Moni confirming delivery.",
	}
	if err := s.opts.AlertsEng.SendWebhook(r.Context(), cfg.Alerts.WebhookURL, ev); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "message": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status_code": 200})
}

// ---- Quick Actions CRUD ----

func (s *Server) handleActions(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, s.opts.ConfigMgr.Get().Actions)

	case http.MethodPost:
		if err := s.opts.LicenseMgr.CheckCustomQuickAction(); err != nil {
			writeError(w, err)
			return
		}
		var act model.QuickActionConfig
		if err := json.NewDecoder(r.Body).Decode(&act); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		act.ID = newID("act")
		if act.ScopeType == "" {
			act.ScopeType = model.ActionScopeAll
		}
		if _, err := s.opts.ConfigMgr.Update(func(c *config.AppConfig) error {
			c.Actions = append(c.Actions, act)
			return nil
		}); err != nil {
			writeError(w, err)
			return
		}
		s.opts.SSEHub.Broadcast("state_sync", s.buildFullState())
		writeJSON(w, http.StatusCreated, act)

	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleActionByID(w http.ResponseWriter, r *http.Request) {
	actionID := strings.TrimPrefix(r.URL.Path, "/api/actions/")
	if actionID == "" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	switch r.Method {
	case http.MethodPut:
		if err := s.opts.LicenseMgr.CheckCustomQuickAction(); err != nil {
			writeError(w, err)
			return
		}
		var act model.QuickActionConfig
		if err := json.NewDecoder(r.Body).Decode(&act); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		act.ID = actionID
		if _, err := s.opts.ConfigMgr.Update(func(c *config.AppConfig) error {
			for i := range c.Actions {
				if c.Actions[i].ID == actionID {
					c.Actions[i] = act
					return nil
				}
			}
			return model.NewTypedError(model.ErrNotFound, "快捷命令不存在", "action not found", "", "")
		}); err != nil {
			writeError(w, err)
			return
		}
		s.opts.SSEHub.Broadcast("state_sync", s.buildFullState())
		writeJSON(w, http.StatusOK, act)

	case http.MethodDelete:
		if _, err := s.opts.ConfigMgr.Update(func(c *config.AppConfig) error {
			kept := c.Actions[:0]
			found := false
			for _, a := range c.Actions {
				if a.ID == actionID {
					found = true
					continue
				}
				kept = append(kept, a)
			}
			if !found {
				return model.NewTypedError(model.ErrNotFound, "快捷命令不存在", "action not found", "", "")
			}
			c.Actions = kept
			return nil
		}); err != nil {
			writeError(w, err)
			return
		}
		s.opts.SSEHub.Broadcast("state_sync", s.buildFullState())
		w.WriteHeader(http.StatusNoContent)

	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// ---- Preferences & System Lifecycle ----

func (s *Server) handlePreferences(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, s.opts.ConfigMgr.Get().Preferences)

	case http.MethodPut:
		var patch map[string]any
		if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		var licenseKey string
		if rawK, ok := patch["license_key"]; ok {
			if str, ok2 := rawK.(string); ok2 {
				licenseKey = str
			}
			delete(patch, "license_key")
		}

		var updated model.Preferences
		if _, err := s.opts.ConfigMgr.Update(func(c *config.AppConfig) error {
			raw, _ := json.Marshal(c.Preferences)
			var merged map[string]any
			_ = json.Unmarshal(raw, &merged)
			for k, v := range patch {
				merged[k] = v
			}
			b, _ := json.Marshal(merged)
			var next model.Preferences
			if err := json.Unmarshal(b, &next); err != nil {
				return err
			}

			// Handle license key activation or tier switch
			if licenseKey != "" {
				st, err := s.opts.LicenseMgr.ActivateKey(licenseKey)
				if err != nil {
					return err
				}
				next.LicenseTier = st.Tier
				next.LicenseKeyMasked = st.KeyMasked
			} else if next.LicenseTier != c.Preferences.LicenseTier {
				st, err := s.opts.LicenseMgr.SetTier(next.LicenseTier)
				if err != nil {
					return err
				}
				next.LicenseTier = st.Tier
				next.LicenseKeyMasked = st.KeyMasked
			}

			c.Preferences = next
			updated = next
			return nil
		}); err != nil {
			writeError(w, err)
			return
		}

		s.opts.Store.SetRetentionMinutes(updated.HistoryRetentionMin)
		s.opts.SSEHub.Broadcast("state_sync", s.buildFullState())
		writeJSON(w, http.StatusOK, updated)

	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleSystemLifecycle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Event       string `json:"event"`
		DurationSec int    `json:"duration_sec"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if body.Event == "quit" {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		if s.opts.OnQuit != nil {
			go func() {
				time.Sleep(100 * time.Millisecond)
				s.opts.OnQuit()
			}()
		}
		return
	}
	sys := s.opts.Scheduler.HandleLifecycle(body.Event, body.DurationSec)
	writeJSON(w, http.StatusOK, sys)
}

func (s *Server) handleSystemPopover(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Open bool `json:"open"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	sys := s.opts.Scheduler.SetPopoverOpen(body.Open)
	writeJSON(w, http.StatusOK, sys)
}

// ---- Portability & Diagnostics ----

func (s *Server) handleConfigExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if err := s.opts.LicenseMgr.CheckPowerTrendsExport(); err != nil {
		writeError(w, err)
		return
	}
	data, err := s.opts.ConfigMgr.ExportRedactedJSON()
	if err != nil {
		writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="moni-config-redacted.json"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleConfigImport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if err := s.opts.LicenseMgr.CheckPowerTrendsExport(); err != nil {
		writeError(w, err)
		return
	}
	mode := model.ImportMode(r.URL.Query().Get("mode"))
	if mode == "" {
		mode = model.ImportModeMerge
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, 4*1024*1024))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if _, err := s.opts.ConfigMgr.Import(data, mode); err != nil {
		writeError(w, err)
		return
	}
	s.opts.Scheduler.TriggerRefresh("")
	s.opts.SSEHub.Broadcast("state_sync", s.buildFullState())
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleDiagnostics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	bundle := s.opts.Store.BuildDiagnostics(s.opts.Version)
	writeJSON(w, http.StatusOK, map[string]any{
		"generated_at":      bundle.GeneratedAt,
		"version":           bundle.AppVersion,
		"app_version":       bundle.AppVersion,
		"redacted":          bundle.Redacted,
		"privacy_notice_zh": bundle.PrivacyNoticeZH,
		"privacy_notice_en": bundle.PrivacyNoticeEN,
		"entry_count":       bundle.EntryCount,
		"entries":           bundle.Entries,
		"system_info": map[string]any{
			"os":         runtime.GOOS,
			"arch":       runtime.GOARCH,
			"goroutines": runtime.NumGoroutine(),
			"rss_bytes":  currentProcessRSSBytes(),
		},
	})
}

// ---- Static Frontend ----

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeNotFound(w, "endpoint")
		return
	}
	if s.opts.WebFS == nil {
		http.NotFound(w, r)
		return
	}
	cleanPath := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if cleanPath == "" || cleanPath == "." {
		cleanPath = "index.html"
	}
	if f, err := s.opts.WebFS.Open(cleanPath); err == nil {
		_ = f.Close()
		http.FileServer(http.FS(s.opts.WebFS)).ServeHTTP(w, r)
		return
	}
	// SPA fallback to index.html
	idx, err := fs.ReadFile(s.opts.WebFS, "index.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(idx)
}

// ---- Helpers ----

func (s *Server) findHost(hostID string) (model.HostConfig, bool) {
	cfg := s.opts.ConfigMgr.Get()
	for _, h := range cfg.Hosts {
		if h.ID == hostID {
			return h, true
		}
	}
	return model.HostConfig{}, false
}

func (s *Server) ingestHostSecrets(existingCredID string, req hostUpsertReq) (string, error) {
	if s.opts.Vault == nil {
		return existingCredID, nil
	}
	if req.Password == nil && req.Passphrase == nil && req.PrivateKey == nil {
		return existingCredID, nil
	}
	var entry vault.CredentialEntry
	if existingCredID != "" {
		if cur, err := s.opts.Vault.Get(existingCredID); err == nil {
			entry = cur
		}
	}
	if req.Password != nil {
		entry.Password = *req.Password
	}
	if req.Passphrase != nil {
		entry.Passphrase = *req.Passphrase
	}
	if req.PrivateKey != nil {
		entry.PrivateKey = *req.PrivateKey
	}
	if entry.IsEmpty() {
		if existingCredID != "" {
			_ = s.opts.Vault.Delete(existingCredID)
		}
		return "", nil
	}
	credID := existingCredID
	if credID == "" {
		var err error
		credID, err = vault.GenerateID()
		if err != nil {
			return "", err
		}
	}
	if err := s.opts.Vault.Put(credID, entry); err != nil {
		return "", err
	}
	return credID, nil
}

func applyHostPatch(h *model.HostConfig, req hostUpsertReq) {
	if req.Alias != nil {
		h.Alias = *req.Alias
	}
	if req.Kind != nil && req.Kind.Valid() {
		h.Kind = *req.Kind
	}
	if req.Hostname != nil {
		h.Hostname = *req.Hostname
	}
	if req.Port != nil {
		h.Port = *req.Port
	}
	if req.Username != nil {
		h.Username = *req.Username
	}
	if req.AuthMethod != nil && req.AuthMethod.Valid() {
		h.AuthMethod = *req.AuthMethod
	}
	if req.KeyPath != nil {
		h.KeyPath = *req.KeyPath
	}
	if req.HostKeyPolicy != nil && req.HostKeyPolicy.Valid() {
		h.HostKeyPolicy = *req.HostKeyPolicy
	}
	if req.Tags != nil {
		h.Tags = append([]string(nil), req.Tags...)
	}
	if req.Pinned != nil {
		h.Pinned = *req.Pinned
	}
	if req.SortOrder != nil {
		h.SortOrder = *req.SortOrder
	}
	if req.Enabled != nil {
		h.Enabled = *req.Enabled
	}
	if req.Paused != nil {
		h.Paused = *req.Paused
	}
	if req.Muted != nil {
		h.Muted = *req.Muted
	}
	if req.RefreshIntervalSec != nil {
		h.RefreshIntervalSec = *req.RefreshIntervalSec
	}
	if req.WatchedMounts != nil {
		h.WatchedMounts = append([]string(nil), req.WatchedMounts...)
	}
	if req.SelectedMount != nil {
		h.SelectedMount = *req.SelectedMount
	}
	if req.Modules != nil {
		h.Modules = *req.Modules
	}
}

func parseTrendRange(raw string) time.Duration {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "15m":
		return 15 * time.Minute
	case "30m":
		return 30 * time.Minute
	case "1h", "":
		return time.Hour
	case "6h":
		return 6 * time.Hour
	case "12h":
		return 12 * time.Hour
	case "24h":
		return 24 * time.Hour
	default:
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			return d
		}
		return time.Hour
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeNotFound(w http.ResponseWriter, resource string) {
	writeJSON(w, http.StatusNotFound, map[string]string{
		"error":      "ERR_NOT_FOUND",
		"message_zh": fmt.Sprintf("未找到%s", resource),
		"message_en": fmt.Sprintf("%s not found", resource),
	})
}

func writeError(w http.ResponseWriter, err error) {
	var proErr *model.ProRequiredError
	if errors.As(err, &proErr) {
		writeJSON(w, http.StatusForbidden, proErr)
		return
	}
	var te *model.TypedError
	if errors.As(err, &te) {
		status := http.StatusBadRequest
		if te.Code == model.ErrNotFound {
			status = http.StatusNotFound
		} else if te.Code == model.ErrConflict {
			status = http.StatusConflict
		}
		writeJSON(w, status, map[string]any{
			"error":      te.Code,
			"code":       te.Code,
			"message_zh": te.MessageZH,
			"message_en": te.MessageEN,
			"hint_zh":    te.HintZH,
			"hint_en":    te.HintEN,
			"detail":     te.Detail,
		})
		return
	}
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
}

func derefStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func newID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}

func currentProcessRSSBytes() int64 {
	if f, err := os.Open("/proc/self/status"); err == nil {
		defer f.Close()
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "VmRSS:") {
				fields := strings.Fields(line)
				if len(fields) >= 2 {
					if kb, err := strconv.ParseInt(fields[1], 10, 64); err == nil {
						return kb * 1024
					}
				}
			}
		}
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return int64(ms.Sys)
}
