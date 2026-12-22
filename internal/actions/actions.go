package actions

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/ltjjsyl/moni/internal/model"
	"github.com/ltjjsyl/moni/internal/sshpool"
	"github.com/ltjjsyl/moni/internal/tasks"
	"github.com/ltjjsyl/moni/internal/vault"
)

// SSHCommandInfo is returned by GET /api/hosts/:id/ssh-command (Q1).
type SSHCommandInfo struct {
	HostID          string `json:"host_id"`
	Alias           string `json:"alias"`
	Address         string `json:"address"`
	SSHCommand      string `json:"ssh_command"`
	TerminalCommand string `json:"terminal_command"`
}

// RunResult is returned by POST /api/hosts/:id/actions/:actionId/run (Q2, Q3).
type RunResult struct {
	ActionID     string            `json:"action_id"`
	HostID       string            `json:"host_id"`
	HostAlias    string            `json:"host_alias"`
	ExitCode     int               `json:"exit_code"`
	Stdout       string            `json:"stdout"`
	Stderr       string            `json:"stderr"`
	Output       string            `json:"output"`
	DurationMs   int64             `json:"duration_ms"`
	TimedOut     bool              `json:"timed_out"`
	Truncated    bool              `json:"truncated"`
	DroppedBytes int64             `json:"dropped_bytes,omitempty"`
	ExecutedAt   time.Time         `json:"executed_at"`
	Error        *model.TypedError `json:"error,omitempty"`
}

// BuildSSHCommand produces POSIX-safe copyable SSH and macOS Terminal launch commands (Q1).
func BuildSSHCommand(host model.HostConfig) SSHCommandInfo {
	if host.Kind == model.HostKindLocal {
		return SSHCommandInfo{
			HostID:          host.ID,
			Alias:           host.Alias,
			Address:         "127.0.0.1",
			SSHCommand:      "zsh -l",
			TerminalCommand: `osascript -e 'tell application "Terminal" to activate'`,
		}
	}
	port := host.Port
	if port <= 0 {
		port = 22
	}
	var parts []string
	parts = append(parts, "ssh")
	if port != 22 {
		parts = append(parts, "-p", fmt.Sprintf("%d", port))
	}
	if strings.TrimSpace(host.KeyPath) != "" {
		parts = append(parts, "-i", tasks.ShellQuote(host.KeyPath))
	}
	target := host.Hostname
	if strings.TrimSpace(host.Username) != "" {
		target = host.Username + "@" + host.Hostname
	}
	parts = append(parts, tasks.ShellQuote(target))
	sshCmd := strings.Join(parts, " ")

	addr := host.Hostname
	if port != 22 {
		addr = fmt.Sprintf("%s:%d", host.Hostname, port)
	}

	// Safe AppleScript escaping for macOS Terminal.app launch
	escaped := strings.ReplaceAll(sshCmd, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	termCmd := fmt.Sprintf(`osascript -e 'tell application "Terminal" to do script "%s"' -e 'tell application "Terminal" to activate'`, escaped)

	return SSHCommandInfo{
		HostID:          host.ID,
		Alias:           host.Alias,
		Address:         addr,
		SSHCommand:      sshCmd,
		TerminalCommand: termCmd,
	}
}

// MatchesHost reports whether action applies to host based on scope_type and scope_target (Q2).
func MatchesHost(action model.QuickActionConfig, host model.HostConfig) bool {
	switch action.ScopeType {
	case model.ActionScopeAll:
		return true
	case model.ActionScopeHost:
		return action.ScopeTarget == host.ID || action.ScopeTarget == host.Alias
	case model.ActionScopeTag:
		for _, tag := range host.Tags {
			if tag == action.ScopeTarget {
				return true
			}
		}
		return false
	default:
		return false
	}
}

// Executor runs custom quick actions with backend-enforced Q3 confirmation guardrail.
type Executor struct {
	runner tasks.CommandRunner
}

func NewExecutor(runner tasks.CommandRunner) *Executor {
	return &Executor{runner: runner}
}

// Run enforces Q3 confirmation before executing action.Command on host with timeout & bounded output.
func (e *Executor) Run(
	ctx context.Context,
	host model.HostConfig,
	cred *vault.CredentialEntry,
	action model.QuickActionConfig,
	confirmed bool,
	targetHostName string,
) (RunResult, error) {
	// Q3 Safety Guardrail — ALWAYS enforced on backend regardless of UI state!
	if action.RequireConfirmation {
		if !confirmed || strings.TrimSpace(targetHostName) != host.Alias {
			return RunResult{}, model.NewConfirmationRequiredError(host.Alias)
		}
	}

	timeoutSec := action.TimeoutSec
	if timeoutSec <= 0 {
		timeoutSec = 15
	}
	if timeoutSec > 300 {
		timeoutSec = 300
	}

	res, err := e.runner.ExecCommand(
		ctx,
		host,
		cred,
		action.Command,
		time.Duration(timeoutSec)*time.Second,
		sshpool.DefaultMaxActionBytes,
	)

	combined := res.Stdout
	if res.Stderr != "" {
		if combined != "" && !strings.HasSuffix(combined, "\n") {
			combined += "\n"
		}
		combined += res.Stderr
	}

	out := RunResult{
		ActionID:     action.ID,
		HostID:       host.ID,
		HostAlias:    host.Alias,
		ExitCode:     res.ExitCode,
		Stdout:       res.Stdout,
		Stderr:       res.Stderr,
		Output:       combined,
		DurationMs:   res.Duration.Milliseconds(),
		TimedOut:     res.TimedOut,
		Truncated:    res.Truncated,
		DroppedBytes: res.DroppedBytes,
		ExecutedAt:   time.Now().UTC(),
	}

	if err != nil {
		if te, ok := err.(*model.TypedError); ok {
			out.Error = te
		} else {
			out.Error = model.NewHostUnreachableError(host.Alias, err.Error())
		}
	}
	return out, nil
}
