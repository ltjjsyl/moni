package prober

import (
	"fmt"
	"strings"

	"github.com/ltjjsyl/moni/internal/model"
)

// BuildProbeScript generates a single-round-trip, read-only POSIX shell command that
// gathers OS, CPU, memory/swap, load, uptime, disks, network, GPU, Docker, and top processes
// with zero remote agent installation and minimal CPU/IO footprint.
func BuildProbeScript(modules model.HostModulesConfig) string {
	var b strings.Builder
	b.WriteString("# MONI_PROBE_V1\n")
	b.WriteString("LC_ALL=C; export LC_ALL\n")
	b.WriteString("OS_NAME=$(uname -s 2>/dev/null || echo Linux)\n")

	// OS
	b.WriteString("printf '===MONI_OS===\\n'\n")
	b.WriteString("uname -srm 2>/dev/null || echo 'Unknown'\n")

	// CPU
	b.WriteString("printf '===MONI_CPU===\\n'\n")
	b.WriteString("if [ \"$OS_NAME\" = \"Linux\" ] && [ -r /proc/stat ]; then\n")
	b.WriteString("  CORES=$(nproc 2>/dev/null || grep -c '^processor' /proc/cpuinfo 2>/dev/null || echo 1)\n")
	b.WriteString("  echo \"CORES $CORES\"\n")
	b.WriteString("  head -n 1 /proc/stat\n")
	b.WriteString("elif [ \"$OS_NAME\" = \"Darwin\" ]; then\n")
	b.WriteString("  CORES=$(sysctl -n hw.ncpu 2>/dev/null || echo 1)\n")
	b.WriteString("  echo \"CORES $CORES\"\n")
	b.WriteString("  PCT=$(ps -A -o %cpu | awk -v c=\"$CORES\" 'NR>1{s+=$1} END{if(c<1)c=1; p=s/c; if(p>100)p=100; printf \"%.2f\", p}')\n")
	b.WriteString("  echo \"CPU_PCT $PCT\"\n")
	b.WriteString("else\n")
	b.WriteString("  echo 'CORES 1'\n")
	b.WriteString("  echo 'CPU_PCT 0'\n")
	b.WriteString("fi\n")

	// Memory & Swap
	b.WriteString("printf '===MONI_MEM===\\n'\n")
	b.WriteString("if [ \"$OS_NAME\" = \"Linux\" ] && [ -r /proc/meminfo ]; then\n")
	b.WriteString("  awk '/^(MemTotal|MemAvailable|MemFree|Buffers|Cached|SwapTotal|SwapFree):/{print $1,$2}' /proc/meminfo\n")
	b.WriteString("elif [ \"$OS_NAME\" = \"Darwin\" ]; then\n")
	b.WriteString("  TOT=$(sysctl -n hw.memsize 2>/dev/null || echo 0)\n")
	b.WriteString("  echo \"DARWIN_MEM_TOTAL $TOT\"\n")
	b.WriteString("  vm_stat 2>/dev/null | head -n 15\n")
	b.WriteString("fi\n")

	// Load & Uptime
	b.WriteString("printf '===MONI_LOAD===\\n'\n")
	b.WriteString("if [ -r /proc/loadavg ]; then\n")
	b.WriteString("  awk '{print $1,$2,$3}' /proc/loadavg\n")
	b.WriteString("elif [ \"$OS_NAME\" = \"Darwin\" ]; then\n")
	b.WriteString("  sysctl -n vm.loadavg 2>/dev/null | tr -d '{}'\n")
	b.WriteString("else\n")
	b.WriteString("  echo '0 0 0'\n")
	b.WriteString("fi\n")

	b.WriteString("printf '===MONI_UPTIME===\\n'\n")
	b.WriteString("if [ -r /proc/uptime ]; then\n")
	b.WriteString("  awk '{print int($1)}' /proc/uptime\n")
	b.WriteString("elif [ \"$OS_NAME\" = \"Darwin\" ]; then\n")
	b.WriteString("  BOOT=$(sysctl -n kern.boottime 2>/dev/null | sed -E 's/.*sec = ([0-9]+).*/\\1/')\n")
	b.WriteString("  NOW=$(date +%s)\n")
	b.WriteString("  if [ -n \"$BOOT\" ]; then echo $((NOW - BOOT)); else echo 0; fi\n")
	b.WriteString("else\n")
	b.WriteString("  echo 0\n")
	b.WriteString("fi\n")

	// Disks
	b.WriteString("printf '===MONI_DISKS===\\n'\n")
	if modules.Disk {
		b.WriteString("df -kP 2>/dev/null | awk 'NR>1 && $1 ~ /^\\// {print $1\"\\t\"$2\"\\t\"$3\"\\t\"$5\"\\t\"$6}'\n")
	} else {
		b.WriteString("echo DISABLED\n")
	}

	// Network
	b.WriteString("printf '===MONI_NET===\\n'\n")
	if modules.Network {
		b.WriteString("if [ \"$OS_NAME\" = \"Linux\" ] && [ -r /proc/net/dev ]; then\n")
		b.WriteString("  awk -F'[: ]+' 'NR>2 && $2!=\"lo\" && $2!=\"\"{rx+=$3; tx+=$11} END{printf \"COUNTERS %.0f %.0f\\n\", rx, tx}' /proc/net/dev\n")
		b.WriteString("else\n")
		b.WriteString("  echo 'RATES 0 0'\n")
		b.WriteString("fi\n")
	} else {
		b.WriteString("echo DISABLED\n")
	}

	// GPU (NVIDIA nvidia-smi)
	b.WriteString("printf '===MONI_GPU===\\n'\n")
	if modules.GPU {
		b.WriteString("if command -v nvidia-smi >/dev/null 2>&1; then\n")
		b.WriteString("  OUT=$(nvidia-smi --query-gpu=index,name,utilization.gpu,memory.used,memory.total,temperature.gpu,power.draw,power.limit --format=csv,noheader,nounits 2>&1)\n")
		b.WriteString("  RC=$?\n")
		b.WriteString("  if [ $RC -eq 0 ] && [ -n \"$OUT\" ]; then\n")
		b.WriteString("    echo OK\n")
		b.WriteString("    printf '%s\\n' \"$OUT\"\n")
		b.WriteString("  else\n")
		b.WriteString("    echo UNSUPPORTED\n")
		b.WriteString("  fi\n")
		b.WriteString("else\n")
		b.WriteString("  echo UNSUPPORTED\n")
		b.WriteString("fi\n")
	} else {
		b.WriteString("echo DISABLED\n")
	}

	// Docker
	b.WriteString("printf '===MONI_DOCKER===\\n'\n")
	if modules.Docker {
		b.WriteString("if command -v docker >/dev/null 2>&1; then\n")
		b.WriteString("  DOUT=$(docker ps -a --format '{{.ID}}|{{.Names}}|{{.Image}}|{{.State}}|{{.Status}}|{{.RunningFor}}' 2>&1)\n")
		b.WriteString("  DRC=$?\n")
		b.WriteString("  if [ $DRC -eq 0 ]; then\n")
		b.WriteString("    echo OK\n")
		b.WriteString("    if [ -n \"$DOUT\" ]; then printf '%s\\n' \"$DOUT\"; fi\n")
		b.WriteString("  elif printf '%s' \"$DOUT\" | grep -qiE 'permission denied|connect: permission'; then\n")
		b.WriteString("    echo PERMISSION_DENIED\n")
		b.WriteString("    printf '%s\\n' \"$DOUT\" | head -n 2\n")
		b.WriteString("  elif printf '%s' \"$DOUT\" | grep -qiE 'cannot connect|is the docker daemon running|no such file'; then\n")
		b.WriteString("    echo DAEMON_STOPPED\n")
		b.WriteString("    printf '%s\\n' \"$DOUT\" | head -n 2\n")
		b.WriteString("  else\n")
		b.WriteString("    echo ERROR\n")
		b.WriteString("    printf '%s\\n' \"$DOUT\" | head -n 2\n")
		b.WriteString("  fi\n")
		b.WriteString("else\n")
		b.WriteString("  echo UNSUPPORTED\n")
		b.WriteString("fi\n")
	} else {
		b.WriteString("echo DISABLED\n")
	}

	// Processes (top 40 by CPU for T1 process tasks & T6 one-click watch)
	b.WriteString("printf '===MONI_PROCS===\\n'\n")
	b.WriteString("if [ \"$OS_NAME\" = \"Linux\" ]; then\n")
	b.WriteString("  ps -eo pid=,pcpu=,pmem=,etimes=,comm=,args= --sort=-pcpu 2>/dev/null | head -n 40\n")
	b.WriteString("else\n")
	b.WriteString("  ps -axo pid=,pcpu=,pmem=,comm=,args= 2>/dev/null | head -n 40 | awk '{pid=$1;cpu=$2;mem=$3;comm=$4;$1=$2=$3=$4=\"\"; sub(/^ +/,\"\"); print pid,cpu,mem,0,comm,$0}'\n")
	b.WriteString("fi\n")
	b.WriteString(fmt.Sprintf("# MODULES disk=%t net=%t gpu=%t docker=%t\n", modules.Disk, modules.Network, modules.GPU, modules.Docker))
	return b.String()
}
