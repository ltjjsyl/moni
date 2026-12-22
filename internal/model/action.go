package model

import (
	"encoding/json"
	"time"
)

type ActionScopeType string

const (
	ActionScopeHost ActionScopeType = "host"
	ActionScopeTag  ActionScopeType = "tag"
	ActionScopeAll  ActionScopeType = "all"
)

func (s ActionScopeType) Valid() bool {
	return s == ActionScopeHost || s == ActionScopeTag || s == ActionScopeAll
}

type QuickActionConfig struct {
	ID                  string          `json:"id"`
	Name                string          `json:"name"`
	Command             string          `json:"command"`
	ScopeType           ActionScopeType `json:"scope_type"`
	ScopeTarget         string          `json:"scope_target"`
	TimeoutSec          int             `json:"timeout_sec"`
	ShowOutput          bool            `json:"show_output"`
	IsReadOnly          bool            `json:"is_read_only"`
	RequireConfirmation bool            `json:"require_confirmation"`
}

// NewQuickActionConfig enforces Q3 default: non-read-only commands default RequireConfirmation=true.
func NewQuickActionConfig(id, name, command string, scopeType ActionScopeType, scopeTarget string, isReadOnly bool) QuickActionConfig {
	return QuickActionConfig{
		ID:                  id,
		Name:                name,
		Command:             command,
		ScopeType:           scopeType,
		ScopeTarget:         scopeTarget,
		TimeoutSec:          15,
		ShowOutput:          true,
		IsReadOnly:          isReadOnly,
		RequireConfirmation: !isReadOnly,
	}
}

// UnmarshalJSON ensures that if require_confirmation is omitted from JSON and is_read_only is false,
// RequireConfirmation safely defaults to true (PRD Q3 guardrail). Explicit false is still honored.
func (q *QuickActionConfig) UnmarshalJSON(data []byte) error {
	type rawAction struct {
		ID                  string          `json:"id"`
		Name                string          `json:"name"`
		Command             string          `json:"command"`
		ScopeType           ActionScopeType `json:"scope_type"`
		ScopeTarget         string          `json:"scope_target"`
		TimeoutSec          *int            `json:"timeout_sec"`
		ShowOutput          bool            `json:"show_output"`
		IsReadOnly          bool            `json:"is_read_only"`
		RequireConfirmation *bool           `json:"require_confirmation"`
	}
	var raw rawAction
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	timeout := 15
	if raw.TimeoutSec != nil {
		timeout = *raw.TimeoutSec
	}
	reqConfirm := !raw.IsReadOnly
	if raw.RequireConfirmation != nil {
		reqConfirm = *raw.RequireConfirmation
	}
	*q = QuickActionConfig{
		ID:                  raw.ID,
		Name:                raw.Name,
		Command:             raw.Command,
		ScopeType:           raw.ScopeType,
		ScopeTarget:         raw.ScopeTarget,
		TimeoutSec:          timeout,
		ShowOutput:          raw.ShowOutput,
		IsReadOnly:          raw.IsReadOnly,
		RequireConfirmation: reqConfirm,
	}
	return nil
}

type QuickActionResult struct {
	ActionID   string      `json:"action_id"`
	HostID     string      `json:"host_id"`
	HostAlias  string      `json:"host_alias"`
	ExitCode   int         `json:"exit_code"`
	Output     string      `json:"output"`
	Truncated  bool        `json:"truncated"`
	DurationMs int64       `json:"duration_ms"`
	ExecutedAt time.Time   `json:"executed_at"`
	Error      *TypedError `json:"error,omitempty"`
}
