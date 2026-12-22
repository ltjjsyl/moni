package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/ltjjsyl/moni/internal/model"
)

type CustomCmdOutput struct {
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	ExitCode int    `json:"exit_code"`
	HangMs   int    `json:"hang_ms,omitempty"`
}

type NodeProfile struct {
	OS             string                     `json:"os"`
	CPUPercent     float64                    `json:"cpu_percent"`
	CPUCores       int                        `json:"cpu_cores"`
	Memory         model.MemoryMetrics        `json:"memory"`
	Swap           model.SwapMetrics          `json:"swap"`
	Load           model.LoadMetrics          `json:"load"`
	UptimeSec      uint64                     `json:"uptime_sec"`
	Disks          []model.DiskMetrics        `json:"disks"`
	Network        model.NetworkMetrics       `json:"network"`
	GPU            model.GPUMetrics           `json:"gpu"`
	Docker         model.DockerMetrics        `json:"docker"`
	Processes      []model.ProcessInfo        `json:"processes"`
	Logs           map[string]string          `json:"logs"`
	Files          map[string]string          `json:"files"`
	DeniedPaths    []string                   `json:"denied_paths"`
	CustomCommands map[string]CustomCmdOutput `json:"custom_commands"`
}

type MockNode struct {
	mu                     sync.RWMutex
	Name                   string
	Host                   string
	Port                   int
	Username               string
	Password               string
	AuthorizedKey          string
	ParsedAuthKey          ssh.PublicKey
	HostSigner             ssh.Signer
	HostKeyFingerprint     string
	Profile                NodeProfile
	Offline                bool
	HangMs                 int
	AuthFail               bool
	DockerPermissionDenied bool
	DockerAbsent           bool
	GPUAbsent              bool

	authHandshakes   atomic.Int64
	execSessions     atomic.Int64
	commandsExecuted atomic.Int64

	listener    net.Listener
	activeConns map[net.Conn]struct{}
	stopped     bool
}

type Farm struct {
	mu    sync.RWMutex
	nodes map[string]*MockNode
}

func NewFarm() *Farm {
	return &Farm{nodes: make(map[string]*MockNode)}
}

func generateHostSigner() (ssh.Signer, string, error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, "", err
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		return nil, "", err
	}
	return signer, ssh.FingerprintSHA256(signer.PublicKey()), nil
}

func (n *MockNode) sshConfig() *ssh.ServerConfig {
	n.mu.RLock()
	signer := n.HostSigner
	n.mu.RUnlock()

	cfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			n.authHandshakes.Add(1)
			n.mu.RLock()
			defer n.mu.RUnlock()
			if n.AuthFail {
				return nil, fmt.Errorf("injected auth failure")
			}
			if c.User() != n.Username {
				return nil, fmt.Errorf("unknown user")
			}
			if n.Password != "" && string(pass) == n.Password {
				return &ssh.Permissions{}, nil
			}
			return nil, fmt.Errorf("invalid password")
		},
		PublicKeyCallback: func(c ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			n.authHandshakes.Add(1)
			n.mu.RLock()
			defer n.mu.RUnlock()
			if n.AuthFail {
				return nil, fmt.Errorf("injected auth failure")
			}
			if c.User() != n.Username {
				return nil, fmt.Errorf("unknown user")
			}
			if n.ParsedAuthKey != nil && bytes.Equal(key.Marshal(), n.ParsedAuthKey.Marshal()) {
				return &ssh.Permissions{}, nil
			}
			return nil, fmt.Errorf("unauthorized public key")
		},
	}
	cfg.AddHostKey(signer)
	return cfg
}

func (n *MockNode) startListener() error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.listener != nil {
		return nil
	}
	addr := fmt.Sprintf("127.0.0.1:%d", n.Port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	n.listener = ln
	n.Port = ln.Addr().(*net.TCPAddr).Port
	n.Host = "127.0.0.1"
	go n.acceptLoop(ln)
	return nil
}

func (n *MockNode) closeActiveConnsLocked() {
	for c := range n.activeConns {
		_ = c.Close()
		delete(n.activeConns, c)
	}
}

func (n *MockNode) setOffline(offline bool) error {
	n.mu.Lock()
	prev := n.Offline
	n.Offline = offline
	if offline {
		if n.listener != nil {
			_ = n.listener.Close()
			n.listener = nil
		}
		n.closeActiveConnsLocked()
		n.mu.Unlock()
		return nil
	}
	n.mu.Unlock()
	if prev {
		return n.startListener()
	}
	return nil
}

func (n *MockNode) stop() {
	n.mu.Lock()
	n.stopped = true
	if n.listener != nil {
		_ = n.listener.Close()
		n.listener = nil
	}
	n.closeActiveConnsLocked()
	n.mu.Unlock()
}

func (n *MockNode) acceptLoop(ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		n.mu.Lock()
		if n.Offline || n.stopped {
			n.mu.Unlock()
			_ = conn.Close()
			continue
		}
		n.activeConns[conn] = struct{}{}
		n.mu.Unlock()
		go n.handleConn(conn)
	}
}

func (n *MockNode) handleConn(conn net.Conn) {
	defer func() {
		n.mu.Lock()
		delete(n.activeConns, conn)
		n.mu.Unlock()
		_ = conn.Close()
	}()

	sshConn, chans, reqs, err := ssh.NewServerConn(conn, n.sshConfig())
	if err != nil {
		return
	}
	defer sshConn.Close()
	go ssh.DiscardRequests(reqs)

	for newChan := range chans {
		if newChan.ChannelType() != "session" {
			_ = newChan.Reject(ssh.UnknownChannelType, "unknown channel type")
			continue
		}
		ch, requests, err := newChan.Accept()
		if err != nil {
			continue
		}
		go n.handleSession(ch, requests)
	}
}

func (n *MockNode) handleSession(ch ssh.Channel, requests <-chan *ssh.Request) {
	defer ch.Close()
	for req := range requests {
		switch req.Type {
		case "exec":
			if len(req.Payload) < 4 {
				_ = req.Reply(false, nil)
				return
			}
			cmdLen := binary.BigEndian.Uint32(req.Payload[:4])
			if int(4+cmdLen) > len(req.Payload) {
				_ = req.Reply(false, nil)
				return
			}
			cmd := string(req.Payload[4 : 4+cmdLen])
			_ = req.Reply(true, nil)

			n.execSessions.Add(1)
			n.commandsExecuted.Add(1)

			stdout, stderr, exitCode := n.executeCommand(cmd)
			if stdout != "" {
				_, _ = io.WriteString(ch, stdout)
			}
			if stderr != "" {
				_, _ = io.WriteString(ch.Stderr(), stderr)
			}
			statusPayload := make([]byte, 4)
			binary.BigEndian.PutUint32(statusPayload, uint32(exitCode))
			_, _ = ch.SendRequest("exit-status", false, statusPayload)
			return
		case "signal":
			_ = req.Reply(true, nil)
		default:
			if req.WantReply {
				_ = req.Reply(false, nil)
			}
		}
	}
}

var (
	reTailCmd = regexp.MustCompile(`tail\s+-n\s+(\d+)\s+(?:--\s+)?['"]?([^'"\s]+)['"]?`)
	reCatCmd  = regexp.MustCompile(`^cat\s+(?:--\s+)?['"]?([^'"\s]+)['"]?$`)
)

func (n *MockNode) executeCommand(cmd string) (string, string, int) {
	n.mu.RLock()
	hangMs := n.HangMs
	profile := n.Profile
	dockerPermDenied := n.DockerPermissionDenied
	dockerAbsent := n.DockerAbsent
	gpuAbsent := n.GPUAbsent
	n.mu.RUnlock()

	if hangMs > 0 {
		time.Sleep(time.Duration(hangMs) * time.Millisecond)
	}

	trimmed := strings.TrimSpace(cmd)

	// 1. Moni probe script
	if strings.Contains(cmd, "MONI_PROBE_V1") {
		return renderProbeOutput(profile, cmd, dockerPermDenied, dockerAbsent, gpuAbsent), "", 0
	}

	// 2. Moni rule check script
	if strings.Contains(cmd, "MONI_RULE_CHECK") {
		return evaluateRuleCheck(profile, cmd), "", 0
	}

	// 3. Exact or trimmed custom command match
	if profile.CustomCommands != nil {
		if out, ok := profile.CustomCommands[trimmed]; ok {
			if out.HangMs > 0 {
				time.Sleep(time.Duration(out.HangMs) * time.Millisecond)
			}
			return out.Stdout, out.Stderr, out.ExitCode
		}
	}

	// 4. tail -n N path
	if m := reTailCmd.FindStringSubmatch(trimmed); len(m) == 3 {
		nLines, _ := strconv.Atoi(m[1])
		path := m[2]
		if isDeniedPath(profile.DeniedPaths, path) {
			return "", fmt.Sprintf("tail: cannot open '%s' for reading: Permission denied\n", path), 1
		}
		if content, ok := profile.Logs[path]; ok {
			return tailLines(content, nLines), "", 0
		}
		if content, ok := profile.Files[path]; ok {
			return tailLines(content, nLines), "", 0
		}
		return "", fmt.Sprintf("tail: cannot open '%s' for reading: No such file or directory\n", path), 1
	}

	// 5. docker logs --tail N container
	if strings.HasPrefix(trimmed, "docker logs ") {
		if dockerPermDenied {
			return "", "permission denied while trying to connect to the Docker daemon socket\n", 1
		}
		fields := strings.Fields(trimmed)
		nLines := 100
		container := ""
		for i := 0; i < len(fields); i++ {
			if fields[i] == "--tail" && i+1 < len(fields) {
				nLines, _ = strconv.Atoi(fields[i+1])
				i++
				continue
			}
			if i >= 2 && !strings.HasPrefix(fields[i], "-") && fields[i] != "2>&1" {
				container = strings.Trim(fields[i], "'\"")
			}
		}
		if content, ok := profile.Logs["docker://"+container]; ok {
			return tailLines(content, nLines), "", 0
		}
		return fmt.Sprintf("2026-12-21T16:00:00Z [%s] container running normally\n", container), "", 0
	}

	// 6. cat path
	if m := reCatCmd.FindStringSubmatch(trimmed); len(m) == 2 {
		path := m[1]
		if isDeniedPath(profile.DeniedPaths, path) {
			return "", fmt.Sprintf("cat: %s: Permission denied\n", path), 1
		}
		if content, ok := profile.Files[path]; ok {
			return content + "\n", "", 0
		}
		if content, ok := profile.Logs[path]; ok {
			return content + "\n", "", 0
		}
		return "", fmt.Sprintf("cat: %s: No such file or directory\n", path), 1
	}

	// 7. echo
	if strings.HasPrefix(trimmed, "echo ") {
		return strings.Trim(strings.TrimPrefix(trimmed, "echo "), "'\"") + "\n", "", 0
	}

	// 8. sleep (for timeout testing)
	if strings.HasPrefix(trimmed, "sleep ") {
		secStr := strings.Fields(trimmed)[1]
		if sec, err := strconv.ParseFloat(secStr, 64); err == nil && sec > 0 {
			time.Sleep(time.Duration(sec * float64(time.Second)))
		}
		return "", "", 0
	}

	// 9. default synthetic response
	return fmt.Sprintf("ok: %s\n", trimmed), "", 0
}

func isDeniedPath(denied []string, path string) bool {
	for _, p := range denied {
		if p == path {
			return true
		}
	}
	return false
}

func tailLines(content string, n int) string {
	if n <= 0 {
		n = 100
	}
	lines := strings.Split(strings.TrimRight(strings.ReplaceAll(content, "\r\n", "\n"), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n") + "\n"
}

func evaluateRuleCheck(profile NodeProfile, cmd string) string {
	var out strings.Builder
	// Extract single-quoted paths from the generated MONI_RULE_CHECK script
	for _, line := range strings.Split(cmd, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "if [ -e '") {
			p := extractFirstQuoted(line)
			_, inFiles := profile.Files[p]
			_, inLogs := profile.Logs[p]
			if inFiles || inLogs {
				out.WriteString("LOCK=1\n")
			} else {
				out.WriteString("LOCK=0\n")
			}
		} else if strings.Contains(line, "printf 'STATUS='") {
			qs := extractAllQuoted(line)
			if len(qs) >= 2 {
				p := qs[1]
				content := profile.Files[p]
				if content == "" {
					content = profile.Logs[p]
				}
				if content != "" {
					lines := strings.Split(strings.TrimSpace(content), "\n")
					out.WriteString("STATUS=" + lines[len(lines)-1] + "\n")
				}
			}
		} else if strings.Contains(line, "FAIL_HIT=1") {
			qs := extractAllQuoted(line)
			if len(qs) >= 2 {
				p, marker := qs[0], qs[1]
				if strings.Contains(profile.Logs[p], marker) || strings.Contains(profile.Files[p], marker) {
					out.WriteString("FAIL_HIT=1\n")
				}
			}
		} else if strings.Contains(line, "DONE_HIT=1") {
			qs := extractAllQuoted(line)
			if len(qs) >= 2 {
				p, marker := qs[0], qs[1]
				if strings.Contains(profile.Logs[p], marker) || strings.Contains(profile.Files[p], marker) {
					out.WriteString("DONE_HIT=1\n")
				}
			}
		}
	}
	return out.String()
}

func extractFirstQuoted(s string) string {
	qs := extractAllQuoted(s)
	if len(qs) > 0 {
		return qs[0]
	}
	return ""
}

func extractAllQuoted(s string) []string {
	var out []string
	for {
		i := strings.IndexByte(s, '\'')
		if i < 0 {
			break
		}
		s = s[i+1:]
		j := strings.IndexByte(s, '\'')
		if j < 0 {
			break
		}
		out = append(out, s[:j])
		s = s[j+1:]
	}
	return out
}

func renderProbeOutput(p NodeProfile, cmd string, dockerPermDenied, dockerAbsent, gpuAbsent bool) string {
	var b strings.Builder

	osStr := p.OS
	if osStr == "" {
		osStr = "Linux 6.8.0-generic x86_64"
	}
	cores := p.CPUCores
	if cores <= 0 {
		cores = 4
	}
	b.WriteString("===MONI_OS===\n")
	b.WriteString(osStr + "\n")

	b.WriteString("===MONI_CPU===\n")
	fmt.Fprintf(&b, "CORES %d\n", cores)
	fmt.Fprintf(&b, "CPU_PCT %.2f\n", p.CPUPercent)

	b.WriteString("===MONI_MEM===\n")
	memTotalKB := p.Memory.TotalBytes / 1024
	if memTotalKB == 0 {
		memTotalKB = 16 * 1024 * 1024
	}
	memUsedKB := p.Memory.UsedBytes / 1024
	if memUsedKB == 0 && p.Memory.Percent > 0 {
		memUsedKB = uint64(float64(memTotalKB) * p.Memory.Percent / 100.0)
	}
	memAvailKB := uint64(0)
	if memTotalKB > memUsedKB {
		memAvailKB = memTotalKB - memUsedKB
	}
	swapTotalKB := p.Swap.TotalBytes / 1024
	swapUsedKB := p.Swap.UsedBytes / 1024
	swapFreeKB := uint64(0)
	if swapTotalKB > swapUsedKB {
		swapFreeKB = swapTotalKB - swapUsedKB
	}
	fmt.Fprintf(&b, "MemTotal: %d\n", memTotalKB)
	fmt.Fprintf(&b, "MemAvailable: %d\n", memAvailKB)
	fmt.Fprintf(&b, "SwapTotal: %d\n", swapTotalKB)
	fmt.Fprintf(&b, "SwapFree: %d\n", swapFreeKB)

	b.WriteString("===MONI_LOAD===\n")
	fmt.Fprintf(&b, "%.2f %.2f %.2f\n", p.Load.Load1, p.Load.Load5, p.Load.Load15)

	b.WriteString("===MONI_UPTIME===\n")
	fmt.Fprintf(&b, "%d\n", p.UptimeSec)

	b.WriteString("===MONI_DISKS===\n")
	if strings.Contains(cmd, "disk=false") {
		b.WriteString("DISABLED\n")
	} else {
		for _, d := range p.Disks {
			fs := d.Filesystem
			if fs == "" {
				fs = "/dev/sda1"
			}
			fmt.Fprintf(&b, "%s\t%d\t%d\t%.1f%%\t%s\n", fs, d.TotalBytes/1024, d.UsedBytes/1024, d.Percent, d.Mount)
		}
	}

	b.WriteString("===MONI_NET===\n")
	if strings.Contains(cmd, "net=false") {
		b.WriteString("DISABLED\n")
	} else {
		fmt.Fprintf(&b, "RATES %.0f %.0f\n", p.Network.RxBytesPerSec, p.Network.TxBytesPerSec)
	}

	b.WriteString("===MONI_GPU===\n")
	if strings.Contains(cmd, "gpu=false") {
		b.WriteString("DISABLED\n")
	} else if gpuAbsent || p.GPU.State == model.GPUStateUnsupported || len(p.GPU.Devices) == 0 {
		b.WriteString("UNSUPPORTED\n")
	} else {
		b.WriteString("OK\n")
		for _, g := range p.GPU.Devices {
			fmt.Fprintf(&b, "%d, %s, %.1f, %d, %d, %.1f, %.1f, %.1f\n",
				g.Index, g.Name, g.UtilPercent, g.VRAMUsedMB, g.VRAMTotalMB, g.TempC, g.PowerW, g.PowerLimitW)
		}
	}

	b.WriteString("===MONI_DOCKER===\n")
	if strings.Contains(cmd, "docker=false") {
		b.WriteString("DISABLED\n")
	} else if dockerPermDenied || p.Docker.State == model.DockerStatePermissionDenied {
		b.WriteString("PERMISSION_DENIED\n")
		b.WriteString("Got permission denied while trying to connect to the Docker daemon socket\n")
	} else if dockerAbsent || p.Docker.State == model.DockerStateUnsupported {
		b.WriteString("UNSUPPORTED\n")
	} else if p.Docker.State == model.DockerStateDaemonStopped {
		b.WriteString("DAEMON_STOPPED\n")
		b.WriteString("Cannot connect to the Docker daemon\n")
	} else {
		b.WriteString("OK\n")
		for _, c := range p.Docker.Containers {
			fmt.Fprintf(&b, "%s|%s|%s|%s|%s|%s\n", c.ID, c.Name, c.Image, c.State, c.Status, c.RunningFor)
		}
	}

	b.WriteString("===MONI_PROCS===\n")
	for _, pr := range p.Processes {
		fmt.Fprintf(&b, "%d %.1f %.1f %d %s %s\n", pr.PID, pr.CPUPercent, pr.MemPercent, pr.ElapsedSec, pr.Comm, pr.Args)
	}

	return b.String()
}

type nodeRequest struct {
	Name                   string          `json:"name"`
	Username               string          `json:"username"`
	Password               *string         `json:"password"`
	AuthorizedKey          *string         `json:"authorized_key"`
	Profile                json.RawMessage `json:"profile"`
	Offline                *bool           `json:"offline"`
	HangMs                 *int            `json:"hang_ms"`
	AuthFail               *bool           `json:"auth_fail"`
	RotateHostKey          *bool           `json:"rotate_host_key"`
	DockerPermissionDenied *bool           `json:"docker_permission_denied"`
	DockerAbsent           *bool           `json:"docker_absent"`
	GPUAbsent              *bool           `json:"gpu_absent"`
}

func (f *Farm) handleNodes(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		f.mu.RLock()
		list := make([]map[string]any, 0, len(f.nodes))
		for _, n := range f.nodes {
			n.mu.RLock()
			list = append(list, map[string]any{
				"name":                 n.Name,
				"host":                 n.Host,
				"port":                 n.Port,
				"username":             n.Username,
				"host_key_fingerprint": n.HostKeyFingerprint,
				"offline":              n.Offline,
			})
			n.mu.RUnlock()
		}
		f.mu.RUnlock()
		writeJSON(w, http.StatusOK, map[string]any{"nodes": list})

	case http.MethodPost:
		var req nodeRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if req.Name == "" {
			req.Name = fmt.Sprintf("node-%d", time.Now().UnixNano()%100000)
		}
		if req.Username == "" {
			req.Username = "deploy"
		}
		signer, fp, err := generateHostSigner()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		node := &MockNode{
			Name:               req.Name,
			Host:               "127.0.0.1",
			Username:           req.Username,
			HostSigner:         signer,
			HostKeyFingerprint: fp,
			activeConns:        make(map[net.Conn]struct{}),
		}
		if req.Password != nil {
			node.Password = *req.Password
		}
		if req.AuthorizedKey != nil && *req.AuthorizedKey != "" {
			pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(*req.AuthorizedKey))
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid authorized_key: " + err.Error()})
				return
			}
			node.AuthorizedKey = *req.AuthorizedKey
			node.ParsedAuthKey = pub
		}
		if len(req.Profile) > 0 {
			_ = json.Unmarshal(req.Profile, &node.Profile)
		}
		if req.HangMs != nil {
			node.HangMs = *req.HangMs
		}
		if req.AuthFail != nil {
			node.AuthFail = *req.AuthFail
		}
		if req.DockerPermissionDenied != nil {
			node.DockerPermissionDenied = *req.DockerPermissionDenied
		}
		if req.DockerAbsent != nil {
			node.DockerAbsent = *req.DockerAbsent
		}
		if req.GPUAbsent != nil {
			node.GPUAbsent = *req.GPUAbsent
		}

		if err := node.startListener(); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if req.Offline != nil && *req.Offline {
			_ = node.setOffline(true)
		}

		f.mu.Lock()
		if old, ok := f.nodes[node.Name]; ok {
			old.stop()
		}
		f.nodes[node.Name] = node
		f.mu.Unlock()

		writeJSON(w, http.StatusCreated, map[string]any{
			"name":                 node.Name,
			"host":                 node.Host,
			"port":                 node.Port,
			"username":             node.Username,
			"host_key_fingerprint": node.HostKeyFingerprint,
			"fingerprint":          node.HostKeyFingerprint,
		})
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (f *Farm) handleNodeByName(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/nodes/")
	parts := strings.Split(rest, "/")
	name := parts[0]

	f.mu.RLock()
	node, ok := f.nodes[name]
	f.mu.RUnlock()
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "node not found"})
		return
	}

	if len(parts) == 2 && parts[1] == "stats" && r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, map[string]any{
			"name":              node.Name,
			"auth_handshakes":   node.authHandshakes.Load(),
			"exec_sessions":     node.execSessions.Load(),
			"commands_executed": node.commandsExecuted.Load(),
		})
		return
	}

	switch r.Method {
	case http.MethodPatch:
		var req nodeRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if req.Offline != nil {
			if err := node.setOffline(*req.Offline); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
		}
		node.mu.Lock()
		if req.Username != "" {
			node.Username = req.Username
		}
		if req.Password != nil {
			node.Password = *req.Password
		}
		if req.AuthorizedKey != nil {
			if *req.AuthorizedKey == "" {
				node.AuthorizedKey = ""
				node.ParsedAuthKey = nil
			} else if pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(*req.AuthorizedKey)); err == nil {
				node.AuthorizedKey = *req.AuthorizedKey
				node.ParsedAuthKey = pub
			}
		}
		if req.HangMs != nil {
			node.HangMs = *req.HangMs
		}
		if req.AuthFail != nil {
			node.AuthFail = *req.AuthFail
			if *req.AuthFail {
				node.closeActiveConnsLocked()
			}
		}
		if req.DockerPermissionDenied != nil {
			node.DockerPermissionDenied = *req.DockerPermissionDenied
		}
		if req.DockerAbsent != nil {
			node.DockerAbsent = *req.DockerAbsent
		}
		if req.GPUAbsent != nil {
			node.GPUAbsent = *req.GPUAbsent
		}
		if req.RotateHostKey != nil && *req.RotateHostKey {
			if signer, fp, err := generateHostSigner(); err == nil {
				node.HostSigner = signer
				node.HostKeyFingerprint = fp
				node.closeActiveConnsLocked()
			}
		}
		if len(req.Profile) > 0 {
			// Merge profile patch into existing profile via JSON round-trip map merge
			curBytes, _ := json.Marshal(node.Profile)
			var curMap, patchMap map[string]any
			_ = json.Unmarshal(curBytes, &curMap)
			_ = json.Unmarshal(req.Profile, &patchMap)
			merged := deepMerge(curMap, patchMap)
			mergedBytes, _ := json.Marshal(merged)
			var updated NodeProfile
			if err := json.Unmarshal(mergedBytes, &updated); err == nil {
				node.Profile = updated
			}
		}
		fp := node.HostKeyFingerprint
		port := node.Port
		offline := node.Offline
		node.mu.Unlock()

		writeJSON(w, http.StatusOK, map[string]any{
			"name":                 node.Name,
			"host":                 node.Host,
			"port":                 port,
			"offline":              offline,
			"host_key_fingerprint": fp,
			"fingerprint":          fp,
		})

	case http.MethodDelete:
		f.mu.Lock()
		delete(f.nodes, name)
		f.mu.Unlock()
		node.stop()
		w.WriteHeader(http.StatusNoContent)

	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func deepMerge(base, patch map[string]any) map[string]any {
	if base == nil {
		base = map[string]any{}
	}
	for k, v := range patch {
		if pm, ok := v.(map[string]any); ok {
			if bm, ok2 := base[k].(map[string]any); ok2 {
				base[k] = deepMerge(bm, pm)
				continue
			}
		}
		base[k] = v
	}
	return base
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func main() {
	listenAddr := flag.String("control-listen", "127.0.0.1:0", "HTTP control plane bind address")
	portFile := flag.String("control-port-file", "", "Optional path to write bound control port")
	flag.Parse()

	farm := NewFarm()
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("/nodes", farm.handleNodes)
	mux.HandleFunc("/nodes/", farm.handleNodeByName)

	ln, err := net.Listen("tcp", *listenAddr)
	if err != nil {
		log.Fatalf("mockssh listen %s: %v", *listenAddr, err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if *portFile != "" {
		_ = os.MkdirAll(filepath.Dir(*portFile), 0o755)
		if err := os.WriteFile(*portFile, []byte(fmt.Sprintf("%d\n", port)), 0o644); err != nil {
			log.Fatalf("mockssh write port file: %v", err)
		}
	}

	srv := &http.Server{Handler: mux}
	go func() {
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
		<-sigCh
		farm.mu.Lock()
		for _, n := range farm.nodes {
			n.stop()
		}
		farm.mu.Unlock()
		_ = srv.Close()
	}()

	log.Printf("mockssh control listening on 127.0.0.1:%d", port)
	if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
		log.Fatalf("mockssh serve: %v", err)
	}
}
