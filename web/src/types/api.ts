// Canonical TypeScript domain types strictly aligned with PROJECT.md §2–3.

export type HostKind = 'local' | 'ssh';
export type AuthMethod = 'auto' | 'agent' | 'key_file' | 'key_inline' | 'password';
export type HostKeyPolicy = 'tofu' | 'strict';
export type HostStatus =
  | 'online'
  | 'fetching'
  | 'cached'
  | 'auth_failed'
  | 'timeout'
  | 'unreachable'
  | 'paused'
  | 'local_offline'
  | 'sleep_grace';

export type GPUState = 'ok' | 'unsupported' | 'error' | 'disabled';
export type DockerState =
  | 'ok'
  | 'unsupported'
  | 'permission_denied'
  | 'daemon_stopped'
  | 'error'
  | 'disabled';

export type TaskSourceType = 'process' | 'docker' | 'rule' | 'probe';
export type TaskState = 'running' | 'succeeded' | 'failed' | 'timed_out' | 'unreachable';

export type AlertSeverity = 'info' | 'warning' | 'critical';
export type AlertCategory =
  | 'host_offline'
  | 'host_recovery'
  | 'cpu'
  | 'memory'
  | 'disk'
  | 'task_abnormal'
  | 'task_succeeded'
  | 'task_failed'
  | 'task_overtime';

export type SuppressReason =
  | ''
  | 'dnd'
  | 'quiet_hours'
  | 'muted'
  | 'cooldown'
  | 'sleep_grace'
  | 'local_offline';

export type ActionScopeType = 'host' | 'tag' | 'all';
export type MenuBarMode = 'icon_only' | 'icon_metric' | 'icon_running_tasks';
export type MenuBarMetric = 'max_cpu' | 'max_load' | 'pinned_host';
export type GlobalBadgeStatus =
  | 'all_normal'
  | 'warning'
  | 'error_offline'
  | 'tasks_running'
  | 'paused_muted';

export type ThemeMode = 'system' | 'light' | 'dark';
export type Language = 'zh-CN' | 'en-US';
export type TempUnit = 'C' | 'F';
export type CapacityUnit = 'GB' | 'GiB';
export type RefreshPreset = '5s' | '15s' | '30s' | '60s' | 'manual';
export type LicenseTier = 'free' | 'pro';
export type LifecycleEventType =
  | 'sleep'
  | 'wake'
  | 'network_offline'
  | 'network_online'
  | 'power_battery'
  | 'power_ac'
  | 'pause_1h'
  | 'resume'
  | 'quit';

// ---- Structured Error Payloads ----
export interface TypedError {
  code: string;
  message_zh: string;
  message_en: string;
  hint_zh: string;
  hint_en: string;
}

export interface ProRequiredError {
  error: 'PRO_REQUIRED';
  feature: string;
  message_zh: string;
  message_en: string;
}

export interface ConfirmationRequiredError {
  error: 'CONFIRMATION_REQUIRED';
  target_host_name?: string;
  message_zh?: string;
  message_en?: string;
}

// ---- Hosts ----
export interface HostModulesConfig {
  disk: boolean;
  network: boolean;
  gpu: boolean;
  docker: boolean;
}

export interface HostConfig {
  id: string;
  alias: string;
  kind: HostKind;
  hostname: string;
  port: number;
  username: string;
  auth_method: AuthMethod;
  key_path: string;
  credential_id?: string;
  has_password?: boolean;
  has_passphrase?: boolean;
  has_private_key?: boolean;
  host_key_policy: HostKeyPolicy;
  tags: string[];
  pinned: boolean;
  sort_order: number;
  enabled: boolean;
  paused: boolean;
  muted: boolean;
  refresh_interval_sec: number;
  watched_mounts: string[];
  selected_mount: string;
  modules: HostModulesConfig;
}

export interface HostUpsertPayload extends Omit<Partial<HostConfig>, 'id'> {
  alias: string;
  kind: HostKind;
  hostname: string;
  port: number;
  username: string;
  auth_method: AuthMethod;
  // Write-only credential fields (ingested into AES-256-GCM vault; never returned)
  password?: string;
  passphrase?: string;
  private_key?: string;
}

export interface MemoryMetrics {
  used_bytes: number;
  total_bytes: number;
  percent: number;
}

export interface SwapMetrics {
  used_bytes: number;
  total_bytes: number;
  percent: number;
}

export interface LoadMetrics {
  load1: number;
  load5: number;
  load15: number;
}

export interface DiskMetrics {
  mount: string;
  filesystem: string;
  used_bytes: number;
  total_bytes: number;
  percent: number;
}

export interface NetworkMetrics {
  rx_bytes_per_sec: number;
  tx_bytes_per_sec: number;
}

export interface GPUDevice {
  index: number;
  name: string;
  util_percent: number;
  vram_used_mb: number;
  vram_total_mb: number;
  temp_c: number;
  power_w: number;
  power_limit_w: number;
}

export interface GPUMetrics {
  state: GPUState;
  error_zh?: string;
  error_en?: string;
  devices: GPUDevice[];
}

export interface DockerContainer {
  id: string;
  name: string;
  image: string;
  state: string;
  status: string;
  running_for: string;
  abnormal: boolean;
}

export interface DockerMetrics {
  state: DockerState;
  error_zh: string;
  error_en: string;
  running: number;
  stopped: number;
  abnormal: number;
  containers: DockerContainer[];
}

export interface ProcessInfo {
  pid: number;
  cpu_percent: number;
  mem_percent: number;
  elapsed_sec: number;
  comm: string;
  args: string;
}

export interface HostMetricsSnapshot {
  collected_at: string;
  os: string;
  cpu_percent: number;
  cpu_cores: number;
  memory: MemoryMetrics;
  swap: SwapMetrics;
  load: LoadMetrics;
  uptime_sec: number;
  disks: DiskMetrics[];
  network: NetworkMetrics;
  gpu?: GPUMetrics | null;
  docker?: DockerMetrics | null;
  processes: ProcessInfo[];
}

export interface HostRuntimeState {
  host_id: string;
  status: HostStatus;
  fetching: boolean;
  last_good_at: string | null;
  last_attempt_at: string | null;
  error: TypedError | null;
  last_snapshot: HostMetricsSnapshot | null;
}

export interface TrendPoint {
  timestamp: string;
  cpu_percent: number;
  mem_percent: number;
  net_rx_bytes_per_sec: number;
  net_tx_bytes_per_sec: number;
}

export interface SSHConfigCandidate {
  alias: string;
  hostname: string;
  port: number;
  username: string;
  identity_file: string;
  proxy_jump?: string;
  connect_timeout?: number;
  already_imported?: boolean;
}

export interface HostTestRequest {
  host_id?: string;
  kind?: HostKind;
  hostname: string;
  port: number;
  username: string;
  auth_method: AuthMethod;
  key_path?: string;
  password?: string;
  passphrase?: string;
  private_key?: string;
  host_key_policy?: HostKeyPolicy;
}

export interface HostTestResponse {
  ok: boolean;
  latency_ms?: number;
  os?: string;
  fingerprint?: string;
  capabilities: {
    base: boolean;
    docker: boolean;
    docker_state?: DockerState;
    gpu: boolean;
    gpu_state?: GPUState;
    gpu_name?: string;
  };
  snapshot?: HostMetricsSnapshot | null;
  error?: TypedError | null;
}

// ---- Tasks ----
export interface TaskConfig {
  id: string;
  name: string;
  host_id: string;
  source_type: TaskSourceType;
  match_pattern: string;
  container_name: string;
  lock_file: string;
  log_path: string;
  done_marker: string;
  fail_marker: string;
  status_file: string;
  probe_command: string;
  expected_duration_sec: number;
  retention_sec: number;
  muted: boolean;
  enabled: boolean;
}

export interface TaskUpsertPayload extends Omit<Partial<TaskConfig>, 'id'> {
  name: string;
  host_id: string;
  source_type: TaskSourceType;
}

export interface TaskRuntimeState {
  task_id?: string;
  state: TaskState;
  started_at: string | null;
  ended_at: string | null;
  elapsed_sec: number;
  cpu_percent: number;
  mem_percent: number;
  summary: string;
  progress_percent: number | null;
  progress_label: string;
  dismissed: boolean;
  last_checked_at: string | null;
}

export interface TaskHistoryEntry {
  id: string;
  task_id: string;
  task_name: string;
  host_id: string;
  host_alias: string;
  started_at: string;
  ended_at: string;
  duration_sec: number;
  final_state: TaskState;
  summary: string;
}

export interface TaskLogResponse {
  task_id: string;
  lines: string[];
  truncated: boolean;
  dropped_bytes?: number;
  fetched_at?: string;
  permission_denied?: boolean;
  error?: TypedError | null;
}

// ---- Alerts ----
export interface AlertRuleConfig {
  host_offline_enabled: boolean;
  cpu_threshold: number;
  mem_threshold: number;
  disk_threshold: number;
  sustained_duration_sec: number;
  cooldown_sec: number;
  recovery_enabled: boolean;
  task_abnormal_enabled: boolean;
  task_complete_enabled: boolean;
  task_fail_enabled: boolean;
  task_overtime_enabled: boolean;
  dnd_enabled: boolean;
  quiet_hours_enabled: boolean;
  quiet_start: string;
  quiet_end: string;
  webhook_enabled: boolean;
  webhook_url: string;
  has_webhook_secret: boolean;
}

export interface AlertRuleUpdatePayload extends Partial<AlertRuleConfig> {
  webhook_secret?: string;
}

export interface AlertEvent {
  id: string;
  timestamp: string;
  severity: AlertSeverity;
  category: AlertCategory;
  host_id: string;
  host_alias: string;
  task_id: string;
  task_name: string;
  title_zh: string;
  title_en: string;
  body_zh: string;
  body_en: string;
  suppressed_reason: SuppressReason;
  webhook_sent: boolean;
  read?: boolean;
}

// ---- Quick Actions ----
export interface QuickActionConfig {
  id: string;
  name: string;
  command: string;
  scope_type: ActionScopeType;
  scope_target: string;
  timeout_sec: number;
  show_output: boolean;
  is_read_only: boolean;
  require_confirmation: boolean;
}

export interface QuickActionUpsertPayload extends Omit<Partial<QuickActionConfig>, 'id'> {
  name: string;
  command: string;
  scope_type: ActionScopeType;
}

export interface QuickActionRunRequest {
  confirmed?: boolean;
  target_host_name?: string;
}

export interface QuickActionResult {
  action_id: string;
  host_id: string;
  host_alias: string;
  exit_code: number;
  stdout: string;
  stderr: string;
  duration_ms: number;
  timed_out: boolean;
  truncated: boolean;
  dropped_bytes?: number;
  executed_at: string;
  error?: TypedError | null;
}

export interface SSHCommandResponse {
  host_id: string;
  alias: string;
  address: string;
  ssh_command: string;
  terminal_command: string;
}

// ---- Preferences, System, Menu Bar, License, Diagnostics ----
export interface Preferences {
  menu_bar_mode: MenuBarMode;
  menu_bar_metric: MenuBarMetric;
  menu_bar_compact: boolean;
  menu_bar_show_unit: boolean;
  menu_bar_rotate: boolean;
  menu_bar_rotate_sec: number;
  hide_dock_icon: boolean;
  launch_at_login: boolean;
  theme: ThemeMode;
  language: Language;
  temp_unit: TempUnit;
  capacity_unit: CapacityUnit;
  refresh_preset: RefreshPreset;
  battery_downclock: boolean;
  popover_adaptive_refresh: boolean;
  history_retention_min: number;
  wake_grace_sec: number;
  onboarding_completed: boolean;
  license_tier: LicenseTier;
  license_key_masked: string;
}

export interface PreferencesUpdatePayload extends Partial<Preferences> {
  license_key?: string;
}

export interface SystemLifecycleState {
  sleeping: boolean;
  in_wake_grace: boolean;
  wake_grace_until?: string | null;
  wake_grace_remaining_sec?: number;
  local_offline: boolean;
  on_battery: boolean;
  global_paused: boolean;
  paused_until?: string | null;
  popover_open: boolean;
  effective_refresh_sec?: number;
  last_refresh_at?: string | null;
}

export interface MenuBarSummary {
  badge_status: GlobalBadgeStatus;
  online_count: number;
  offline_count: number;
  warning_count: number;
  total_hosts: number;
  running_tasks: number;
  max_cpu_percent: number;
  max_load1: number;
  pinned_host_alias?: string;
  pinned_host_cpu?: number;
  pinned_host_load1?: number;
  dnd_active: boolean;
  paused: boolean;
  display_text?: string;
  last_refresh_at?: string | null;
}

export interface LicenseStatus {
  tier: LicenseTier;
  key_masked: string;
  max_hosts: number;
  max_tasks: number;
  features: Record<string, boolean>;
}

export interface AppStateResponse {
  hosts: HostConfig[];
  runtime: Record<string, HostRuntimeState>;
  tasks: TaskConfig[];
  task_runtime: Record<string, TaskRuntimeState>;
  alerts_unread: number;
  recent_alerts?: AlertEvent[];
  actions?: QuickActionConfig[];
  alert_rules?: AlertRuleConfig;
  system: SystemLifecycleState;
  menubar_summary: MenuBarSummary;
  preferences: Preferences;
  license: LicenseStatus;
}

export interface DiagnosticLogEntry {
  timestamp: string;
  level: string;
  component: string;
  message: string;
}

export interface DiagnosticsResponse {
  generated_at: string;
  version?: string;
  privacy_notice_zh: string;
  privacy_notice_en: string;
  redacted: boolean;
  entries: DiagnosticLogEntry[];
  system_info?: Record<string, unknown>;
}

export interface RedactedConfigExport {
  schema_version: number;
  exported_at: string;
  redacted: boolean;
  hosts: HostConfig[];
  tasks: TaskConfig[];
  alerts: AlertRuleConfig;
  actions: QuickActionConfig[];
  preferences: Preferences;
}

export interface HealthResponse {
  status: string;
  version: string;
  rss_bytes: number;
}
