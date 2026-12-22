package scheduler

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/ltjjsyl/moni/internal/alerts"
	"github.com/ltjjsyl/moni/internal/config"
	"github.com/ltjjsyl/moni/internal/model"
	"github.com/ltjjsyl/moni/internal/prober"
	"github.com/ltjjsyl/moni/internal/sshpool"
	"github.com/ltjjsyl/moni/internal/store"
	"github.com/ltjjsyl/moni/internal/tasks"
	"github.com/ltjjsyl/moni/internal/vault"
)

// EventCallback receives live state updates for SSE broadcasting.
type EventCallback func(eventType string, payload any)

// MenuBarSummaryView combines PROJECT.md and web/src/types/api.ts fields cleanly.
type MenuBarSummaryView struct {
	BadgeStatus      model.GlobalBadgeStatus `json:"badge_status"`
	Badge            model.GlobalBadgeStatus `json:"badge"`
	OnlineCount      int                     `json:"online_count"`
	OnlineHosts      int                     `json:"online_hosts"`
	OfflineCount     int                     `json:"offline_count"`
	OfflineHosts     int                     `json:"offline_hosts"`
	WarningCount     int                     `json:"warning_count"`
	WarningHosts     int                     `json:"warning_hosts"`
	TotalHosts       int                     `json:"total_hosts"`
	RunningTasks     int                     `json:"running_tasks"`
	FailedTasks      int                     `json:"failed_tasks"`
	MaxCPUPercent    float64                 `json:"max_cpu_percent"`
	MaxLoad1         float64                 `json:"max_load1"`
	PinnedHostAlias  string                  `json:"pinned_host_alias,omitempty"`
	PinnedHostCPU    float64                 `json:"pinned_host_cpu,omitempty"`
	PinnedHostLoad1  float64                 `json:"pinned_host_load1,omitempty"`
	DNDActive        bool                    `json:"dnd_active"`
	Paused           bool                    `json:"paused"`
	Muted            bool                    `json:"muted"`
	DisplayText      string                  `json:"display_text"`
	DisplayHostID    string                  `json:"display_host_id"`
	DisplayHostAlias string                  `json:"display_host_alias"`
	PausedUntil      *time.Time              `json:"paused_until"`
	LastRefreshAt    *time.Time              `json:"last_refresh_at"`
}

// SystemLifecycleView combines PROJECT.md and web/src/types/api.ts system fields cleanly.
type SystemLifecycleView struct {
	Sleeping              bool       `json:"sleeping"`
	InWakeGrace           bool       `json:"in_wake_grace"`
	WakeGraceUntil        *time.Time `json:"wake_grace_until"`
	WakeGraceRemainingSec int        `json:"wake_grace_remaining_sec"`
	LocalOffline          bool       `json:"local_offline"`
	OnBattery             bool       `json:"on_battery"`
	PopoverOpen           bool       `json:"popover_open"`
	GlobalPaused          bool       `json:"global_paused"`
	GlobalPausedUntil     *time.Time `json:"global_paused_until"`
	PausedUntil           *time.Time `json:"paused_until"`
	GlobalMuted           bool       `json:"global_muted"`
	EffectiveIntervalSec  int        `json:"effective_interval_sec"`
	EffectiveRefreshSec   int        `json:"effective_refresh_sec"`
	LastRefreshAt         *time.Time `json:"last_refresh_at"`
	BannerZH              string     `json:"banner_zh"`
	BannerEN              string     `json:"banner_en"`
}

// Scheduler orchestrates per-host isolated polling goroutines (EC6), stale-cache retention (P8),
// sleep/wake grace (EC1), local offline pause (EC2), battery & popover adaptive cadence (S2),
// and menu bar summary calculation (M1–M3).
type Scheduler struct {
	cfgMgr   *config.Manager
	vault    *vault.Vault
	store    *store.Store
	pool     *sshpool.Pool
	prober   *prober.Prober
	tasksMgr *tasks.Manager
	alertEng *alerts.Engine
	onEvent  EventCallback

	mu            sync.RWMutex
	runtimes      map[string]*model.HostRuntimeState
	inFlight      map[string]bool
	lastPollAt    map[string]time.Time
	lastRefreshAt *time.Time

	sleeping          bool
	wakeGraceUntil    *time.Time
	localOffline      bool
	onBattery         bool
	popoverOpen       bool
	globalPausedUntil *time.Time
	globalMuted       bool
	rotateIndex       int

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func New(
	cfgMgr *config.Manager,
	v *vault.Vault,
	st *store.Store,
	pool *sshpool.Pool,
	pb *prober.Prober,
	tm *tasks.Manager,
	ae *alerts.Engine,
	onEvent EventCallback,
) *Scheduler {
	return &Scheduler{
		cfgMgr:      cfgMgr,
		vault:       v,
		store:       st,
		pool:        pool,
		prober:      pb,
		tasksMgr:    tm,
		alertEng:    ae,
		onEvent:     onEvent,
		runtimes:    make(map[string]*model.HostRuntimeState),
		inFlight:    make(map[string]bool),
		lastPollAt:  make(map[string]time.Time),
		popoverOpen: true,
	}
}

func (s *Scheduler) Start(parent context.Context) {
	s.ctx, s.cancel = context.WithCancel(parent)
	s.wg.Add(1)
	go s.loop()
}

func (s *Scheduler) Stop() {
	if s.cancel != nil {
		s.cancel()
	}
	s.wg.Wait()
}

func (s *Scheduler) loop() {
	defer s.wg.Done()
	tick := time.NewTicker(1 * time.Second)
	defer tick.Stop()

	// Kick off initial poll for enabled hosts right away
	s.pollDueHosts(true)

	persistCounter := 0
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-tick.C:
			s.checkExpiringTimers()
			s.pollDueHosts(false)
			persistCounter++
			if persistCounter >= 60 {
				persistCounter = 0
				if s.store != nil {
					_ = s.store.Save()
				}
			}
		}
	}
}

func (s *Scheduler) checkExpiringTimers() {
	now := time.Now().UTC()
	changed := false
	s.mu.Lock()
	if s.wakeGraceUntil != nil && !now.Before(*s.wakeGraceUntil) {
		s.wakeGraceUntil = nil
		changed = true
	}
	if s.globalPausedUntil != nil && !now.Before(*s.globalPausedUntil) {
		s.globalPausedUntil = nil
		changed = true
	}
	s.mu.Unlock()

	if changed {
		s.emit("system_state", s.SystemState())
		s.emit("summary_updated", s.MenuBarSummary())
		s.pollDueHosts(true)
	}
}

func (s *Scheduler) effectiveIntervalForHost(host model.HostConfig, prefs model.Preferences) int {
	base := prefs.RefreshPreset.IntervalSec()
	if host.RefreshIntervalSec > 0 {
		base = host.RefreshIntervalSec
	}
	if base <= 0 {
		return 0 // manual only
	}
	s.mu.RLock()
	onBattery := s.onBattery
	popoverOpen := s.popoverOpen
	s.mu.RUnlock()

	eff := float64(base)
	// Popover open/close adaptive refresh (S2)
	if prefs.PopoverAdaptiveRefresh {
		if popoverOpen {
			// Faster while user is actively looking, clamped >= 5s
			eff = math.Max(5, eff*0.5)
		} else {
			// Relaxed while collapsed in background to stay <1% CPU
			eff = math.Min(120, eff*2.0)
		}
	}
	// Battery downclock (S2, Pro)
	if onBattery && prefs.BatteryDownclock {
		eff = math.Min(180, eff*2.0)
	}
	res := int(math.Round(eff))
	if res < 1 {
		res = 1
	}
	return res
}

func (s *Scheduler) EffectiveGlobalIntervalSec() int {
	cfg := s.cfgMgr.Get()
	dummy := model.HostConfig{}
	return s.effectiveIntervalForHost(dummy, cfg.Preferences)
}

func (s *Scheduler) pollDueHosts(force bool) {
	cfg := s.cfgMgr.Get()
	now := time.Now().UTC()

	s.mu.RLock()
	blocked := s.sleeping || s.localOffline || (s.globalPausedUntil != nil && now.Before(*s.globalPausedUntil))
	inGrace := s.wakeGraceUntil != nil && now.Before(*s.wakeGraceUntil)
	s.mu.RUnlock()

	if blocked || inGrace {
		return
	}

	for _, host := range cfg.Hosts {
		if !host.Enabled || host.Paused {
			continue
		}
		interval := s.effectiveIntervalForHost(host, cfg.Preferences)
		if !force && interval <= 0 {
			continue
		}
		s.mu.RLock()
		last := s.lastPollAt[host.ID]
		busy := s.inFlight[host.ID]
		s.mu.RUnlock()
		if busy {
			continue
		}
		if force || last.IsZero() || now.Sub(last) >= time.Duration(interval)*time.Second {
			h := host
			s.spawnPoll(h)
		}
	}
}

// TriggerRefresh kicks off immediate async refresh for a single host or all enabled hosts.
func (s *Scheduler) TriggerRefresh(hostID string) {
	cfg := s.cfgMgr.Get()
	for _, host := range cfg.Hosts {
		if !host.Enabled {
			continue
		}
		if hostID != "" && host.ID != hostID {
			continue
		}
		if host.Paused && hostID == "" {
			continue
		}
		s.spawnPoll(host)
	}
}

// spawnPoll launches an isolated goroutine for host with an inFlight guard (EC6).
func (s *Scheduler) spawnPoll(host model.HostConfig) {
	s.mu.Lock()
	if s.inFlight[host.ID] {
		s.mu.Unlock()
		return
	}
	s.inFlight[host.ID] = true
	s.lastPollAt[host.ID] = time.Now().UTC()

	rt := s.ensureRuntimeLocked(host.ID)
	rt.Fetching = true
	if rt.LastSnapshot == nil && rt.Status == "" {
		rt.Status = model.HostStatusFetching
	}
	rtCopy := cloneRuntime(rt)
	s.mu.Unlock()

	s.emit("host_updated", rtCopy)

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer func() {
			s.mu.Lock()
			delete(s.inFlight, host.ID)
			s.mu.Unlock()
		}()
		s.executePoll(host)
	}()
}

func (s *Scheduler) executePoll(host model.HostConfig) {
	ctx := s.ctx
	if ctx == nil {
		ctx = context.Background()
	}

	var cred *vault.CredentialEntry
	if s.vault != nil && host.CredentialID != "" {
		if c, err := s.vault.Get(host.CredentialID); err == nil {
			cred = &c
		}
	}

	snap, err := s.prober.Probe(ctx, host, cred)
	now := time.Now().UTC()
	cfg := s.cfgMgr.Get()
	hostTasks := filterHostTasks(cfg.Tasks, host.ID)
	lc := s.alertLifecycleSnapshot()

	if err != nil {
		te := classifyError(err, host)
		failStatus := statusFromError(te)

		s.mu.Lock()
		rt := s.ensureRuntimeLocked(host.ID)
		rt.Fetching = false
		rt.LastAttemptAt = &now
		rt.Status = failStatus
		rt.Error = te
		// P8 INVARIANT: NEVER clear or zero rt.LastSnapshot on failure!
		rtCopy := cloneRuntime(rt)
		s.mu.Unlock()

		if s.store != nil {
			s.store.AddDiagLog("warn", "scheduler", host.ID,
				fmt.Sprintf("probe failed for %s: %s (%s)", host.Alias, te.Code, te.MessageEN), nil)
		}

		// Mark tasks on this host as unreachable
		trs := s.tasksMgr.MarkHostUnreachable(host, hostTasks)
		for _, tr := range trs {
			s.emit("task_updated", tr.Runtime)
		}
		if s.alertEng != nil {
			s.alertEng.EvaluateHostOffline(host, true, te, cfg.Alerts, lc)
			s.alertEng.EvaluateTaskTransitions(trs, host.Muted, cfg.Alerts, lc)
		}

		s.emit("host_updated", rtCopy)
		s.emit("summary_updated", s.MenuBarSummary())
		return
	}

	// Success
	s.mu.Lock()
	rt := s.ensureRuntimeLocked(host.ID)
	rt.Fetching = false
	rt.Status = model.HostStatusOnline
	rt.LastGoodAt = &now
	rt.LastAttemptAt = &now
	rt.Error = nil
	rt.LastSnapshot = snap
	s.lastRefreshAt = &now
	rtCopy := cloneRuntime(rt)
	s.mu.Unlock()

	if s.store != nil {
		s.store.AddTrendPoint(host.ID, model.TrendPoint{
			Timestamp:        now,
			CPUPercent:       snap.CPUPercent,
			MemPercent:       snap.Memory.Percent,
			NetRxBytesPerSec: snap.Network.RxBytesPerSec,
			NetTxBytesPerSec: snap.Network.TxBytesPerSec,
		})
	}

	// Evaluate background tasks for this host
	trs := s.tasksMgr.EvaluateForHost(ctx, host, cred, snap, hostTasks)
	for _, tr := range trs {
		s.emit("task_updated", tr.Runtime)
	}

	// Evaluate alerts
	if s.alertEng != nil {
		s.alertEng.EvaluateHostOffline(host, false, nil, cfg.Alerts, lc)
		s.alertEng.EvaluateHostMetrics(host, snap, cfg.Alerts, lc)
		s.alertEng.EvaluateTaskTransitions(trs, host.Muted, cfg.Alerts, lc)
	}

	s.emit("host_updated", rtCopy)
	s.emit("summary_updated", s.MenuBarSummary())
}

// HostRemoved cleans up runtime state & pooled SSH connection for a deleted host.
func (s *Scheduler) HostRemoved(hostID string) {
	s.mu.Lock()
	delete(s.runtimes, hostID)
	delete(s.lastPollAt, hostID)
	s.mu.Unlock()
	if s.pool != nil {
		s.pool.Invalidate(hostID)
	}
	if s.prober != nil {
		s.prober.ResetHost(hostID)
	}
	if s.store != nil {
		s.store.DeleteHostTrends(hostID)
	}
	s.emit("summary_updated", s.MenuBarSummary())
}

// SetHostPaused updates runtime status when a host is paused/resumed (Q1).
func (s *Scheduler) SetHostPaused(hostID string, paused bool) {
	s.mu.Lock()
	rt := s.ensureRuntimeLocked(hostID)
	if paused {
		rt.Status = model.HostStatusPaused
		rt.Fetching = false
	} else if rt.LastSnapshot != nil {
		rt.Status = model.HostStatusCached
	} else {
		rt.Status = model.HostStatusFetching
	}
	rtCopy := cloneRuntime(rt)
	s.mu.Unlock()

	s.emit("host_updated", rtCopy)
	s.emit("summary_updated", s.MenuBarSummary())
	if !paused {
		s.TriggerRefresh(hostID)
	}
}

// AllRuntimes returns a snapshot copy of all host runtime states, marking cached hosts accurately.
func (s *Scheduler) AllRuntimes() map[string]model.HostRuntimeState {
	cfg := s.cfgMgr.Get()
	now := time.Now().UTC()

	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make(map[string]model.HostRuntimeState, len(cfg.Hosts))
	for _, h := range cfg.Hosts {
		rt, ok := s.runtimes[h.ID]
		var cp model.HostRuntimeState
		if ok && rt != nil {
			cp = cloneRuntime(rt)
		} else {
			cp = model.HostRuntimeState{
				HostID: h.ID,
				Status: model.HostStatusFetching,
			}
		}
		if h.Paused {
			cp.Status = model.HostStatusPaused
		} else if s.localOffline {
			cp.Status = model.HostStatusLocalOffline
		} else if s.sleeping || (s.wakeGraceUntil != nil && now.Before(*s.wakeGraceUntil)) {
			cp.Status = model.HostStatusSleepGrace
		}
		out[h.ID] = cp
	}
	return out
}

// HandleLifecycle processes sleep/wake/network/battery/pause/resume events (EC1, EC2, M4, S2).
func (s *Scheduler) HandleLifecycle(event string, durationSec int) SystemLifecycleView {
	now := time.Now().UTC()
	cfg := s.cfgMgr.Get()
	graceSec := cfg.Preferences.WakeGraceSec
	if graceSec < 15 || graceSec > 30 {
		graceSec = 20
	}

	shouldRefresh := false

	s.mu.Lock()
	switch event {
	case "sleep":
		s.sleeping = true
		s.wakeGraceUntil = nil
	case "wake":
		s.sleeping = false
		until := now.Add(time.Duration(graceSec) * time.Second)
		s.wakeGraceUntil = &until
	case "network_offline":
		s.localOffline = true
	case "network_online":
		s.localOffline = false
		shouldRefresh = true
	case "power_battery":
		s.onBattery = true
	case "power_ac":
		s.onBattery = false
	case "pause_1h":
		dur := 3600
		if durationSec > 0 {
			dur = durationSec
		}
		until := now.Add(time.Duration(dur) * time.Second)
		s.globalPausedUntil = &until
	case "resume":
		s.globalPausedUntil = nil
		s.sleeping = false
		s.wakeGraceUntil = nil
		s.localOffline = false
		shouldRefresh = true
	case "mute_toggle":
		s.globalMuted = !s.globalMuted
	case "mute":
		s.globalMuted = true
	case "unmute":
		s.globalMuted = false
	}
	s.mu.Unlock()

	if s.store != nil {
		s.store.AddDiagLog("info", "lifecycle", "", "lifecycle event: "+event, nil)
	}

	sys := s.SystemState()
	s.emit("system_state", sys)
	s.emit("summary_updated", s.MenuBarSummary())

	if shouldRefresh {
		s.TriggerRefresh("")
	}
	return sys
}

func (s *Scheduler) SetPopoverOpen(open bool) SystemLifecycleView {
	s.mu.Lock()
	wasOpen := s.popoverOpen
	s.popoverOpen = open
	s.mu.Unlock()

	sys := s.SystemState()
	s.emit("system_state", sys)
	if open && !wasOpen {
		// Instant cached response first, async background refresh on open (NFR3)
		s.TriggerRefresh("")
	}
	return sys
}

func (s *Scheduler) SystemState() SystemLifecycleView {
	now := time.Now().UTC()
	effSec := s.EffectiveGlobalIntervalSec()
	cfg := s.cfgMgr.Get()

	s.mu.RLock()
	sleeping := s.sleeping
	wakeUntil := s.wakeGraceUntil
	localOffline := s.localOffline
	onBattery := s.onBattery
	popoverOpen := s.popoverOpen
	pausedUntil := s.globalPausedUntil
	globalMuted := s.globalMuted || cfg.Alerts.DNDEnabled
	lastRef := s.lastRefreshAt
	s.mu.RUnlock()

	inGrace := wakeUntil != nil && now.Before(*wakeUntil)
	graceRem := 0
	if inGrace {
		graceRem = int(math.Ceil(wakeUntil.Sub(now).Seconds()))
	} else {
		wakeUntil = nil
	}

	globalPaused := pausedUntil != nil && now.Before(*pausedUntil)
	if !globalPaused {
		pausedUntil = nil
	}

	bannerZH, bannerEN := "", ""
	switch {
	case localOffline:
		bannerZH = "本机离线/网络切换中，已暂停远端探测与离线告警"
		bannerEN = "Local network offline / switching — remote probing & offline alerts paused"
	case sleeping:
		bannerZH = "系统休眠中，已暂停监控与告警"
		bannerEN = "System sleeping — monitoring and alerts paused"
	case inGrace:
		bannerZH = fmt.Sprintf("唤醒网络恢复宽限期（剩余 %d 秒），暂不触发离线告警", graceRem)
		bannerEN = fmt.Sprintf("Wake recovery grace period (%ds remaining); offline alerts suppressed", graceRem)
	case globalPaused:
		bannerZH = "全局监控已暂停"
		bannerEN = "Global monitoring is paused"
	}

	return SystemLifecycleView{
		Sleeping:              sleeping,
		InWakeGrace:           inGrace,
		WakeGraceUntil:        wakeUntil,
		WakeGraceRemainingSec: graceRem,
		LocalOffline:          localOffline,
		OnBattery:             onBattery,
		PopoverOpen:           popoverOpen,
		GlobalPaused:          globalPaused,
		GlobalPausedUntil:     pausedUntil,
		PausedUntil:           pausedUntil,
		GlobalMuted:           globalMuted,
		EffectiveIntervalSec:  effSec,
		EffectiveRefreshSec:   effSec,
		LastRefreshAt:         lastRef,
		BannerZH:              bannerZH,
		BannerEN:              bannerEN,
	}
}

// MenuBarSummary computes the live macOS menu bar badge, counts, and formatted metric text (M1–M3).
func (s *Scheduler) MenuBarSummary() MenuBarSummaryView {
	cfg := s.cfgMgr.Get()
	rts := s.AllRuntimes()
	taskRts := s.tasksMgr.AllRuntimes()
	sys := s.SystemState()

	var online, offline, warning, total int
	var maxCPU, maxLoad1 float64
	var maxCPUHost, pinnedHost model.HostConfig
	var hasPinned bool
	var pinnedCPU, pinnedLoad1 float64

	for _, h := range cfg.Hosts {
		if !h.Enabled {
			continue
		}
		total++
		rt := rts[h.ID]
		switch rt.Status {
		case model.HostStatusOnline, model.HostStatusCached:
			online++
			if rt.LastSnapshot != nil {
				if rt.LastSnapshot.CPUPercent >= maxCPU {
					maxCPU = rt.LastSnapshot.CPUPercent
					maxCPUHost = h
				}
				if rt.LastSnapshot.Load.Load1 > maxLoad1 {
					maxLoad1 = rt.LastSnapshot.Load.Load1
				}
				if h.Pinned && !hasPinned {
					hasPinned = true
					pinnedHost = h
					pinnedCPU = rt.LastSnapshot.CPUPercent
					pinnedLoad1 = rt.LastSnapshot.Load.Load1
				}
				// Warning if approaching/exceeding threshold or abnormal docker container
				if (cfg.Alerts.CPUThreshold > 0 && rt.LastSnapshot.CPUPercent >= cfg.Alerts.CPUThreshold) ||
					(cfg.Alerts.MemThreshold > 0 && rt.LastSnapshot.Memory.Percent >= cfg.Alerts.MemThreshold) ||
					rt.LastSnapshot.Docker.Abnormal > 0 {
					warning++
				}
			}
		case model.HostStatusAuthFailed, model.HostStatusTimeout, model.HostStatusUnreachable:
			offline++
		}
	}

	var runningTasks, failedTasks int
	for _, t := range cfg.Tasks {
		if !t.Enabled {
			continue
		}
		if rt, ok := taskRts[t.ID]; ok {
			switch rt.State {
			case model.TaskStateRunning:
				runningTasks++
			case model.TaskStateFailed, model.TaskStateTimedOut:
				if !rt.Dismissed {
					failedTasks++
				}
			}
		}
	}

	dndActive := cfg.Alerts.DNDEnabled || sys.GlobalMuted
	paused := sys.GlobalPaused || sys.Sleeping

	// Badge precedence (M2):
	// paused_muted -> error_offline -> warning -> tasks_running -> all_normal
	badge := model.BadgeAllNormal
	switch {
	case paused || dndActive:
		badge = model.BadgePausedMuted
	case offline > 0 || failedTasks > 0:
		badge = model.BadgeErrorOffline
	case warning > 0:
		badge = model.BadgeWarning
	case runningTasks > 0:
		badge = model.BadgeTasksRunning
	default:
		badge = model.BadgeAllNormal
	}

	// Build display_text according to M1 + M3 preferences
	prefs := cfg.Preferences
	displayText := ""
	displayHost := maxCPUHost
	if hasPinned {
		displayHost = pinnedHost
	}
	switch prefs.MenuBarMode {
	case model.MenuBarModeIconOnly:
		displayText = ""
	case model.MenuBarModeIconRunningTasks:
		if prefs.MenuBarCompact {
			displayText = fmt.Sprintf("%d", runningTasks)
		} else {
			displayText = fmt.Sprintf("%d tasks", runningTasks)
		}
	default: // icon_metric
		unit := ""
		if prefs.MenuBarShowUnit {
			unit = "%"
		}
		switch prefs.MenuBarMetric {
		case model.MenuBarMetricMaxLoad:
			displayText = fmt.Sprintf("%.2f", maxLoad1)
		case model.MenuBarMetricPinnedHost:
			if hasPinned {
				if prefs.MenuBarCompact {
					displayText = fmt.Sprintf("%.0f%s", pinnedCPU, unit)
				} else {
					displayText = fmt.Sprintf("%s %.0f%s", pinnedHost.Alias, pinnedCPU, unit)
				}
			} else {
				displayText = fmt.Sprintf("%.0f%s", maxCPU, unit)
			}
		default: // max_cpu
			if prefs.MenuBarCompact {
				displayText = fmt.Sprintf("%.0f%s", maxCPU, unit)
			} else {
				displayText = fmt.Sprintf("CPU %.0f%s", maxCPU, unit)
			}
		}
	}

	return MenuBarSummaryView{
		BadgeStatus:      badge,
		Badge:            badge,
		OnlineCount:      online,
		OnlineHosts:      online,
		OfflineCount:     offline,
		OfflineHosts:     offline,
		WarningCount:     warning,
		WarningHosts:     warning,
		TotalHosts:       total,
		RunningTasks:     runningTasks,
		FailedTasks:      failedTasks,
		MaxCPUPercent:    math.Round(maxCPU*10) / 10,
		MaxLoad1:         math.Round(maxLoad1*100) / 100,
		PinnedHostAlias:  pinnedHost.Alias,
		PinnedHostCPU:    pinnedCPU,
		PinnedHostLoad1:  pinnedLoad1,
		DNDActive:        dndActive,
		Paused:           paused,
		Muted:            dndActive,
		DisplayText:      displayText,
		DisplayHostID:    displayHost.ID,
		DisplayHostAlias: displayHost.Alias,
		PausedUntil:      sys.GlobalPausedUntil,
		LastRefreshAt:    sys.LastRefreshAt,
	}
}

func (s *Scheduler) alertLifecycleSnapshot() alerts.LifecycleSnapshot {
	now := time.Now().UTC()
	s.mu.RLock()
	defer s.mu.RUnlock()
	return alerts.LifecycleSnapshot{
		Sleeping:     s.sleeping,
		InWakeGrace:  s.wakeGraceUntil != nil && now.Before(*s.wakeGraceUntil),
		LocalOffline: s.localOffline,
		GlobalMuted:  s.globalMuted,
	}
}

func (s *Scheduler) ensureRuntimeLocked(hostID string) *model.HostRuntimeState {
	rt, ok := s.runtimes[hostID]
	if !ok {
		rt = &model.HostRuntimeState{
			HostID: hostID,
			Status: model.HostStatusFetching,
		}
		s.runtimes[hostID] = rt
	}
	return rt
}

func (s *Scheduler) emit(eventType string, payload any) {
	if s.onEvent != nil {
		s.onEvent(eventType, payload)
	}
}

func cloneRuntime(rt *model.HostRuntimeState) model.HostRuntimeState {
	if rt == nil {
		return model.HostRuntimeState{}
	}
	cp := *rt
	return cp
}

func filterHostTasks(all []model.TaskConfig, hostID string) []model.TaskConfig {
	var out []model.TaskConfig
	for _, t := range all {
		if t.HostID == hostID && t.Enabled {
			out = append(out, t)
		}
	}
	return out
}

func classifyError(err error, host model.HostConfig) *model.TypedError {
	var te *model.TypedError
	if errors.As(err, &te) {
		return te
	}
	return model.NewHostUnreachableError(host.Hostname, err.Error())
}

func statusFromError(te *model.TypedError) model.HostStatus {
	if te == nil {
		return model.HostStatusUnreachable
	}
	switch te.Code {
	case model.ErrAuthFailed, model.ErrHostKeyMismatch, model.ErrHostKeyUnknown,
		model.ErrKeyPermissions, model.ErrKeyInvalid, model.ErrAgentUnavailable:
		return model.HostStatusAuthFailed
	case model.ErrConnectionTimeout, model.ErrCommandTimeout:
		return model.HostStatusTimeout
	default:
		return model.HostStatusUnreachable
	}
}
