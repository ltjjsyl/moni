package prober

import (
	"context"
	"os/exec"
	"sync"
	"time"

	"github.com/ltjjsyl/moni/internal/model"
	"github.com/ltjjsyl/moni/internal/sshpool"
	"github.com/ltjjsyl/moni/internal/vault"
)

const DefaultProbeTimeout = 10 * time.Second

// HostTestCapabilities summarizes detected capabilities during H4 onboarding test.
type HostTestCapabilities struct {
	Base        bool              `json:"base"`
	Docker      bool              `json:"docker"`
	DockerState model.DockerState `json:"docker_state,omitempty"`
	GPU         bool              `json:"gpu"`
	GPUState    model.GPUState    `json:"gpu_state,omitempty"`
	GPUName     string            `json:"gpu_name,omitempty"`
}

// HostTestOutput is the result of Prober.TestHost (used by POST /api/hosts/test).
type HostTestOutput struct {
	OK           bool                       `json:"ok"`
	LatencyMs    int64                      `json:"latency_ms,omitempty"`
	OS           string                     `json:"os,omitempty"`
	Fingerprint  string                     `json:"fingerprint,omitempty"`
	Capabilities HostTestCapabilities       `json:"capabilities"`
	Snapshot     *model.HostMetricsSnapshot `json:"snapshot,omitempty"`
	Error        *model.TypedError          `json:"error,omitempty"`
}

// Prober executes read-only hardware/Docker/GPU/process probes over sshpool or locally.
type Prober struct {
	pool    *sshpool.Pool
	timeout time.Duration

	mu   sync.Mutex
	prev map[string]PrevSample
}

func New(pool *sshpool.Pool) *Prober {
	return &Prober{
		pool:    pool,
		timeout: DefaultProbeTimeout,
		prev:    make(map[string]PrevSample),
	}
}

func (p *Prober) SetTimeout(d time.Duration) {
	if d > 0 {
		p.mu.Lock()
		p.timeout = d
		p.mu.Unlock()
	}
}

func (p *Prober) getTimeout() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.timeout
}

func (p *Prober) ResetHost(hostID string) {
	p.mu.Lock()
	delete(p.prev, hostID)
	p.mu.Unlock()
}

// Probe collects one HostMetricsSnapshot for host (local or remote SSH).
func (p *Prober) Probe(ctx context.Context, host model.HostConfig, cred *vault.CredentialEntry) (*model.HostMetricsSnapshot, error) {
	script := BuildProbeScript(host.Modules)
	timeout := p.getTimeout()

	var stdout string
	if host.Kind == model.HostKindLocal {
		res, err := execLocal(ctx, script, timeout, sshpool.DefaultMaxProbeBytes)
		if err != nil {
			return nil, err
		}
		stdout = res.Stdout
	} else {
		res, err := p.pool.Exec(ctx, host, cred, script, timeout, sshpool.DefaultMaxProbeBytes)
		if err != nil {
			return nil, err
		}
		stdout = res.Stdout
	}

	p.mu.Lock()
	prevVal, hasPrev := p.prev[host.ID]
	p.mu.Unlock()

	var prevPtr *PrevSample
	if hasPrev {
		prevPtr = &prevVal
	}
	snap, next := ParseProbeOutput(stdout, host.Modules, prevPtr, time.Now().UTC())

	p.mu.Lock()
	p.prev[host.ID] = next
	p.mu.Unlock()

	return snap, nil
}

// TestHost verifies connectivity and auto-detects base/Docker/GPU capabilities (H4).
func (p *Prober) TestHost(ctx context.Context, host model.HostConfig, cred *vault.CredentialEntry) HostTestOutput {
	start := time.Now()
	modules := model.DefaultHostModules()
	script := BuildProbeScript(modules)
	timeout := p.getTimeout()

	if host.Kind == model.HostKindLocal {
		res, err := execLocal(ctx, script, timeout, sshpool.DefaultMaxProbeBytes)
		if err != nil {
			return HostTestOutput{
				OK:    false,
				Error: toTypedError(err),
			}
		}
		snap, _ := ParseProbeOutput(res.Stdout, modules, nil, time.Now().UTC())
		return buildTestSuccess(time.Since(start), "", snap)
	}

	client, tres, err := p.pool.TestConnection(ctx, host, cred)
	if err != nil {
		return HostTestOutput{
			OK:    false,
			Error: toTypedError(err),
		}
	}
	defer client.Close()

	res, err := sshpool.ExecOnClient(ctx, client, script, timeout, sshpool.DefaultMaxProbeBytes)
	if err != nil {
		return HostTestOutput{
			OK:          false,
			LatencyMs:   tres.Latency.Milliseconds(),
			Fingerprint: tres.Fingerprint,
			Error:       toTypedError(err),
		}
	}
	snap, _ := ParseProbeOutput(res.Stdout, modules, nil, time.Now().UTC())
	return buildTestSuccess(tres.Latency, tres.Fingerprint, snap)
}

func buildTestSuccess(latency time.Duration, fp string, snap *model.HostMetricsSnapshot) HostTestOutput {
	caps := HostTestCapabilities{
		Base:        true,
		Docker:      snap.Docker.State == model.DockerStateOK,
		DockerState: snap.Docker.State,
		GPU:         snap.GPU.State == model.GPUStateOK && len(snap.GPU.Devices) > 0,
		GPUState:    snap.GPU.State,
	}
	if len(snap.GPU.Devices) > 0 {
		caps.GPUName = snap.GPU.Devices[0].Name
	}
	return HostTestOutput{
		OK:           true,
		LatencyMs:    latency.Milliseconds(),
		OS:           snap.OS,
		Fingerprint:  fp,
		Capabilities: caps,
		Snapshot:     snap,
	}
}

// ExecCommand executes an arbitrary command on a local or SSH host (reused by tasks & actions).
func (p *Prober) ExecCommand(ctx context.Context, host model.HostConfig, cred *vault.CredentialEntry, cmd string, timeout time.Duration, maxBytes int) (sshpool.ExecResult, error) {
	if host.Kind == model.HostKindLocal {
		return execLocal(ctx, cmd, timeout, maxBytes)
	}
	return p.pool.Exec(ctx, host, cred, cmd, timeout, maxBytes)
}

func execLocal(ctx context.Context, script string, timeout time.Duration, maxBytes int) (sshpool.ExecResult, error) {
	if timeout <= 0 {
		timeout = DefaultProbeTimeout
	}
	if maxBytes <= 0 {
		maxBytes = sshpool.DefaultMaxProbeBytes
	}
	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	start := time.Now()
	cmd := exec.CommandContext(execCtx, "/bin/sh", "-c", script)
	stdoutBuf := sshpool.NewLimitedTailBuffer(maxBytes)
	stderrBuf := sshpool.NewLimitedTailBuffer(maxBytes)
	cmd.Stdout = stdoutBuf
	cmd.Stderr = stderrBuf

	err := cmd.Run()
	dur := time.Since(start)
	if execCtx.Err() == context.DeadlineExceeded {
		return sshpool.ExecResult{
			Stdout:       stdoutBuf.String(),
			Stderr:       stderrBuf.String(),
			ExitCode:     -1,
			Duration:     dur,
			TimedOut:     true,
			Truncated:    stdoutBuf.Truncated() || stderrBuf.Truncated(),
			DroppedBytes: stdoutBuf.DroppedBytes() + stderrBuf.DroppedBytes(),
		}, model.NewCommandTimeoutError(max(1, int(timeout.Seconds())))
	}
	exitCode := 0
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else {
			return sshpool.ExecResult{
				Stdout:       stdoutBuf.String(),
				Stderr:       stderrBuf.String(),
				ExitCode:     -1,
				Duration:     dur,
				Truncated:    stdoutBuf.Truncated() || stderrBuf.Truncated(),
				DroppedBytes: stdoutBuf.DroppedBytes() + stderrBuf.DroppedBytes(),
			}, err
		}
	}
	return sshpool.ExecResult{
		Stdout:       stdoutBuf.String(),
		Stderr:       stderrBuf.String(),
		ExitCode:     exitCode,
		Duration:     dur,
		Truncated:    stdoutBuf.Truncated() || stderrBuf.Truncated(),
		DroppedBytes: stdoutBuf.DroppedBytes() + stderrBuf.DroppedBytes(),
	}, nil
}

func toTypedError(err error) *model.TypedError {
	if err == nil {
		return nil
	}
	if te, ok := err.(*model.TypedError); ok {
		return te
	}
	return model.NewHostUnreachableError("", err.Error())
}
