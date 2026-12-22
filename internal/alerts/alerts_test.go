package alerts

import (
	"testing"
	"time"

	"github.com/ltjjsyl/moni/internal/model"
	"github.com/ltjjsyl/moni/internal/store"
)

func TestAlerts_SustainedSpikeFilterAndCooldown(t *testing.T) {
	st := store.New(store.Options{})
	var fired []model.AlertEvent
	eng := NewEngine(st, func(ev model.AlertEvent) {
		fired = append(fired, ev)
	}, nil)

	cur := time.Date(2026, 12, 21, 14, 0, 0, 0, time.UTC)
	eng.SetClock(func() time.Time { return cur })

	host := model.NewSSHHostConfig("h1", "prod-01", "10.0.0.1", "deploy", 22)
	rules := model.AlertRuleConfig{
		CPUThreshold:         80,
		SustainedDurationSec: 30,
		CooldownSec:          900,
		RecoveryEnabled:      true,
	}
	lc := LifecycleSnapshot{}

	// Short spike (0s -> 15s -> drops to 20%) must NOT fire (AC4)
	eng.EvaluateHostMetrics(host, &model.HostMetricsSnapshot{CPUPercent: 92}, rules, lc)
	cur = cur.Add(15 * time.Second)
	eng.EvaluateHostMetrics(host, &model.HostMetricsSnapshot{CPUPercent: 95}, rules, lc)
	cur = cur.Add(5 * time.Second)
	eng.EvaluateHostMetrics(host, &model.HostMetricsSnapshot{CPUPercent: 20}, rules, lc)
	if len(fired) != 0 {
		t.Fatalf("short spike should NOT fire alert, got %d", len(fired))
	}

	// Sustained spike (>= 30s) MUST fire once, then be suppressed during 900s cooldown
	cur = cur.Add(10 * time.Second)
	eng.EvaluateHostMetrics(host, &model.HostMetricsSnapshot{CPUPercent: 91}, rules, lc)
	cur = cur.Add(35 * time.Second)
	eng.EvaluateHostMetrics(host, &model.HostMetricsSnapshot{CPUPercent: 93}, rules, lc)
	if len(fired) != 1 || fired[0].Category != model.AlertCategoryCPU {
		t.Fatalf("expected 1 sustained CPU alert, got %+v", fired)
	}

	// Still high 60s later -> suppressed by cooldown
	cur = cur.Add(60 * time.Second)
	evs := eng.EvaluateHostMetrics(host, &model.HostMetricsSnapshot{CPUPercent: 94}, rules, lc)
	if len(fired) != 1 || len(evs) != 1 || evs[0].SuppressedReason != model.SuppressCooldown {
		t.Fatalf("expected cooldown suppression, fired=%d evs=%+v", len(fired), evs)
	}
}

func TestIsInQuietHours_OvernightWrap(t *testing.T) {
	t2330 := time.Date(2026, 12, 21, 23, 30, 0, 0, time.UTC)
	t0300 := time.Date(2026, 12, 22, 3, 0, 0, 0, time.UTC)
	t1200 := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	if !IsInQuietHours(t2330, "23:00", "08:00") || !IsInQuietHours(t0300, "23:00", "08:00") {
		t.Fatalf("expected 23:30 and 03:00 to be inside 23:00-08:00")
	}
	if IsInQuietHours(t1200, "23:00", "08:00") {
		t.Fatalf("expected 12:00 to be outside 23:00-08:00")
	}
}
