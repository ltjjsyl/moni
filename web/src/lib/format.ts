import type {
  AlertRuleConfig,
  CapacityUnit,
  GlobalBadgeStatus,
  HostConfig,
  HostRuntimeState,
  Language,
  LoadMetrics,
  MenuBarSummary,
  Preferences,
  SystemLifecycleState,
  TempUnit,
} from '../types/api';

export function formatBytes(
  bytes: number | null | undefined,
  unit: CapacityUnit = 'GB',
  decimals = 1,
): string {
  if (bytes === null || bytes === undefined || !Number.isFinite(bytes) || bytes < 0) {
    return '—';
  }
  const base = unit === 'GiB' ? 1024 : 1000;
  const units =
    unit === 'GiB' ? ['B', 'KiB', 'MiB', 'GiB', 'TiB'] : ['B', 'KB', 'MB', 'GB', 'TB'];
  if (bytes < base) {
    return `${Math.round(bytes)} B`;
  }
  let value = bytes;
  let idx = 0;
  while (value >= base && idx < units.length - 1) {
    value /= base;
    idx += 1;
  }
  const fixed = value >= 100 ? value.toFixed(0) : value.toFixed(decimals);
  return `${fixed} ${units[idx]}`;
}

export function formatVRAM(
  usedMb: number | null | undefined,
  totalMb: number | null | undefined,
  unit: CapacityUnit = 'GB',
): string {
  if (
    usedMb === null ||
    usedMb === undefined ||
    totalMb === null ||
    totalMb === undefined ||
    !Number.isFinite(usedMb) ||
    !Number.isFinite(totalMb)
  ) {
    return '—';
  }
  const usedBytes = usedMb * 1024 * 1024;
  const totalBytes = totalMb * 1024 * 1024;
  const divisor = unit === 'GiB' ? 1024 ** 3 : 1000 ** 3;
  const u = (usedBytes / divisor).toFixed(1);
  const t = (totalBytes / divisor).toFixed(1);
  return `${u} / ${t} ${unit}`;
}

export function formatRate(
  bytesPerSec: number | null | undefined,
  unit: CapacityUnit = 'GB',
): string {
  if (
    bytesPerSec === null ||
    bytesPerSec === undefined ||
    !Number.isFinite(bytesPerSec) ||
    bytesPerSec < 0
  ) {
    return '—';
  }
  return `${formatBytes(bytesPerSec, unit, 1)}/s`;
}

export function formatTemp(
  celsius: number | null | undefined,
  unit: TempUnit = 'C',
): string {
  if (celsius === null || celsius === undefined || !Number.isFinite(celsius)) {
    return '—';
  }
  if (unit === 'F') {
    const f = Math.round((celsius * 9) / 5 + 32);
    return `${f}°F`;
  }
  return `${Math.round(celsius)}°C`;
}

export function formatPercent(
  value: number | null | undefined,
  options?: { showUnit?: boolean; compact?: boolean; decimals?: number },
): string {
  if (value === null || value === undefined || !Number.isFinite(value)) {
    return '—';
  }
  const showUnit = options?.showUnit ?? true;
  const decimals = options?.compact ? 0 : (options?.decimals ?? 1);
  const formatted = value.toFixed(decimals);
  return showUnit ? `${formatted}%` : formatted;
}

export function formatLoad(
  load: LoadMetrics | null | undefined,
  compact = false,
): string {
  if (!load || !Number.isFinite(load.load1)) {
    return '—';
  }
  if (compact) {
    return load.load1.toFixed(1);
  }
  return `${load.load1.toFixed(2)} / ${load.load5.toFixed(2)} / ${load.load15.toFixed(2)}`;
}

export function formatUptime(
  sec: number | null | undefined,
  lang: Language = 'zh-CN',
): string {
  if (sec === null || sec === undefined || !Number.isFinite(sec) || sec < 0) {
    return '—';
  }
  const totalSec = Math.floor(sec);
  const days = Math.floor(totalSec / 86400);
  const hours = Math.floor((totalSec % 86400) / 3600);
  const mins = Math.floor((totalSec % 3600) / 60);

  if (lang === 'zh-CN') {
    if (days > 0) return `${days}天 ${hours}时 ${mins}分`;
    if (hours > 0) return `${hours}时 ${mins}分`;
    return `${mins}分`;
  }
  if (days > 0) return `${days}d ${hours}h ${mins}m`;
  if (hours > 0) return `${hours}h ${mins}m`;
  return `${mins}m`;
}

export function formatDuration(
  sec: number | null | undefined,
  lang: Language = 'zh-CN',
): string {
  if (sec === null || sec === undefined || !Number.isFinite(sec) || sec < 0) {
    return '—';
  }
  const total = Math.floor(sec);
  const h = Math.floor(total / 3600);
  const m = Math.floor((total % 3600) / 60);
  const s = total % 60;
  const pad = (n: number) => String(n).padStart(2, '0');

  if (lang === 'zh-CN') {
    if (h > 0) return `${h}时 ${pad(m)}分 ${pad(s)}秒`;
    if (m > 0) return `${m}分 ${pad(s)}秒`;
    return `${s}秒`;
  }
  if (h > 0) return `${h}h ${pad(m)}m ${pad(s)}s`;
  if (m > 0) return `${m}m ${pad(s)}s`;
  return `${s}s`;
}

export function formatRelativeTime(
  iso: string | null | undefined,
  lang: Language = 'zh-CN',
  nowMs: number = Date.now(),
): string {
  if (!iso) return '—';
  const ts = Date.parse(iso);
  if (!Number.isFinite(ts)) return '—';
  const diffSec = Math.max(0, Math.floor((nowMs - ts) / 1000));

  if (diffSec < 5) {
    return lang === 'zh-CN' ? '刚刚' : 'just now';
  }
  if (diffSec < 60) {
    return lang === 'zh-CN' ? `${diffSec}秒前` : `${diffSec}s ago`;
  }
  const mins = Math.floor(diffSec / 60);
  if (mins < 60) {
    return lang === 'zh-CN' ? `${mins}分钟前` : `${mins}m ago`;
  }
  const hours = Math.floor(mins / 60);
  if (hours < 24) {
    return lang === 'zh-CN' ? `${hours}小时前` : `${hours}h ago`;
  }
  const days = Math.floor(hours / 24);
  return lang === 'zh-CN' ? `${days}天前` : `${days}d ago`;
}

export function parseHHMM(val: string): number | null {
  const m = /^(\d{1,2}):(\d{2})$/.exec(val.trim());
  if (!m) return null;
  const h = Number(m[1]);
  const min = Number(m[2]);
  if (h < 0 || h > 23 || min < 0 || min > 59) return null;
  return h * 60 + min;
}

export function isInQuietHours(
  quietStart: string,
  quietEnd: string,
  now: Date = new Date(),
): boolean {
  const start = parseHHMM(quietStart);
  const end = parseHHMM(quietEnd);
  if (start === null || end === null || start === end) {
    return false;
  }
  const cur = now.getHours() * 60 + now.getMinutes();
  if (start < end) {
    return cur >= start && cur < end;
  }
  // Overnight wrap, e.g. 23:00 -> 08:00
  return cur >= start || cur < end;
}

export function computeWakeGraceRemainingSec(
  system: SystemLifecycleState,
  nowMs: number = Date.now(),
): number {
  if (system.wake_grace_until) {
    const until = Date.parse(system.wake_grace_until);
    if (Number.isFinite(until)) {
      return Math.max(0, Math.ceil((until - nowMs) / 1000));
    }
  }
  if (system.in_wake_grace && typeof system.wake_grace_remaining_sec === 'number') {
    return Math.max(0, Math.ceil(system.wake_grace_remaining_sec));
  }
  return 0;
}

export function isPollingPaused(
  system: SystemLifecycleState,
  nowMs: number = Date.now(),
): boolean {
  if (system.paused_until) {
    const until = Date.parse(system.paused_until);
    if (Number.isFinite(until)) {
      return until > nowMs;
    }
  }
  return Boolean(system.global_paused);
}

export function computeGlobalBadgeStatus(
  summary: MenuBarSummary,
  hosts: HostConfig[],
  runtime: Record<string, HostRuntimeState>,
  system: SystemLifecycleState,
  alertRules: AlertRuleConfig | null,
  runningTasksCount: number,
  nowMs: number = Date.now(),
): GlobalBadgeStatus {
  // M2 strict precedence:
  // 1. paused -> paused_muted
  if (isPollingPaused(system, nowMs) || summary.paused) {
    return 'paused_muted';
  }

  const enabledHosts = hosts.filter((h) => h.enabled && !h.paused);
  const inLocalOrGrace =
    system.local_offline ||
    system.sleeping ||
    system.in_wake_grace ||
    computeWakeGraceRemainingSec(system, nowMs) > 0;

  // 2. error_offline
  if (!inLocalOrGrace) {
    const hasError = enabledHosts.some((h) => {
      const st = runtime[h.id]?.status;
      return st === 'auth_failed' || st === 'timeout' || st === 'unreachable';
    });
    if (hasError || summary.offline_count > 0 || summary.badge_status === 'error_offline') {
      return 'error_offline';
    }
  }

  // 3. warning
  const hasWarning =
    inLocalOrGrace ||
    summary.warning_count > 0 ||
    summary.badge_status === 'warning' ||
    enabledHosts.some((h) => {
      const rt = runtime[h.id];
      if (!rt) return false;
      if (rt.status === 'cached' || rt.status === 'local_offline' || rt.status === 'sleep_grace') {
        return true;
      }
      const docker = rt.last_snapshot?.docker;
      if (docker && (docker.abnormal > 0 || docker.state === 'permission_denied')) {
        return true;
      }
      return false;
    });
  if (hasWarning) {
    return 'warning';
  }

  // 4. tasks_running
  const tasksRunning = Math.max(runningTasksCount, summary.running_tasks || 0);
  if (tasksRunning > 0 || summary.badge_status === 'tasks_running') {
    return 'tasks_running';
  }

  // 5. dnd_muted
  const dndActive = Boolean(alertRules?.dnd_enabled) || summary.dnd_active;
  if (dndActive || summary.badge_status === 'paused_muted') {
    return 'paused_muted';
  }

  // 6. all_normal
  return 'all_normal';
}

export function formatMenuBarLabel(
  summary: MenuBarSummary,
  hosts: HostConfig[],
  runtime: Record<string, HostRuntimeState>,
  prefs: Preferences,
  rotateIndex: number,
  lang: Language,
  canUseCompactPro = true,
): string {
  if (prefs.menu_bar_mode === 'icon_only') {
    return '';
  }

  const compact = prefs.menu_bar_compact && canUseCompactPro;
  const showUnit = canUseCompactPro ? prefs.menu_bar_show_unit : true;
  const unitSuffix = showUnit ? '%' : '';

  if (prefs.menu_bar_mode === 'icon_running_tasks') {
    const n = summary.running_tasks ?? 0;
    if (compact || !showUnit) {
      return String(n);
    }
    return lang === 'zh-CN' ? `${n} 任务` : `${n} tasks`;
  }

  // icon_metric
  const enabledWithSnap = hosts
    .filter((h) => h.enabled && !h.paused && runtime[h.id]?.last_snapshot)
    .sort((a, b) => Number(b.pinned) - Number(a.pinned) || a.sort_order - b.sort_order);

  if (prefs.menu_bar_rotate && canUseCompactPro && enabledWithSnap.length > 0) {
    const picked = enabledWithSnap[rotateIndex % enabledWithSnap.length];
    const snap = runtime[picked.id]!.last_snapshot!;
    const shortAlias =
      picked.alias.length > 8 ? `${picked.alias.slice(0, 7)}…` : picked.alias;
    const cpuVal = Math.round(snap.cpu_percent);
    return compact ? `${shortAlias} ${cpuVal}${unitSuffix}` : `${shortAlias} ${cpuVal}${unitSuffix}`;
  }

  if (prefs.menu_bar_metric === 'max_load') {
    const load1 =
      enabledWithSnap.length > 0
        ? Math.max(...enabledWithSnap.map((h) => runtime[h.id]!.last_snapshot!.load.load1))
        : (summary.max_load1 ?? 0);
    return compact ? `L${load1.toFixed(1)}` : `L ${load1.toFixed(2)}`;
  }

  if (prefs.menu_bar_metric === 'pinned_host') {
    const pinned = enabledWithSnap.find((h) => h.pinned) ?? enabledWithSnap[0];
    const cpu = pinned
      ? runtime[pinned.id]!.last_snapshot!.cpu_percent
      : (summary.pinned_host_cpu ?? summary.max_cpu_percent ?? 0);
    const val = Math.round(cpu);
    return compact ? `${val}${unitSuffix}` : `CPU ${val}${unitSuffix}`;
  }

  // max_cpu default
  const maxCpu =
    enabledWithSnap.length > 0
      ? Math.max(...enabledWithSnap.map((h) => runtime[h.id]!.last_snapshot!.cpu_percent))
      : (summary.max_cpu_percent ?? 0);
  const val = Math.round(maxCpu);
  return compact ? `${val}${unitSuffix}` : `CPU ${val}${unitSuffix}`;
}
