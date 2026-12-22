package model

import "time"

type GlobalBadgeStatus string

const (
	BadgeAllNormal    GlobalBadgeStatus = "all_normal"
	BadgeWarning      GlobalBadgeStatus = "warning"
	BadgeErrorOffline GlobalBadgeStatus = "error_offline"
	BadgeTasksRunning GlobalBadgeStatus = "tasks_running"
	BadgePausedMuted  GlobalBadgeStatus = "paused_muted"
)

type MenuBarSummary struct {
	Badge            GlobalBadgeStatus `json:"badge"`
	OnlineHosts      int               `json:"online_hosts"`
	OfflineHosts     int               `json:"offline_hosts"`
	TotalHosts       int               `json:"total_hosts"`
	WarningHosts     int               `json:"warning_hosts"`
	RunningTasks     int               `json:"running_tasks"`
	FailedTasks      int               `json:"failed_tasks"`
	DisplayText      string            `json:"display_text"`
	DisplayHostID    string            `json:"display_host_id"`
	DisplayHostAlias string            `json:"display_host_alias"`
	PausedUntil      *time.Time        `json:"paused_until"`
	Muted            bool              `json:"muted"`
	LastRefreshAt    *time.Time        `json:"last_refresh_at"`
}

type SystemLifecycleState struct {
	Sleeping             bool       `json:"sleeping"`
	InWakeGrace          bool       `json:"in_wake_grace"`
	WakeGraceUntil       *time.Time `json:"wake_grace_until"`
	LocalOffline         bool       `json:"local_offline"`
	OnBattery            bool       `json:"on_battery"`
	PopoverOpen          bool       `json:"popover_open"`
	GlobalPaused         bool       `json:"global_paused"`
	GlobalPausedUntil    *time.Time `json:"global_paused_until"`
	GlobalMuted          bool       `json:"global_muted"`
	EffectiveIntervalSec int        `json:"effective_interval_sec"`
	BannerZH             string     `json:"banner_zh"`
	BannerEN             string     `json:"banner_en"`
}

type LicenseLimits struct {
	MaxHosts           int              `json:"max_hosts"` // 1 for free, -1 for unlimited
	MaxTasks           int              `json:"max_tasks"` // 1 for free, -1 for unlimited
	AllowedTaskSources []TaskSourceType `json:"allowed_task_sources"`
}

type LicenseStatus struct {
	Tier      LicenseTier     `json:"tier"`
	KeyMasked string          `json:"key_masked"`
	Activated bool            `json:"activated"`
	Limits    LicenseLimits   `json:"limits"`
	Features  map[string]bool `json:"features"`
}

type TrendPoint struct {
	Timestamp        time.Time `json:"timestamp"`
	CPUPercent       float64   `json:"cpu_percent"`
	MemPercent       float64   `json:"mem_percent"`
	NetRxBytesPerSec float64   `json:"net_rx_bytes_per_sec"`
	NetTxBytesPerSec float64   `json:"net_tx_bytes_per_sec"`
}

type DiagnosticLogEntry struct {
	Timestamp time.Time         `json:"timestamp"`
	Level     string            `json:"level"`
	Component string            `json:"component"`
	HostID    string            `json:"host_id,omitempty"`
	Message   string            `json:"message"`
	Fields    map[string]string `json:"fields,omitempty"`
}

// DiagnosticBundle is returned by GET /api/diagnostics with bilingual privacy notice (S4).
type DiagnosticBundle struct {
	GeneratedAt     time.Time            `json:"generated_at"`
	AppVersion      string               `json:"app_version,omitempty"`
	Redacted        bool                 `json:"redacted"`
	PrivacyNoticeZH string               `json:"privacy_notice_zh"`
	PrivacyNoticeEN string               `json:"privacy_notice_en"`
	EntryCount      int                  `json:"entry_count"`
	Entries         []DiagnosticLogEntry `json:"entries"`
}

type ImportMode string

const (
	ImportModeMerge   ImportMode = "merge"
	ImportModeReplace ImportMode = "replace"
)

func (m ImportMode) Valid() bool {
	return m == ImportModeMerge || m == ImportModeReplace
}

type RedactedConfigExport struct {
	SchemaVersion int                 `json:"schema_version"`
	ExportedAt    time.Time           `json:"exported_at"`
	Redacted      bool                `json:"redacted"`
	NoticeZH      string              `json:"notice_zh"`
	NoticeEN      string              `json:"notice_en"`
	Hosts         []HostConfig        `json:"hosts"`
	Tasks         []TaskConfig        `json:"tasks"`
	Alerts        AlertRuleConfig     `json:"alerts"`
	Actions       []QuickActionConfig `json:"actions"`
	Preferences   Preferences         `json:"preferences"`
}
