package alerts

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ltjjsyl/moni/internal/model"
	"github.com/ltjjsyl/moni/internal/store"
	"github.com/ltjjsyl/moni/internal/tasks"
)

// LifecycleSnapshot supplies sleep/wake/offline/mute state to the alert engine.
type LifecycleSnapshot struct {
	Sleeping     bool
	InWakeGrace  bool
	LocalOffline bool
	GlobalMuted  bool
}

// Engine evaluates host & task alert rules with sustained-duration spike filtering (A1),
// task lifecycle alerts (A2), cooldown/recovery/per-item mute (A3), rich contextual copy (A4),
// DND & overnight quiet hours (A5), and optional HMAC-signed Webhook delivery (A6).
type Engine struct {
	mu            sync.Mutex
	store         *store.Store
	nowFn         func() time.Time
	httpClient    *http.Client
	onAlert       func(model.AlertEvent)
	getWebhookSec func() string

	// Sustained breach start timestamp per key ("hostID:cpu" / "hostID:mem" / "hostID:disk:/")
	breachStart map[string]time.Time
	// Active firing state per key for recovery detection
	activeFiring map[string]bool
	// Last fired timestamp per cooldown key
	lastFired map[string]time.Time
}

func NewEngine(st *store.Store, onAlert func(model.AlertEvent), getWebhookSecret func() string) *Engine {
	return &Engine{
		store:         st,
		nowFn:         func() time.Time { return time.Now().UTC() },
		httpClient:    &http.Client{Timeout: 8 * time.Second},
		onAlert:       onAlert,
		getWebhookSec: getWebhookSecret,
		breachStart:   make(map[string]time.Time),
		activeFiring:  make(map[string]bool),
		lastFired:     make(map[string]time.Time),
	}
}

func (e *Engine) SetClock(fn func() time.Time) {
	e.mu.Lock()
	e.nowFn = fn
	e.mu.Unlock()
}

// EvaluateHostOffline processes a host connectivity failure or recovery (A1, A3, EC1, EC2).
func (e *Engine) EvaluateHostOffline(
	host model.HostConfig,
	isOffline bool,
	errObj *model.TypedError,
	rules model.AlertRuleConfig,
	lc LifecycleSnapshot,
) []model.AlertEvent {
	e.mu.Lock()
	now := e.nowFn()
	key := host.ID + ":offline"
	wasFiring := e.activeFiring[key]

	var events []model.AlertEvent

	if isOffline {
		if !rules.HostOfflineEnabled {
			e.mu.Unlock()
			return nil
		}
		if lc.Sleeping || lc.InWakeGrace || lc.LocalOffline {
			// Never count or fire offline alerts during sleep, wake grace, or local network drop (EC1, EC2)
			e.mu.Unlock()
			return nil
		}
		e.activeFiring[key] = true
		reasonTextZH := "连接中断"
		reasonTextEN := "connection lost"
		if errObj != nil {
			reasonTextZH = errObj.MessageZH
			reasonTextEN = errObj.MessageEN
		}
		ev := e.buildAndRecordLocked(now, key, host.Muted, rules, lc, model.AlertEvent{
			Severity:  model.AlertSeverityCritical,
			Category:  model.AlertCategoryHostOffline,
			HostID:    host.ID,
			HostAlias: host.Alias,
			TitleZH:   fmt.Sprintf("主机离线：%s", host.Alias),
			TitleEN:   fmt.Sprintf("Host Offline: %s", host.Alias),
			BodyZH:    fmt.Sprintf("主机「%s」(%s:%d) 当前无法连接：%s", host.Alias, host.Hostname, host.Port, reasonTextZH),
			BodyEN:    fmt.Sprintf("Host '%s' (%s:%d) is unreachable: %s", host.Alias, host.Hostname, host.Port, reasonTextEN),
		})
		if ev != nil {
			events = append(events, *ev)
		}
	} else {
		// Host is back online
		if wasFiring {
			delete(e.activeFiring, key)
			if rules.RecoveryEnabled && rules.HostOfflineEnabled {
				ev := e.buildAndRecordLocked(now, key+":recovery", host.Muted, rules, lc, model.AlertEvent{
					Severity:  model.AlertSeverityInfo,
					Category:  model.AlertCategoryHostRecovery,
					HostID:    host.ID,
					HostAlias: host.Alias,
					TitleZH:   fmt.Sprintf("主机已恢复在线：%s", host.Alias),
					TitleEN:   fmt.Sprintf("Host Recovered: %s", host.Alias),
					BodyZH:    fmt.Sprintf("主机「%s」(%s:%d) 已重新建立连接并恢复正常监控。", host.Alias, host.Hostname, host.Port),
					BodyEN:    fmt.Sprintf("Host '%s' (%s:%d) is back online and monitoring has resumed.", host.Alias, host.Hostname, host.Port),
				})
				if ev != nil {
					events = append(events, *ev)
				}
			}
		}
	}

	e.mu.Unlock()
	e.dispatchAsync(events, rules)
	return events
}

// EvaluateHostMetrics evaluates CPU, Memory, and Disk thresholds with sustained-duration filtering (A1, A3).
func (e *Engine) EvaluateHostMetrics(
	host model.HostConfig,
	snap *model.HostMetricsSnapshot,
	rules model.AlertRuleConfig,
	lc LifecycleSnapshot,
) []model.AlertEvent {
	if snap == nil {
		return nil
	}
	e.mu.Lock()
	now := e.nowFn()
	var events []model.AlertEvent

	// CPU
	if ev := e.evalMetricLocked(now, host, "cpu", model.AlertCategoryCPU, snap.CPUPercent, rules.CPUThreshold,
		fmt.Sprintf("CPU 使用率过高：%s (%.1f%%)", host.Alias, snap.CPUPercent),
		fmt.Sprintf("High CPU Usage: %s (%.1f%%)", host.Alias, snap.CPUPercent),
		fmt.Sprintf("主机「%s」CPU 使用率持续达到 %.1f%%（阈值 %.0f%%），负载 %.2f/%.2f/%.2f。", host.Alias, snap.CPUPercent, rules.CPUThreshold, snap.Load.Load1, snap.Load.Load5, snap.Load.Load15),
		fmt.Sprintf("Host '%s' CPU usage sustained at %.1f%% (threshold %.0f%%), load %.2f/%.2f/%.2f.", host.Alias, snap.CPUPercent, rules.CPUThreshold, snap.Load.Load1, snap.Load.Load5, snap.Load.Load15),
		rules, lc); ev != nil {
		events = append(events, *ev)
	}

	// Memory
	if ev := e.evalMetricLocked(now, host, "memory", model.AlertCategoryMemory, snap.Memory.Percent, rules.MemThreshold,
		fmt.Sprintf("内存使用率过高：%s (%.1f%%)", host.Alias, snap.Memory.Percent),
		fmt.Sprintf("High Memory Usage: %s (%.1f%%)", host.Alias, snap.Memory.Percent),
		fmt.Sprintf("主机「%s」内存使用率持续达到 %.1f%%（阈值 %.0f%%）。", host.Alias, snap.Memory.Percent, rules.MemThreshold),
		fmt.Sprintf("Host '%s' memory usage sustained at %.1f%% (threshold %.0f%%).", host.Alias, snap.Memory.Percent, rules.MemThreshold),
		rules, lc); ev != nil {
		events = append(events, *ev)
	}

	// Disk (watched mount or highest watched)
	for _, d := range snap.Disks {
		if len(host.WatchedMounts) > 0 && !containsStr(host.WatchedMounts, d.Mount) && d.Mount != host.SelectedMount {
			continue
		}
		if ev := e.evalMetricLocked(now, host, "disk:"+d.Mount, model.AlertCategoryDisk, d.Percent, rules.DiskThreshold,
			fmt.Sprintf("磁盘空间告警：%s %s (%.1f%%)", host.Alias, d.Mount, d.Percent),
			fmt.Sprintf("High Disk Usage: %s %s (%.1f%%)", host.Alias, d.Mount, d.Percent),
			fmt.Sprintf("主机「%s」挂载点 %s 使用率持续达到 %.1f%%（阈值 %.0f%%）。", host.Alias, d.Mount, d.Percent, rules.DiskThreshold),
			fmt.Sprintf("Host '%s' mount %s usage sustained at %.1f%% (threshold %.0f%%).", host.Alias, d.Mount, d.Percent, rules.DiskThreshold),
			rules, lc); ev != nil {
			events = append(events, *ev)
		}
	}

	e.mu.Unlock()
	e.dispatchAsync(events, rules)
	return events
}

func (e *Engine) evalMetricLocked(
	now time.Time,
	host model.HostConfig,
	metricKey string,
	category model.AlertCategory,
	value float64,
	threshold float64,
	titleZH, titleEN, bodyZH, bodyEN string,
	rules model.AlertRuleConfig,
	lc LifecycleSnapshot,
) *model.AlertEvent {
	key := host.ID + ":" + metricKey
	if threshold <= 0 {
		delete(e.breachStart, key)
		delete(e.activeFiring, key)
		return nil
	}

	if value >= threshold {
		start, exists := e.breachStart[key]
		if !exists {
			e.breachStart[key] = now
			start = now
		}
		sustained := time.Duration(rules.SustainedDurationSec) * time.Second
		if sustained > 0 && now.Sub(start) < sustained {
			// Spike shorter than sustained duration window -> suppress completely (A1 / AC4)
			return nil
		}
		e.activeFiring[key] = true
		sev := model.AlertSeverityWarning
		if value >= 95 {
			sev = model.AlertSeverityCritical
		}
		return e.buildAndRecordLocked(now, key, host.Muted, rules, lc, model.AlertEvent{
			Severity:  sev,
			Category:  category,
			HostID:    host.ID,
			HostAlias: host.Alias,
			TitleZH:   titleZH,
			TitleEN:   titleEN,
			BodyZH:    bodyZH,
			BodyEN:    bodyEN,
		})
	}

	// Below threshold -> reset sustained window and optionally emit recovery
	delete(e.breachStart, key)
	if e.activeFiring[key] {
		delete(e.activeFiring, key)
		if rules.RecoveryEnabled {
			return e.buildAndRecordLocked(now, key+":recovery", host.Muted, rules, lc, model.AlertEvent{
				Severity:  model.AlertSeverityInfo,
				Category:  category,
				HostID:    host.ID,
				HostAlias: host.Alias,
				TitleZH:   fmt.Sprintf("指标已恢复正常：%s (%s %.1f%%)", host.Alias, metricKey, value),
				TitleEN:   fmt.Sprintf("Metric Recovered: %s (%s %.1f%%)", host.Alias, metricKey, value),
				BodyZH:    fmt.Sprintf("主机「%s」的 %s 当前为 %.1f%%，已回落至阈值 %.0f%% 以下。", host.Alias, metricKey, value, threshold),
				BodyEN:    fmt.Sprintf("Host '%s' %s is now %.1f%%, below the %.0f%% threshold.", host.Alias, metricKey, value, threshold),
			})
		}
	}
	return nil
}

// EvaluateTaskTransitions emits alerts for background task completion, failure, overtime, and unreachable (A2).
func (e *Engine) EvaluateTaskTransitions(
	trs []tasks.TaskTransition,
	hostMuted bool,
	rules model.AlertRuleConfig,
	lc LifecycleSnapshot,
) []model.AlertEvent {
	if len(trs) == 0 {
		return nil
	}
	e.mu.Lock()
	now := e.nowFn()
	var events []model.AlertEvent

	for _, tr := range trs {
		itemMuted := hostMuted || tr.Task.Muted
		durStr := formatDur(tr.Runtime.ElapsedSec)

		if tr.JustOvertime && rules.TaskOvertimeEnabled {
			ev := e.buildAndRecordLocked(now, "task:"+tr.Task.ID+":overtime", itemMuted, rules, lc, model.AlertEvent{
				Severity:  model.AlertSeverityWarning,
				Category:  model.AlertCategoryTaskOvertime,
				HostID:    tr.Task.HostID,
				HostAlias: tr.HostAlias,
				TaskID:    tr.Task.ID,
				TaskName:  tr.Task.Name,
				TitleZH:   fmt.Sprintf("任务超时：%s（%s）", tr.Task.Name, tr.HostAlias),
				TitleEN:   fmt.Sprintf("Task Overtime: %s (%s)", tr.Task.Name, tr.HostAlias),
				BodyZH:    fmt.Sprintf("主机「%s」上的任务「%s」已运行 %s，超过预期时长 %s。", tr.HostAlias, tr.Task.Name, durStr, formatDur(int64(tr.Task.ExpectedDurationSec))),
				BodyEN:    fmt.Sprintf("Task '%s' on '%s' has run for %s, exceeding expected %s.", tr.Task.Name, tr.HostAlias, durStr, formatDur(int64(tr.Task.ExpectedDurationSec))),
			})
			if ev != nil {
				events = append(events, *ev)
			}
			continue
		}

		// Ignore initial discovery unless abnormal
		if tr.PrevState == "" && tr.NewState == model.TaskStateRunning {
			continue
		}

		switch tr.NewState {
		case model.TaskStateSucceeded:
			if rules.TaskCompleteEnabled && tr.PrevState == model.TaskStateRunning {
				ev := e.buildAndRecordLocked(now, "task:"+tr.Task.ID+":succeeded", itemMuted, rules, lc, model.AlertEvent{
					Severity:  model.AlertSeverityInfo,
					Category:  model.AlertCategoryTaskSucceeded,
					HostID:    tr.Task.HostID,
					HostAlias: tr.HostAlias,
					TaskID:    tr.Task.ID,
					TaskName:  tr.Task.Name,
					TitleZH:   fmt.Sprintf("任务已完成：%s（%s）", tr.Task.Name, tr.HostAlias),
					TitleEN:   fmt.Sprintf("Task Completed: %s (%s)", tr.Task.Name, tr.HostAlias),
					BodyZH:    fmt.Sprintf("主机「%s」上的任务「%s」已成功结束，耗时 %s。%s", tr.HostAlias, tr.Task.Name, durStr, tr.Runtime.Summary),
					BodyEN:    fmt.Sprintf("Task '%s' on '%s' completed successfully in %s. %s", tr.Task.Name, tr.HostAlias, durStr, tr.Runtime.Summary),
				})
				if ev != nil {
					events = append(events, *ev)
				}
			}

		case model.TaskStateFailed:
			if rules.TaskFailEnabled {
				ev := e.buildAndRecordLocked(now, "task:"+tr.Task.ID+":failed", itemMuted, rules, lc, model.AlertEvent{
					Severity:  model.AlertSeverityCritical,
					Category:  model.AlertCategoryTaskFailed,
					HostID:    tr.Task.HostID,
					HostAlias: tr.HostAlias,
					TaskID:    tr.Task.ID,
					TaskName:  tr.Task.Name,
					TitleZH:   fmt.Sprintf("任务异常失败：%s（%s）", tr.Task.Name, tr.HostAlias),
					TitleEN:   fmt.Sprintf("Task Failed: %s (%s)", tr.Task.Name, tr.HostAlias),
					BodyZH:    fmt.Sprintf("主机「%s」上的任务「%s」执行失败（耗时 %s）：%s", tr.HostAlias, tr.Task.Name, durStr, tr.Runtime.Summary),
					BodyEN:    fmt.Sprintf("Task '%s' on '%s' failed after %s: %s", tr.Task.Name, tr.HostAlias, durStr, tr.Runtime.Summary),
				})
				if ev != nil {
					events = append(events, *ev)
				}
			}

		case model.TaskStateUnreachable:
			if rules.TaskAbnormalEnabled && !lc.Sleeping && !lc.InWakeGrace && !lc.LocalOffline {
				ev := e.buildAndRecordLocked(now, "task:"+tr.Task.ID+":abnormal", itemMuted, rules, lc, model.AlertEvent{
					Severity:  model.AlertSeverityWarning,
					Category:  model.AlertCategoryTaskAbnormal,
					HostID:    tr.Task.HostID,
					HostAlias: tr.HostAlias,
					TaskID:    tr.Task.ID,
					TaskName:  tr.Task.Name,
					TitleZH:   fmt.Sprintf("任务无法探测：%s（%s）", tr.Task.Name, tr.HostAlias),
					TitleEN:   fmt.Sprintf("Task Unreachable: %s (%s)", tr.Task.Name, tr.HostAlias),
					BodyZH:    fmt.Sprintf("主机「%s」失联，任务「%s」当前无法探测状态。", tr.HostAlias, tr.Task.Name),
					BodyEN:    fmt.Sprintf("Host '%s' is unreachable; task '%s' cannot be probed.", tr.HostAlias, tr.Task.Name),
				})
				if ev != nil {
					events = append(events, *ev)
				}
			}
		}
	}

	e.mu.Unlock()
	e.dispatchAsync(events, rules)
	return events
}

func (e *Engine) buildAndRecordLocked(
	now time.Time,
	cooldownKey string,
	itemMuted bool,
	rules model.AlertRuleConfig,
	lc LifecycleSnapshot,
	ev model.AlertEvent,
) *model.AlertEvent {
	ev.ID = newAlertID()
	ev.Timestamp = now

	// Determine suppression reason (A3, A5, EC1, EC2)
	switch {
	case lc.Sleeping || lc.InWakeGrace:
		ev.SuppressedReason = model.SuppressSleepGrace
	case lc.LocalOffline:
		ev.SuppressedReason = model.SuppressLocalOffline
	case rules.DNDEnabled || lc.GlobalMuted:
		ev.SuppressedReason = model.SuppressDND
	case rules.QuietHoursEnabled && IsInQuietHours(now.Local(), rules.QuietStart, rules.QuietEnd):
		ev.SuppressedReason = model.SuppressQuietHours
	case itemMuted:
		ev.SuppressedReason = model.SuppressMuted
	default:
		// Check cooldown window (A3)
		if rules.CooldownSec > 0 && !strings.HasSuffix(cooldownKey, ":recovery") {
			if last, ok := e.lastFired[cooldownKey]; ok {
				if now.Sub(last) < time.Duration(rules.CooldownSec)*time.Second {
					ev.SuppressedReason = model.SuppressCooldown
				}
			}
		}
	}

	if ev.SuppressedReason == model.SuppressNone {
		e.lastFired[cooldownKey] = now
	}
	if e.store != nil {
		e.store.AddAlertEvent(ev)
	}
	return &ev
}

func (e *Engine) dispatchAsync(events []model.AlertEvent, rules model.AlertRuleConfig) {
	for _, ev := range events {
		if ev.SuppressedReason != model.SuppressNone {
			continue
		}
		if e.onAlert != nil {
			e.onAlert(ev)
		}
		// Forward high-priority alerts (warning/critical) to Webhook if enabled (A6)
		if rules.WebhookEnabled && rules.WebhookURL != "" &&
			(ev.Severity == model.AlertSeverityCritical || ev.Severity == model.AlertSeverityWarning) {
			evCopy := ev
			go func() {
				_ = e.SendWebhook(context.Background(), rules.WebhookURL, evCopy)
			}()
		}
	}
}

// SendWebhook posts a JSON alert payload signed with X-Moni-Signature (HMAC-SHA256) when a secret is set (A6).
func (e *Engine) SendWebhook(ctx context.Context, webhookURL string, ev model.AlertEvent) error {
	body, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhookURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Moni-Alert-Webhook/1.0")
	if e.getWebhookSec != nil {
		if sec := e.getWebhookSec(); sec != "" {
			mac := hmac.New(sha256.New, []byte(sec))
			mac.Write(body)
			req.Header.Set("X-Moni-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		}
	}
	resp, err := e.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("webhook returned HTTP %d", resp.StatusCode)
	}
	return nil
}

// IsInQuietHours checks whether t's HH:MM falls inside [startHHMM, endHHMM), handling overnight wrap (e.g. 23:00–08:00).
func IsInQuietHours(t time.Time, startHHMM, endHHMM string) bool {
	sMin, ok1 := parseHHMM(startHHMM)
	eMin, ok2 := parseHHMM(endHHMM)
	if !ok1 || !ok2 || sMin == eMin {
		return false
	}
	cur := t.Hour()*60 + t.Minute()
	if sMin < eMin {
		return cur >= sMin && cur < eMin
	}
	// Overnight wrap (e.g. 23:00 -> 08:00)
	return cur >= sMin || cur < eMin
}

func parseHHMM(s string) (int, bool) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) != 2 {
		return 0, false
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

func containsStr(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

func formatDur(sec int64) string {
	if sec < 60 {
		return fmt.Sprintf("%ds", sec)
	}
	if sec < 3600 {
		return fmt.Sprintf("%dm%ds", sec/60, sec%60)
	}
	return fmt.Sprintf("%dh%dm", sec/3600, (sec%3600)/60)
}

func newAlertID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "al_" + hex.EncodeToString(b)
}
