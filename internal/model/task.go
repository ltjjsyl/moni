package model

import "time"

type TaskSourceType string

const (
	TaskSourceProcess TaskSourceType = "process"
	TaskSourceDocker  TaskSourceType = "docker"
	TaskSourceRule    TaskSourceType = "rule"
	TaskSourceProbe   TaskSourceType = "probe"
)

func (t TaskSourceType) Valid() bool {
	switch t {
	case TaskSourceProcess, TaskSourceDocker, TaskSourceRule, TaskSourceProbe:
		return true
	}
	return false
}

type TaskState string

const (
	TaskStateRunning     TaskState = "running"
	TaskStateSucceeded   TaskState = "succeeded"
	TaskStateFailed      TaskState = "failed"
	TaskStateTimedOut    TaskState = "timed_out"
	TaskStateUnreachable TaskState = "unreachable"
)

func (s TaskState) Valid() bool {
	switch s {
	case TaskStateRunning, TaskStateSucceeded, TaskStateFailed, TaskStateTimedOut, TaskStateUnreachable:
		return true
	}
	return false
}

type TaskConfig struct {
	ID                  string         `json:"id"`
	Name                string         `json:"name"`
	HostID              string         `json:"host_id"`
	SourceType          TaskSourceType `json:"source_type"`
	MatchPattern        string         `json:"match_pattern"`
	ContainerName       string         `json:"container_name"`
	LockFile            string         `json:"lock_file"`
	LogPath             string         `json:"log_path"`
	DoneMarker          string         `json:"done_marker"`
	FailMarker          string         `json:"fail_marker"`
	StatusFile          string         `json:"status_file"`
	ProbeCommand        string         `json:"probe_command"`
	ExpectedDurationSec int            `json:"expected_duration_sec"`
	RetentionSec        int            `json:"retention_sec"`
	Muted               bool           `json:"muted"`
	Enabled             bool           `json:"enabled"`
}

func NewTaskConfig(id, name, hostID string, sourceType TaskSourceType) TaskConfig {
	return TaskConfig{
		ID:           id,
		Name:         name,
		HostID:       hostID,
		SourceType:   sourceType,
		RetentionSec: 3600,
		Enabled:      true,
	}
}

type TaskRuntimeState struct {
	TaskID          string      `json:"task_id"`
	HostID          string      `json:"host_id"`
	State           TaskState   `json:"state"`
	StartedAt       *time.Time  `json:"started_at"`
	EndedAt         *time.Time  `json:"ended_at"`
	ElapsedSec      int64       `json:"elapsed_sec"`
	CPUPercent      float64     `json:"cpu_percent"`
	MemPercent      float64     `json:"mem_percent"`
	Summary         string      `json:"summary"`
	ProgressPercent *float64    `json:"progress_percent"`
	ProgressLabel   string      `json:"progress_label"`
	Dismissed       bool        `json:"dismissed"`
	LastCheckedAt   *time.Time  `json:"last_checked_at"`
	Error           *TypedError `json:"error,omitempty"`
}

type TaskHistoryEntry struct {
	ID          string         `json:"id"`
	TaskID      string         `json:"task_id"`
	TaskName    string         `json:"task_name"`
	HostID      string         `json:"host_id"`
	HostAlias   string         `json:"host_alias"`
	SourceType  TaskSourceType `json:"source_type"`
	StartedAt   time.Time      `json:"started_at"`
	EndedAt     time.Time      `json:"ended_at"`
	DurationSec int64          `json:"duration_sec"`
	FinalState  TaskState      `json:"final_state"`
	Summary     string         `json:"summary"`
}

type TaskLogTail struct {
	TaskID    string      `json:"task_id"`
	HostID    string      `json:"host_id"`
	LogPath   string      `json:"log_path"`
	Lines     []string    `json:"lines"`
	Truncated bool        `json:"truncated"`
	NoticeZH  string      `json:"notice_zh,omitempty"`
	NoticeEN  string      `json:"notice_en,omitempty"`
	FetchedAt time.Time   `json:"fetched_at"`
	Error     *TypedError `json:"error,omitempty"`
}
