package prober

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/ltjjsyl/moni/internal/model"
	"github.com/ltjjsyl/moni/internal/sshpool"
)

func TestProber_LocalHostLiveProbe(t *testing.T) {
	pool := sshpool.NewPool(filepath.Join(t.TempDir(), "known_hosts"))
	p := New(pool)
	host := model.NewLocalHostConfig("local_1", "This Machine")

	snap, err := p.Probe(context.Background(), host, nil)
	if err != nil {
		t.Fatalf("local Probe failed: %v", err)
	}
	if snap.OS == "" || snap.CPUCores < 1 {
		t.Fatalf("expected valid OS and CPUCores, got OS=%q cores=%d", snap.OS, snap.CPUCores)
	}
	if snap.Memory.TotalBytes == 0 {
		t.Fatalf("expected non-zero local memory total")
	}
	if len(snap.Disks) == 0 {
		t.Fatalf("expected at least one local disk mount")
	}
	if len(snap.Processes) == 0 {
		t.Fatalf("expected live process list")
	}
}

func TestParseProbeOutput_FullGPUAndDockerPermDenied(t *testing.T) {
	raw := `===MONI_OS===
Linux 6.8.0 x86_64
===MONI_CPU===
CORES 16
CPU_PCT 54.3
===MONI_MEM===
MemTotal: 16777216
MemAvailable: 8388608
SwapTotal: 4194304
SwapFree: 3145728
===MONI_LOAD===
1.25 0.90 0.72
===MONI_UPTIME===
86400
===MONI_DISKS===
/dev/nvme0n1p2	104857600	52428800	50%	/
===MONI_NET===
RATES 250000 120000
===MONI_GPU===
OK
0, NVIDIA GeForce RTX 4090, 78, 18432, 24576, 71, 320.5, 450
===MONI_DOCKER===
PERMISSION_DENIED
Got permission denied while trying to connect to the Docker daemon socket
===MONI_PROCS===
8841 41.2 28.5 3600 python3 python3 train.py --epochs 100
`
	snap, _ := ParseProbeOutput(raw, model.DefaultHostModules(), nil, time.Now().UTC())
	if snap.CPUPercent != 54.3 || snap.CPUCores != 16 {
		t.Fatalf("unexpected CPU: %.1f cores=%d", snap.CPUPercent, snap.CPUCores)
	}
	if snap.Memory.Percent != 50.0 || snap.Swap.Percent != 25.0 {
		t.Fatalf("unexpected mem/swap: mem=%.1f swap=%.1f", snap.Memory.Percent, snap.Swap.Percent)
	}
	if snap.GPU.State != model.GPUStateOK || len(snap.GPU.Devices) != 1 || snap.GPU.Devices[0].VRAMUsedMB != 18432 {
		t.Fatalf("unexpected GPU: %+v", snap.GPU)
	}
	if snap.Docker.State != model.DockerStatePermissionDenied || snap.Docker.ErrorZH == "" {
		t.Fatalf("expected isolated Docker permission_denied: %+v", snap.Docker)
	}
	if len(snap.Processes) != 1 || snap.Processes[0].PID != 8841 {
		t.Fatalf("unexpected processes: %+v", snap.Processes)
	}
}
