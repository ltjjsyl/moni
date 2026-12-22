package tasks

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ltjjsyl/moni/internal/model"
	"github.com/ltjjsyl/moni/internal/sshpool"
	"github.com/ltjjsyl/moni/internal/store"
	"github.com/ltjjsyl/moni/internal/vault"
)

const (
	DefaultTaskProbeTimeout = 8 * time.Second
	DefaultLogTailTimeout   = 8 * time.Second
	MinLogLines             = 1
	DefaultLogLines         = 100
	MaxLogLines             = 200
)

// CommandRunner abstracts local/SSH execution for tasks (implemented by *prober.Prober).
type CommandRunner interface {
	ExecCommand(ctx context.Context, host model.HostConfig, cred *vault.CredentialEntry, cmd string, timeout time.Duration, maxBytes int) (sshpool.ExecResult, error)
}

// TaskTransition captures a state change emitted to alerts/SSE.
type TaskTransition struct {
	Task        model.TaskConfig
	HostAlias   string
	PrevState   model.TaskState
	NewState    model.TaskState
	Runtime     model.TaskRuntimeState
	JustOvertime bool
}

// Manager evaluates background tasks (T1–T6), maintains runtime state, records history (T5),
// and serves bounded read-only log tails (T4).
type Manager struct {
	mu           sync.RWMutex
	runner       CommandRunner
	store        *store.Store
	runtimes     map[string]model.TaskRuntimeState
	overtimeSent map[string]bool
}

func NewManager(runner CommandRunner, st *store.Store) *Manager {
	return &Manager{
		runner:       runner,
		store:        st,
		runtimes:     make(map[string]model.TaskRuntimeState),
		overtimeSent: make(map[string]bool),
	}
}

func (m *Manager) GetRuntime(taskID string) (model.TaskRuntimeState, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	rt, ok := m.runtimes[taskID]
	return rt, ok
}

func (m *Manager) AllRuntimes() map[string]model.TaskRuntimeState {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]model.TaskRuntimeState, len(m.runtimes))
	for k, v := range m.runtimes {
		out[k] = v
	}
	return out
}

func (m *Manager) RemoveTask(taskID string) {
	m.mu.Lock()
	delete(m.runtimes, taskID)
	delete(m.overtimeSent, taskID)
	m.mu.Unlock()
}

func (m *Manager) Dismiss(taskID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	rt, ok := m.runtimes[taskID]
	if !ok {
		return false
	}
	rt.Dismissed = true
	m.runtimes[taskID] = rt
	return true
}

// MarkHostUnreachable marks all enabled tasks on hostID as unreachable without discarding timestamps.
func (m *Manager) MarkHostUnreachable(host model.HostConfig, hostTasks []model.TaskConfig) []TaskTransition {
	now := time.Now().UTC()
	var transitions []TaskTransition

	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range hostTasks {
		if !t.Enabled {
			continue
		}
		prev, existed := m.runtimes[t.ID]
		next := prev
		next.TaskID = t.ID
		next.HostID = t.HostID
		next.LastCheckedAt = &now
		if !existed || (prev.State != model.TaskStateSucceeded && prev.State != model.TaskStateFailed) {
			next.State = model.TaskStateUnreachable
			next.Summary = fmt.Sprintf("主机 %s 失联，无法探测任务状态", host.Alias)
		}
		m.runtimes[t.ID] = next
		if !existed || prev.State != next.State {
			transitions = append(transitions, TaskTransition{
				Task:      t,
				HostAlias: host.Alias,
				PrevState: prev.State,
				NewState:  next.State,
				Runtime:   next,
			})
		}
	}
	return transitions
}

// EvaluateForHost evaluates all enabled tasks belonging to host using snap + remote probes as needed.
func (m *Manager) EvaluateForHost(ctx context.Context, host model.HostConfig, cred *vault.CredentialEntry, snap *model.HostMetricsSnapshot, hostTasks []model.TaskConfig) []TaskTransition {
	now := time.Now().UTC()
	var transitions []TaskTransition

	for _, t := range hostTasks {
		if !t.Enabled {
			continue
		}
		m.mu.RLock()
		prev, existed := m.runtimes[t.ID]
		alreadyOvertime := m.overtimeSent[t.ID]
		m.mu.RUnlock()

		next := prev
		next.TaskID = t.ID
		next.HostID = t.HostID
		next.LastCheckedAt = &now

		switch t.SourceType {
		case model.TaskSourceProcess:
			evalProcess(t, snap, prev, existed, now, &next)
		case model.TaskSourceDocker:
			evalDocker(t, snap, prev, existed, now, &next)
		case model.TaskSourceRule:
			m.evalRule(ctx, host, cred, t, prev, existed, now, &next)
		case model.TaskSourceProbe:
			m.evalProbe(ctx, host, cred, t, prev, existed, now, &next)
		}

		// Re-show card if a previously dismissed finished task starts running again.
		if next.State == model.TaskStateRunning && prev.State != model.TaskStateRunning {
			next.Dismissed = false
			alreadyOvertime = false
		}

		// Compute elapsed time
		if next.StartedAt != nil {
			if next.EndedAt != nil {
				next.ElapsedSec = int64(next.EndedAt.Sub(*next.StartedAt).Seconds())
			} else if next.ElapsedSec == 0 || t.SourceType != model.TaskSourceProcess {
				next.ElapsedSec = int64(now.Sub(*next.StartedAt).Seconds())
			}
			if next.ElapsedSec < 0 {
				next.ElapsedSec = 0
			}
		}

		// Overtime check (T2 / A2)
		justOvertime := false
		if next.State == model.TaskStateRunning && t.ExpectedDurationSec > 0 && next.ElapsedSec > int64(t.ExpectedDurationSec) {
			next.State = model.TaskStateTimedOut
			if !alreadyOvertime {
				justOvertime = true
				alreadyOvertime = true
			}
		}

		// Record task completion history on transition to terminal state (T5)
		isTerminal := next.State == model.TaskStateSucceeded || next.State == model.TaskStateFailed || next.State == model.TaskStateTimedOut
		wasTerminal := existed && (prev.State == model.TaskStateSucceeded || prev.State == model.TaskStateFailed || prev.State == model.TaskStateTimedOut)
		if isTerminal && !wasTerminal {
			if next.EndedAt == nil {
				end := now
				next.EndedAt = &end
			}
			started := now
			if next.StartedAt != nil {
				started = *next.StartedAt
			}
			durSec := next.ElapsedSec
			if durSec <= 0 {
				durSec = int64(next.EndedAt.Sub(started).Seconds())
			}
			if m.store != nil {
				m.store.AddTaskHistory(model.TaskHistoryEntry{
					ID:          newID("th"),
					TaskID:      t.ID,
					TaskName:    t.Name,
					HostID:      t.HostID,
					HostAlias:   host.Alias,
					SourceType:  t.SourceType,
					StartedAt:   started,
					EndedAt:     *next.EndedAt,
					DurationSec: durSec,
					FinalState:  next.State,
					Summary:     next.Summary,
				})
			}
		}

		// Auto-dismiss finished tasks past retention_sec (T5)
		if isTerminal && t.RetentionSec > 0 && next.EndedAt != nil {
			if int(now.Sub(*next.EndedAt).Seconds()) >= t.RetentionSec {
				next.Dismissed = true
			}
		}

		m.mu.Lock()
		m.runtimes[t.ID] = next
		m.overtimeSent[t.ID] = alreadyOvertime
		m.mu.Unlock()

		if !existed || prev.State != next.State || justOvertime {
			transitions = append(transitions, TaskTransition{
				Task:         t,
				HostAlias:    host.Alias,
				PrevState:    prev.State,
				NewState:     next.State,
				Runtime:      next,
				JustOvertime: justOvertime,
			})
		}
	}

	return transitions
}

func evalProcess(t model.TaskConfig, snap *model.HostMetricsSnapshot, prev model.TaskRuntimeState, existed bool, now time.Time, next *model.TaskRuntimeState) {
	pat := strings.ToLower(strings.TrimSpace(t.MatchPattern))
	var matched *model.ProcessInfo
	if snap != nil && pat != "" {
		for i := range snap.Processes {
			p := &snap.Processes[i]
			if strings.Contains(strings.ToLower(p.Args), pat) || strings.Contains(strings.ToLower(p.Comm), pat) {
				matched = p
				break
			}
		}
	}
	if matched != nil {
		next.State = model.TaskStateRunning
		next.EndedAt = nil
		if matched.ElapsedSec > 0 {
			st := now.Add(-time.Duration(matched.ElapsedSec) * time.Second)
			next.StartedAt = &st
			next.ElapsedSec = int64(matched.ElapsedSec)
		} else if next.StartedAt == nil {
			st := now
			next.StartedAt = &st
		}
		next.CPUPercent = matched.CPUPercent
		next.MemPercent = matched.MemPercent
		next.Summary = fmt.Sprintf("PID %d · CPU %.1f%% · MEM %.1f%% · %s", matched.PID, matched.CPUPercent, matched.MemPercent, truncateOneLine(matched.Args, 80))
		if pct, label := ParseProgress(matched.Args); pct != nil {
			next.ProgressPercent = pct
			next.ProgressLabel = label
		}
		return
	}

	// Process not found
	next.CPUPercent = 0
	next.MemPercent = 0
	if existed && (prev.State == model.TaskStateRunning || prev.State == model.TaskStateTimedOut) {
		next.State = model.TaskStateSucceeded
		end := now
		next.EndedAt = &end
		pct := 100.0
		next.ProgressPercent = &pct
		next.Summary = fmt.Sprintf("进程「%s」已结束", t.MatchPattern)
	} else if !existed {
		next.State = model.TaskStateSucceeded
		st := now
		next.StartedAt = &st
		next.EndedAt = &st
		next.Summary = fmt.Sprintf("未检测到运行中的进程「%s」", t.MatchPattern)
	}
}

func evalDocker(t model.TaskConfig, snap *model.HostMetricsSnapshot, prev model.TaskRuntimeState, existed bool, now time.Time, next *model.TaskRuntimeState) {
	target := strings.TrimPrefix(strings.TrimSpace(t.ContainerName), "/")
	var matched *model.DockerContainer
	if snap != nil && snap.Docker.State == model.DockerStateOK && target != "" {
		for i := range snap.Docker.Containers {
			c := &snap.Docker.Containers[i]
			cname := strings.TrimPrefix(c.Name, "/")
			if cname == target || strings.HasPrefix(c.ID, target) {
				matched = c
				break
			}
		}
	}
	if snap != nil && snap.Docker.State != model.DockerStateOK {
		next.State = model.TaskStateUnreachable
		if snap.Docker.ErrorZH != "" {
			next.Summary = snap.Docker.ErrorZH
		} else {
			next.Summary = "Docker 状态不可用"
		}
		return
	}
	if matched == nil {
		if existed && prev.State == model.TaskStateRunning {
			next.State = model.TaskStateFailed
			end := now
			next.EndedAt = &end
			next.Summary = fmt.Sprintf("容器 %s 已消失", target)
		} else {
			next.State = model.TaskStateFailed
			next.Summary = fmt.Sprintf("未找到容器 %s", target)
		}
		return
	}
	if matched.State == "running" && !matched.Abnormal {
		next.State = model.TaskStateRunning
		next.EndedAt = nil
		if next.StartedAt == nil {
			st := now
			next.StartedAt = &st
		}
		next.Summary = fmt.Sprintf("%s · %s", matched.Name, matched.Status)
		return
	}
	if matched.Abnormal || (matched.State == "exited" && !strings.Contains(strings.ToLower(matched.Status), "exited (0)")) {
		next.State = model.TaskStateFailed
		if next.EndedAt == nil {
			end := now
			next.EndedAt = &end
		}
		next.Summary = fmt.Sprintf("%s 异常：%s", matched.Name, matched.Status)
		return
	}
	// Clean exited (0)
	next.State = model.TaskStateSucceeded
	if next.EndedAt == nil {
		end := now
		next.EndedAt = &end
	}
	pct := 100.0
	next.ProgressPercent = &pct
	next.Summary = fmt.Sprintf("%s 已完成：%s", matched.Name, matched.Status)
}

func (m *Manager) evalRule(ctx context.Context, host model.HostConfig, cred *vault.CredentialEntry, t model.TaskConfig, prev model.TaskRuntimeState, existed bool, now time.Time, next *model.TaskRuntimeState) {
	if m.runner == nil {
		return
	}
	var script strings.Builder
	script.WriteString("# MONI_RULE_CHECK\n")
	if t.LockFile != "" {
		script.WriteString(fmt.Sprintf("if [ -e %s ]; then echo 'LOCK=1'; else echo 'LOCK=0'; fi\n", ShellQuote(t.LockFile)))
	}
	if t.StatusFile != "" {
		script.WriteString(fmt.Sprintf("if [ -r %s ]; then printf 'STATUS='; tail -n 1 %s | tr '\\r\\n' '  '; echo ''; fi\n", ShellQuote(t.StatusFile), ShellQuote(t.StatusFile)))
	}
	if t.LogPath != "" && (t.DoneMarker != "" || t.FailMarker != "") {
		script.WriteString(fmt.Sprintf("if [ -r %s ]; then\n", ShellQuote(t.LogPath)))
		if t.FailMarker != "" {
			script.WriteString(fmt.Sprintf("  if tail -n 200 %s | grep -Fq -- %s; then echo 'FAIL_HIT=1'; fi\n", ShellQuote(t.LogPath), ShellQuote(t.FailMarker)))
		}
		if t.DoneMarker != "" {
			script.WriteString(fmt.Sprintf("  if tail -n 200 %s | grep -Fq -- %s; then echo 'DONE_HIT=1'; fi\n", ShellQuote(t.LogPath), ShellQuote(t.DoneMarker)))
		}
		script.WriteString("fi\n")
	}

	res, err := m.runner.ExecCommand(ctx, host, cred, script.String(), DefaultTaskProbeTimeout, sshpool.DefaultMaxLogBytes)
	if err != nil {
		next.State = model.TaskStateUnreachable
		next.Summary = "规则探测失败：" + err.Error()
		return
	}

	var lockExists, failHit, doneHit bool
	var statusLine string
	for _, line := range strings.Split(res.Stdout, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "LOCK=1":
			lockExists = true
		case line == "FAIL_HIT=1":
			failHit = true
		case line == "DONE_HIT=1":
			doneHit = true
		case strings.HasPrefix(line, "STATUS="):
			statusLine = strings.TrimSpace(strings.TrimPrefix(line, "STATUS="))
		}
	}

	if statusLine != "" {
		next.Summary = truncateOneLine(statusLine, 120)
		if pct, label := ParseProgress(statusLine); pct != nil {
			next.ProgressPercent = pct
			next.ProgressLabel = label
		}
	}

	switch {
	case failHit:
		next.State = model.TaskStateFailed
		if next.EndedAt == nil {
			end := now
			next.EndedAt = &end
		}
		if next.Summary == "" {
			next.Summary = fmt.Sprintf("检测到失败标记「%s」", t.FailMarker)
		}
	case doneHit:
		next.State = model.TaskStateSucceeded
		if next.EndedAt == nil {
			end := now
			next.EndedAt = &end
		}
		pct := 100.0
		next.ProgressPercent = &pct
		if next.Summary == "" {
			next.Summary = fmt.Sprintf("检测到完成标记「%s」", t.DoneMarker)
		}
	case lockExists:
		next.State = model.TaskStateRunning
		next.EndedAt = nil
		if next.StartedAt == nil {
			st := now
			next.StartedAt = &st
		}
		if next.Summary == "" {
			next.Summary = fmt.Sprintf("锁文件存在：%s", t.LockFile)
		}
	default:
		if t.LockFile != "" && existed && prev.State == model.TaskStateRunning {
			next.State = model.TaskStateSucceeded
			end := now
			next.EndedAt = &end
			pct := 100.0
			next.ProgressPercent = &pct
			if next.Summary == "" {
				next.Summary = "锁文件已释放，任务完成"
			}
		} else if statusLine != "" {
			next.State = classifyProbeOutput(0, statusLine, prev.State)
			if next.State == model.TaskStateRunning && next.StartedAt == nil {
				st := now
				next.StartedAt = &st
			}
		} else if !existed {
			next.State = model.TaskStateRunning
			st := now
			next.StartedAt = &st
			next.Summary = "等待规则信号"
		}
	}
}

func (m *Manager) evalProbe(ctx context.Context, host model.HostConfig, cred *vault.CredentialEntry, t model.TaskConfig, prev model.TaskRuntimeState, existed bool, now time.Time, next *model.TaskRuntimeState) {
	if m.runner == nil || strings.TrimSpace(t.ProbeCommand) == "" {
		return
	}
	res, err := m.runner.ExecCommand(ctx, host, cred, t.ProbeCommand, DefaultTaskProbeTimeout, sshpool.DefaultMaxLogBytes)
	if err != nil {
		if te, ok := err.(*model.TypedError); ok && te.Code == model.ErrCommandTimeout {
			next.State = model.TaskStateTimedOut
			next.Summary = te.MessageZH
			return
		}
		next.State = model.TaskStateUnreachable
		next.Summary = "探针执行失败：" + err.Error()
		return
	}

	line := firstNonEmptyLine(res.Stdout)
	if line == "" {
		line = firstNonEmptyLine(res.Stderr)
	}
	next.Summary = truncateOneLine(line, 140)
	if pct, label := ParseProgress(line); pct != nil {
		next.ProgressPercent = pct
		next.ProgressLabel = label
	}

	next.State = classifyProbeOutput(res.ExitCode, line, prev.State)
	switch next.State {
	case model.TaskStateRunning:
		next.EndedAt = nil
		if next.StartedAt == nil {
			st := now
			next.StartedAt = &st
		}
	case model.TaskStateSucceeded:
		if next.EndedAt == nil {
			end := now
			next.EndedAt = &end
		}
		if next.StartedAt == nil {
			st := now
			next.StartedAt = &st
		}
		pct := 100.0
		next.ProgressPercent = &pct
	case model.TaskStateFailed:
		if next.EndedAt == nil {
			end := now
			next.EndedAt = &end
		}
		if next.StartedAt == nil {
			st := now
			next.StartedAt = &st
		}
	}
}

// classifyProbeOutput maps custom probe exit code & single-line output to TaskState:
// - exitCode != 0:
//   - exitCode == 124 -> timed_out
//   - else -> failed
// - exitCode == 0:
//   - output containing DONE/SUCCEEDED/COMPLETED/FINISHED/100% -> succeeded
//   - output containing FAIL/ERROR/CRASH -> failed
//   - otherwise -> running (active probe returning progress/status)
func classifyProbeOutput(exitCode int, line string, _ model.TaskState) model.TaskState {
	if exitCode == 124 {
		return model.TaskStateTimedOut
	}
	if exitCode != 0 {
		return model.TaskStateFailed
	}
	upper := strings.ToUpper(strings.TrimSpace(line))
	if strings.Contains(upper, "FAILED") || strings.HasPrefix(upper, "FAIL") || strings.HasPrefix(upper, "ERROR") {
		return model.TaskStateFailed
	}
	if strings.Contains(upper, "DONE") || strings.Contains(upper, "SUCCEEDED") ||
		strings.Contains(upper, "COMPLETED") || strings.Contains(upper, "FINISHED") ||
		strings.Contains(upper, "100%") {
		return model.TaskStateSucceeded
	}
	return model.TaskStateRunning
}

// FetchLogTail fetches the read-only trailing N lines of a task's log file or Docker container logs (T4, EC4, EC5).
func (m *Manager) FetchLogTail(ctx context.Context, host model.HostConfig, cred *vault.CredentialEntry, t model.TaskConfig, lines int) model.TaskLogTail {
	if lines < MinLogLines {
		lines = DefaultLogLines
	}
	if lines > MaxLogLines {
		lines = MaxLogLines
	}
	out := model.TaskLogTail{
		TaskID:    t.ID,
		HostID:    t.HostID,
		LogPath:   t.LogPath,
		Lines:     []string{},
		FetchedAt: time.Now().UTC(),
	}
	if m.runner == nil {
		out.Error = model.NewHostUnreachableError(host.Alias, "runner not initialized")
		return out
	}

	var cmd string
	switch {
	case strings.TrimSpace(t.LogPath) != "":
		cmd = fmt.Sprintf("tail -n %d -- %s", lines, ShellQuote(t.LogPath))
	case t.SourceType == model.TaskSourceDocker && strings.TrimSpace(t.ContainerName) != "":
		cmd = fmt.Sprintf("docker logs --tail %d %s 2>&1", lines, ShellQuote(t.ContainerName))
		out.LogPath = "docker://" + t.ContainerName
	case t.SourceType == model.TaskSourceProbe && strings.TrimSpace(t.ProbeCommand) != "":
		cmd = t.ProbeCommand
		out.LogPath = "probe"
	default:
		out.NoticeZH = "该任务未配置关联日志路径"
		out.NoticeEN = "No log path configured for this task"
		return out
	}

	res, err := m.runner.ExecCommand(ctx, host, cred, cmd, DefaultLogTailTimeout, sshpool.DefaultMaxLogBytes)
	if err != nil {
		if te, ok := err.(*model.TypedError); ok {
			out.Error = te
		} else {
			out.Error = model.NewHostUnreachableError(host.Alias, err.Error())
		}
		return out
	}

	combinedErr := strings.ToLower(res.Stderr + " " + res.Stdout)
	if res.ExitCode != 0 && (strings.Contains(combinedErr, "permission denied") || strings.Contains(combinedErr, "cannot open") && strings.Contains(combinedErr, "denied")) {
		scope := t.LogPath
		if scope == "" {
			scope = out.LogPath
		}
		out.Error = model.NewPermissionDeniedError(scope, strings.TrimSpace(res.Stderr))
		return out
	}

	raw := strings.ReplaceAll(res.Stdout, "\r\n", "\n")
	raw = strings.TrimRight(raw, "\n")
	if raw != "" {
		allLines := strings.Split(raw, "\n")
		if len(allLines) > lines {
			allLines = allLines[len(allLines)-lines:]
			out.Truncated = true
		}
		out.Lines = allLines
	}

	if res.Truncated {
		out.Truncated = true
	}
	if out.Truncated {
		out.NoticeZH = "输出较长，仅展示最新部分"
		out.NoticeEN = "Output was truncated; showing latest portion only"
	}
	return out
}

// Progress parsing regexes (T3)
var (
	rePercent   = regexp.MustCompile(`(\d{1,3}(?:\.\d+)?)\s*%`)
	reProgressK = regexp.MustCompile(`(?i)progress\s*[:=]\s*(\d{1,3}(?:\.\d+)?)`)
	reFraction  = regexp.MustCompile(`(?i)((?:epoch|step|stage|batch|iter|item|file)?\s*)(\d+)\s*(?:/|of)\s*(\d+)`)
)

// ParseProgress extracts a 0..100 percentage and short progress label from task output.
func ParseProgress(text string) (*float64, string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, ""
	}
	if m := rePercent.FindStringSubmatch(text); len(m) == 2 {
		if v, err := strconv.ParseFloat(m[1], 64); err == nil && v >= 0 && v <= 100 {
			return &v, truncateOneLine(text, 64)
		}
	}
	if m := reProgressK.FindStringSubmatch(text); len(m) == 2 {
		if v, err := strconv.ParseFloat(m[1], 64); err == nil && v >= 0 && v <= 100 {
			return &v, truncateOneLine(text, 64)
		}
	}
	if m := reFraction.FindStringSubmatch(text); len(m) == 4 {
		cur, err1 := strconv.ParseFloat(m[2], 64)
		tot, err2 := strconv.ParseFloat(m[3], 64)
		if err1 == nil && err2 == nil && tot > 0 && cur >= 0 && cur <= tot {
			v := float64(int((cur/tot)*1000)) / 10.0
			label := strings.TrimSpace(m[1])
			if label != "" {
				label = fmt.Sprintf("%s %s/%s", label, m[2], m[3])
			} else {
				label = fmt.Sprintf("%s/%s", m[2], m[3])
			}
			return &v, label
		}
	}
	return nil, ""
}

// ShellQuote safely single-quotes a string for POSIX /bin/sh.
func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

func firstNonEmptyLine(s string) string {
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if t := strings.TrimSpace(l); t != "" {
			return t
		}
	}
	return ""
}

func truncateOneLine(s string, maxLen int) string {
	s = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(s, "\r", " "), "\n", " "))
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return string(runes[:maxLen-1]) + "…"
}

func newID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}
