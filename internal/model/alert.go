package model

import (
	"encoding/json"
	"time"
)

type AlertSeverity string

const (
	AlertSeverityInfo     AlertSeverity = "info"
	AlertSeverityWarning  AlertSeverity = "warning"
	AlertSeverityCritical AlertSeverity = "critical"
)

func (s AlertSeverity) Valid() bool {
	return s == AlertSeverityInfo || s == AlertSeverityWarning || s == AlertSeverityCritical
}

type AlertCategory string

const (
	AlertCategoryHostOffline   AlertCategory = "host_offline"
	AlertCategoryHostRecovery  AlertCategory = "host_recovery"
	AlertCategoryCPU           AlertCategory = "cpu"
	AlertCategoryMemory        AlertCategory = "memory"
	AlertCategoryDisk          AlertCategory = "disk"
	AlertCategoryTaskAbnormal  AlertCategory = "task_abnormal"
	AlertCategoryTaskSucceeded AlertCategory = "task_succeeded"
	AlertCategoryTaskFailed    AlertCategory = "task_failed"
	AlertCategoryTaskOvertime  AlertCategory = "task_overtime"
)

func (c AlertCategory) Valid() bool {
	switch c {
	case AlertCategoryHostOffline, AlertCategoryHostRecovery,
		AlertCategoryCPU, AlertCategoryMemory, AlertCategoryDisk,
		AlertCategoryTaskAbnormal, AlertCategoryTaskSucceeded,
		AlertCategoryTaskFailed, AlertCategoryTaskOvertime:
		return true
	}
	return false
}

type SuppressReason string

const (
	SuppressNone         SuppressReason = ""
	SuppressDND          SuppressReason = "dnd"
	SuppressQuietHours   SuppressReason = "quiet_hours"
	SuppressMuted        SuppressReason = "muted"
	SuppressCooldown     SuppressReason = "cooldown"
	SuppressSleepGrace   SuppressReason = "sleep_grace"
	SuppressLocalOffline SuppressReason = "local_offline"
)

// AlertRuleConfig matches PROJECT.md §2 AlertRuleConfig.
// WebhookCredentialID is an opaque vault reference, stripped on redacted export.
type AlertRuleConfig struct {
	HostOfflineEnabled   bool    `json:"host_offline_enabled"`
	CPUThreshold         float64 `json:"cpu_threshold"`
	MemThreshold         float64 `json:"mem_threshold"`
	DiskThreshold        float64 `json:"disk_threshold"`
	SustainedDurationSec int     `json:"sustained_duration_sec"`
	CooldownSec          int     `json:"cooldown_sec"`
	RecoveryEnabled      bool    `json:"recovery_enabled"`
	TaskAbnormalEnabled  bool    `json:"task_abnormal_enabled"`
	TaskCompleteEnabled  bool    `json:"task_complete_enabled"`
	TaskFailEnabled      bool    `json:"task_fail_enabled"`
	TaskOvertimeEnabled  bool    `json:"task_overtime_enabled"`
	DNDEnabled           bool    `json:"dnd_enabled"`
	QuietHoursEnabled    bool    `json:"quiet_hours_enabled"`
	QuietStart           string  `json:"quiet_start"`
	QuietEnd             string  `json:"quiet_end"`
	WebhookEnabled       bool    `json:"webhook_enabled"`
	WebhookURL           string  `json:"webhook_url"`
	WebhookCredentialID  string  `json:"webhook_credential_id,omitempty"`
}

// AlertRuleAPIView exposes has_webhook_secret without exposing credential_id or secret.
type AlertRuleAPIView struct {
	AlertRuleConfig
	HasWebhookSecret bool `json:"has_webhook_secret"`
}

func (v AlertRuleAPIView) MarshalJSON() ([]byte, error) {
	cfg := v.AlertRuleConfig
	cfg.WebhookCredentialID = ""
	type alias struct {
		AlertRuleConfig
		HasWebhookSecret bool `json:"has_webhook_secret"`
	}
	return json.Marshal(alias{
		AlertRuleConfig:  cfg,
		HasWebhookSecret: v.HasWebhookSecret,
	})
}

type AlertEvent struct {
	ID               string         `json:"id"`
	Timestamp        time.Time      `json:"timestamp"`
	Severity         AlertSeverity  `json:"severity"`
	Category         AlertCategory  `json:"category"`
	HostID           string         `json:"host_id"`
	HostAlias        string         `json:"host_alias"`
	TaskID           string         `json:"task_id"`
	TaskName         string         `json:"task_name"`
	TitleZH          string         `json:"title_zh"`
	TitleEN          string         `json:"title_en"`
	BodyZH           string         `json:"body_zh"`
	BodyEN           string         `json:"body_en"`
	SuppressedReason SuppressReason `json:"suppressed_reason"`
	WebhookSent      bool           `json:"webhook_sent"`
	Read             bool           `json:"read"`
}
