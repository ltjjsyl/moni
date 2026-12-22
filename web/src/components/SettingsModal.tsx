import React, { useState } from 'react';
import {
  Activity,
  Bell,
  Copy,
  Crown,
  Download,
  FileJson,
  Plus,
  Server,
  Settings as SettingsIcon,
  ShieldCheck,
  Sparkles,
  Trash2,
  Upload,
  X,
} from 'lucide-react';
import type {
  ActionScopeType,
  AuthMethod,
  CapacityUnit,
  DiagnosticsResponse,
  HostConfig,
  HostKind,
  Language,
  MenuBarMetric,
  MenuBarMode,
  RefreshPreset,
  TempUnit,
  ThemeMode,
} from '../types/api';
import { useMoniStore, type SettingsTabId } from '../store/useMoniStore';
import { api } from '../lib/api';
import { LICENSE_COMPARISON_ROWS } from '../lib/entitlements';

export const SettingsModal: React.FC = () => {
  const {
    state,
    entitlements,
    dispatch,
    closeSettings,
    openOnboarding,
    updatePreferences,
    updateAlertRules,
    saveHost,
    deleteHost,
    duplicateHost,
    toggleHostEnabled,
    saveAction,
    deleteAction,
    sendLifecycle,
    showStatusMessage,
    handleApiError,
    refreshState,
  } = useMoniStore();

  // Host form state
  const [editingHostId, setEditingHostId] = useState<string | null>(null);
  const [hAlias, setHAlias] = useState('');
  const [hKind, setHKind] = useState<HostKind>('ssh');
  const [hHost, setHHost] = useState('127.0.0.1');
  const [hPort, setHPort] = useState(22);
  const [hUser, setHUser] = useState('deploy');
  const [hAuth, setHAuth] = useState<AuthMethod>('auto');
  const [hKeyPath, setHKeyPath] = useState('');
  const [hPassword, setHPassword] = useState('');
  const [hTags, setHTags] = useState('云端');
  const [hInterval, setHInterval] = useState(0);

  // Quick Action form state
  const [aName, setAName] = useState('');
  const [aCmd, setACmd] = useState('');
  const [aScope, setAScope] = useState<ActionScopeType>('all');
  const [aTarget, setATarget] = useState('');
  const [aReadOnly, setAReadOnly] = useState(false);
  const [aConfirm, setAConfirm] = useState(true);

  // Webhook secret (write-only)
  const [webhookSecret, setWebhookSecret] = useState('');
  const [webhookTesting, setWebhookTesting] = useState(false);

  // Diagnostics & Portability
  const [diagBundle, setDiagBundle] = useState<DiagnosticsResponse | null>(null);
  const [importText, setImportText] = useState('');
  const [importMode, setImportMode] = useState<'merge' | 'replace'>('merge');

  // License key input
  const [licenseKeyInput, setLicenseKeyInput] = useState('');

  if (!state.settingsOpen) return null;

  const lang = state.preferences.language;
  const isZh = lang === 'zh-CN';
  const activeTab = state.settingsTab;
  const setTab = (t: SettingsTabId) => dispatch({ type: 'OPEN_SETTINGS', payload: t });

  const startEditHost = (h: HostConfig) => {
    setEditingHostId(h.id);
    setHAlias(h.alias);
    setHKind(h.kind);
    setHHost(h.hostname);
    setHPort(h.port);
    setHUser(h.username);
    setHAuth(h.auth_method);
    setHKeyPath(h.key_path);
    setHPassword('');
    setHTags(h.tags.join(', '));
    setHInterval(h.refresh_interval_sec);
  };

  const resetHostForm = () => {
    setEditingHostId(null);
    setHAlias('');
    setHKind('ssh');
    setHHost('127.0.0.1');
    setHPort(22);
    setHUser('deploy');
    setHAuth('auto');
    setHKeyPath('');
    setHPassword('');
    setHTags('云端');
    setHInterval(0);
  };

  const submitHost = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!hAlias.trim()) return;
    const saved = await saveHost(
      {
        alias: hAlias.trim(),
        kind: hKind,
        hostname: hKind === 'local' ? '127.0.0.1' : hHost.trim(),
        port: hKind === 'local' ? 0 : Number(hPort) || 22,
        username: hUser.trim(),
        auth_method: hAuth,
        key_path: hKeyPath.trim(),
        password: hPassword || undefined,
        tags: hTags
          .split(/[,，]/)
          .map((s) => s.trim())
          .filter(Boolean),
        refresh_interval_sec: Math.max(0, Number(hInterval) || 0),
      },
      editingHostId ?? undefined,
    );
    if (saved) {
      resetHostForm();
      showStatusMessage(isZh ? '主机配置已保存' : 'Host configuration saved', 'success');
    }
  };

  const submitAction = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!aName.trim() || !aCmd.trim()) return;
    const saved = await saveAction({
      name: aName.trim(),
      command: aCmd.trim(),
      scope_type: aScope,
      scope_target: aScope === 'all' ? '' : aTarget.trim(),
      is_read_only: aReadOnly,
      require_confirmation: aConfirm,
      show_output: true,
      timeout_sec: 15,
    });
    if (saved) {
      setAName('');
      setACmd('');
      setATarget('');
      showStatusMessage(isZh ? '快捷命令已添加' : 'Quick action added', 'success');
    }
  };

  const handleExportConfig = async () => {
    try {
      const exp = await api.exportConfig();
      const json = JSON.stringify(exp, null, 2);
      const blob = new Blob([json], { type: 'application/json' });
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = 'moni-config-redacted.json';
      a.click();
      URL.revokeObjectURL(url);
      showStatusMessage(
        isZh ? '已导出脱敏配置文件（不含任何密码或密钥）' : 'Exported redacted config JSON (zero secrets)',
        'success',
      );
    } catch (err) {
      handleApiError(err);
    }
  };

  const handleImportConfig = async () => {
    if (!importText.trim()) return;
    try {
      const parsed = JSON.parse(importText);
      await api.importConfig(parsed, importMode);
      await refreshState();
      setImportText('');
      showStatusMessage(isZh ? '配置导入成功' : 'Configuration imported', 'success');
    } catch (err) {
      handleApiError(err);
    }
  };

  const handleLoadDiagnostics = async () => {
    try {
      const bundle = await api.getDiagnostics();
      setDiagBundle(bundle);
    } catch (err) {
      handleApiError(err);
    }
  };

  const handleTestWebhook = async () => {
    setWebhookTesting(true);
    try {
      const res = await api.testWebhook();
      showStatusMessage(
        res.ok
          ? isZh ? 'Webhook 测试推送成功' : 'Webhook test succeeded'
          : res.message || (isZh ? 'Webhook 推送失败' : 'Webhook failed'),
        res.ok ? 'success' : 'error',
      );
    } catch (err) {
      handleApiError(err);
    } finally {
      setWebhookTesting(false);
    }
  };

  const navItems: { id: SettingsTabId; zh: string; en: string; Icon: React.FC<{ className?: string }> }[] = [
    { id: 'general', zh: '通用与菜单栏', en: 'General', Icon: SettingsIcon },
    { id: 'hosts', zh: '主机与快捷命令', en: 'Hosts & Actions', Icon: Server },
    { id: 'refresh', zh: '刷新与省电', en: 'Refresh & Power', Icon: Activity },
    { id: 'alerts', zh: '告警与推送', en: 'Alerts & Webhook', Icon: Bell },
    { id: 'diagnostics', zh: '诊断与导出', en: 'Diagnostics', Icon: ShieldCheck },
    { id: 'license', zh: '版本与 Pro 权益', en: 'License & Pro', Icon: Crown },
  ];

  return (
    <div
      data-testid="settings-modal"
      className="fixed inset-0 z-50 bg-black/45 backdrop-blur-xs flex items-center justify-center p-4"
    >
      <div className="macos-glass-popover w-full max-w-[740px] h-[min(600px,86vh)] rounded-[16px] flex overflow-hidden text-[12px]">
        {/* Sidebar */}
        <aside className="w-[180px] shrink-0 border-r border-[var(--border-hairline)] bg-[var(--bg-well)] p-3 flex flex-col justify-between">
          <div className="space-y-1">
            <div className="px-2 pb-2 text-[13px] font-semibold text-[var(--text-primary)]">
              {isZh ? '偏好设置' : 'Preferences'}
            </div>
            {navItems.map(({ id, zh, en, Icon }) => (
              <button
                key={id}
                type="button"
                data-testid={`settings-nav-${id}`}
                onClick={() => setTab(id)}
                className={`w-full px-2.5 py-1.5 rounded-[8px] flex items-center gap-2 text-left transition ${
                  activeTab === id
                    ? 'bg-[var(--status-accent)] text-white font-medium'
                    : 'text-[var(--text-secondary)] hover:bg-black/5 dark:hover:bg-white/8 hover:text-[var(--text-primary)]'
                }`}
              >
                <Icon className="w-3.5 h-3.5 shrink-0" />
                <span className="truncate">{isZh ? zh : en}</span>
              </button>
            ))}
          </div>

          <button
            type="button"
            onClick={() => {
              closeSettings();
              openOnboarding();
            }}
            className="w-full px-2.5 py-1.5 rounded-[8px] text-[11px] bg-[var(--status-accent)]/12 text-[var(--status-accent)] font-medium flex items-center gap-1.5 justify-center"
          >
            <Sparkles className="w-3.5 h-3.5" />
            <span>{isZh ? '首次引导向导' : 'Setup Wizard'}</span>
          </button>
        </aside>

        {/* Main Content */}
        <div className="flex-1 flex flex-col min-w-0">
          <div className="px-5 py-3 border-b border-[var(--border-hairline)] flex items-center justify-between shrink-0">
            <h2 className="text-[14px] font-semibold text-[var(--text-primary)]">
              {isZh
                ? navItems.find((n) => n.id === activeTab)?.zh
                : navItems.find((n) => n.id === activeTab)?.en}
            </h2>
            <button
              type="button"
              data-testid="settings-close-btn"
              onClick={closeSettings}
              className="p-1 rounded-md hover:bg-black/10 dark:hover:bg-white/10 text-[var(--text-muted)]"
            >
              <X className="w-4 h-4" />
            </button>
          </div>

          <div className="flex-1 overflow-y-auto macos-scroll p-5 space-y-4">
            {/* TAB 1: GENERAL & MENU BAR */}
            {activeTab === 'general' && (
              <div className="space-y-4" data-testid="settings-tab-general">
                <div className="macos-card p-3.5 space-y-3">
                  <div className="font-semibold text-[var(--text-primary)]">
                    {isZh ? '菜单栏显示与刘海屏适配 (M1 / M3 / M5)' : 'Menu Bar & Notch Fit (M1 / M3 / M5)'}
                  </div>
                  <div className="grid grid-cols-2 gap-3">
                    <label className="space-y-1">
                      <span className="text-[11px] text-[var(--text-muted)]">
                        {isZh ? '显示模式' : 'Display Mode'}
                      </span>
                      <select
                        data-testid="pref-menubar-mode"
                        value={state.preferences.menu_bar_mode}
                        onChange={(e) =>
                          updatePreferences({ menu_bar_mode: e.target.value as MenuBarMode })
                        }
                        className="w-full px-2.5 py-1.5 rounded-[7px] macos-well"
                      >
                        <option value="icon_only">{isZh ? '仅图标' : 'Icon Only'}</option>
                        <option value="icon_metric">{isZh ? '图标 + 核心指标' : 'Icon + Metric'}</option>
                        <option value="icon_running_tasks">{isZh ? '图标 + 运行中任务数' : 'Icon + Running Tasks'}</option>
                      </select>
                    </label>
                    <label className="space-y-1">
                      <span className="text-[11px] text-[var(--text-muted)]">
                        {isZh ? '核心指标来源' : 'Metric Source'}
                      </span>
                      <select
                        data-testid="pref-menubar-metric"
                        value={state.preferences.menu_bar_metric}
                        onChange={(e) =>
                          updatePreferences({ menu_bar_metric: e.target.value as MenuBarMetric })
                        }
                        className="w-full px-2.5 py-1.5 rounded-[7px] macos-well"
                      >
                        <option value="max_cpu">{isZh ? '最高 CPU%' : 'Highest CPU%'}</option>
                        <option value="max_load">{isZh ? '最高系统负载' : 'Highest Load'}</option>
                        <option value="pinned_host">{isZh ? '置顶主机 CPU%' : 'Pinned Host CPU%'}</option>
                      </select>
                    </label>
                  </div>

                  <div className="grid grid-cols-2 gap-2 pt-1">
                    <label className="flex items-center gap-2">
                      <input
                        type="checkbox"
                        checked={state.preferences.menu_bar_compact}
                        onChange={(e) => updatePreferences({ menu_bar_compact: e.target.checked })}
                      />
                      <span>{isZh ? '紧凑/刘海屏缩写格式' : 'Compact / Notch format'}</span>
                    </label>
                    <label className="flex items-center gap-2">
                      <input
                        type="checkbox"
                        checked={state.preferences.menu_bar_show_unit}
                        onChange={(e) => updatePreferences({ menu_bar_show_unit: e.target.checked })}
                      />
                      <span>{isZh ? '显示 % 百分比文字' : 'Show % unit'}</span>
                    </label>
                    <label className="flex items-center gap-2">
                      <input
                        type="checkbox"
                        checked={state.preferences.menu_bar_rotate}
                        onChange={(e) => updatePreferences({ menu_bar_rotate: e.target.checked })}
                      />
                      <span>{isZh ? '多主机摘要轮播' : 'Rotate host summary'}</span>
                    </label>
                    <label className="flex items-center gap-2">
                      <input
                        type="checkbox"
                        data-testid="pref-hide-dock"
                        checked={state.preferences.hide_dock_icon}
                        onChange={(e) => updatePreferences({ hide_dock_icon: e.target.checked })}
                      />
                      <span>{isZh ? '在 Dock 栏隐藏图标' : 'Hide Dock icon'}</span>
                    </label>
                  </div>
                </div>

                <div className="macos-card p-3.5 space-y-3">
                  <div className="font-semibold text-[var(--text-primary)]">
                    {isZh ? '外观、语言与单位 (§2.7)' : 'Appearance, Language & Units'}
                  </div>
                  <div className="grid grid-cols-2 gap-3">
                    <label className="space-y-1">
                      <span className="text-[11px] text-[var(--text-muted)]">
                        {isZh ? '外观模式' : 'Theme'}
                      </span>
                      <select
                        data-testid="pref-theme"
                        value={state.preferences.theme}
                        onChange={(e) => updatePreferences({ theme: e.target.value as ThemeMode })}
                        className="w-full px-2.5 py-1.5 rounded-[7px] macos-well"
                      >
                        <option value="system">{isZh ? '跟随系统' : 'System'}</option>
                        <option value="light">{isZh ? '浅色' : 'Light'}</option>
                        <option value="dark">{isZh ? '深色' : 'Dark'}</option>
                      </select>
                    </label>
                    <label className="space-y-1">
                      <span className="text-[11px] text-[var(--text-muted)]">
                        {isZh ? '界面语言' : 'Language'}
                      </span>
                      <select
                        data-testid="pref-language"
                        value={state.preferences.language}
                        onChange={(e) => updatePreferences({ language: e.target.value as Language })}
                        className="w-full px-2.5 py-1.5 rounded-[7px] macos-well"
                      >
                        <option value="zh-CN">简体中文</option>
                        <option value="en-US">English</option>
                      </select>
                    </label>
                    <label className="space-y-1">
                      <span className="text-[11px] text-[var(--text-muted)]">
                        {isZh ? '温度单位' : 'Temperature Unit'}
                      </span>
                      <select
                        data-testid="pref-temp-unit"
                        value={state.preferences.temp_unit}
                        onChange={(e) => updatePreferences({ temp_unit: e.target.value as TempUnit })}
                        className="w-full px-2.5 py-1.5 rounded-[7px] macos-well"
                      >
                        <option value="C">℃ (Celsius)</option>
                        <option value="F">℉ (Fahrenheit)</option>
                      </select>
                    </label>
                    <label className="space-y-1">
                      <span className="text-[11px] text-[var(--text-muted)]">
                        {isZh ? '容量单位' : 'Capacity Unit'}
                      </span>
                      <select
                        data-testid="pref-capacity-unit"
                        value={state.preferences.capacity_unit}
                        onChange={(e) =>
                          updatePreferences({ capacity_unit: e.target.value as CapacityUnit })
                        }
                        className="w-full px-2.5 py-1.5 rounded-[7px] macos-well"
                      >
                        <option value="GB">GB (1000)</option>
                        <option value="GiB">GiB (1024)</option>
                      </select>
                    </label>
                  </div>
                  <label className="flex items-center gap-2 pt-1">
                    <input
                      type="checkbox"
                      checked={state.preferences.launch_at_login}
                      onChange={(e) => updatePreferences({ launch_at_login: e.target.checked })}
                    />
                    <span>{isZh ? '开机自动启动' : 'Launch at Login'}</span>
                  </label>
                </div>
              </div>
            )}

            {/* TAB 2: HOSTS & QUICK ACTIONS */}
            {activeTab === 'hosts' && (
              <div className="space-y-4" data-testid="settings-tab-hosts">
                {/* Existing hosts table */}
                <div className="macos-card p-3 space-y-2">
                  <div className="font-semibold text-[var(--text-primary)]">
                    {isZh ? `已配置主机 (${state.hosts.length})` : `Configured Hosts (${state.hosts.length})`}
                  </div>
                  {state.hosts.map((h) => (
                    <div
                      key={h.id}
                      className="flex items-center justify-between gap-2 py-1.5 border-b border-[var(--border-hairline)] last:border-b-0"
                    >
                      <div className="min-w-0">
                        <div className="font-medium text-[var(--text-primary)] truncate">
                          {h.alias}{' '}
                          <span className="text-[10.5px] font-mono text-[var(--text-muted)]">
                            ({h.kind === 'local' ? 'local' : `${h.username}@${h.hostname}:${h.port}`})
                          </span>
                        </div>
                        <div className="text-[10.5px] text-[var(--text-muted)]">
                          {h.tags.join(', ') || (isZh ? '无标签' : 'no tags')}
                        </div>
                      </div>
                      <div className="flex items-center gap-1 shrink-0">
                        <button
                          type="button"
                          onClick={() => toggleHostEnabled(h)}
                          className="px-2 py-0.5 rounded bg-[var(--bg-well)] text-[10.5px]"
                        >
                          {h.enabled ? (isZh ? '停用' : 'Disable') : isZh ? '启用' : 'Enable'}
                        </button>
                        <button
                          type="button"
                          onClick={() => startEditHost(h)}
                          className="px-2 py-0.5 rounded bg-[var(--bg-well)] text-[10.5px]"
                        >
                          {isZh ? '编辑' : 'Edit'}
                        </button>
                        <button
                          type="button"
                          onClick={() => duplicateHost(h.id)}
                          title={isZh ? '复制主机' : 'Duplicate'}
                          className="p-1 rounded bg-[var(--bg-well)]"
                        >
                          <Copy className="w-3 h-3" />
                        </button>
                        <button
                          type="button"
                          onClick={() => deleteHost(h.id)}
                          title={isZh ? '删除主机' : 'Delete'}
                          className="p-1 rounded hover:bg-[var(--status-err)]/15 text-[var(--status-err)]"
                        >
                          <Trash2 className="w-3 h-3" />
                        </button>
                      </div>
                    </div>
                  ))}
                </div>

                {/* Add/Edit Host Form */}
                <form onSubmit={submitHost} className="macos-card p-3 space-y-2">
                  <div className="flex items-center justify-between">
                    <span className="font-semibold text-[var(--text-primary)]">
                      {editingHostId
                        ? isZh ? '编辑主机' : 'Edit Host'
                        : isZh ? '手动添加主机 (H2)' : 'Add Host Manually (H2)'}
                    </span>
                    {editingHostId && (
                      <button type="button" onClick={resetHostForm} className="text-[11px] text-[var(--status-accent)]">
                        {isZh ? '取消编辑' : 'Cancel'}
                      </button>
                    )}
                  </div>
                  <div className="grid grid-cols-3 gap-2">
                    <input
                      type="text"
                      required
                      placeholder={isZh ? '别名' : 'Alias'}
                      value={hAlias}
                      onChange={(e) => setHAlias(e.target.value)}
                      className="px-2 py-1 rounded macos-well"
                    />
                    <select
                      value={hKind}
                      onChange={(e) => setHKind(e.target.value as HostKind)}
                      className="px-2 py-1 rounded macos-well"
                    >
                      <option value="ssh">SSH</option>
                      <option value="local">Local</option>
                    </select>
                    <input
                      type="text"
                      placeholder={isZh ? '标签 (逗号分隔)' : 'Tags (comma sep)'}
                      value={hTags}
                      onChange={(e) => setHTags(e.target.value)}
                      className="px-2 py-1 rounded macos-well"
                    />
                  </div>
                  {hKind === 'ssh' && (
                    <div className="grid grid-cols-4 gap-2">
                      <input
                        type="text"
                        placeholder="hostname"
                        value={hHost}
                        onChange={(e) => setHHost(e.target.value)}
                        className="col-span-2 px-2 py-1 rounded macos-well font-mono"
                      />
                      <input
                        type="number"
                        placeholder="22"
                        value={hPort}
                        onChange={(e) => setHPort(Number(e.target.value))}
                        className="px-2 py-1 rounded macos-well font-mono"
                      />
                      <input
                        type="text"
                        placeholder="user"
                        value={hUser}
                        onChange={(e) => setHUser(e.target.value)}
                        className="px-2 py-1 rounded macos-well font-mono"
                      />
                      <select
                        value={hAuth}
                        onChange={(e) => setHAuth(e.target.value as AuthMethod)}
                        className="px-2 py-1 rounded macos-well"
                      >
                        <option value="auto">auto</option>
                        <option value="key_file">key_file</option>
                        <option value="agent">agent</option>
                        <option value="password">password</option>
                      </select>
                      <input
                        type="text"
                        placeholder={isZh ? '密钥路径' : 'Key path'}
                        value={hKeyPath}
                        onChange={(e) => setHKeyPath(e.target.value)}
                        className="px-2 py-1 rounded macos-well font-mono"
                      />
                      <input
                        type="password"
                        placeholder={isZh ? '密码（加密存储）' : 'Password'}
                        value={hPassword}
                        onChange={(e) => setHPassword(e.target.value)}
                        className="px-2 py-1 rounded macos-well"
                      />
                      <input
                        type="number"
                        min="0"
                        placeholder={isZh ? '间隔秒(0=继承)' : 'Interval(0=glob)'}
                        value={hInterval}
                        onChange={(e) => setHInterval(Number(e.target.value))}
                        className="px-2 py-1 rounded macos-well"
                      />
                    </div>
                  )}
                  <div className="flex justify-end">
                    <button
                      type="submit"
                      className="px-3 py-1 rounded-[7px] bg-[var(--status-accent)] text-white font-medium flex items-center gap-1"
                    >
                      <Plus className="w-3.5 h-3.5" />
                      <span>{editingHostId ? (isZh ? '更新主机' : 'Update') : isZh ? '添加主机' : 'Add Host'}</span>
                    </button>
                  </div>
                </form>

                {/* Custom Quick Actions (Q2, Q3) */}
                <div className="macos-card p-3 space-y-2">
                  <div className="font-semibold text-[var(--text-primary)]">
                    {isZh ? '自定义快捷命令 (Q2 / Q3 安全护栏)' : 'Custom Quick Actions (Q2 / Q3)'}
                  </div>
                  {state.actions.map((a) => (
                    <div
                      key={a.id}
                      className="flex items-center justify-between gap-2 py-1 border-b border-[var(--border-hairline)] last:border-b-0"
                    >
                      <div className="min-w-0">
                        <div className="font-medium text-[var(--text-primary)]">
                          {a.name}{' '}
                          {a.require_confirmation && (
                            <span className="text-[10px] px-1.5 py-0.2 rounded bg-[var(--status-warn)]/15 text-[var(--status-warn)]">
                              {isZh ? '二次确认' : 'Confirm'}
                            </span>
                          )}
                        </div>
                        <div className="font-mono text-[10.5px] text-[var(--text-muted)] truncate">
                          [{a.scope_type}{a.scope_target ? `:${a.scope_target}` : ''}] {a.command}
                        </div>
                      </div>
                      <button
                        type="button"
                        onClick={() => deleteAction(a.id)}
                        className="p-1 rounded hover:bg-[var(--status-err)]/15 text-[var(--status-err)]"
                      >
                        <Trash2 className="w-3 h-3" />
                      </button>
                    </div>
                  ))}
                  <form onSubmit={submitAction} className="space-y-2 pt-1">
                    <div className="grid grid-cols-3 gap-2">
                      <input
                        type="text"
                        placeholder={isZh ? '按钮名称（如 重启 Nginx）' : 'Action name'}
                        value={aName}
                        onChange={(e) => setAName(e.target.value)}
                        className="px-2 py-1 rounded macos-well"
                      />
                      <select
                        value={aScope}
                        onChange={(e) => setAScope(e.target.value as ActionScopeType)}
                        className="px-2 py-1 rounded macos-well"
                      >
                        <option value="all">{isZh ? '全部主机' : 'All Hosts'}</option>
                        <option value="tag">{isZh ? '按标签组' : 'By Tag'}</option>
                        <option value="host">{isZh ? '指定主机' : 'Single Host'}</option>
                      </select>
                      {aScope !== 'all' && (
                        <input
                          type="text"
                          placeholder={aScope === 'tag' ? '标签名' : '主机别名或 ID'}
                          value={aTarget}
                          onChange={(e) => setATarget(e.target.value)}
                          className="px-2 py-1 rounded macos-well"
                        />
                      )}
                    </div>
                    <input
                      type="text"
                      placeholder={isZh ? '远端命令（如 sudo systemctl restart nginx）' : 'Remote command'}
                      value={aCmd}
                      onChange={(e) => setACmd(e.target.value)}
                      className="w-full px-2 py-1 rounded macos-well font-mono"
                    />
                    <div className="flex items-center justify-between">
                      <div className="flex items-center gap-3 text-[11px]">
                        <label className="flex items-center gap-1.5">
                          <input
                            type="checkbox"
                            checked={aReadOnly}
                            onChange={(e) => {
                              setAReadOnly(e.target.checked);
                              if (!e.target.checked) setAConfirm(true);
                            }}
                          />
                          <span>{isZh ? '只读命令' : 'Read-only'}</span>
                        </label>
                        <label className="flex items-center gap-1.5">
                          <input
                            type="checkbox"
                            checked={aConfirm}
                            onChange={(e) => setAConfirm(e.target.checked)}
                          />
                          <span>{isZh ? '执行前二次确认 (推荐)' : 'Require Confirmation'}</span>
                        </label>
                      </div>
                      <button
                        type="submit"
                        className="px-3 py-1 rounded-[7px] bg-[var(--status-accent)] text-white font-medium"
                      >
                        {isZh ? '新增快捷命令' : 'Add Action'}
                      </button>
                    </div>
                  </form>
                </div>
              </div>
            )}

            {/* TAB 3: REFRESH & POWER */}
            {activeTab === 'refresh' && (
              <div className="space-y-4" data-testid="settings-tab-refresh">
                <div className="macos-card p-3.5 space-y-3">
                  <div className="font-semibold text-[var(--text-primary)]">
                    {isZh ? '刷新策略与省电控制 (S2 / EC1)' : 'Refresh & Power Cadence (S2 / EC1)'}
                  </div>
                  <div className="grid grid-cols-3 gap-3">
                    <label className="space-y-1">
                      <span className="text-[11px] text-[var(--text-muted)]">
                        {isZh ? '默认刷新档位' : 'Refresh Preset'}
                      </span>
                      <select
                        data-testid="pref-refresh-preset"
                        value={state.preferences.refresh_preset}
                        onChange={(e) =>
                          updatePreferences({ refresh_preset: e.target.value as RefreshPreset })
                        }
                        className="w-full px-2 py-1.5 rounded macos-well"
                      >
                        <option value="5s">5s</option>
                        <option value="15s">15s</option>
                        <option value="30s">30s</option>
                        <option value="60s">60s</option>
                        <option value="manual">{isZh ? '仅手动' : 'Manual Only'}</option>
                      </select>
                    </label>
                    <label className="space-y-1">
                      <span className="text-[11px] text-[var(--text-muted)]">
                        {isZh ? '趋势保留范围 (分钟)' : 'Trend Retention (min)'}
                      </span>
                      <input
                        type="number"
                        min="30"
                        max="1440"
                        value={state.preferences.history_retention_min}
                        onChange={(e) =>
                          updatePreferences({ history_retention_min: Number(e.target.value) })
                        }
                        className="w-full px-2 py-1.5 rounded macos-well tabular-nums"
                      />
                    </label>
                    <label className="space-y-1">
                      <span className="text-[11px] text-[var(--text-muted)]">
                        {isZh ? '唤醒宽限期 (15-30s)' : 'Wake Grace (15-30s)'}
                      </span>
                      <input
                        type="number"
                        min="15"
                        max="30"
                        value={state.preferences.wake_grace_sec}
                        onChange={(e) => updatePreferences({ wake_grace_sec: Number(e.target.value) })}
                        className="w-full px-2 py-1.5 rounded macos-well tabular-nums"
                      />
                    </label>
                  </div>

                  <div className="space-y-2 pt-1">
                    <label className="flex items-center gap-2">
                      <input
                        type="checkbox"
                        checked={state.preferences.battery_downclock}
                        onChange={(e) => updatePreferences({ battery_downclock: e.target.checked })}
                      />
                      <span>{isZh ? '使用电池时自动降频省电 (Pro)' : 'Auto-downclock on battery (Pro)'}</span>
                    </label>
                    <label className="flex items-center gap-2">
                      <input
                        type="checkbox"
                        checked={state.preferences.popover_adaptive_refresh}
                        onChange={(e) =>
                          updatePreferences({ popover_adaptive_refresh: e.target.checked })
                        }
                      />
                      <span>
                        {isZh
                          ? '展开面板时高频刷新、收起后降频'
                          : 'High cadence while popover open, downclock when closed'}
                      </span>
                    </label>
                  </div>
                </div>

                {/* System Event Diagnostics Trigger */}
                <div className="macos-card p-3.5 space-y-2">
                  <div className="font-semibold text-[var(--text-primary)]">
                    {isZh ? '系统事件状态测试 (EC1 / EC2)' : 'System Lifecycle Controls (EC1 / EC2)'}
                  </div>
                  <div className="flex flex-wrap gap-2">
                    <button
                      type="button"
                      onClick={() => sendLifecycle(state.system.local_offline ? 'network_online' : 'network_offline')}
                      className="px-2.5 py-1 rounded bg-[var(--bg-well)] text-[11px]"
                    >
                      {state.system.local_offline
                        ? isZh ? '恢复本机在线' : 'Set Local Online'
                        : isZh ? '模拟本机离线/切网' : 'Simulate Local Offline'}
                    </button>
                    <button
                      type="button"
                      onClick={() => sendLifecycle('sleep')}
                      className="px-2.5 py-1 rounded bg-[var(--bg-well)] text-[11px]"
                    >
                      {isZh ? '模拟合盖休眠' : 'Simulate Sleep'}
                    </button>
                    <button
                      type="button"
                      onClick={() => sendLifecycle('wake')}
                      className="px-2.5 py-1 rounded bg-[var(--bg-well)] text-[11px]"
                    >
                      {isZh ? '模拟唤醒宽限' : 'Simulate Wake Grace'}
                    </button>
                  </div>
                </div>
              </div>
            )}

            {/* TAB 4: ALERTS & WEBHOOK */}
            {activeTab === 'alerts' && (
              <div className="space-y-4" data-testid="settings-tab-alerts">
                <div className="macos-card p-3.5 space-y-3">
                  <div className="font-semibold text-[var(--text-primary)]">
                    {isZh ? '阈值与防刷屏降噪 (A1 / A2 / A3)' : 'Thresholds & Anti-Spam Noise Reduction'}
                  </div>
                  <div className="grid grid-cols-3 gap-2.5">
                    <label className="space-y-0.5">
                      <span className="text-[10.5px] text-[var(--text-muted)]">CPU (%)</span>
                      <input
                        type="number"
                        value={state.alertRules.cpu_threshold}
                        onChange={(e) => updateAlertRules({ cpu_threshold: Number(e.target.value) })}
                        className="w-full px-2 py-1 rounded macos-well tabular-nums"
                      />
                    </label>
                    <label className="space-y-0.5">
                      <span className="text-[10.5px] text-[var(--text-muted)]">{isZh ? '内存 (%)' : 'RAM (%)'}</span>
                      <input
                        type="number"
                        value={state.alertRules.mem_threshold}
                        onChange={(e) => updateAlertRules({ mem_threshold: Number(e.target.value) })}
                        className="w-full px-2 py-1 rounded macos-well tabular-nums"
                      />
                    </label>
                    <label className="space-y-0.5">
                      <span className="text-[10.5px] text-[var(--text-muted)]">{isZh ? '磁盘 (%)' : 'Disk (%)'}</span>
                      <input
                        type="number"
                        value={state.alertRules.disk_threshold}
                        onChange={(e) => updateAlertRules({ disk_threshold: Number(e.target.value) })}
                        className="w-full px-2 py-1 rounded macos-well tabular-nums"
                      />
                    </label>
                    <label className="space-y-0.5">
                      <span className="text-[10.5px] text-[var(--text-muted)]">
                        {isZh ? '持续时长窗口 (秒)' : 'Sustained Window (s)'}
                      </span>
                      <input
                        type="number"
                        value={state.alertRules.sustained_duration_sec}
                        onChange={(e) =>
                          updateAlertRules({ sustained_duration_sec: Number(e.target.value) })
                        }
                        className="w-full px-2 py-1 rounded macos-well tabular-nums"
                      />
                    </label>
                    <label className="space-y-0.5">
                      <span className="text-[10.5px] text-[var(--text-muted)]">
                        {isZh ? '告警冷却时间 (秒)' : 'Cooldown (s)'}
                      </span>
                      <input
                        type="number"
                        value={state.alertRules.cooldown_sec}
                        onChange={(e) => updateAlertRules({ cooldown_sec: Number(e.target.value) })}
                        className="w-full px-2 py-1 rounded macos-well tabular-nums"
                      />
                    </label>
                  </div>

                  <div className="grid grid-cols-2 gap-2 text-[11.5px]">
                    <label className="flex items-center gap-2">
                      <input
                        type="checkbox"
                        checked={state.alertRules.host_offline_enabled}
                        onChange={(e) => updateAlertRules({ host_offline_enabled: e.target.checked })}
                      />
                      <span>{isZh ? '主机离线告警' : 'Host offline alerts'}</span>
                    </label>
                    <label className="flex items-center gap-2">
                      <input
                        type="checkbox"
                        checked={state.alertRules.recovery_enabled}
                        onChange={(e) => updateAlertRules({ recovery_enabled: e.target.checked })}
                      />
                      <span>{isZh ? '故障恢复通知' : 'Recovery notifications'}</span>
                    </label>
                    <label className="flex items-center gap-2">
                      <input
                        type="checkbox"
                        checked={state.alertRules.task_complete_enabled}
                        onChange={(e) => updateAlertRules({ task_complete_enabled: e.target.checked })}
                      />
                      <span>{isZh ? '任务完成通知' : 'Task completed alerts'}</span>
                    </label>
                    <label className="flex items-center gap-2">
                      <input
                        type="checkbox"
                        checked={state.alertRules.task_fail_enabled}
                        onChange={(e) => updateAlertRules({ task_fail_enabled: e.target.checked })}
                      />
                      <span>{isZh ? '任务异常/失败通知' : 'Task failed alerts'}</span>
                    </label>
                    <label className="flex items-center gap-2">
                      <input
                        type="checkbox"
                        checked={state.alertRules.task_overtime_enabled}
                        onChange={(e) => updateAlertRules({ task_overtime_enabled: e.target.checked })}
                      />
                      <span>{isZh ? '任务超时提醒' : 'Task overtime alerts'}</span>
                    </label>
                    <label className="flex items-center gap-2">
                      <input
                        type="checkbox"
                        checked={state.alertRules.dnd_enabled}
                        onChange={(e) => updateAlertRules({ dnd_enabled: e.target.checked })}
                      />
                      <span>{isZh ? '全局免打扰 (DND)' : 'Global Do Not Disturb'}</span>
                    </label>
                  </div>
                </div>

                {/* Quiet Hours & Webhook (A5, A6) */}
                <div className="macos-card p-3.5 space-y-3">
                  <div className="font-semibold text-[var(--text-primary)]">
                    {isZh ? '静音时段与 Webhook 外部推送 (A5 / A6)' : 'Quiet Hours & Webhook Forwarding'}
                  </div>
                  <div className="flex items-center gap-3">
                    <label className="flex items-center gap-2">
                      <input
                        type="checkbox"
                        checked={state.alertRules.quiet_hours_enabled}
                        onChange={(e) => updateAlertRules({ quiet_hours_enabled: e.target.checked })}
                      />
                      <span>{isZh ? '按时间段静音' : 'Scheduled Quiet Hours'}</span>
                    </label>
                    <input
                      type="time"
                      value={state.alertRules.quiet_start}
                      onChange={(e) => updateAlertRules({ quiet_start: e.target.value })}
                      className="px-2 py-0.5 rounded macos-well tabular-nums"
                    />
                    <span>→</span>
                    <input
                      type="time"
                      value={state.alertRules.quiet_end}
                      onChange={(e) => updateAlertRules({ quiet_end: e.target.value })}
                      className="px-2 py-0.5 rounded macos-well tabular-nums"
                    />
                  </div>

                  <div className="space-y-2 pt-2 border-t border-[var(--border-hairline)]">
                    <label className="flex items-center gap-2">
                      <input
                        type="checkbox"
                        checked={state.alertRules.webhook_enabled}
                        onChange={(e) => updateAlertRules({ webhook_enabled: e.target.checked })}
                      />
                      <span>{isZh ? '启用 Webhook 转发高优先级告警' : 'Forward high-priority alerts via Webhook'}</span>
                    </label>
                    <div className="grid grid-cols-2 gap-2">
                      <input
                        type="url"
                        placeholder="https://hooks.example.com/alert"
                        value={state.alertRules.webhook_url}
                        onChange={(e) => updateAlertRules({ webhook_url: e.target.value })}
                        className="px-2 py-1 rounded macos-well font-mono"
                      />
                      <input
                        type="password"
                        placeholder={
                          state.alertRules.has_webhook_secret
                            ? isZh ? '已加密保存（留空不变）' : 'Secret saved (leave blank to keep)'
                            : isZh ? 'HMAC 签名密钥（可选）' : 'HMAC secret (optional)'
                        }
                        value={webhookSecret}
                        onChange={(e) => setWebhookSecret(e.target.value)}
                        onBlur={() => {
                          if (webhookSecret) {
                            updateAlertRules({ webhook_secret: webhookSecret });
                            setWebhookSecret('');
                          }
                        }}
                        className="px-2 py-1 rounded macos-well"
                      />
                    </div>
                    <button
                      type="button"
                      disabled={webhookTesting}
                      onClick={handleTestWebhook}
                      className="px-3 py-1 rounded-[7px] bg-[var(--bg-well)] text-[var(--text-primary)] font-medium"
                    >
                      {webhookTesting
                        ? isZh ? '发送中…' : 'Sending…'
                        : isZh ? '发送测试 Webhook' : 'Send Test Webhook'}
                    </button>
                  </div>
                </div>
              </div>
            )}

            {/* TAB 5: DIAGNOSTICS & CONFIG PORTABILITY */}
            {activeTab === 'diagnostics' && (
              <div className="space-y-4" data-testid="settings-tab-diagnostics">
                <div className="macos-card p-3.5 space-y-2.5">
                  <div className="font-semibold text-[var(--text-primary)]">
                    {isZh ? '配置导出 / 导入（默认脱敏 · S3）' : 'Redacted Config Export / Import (S3)'}
                  </div>
                  <p className="text-[11px] text-[var(--text-secondary)]">
                    {isZh
                      ? '导出的 JSON 配置文件仅包含主机列表、任务规则、告警与偏好设置，自动剔除所有密码、私钥与凭据引用。'
                      : 'Exported JSON includes hosts, tasks, alerts, and preferences only — all passwords, keys, and vault refs are stripped.'}
                  </p>
                  <button
                    type="button"
                    data-testid="export-config-btn"
                    onClick={handleExportConfig}
                    className="px-3 py-1.5 rounded-[8px] bg-[var(--status-accent)] text-white font-medium flex items-center gap-1.5"
                  >
                    <Download className="w-3.5 h-3.5" />
                    <span>{isZh ? '导出脱敏配置 JSON' : 'Export Redacted Config'}</span>
                  </button>

                  <div className="pt-2 border-t border-[var(--border-hairline)] space-y-2">
                    <textarea
                      rows={3}
                      placeholder={isZh ? '粘贴 Moni 导出的 JSON 配置以导入…' : 'Paste exported Moni JSON config to import…'}
                      value={importText}
                      onChange={(e) => setImportText(e.target.value)}
                      className="w-full p-2 rounded macos-well font-mono text-[11px]"
                    />
                    <div className="flex items-center justify-between">
                      <select
                        value={importMode}
                        onChange={(e) => setImportMode(e.target.value as 'merge' | 'replace')}
                        className="px-2 py-1 rounded macos-well text-[11px]"
                      >
                        <option value="merge">{isZh ? '合并导入 (保留现有本地凭据)' : 'Merge (keep local creds)'}</option>
                        <option value="replace">{isZh ? '全量覆盖导入' : 'Replace all'}</option>
                      </select>
                      <button
                        type="button"
                        onClick={handleImportConfig}
                        className="px-3 py-1 rounded-[7px] bg-[var(--bg-well)] text-[var(--text-primary)] font-medium flex items-center gap-1"
                      >
                        <Upload className="w-3.5 h-3.5" />
                        <span>{isZh ? '导入配置' : 'Import'}</span>
                      </button>
                    </div>
                  </div>
                </div>

                {/* Sanitized Diagnostics Export (S4) */}
                <div className="macos-card p-3.5 space-y-2.5">
                  <div className="font-semibold text-[var(--text-primary)]">
                    {isZh ? '脱敏诊断日志导出 (S4)' : 'Sanitized Diagnostic Log Bundle (S4)'}
                  </div>
                  <div className="rounded-[8px] p-2.5 bg-[var(--status-ok)]/10 border border-[var(--status-ok)]/25 text-[11px] text-[var(--text-secondary)]">
                    {isZh
                      ? '隐私说明：导出的诊断日志已强制脱敏，绝不包含任何明文密码、SSH 私钥、口令、Webhook 密钥或敏感业务输出，仅在用户本机流转。'
                      : 'Privacy Notice: Diagnostic logs are strictly redacted and NEVER include plaintext passwords, SSH keys, passphrases, or webhook secrets.'}
                  </div>
                  <button
                    type="button"
                    data-testid="load-diagnostics-btn"
                    onClick={handleLoadDiagnostics}
                    className="px-3 py-1.5 rounded-[8px] bg-[var(--bg-well)] text-[var(--text-primary)] font-medium flex items-center gap-1.5"
                  >
                    <FileJson className="w-3.5 h-3.5" />
                    <span>{isZh ? '生成脱敏诊断包' : 'Generate Sanitized Diagnostics'}</span>
                  </button>
                  {diagBundle && (
                    <pre
                      data-testid="diagnostics-preview"
                      className="font-mono text-[10.5px] p-2.5 rounded macos-well max-h-40 overflow-y-auto whitespace-pre-wrap break-all"
                    >
                      {JSON.stringify(diagBundle, null, 2)}
                    </pre>
                  )}
                </div>
              </div>
            )}

            {/* TAB 6: LICENSE & FREE VS PRO MATRIX (§5) */}
            {activeTab === 'license' && (
              <div className="space-y-4" data-testid="settings-tab-license">
                <div className="macos-card p-3.5 flex items-center justify-between gap-3">
                  <div>
                    <div className="flex items-center gap-2">
                      <Crown
                        className={`w-4 h-4 ${
                          entitlements.isPro ? 'text-[var(--pro-accent)]' : 'text-[var(--text-muted)]'
                        }`}
                      />
                      <span className="text-[13.5px] font-semibold">
                        {entitlements.isPro
                          ? isZh ? '当前版本：Moni Pro (买断制完整版)' : 'Current Plan: Moni Pro'
                          : isZh ? '当前版本：免费体验版 (Free)' : 'Current Plan: Free Tier'}
                      </span>
                    </div>
                    {state.license.key_masked && (
                      <div className="text-[11px] font-mono text-[var(--text-muted)] mt-0.5">
                        Key: {state.license.key_masked}
                      </div>
                    )}
                  </div>
                  <button
                    type="button"
                    data-testid="license-tier-toggle"
                    onClick={() =>
                      updatePreferences({
                        license_tier: entitlements.isPro ? 'free' : 'pro',
                      })
                    }
                    className={`px-3 py-1.5 rounded-[8px] text-[11.5px] font-semibold ${
                      entitlements.isPro
                        ? 'bg-[var(--bg-well)] text-[var(--text-primary)]'
                        : 'bg-[var(--pro-accent)] text-white'
                    }`}
                  >
                    {entitlements.isPro
                      ? isZh ? '切换回免费版' : 'Switch to Free'
                      : isZh ? '立即体验 Pro 版' : 'Switch to Pro'}
                  </button>
                </div>

                {/* License Key Activation */}
                <div className="macos-card p-3.5 space-y-2">
                  <div className="font-semibold text-[var(--text-primary)]">
                    {isZh ? '激活 Pro 许可证密钥' : 'Activate Pro License Key'}
                  </div>
                  <div className="flex gap-2">
                    <input
                      type="text"
                      data-testid="license-key-input"
                      placeholder="MONI-PRO-XXXX-XXXX-CCCC"
                      value={licenseKeyInput}
                      onChange={(e) => setLicenseKeyInput(e.target.value)}
                      className="flex-1 px-2.5 py-1.5 rounded-[7px] macos-well font-mono"
                    />
                    <button
                      type="button"
                      data-testid="license-activate-btn"
                      onClick={async () => {
                        if (!licenseKeyInput.trim()) return;
                        const ok = await updatePreferences({ license_key: licenseKeyInput.trim() });
                        if (ok) {
                          setLicenseKeyInput('');
                          showStatusMessage(isZh ? 'Moni Pro 激活成功！' : 'Moni Pro activated!', 'success');
                        }
                      }}
                      className="px-3.5 py-1.5 rounded-[7px] bg-[var(--pro-accent)] text-white font-semibold"
                    >
                      {isZh ? '激活' : 'Activate'}
                    </button>
                  </div>
                </div>

                {/* Exact 8-Row Commercial Comparison Table (PRD §5) */}
                <div className="macos-card overflow-hidden">
                  <table className="w-full text-left border-collapse text-[11px]">
                    <thead>
                      <tr className="bg-[var(--bg-well)] border-b border-[var(--border-hairline)]">
                        <th className="py-2 px-3 font-semibold">{isZh ? '权益 / 模块' : 'Module'}</th>
                        <th className="py-2 px-3 font-semibold">{isZh ? '免费版' : 'Free'}</th>
                        <th className="py-2 px-3 font-semibold text-[var(--pro-accent)]">
                          {isZh ? 'Pro 版 ($15–$25 买断)' : 'Pro ($15–$25 One-Time)'}
                        </th>
                      </tr>
                    </thead>
                    <tbody>
                      {LICENSE_COMPARISON_ROWS.map((row) => (
                        <tr
                          key={row.id}
                          className="border-b border-[var(--border-hairline)] last:border-b-0"
                        >
                          <td className="py-2 px-3 font-medium text-[var(--text-primary)]">
                            {isZh ? row.module_zh : row.module_en}
                          </td>
                          <td className="py-2 px-3 text-[var(--text-secondary)]">
                            {isZh ? row.free_zh : row.free_en}
                          </td>
                          <td className="py-2 px-3 text-[var(--text-primary)] font-medium">
                            {isZh ? row.pro_zh : row.pro_en}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </div>
            )}
          </div>
        </div>
      </div>
    </div>
  );
};
