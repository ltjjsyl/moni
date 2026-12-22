import React, { useEffect, useRef, useState } from 'react';
import {
  Activity,
  BellOff,
  Pause,
  Play,
  Power,
  RefreshCw,
  Settings,
  Wifi,
  WifiOff,
  Battery,
} from 'lucide-react';
import { useMoniStore } from '../store/useMoniStore';
import { computeGlobalBadgeStatus, formatMenuBarLabel } from '../lib/format';
import type { GlobalBadgeStatus } from '../types/api';

function badgeDotColor(badge: GlobalBadgeStatus): string {
  switch (badge) {
    case 'error_offline':
      return 'var(--status-err)';
    case 'warning':
      return 'var(--status-warn)';
    case 'tasks_running':
      return 'var(--status-accent)';
    case 'paused_muted':
      return 'var(--status-muted)';
    default:
      return 'var(--status-ok)';
  }
}

export const MenuBar: React.FC = () => {
  const {
    state,
    setPopoverOpen,
    triggerRefresh,
    toggleGlobalDnd,
    openSettings,
    sendLifecycle,
  } = useMoniStore();

  const [menuOpen, setMenuOpen] = useState(false);
  const [rotateIdx, setRotateIdx] = useState(0);
  const [clock, setClock] = useState(() =>
    new Date().toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }),
  );
  const menuRef = useRef<HTMLDivElement>(null);

  const lang = state.preferences.language;
  const isZh = lang === 'zh-CN';

  useEffect(() => {
    const id = setInterval(() => {
      setClock(new Date().toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }));
    }, 15000);
    return () => clearInterval(id);
  }, []);

  useEffect(() => {
    if (!state.preferences.menu_bar_rotate || state.hosts.length <= 1) return;
    const sec = Math.max(3, state.preferences.menu_bar_rotate_sec || 5);
    const id = setInterval(() => setRotateIdx((i) => i + 1), sec * 1000);
    return () => clearInterval(id);
  }, [state.preferences.menu_bar_rotate, state.preferences.menu_bar_rotate_sec, state.hosts.length]);

  useEffect(() => {
    if (!menuOpen) return;
    const close = (e: MouseEvent) => {
      if (menuRef.current && !menuRef.current.contains(e.target as Node)) {
        setMenuOpen(false);
      }
    };
    window.addEventListener('mousedown', close);
    return () => window.removeEventListener('mousedown', close);
  }, [menuOpen]);

  const runningTasksCount = state.tasks.filter(
    (t) => state.taskRuntime[t.id]?.state === 'running',
  ).length;
  const badge = computeGlobalBadgeStatus(
    state.menubarSummary,
    state.hosts,
    state.runtime,
    state.system,
    state.alertRules,
    runningTasksCount,
  );
  const label = formatMenuBarLabel(
    state.menubarSummary,
    state.hosts,
    state.runtime,
    state.preferences,
    rotateIdx,
    lang,
  );
  const isPaused = state.system.global_paused || state.system.sleeping;
  const isDnd = state.alertRules.dnd_enabled;

  return (
    <header
      data-testid="macos-menubar"
      className="macos-glass-menubar fixed top-0 left-0 right-0 z-40 h-[28px] px-3 flex items-center justify-between select-none text-[12px]"
    >
      {/* Left macOS menu bar items */}
      <div className="flex items-center gap-2.5 font-medium text-[var(--text-primary)]">
        <span className="w-4 h-4 rounded-[4px] bg-[var(--text-primary)] text-[var(--bg-popover)] flex items-center justify-center">
          <Activity className="w-3 h-3 stroke-[2.5]" />
        </span>
        <span className="font-semibold tracking-tight">Moni</span>
        <span className="text-[11px] text-[var(--text-secondary)] hidden sm:inline">
          {isZh ? '轻量远端监控' : 'Remote Monitor'}
        </span>
      </div>

      {/* Right macOS status area */}
      <div className="flex items-center gap-2 relative">
        {/* Moni Status Item (M1–M4) */}
        <button
          type="button"
          data-testid="menubar-status-item"
          data-badge-status={badge}
          onClick={() => {
            setMenuOpen(false);
            setPopoverOpen(!state.popoverOpen);
          }}
          onContextMenu={(e) => {
            e.preventDefault();
            setPopoverOpen(false);
            setMenuOpen((v) => !v);
          }}
          title={
            isZh
              ? '左键展开面板 · 右键快捷菜单'
              : 'Left-click to toggle panel · Right-click for quick menu'
          }
          className={`h-[22px] px-2 rounded-[5px] flex items-center gap-1.5 transition-colors cursor-pointer ${
            state.popoverOpen || menuOpen
              ? 'bg-[var(--status-accent)]/18 text-[var(--text-primary)]'
              : 'hover:bg-black/8 dark:hover:bg-white/10 text-[var(--text-primary)]'
          }`}
        >
          <span className="relative flex items-center justify-center">
            <Activity className="w-3.5 h-3.5 stroke-[2.2]" />
            <span
              data-testid="menubar-badge-dot"
              className={`absolute -top-0.5 -right-1 w-2 h-2 rounded-full ring-1 ring-white/80 dark:ring-black/70 ${
                badge === 'tasks_running' ? 'animate-pulse' : ''
              }`}
              style={{ backgroundColor: badgeDotColor(badge) }}
            />
          </span>
          {label && (
            <span
              data-testid="menubar-label"
              className="tabular-nums font-medium text-[11.5px] leading-none tracking-tight"
            >
              {label}
            </span>
          )}
          {isDnd && <BellOff className="w-3 h-3 text-[var(--text-muted)]" />}
        </button>

        {/* System decorative indicators */}
        <div className="hidden sm:flex items-center gap-2 text-[var(--text-secondary)] pl-1">
          {state.system.local_offline ? (
            <WifiOff className="w-3.5 h-3.5 text-[var(--status-warn)]" />
          ) : (
            <Wifi className="w-3.5 h-3.5" />
          )}
          <Battery
            className={`w-3.5 h-3.5 ${state.system.on_battery ? 'text-[var(--status-warn)]' : ''}`}
          />
          <span className="tabular-nums text-[11.5px] text-[var(--text-primary)]">{clock}</span>
        </div>

        {/* M4 Right-Click 5-Item Quick Menu */}
        {menuOpen && (
          <div
            ref={menuRef}
            data-testid="menubar-context-menu"
            role="menu"
            className="macos-glass-menu absolute top-[28px] right-0 w-52 rounded-[10px] p-1.5 z-50 text-[12.5px] text-[var(--text-primary)]"
          >
            <button
              type="button"
              role="menuitem"
              data-testid="ctx-refresh"
              onClick={() => {
                setMenuOpen(false);
                triggerRefresh();
              }}
              className="w-full px-2.5 py-1.5 rounded-[6px] flex items-center gap-2 hover:bg-[var(--status-accent)] hover:text-white transition-colors text-left"
            >
              <RefreshCw className="w-3.5 h-3.5" />
              <span>{isZh ? '立即刷新' : 'Refresh Now'}</span>
            </button>

            <button
              type="button"
              role="menuitem"
              data-testid="ctx-pause-toggle"
              onClick={() => {
                setMenuOpen(false);
                sendLifecycle(isPaused ? 'resume' : 'pause_1h');
              }}
              className="w-full px-2.5 py-1.5 rounded-[6px] flex items-center gap-2 hover:bg-[var(--status-accent)] hover:text-white transition-colors text-left"
            >
              {isPaused ? <Play className="w-3.5 h-3.5" /> : <Pause className="w-3.5 h-3.5" />}
              <span>
                {isPaused
                  ? isZh
                    ? '恢复轮询'
                    : 'Resume Polling'
                  : isZh
                    ? '暂停轮询 1 小时'
                    : 'Pause Polling (1h)'}
              </span>
            </button>

            <button
              type="button"
              role="menuitem"
              data-testid="ctx-mute-toggle"
              onClick={() => {
                setMenuOpen(false);
                toggleGlobalDnd();
              }}
              className="w-full px-2.5 py-1.5 rounded-[6px] flex items-center gap-2 hover:bg-[var(--status-accent)] hover:text-white transition-colors text-left"
            >
              <BellOff className="w-3.5 h-3.5" />
              <span>
                {isDnd
                  ? isZh
                    ? '取消静音通知'
                    : 'Unmute Notifications'
                  : isZh
                    ? '静音通知'
                    : 'Mute Notifications'}
              </span>
            </button>

            <div className="my-1 border-t border-[var(--border-hairline)]" />

            <button
              type="button"
              role="menuitem"
              data-testid="ctx-preferences"
              onClick={() => {
                setMenuOpen(false);
                openSettings('general');
              }}
              className="w-full px-2.5 py-1.5 rounded-[6px] flex items-center gap-2 hover:bg-[var(--status-accent)] hover:text-white transition-colors text-left"
            >
              <Settings className="w-3.5 h-3.5" />
              <span>{isZh ? '偏好设置…' : 'Preferences…'}</span>
            </button>

            <div className="my-1 border-t border-[var(--border-hairline)]" />

            <button
              type="button"
              role="menuitem"
              data-testid="ctx-quit"
              onClick={() => {
                setMenuOpen(false);
                sendLifecycle('quit');
              }}
              className="w-full px-2.5 py-1.5 rounded-[6px] flex items-center gap-2 hover:bg-[var(--status-err)] hover:text-white transition-colors text-left"
            >
              <Power className="w-3.5 h-3.5" />
              <span>{isZh ? '退出 Moni' : 'Quit Moni'}</span>
            </button>
          </div>
        )}
      </div>
    </header>
  );
};
