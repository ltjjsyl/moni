package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/ltjjsyl/moni/internal/model"
)

const (
	exportNoticeZH = "此配置导出文件已自动脱敏，不包含任何密码、SSH 私钥、口令、Webhook 密钥或加密凭据库引用。"
	exportNoticeEN = "This configuration export is automatically redacted and contains no passwords, SSH private keys, passphrases, webhook secrets, or encrypted vault references."
)

// Manager provides thread-safe, atomic 0600 persistence, validation, and redacted export/import for AppConfig.
type Manager struct {
	mu         sync.RWMutex
	dataDir    string
	configPath string
	current    *AppConfig
}

// NewManager creates a Manager storing config.json inside dataDir.
func NewManager(dataDir string) *Manager {
	return &Manager{
		dataDir:    dataDir,
		configPath: filepath.Join(dataDir, DefaultConfigFilename),
		current:    DefaultConfig(),
	}
}

// NewManagerWithPath creates a Manager bound to a specific config file path.
func NewManagerWithPath(configPath string) *Manager {
	return &Manager{
		dataDir:    filepath.Dir(configPath),
		configPath: configPath,
		current:    DefaultConfig(),
	}
}

func (m *Manager) Path() string {
	return m.configPath
}

func (m *Manager) DataDir() string {
	return m.dataDir
}

// Load reads and validates config.json from disk. If the file does not exist,
// initializes in-memory state with DefaultConfig() and returns a copy without error.
func (m *Manager) Load() (*AppConfig, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	raw, err := os.ReadFile(m.configPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			def := DefaultConfig()
			m.current = def
			return def.Clone(), nil
		}
		return nil, fmt.Errorf("config: read %s: %w", m.configPath, err)
	}

	if err := rejectForbiddenSecretKeys(raw); err != nil {
		return nil, err
	}

	// Start from DefaultConfig so newly added optional fields receive sane defaults.
	cfg := DefaultConfig()
	if err := json.Unmarshal(raw, cfg); err != nil {
		return nil, model.NewConfigInvalidError(
			"配置文件 JSON 解析失败",
			fmt.Sprintf("failed to parse config JSON: %v", err),
		)
	}
	Normalize(cfg)
	if err := Validate(cfg); err != nil {
		return nil, err
	}

	m.current = cfg
	return cfg.Clone(), nil
}

// Get returns a defensive deep copy of the current in-memory configuration.
func (m *Manager) Get() *AppConfig {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.current == nil {
		return DefaultConfig()
	}
	return m.current.Clone()
}

// Save validates and atomically writes cfg to config.json (0600 inside 0700 directory).
func (m *Manager) Save(cfg *AppConfig) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.saveLocked(cfg)
}

// Update executes fn against a cloned copy of the current config and atomically saves if fn returns nil.
func (m *Manager) Update(fn func(cfg *AppConfig) error) (*AppConfig, error) {
	if fn == nil {
		return nil, model.NewConfigInvalidError("更新函数不能为空", "update callback must not be nil")
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	next := DefaultConfig()
	if m.current != nil {
		next = m.current.Clone()
	}
	if err := fn(next); err != nil {
		return nil, err
	}
	if err := m.saveLocked(next); err != nil {
		return nil, err
	}
	return m.current.Clone(), nil
}

func (m *Manager) saveLocked(cfg *AppConfig) error {
	if cfg == nil {
		return model.NewConfigInvalidError("配置不能为空", "configuration must not be nil")
	}
	next := cfg.Clone()
	next.Version = SchemaVersion
	Normalize(next)
	if err := Validate(next); err != nil {
		return err
	}

	data, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return fmt.Errorf("config: marshal: %w", err)
	}
	data = append(data, '\n')

	if err := scanOutboundZeroSecrets(data); err != nil {
		return err
	}

	if err := writeFileAtomic0600(m.configPath, data); err != nil {
		return fmt.Errorf("config: write atomic: %w", err)
	}

	m.current = next
	return nil
}

// ExportRedacted produces a safe, deeply cloned RedactedConfigExport with all credential references
// and license key metadata stripped (PRD S3 / AC5).
func (m *Manager) ExportRedacted() (*model.RedactedConfigExport, error) {
	m.mu.RLock()
	base := DefaultConfig()
	if m.current != nil {
		base = m.current.Clone()
	}
	m.mu.RUnlock()

	Normalize(base)
	for i := range base.Hosts {
		base.Hosts[i].CredentialID = ""
	}
	base.Alerts.WebhookCredentialID = ""
	base.Alerts.WebhookURL = sanitizeWebhookURLForExport(base.Alerts.WebhookURL)
	base.Preferences.LicenseKeyMasked = ""

	return &model.RedactedConfigExport{
		SchemaVersion: SchemaVersion,
		ExportedAt:    time.Now().UTC(),
		Redacted:      true,
		NoticeZH:      exportNoticeZH,
		NoticeEN:      exportNoticeEN,
		Hosts:         base.Hosts,
		Tasks:         base.Tasks,
		Alerts:        base.Alerts,
		Actions:       base.Actions,
		Preferences:   base.Preferences,
	}, nil
}

// ExportRedactedJSON returns pretty-printed JSON bytes of ExportRedacted().
func (m *Manager) ExportRedactedJSON() ([]byte, error) {
	exp, err := m.ExportRedacted()
	if err != nil {
		return nil, err
	}
	b, err := json.MarshalIndent(exp, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("config: marshal export: %w", err)
	}
	b = append(b, '\n')
	if err := scanOutboundZeroSecrets(b); err != nil {
		return nil, err
	}
	return b, nil
}

// Import validates and applies a RedactedConfigExport or raw AppConfig JSON payload.
// Foreign credential_id and webhook_credential_id values are ALWAYS stripped; under ImportModeMerge,
// existing local host credential_id and local webhook_credential_id are safely preserved.
func (m *Manager) Import(data []byte, mode model.ImportMode) (*AppConfig, error) {
	if !mode.Valid() {
		return nil, model.NewConfigImportInvalidError(fmt.Sprintf("unsupported import mode %q", mode))
	}
	if len(data) == 0 {
		return nil, model.NewConfigImportInvalidError("empty import payload")
	}

	if err := rejectForbiddenSecretKeys(data); err != nil {
		return nil, err
	}

	imported, err := decodeImportPayload(data)
	if err != nil {
		return nil, err
	}

	// Strictly strip ALL foreign credential & license references before merging/replacing.
	for i := range imported.Hosts {
		imported.Hosts[i].CredentialID = ""
	}
	imported.Alerts.WebhookCredentialID = ""
	imported.Preferences.LicenseKeyMasked = ""

	m.mu.Lock()
	defer m.mu.Unlock()

	cur := DefaultConfig()
	if m.current != nil {
		cur = m.current.Clone()
	}

	var next *AppConfig
	switch mode {
	case model.ImportModeReplace:
		next = imported.Clone()
		next.Version = SchemaVersion
		// Preserve local license activation so importing a config never corrupts local Pro status.
		next.Preferences.LicenseTier = cur.Preferences.LicenseTier
		next.Preferences.LicenseKeyMasked = cur.Preferences.LicenseKeyMasked

	case model.ImportModeMerge:
		next = cur.Clone()
		next.Version = SchemaVersion

		// Merge hosts by ID: preserve existing local CredentialID; new hosts keep CredentialID="".
		hostIdx := make(map[string]int, len(next.Hosts))
		for i, h := range next.Hosts {
			hostIdx[h.ID] = i
		}
		for _, ih := range imported.Hosts {
			ih.CredentialID = ""
			if idx, exists := hostIdx[ih.ID]; exists {
				ih.CredentialID = next.Hosts[idx].CredentialID
				next.Hosts[idx] = ih
			} else {
				hostIdx[ih.ID] = len(next.Hosts)
				next.Hosts = append(next.Hosts, ih)
			}
		}

		// Merge tasks by ID.
		taskIdx := make(map[string]int, len(next.Tasks))
		for i, t := range next.Tasks {
			taskIdx[t.ID] = i
		}
		for _, it := range imported.Tasks {
			if idx, exists := taskIdx[it.ID]; exists {
				next.Tasks[idx] = it
			} else {
				taskIdx[it.ID] = len(next.Tasks)
				next.Tasks = append(next.Tasks, it)
			}
		}

		// Merge actions by ID.
		actionIdx := make(map[string]int, len(next.Actions))
		for i, a := range next.Actions {
			actionIdx[a.ID] = i
		}
		for _, ia := range imported.Actions {
			if idx, exists := actionIdx[ia.ID]; exists {
				next.Actions[idx] = ia
			} else {
				actionIdx[ia.ID] = len(next.Actions)
				next.Actions = append(next.Actions, ia)
			}
		}

		// Apply alerts while preserving local WebhookCredentialID.
		localWebhookCred := cur.Alerts.WebhookCredentialID
		next.Alerts = imported.Alerts
		next.Alerts.WebhookCredentialID = localWebhookCred

		// Apply preferences while preserving local license tier & masked key.
		localTier := cur.Preferences.LicenseTier
		localKeyMasked := cur.Preferences.LicenseKeyMasked
		next.Preferences = imported.Preferences
		next.Preferences.LicenseTier = localTier
		next.Preferences.LicenseKeyMasked = localKeyMasked
	}

	if err := m.saveLocked(next); err != nil {
		return nil, err
	}
	return m.current.Clone(), nil
}

func decodeImportPayload(data []byte) (*AppConfig, error) {
	// Detect envelope type by inspecting top-level keys.
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(data, &probe); err != nil {
		return nil, model.NewConfigImportInvalidError(err.Error())
	}

	// Support both RedactedConfigExport (schema_version) and AppConfig (version).
	base := DefaultConfig()
	if svRaw, ok := probe["schema_version"]; ok {
		var sv int
		if err := json.Unmarshal(svRaw, &sv); err != nil || sv < 1 || sv > SchemaVersion {
			return nil, model.NewConfigImportInvalidError("unsupported schema_version")
		}
		var env struct {
			SchemaVersion int                       `json:"schema_version"`
			Hosts         []model.HostConfig        `json:"hosts"`
			Tasks         []model.TaskConfig        `json:"tasks"`
			Alerts        *model.AlertRuleConfig    `json:"alerts"`
			Actions       []model.QuickActionConfig `json:"actions"`
			Preferences   *model.Preferences        `json:"preferences"`
		}
		env.Alerts = &base.Alerts
		env.Preferences = &base.Preferences
		if err := json.Unmarshal(data, &env); err != nil {
			return nil, model.NewConfigImportInvalidError(err.Error())
		}
		base.Version = env.SchemaVersion
		if env.Hosts != nil {
			base.Hosts = env.Hosts
		}
		if env.Tasks != nil {
			base.Tasks = env.Tasks
		}
		if env.Actions != nil {
			base.Actions = env.Actions
		}
		Normalize(base)
		return base, nil
	}

	if vRaw, ok := probe["version"]; ok {
		var ver int
		if err := json.Unmarshal(vRaw, &ver); err != nil || ver < 1 || ver > SchemaVersion {
			return nil, model.NewConfigImportInvalidError("unsupported config version")
		}
		if err := json.Unmarshal(data, base); err != nil {
			return nil, model.NewConfigImportInvalidError(err.Error())
		}
		Normalize(base)
		return base, nil
	}

	return nil, model.NewConfigImportInvalidError("missing schema_version or version field")
}

func writeFileAtomic0600(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp.*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	renamed := false
	defer func() {
		if !renamed {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	renamed = true

	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}
