import React, { useEffect, useState } from 'react';
import {
  AlertTriangle,
  ArrowDown,
  ArrowUp,
  BellOff,
  Box,
  ChevronDown,
  ChevronRight,
  Copy,
  Cpu,
  GripVertical,
  HardDrive,
  Lock,
  Pause,
  Pin,
  Play,
  PlusCircle,
  Terminal,
  Zap,
} from 'lucide-react';
import type { HostConfig, HostRuntimeState, QuickActionConfig, TrendPoint } from '../types/api';
import { useMoniStore } from '../store/useMoniStore';
import { api } from '../lib/api';
import {
  formatBytes,
  formatLoad,
  formatPercent,
  formatRate,
  formatRelativeTime,
  formatTemp,
  formatUptime,
  formatVRAM,
} from '../lib/format';
import { pickLocalized } from '../lib/i18n';
import { Sparkline } from './Sparkline';

interface HostCardProps {
  host: HostConfig;
  runtime?: HostRuntimeState;
  expanded: boolean;
  highlighted: boolean;
  onDragStart: () => void;
  onDragOver: (e: React.DragEvent) => void;
  onDrop: () => void;
}

function statusDotColor(status?: string): string {
  switch (status) {
    case 'online':
      return 'var(--status-ok)';
    case 'fetching':
    case 'cached':
    case 'sleep_grace':
    case 'local_offline':
      return 'var(--status-warn)';
    case 'auth_failed':
    case 'timeout':
    case 'unreachable':
      return 'var(--status-err)';
    default:
      return 'var(--status-muted)';
  }
}

function statusLabel(status: string | undefined, lastGoodAt: string | null | undefined, lang: 'zh-CN' | 'en-US'): string {
  const isZh = lang === 'zh-CN';
  switch (status) {
    case 'online':
      return isZh ? '在线' : 'Online';
    case 'fetching':
      return isZh ? '获取中' : 'Fetching';
    case 'cached':
      return lastGoodAt
        ? `${isZh ? '缓存' : 'Cached'} · ${formatRelativeTime(lastGoodAt, lang)}`
        : isZh
          ? '缓存数据'
          : 'Cached';
    case 'auth_failed':
      return isZh ? '认证失败' : 'Auth Failed';
    case 'timeout':
      return isZh ? '连接超时' : 'Timed Out';
    case 'unreachable':
      return isZh ? '网络不可达' : 'Unreachable';
    case 'paused':
      return isZh ? '已暂停' : 'Paused';
    case 'local_offline':
      return isZh ? '本机离线' : 'Local Offline';
    case 'sleep_grace':
      return isZh ? '唤醒宽限' : 'Wake Grace';
    default:
      return isZh ? '等待探测' : 'Pending';
  }
}

function actionMatchesHost(action: QuickActionConfig, host: HostConfig): boolean {
  if (action.scope_type === 'all') return true;
  if (action.scope_type === 'host') {
    return action.scope_target === host.id || action.scope_target === host.alias;
  }
  if (action.scope_type === 'tag') {
    return host.tags.includes(action.scope_target);
  }
  return false;
}

export const HostCard: React.FC<HostCardProps> = ({
  host,
  runtime,
  expanded,
  highlighted,
  onDragStart,
  onDragOver,
  onDrop,
}) => {
  const {
    state,
    entitlements,
    toggleHostExpanded,
    toggleHostPin,
    toggleHostPaused,
    toggleHostMuted,
    updateHostMount,
    saveTask,
    executeQuickAction,
    showStatusMessage,
    openSettings,
  } = useMoniStore();

  const [trends, setTrends] = useState<TrendPoint[]>([]);
  const [dockerOpen, setDockerOpen] = useState(false);
  const [procsOpen, setProcsOpen] = useState(false);
  const [sshCmdBusy, setSshCmdBusy] = useState(false);

  const lang = state.preferences.language;
  const isZh = lang === 'zh-CN';
  const snap = runtime?.last_snapshot ?? null;
  const status = runtime?.status ?? (host.paused ? 'paused' : 'fetching');
  const isErrorStatus = status === 'auth_failed' || status === 'timeout' || status === 'unreachable';

  useEffect(() => {
    if (!expanded || !entitlements.trends) return;
    let active = true;
    api
      .getHostTrends(host.id, '1h')
      .then((pts) => {
        if (active) setTrends(pts);
      })
      .catch(() => {});
    return () => {
      active = false;
    };
  }, [expanded, entitlements.trends, host.id, runtime?.last_good_at]);

  const selectedDisk =
    snap?.disks.find((d) => d.mount === host.selected_mount) ?? snap?.disks[0] ?? null;

  const hostActions = state.actions.filter((a) => actionMatchesHost(a, host));

  const handleCopySSH = async (openTerminal = false) => {
    setSshCmdBusy(true);
    try {
      const info = await api.getHostSSHCommand(host.id);
      const text = openTerminal ? info.terminal_command : info.ssh_command;
      if (navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(text);
      }
      showStatusMessage(
        openTerminal
          ? isZh
            ? `已准备终端连接命令：${info.ssh_command}`
            : `Terminal command ready: ${info.ssh_command}`
          : isZh
            ? `已复制：${info.ssh_command}`
            : `Copied: ${info.ssh_command}`,
        'success',
      );
    } catch {
      showStatusMessage(isZh ? '获取 SSH 命令失败' : 'Failed to build SSH command', 'error');
    } finally {
      setSshCmdBusy(false);
    }
  };

  const handleQuickWatchProcess = async (comm: string, args: string) => {
    const pattern = args.split(/\s+/).slice(0, 2).join(' ') || comm;
    const created = await saveTask({
      name: `${comm} (${host.alias})`,
      host_id: host.id,
      source_type: 'process',
      match_pattern: pattern,
    });
    if (created) {
      showStatusMessage(
        isZh ? `已将进程「${comm}」加入任务监控` : `Added process '${comm}' to task monitor`,
        'success',
      );
    }
  };

  const handleQuickWatchContainer = async (containerName: string) => {
    const created = await saveTask({
      name: `Docker: ${containerName}`,
      host_id: host.id,
      source_type: 'docker',
      container_name: containerName,
    });
    if (created) {
      showStatusMessage(
        isZh ? `已将容器「${containerName}」加入任务监控` : `Added container '${containerName}' to task monitor`,
        'success',
      );
    }
  };

  const cpuPct = snap ? snap.cpu_percent : null;
  const memPct = snap ? snap.memory.percent : null;
  const cpuWarn = cpuPct !== null && state.alertRules.cpu_threshold > 0 && cpuPct >= state.alertRules.cpu_threshold;
  const memWarn = memPct !== null && state.alertRules.mem_threshold > 0 && memPct >= state.alertRules.mem_threshold;

  return (
    <div
      data-testid={`host-card-${host.id}`}
      data-host-alias={host.alias}
      data-host-status={status}
      data-highlighted={highlighted ? 'true' : 'false'}
      draggable
      onDragStart={onDragStart}
      onDragOver={onDragOver}
      onDrop={onDrop}
      className="macos-card p-2.5 select-none"
    >
      {/* Compact Header Row */}
      <div className="flex items-center gap-1.5">
        <span
          className="cursor-grab text-[var(--text-muted)] hover:text-[var(--text-secondary)] shrink-0"
          title={isZh ? '拖拽排序' : 'Drag to reorder'}
        >
          <GripVertical className="w-3.5 h-3.5" />
        </span>

        <button
          type="button"
          data-testid={`host-toggle-${host.id}`}
          onClick={() => toggleHostExpanded(host.id)}
          className="flex-1 min-w-0 flex items-center gap-2 text-left cursor-pointer"
        >
          <span
            className="w-2 h-2 rounded-full shrink-0"
            style={{ backgroundColor: statusDotColor(status) }}
          />
          <div className="min-w-0 flex-1">
            <div className="flex items-center gap-1.5 min-w-0">
              <span
                className="text-[13px] font-semibold text-[var(--text-primary)] truncate"
                title={`${host.alias} (${host.hostname}:${host.port})`}
              >
                {host.alias}
              </span>
              {host.pinned && <Pin className="w-3 h-3 text-[var(--status-accent)] shrink-0" />}
              {host.muted && <BellOff className="w-3 h-3 text-[var(--text-muted)] shrink-0" />}
              {host.tags.slice(0, 2).map((tag) => (
                <span
                  key={tag}
                  className="text-[10px] px-1.5 py-0.2 rounded-full bg-[var(--bg-well)] text-[var(--text-secondary)] shrink-0 max-w-[68px] truncate"
                  title={tag}
                >
                  {tag}
                </span>
              ))}
            </div>
            <div className="flex items-center gap-2 text-[10.5px] text-[var(--text-muted)] truncate">
              <span data-testid={`host-status-text-${host.id}`}>
                {statusLabel(status, runtime?.last_good_at, lang)}
              </span>
              {isErrorStatus && snap && runtime?.last_good_at && (
                <span
                  data-testid={`host-cached-age-${host.id}`}
                  className="text-[var(--status-warn)] font-medium"
                >
                  · {isZh ? '缓存数据' : 'Cached'} ({formatRelativeTime(runtime.last_good_at, lang)})
                </span>
              )}
              {snap && !isErrorStatus && (
                <span className="truncate">
                  · {isZh ? '运行' : 'Up'} {formatUptime(snap.uptime_sec, lang)}
                </span>
              )}
            </div>
          </div>

          {/* Right compact metrics */}
          <div className="flex items-center gap-2 shrink-0 tabular-nums text-[11.5px]">
            <div className="text-right">
              <div className="text-[9.5px] text-[var(--text-muted)] leading-none">CPU</div>
              <div
                data-testid={`host-cpu-${host.id}`}
                className={`font-semibold leading-tight ${
                  cpuWarn ? 'text-[var(--status-err)]' : 'text-[var(--text-primary)]'
                }`}
              >
                {cpuPct !== null ? formatPercent(cpuPct) : '--'}
              </div>
            </div>
            <div className="text-right">
              <div className="text-[9.5px] text-[var(--text-muted)] leading-none">
                {isZh ? '内存' : 'MEM'}
              </div>
              <div
                data-testid={`host-mem-${host.id}`}
                className={`font-semibold leading-tight ${
                  memWarn ? 'text-[var(--status-err)]' : 'text-[var(--text-primary)]'
                }`}
              >
                {memPct !== null ? formatPercent(memPct) : '--'}
              </div>
            </div>
            {expanded ? (
              <ChevronDown className="w-3.5 h-3.5 text-[var(--text-muted)]" />
            ) : (
              <ChevronRight className="w-3.5 h-3.5 text-[var(--text-muted)]" />
            )}
          </div>
        </button>

        {/* Pin button */}
        <button
          type="button"
          data-testid={`host-pin-${host.id}`}
          onClick={() => toggleHostPin(host)}
          title={host.pinned ? (isZh ? '取消置顶' : 'Unpin') : isZh ? '置顶主机' : 'Pin host'}
          className={`p-1 rounded hover:bg-black/8 dark:hover:bg-white/10 shrink-0 ${
            host.pinned ? 'text-[var(--status-accent)]' : 'text-[var(--text-muted)]'
          }`}
        >
          <Pin className="w-3 h-3" />
        </button>
      </div>

      {/* P8 Readable Error Feedback Banner (keeps cached metrics below!) */}
      {runtime?.error && (
        <div
          data-testid={`host-error-${host.id}`}
          className="mt-2 rounded-[8px] px-2.5 py-1.5 bg-[var(--status-err)]/10 border border-[var(--status-err)]/25 text-[11px] flex items-start gap-2"
        >
          <AlertTriangle className="w-3.5 h-3.5 text-[var(--status-err)] shrink-0 mt-0.5" />
          <div className="min-w-0 flex-1">
            <div className="font-medium text-[var(--status-err)]">
              {pickLocalized(lang, runtime.error.message_zh, runtime.error.message_en)}
            </div>
            {(runtime.error.hint_zh || runtime.error.hint_en) && (
              <div className="text-[10.5px] text-[var(--text-secondary)] mt-0.5">
                {pickLocalized(lang, runtime.error.hint_zh, runtime.error.hint_en)}
              </div>
            )}
          </div>
        </div>
      )}

      {/* Expanded Detail Body */}
      {expanded && (
        <div className="mt-2.5 pt-2.5 border-t border-[var(--border-hairline)] space-y-2.5">
          {snap ? (
            <>
              {/* P3 Base Hardware Metrics Grid */}
              <div className="grid grid-cols-2 gap-2 text-[11.5px] tabular-nums">
                <div className="macos-well rounded-[8px] p-2">
                  <div className="flex items-center justify-between text-[10px] text-[var(--text-muted)]">
                    <span className="flex items-center gap-1">
                      <Cpu className="w-3 h-3" />
                      CPU ({snap.cpu_cores}C)
                    </span>
                    <span className="font-semibold text-[var(--text-primary)]">
                      {formatPercent(snap.cpu_percent)}
                    </span>
                  </div>
                  <div className="h-1.5 rounded-full bg-black/8 dark:bg-white/10 overflow-hidden mt-1.5">
                    <div
                      className="h-full rounded-full transition-all"
                      style={{
                        width: `${Math.min(100, snap.cpu_percent)}%`,
                        backgroundColor: cpuWarn ? 'var(--status-err)' : 'var(--status-accent)',
                      }}
                    />
                  </div>
                  <div className="text-[10px] text-[var(--text-secondary)] mt-1">
                    {isZh ? '负载' : 'Load'}: {formatLoad(snap.load)}
                  </div>
                </div>

                <div className="macos-well rounded-[8px] p-2">
                  <div className="flex items-center justify-between text-[10px] text-[var(--text-muted)]">
                    <span>{isZh ? '内存 / Swap' : 'RAM / Swap'}</span>
                    <span className="font-semibold text-[var(--text-primary)]">
                      {formatPercent(snap.memory.percent)}
                    </span>
                  </div>
                  <div className="h-1.5 rounded-full bg-black/8 dark:bg-white/10 overflow-hidden mt-1.5">
                    <div
                      className="h-full rounded-full transition-all"
                      style={{
                        width: `${Math.min(100, snap.memory.percent)}%`,
                        backgroundColor: memWarn ? 'var(--status-err)' : 'var(--pro-accent)',
                      }}
                    />
                  </div>
                  <div className="text-[10px] text-[var(--text-secondary)] mt-1 truncate">
                    {formatBytes(snap.memory.used_bytes, state.preferences.capacity_unit)} /{' '}
                    {formatBytes(snap.memory.total_bytes, state.preferences.capacity_unit)}
                    {snap.swap.total_bytes > 0 ? ` · Swap ${formatPercent(snap.swap.percent, { decimals: 0 })}` : ''}
                  </div>
                </div>
              </div>

              {/* Disk + Mountpoint Switcher & Network Rates */}
              <div className="grid grid-cols-2 gap-2 text-[11px] tabular-nums">
                <div className="macos-well rounded-[8px] p-2">
                  <div className="flex items-center justify-between gap-1 text-[10px] text-[var(--text-muted)]">
                    <span className="flex items-center gap-1 shrink-0">
                      <HardDrive className="w-3 h-3" />
                      {isZh ? '磁盘' : 'Disk'}
                    </span>
                    {snap.disks.length > 1 ? (
                      <select
                        data-testid={`host-mount-select-${host.id}`}
                        value={selectedDisk?.mount ?? '/'}
                        onChange={(e) => updateHostMount(host, e.target.value)}
                        className="text-[10px] bg-transparent text-[var(--text-primary)] border border-[var(--border-hairline)] rounded px-1 py-0 max-w-[90px]"
                      >
                        {snap.disks.map((d) => (
                          <option key={d.mount} value={d.mount}>
                            {d.mount}
                          </option>
                        ))}
                      </select>
                    ) : (
                      <span className="truncate">{selectedDisk?.mount ?? '/'}</span>
                    )}
                  </div>
                  {selectedDisk ? (
                    <>
                      <div className="h-1.5 rounded-full bg-black/8 dark:bg-white/10 overflow-hidden mt-1.5">
                        <div
                          className="h-full rounded-full"
                          style={{
                            width: `${Math.min(100, selectedDisk.percent)}%`,
                            backgroundColor:
                              selectedDisk.percent >= state.alertRules.disk_threshold
                                ? 'var(--status-err)'
                                : 'var(--status-ok)',
                          }}
                        />
                      </div>
                      <div className="text-[10px] text-[var(--text-secondary)] mt-1 truncate">
                        {formatBytes(selectedDisk.used_bytes, state.preferences.capacity_unit)} /{' '}
                        {formatBytes(selectedDisk.total_bytes, state.preferences.capacity_unit)} (
                        {formatPercent(selectedDisk.percent, { decimals: 0 })})
                      </div>
                    </>
                  ) : (
                    <div className="text-[10px] text-[var(--text-muted)] mt-1">--</div>
                  )}
                </div>

                <div className="macos-well rounded-[8px] p-2 flex flex-col justify-between">
                  <div className="text-[10px] text-[var(--text-muted)]">
                    {isZh ? '网络速率 & 系统' : 'Network & OS'}
                  </div>
                  <div className="flex items-center gap-2 text-[11px] font-medium text-[var(--text-primary)] mt-1">
                    <span className="flex items-center gap-0.5 text-[var(--status-ok)]">
                      <ArrowDown className="w-3 h-3" />
                      {formatRate(snap.network.rx_bytes_per_sec, state.preferences.capacity_unit)}
                    </span>
                    <span className="flex items-center gap-0.5 text-[var(--status-accent)]">
                      <ArrowUp className="w-3 h-3" />
                      {formatRate(snap.network.tx_bytes_per_sec, state.preferences.capacity_unit)}
                    </span>
                  </div>
                  <div
                    className="text-[10px] text-[var(--text-muted)] truncate mt-0.5"
                    title={snap.os}
                  >
                    {snap.os}
                  </div>
                </div>
              </div>

              {/* P4 Mini Sparklines (Pro) */}
              {entitlements.trends ? (
                <div className="grid grid-cols-2 gap-2" data-testid={`host-trends-${host.id}`}>
                  <Sparkline
                    points={trends}
                    field="cpu_percent"
                    color="#007aff"
                    label={isZh ? 'CPU 趋势 (1h)' : 'CPU Trend (1h)'}
                  />
                  <Sparkline
                    points={trends}
                    field="mem_percent"
                    color="#5856d6"
                    label={isZh ? '内存趋势 (1h)' : 'Mem Trend (1h)'}
                  />
                </div>
              ) : (
                <button
                  type="button"
                  onClick={() => openSettings('license')}
                  className="w-full macos-well rounded-[8px] px-2.5 py-1.5 flex items-center justify-between text-[11px] text-[var(--text-secondary)] hover:brightness-95"
                >
                  <span className="flex items-center gap-1.5">
                    <Lock className="w-3 h-3 text-[var(--pro-accent)]" />
                    {isZh ? 'CPU/内存 迷你趋势图' : 'CPU / RAM Trend Sparklines'}
                  </span>
                  <span className="text-[10px] font-semibold text-[var(--pro-accent)]">PRO</span>
                </button>
              )}

              {/* P5 GPU Metrics (auto-hidden when absent/unsupported — EC3) */}
              {snap.gpu && snap.gpu.state === 'ok' && snap.gpu.devices.length > 0 && (
                <div data-testid={`host-gpu-${host.id}`} className="macos-well rounded-[8px] p-2 space-y-1.5">
                  <div className="flex items-center justify-between text-[10.5px] font-semibold text-[var(--text-primary)]">
                    <span className="flex items-center gap-1">
                      <Zap className="w-3 h-3 text-[var(--status-ok)]" />
                      GPU ({snap.gpu.devices.length})
                    </span>
                    {!entitlements.gpuView && (
                      <button
                        type="button"
                        onClick={() => openSettings('license')}
                        className="text-[10px] text-[var(--pro-accent)] flex items-center gap-0.5"
                      >
                        <Lock className="w-2.5 h-2.5" /> PRO
                      </button>
                    )}
                  </div>
                  {entitlements.gpuView ? (
                    snap.gpu.devices.map((g) => {
                      const vramPct =
                        g.vram_total_mb > 0 ? Math.min(100, (g.vram_used_mb / g.vram_total_mb) * 100) : 0;
                      return (
                        <div key={g.index} className="text-[10.5px] tabular-nums space-y-1">
                          <div className="flex items-center justify-between gap-2">
                            <span className="truncate font-medium text-[var(--text-primary)]" title={g.name}>
                              #{g.index} {g.name}
                            </span>
                            <span className="shrink-0 text-[var(--text-secondary)]">
                              {formatPercent(g.util_percent, { decimals: 0 })} · {formatTemp(g.temp_c, state.preferences.temp_unit)} ·{' '}
                              {Math.round(g.power_w)}W
                              {g.power_limit_w > 0 ? `/${Math.round(g.power_limit_w)}W` : ''}
                            </span>
                          </div>
                          <div className="flex items-center gap-2">
                            <div className="flex-1 h-1.5 rounded-full bg-black/8 dark:bg-white/10 overflow-hidden">
                              <div
                                className="h-full rounded-full bg-[var(--status-ok)]"
                                style={{ width: `${vramPct}%` }}
                              />
                            </div>
                            <span className="text-[10px] text-[var(--text-muted)] shrink-0">
                              {formatVRAM(g.vram_used_mb, g.vram_total_mb, state.preferences.capacity_unit)}
                            </span>
                          </div>
                        </div>
                      );
                    })
                  ) : (
                    <div className="text-[10.5px] text-[var(--text-muted)]">
                      {isZh
                        ? `检测到 ${snap.gpu.devices.length} 张显卡（${snap.gpu.devices[0].name}），升级 Pro 解锁显存/温度/功耗详情`
                        : `${snap.gpu.devices.length} GPU(s) detected (${snap.gpu.devices[0].name}); upgrade to Pro for full GPU telemetry`}
                    </div>
                  )}
                </div>
              )}

              {/* P6 Docker Container View (with EC3 graceful degradation & EC4 permission isolation) */}
              {snap.docker && snap.docker.state !== 'disabled' && (
                <div data-testid={`host-docker-${host.id}`} className="macos-well rounded-[8px] p-2">
                  {snap.docker.state === 'permission_denied' ? (
                    <div className="flex items-start gap-1.5 text-[11px] text-[var(--status-warn)]">
                      <AlertTriangle className="w-3.5 h-3.5 shrink-0 mt-0.5" />
                      <div>
                        <div className="font-medium">{isZh ? 'Docker 权限不足' : 'Docker Permission Denied'}</div>
                        <div className="text-[10px] text-[var(--text-secondary)]">
                          {pickLocalized(lang, snap.docker.error_zh, snap.docker.error_en)}
                        </div>
                      </div>
                    </div>
                  ) : snap.docker.state === 'unsupported' ? (
                    <div className="text-[10.5px] text-[var(--text-muted)] flex items-center gap-1.5">
                      <Box className="w-3 h-3" />
                      <span>{isZh ? 'Docker：未检测到' : 'Docker: Not installed'}</span>
                    </div>
                  ) : snap.docker.state === 'daemon_stopped' ? (
                    <div className="text-[10.5px] text-[var(--status-warn)] flex items-center gap-1.5">
                      <Box className="w-3 h-3" />
                      <span>{pickLocalized(lang, snap.docker.error_zh, snap.docker.error_en)}</span>
                    </div>
                  ) : (
                    <>
                      <button
                        type="button"
                        data-testid={`docker-expand-${host.id}`}
                        onClick={() => setDockerOpen((v) => !v)}
                        className="w-full flex items-center justify-between text-[11px] cursor-pointer"
                      >
                        <span className="flex items-center gap-1.5 font-medium text-[var(--text-primary)]">
                          <Box className="w-3.5 h-3.5 text-[var(--status-accent)]" />
                          Docker
                        </span>
                        <span className="flex items-center gap-1.5 tabular-nums text-[10.5px]">
                          <span className="text-[var(--status-ok)]">
                            {snap.docker.running} {isZh ? '运行' : 'up'}
                          </span>
                          <span className="text-[var(--text-muted)]">
                            {snap.docker.stopped} {isZh ? '停止' : 'stopped'}
                          </span>
                          {snap.docker.abnormal > 0 && (
                            <span className="text-[var(--status-err)] font-semibold">
                              {snap.docker.abnormal} {isZh ? '异常' : 'abnormal'}
                            </span>
                          )}
                          {dockerOpen ? (
                            <ChevronDown className="w-3 h-3 text-[var(--text-muted)]" />
                          ) : (
                            <ChevronRight className="w-3 h-3 text-[var(--text-muted)]" />
                          )}
                        </span>
                      </button>

                      {dockerOpen && (
                        <div className="mt-2 space-y-1 border-t border-[var(--border-hairline)] pt-1.5">
                          {entitlements.dockerView ? (
                            snap.docker.containers.map((c) => (
                              <div
                                key={c.id}
                                className="flex items-center justify-between gap-2 text-[10.5px] py-0.5"
                              >
                                <div className="min-w-0 flex-1">
                                  <div className="flex items-center gap-1.5">
                                    <span
                                      className="w-1.5 h-1.5 rounded-full shrink-0"
                                      style={{
                                        backgroundColor: c.abnormal
                                          ? 'var(--status-err)'
                                          : c.state === 'running'
                                            ? 'var(--status-ok)'
                                            : 'var(--status-muted)',
                                      }}
                                    />
                                    <span className="font-medium text-[var(--text-primary)] truncate" title={c.name}>
                                      {c.name}
                                    </span>
                                    {c.abnormal && (
                                      <span className="text-[9.5px] px-1 rounded bg-[var(--status-err)]/15 text-[var(--status-err)]">
                                        {isZh ? '异常' : 'Abnormal'}
                                      </span>
                                    )}
                                  </div>
                                  <div className="text-[9.5px] text-[var(--text-muted)] truncate pl-3">
                                    {c.status}
                                  </div>
                                </div>
                                {/* T6 One-Click Watch Container */}
                                <button
                                  type="button"
                                  data-testid={`watch-container-${c.name}`}
                                  onClick={() => handleQuickWatchContainer(c.name)}
                                  title={isZh ? '加入任务监控' : 'Add to Task Monitor'}
                                  className="px-1.5 py-0.5 rounded bg-[var(--status-accent)]/12 text-[var(--status-accent)] hover:bg-[var(--status-accent)]/20 text-[10px] flex items-center gap-0.5 shrink-0"
                                >
                                  <PlusCircle className="w-3 h-3" />
                                  <span>{isZh ? '盯盘' : 'Watch'}</span>
                                </button>
                              </div>
                            ))
                          ) : (
                            <button
                              type="button"
                              onClick={() => openSettings('license')}
                              className="w-full text-left text-[10.5px] text-[var(--pro-accent)] flex items-center gap-1"
                            >
                              <Lock className="w-3 h-3" />
                              {isZh ? '升级 Pro 解锁容器明细与一键盯盘' : 'Upgrade to Pro to inspect containers'}
                            </button>
                          )}
                        </div>
                      )}
                    </>
                  )}
                </div>
              )}

              {/* Top Processes + T6 One-Click Add to Task Monitor */}
              {snap.processes.length > 0 && (
                <div className="macos-well rounded-[8px] p-2">
                  <button
                    type="button"
                    data-testid={`procs-expand-${host.id}`}
                    onClick={() => setProcsOpen((v) => !v)}
                    className="w-full flex items-center justify-between text-[11px] text-[var(--text-primary)] font-medium cursor-pointer"
                  >
                    <span>
                      {isZh ? `活跃进程 (${snap.processes.length})` : `Top Processes (${snap.processes.length})`}
                    </span>
                    {procsOpen ? (
                      <ChevronDown className="w-3 h-3 text-[var(--text-muted)]" />
                    ) : (
                      <ChevronRight className="w-3 h-3 text-[var(--text-muted)]" />
                    )}
                  </button>
                  {procsOpen && (
                    <div className="mt-1.5 pt-1.5 border-t border-[var(--border-hairline)] space-y-1">
                      {snap.processes.slice(0, 6).map((p) => (
                        <div
                          key={p.pid}
                          className="flex items-center justify-between gap-2 text-[10.5px] tabular-nums"
                        >
                          <div className="min-w-0 flex-1">
                            <span className="font-mono text-[var(--text-primary)] truncate block" title={p.args}>
                              {p.comm} <span className="text-[var(--text-muted)]">{p.args}</span>
                            </span>
                          </div>
                          <span className="text-[10px] text-[var(--text-secondary)] shrink-0">
                            {p.cpu_percent.toFixed(1)}%
                          </span>
                          <button
                            type="button"
                            data-testid={`watch-proc-${p.pid}`}
                            onClick={() => handleQuickWatchProcess(p.comm, p.args)}
                            title={isZh ? '加入任务监控' : 'Add to Task Monitor'}
                            className="px-1.5 py-0.5 rounded bg-[var(--status-accent)]/12 text-[var(--status-accent)] hover:bg-[var(--status-accent)]/20 text-[10px] shrink-0"
                          >
                            + {isZh ? '监控' : 'Watch'}
                          </button>
                        </div>
                      ))}
                    </div>
                  )}
                </div>
              )}
            </>
          ) : (
            <div className="text-[11.5px] text-[var(--text-muted)] py-2 text-center">
              {isZh ? '正在获取首次硬件指标…' : 'Fetching initial hardware metrics…'}
            </div>
          )}

          {/* Q1 Built-in Quick Actions + Q2 Custom Quick Actions */}
          <div className="flex flex-wrap items-center gap-1.5 pt-1">
            <button
              type="button"
              data-testid={`action-copy-ssh-${host.id}`}
              disabled={sshCmdBusy}
              onClick={() => handleCopySSH(false)}
              className="px-2 py-1 rounded-[6px] text-[11px] bg-[var(--bg-well)] hover:brightness-95 text-[var(--text-primary)] flex items-center gap-1"
            >
              <Copy className="w-3 h-3" />
              <span>{isZh ? '复制 SSH' : 'Copy SSH'}</span>
            </button>
            <button
              type="button"
              data-testid={`action-terminal-${host.id}`}
              disabled={sshCmdBusy}
              onClick={() => handleCopySSH(true)}
              className="px-2 py-1 rounded-[6px] text-[11px] bg-[var(--bg-well)] hover:brightness-95 text-[var(--text-primary)] flex items-center gap-1"
            >
              <Terminal className="w-3 h-3" />
              <span>{isZh ? '终端登录' : 'Terminal'}</span>
            </button>
            <button
              type="button"
              data-testid={`action-pause-${host.id}`}
              onClick={() => toggleHostPaused(host)}
              className="px-2 py-1 rounded-[6px] text-[11px] bg-[var(--bg-well)] hover:brightness-95 text-[var(--text-primary)] flex items-center gap-1"
            >
              {host.paused ? <Play className="w-3 h-3" /> : <Pause className="w-3 h-3" />}
              <span>{host.paused ? (isZh ? '恢复' : 'Resume') : isZh ? '暂停' : 'Pause'}</span>
            </button>
            <button
              type="button"
              data-testid={`action-mute-${host.id}`}
              onClick={() => toggleHostMuted(host)}
              className={`px-2 py-1 rounded-[6px] text-[11px] flex items-center gap-1 ${
                host.muted
                  ? 'bg-[var(--status-warn)]/15 text-[var(--status-warn)]'
                  : 'bg-[var(--bg-well)] text-[var(--text-primary)]'
              }`}
            >
              <BellOff className="w-3 h-3" />
              <span>{host.muted ? (isZh ? '已静音' : 'Muted') : isZh ? '静音' : 'Mute'}</span>
            </button>

            {hostActions.map((act) => (
              <button
                key={act.id}
                type="button"
                data-testid={`custom-action-${host.id}-${act.id}`}
                onClick={() => executeQuickAction(host, act, false)}
                className="px-2 py-1 rounded-[6px] text-[11px] bg-[var(--status-accent)]/12 text-[var(--status-accent)] hover:bg-[var(--status-accent)]/20 flex items-center gap-1 font-medium"
              >
                <Zap className="w-3 h-3" />
                <span className="truncate max-w-[120px]">{act.name}</span>
              </button>
            ))}
          </div>

          {/* Inline Custom Quick Action Output (Q2) */}
          {(() => {
            const res = state.actionOutputs[host.id];
            if (!res) return null;
            const actName = hostActions.find((a) => a.id === res.action_id)?.name ?? res.action_id;
            return (
              <div
                data-testid={`action-output-${host.id}-${res.action_id}`}
                className="macos-well rounded-[8px] p-2 text-[10.5px] font-mono space-y-1"
              >
                <div className="flex items-center justify-between text-[var(--text-muted)] font-sans">
                  <span>
                    {actName} · exit {res.exit_code} ({res.duration_ms}ms)
                  </span>
                  {res.truncated && (
                    <span className="text-[var(--status-warn)]">
                      {isZh ? '仅展示最新部分' : 'Truncated'}
                    </span>
                  )}
                </div>
                <pre className="whitespace-pre-wrap break-all max-h-24 overflow-y-auto text-[var(--text-primary)]">
                  {(res.stdout || res.stderr || '(no output)').trim()}
                </pre>
              </div>
            );
          })()}
        </div>
      )}
    </div>
  );
};
