package tasks

import (
	"context"
	"testing"
	"time"

	"github.com/ltjjsyl/moni/internal/model"
	"github.com/ltjjsyl/moni/internal/sshpool"
	"github.com/ltjjsyl/moni/internal/store"
	"github.com/ltjjsyl/moni/internal/vault"
)

type fakeRunner struct {
	res sshpool.ExecResult
	err error
}

func (f *fakeRunner) ExecCommand(_ context.Context, _ model.HostConfig, _ *vault.CredentialEntry, _ string, _ time.Duration, _ int) (sshpool.ExecResult, error) {
	return f.res, f.err
}

func TestParseProgress(t *testing.T) {
	cases := []struct {
		in   string
		want float64
	}{
		{"Step 420/1000 (42%) loss=0.284", 42},
		{"progress=75.5 building", 75.5},
		{"Epoch 3/10 training", 30},
		{"Stage 2 of 4 uploading", 50},
	}
	for _, tc := range cases {
		pct, label := ParseProgress(tc.in)
		if pct == nil || *pct != tc.want || label == "" {
			t.Fatalf("ParseProgress(%q) = (%v, %q), want %.1f", tc.in, pct, label, tc.want)
		}
	}
}

func TestManager_ProcessLifecycleAndHistory(t *testing.T) {
	st := store.New(store.Options{})
	mgr := NewManager(&fakeRunner{}, st)
	host := model.NewSSHHostConfig("h1", "gpu-01", "127.0.0.1", "mlops", 22)
	task := model.NewTaskConfig("t1", "LLM Train", "h1", model.TaskSourceProcess)
	task.MatchPattern = "train.py"

	snapRunning := &model.HostMetricsSnapshot{
		Processes: []model.ProcessInfo{
			{PID: 42, CPUPercent: 88.0, MemPercent: 30.0, ElapsedSec: 120, Comm: "python3", Args: "python3 train.py"},
		},
	}
	trs := mgr.EvaluateForHost(context.Background(), host, nil, snapRunning, []model.TaskConfig{task})
	if len(trs) != 1 || trs[0].NewState != model.TaskStateRunning {
		t.Fatalf("expected running transition, got %+v", trs)
	}

	snapDone := &model.HostMetricsSnapshot{Processes: []model.ProcessInfo{}}
	trs = mgr.EvaluateForHost(context.Background(), host, nil, snapDone, []model.TaskConfig{task})
	if len(trs) != 1 || trs[0].NewState != model.TaskStateSucceeded {
		t.Fatalf("expected succeeded transition, got %+v", trs)
	}
	hist := st.GetTaskHistory(10)
	if len(hist) != 1 || hist[0].FinalState != model.TaskStateSucceeded {
		t.Fatalf("expected 1 history entry, got %+v", hist)
	}
}

func TestManager_ProbeAndLogTailTruncation(t *testing.T) {
	runner := &fakeRunner{
		res: sshpool.ExecResult{
			Stdout:   "Step 420/1000 (42%) loss=0.284\n",
			ExitCode: 0,
		},
	}
	mgr := NewManager(runner, store.New(store.Options{}))
	host := model.NewSSHHostConfig("h1", "gpu-01", "127.0.0.1", "mlops", 22)
	task := model.NewTaskConfig("t2", "Probe Job", "h1", model.TaskSourceProbe)
	task.ProbeCommand = "cat /tmp/status"
	task.LogPath = "/var/log/train.log"

	trs := mgr.EvaluateForHost(context.Background(), host, nil, nil, []model.TaskConfig{task})
	if len(trs) != 1 || trs[0].NewState != model.TaskStateRunning {
		t.Fatalf("expected probe running, got %+v", trs)
	}
	if trs[0].Runtime.ProgressPercent == nil || *trs[0].Runtime.ProgressPercent != 42 {
		t.Fatalf("expected 42%% progress, got %+v", trs[0].Runtime.ProgressPercent)
	}

	runner.res = sshpool.ExecResult{
		Stdout:    "line1\nline2\nline3\n",
		ExitCode:  0,
		Truncated: true,
	}
	tail := mgr.FetchLogTail(context.Background(), host, nil, task, 50)
	if !tail.Truncated || tail.NoticeZH == "" || len(tail.Lines) != 3 {
		t.Fatalf("unexpected log tail: %+v", tail)
	}
}
