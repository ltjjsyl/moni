import React from 'react';
import {
  Activity,
  AlertTriangle,
  Bell,
  BellOff,
  Clock,
  Pause,
  RefreshCw,
  Server,
  Settings,
  WifiOff,
} from 'lucide-react';
import { useMoniStore } from '../store/useMoniStore';
import { formatRelativeTime } from '../lib/format';
import { isNativeWebViewMode } from '../lib/mode';
import { HostsTab } from './HostsTab';
import { TasksTab } from './TasksTab';
import { AlertsTab } from './AlertsTab';

export const Popover: React.FC = () => {
  const {
    state,
    setActiveTab,
    triggerRefresh,
    toggleGlobalDnd,
    openSettings,
    sendLifecycle,
  } = useMoniStore();

  const nativeMode = isNativeWebViewMode();
  if (!nativeMode && !state.popoverOpen) return null;

  const lang = state.preferences.language;
  const isZh = lang === 'zh-CN';

  let onlineCount = 0;
  let offlineCount = 0;
  for (const h of state.hosts) {
    if (!h.enabled) continue;
    const st = state.runtime[h.id]?.status;
    if (st === 'online' || st === 'cached') onlineCount++;
    else if (st === 'auth_failed' || st === 'timeout' || st === 'unreachable') offlineCount++;
  }

  let runningTasks = 0;
  for (const t of state.tasks) {
    if (state.taskRuntime[t.id]?.state === 'running') runningTasks++;
  }

  const isDnd = state.alertRules.dnd_enabled;
  const lastRefresh = state.menubarSummary.last_refresh_at ?? state.system.last_refresh_at;

  return (
    <section
      data-testid="moni-popover"
      aria-label="Moni Monitoring Panel"
      className={
        nativeMode
          ? 'w-full h-screen flex flex-col bg-[var(--bg-popover)] text-[var(--text-primary)]'
          : 'macos-glass-popover fixed top-[36px] right-4 z-30 w-[408px] max-w-[calc(100vw-24px)] max-h-[min(620px,calc(100vh-52px))] rounded-[12px] flex flex-col overflow-hidden text-[var(--text-primary)]'
      }
    >
      {/* P1 Top Global Bar */}
      <div
        data-testid="popover-topbar"
        className="px-3 py-2.5 border-b border-[var(--border-hairline)] flex items-center justify-between gap-2 shrink-0"
      >
        <div className="flex items-center gap-2.5 text-[11.5px] tabular-nums min-w-0">
          <span
            data-testid="topbar-host-counts"
            className="flex items-center gap-1 font-medium"
            title={isZh ? '在线 / 离线主机数' : 'Online / Offline hosts'}
          >
            <span className="w-2 h-2 rounded-full bg-[var(--status-ok)]" />
            <span>{onlineCount}</span>
            {offlineCount > 0 && (
              <>
                <span className="text-[var(--text-muted)]">/</span>
                <span className="text-[var(--status-err)] font-semibold">{offlineCount}</span>
              </>
            )}
          </span>

          <span
            data-testid="topbar-running-tasks"
            className="flex items-center gap-1 text-[var(--text-secondary)]"
            title={isZh ? '运行中任务数' : 'Running tasks'}
          >
            <Activity className="w-3.5 h-3.5 text-[var(--status-accent)]" />
            <span>
              {runningTasks} {isZh ? '任务' : 'tasks'}
            </span>
          </span>

          {lastRefresh && (
            <span
              data-testid="topbar-last-refresh"
              className="text-[10.5px] text-[var(--text-muted)] truncate"
            >
              {formatRelativeTime(lastRefresh, lang)}
            </span>
          )}
        </div>

        <div className="flex items-center gap-1 shrink-0">
          <button
            type="button"
            data-testid="topbar-refresh-btn"
            onClick={() => triggerRefresh()}
            title={isZh ? '立即刷新全部主机' : 'Refresh all hosts now'}
            className="p-1.5 rounded-[7px] hover:bg-black/8 dark:hover:bg-white/10 text-[var(--text-secondary)] hover:text-[var(--text-primary)]"
          >
            <RefreshCw className={`w-3.5 h-3.5 ${state.refreshing ? 'animate-spin' : ''}`} />
          </button>

          <button
            type="button"
            data-testid="topbar-dnd-btn"
            onClick={toggleGlobalDnd}
            title={isDnd ? (isZh ? '已开启全局勿扰' : 'DND Active') : isZh ? '全局勿扰开关' : 'Toggle Do Not Disturb'}
            className={`p-1.5 rounded-[7px] transition ${
              isDnd
                ? 'bg-[var(--status-warn)]/18 text-[var(--status-warn)]'
                : 'hover:bg-black/8 dark:hover:bg-white/10 text-[var(--text-secondary)]'
            }`}
          >
            {isDnd ? <BellOff className="w-3.5 h-3.5" /> : <Bell className="w-3.5 h-3.5" />}
          </button>

          <button
            type="button"
            data-testid="topbar-settings-btn"
            onClick={() => openSettings('general')}
            title={isZh ? '偏好设置' : 'Preferences'}
            className="p-1.5 rounded-[7px] hover:bg-black/8 dark:hover:bg-white/10 text-[var(--text-secondary)] hover:text-[var(--text-primary)]"
          >
            <Settings className="w-3.5 h-3.5" />
          </button>
        </div>
      </div>

      {/* EC1 / EC2 / Pause System Lifecycle Banners */}
      {state.system.local_offline && (
        <div
          data-testid="banner-local-offline"
          className="px-3 py-1.5 bg-[var(--status-warn)]/15 border-b border-[var(--status-warn)]/30 text-[11px] text-[var(--status-warn)] flex items-center justify-between gap-2 shrink-0"
        >
          <span className="flex items-center gap-1.5 font-medium">
            <WifiOff className="w-3.5 h-3.5 shrink-0" />
            {isZh ? '本机离线/网络切换中，已暂停离线告警' : 'Local offline / switching — offline alerts paused'}
          </span>
        </div>
      )}

      {(state.system.sleeping || state.system.in_wake_grace) && (
        <div
          data-testid="banner-sleep-grace"
          className="px-3 py-1.5 bg-[var(--status-accent)]/12 border-b border-[var(--status-accent)]/25 text-[11px] text-[var(--status-accent)] flex items-center gap-1.5 shrink-0"
        >
          <Clock className="w-3.5 h-3.5 shrink-0" />
          <span>
            {state.system.sleeping
              ? isZh
                ? '系统休眠中，已暂停监控与告警'
                : 'System sleeping — probing paused'
              : isZh
                ? `唤醒宽限期（剩余 ${state.system.wake_grace_remaining_sec ?? 0} 秒），暂不误报离线`
                : `Wake grace period (${state.system.wake_grace_remaining_sec ?? 0}s left)`}
          </span>
        </div>
      )}

      {state.system.global_paused && (
        <div
          data-testid="banner-global-paused"
          className="px-3 py-1.5 bg-[var(--bg-well)] border-b border-[var(--border-hairline)] text-[11px] text-[var(--text-secondary)] flex items-center justify-between shrink-0"
        >
          <span className="flex items-center gap-1.5">
            <Pause className="w-3.5 h-3.5" />
            {isZh ? '全局轮询已暂停' : 'Global polling paused'}
          </span>
          <button
            type="button"
            onClick={() => sendLifecycle('resume')}
            className="text-[var(--status-accent)] font-medium hover:underline"
          >
            {isZh ? '立即恢复' : 'Resume'}
          </button>
        </div>
      )}

      {/* Segmented Navigation Tabs */}
      <div className="px-3 py-2 border-b border-[var(--border-hairline)] shrink-0">
        <div className="grid grid-cols-3 gap-1 p-0.5 rounded-[8px] bg-[var(--bg-well)] text-[11.5px] font-medium">
          <button
            type="button"
            data-testid="tab-hosts"
            onClick={() => setActiveTab('hosts')}
            className={`py-1 rounded-[6px] flex items-center justify-center gap-1 transition ${
              state.activeTab === 'hosts'
                ? 'bg-[var(--bg-card)] shadow-xs text-[var(--text-primary)]'
                : 'text-[var(--text-secondary)] hover:text-[var(--text-primary)]'
            }`}
          >
            <Server className="w-3.5 h-3.5" />
            <span>
              {isZh ? '主机' : 'Hosts'} ({state.hosts.length})
            </span>
          </button>

          <button
            type="button"
            data-testid="tab-tasks"
            onClick={() => setActiveTab('tasks')}
            className={`py-1 rounded-[6px] flex items-center justify-center gap-1 transition ${
              state.activeTab === 'tasks'
                ? 'bg-[var(--bg-card)] shadow-xs text-[var(--text-primary)]'
                : 'text-[var(--text-secondary)] hover:text-[var(--text-primary)]'
            }`}
          >
            <Activity className="w-3.5 h-3.5" />
            <span>
              {isZh ? '任务' : 'Tasks'} ({state.tasks.length})
            </span>
          </button>

          <button
            type="button"
            data-testid="tab-alerts"
            onClick={() => setActiveTab('alerts')}
            className={`py-1 rounded-[6px] flex items-center justify-center gap-1 transition ${
              state.activeTab === 'alerts'
                ? 'bg-[var(--bg-card)] shadow-xs text-[var(--text-primary)]'
                : 'text-[var(--text-secondary)] hover:text-[var(--text-primary)]'
            }`}
          >
            <AlertTriangle className="w-3.5 h-3.5" />
            <span>{isZh ? '告警' : 'Alerts'}</span>
            {state.alertsUnread > 0 && (
              <span
                data-testid="tab-alerts-unread"
                className="px-1.5 py-0.2 rounded-full bg-[var(--status-err)] text-white text-[9.5px] tabular-nums"
              >
                {state.alertsUnread}
              </span>
            )}
          </button>
        </div>
      </div>

      {/* Scrollable Body (EC7 bounded max-height internal scrolling) */}
      <div
        data-testid="popover-scroll-body"
        className="flex-1 overflow-y-auto macos-scroll p-3"
      >
        {state.activeTab === 'hosts' && <HostsTab />}
        {state.activeTab === 'tasks' && <TasksTab />}
        {state.activeTab === 'alerts' && <AlertsTab />}
      </div>

      {/* Inline Transient Status Bar */}
      {state.statusMessage && (
        <div
          data-testid="popover-status-message"
          className={`px-3 py-1.5 text-[11px] border-t border-[var(--border-hairline)] shrink-0 ${
            state.statusMessage.tone === 'error'
              ? 'bg-[var(--status-err)]/12 text-[var(--status-err)]'
              : state.statusMessage.tone === 'success'
                ? 'bg-[var(--status-ok)]/12 text-[var(--status-ok)]'
                : 'bg-[var(--bg-well)] text-[var(--text-secondary)]'
          }`}
        >
          {state.statusMessage.text}
        </div>
      )}
    </section>
  );
};
