package model

import "time"

type HostKind string

const (
	HostKindLocal HostKind = "local"
	HostKindSSH   HostKind = "ssh"
)

func (k HostKind) Valid() bool {
	return k == HostKindLocal || k == HostKindSSH
}

type AuthMethod string

const (
	AuthMethodAuto      AuthMethod = "auto"
	AuthMethodAgent     AuthMethod = "agent"
	AuthMethodKeyFile   AuthMethod = "key_file"
	AuthMethodKeyInline AuthMethod = "key_inline"
	AuthMethodPassword  AuthMethod = "password"
)

func (m AuthMethod) Valid() bool {
	switch m {
	case AuthMethodAuto, AuthMethodAgent, AuthMethodKeyFile, AuthMethodKeyInline, AuthMethodPassword:
		return true
	}
	return false
}

type HostKeyPolicy string

const (
	HostKeyPolicyTOFU   HostKeyPolicy = "tofu"
	HostKeyPolicyStrict HostKeyPolicy = "strict"
)

func (p HostKeyPolicy) Valid() bool {
	return p == HostKeyPolicyTOFU || p == HostKeyPolicyStrict
}

type HostModulesConfig struct {
	Disk    bool `json:"disk"`
	Network bool `json:"network"`
	GPU     bool `json:"gpu"`
	Docker  bool `json:"docker"`
}

func DefaultHostModules() HostModulesConfig {
	return HostModulesConfig{Disk: true, Network: true, GPU: true, Docker: true}
}

// HostConfig matches PROJECT.md §2 HostConfig 1:1.
// Contains ONLY opaque credential_id reference — NEVER plaintext password/key/passphrase.
type HostConfig struct {
	ID                 string            `json:"id"`
	Alias              string            `json:"alias"`
	Kind               HostKind          `json:"kind"`
	Hostname           string            `json:"hostname"`
	Port               int               `json:"port"`
	Username           string            `json:"username"`
	AuthMethod         AuthMethod        `json:"auth_method"`
	KeyPath            string            `json:"key_path"`
	CredentialID       string            `json:"credential_id,omitempty"`
	HostKeyPolicy      HostKeyPolicy     `json:"host_key_policy"`
	Tags               []string          `json:"tags"`
	Pinned             bool              `json:"pinned"`
	SortOrder          int               `json:"sort_order"`
	Enabled            bool              `json:"enabled"`
	Paused             bool              `json:"paused"`
	Muted              bool              `json:"muted"`
	RefreshIntervalSec int               `json:"refresh_interval_sec"`
	WatchedMounts      []string          `json:"watched_mounts"`
	SelectedMount      string            `json:"selected_mount"`
	Modules            HostModulesConfig `json:"modules"`
}

// CredentialFlags are non-secret booleans computed from vault for API responses.
type CredentialFlags struct {
	HasPassword   bool `json:"has_password"`
	HasPassphrase bool `json:"has_passphrase"`
	HasPrivateKey bool `json:"has_private_key"`
}

// HostAPIView is the API-safe projection adding has_* flags while never exposing secrets.
type HostAPIView struct {
	HostConfig
	CredentialFlags
}

func NewSSHHostConfig(id, alias, hostname, username string, port int) HostConfig {
	if port <= 0 {
		port = 22
	}
	return HostConfig{
		ID:            id,
		Alias:         alias,
		Kind:          HostKindSSH,
		Hostname:      hostname,
		Port:          port,
		Username:      username,
		AuthMethod:    AuthMethodAuto,
		HostKeyPolicy: HostKeyPolicyTOFU,
		Tags:          []string{},
		Enabled:       true,
		WatchedMounts: []string{"/"},
		SelectedMount: "/",
		Modules:       DefaultHostModules(),
	}
}

func NewLocalHostConfig(id, alias string) HostConfig {
	if alias == "" {
		alias = "localhost"
	}
	return HostConfig{
		ID:            id,
		Alias:         alias,
		Kind:          HostKindLocal,
		Hostname:      "127.0.0.1",
		Port:          0,
		AuthMethod:    AuthMethodAuto,
		HostKeyPolicy: HostKeyPolicyTOFU,
		Tags:          []string{"本地"},
		Enabled:       true,
		WatchedMounts: []string{"/"},
		SelectedMount: "/",
		Modules:       DefaultHostModules(),
	}
}

type HostStatus string

const (
	HostStatusOnline       HostStatus = "online"
	HostStatusFetching     HostStatus = "fetching"
	HostStatusCached       HostStatus = "cached"
	HostStatusAuthFailed   HostStatus = "auth_failed"
	HostStatusTimeout      HostStatus = "timeout"
	HostStatusUnreachable  HostStatus = "unreachable"
	HostStatusPaused       HostStatus = "paused"
	HostStatusLocalOffline HostStatus = "local_offline"
	HostStatusSleepGrace   HostStatus = "sleep_grace"
)

func (s HostStatus) Valid() bool {
	switch s {
	case HostStatusOnline, HostStatusFetching, HostStatusCached,
		HostStatusAuthFailed, HostStatusTimeout, HostStatusUnreachable,
		HostStatusPaused, HostStatusLocalOffline, HostStatusSleepGrace:
		return true
	}
	return false
}

// HostRuntimeState separates transient connectivity status from last_snapshot.
// INVARIANT: last_snapshot MUST NEVER be zeroed or cleared on failure (P8).
type HostRuntimeState struct {
	HostID        string               `json:"host_id"`
	Status        HostStatus           `json:"status"`
	Fetching      bool                 `json:"fetching"`
	LastGoodAt    *time.Time           `json:"last_good_at"`
	LastAttemptAt *time.Time           `json:"last_attempt_at"`
	Error         *TypedError          `json:"error"`
	LastSnapshot  *HostMetricsSnapshot `json:"last_snapshot"`
}

type MemoryMetrics struct {
	UsedBytes  uint64  `json:"used_bytes"`
	TotalBytes uint64  `json:"total_bytes"`
	Percent    float64 `json:"percent"`
}

type SwapMetrics struct {
	UsedBytes  uint64  `json:"used_bytes"`
	TotalBytes uint64  `json:"total_bytes"`
	Percent    float64 `json:"percent"`
}

type LoadMetrics struct {
	Load1  float64 `json:"load1"`
	Load5  float64 `json:"load5"`
	Load15 float64 `json:"load15"`
}

type DiskMetrics struct {
	Mount      string  `json:"mount"`
	Filesystem string  `json:"filesystem"`
	UsedBytes  uint64  `json:"used_bytes"`
	TotalBytes uint64  `json:"total_bytes"`
	Percent    float64 `json:"percent"`
}

type NetworkMetrics struct {
	RxBytesPerSec float64 `json:"rx_bytes_per_sec"`
	TxBytesPerSec float64 `json:"tx_bytes_per_sec"`
}

type GPUState string

const (
	GPUStateOK          GPUState = "ok"
	GPUStateUnsupported GPUState = "unsupported"
	GPUStateError       GPUState = "error"
	GPUStateDisabled    GPUState = "disabled"
)

type GPUDevice struct {
	Index       int     `json:"index"`
	Name        string  `json:"name"`
	UtilPercent float64 `json:"util_percent"`
	VRAMUsedMB  uint64  `json:"vram_used_mb"`
	VRAMTotalMB uint64  `json:"vram_total_mb"`
	TempC       float64 `json:"temp_c"`
	PowerW      float64 `json:"power_w"`
	PowerLimitW float64 `json:"power_limit_w"`
}

type GPUMetrics struct {
	State   GPUState    `json:"state"`
	ErrorZH string      `json:"error_zh,omitempty"`
	ErrorEN string      `json:"error_en,omitempty"`
	Devices []GPUDevice `json:"devices"`
}

type DockerState string

const (
	DockerStateOK               DockerState = "ok"
	DockerStateUnsupported      DockerState = "unsupported"
	DockerStatePermissionDenied DockerState = "permission_denied"
	DockerStateDaemonStopped    DockerState = "daemon_stopped"
	DockerStateError            DockerState = "error"
	DockerStateDisabled         DockerState = "disabled"
)

type DockerContainer struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Image      string `json:"image"`
	State      string `json:"state"`
	Status     string `json:"status"`
	RunningFor string `json:"running_for"`
	Abnormal   bool   `json:"abnormal"`
}

type DockerMetrics struct {
	State      DockerState       `json:"state"`
	ErrorZH    string            `json:"error_zh"`
	ErrorEN    string            `json:"error_en"`
	Running    int               `json:"running"`
	Stopped    int               `json:"stopped"`
	Abnormal   int               `json:"abnormal"`
	Containers []DockerContainer `json:"containers"`
}

type ProcessInfo struct {
	PID        int     `json:"pid"`
	CPUPercent float64 `json:"cpu_percent"`
	MemPercent float64 `json:"mem_percent"`
	ElapsedSec uint64  `json:"elapsed_sec"`
	Comm       string  `json:"comm"`
	Args       string  `json:"args"`
}

type HostMetricsSnapshot struct {
	CollectedAt time.Time      `json:"collected_at"`
	OS          string         `json:"os"`
	CPUPercent  float64        `json:"cpu_percent"`
	CPUCores    int            `json:"cpu_cores"`
	Memory      MemoryMetrics  `json:"memory"`
	Swap        SwapMetrics    `json:"swap"`
	Load        LoadMetrics    `json:"load"`
	UptimeSec   uint64         `json:"uptime_sec"`
	Disks       []DiskMetrics  `json:"disks"`
	Network     NetworkMetrics `json:"network"`
	GPU         GPUMetrics     `json:"gpu"`
	Docker      DockerMetrics  `json:"docker"`
	Processes   []ProcessInfo  `json:"processes"`
}

// SSHConfigCandidate represents a parsed concrete host candidate from ~/.ssh/config (H1).
type SSHConfigCandidate struct {
	Alias           string   `json:"alias"`
	Hostname        string   `json:"hostname"`
	Port            int      `json:"port"`
	Username        string   `json:"username"`
	IdentityFile    string   `json:"identity_file"`
	IdentityFiles   []string `json:"identity_files,omitempty"`
	ProxyJump       string   `json:"proxy_jump,omitempty"`
	ConnectTimeout  int      `json:"connect_timeout,omitempty"`
	SourceFile      string   `json:"source_file,omitempty"`
	AlreadyImported bool     `json:"already_imported,omitempty"`
}
