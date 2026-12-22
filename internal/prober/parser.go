package prober

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/ltjjsyl/moni/internal/model"
)

// PrevSample stores previous monotonic raw counters for computing CPU% and Network B/s deltas.
type PrevSample struct {
	At        time.Time
	HasCPU    bool
	CPUTotal  uint64
	CPUIdle   uint64
	HasNet    bool
	NetRx     float64
	NetTx     float64
}

// ParseProbeOutput parses the delimited output of BuildProbeScript into a HostMetricsSnapshot.
func ParseProbeOutput(raw string, modules model.HostModulesConfig, prev *PrevSample, now time.Time) (*model.HostMetricsSnapshot, PrevSample) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	sections := splitSections(raw)
	snap := &model.HostMetricsSnapshot{
		CollectedAt: now,
		OS:          "Unknown",
		CPUCores:    1,
		Disks:       []model.DiskMetrics{},
		Processes:   []model.ProcessInfo{},
		GPU: model.GPUMetrics{
			State:   model.GPUStateUnsupported,
			Devices: []model.GPUDevice{},
		},
		Docker: model.DockerMetrics{
			State:      model.DockerStateUnsupported,
			Containers: []model.DockerContainer{},
		},
	}
	next := PrevSample{At: now}

	if osLines := nonEmptyLines(sections["MONI_OS"]); len(osLines) > 0 {
		snap.OS = strings.TrimSpace(osLines[0])
	}

	parseCPU(sections["MONI_CPU"], prev, snap, &next)
	parseMem(sections["MONI_MEM"], snap)
	parseLoad(sections["MONI_LOAD"], snap)
	parseUptime(sections["MONI_UPTIME"], snap)
	parseDisks(sections["MONI_DISKS"], modules.Disk, snap)
	parseNet(sections["MONI_NET"], modules.Network, prev, now, snap, &next)
	parseGPU(sections["MONI_GPU"], modules.GPU, snap)
	parseDocker(sections["MONI_DOCKER"], modules.Docker, snap)
	parseProcesses(sections["MONI_PROCS"], snap)

	return snap, next
}

func splitSections(raw string) map[string][]string {
	out := make(map[string][]string)
	current := ""
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "===") && strings.HasSuffix(trimmed, "===") && len(trimmed) > 6 {
			current = strings.TrimSuffix(strings.TrimPrefix(trimmed, "==="), "===")
			if _, ok := out[current]; !ok {
				out[current] = []string{}
			}
			continue
		}
		if current != "" {
			out[current] = append(out[current], line)
		}
	}
	return out
}

func nonEmptyLines(lines []string) []string {
	var res []string
	for _, l := range lines {
		if strings.TrimSpace(l) != "" {
			res = append(res, l)
		}
	}
	return res
}

func parseCPU(lines []string, prev *PrevSample, snap *model.HostMetricsSnapshot, next *PrevSample) {
	var directPct *float64
	for _, l := range nonEmptyLines(lines) {
		fields := strings.Fields(l)
		if len(fields) < 2 {
			continue
		}
		switch fields[0] {
		case "CORES":
			if c, err := strconv.Atoi(fields[1]); err == nil && c > 0 {
				snap.CPUCores = c
			}
		case "CPU_PCT":
			if v, err := strconv.ParseFloat(fields[1], 64); err == nil {
				clamped := clampPct(v)
				directPct = &clamped
			}
		case "cpu":
			// /proc/stat: user nice system idle iowait irq softirq steal
			var total, idle uint64
			for i := 1; i < len(fields); i++ {
				v, err := strconv.ParseUint(fields[i], 10, 64)
				if err != nil {
					continue
				}
				total += v
				if i == 4 || i == 5 { // idle + iowait
					idle += v
				}
			}
			if total > 0 {
				next.HasCPU = true
				next.CPUTotal = total
				next.CPUIdle = idle
				if prev != nil && prev.HasCPU && total > prev.CPUTotal {
					dt := total - prev.CPUTotal
					di := uint64(0)
					if idle >= prev.CPUIdle {
						di = idle - prev.CPUIdle
					}
					if dt > 0 {
						snap.CPUPercent = round1(clampPct(float64(dt-di) / float64(dt) * 100.0))
					}
				} else {
					snap.CPUPercent = round1(clampPct(float64(total-idle) / float64(total) * 100.0))
				}
			}
		}
	}
	if directPct != nil {
		snap.CPUPercent = round1(*directPct)
	}
}

func parseMem(lines []string, snap *model.HostMetricsSnapshot) {
	vals := make(map[string]uint64)
	var darwinTotal uint64
	var pageSize uint64 = 4096
	var darwinActive, darwinWired, darwinCompressed uint64
	isDarwin := false

	for _, l := range nonEmptyLines(lines) {
		fields := strings.Fields(l)
		if len(fields) < 2 {
			continue
		}
		if fields[0] == "DARWIN_MEM_TOTAL" {
			isDarwin = true
			darwinTotal, _ = strconv.ParseUint(fields[1], 10, 64)
			continue
		}
		if strings.Contains(l, "page size of") {
			for i, f := range fields {
				if f == "of" && i+1 < len(fields) {
					if ps, err := strconv.ParseUint(fields[i+1], 10, 64); err == nil && ps > 0 {
						pageSize = ps
					}
				}
			}
			continue
		}
		if isDarwin {
			rawVal := strings.TrimSuffix(fields[len(fields)-1], ".")
			n, err := strconv.ParseUint(rawVal, 10, 64)
			if err != nil {
				continue
			}
			switch {
			case strings.HasPrefix(l, "Pages active:"):
				darwinActive = n
			case strings.HasPrefix(l, "Pages wired down:"):
				darwinWired = n
			case strings.HasPrefix(l, "Pages occupied by compressor:"):
				darwinCompressed = n
			}
			continue
		}
		key := strings.TrimSuffix(fields[0], ":")
		if v, err := strconv.ParseUint(fields[1], 10, 64); err == nil {
			vals[key] = v * 1024 // /proc/meminfo is in kB
		}
	}

	if isDarwin && darwinTotal > 0 {
		used := (darwinActive + darwinWired + darwinCompressed) * pageSize
		if used > darwinTotal {
			used = darwinTotal
		}
		snap.Memory = model.MemoryMetrics{
			UsedBytes:  used,
			TotalBytes: darwinTotal,
			Percent:    round1(clampPct(float64(used) / float64(darwinTotal) * 100.0)),
		}
		return
	}

	memTotal := vals["MemTotal"]
	if memTotal > 0 {
		avail := vals["MemAvailable"]
		if avail == 0 {
			avail = vals["MemFree"] + vals["Buffers"] + vals["Cached"]
		}
		used := uint64(0)
		if memTotal > avail {
			used = memTotal - avail
		}
		snap.Memory = model.MemoryMetrics{
			UsedBytes:  used,
			TotalBytes: memTotal,
			Percent:    round1(clampPct(float64(used) / float64(memTotal) * 100.0)),
		}
	}
	swapTotal := vals["SwapTotal"]
	if swapTotal > 0 {
		swapFree := vals["SwapFree"]
		swapUsed := uint64(0)
		if swapTotal > swapFree {
			swapUsed = swapTotal - swapFree
		}
		snap.Swap = model.SwapMetrics{
			UsedBytes:  swapUsed,
			TotalBytes: swapTotal,
			Percent:    round1(clampPct(float64(swapUsed) / float64(swapTotal) * 100.0)),
		}
	}
}

func parseLoad(lines []string, snap *model.HostMetricsSnapshot) {
	for _, l := range nonEmptyLines(lines) {
		fields := strings.Fields(l)
		if len(fields) >= 3 {
			l1, _ := strconv.ParseFloat(fields[0], 64)
			l5, _ := strconv.ParseFloat(fields[1], 64)
			l15, _ := strconv.ParseFloat(fields[2], 64)
			snap.Load = model.LoadMetrics{
				Load1:  round2(l1),
				Load5:  round2(l5),
				Load15: round2(l15),
			}
			return
		}
	}
}

func parseUptime(lines []string, snap *model.HostMetricsSnapshot) {
	for _, l := range nonEmptyLines(lines) {
		fields := strings.Fields(l)
		if len(fields) >= 1 {
			if f, err := strconv.ParseFloat(fields[0], 64); err == nil && f >= 0 {
				snap.UptimeSec = uint64(f)
				return
			}
		}
	}
}

func parseDisks(lines []string, enabled bool, snap *model.HostMetricsSnapshot) {
	if !enabled {
		snap.Disks = []model.DiskMetrics{}
		return
	}
	seenMount := make(map[string]bool)
	for _, l := range nonEmptyLines(lines) {
		if strings.TrimSpace(l) == "DISABLED" {
			return
		}
		parts := strings.Split(l, "\t")
		if len(parts) < 5 {
			parts = strings.Fields(l)
		}
		if len(parts) < 5 {
			continue
		}
		fs := parts[0]
		totalKB, err1 := strconv.ParseUint(parts[1], 10, 64)
		usedKB, err2 := strconv.ParseUint(parts[2], 10, 64)
		pctStr := strings.TrimSuffix(parts[3], "%")
		mount := parts[4]
		if err1 != nil || err2 != nil || totalKB == 0 || seenMount[mount] {
			continue
		}
		seenMount[mount] = true
		pct, err := strconv.ParseFloat(pctStr, 64)
		if err != nil {
			pct = float64(usedKB) / float64(totalKB) * 100.0
		}
		snap.Disks = append(snap.Disks, model.DiskMetrics{
			Mount:      mount,
			Filesystem: fs,
			UsedBytes:  usedKB * 1024,
			TotalBytes: totalKB * 1024,
			Percent:    round1(clampPct(pct)),
		})
	}
}

func parseNet(lines []string, enabled bool, prev *PrevSample, now time.Time, snap *model.HostMetricsSnapshot, next *PrevSample) {
	if !enabled {
		return
	}
	for _, l := range nonEmptyLines(lines) {
		fields := strings.Fields(l)
		if len(fields) == 0 || fields[0] == "DISABLED" {
			return
		}
		if fields[0] == "RATES" && len(fields) >= 3 {
			rx, _ := strconv.ParseFloat(fields[1], 64)
			tx, _ := strconv.ParseFloat(fields[2], 64)
			snap.Network = model.NetworkMetrics{
				RxBytesPerSec: math.Max(0, rx),
				TxBytesPerSec: math.Max(0, tx),
			}
			return
		}
		if fields[0] == "COUNTERS" && len(fields) >= 3 {
			rx, err1 := strconv.ParseFloat(fields[1], 64)
			tx, err2 := strconv.ParseFloat(fields[2], 64)
			if err1 == nil && err2 == nil {
				next.HasNet = true
				next.NetRx = rx
				next.NetTx = tx
				if prev != nil && prev.HasNet {
					dt := now.Sub(prev.At).Seconds()
					if dt > 0.05 {
						drx := math.Max(0, rx-prev.NetRx)
						dtx := math.Max(0, tx-prev.NetTx)
						snap.Network = model.NetworkMetrics{
							RxBytesPerSec: math.Round(drx / dt),
							TxBytesPerSec: math.Round(dtx / dt),
						}
					}
				}
			}
			return
		}
	}
}

func parseGPU(lines []string, enabled bool, snap *model.HostMetricsSnapshot) {
	if !enabled {
		snap.GPU = model.GPUMetrics{State: model.GPUStateDisabled, Devices: []model.GPUDevice{}}
		return
	}
	nonEmpty := nonEmptyLines(lines)
	if len(nonEmpty) == 0 {
		snap.GPU = model.GPUMetrics{State: model.GPUStateUnsupported, Devices: []model.GPUDevice{}}
		return
	}
	status := strings.TrimSpace(nonEmpty[0])
	switch status {
	case "DISABLED":
		snap.GPU = model.GPUMetrics{State: model.GPUStateDisabled, Devices: []model.GPUDevice{}}
		return
	case "UNSUPPORTED":
		snap.GPU = model.GPUMetrics{State: model.GPUStateUnsupported, Devices: []model.GPUDevice{}}
		return
	case "ERROR":
		detail := ""
		if len(nonEmpty) > 1 {
			detail = strings.TrimSpace(nonEmpty[1])
		}
		snap.GPU = model.GPUMetrics{
			State:   model.GPUStateError,
			ErrorZH: "GPU 指标采集异常：" + detail,
			ErrorEN: "GPU metrics collection error: " + detail,
			Devices: []model.GPUDevice{},
		}
		return
	case "OK":
		devices := make([]model.GPUDevice, 0, len(nonEmpty)-1)
		for _, row := range nonEmpty[1:] {
			cols := strings.Split(row, ",")
			if len(cols) < 6 {
				continue
			}
			idx, _ := strconv.Atoi(strings.TrimSpace(cols[0]))
			name := strings.TrimSpace(cols[1])
			util := parseFloatOrZero(cols[2])
			vramUsed := uint64(math.Max(0, parseFloatOrZero(cols[3])))
			vramTotal := uint64(math.Max(0, parseFloatOrZero(cols[4])))
			tempC := parseFloatOrZero(cols[5])
			powerW := 0.0
			powerLimitW := 0.0
			if len(cols) >= 7 {
				powerW = parseFloatOrZero(cols[6])
			}
			if len(cols) >= 8 {
				powerLimitW = parseFloatOrZero(cols[7])
			}
			devices = append(devices, model.GPUDevice{
				Index:       idx,
				Name:        name,
				UtilPercent: round1(clampPct(util)),
				VRAMUsedMB:  vramUsed,
				VRAMTotalMB: vramTotal,
				TempC:       round1(tempC),
				PowerW:      round1(powerW),
				PowerLimitW: round1(powerLimitW),
			})
		}
		if len(devices) == 0 {
			snap.GPU = model.GPUMetrics{State: model.GPUStateUnsupported, Devices: []model.GPUDevice{}}
			return
		}
		snap.GPU = model.GPUMetrics{State: model.GPUStateOK, Devices: devices}
	}
}

func parseDocker(lines []string, enabled bool, snap *model.HostMetricsSnapshot) {
	if !enabled {
		snap.Docker = model.DockerMetrics{State: model.DockerStateDisabled, Containers: []model.DockerContainer{}}
		return
	}
	nonEmpty := nonEmptyLines(lines)
	if len(nonEmpty) == 0 {
		snap.Docker = model.DockerMetrics{State: model.DockerStateUnsupported, Containers: []model.DockerContainer{}}
		return
	}
	status := strings.TrimSpace(nonEmpty[0])
	switch status {
	case "DISABLED":
		snap.Docker = model.DockerMetrics{State: model.DockerStateDisabled, Containers: []model.DockerContainer{}}
		return
	case "UNSUPPORTED":
		snap.Docker = model.DockerMetrics{State: model.DockerStateUnsupported, Containers: []model.DockerContainer{}}
		return
	case "PERMISSION_DENIED":
		snap.Docker = model.DockerMetrics{
			State:      model.DockerStatePermissionDenied,
			ErrorZH:    "当前用户无权访问 Docker 守护进程（请将账号加入 docker 用户组）",
			ErrorEN:    "Permission denied accessing Docker daemon (add user to the docker group)",
			Containers: []model.DockerContainer{},
		}
		return
	case "DAEMON_STOPPED":
		snap.Docker = model.DockerMetrics{
			State:      model.DockerStateDaemonStopped,
			ErrorZH:    "Docker 守护进程未运行或无法连接",
			ErrorEN:    "Docker daemon is not running or unreachable",
			Containers: []model.DockerContainer{},
		}
		return
	case "ERROR":
		detail := ""
		if len(nonEmpty) > 1 {
			detail = strings.TrimSpace(nonEmpty[1])
		}
		snap.Docker = model.DockerMetrics{
			State:      model.DockerStateError,
			ErrorZH:    "Docker 状态采集失败：" + detail,
			ErrorEN:    "Docker inspection failed: " + detail,
			Containers: []model.DockerContainer{},
		}
		return
	case "OK":
		dm := model.DockerMetrics{
			State:      model.DockerStateOK,
			Containers: make([]model.DockerContainer, 0, len(nonEmpty)-1),
		}
		for _, row := range nonEmpty[1:] {
			cols := strings.Split(row, "|")
			if len(cols) < 5 {
				continue
			}
			id := strings.TrimSpace(cols[0])
			name := strings.TrimSpace(cols[1])
			image := strings.TrimSpace(cols[2])
			state := strings.ToLower(strings.TrimSpace(cols[3]))
			stText := strings.TrimSpace(cols[4])
			runningFor := ""
			if len(cols) >= 6 {
				runningFor = strings.TrimSpace(cols[5])
			}
			abnormal := isAbnormalContainer(state, stText)
			c := model.DockerContainer{
				ID:         id,
				Name:       name,
				Image:      image,
				State:      state,
				Status:     stText,
				RunningFor: runningFor,
				Abnormal:   abnormal,
			}
			dm.Containers = append(dm.Containers, c)
			if state == "running" {
				dm.Running++
				if abnormal {
					dm.Abnormal++
				}
			} else {
				dm.Stopped++
				if abnormal {
					dm.Abnormal++
				}
			}
		}
		snap.Docker = dm
	}
}

func isAbnormalContainer(state, statusText string) bool {
	ls := strings.ToLower(statusText)
	if strings.Contains(ls, "unhealthy") || state == "restarting" || state == "dead" {
		return true
	}
	if state == "exited" {
		// Exited (0) is clean exit; any non-zero exit code is abnormal.
		if strings.Contains(ls, "exited (") && !strings.Contains(ls, "exited (0)") {
			return true
		}
	}
	return false
}

func parseProcesses(lines []string, snap *model.HostMetricsSnapshot) {
	for _, l := range nonEmptyLines(lines) {
		fields := strings.Fields(l)
		if len(fields) < 5 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil {
			continue
		}
		cpu := parseFloatOrZero(fields[1])
		mem := parseFloatOrZero(fields[2])
		etimes, _ := strconv.ParseUint(fields[3], 10, 64)
		comm := fields[4]
		args := comm
		if len(fields) > 5 {
			args = strings.Join(fields[5:], " ")
		}
		snap.Processes = append(snap.Processes, model.ProcessInfo{
			PID:        pid,
			CPUPercent: round1(cpu),
			MemPercent: round1(mem),
			ElapsedSec: etimes,
			Comm:       comm,
			Args:       args,
		})
	}
}

func parseFloatOrZero(s string) float64 {
	s = strings.TrimSpace(s)
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

func clampPct(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
