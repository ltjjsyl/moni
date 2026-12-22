package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/ltjjsyl/moni/internal/model"
)

const (
	SchemaVersion         = 1
	DefaultConfigFilename = "config.json"
)

// AppConfig is the persisted configuration schema stored in config.json (0600).
// ZERO-SECRET INVARIANT: never stores plaintext passwords, private keys, passphrases, or webhook secrets.
type AppConfig struct {
	Version     int                       `json:"version"`
	Hosts       []model.HostConfig        `json:"hosts"`
	Tasks       []model.TaskConfig        `json:"tasks"`
	Alerts      model.AlertRuleConfig     `json:"alerts"`
	Actions     []model.QuickActionConfig `json:"actions"`
	Preferences model.Preferences         `json:"preferences"`
}

// DefaultConfig returns a fresh AppConfig populated with all PRD & PROJECT.md defaults.
func DefaultConfig() *AppConfig {
	return &AppConfig{
		Version: SchemaVersion,
		Hosts:   []model.HostConfig{},
		Tasks:   []model.TaskConfig{},
		Alerts: model.AlertRuleConfig{
			HostOfflineEnabled:   true,
			CPUThreshold:         85,
			MemThreshold:         90,
			DiskThreshold:        90,
			SustainedDurationSec: 60,
			CooldownSec:          900,
			RecoveryEnabled:      true,
			TaskAbnormalEnabled:  true,
			TaskCompleteEnabled:  true,
			TaskFailEnabled:      true,
			TaskOvertimeEnabled:  true,
			DNDEnabled:           false,
			QuietHoursEnabled:    false,
			QuietStart:           "23:00",
			QuietEnd:             "08:00",
			WebhookEnabled:       false,
			WebhookURL:           "",
			WebhookCredentialID:  "",
		},
		Actions: []model.QuickActionConfig{},
		Preferences: model.Preferences{
			MenuBarMode:            model.MenuBarModeIconMetric,
			MenuBarMetric:          model.MenuBarMetricMaxCPU,
			MenuBarCompact:         false,
			MenuBarShowUnit:        true,
			MenuBarRotate:          false,
			MenuBarRotateSec:       10,
			HideDockIcon:           false,
			LaunchAtLogin:          false,
			Theme:                  model.ThemeSystem,
			Language:               model.LangZHCN,
			TempUnit:               model.TempUnitC,
			CapacityUnit:           model.CapacityUnitGB,
			RefreshPreset:          model.Refresh15s,
			BatteryDownclock:       true,
			PopoverAdaptiveRefresh: true,
			HistoryRetentionMin:    60,
			WakeGraceSec:           20,
			OnboardingCompleted:    false,
			LicenseTier:            model.LicenseTierFree,
			LicenseKeyMasked:       "",
		},
	}
}

// Clone returns a deep copy of AppConfig so callers cannot mutate shared state.
func (c *AppConfig) Clone() *AppConfig {
	if c == nil {
		return DefaultConfig()
	}
	cp := &AppConfig{
		Version:     c.Version,
		Hosts:       make([]model.HostConfig, len(c.Hosts)),
		Tasks:       make([]model.TaskConfig, len(c.Tasks)),
		Alerts:      c.Alerts,
		Actions:     make([]model.QuickActionConfig, len(c.Actions)),
		Preferences: c.Preferences,
	}
	for i, h := range c.Hosts {
		hCopy := h
		if h.Tags != nil {
			hCopy.Tags = append([]string(nil), h.Tags...)
		} else {
			hCopy.Tags = []string{}
		}
		if h.WatchedMounts != nil {
			hCopy.WatchedMounts = append([]string(nil), h.WatchedMounts...)
		} else {
			hCopy.WatchedMounts = []string{}
		}
		cp.Hosts[i] = hCopy
	}
	copy(cp.Tasks, c.Tasks)
	copy(cp.Actions, c.Actions)
	return cp
}

// Normalize ensures non-nil slices and baseline defaults without mutating valid user settings.
func Normalize(cfg *AppConfig) {
	if cfg == nil {
		return
	}
	if cfg.Version <= 0 {
		cfg.Version = SchemaVersion
	}
	if cfg.Hosts == nil {
		cfg.Hosts = []model.HostConfig{}
	}
	for i := range cfg.Hosts {
		if cfg.Hosts[i].Tags == nil {
			cfg.Hosts[i].Tags = []string{}
		}
		if cfg.Hosts[i].WatchedMounts == nil {
			cfg.Hosts[i].WatchedMounts = []string{"/"}
		}
		if cfg.Hosts[i].SelectedMount == "" && len(cfg.Hosts[i].WatchedMounts) > 0 {
			cfg.Hosts[i].SelectedMount = cfg.Hosts[i].WatchedMounts[0]
		}
	}
	if cfg.Tasks == nil {
		cfg.Tasks = []model.TaskConfig{}
	}
	if cfg.Actions == nil {
		cfg.Actions = []model.QuickActionConfig{}
	}
}

var (
	hhmmRe = regexp.MustCompile(`^([01][0-9]|2[0-3]):([0-5][0-9])$`)

	forbiddenSecretKeys = map[string]struct{}{
		"password":       {},
		"passwd":         {},
		"passphrase":     {},
		"private_key":    {},
		"webhook_secret": {},
		"license_key":    {},
		"master_key":     {},
		"ssh_password":   {},
		"ssh_key":        {},
	}

	sensitiveQueryParams = map[string]struct{}{
		"token":        {},
		"secret":       {},
		"key":          {},
		"apikey":       {},
		"api_key":      {},
		"password":     {},
		"passwd":       {},
		"auth":         {},
		"access_token": {},
	}
)

func containsPEMPrivateKey(s string) bool {
	if s == "" {
		return false
	}
	upper := strings.ToUpper(s)
	return strings.Contains(upper, "-----BEGIN ") && strings.Contains(upper, "PRIVATE KEY-----")
}

func containsPEMMarker(s string) bool {
	if s == "" {
		return false
	}
	return strings.Contains(strings.ToUpper(s), "-----BEGIN ")
}

// Validate performs strict validation of all configuration fields and enforces zero-secret invariants.
func Validate(cfg *AppConfig) error {
	if cfg == nil {
		return model.NewConfigInvalidError("配置不能为空", "configuration must not be nil")
	}
	if cfg.Version < 1 {
		return model.NewConfigInvalidError("配置版本号无效", "configuration version must be >= 1")
	}

	// 1. Hosts
	hostIDs := make(map[string]struct{}, len(cfg.Hosts))
	for i, h := range cfg.Hosts {
		prefix := fmt.Sprintf("hosts[%d]", i)
		if strings.TrimSpace(h.ID) == "" {
			return model.NewConfigInvalidError(
				fmt.Sprintf("主机 %s 缺少 ID", prefix),
				fmt.Sprintf("%s: id is required", prefix),
			)
		}
		if _, dup := hostIDs[h.ID]; dup {
			return model.NewConfigInvalidError(
				fmt.Sprintf("存在重复的主机 ID：%s", h.ID),
				fmt.Sprintf("duplicate host id: %s", h.ID),
			)
		}
		hostIDs[h.ID] = struct{}{}

		if strings.TrimSpace(h.Alias) == "" {
			return model.NewConfigInvalidError(
				fmt.Sprintf("主机 %s 缺少显示别名", h.ID),
				fmt.Sprintf("host %s: alias is required", h.ID),
			)
		}
		if !h.Kind.Valid() {
			return model.NewConfigInvalidError(
				fmt.Sprintf("主机 %s 类型无效：%s", h.ID, h.Kind),
				fmt.Sprintf("host %s: invalid kind %q", h.ID, h.Kind),
			)
		}
		switch h.Kind {
		case model.HostKindSSH:
			if strings.TrimSpace(h.Hostname) == "" {
				return model.NewConfigInvalidError(
					fmt.Sprintf("SSH 主机 %s 缺少主机地址", h.ID),
					fmt.Sprintf("host %s: hostname is required for ssh host", h.ID),
				)
			}
			if h.Port < 1 || h.Port > 65535 {
				return model.NewConfigInvalidError(
					fmt.Sprintf("SSH 主机 %s 端口 %d 超出 1–65535 范围", h.ID, h.Port),
					fmt.Sprintf("host %s: port %d out of range [1, 65535]", h.ID, h.Port),
				)
			}
			if strings.TrimSpace(h.Username) == "" {
				return model.NewConfigInvalidError(
					fmt.Sprintf("SSH 主机 %s 缺少用户名", h.ID),
					fmt.Sprintf("host %s: username is required for ssh host", h.ID),
				)
			}
		case model.HostKindLocal:
			if h.Port < 0 || h.Port > 65535 {
				return model.NewConfigInvalidError(
					fmt.Sprintf("本地主机 %s 端口 %d 无效", h.ID, h.Port),
					fmt.Sprintf("host %s: port %d out of range [0, 65535]", h.ID, h.Port),
				)
			}
		}

		if !h.AuthMethod.Valid() {
			return model.NewConfigInvalidError(
				fmt.Sprintf("主机 %s 认证方式无效：%s", h.ID, h.AuthMethod),
				fmt.Sprintf("host %s: invalid auth_method %q", h.ID, h.AuthMethod),
			)
		}
		if !h.HostKeyPolicy.Valid() {
			return model.NewConfigInvalidError(
				fmt.Sprintf("主机 %s 指纹策略无效：%s", h.ID, h.HostKeyPolicy),
				fmt.Sprintf("host %s: invalid host_key_policy %q", h.ID, h.HostKeyPolicy),
			)
		}
		if h.RefreshIntervalSec < 0 || h.RefreshIntervalSec > 86400 {
			return model.NewConfigInvalidError(
				fmt.Sprintf("主机 %s 刷新间隔 %d 秒超出 0–86400 范围", h.ID, h.RefreshIntervalSec),
				fmt.Sprintf("host %s: refresh_interval_sec %d out of range [0, 86400]", h.ID, h.RefreshIntervalSec),
			)
		}

		// Zero-secret hygiene checks on host string fields
		if containsPEMMarker(h.KeyPath) || strings.ContainsAny(h.KeyPath, "\r\n") {
			return model.NewConfigSecretForbiddenError(prefix + ".key_path")
		}
		if containsPEMMarker(h.CredentialID) || strings.ContainsAny(h.CredentialID, "\r\n") {
			return model.NewConfigSecretForbiddenError(prefix + ".credential_id")
		}
		for _, field := range []struct {
			name, val string
		}{
			{"alias", h.Alias},
			{"hostname", h.Hostname},
			{"username", h.Username},
		} {
			if containsPEMPrivateKey(field.val) {
				return model.NewConfigSecretForbiddenError(prefix + "." + field.name)
			}
		}
	}

	// 2. Tasks
	taskIDs := make(map[string]struct{}, len(cfg.Tasks))
	for i, t := range cfg.Tasks {
		prefix := fmt.Sprintf("tasks[%d]", i)
		if strings.TrimSpace(t.ID) == "" {
			return model.NewConfigInvalidError(
				fmt.Sprintf("任务 %s 缺少 ID", prefix),
				fmt.Sprintf("%s: id is required", prefix),
			)
		}
		if _, dup := taskIDs[t.ID]; dup {
			return model.NewConfigInvalidError(
				fmt.Sprintf("存在重复的任务 ID：%s", t.ID),
				fmt.Sprintf("duplicate task id: %s", t.ID),
			)
		}
		taskIDs[t.ID] = struct{}{}

		if strings.TrimSpace(t.Name) == "" {
			return model.NewConfigInvalidError(
				fmt.Sprintf("任务 %s 缺少名称", t.ID),
				fmt.Sprintf("task %s: name is required", t.ID),
			)
		}
		if strings.TrimSpace(t.HostID) == "" {
			return model.NewConfigInvalidError(
				fmt.Sprintf("任务 %s 缺少关联主机 ID", t.ID),
				fmt.Sprintf("task %s: host_id is required", t.ID),
			)
		}
		if _, ok := hostIDs[t.HostID]; !ok {
			return model.NewConfigInvalidError(
				fmt.Sprintf("任务 %s 关联的主机 %s 不存在", t.ID, t.HostID),
				fmt.Sprintf("task %s: references unknown host_id %q", t.ID, t.HostID),
			)
		}
		if !t.SourceType.Valid() {
			return model.NewConfigInvalidError(
				fmt.Sprintf("任务 %s 来源类型无效：%s", t.ID, t.SourceType),
				fmt.Sprintf("task %s: invalid source_type %q", t.ID, t.SourceType),
			)
		}

		switch t.SourceType {
		case model.TaskSourceProcess:
			if strings.TrimSpace(t.MatchPattern) == "" {
				return model.NewConfigInvalidError(
					fmt.Sprintf("进程任务 %s 缺少进程匹配规则 match_pattern", t.ID),
					fmt.Sprintf("task %s: match_pattern is required for process task", t.ID),
				)
			}
		case model.TaskSourceDocker:
			if strings.TrimSpace(t.ContainerName) == "" {
				return model.NewConfigInvalidError(
					fmt.Sprintf("Docker 任务 %s 缺少容器名 container_name", t.ID),
					fmt.Sprintf("task %s: container_name is required for docker task", t.ID),
				)
			}
		case model.TaskSourceRule:
			hasLock := strings.TrimSpace(t.LockFile) != ""
			hasStatus := strings.TrimSpace(t.StatusFile) != ""
			hasLogMarker := strings.TrimSpace(t.LogPath) != "" &&
				(strings.TrimSpace(t.DoneMarker) != "" || strings.TrimSpace(t.FailMarker) != "")
			if !hasLock && !hasStatus && !hasLogMarker {
				return model.NewConfigInvalidError(
					fmt.Sprintf("规则任务 %s 需至少配置锁文件、状态文件或日志起止标记之一", t.ID),
					fmt.Sprintf("task %s: rule task requires lock_file, status_file, or log_path with done/fail marker", t.ID),
				)
			}
		case model.TaskSourceProbe:
			if strings.TrimSpace(t.ProbeCommand) == "" {
				return model.NewConfigInvalidError(
					fmt.Sprintf("探针任务 %s 缺少探测命令 probe_command", t.ID),
					fmt.Sprintf("task %s: probe_command is required for probe task", t.ID),
				)
			}
		}

		if t.ExpectedDurationSec < 0 {
			return model.NewConfigInvalidError(
				fmt.Sprintf("任务 %s 预期时长不能为负数", t.ID),
				fmt.Sprintf("task %s: expected_duration_sec must be >= 0", t.ID),
			)
		}
		if t.RetentionSec < 0 {
			return model.NewConfigInvalidError(
				fmt.Sprintf("任务 %s 保留时长不能为负数", t.ID),
				fmt.Sprintf("task %s: retention_sec must be >= 0", t.ID),
			)
		}
		if containsPEMPrivateKey(t.ProbeCommand) {
			return model.NewConfigSecretForbiddenError(prefix + ".probe_command")
		}
	}

	// 3. Alerts
	a := cfg.Alerts
	if err := validateThreshold("cpu_threshold", a.CPUThreshold); err != nil {
		return err
	}
	if err := validateThreshold("mem_threshold", a.MemThreshold); err != nil {
		return err
	}
	if err := validateThreshold("disk_threshold", a.DiskThreshold); err != nil {
		return err
	}
	if a.SustainedDurationSec < 0 || a.SustainedDurationSec > 86400 {
		return model.NewConfigInvalidError(
			fmt.Sprintf("告警持续时长 %d 秒超出 0–86400 范围", a.SustainedDurationSec),
			fmt.Sprintf("alerts.sustained_duration_sec %d out of range [0, 86400]", a.SustainedDurationSec),
		)
	}
	if a.CooldownSec < 0 || a.CooldownSec > 86400 {
		return model.NewConfigInvalidError(
			fmt.Sprintf("告警冷却时间 %d 秒超出 0–86400 范围", a.CooldownSec),
			fmt.Sprintf("alerts.cooldown_sec %d out of range [0, 86400]", a.CooldownSec),
		)
	}
	if !hhmmRe.MatchString(a.QuietStart) {
		return model.NewConfigInvalidError(
			fmt.Sprintf("静音开始时间格式无效（需 HH:MM）：%s", a.QuietStart),
			fmt.Sprintf("alerts.quiet_start %q must match HH:MM (00:00-23:59)", a.QuietStart),
		)
	}
	if !hhmmRe.MatchString(a.QuietEnd) {
		return model.NewConfigInvalidError(
			fmt.Sprintf("静音结束时间格式无效（需 HH:MM）：%s", a.QuietEnd),
			fmt.Sprintf("alerts.quiet_end %q must match HH:MM (00:00-23:59)", a.QuietEnd),
		)
	}
	if containsPEMMarker(a.WebhookCredentialID) || strings.ContainsAny(a.WebhookCredentialID, "\r\n") {
		return model.NewConfigSecretForbiddenError("alerts.webhook_credential_id")
	}
	if strings.TrimSpace(a.WebhookURL) != "" {
		if containsPEMPrivateKey(a.WebhookURL) {
			return model.NewConfigSecretForbiddenError("alerts.webhook_url")
		}
		u, err := url.ParseRequestURI(a.WebhookURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return model.NewConfigInvalidError(
				"Webhook URL 格式无效，必须为有效的 http 或 https 地址",
				"alerts.webhook_url must be a valid http or https URL with host",
			)
		}
		if u.User != nil {
			return model.NewConfigSecretForbiddenError("alerts.webhook_url")
		}
	} else if a.WebhookEnabled {
		return model.NewConfigInvalidError(
			"已启用 Webhook 通知，请填写有效的 Webhook URL",
			"alerts.webhook_url is required when webhook_enabled is true",
		)
	}

	// 4. Actions
	actionIDs := make(map[string]struct{}, len(cfg.Actions))
	for i, act := range cfg.Actions {
		prefix := fmt.Sprintf("actions[%d]", i)
		if strings.TrimSpace(act.ID) == "" {
			return model.NewConfigInvalidError(
				fmt.Sprintf("快捷操作 %s 缺少 ID", prefix),
				fmt.Sprintf("%s: id is required", prefix),
			)
		}
		if _, dup := actionIDs[act.ID]; dup {
			return model.NewConfigInvalidError(
				fmt.Sprintf("存在重复的快捷操作 ID：%s", act.ID),
				fmt.Sprintf("duplicate action id: %s", act.ID),
			)
		}
		actionIDs[act.ID] = struct{}{}

		if strings.TrimSpace(act.Name) == "" {
			return model.NewConfigInvalidError(
				fmt.Sprintf("快捷操作 %s 缺少名称", act.ID),
				fmt.Sprintf("action %s: name is required", act.ID),
			)
		}
		if strings.TrimSpace(act.Command) == "" {
			return model.NewConfigInvalidError(
				fmt.Sprintf("快捷操作 %s 缺少命令内容", act.ID),
				fmt.Sprintf("action %s: command is required", act.ID),
			)
		}
		if containsPEMPrivateKey(act.Command) {
			return model.NewConfigSecretForbiddenError(prefix + ".command")
		}
		if !act.ScopeType.Valid() {
			return model.NewConfigInvalidError(
				fmt.Sprintf("快捷操作 %s 作用域类型无效：%s", act.ID, act.ScopeType),
				fmt.Sprintf("action %s: invalid scope_type %q", act.ID, act.ScopeType),
			)
		}
		if act.ScopeType != model.ActionScopeAll && strings.TrimSpace(act.ScopeTarget) == "" {
			return model.NewConfigInvalidError(
				fmt.Sprintf("快捷操作 %s 缺少目标作用域 scope_target", act.ID),
				fmt.Sprintf("action %s: scope_target is required for scope_type %q", act.ID, act.ScopeType),
			)
		}
		if act.TimeoutSec < 1 || act.TimeoutSec > 600 {
			return model.NewConfigInvalidError(
				fmt.Sprintf("快捷操作 %s 超时时长 %d 秒超出 1–600 范围", act.ID, act.TimeoutSec),
				fmt.Sprintf("action %s: timeout_sec %d out of range [1, 600]", act.ID, act.TimeoutSec),
			)
		}
	}

	// 5. Preferences
	p := cfg.Preferences
	if !p.MenuBarMode.Valid() {
		return model.NewConfigInvalidError(
			fmt.Sprintf("菜单栏显示模式无效：%s", p.MenuBarMode),
			fmt.Sprintf("preferences.menu_bar_mode invalid: %q", p.MenuBarMode),
		)
	}
	if !p.MenuBarMetric.Valid() {
		return model.NewConfigInvalidError(
			fmt.Sprintf("菜单栏核心指标无效：%s", p.MenuBarMetric),
			fmt.Sprintf("preferences.menu_bar_metric invalid: %q", p.MenuBarMetric),
		)
	}
	if p.MenuBarRotateSec < 3 || p.MenuBarRotateSec > 300 {
		return model.NewConfigInvalidError(
			fmt.Sprintf("菜单栏轮播间隔 %d 秒超出 3–300 范围", p.MenuBarRotateSec),
			fmt.Sprintf("preferences.menu_bar_rotate_sec %d out of range [3, 300]", p.MenuBarRotateSec),
		)
	}
	if !p.Theme.Valid() {
		return model.NewConfigInvalidError(
			fmt.Sprintf("外观主题无效：%s", p.Theme),
			fmt.Sprintf("preferences.theme invalid: %q", p.Theme),
		)
	}
	if !p.Language.Valid() {
		return model.NewConfigInvalidError(
			fmt.Sprintf("界面语言无效：%s", p.Language),
			fmt.Sprintf("preferences.language invalid: %q", p.Language),
		)
	}
	if !p.TempUnit.Valid() {
		return model.NewConfigInvalidError(
			fmt.Sprintf("温度单位无效：%s", p.TempUnit),
			fmt.Sprintf("preferences.temp_unit invalid: %q", p.TempUnit),
		)
	}
	if !p.CapacityUnit.Valid() {
		return model.NewConfigInvalidError(
			fmt.Sprintf("容量单位无效：%s", p.CapacityUnit),
			fmt.Sprintf("preferences.capacity_unit invalid: %q", p.CapacityUnit),
		)
	}
	if !p.RefreshPreset.Valid() {
		return model.NewConfigInvalidError(
			fmt.Sprintf("刷新频率预设无效：%s", p.RefreshPreset),
			fmt.Sprintf("preferences.refresh_preset invalid: %q", p.RefreshPreset),
		)
	}
	if p.HistoryRetentionMin < 30 || p.HistoryRetentionMin > 1440 {
		return model.NewConfigInvalidError(
			fmt.Sprintf("趋势保留时长 %d 分钟超出 30–1440（24 小时）范围", p.HistoryRetentionMin),
			fmt.Sprintf("preferences.history_retention_min %d out of range [30, 1440]", p.HistoryRetentionMin),
		)
	}
	if p.WakeGraceSec < 15 || p.WakeGraceSec > 30 {
		return model.NewConfigInvalidError(
			fmt.Sprintf("唤醒宽限期 %d 秒超出 15–30 范围", p.WakeGraceSec),
			fmt.Sprintf("preferences.wake_grace_sec %d out of range [15, 30]", p.WakeGraceSec),
		)
	}
	if !p.LicenseTier.Valid() {
		return model.NewConfigInvalidError(
			fmt.Sprintf("许可证版本无效：%s", p.LicenseTier),
			fmt.Sprintf("preferences.license_tier invalid: %q", p.LicenseTier),
		)
	}
	if containsPEMPrivateKey(p.LicenseKeyMasked) {
		return model.NewConfigSecretForbiddenError("preferences.license_key_masked")
	}

	return nil
}

func validateThreshold(name string, val float64) error {
	if val < 1 || val > 100 {
		return model.NewConfigInvalidError(
			fmt.Sprintf("告警阈值 %s=%.1f 超出 1–100 范围", name, val),
			fmt.Sprintf("alerts.%s=%.1f out of range [1, 100]", name, val),
		)
	}
	return nil
}

// rejectForbiddenSecretKeys scans raw JSON for forbidden plaintext secret keys or PEM key blobs.
func rejectForbiddenSecretKeys(raw []byte) error {
	var parsed any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return model.NewConfigImportInvalidError(err.Error())
	}
	return scanJSONForSecrets(parsed, "")
}

func scanJSONForSecrets(v any, path string) error {
	switch node := v.(type) {
	case map[string]any:
		for k, val := range node {
			childPath := k
			if path != "" {
				childPath = path + "." + k
			}
			lowerKey := strings.ToLower(k)
			if _, forbidden := forbiddenSecretKeys[lowerKey]; forbidden {
				if s, ok := val.(string); ok && strings.TrimSpace(s) != "" {
					return model.NewConfigSecretForbiddenError(childPath)
				}
			}
			if err := scanJSONForSecrets(val, childPath); err != nil {
				return err
			}
		}
	case []any:
		for i, elem := range node {
			childPath := path + "[" + strconv.Itoa(i) + "]"
			if err := scanJSONForSecrets(elem, childPath); err != nil {
				return err
			}
		}
	case string:
		if containsPEMPrivateKey(node) {
			if path == "" {
				path = "payload"
			}
			return model.NewConfigSecretForbiddenError(path)
		}
	}
	return nil
}

// scanOutboundZeroSecrets runs a final pre-write hygiene check on serialized config bytes.
func scanOutboundZeroSecrets(raw []byte) error {
	if bytes.Contains(bytes.ToUpper(raw), []byte("-----BEGIN ")) &&
		bytes.Contains(bytes.ToUpper(raw), []byte("PRIVATE KEY-----")) {
		return model.NewConfigSecretForbiddenError("config.json")
	}
	return rejectForbiddenSecretKeys(raw)
}

// sanitizeWebhookURLForExport strips embedded userinfo and redacts sensitive query parameters.
func sanitizeWebhookURLForExport(rawURL string) string {
	if strings.TrimSpace(rawURL) == "" {
		return ""
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	u.User = nil
	if u.RawQuery != "" {
		q := u.Query()
		modified := false
		for k := range q {
			if _, sensitive := sensitiveQueryParams[strings.ToLower(k)]; sensitive {
				q.Set(k, "REDACTED")
				modified = true
			}
		}
		if modified {
			u.RawQuery = q.Encode()
		}
	}
	return u.String()
}
