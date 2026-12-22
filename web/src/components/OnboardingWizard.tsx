import React, { useEffect, useState } from 'react';
import {
  AlertTriangle,
  Box,
  CheckCircle2,
  Cpu,
  Loader2,
  Server,
  Sparkles,
  X,
  Zap,
} from 'lucide-react';
import type {
  AuthMethod,
  HostKind,
  HostTestResponse,
  SSHConfigCandidate,
} from '../types/api';
import { useMoniStore } from '../store/useMoniStore';
import { api } from '../lib/api';
import { pickLocalized } from '../lib/i18n';

export const OnboardingWizard: React.FC = () => {
  const {
    state,
    closeOnboarding,
    saveHost,
    updateAlertRules,
    updatePreferences,
    showStatusMessage,
  } = useMoniStore();

  const [step, setStep] = useState<1 | 2 | 3>(1);
  const [candidates, setCandidates] = useState<SSHConfigCandidate[]>([]);
  const [loadingDiscover, setLoadingDiscover] = useState(false);
  const [selectedCandidate, setSelectedCandidate] = useState<string>('');
  const [manualMode, setManualMode] = useState(false);

  // Host fields
  const [kind, setKind] = useState<HostKind>('ssh');
  const [alias, setAlias] = useState('');
  const [hostname, setHostname] = useState('127.0.0.1');
  const [port, setPort] = useState(22);
  const [username, setUsername] = useState('deploy');
  const [authMethod, setAuthMethod] = useState<AuthMethod>('auto');
  const [keyPath, setKeyPath] = useState('');
  const [password, setPassword] = useState('');

  // Step 2 test
  const [testing, setTesting] = useState(false);
  const [testResult, setTestResult] = useState<HostTestResponse | null>(null);

  // Step 3 alert prefs
  const [cpuTh, setCpuTh] = useState(state.alertRules.cpu_threshold || 85);
  const [memTh, setMemTh] = useState(state.alertRules.mem_threshold || 90);
  const [diskTh, setDiskTh] = useState(state.alertRules.disk_threshold || 90);
  const [offlineAlert, setOfflineAlert] = useState(state.alertRules.host_offline_enabled);
  const [finishing, setFinishing] = useState(false);

  const lang = state.preferences.language;
  const isZh = lang === 'zh-CN';

  useEffect(() => {
    if (!state.onboardingOpen) return;
    setStep(1);
    setTestResult(null);
    setLoadingDiscover(true);
    api
      .discoverSSHConfig()
      .then((list) => {
        setCandidates(list);
        if (list.length > 0) {
          const first = list[0];
          setSelectedCandidate(first.alias);
          setAlias(first.alias);
          setHostname(first.hostname);
          setPort(first.port || 22);
          setUsername(first.username || '');
          setKeyPath(first.identity_file || '');
          setAuthMethod(first.identity_file ? 'key_file' : 'auto');
          setManualMode(false);
        } else {
          setManualMode(true);
        }
      })
      .catch(() => {
        setManualMode(true);
      })
      .finally(() => setLoadingDiscover(false));
  }, [state.onboardingOpen]);

  if (!state.onboardingOpen) return null;

  const chooseCandidate = (c: SSHConfigCandidate) => {
    setManualMode(false);
    setKind('ssh');
    setSelectedCandidate(c.alias);
    setAlias(c.alias);
    setHostname(c.hostname);
    setPort(c.port || 22);
    setUsername(c.username || '');
    setKeyPath(c.identity_file || '');
    setAuthMethod(c.identity_file ? 'key_file' : 'auto');
  };

  const runConnectivityCheck = async () => {
    setTesting(true);
    setTestResult(null);
    try {
      const res = await api.testHostConnection({
        kind,
        hostname: kind === 'local' ? '127.0.0.1' : hostname,
        port: kind === 'local' ? 0 : port,
        username,
        auth_method: authMethod,
        key_path: keyPath,
        password: password || undefined,
      });
      setTestResult(res);
    } catch {
      setTestResult({
        ok: false,
        capabilities: { base: false, docker: false, gpu: false },
        error: {
          code: 'ERR_HOST_UNREACHABLE',
          message_zh: '连通性检测请求失败',
          message_en: 'Connectivity check request failed',
          hint_zh: '请确认主机地址和端口填写正确',
          hint_en: 'Verify hostname and port',
        },
      });
    } finally {
      setTesting(false);
    }
  };

  const goToStep2 = () => {
    setStep(2);
    runConnectivityCheck();
  };

  const finishOnboarding = async () => {
    setFinishing(true);
    try {
      const created = await saveHost({
        alias: alias.trim() || (kind === 'local' ? 'This Mac' : hostname),
        kind,
        hostname: kind === 'local' ? '127.0.0.1' : hostname.trim(),
        port: kind === 'local' ? 0 : Number(port) || 22,
        username: username.trim(),
        auth_method: authMethod,
        key_path: keyPath.trim(),
        password: password || undefined,
        tags: kind === 'local' ? ['本地'] : ['云端'],
        pinned: true,
        modules: {
          disk: true,
          network: true,
          gpu: testResult?.capabilities.gpu ?? true,
          docker: testResult?.capabilities.docker ?? true,
        },
      });
      if (!created) return;
      await updateAlertRules({
        cpu_threshold: cpuTh,
        mem_threshold: memTh,
        disk_threshold: diskTh,
        host_offline_enabled: offlineAlert,
      });
      await updatePreferences({ onboarding_completed: true });
      closeOnboarding(true);
      showStatusMessage(
        isZh ? '接入完成，已开始实时监控！' : 'Onboarding complete — live monitoring started!',
        'success',
      );
    } finally {
      setFinishing(false);
    }
  };

  return (
    <div
      data-testid="onboarding-wizard"
      className="fixed inset-0 z-50 bg-black/45 backdrop-blur-xs flex items-center justify-center p-4"
    >
      <div className="macos-glass-popover w-full max-w-[500px] rounded-[16px] overflow-hidden flex flex-col">
        {/* Top bar */}
        <div className="px-5 py-3.5 border-b border-[var(--border-hairline)] flex items-center justify-between">
          <div className="flex items-center gap-2">
            <Sparkles className="w-4 h-4 text-[var(--status-accent)]" />
            <h2 className="text-[14.5px] font-semibold text-[var(--text-primary)]">
              {isZh ? '欢迎使用 Moni — 3 步快速接入' : 'Welcome to Moni — 3-Step Setup'}
            </h2>
          </div>
          <button
            type="button"
            data-testid="onboarding-close"
            onClick={() => closeOnboarding(true)}
            className="p-1 rounded-md hover:bg-black/10 dark:hover:bg-white/10 text-[var(--text-muted)]"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        {/* Stepper Indicator */}
        <div className="px-5 py-2.5 bg-[var(--bg-well)] border-b border-[var(--border-hairline)] grid grid-cols-3 gap-2 text-[11px]">
          {[
            { n: 1, zh: '1. 选择或添加主机', en: '1. Select Host' },
            { n: 2, zh: '2. 连通性与指标探测', en: '2. Probe & Verify' },
            { n: 3, zh: '3. 告警提醒偏好', en: '3. Alert Prefs' },
          ].map((item) => (
            <div
              key={item.n}
              className={`px-2 py-1 rounded-[7px] text-center font-medium ${
                step === item.n
                  ? 'bg-[var(--status-accent)] text-white'
                  : step > item.n
                    ? 'bg-[var(--status-ok)]/15 text-[var(--status-ok)]'
                    : 'text-[var(--text-muted)]'
              }`}
            >
              {isZh ? item.zh : item.en}
            </div>
          ))}
        </div>

        {/* Content */}
        <div className="p-5 space-y-3 text-[12px]">
          {step === 1 && (
            <div className="space-y-3" data-testid="onboarding-step-1">
              <div className="flex items-center justify-between">
                <span className="font-medium text-[var(--text-primary)]">
                  {isZh ? '从 ~/.ssh/config 自动发现的候选主机' : 'Discovered from ~/.ssh/config'}
                </span>
                <div className="flex gap-1.5">
                  <button
                    type="button"
                    data-testid="onboarding-use-local"
                    onClick={() => {
                      setManualMode(true);
                      setKind('local');
                      setAlias(isZh ? '本机 Mac' : 'This Mac');
                      setHostname('127.0.0.1');
                    }}
                    className="px-2 py-0.5 rounded bg-[var(--bg-well)] text-[11px] text-[var(--text-primary)]"
                  >
                    {isZh ? '监控本机' : 'Monitor Local'}
                  </button>
                  <button
                    type="button"
                    data-testid="onboarding-toggle-manual"
                    onClick={() => {
                      setManualMode(true);
                      setKind('ssh');
                    }}
                    className="px-2 py-0.5 rounded bg-[var(--status-accent)]/12 text-[11px] text-[var(--status-accent)]"
                  >
                    {isZh ? '手动录入' : 'Manual Entry'}
                  </button>
                </div>
              </div>

              {loadingDiscover ? (
                <div className="py-4 text-center text-[var(--text-muted)] flex items-center justify-center gap-2">
                  <Loader2 className="w-4 h-4 animate-spin" />
                  <span>{isZh ? '正在扫描本机 SSH 配置…' : 'Scanning ~/.ssh/config…'}</span>
                </div>
              ) : candidates.length > 0 && !manualMode ? (
                <div className="space-y-1.5 max-h-44 overflow-y-auto macos-scroll">
                  {candidates.map((c) => (
                    <button
                      key={c.alias}
                      type="button"
                      data-testid={`ssh-candidate-${c.alias}`}
                      onClick={() => chooseCandidate(c)}
                      className={`w-full p-2.5 rounded-[9px] text-left flex items-center justify-between border transition ${
                        selectedCandidate === c.alias
                          ? 'border-[var(--status-accent)] bg-[var(--status-accent)]/10'
                          : 'border-[var(--border-hairline)] bg-[var(--bg-card)]'
                      }`}
                    >
                      <div className="min-w-0">
                        <div className="font-semibold text-[var(--text-primary)] flex items-center gap-1.5">
                          <Server className="w-3.5 h-3.5 text-[var(--status-accent)]" />
                          <span>{c.alias}</span>
                        </div>
                        <div className="text-[11px] text-[var(--text-secondary)] font-mono">
                          {c.username}@{c.hostname}:{c.port}
                        </div>
                      </div>
                      {c.identity_file && (
                        <span className="text-[10px] text-[var(--text-muted)] font-mono truncate max-w-[140px]">
                          {c.identity_file}
                        </span>
                      )}
                    </button>
                  ))}
                </div>
              ) : null}

              {/* Editable host details (shown in manual mode or below selected candidate) */}
              <div className="macos-well rounded-[10px] p-3 space-y-2">
                <div className="grid grid-cols-2 gap-2">
                  <label className="space-y-0.5">
                    <span className="text-[10.5px] text-[var(--text-muted)]">
                      {isZh ? '主机别名' : 'Alias'}
                    </span>
                    <input
                      type="text"
                      data-testid="ob-input-alias"
                      value={alias}
                      onChange={(e) => setAlias(e.target.value)}
                      placeholder="prod-web-01"
                      className="w-full px-2 py-1 rounded bg-[var(--bg-card)] border border-[var(--border-hairline)] text-[var(--text-primary)]"
                    />
                  </label>
                  <label className="space-y-0.5">
                    <span className="text-[10.5px] text-[var(--text-muted)]">
                      {isZh ? '类型' : 'Kind'}
                    </span>
                    <select
                      value={kind}
                      onChange={(e) => setKind(e.target.value as HostKind)}
                      className="w-full px-2 py-1 rounded bg-[var(--bg-card)] border border-[var(--border-hairline)] text-[var(--text-primary)]"
                    >
                      <option value="ssh">SSH Remote</option>
                      <option value="local">{isZh ? '本地主机 (Local)' : 'Local Machine'}</option>
                    </select>
                  </label>
                </div>

                {kind === 'ssh' && (
                  <>
                    <div className="grid grid-cols-3 gap-2">
                      <label className="col-span-2 space-y-0.5">
                        <span className="text-[10.5px] text-[var(--text-muted)]">
                          {isZh ? '主机地址' : 'Hostname / IP'}
                        </span>
                        <input
                          type="text"
                          data-testid="ob-input-hostname"
                          value={hostname}
                          onChange={(e) => setHostname(e.target.value)}
                          className="w-full px-2 py-1 rounded bg-[var(--bg-card)] border border-[var(--border-hairline)] font-mono text-[var(--text-primary)]"
                        />
                      </label>
                      <label className="space-y-0.5">
                        <span className="text-[10.5px] text-[var(--text-muted)]">
                          {isZh ? '端口' : 'Port'}
                        </span>
                        <input
                          type="number"
                          data-testid="ob-input-port"
                          value={port}
                          onChange={(e) => setPort(Number(e.target.value))}
                          className="w-full px-2 py-1 rounded bg-[var(--bg-card)] border border-[var(--border-hairline)] font-mono text-[var(--text-primary)]"
                        />
                      </label>
                    </div>

                    <div className="grid grid-cols-2 gap-2">
                      <label className="space-y-0.5">
                        <span className="text-[10.5px] text-[var(--text-muted)]">
                          {isZh ? '用户名' : 'Username'}
                        </span>
                        <input
                          type="text"
                          data-testid="ob-input-username"
                          value={username}
                          onChange={(e) => setUsername(e.target.value)}
                          className="w-full px-2 py-1 rounded bg-[var(--bg-card)] border border-[var(--border-hairline)] font-mono text-[var(--text-primary)]"
                        />
                      </label>
                      <label className="space-y-0.5">
                        <span className="text-[10.5px] text-[var(--text-muted)]">
                          {isZh ? '认证方式' : 'Auth Method'}
                        </span>
                        <select
                          data-testid="ob-select-auth"
                          value={authMethod}
                          onChange={(e) => setAuthMethod(e.target.value as AuthMethod)}
                          className="w-full px-2 py-1 rounded bg-[var(--bg-card)] border border-[var(--border-hairline)] text-[var(--text-primary)]"
                        >
                          <option value="auto">{isZh ? '自动（密钥/代理/密码）' : 'Auto'}</option>
                          <option value="key_file">{isZh ? '指定密钥文件' : 'Key File'}</option>
                          <option value="agent">SSH Agent</option>
                          <option value="password">{isZh ? '密码（加密存储）' : 'Password (Encrypted)'}</option>
                        </select>
                      </label>
                    </div>

                    {(authMethod === 'key_file' || authMethod === 'auto') && (
                      <input
                        type="text"
                        placeholder={isZh ? '私钥路径（可选，如 ~/.ssh/id_ed25519）' : 'Key file path (optional)'}
                        value={keyPath}
                        onChange={(e) => setKeyPath(e.target.value)}
                        className="w-full px-2 py-1 rounded bg-[var(--bg-card)] border border-[var(--border-hairline)] font-mono text-[var(--text-primary)]"
                      />
                    )}
                    {(authMethod === 'password' || authMethod === 'auto') && (
                      <input
                        type="password"
                        data-testid="ob-input-password"
                        placeholder={isZh ? '密码（仅加密存于本机 vault.enc）' : 'Password (stored encrypted in vault.enc)'}
                        value={password}
                        onChange={(e) => setPassword(e.target.value)}
                        className="w-full px-2 py-1 rounded bg-[var(--bg-card)] border border-[var(--border-hairline)] text-[var(--text-primary)]"
                      />
                    )}
                  </>
                )}
              </div>
            </div>
          )}

          {step === 2 && (
            <div className="space-y-3" data-testid="onboarding-step-2">
              {testing ? (
                <div className="py-8 text-center space-y-2">
                  <Loader2 className="w-7 h-7 animate-spin mx-auto text-[var(--status-accent)]" />
                  <div className="font-medium text-[var(--text-primary)]">
                    {isZh ? '正在测试 SSH 连通性并自动探测指标能力…' : 'Testing connectivity & probing capabilities…'}
                  </div>
                </div>
              ) : testResult?.ok ? (
                <div className="space-y-3">
                  <div className="rounded-[10px] p-3 bg-[var(--status-ok)]/12 border border-[var(--status-ok)]/30 flex items-center gap-2.5">
                    <CheckCircle2 className="w-5 h-5 text-[var(--status-ok)] shrink-0" />
                    <div>
                      <div className="font-semibold text-[var(--text-primary)]">
                        {isZh ? '连接成功！' : 'Connection Verified!'} ({testResult.latency_ms ?? 0} ms)
                      </div>
                      <div className="text-[11px] text-[var(--text-secondary)]">
                        {testResult.os}
                        {testResult.fingerprint ? ` · ${testResult.fingerprint}` : ''}
                      </div>
                    </div>
                  </div>

                  <div className="grid grid-cols-3 gap-2 text-center">
                    <div className="macos-well rounded-[9px] p-2.5">
                      <Cpu className="w-4 h-4 mx-auto text-[var(--status-ok)] mb-1" />
                      <div className="font-medium">{isZh ? '基础硬件' : 'Base Metrics'}</div>
                      <div className="text-[10.5px] text-[var(--status-ok)]">
                        {isZh ? '已就绪' : 'Ready'}
                      </div>
                    </div>
                    <div className="macos-well rounded-[9px] p-2.5">
                      <Box
                        className={`w-4 h-4 mx-auto mb-1 ${
                          testResult.capabilities.docker ? 'text-[var(--status-ok)]' : 'text-[var(--text-muted)]'
                        }`}
                      />
                      <div className="font-medium">Docker</div>
                      <div className="text-[10.5px] text-[var(--text-secondary)]">
                        {testResult.capabilities.docker
                          ? isZh ? '已检测到' : 'Detected'
                          : isZh ? '未启用/无权限' : 'Unavailable'}
                      </div>
                    </div>
                    <div className="macos-well rounded-[9px] p-2.5">
                      <Zap
                        className={`w-4 h-4 mx-auto mb-1 ${
                          testResult.capabilities.gpu ? 'text-[var(--status-ok)]' : 'text-[var(--text-muted)]'
                        }`}
                      />
                      <div className="font-medium">GPU</div>
                      <div className="text-[10.5px] text-[var(--text-secondary)] truncate">
                        {testResult.capabilities.gpu
                          ? testResult.capabilities.gpu_name || (isZh ? '已检测到' : 'Detected')
                          : isZh ? '无独显' : 'Not present'}
                      </div>
                    </div>
                  </div>
                </div>
              ) : (
                <div className="space-y-3">
                  <div className="rounded-[10px] p-3 bg-[var(--status-err)]/10 border border-[var(--status-err)]/30 flex items-start gap-2.5">
                    <AlertTriangle className="w-5 h-5 text-[var(--status-err)] shrink-0 mt-0.5" />
                    <div className="space-y-1">
                      <div className="font-semibold text-[var(--status-err)]">
                        {testResult?.error
                          ? pickLocalized(lang, testResult.error.message_zh, testResult.error.message_en)
                          : isZh
                            ? '连接失败'
                            : 'Connection Failed'}
                      </div>
                      {testResult?.error && (
                        <div className="text-[11px] text-[var(--text-secondary)]">
                          {pickLocalized(lang, testResult.error.hint_zh, testResult.error.hint_en)}
                        </div>
                      )}
                    </div>
                  </div>
                  <button
                    type="button"
                    onClick={runConnectivityCheck}
                    className="px-3 py-1.5 rounded-[8px] bg-[var(--bg-well)] text-[var(--text-primary)] font-medium"
                  >
                    {isZh ? '重新测试连接' : 'Retry Test'}
                  </button>
                </div>
              )}
            </div>
          )}

          {step === 3 && (
            <div className="space-y-3" data-testid="onboarding-step-3">
              <p className="text-[var(--text-secondary)]">
                {isZh
                  ? '配置基础异常提醒阈值（仅持续超出阈值窗口才会弹窗，防止瞬时尖峰误报）：'
                  : 'Set baseline alert thresholds (sustained-window filtering prevents brief spike noise):'}
              </p>
              <div className="macos-well rounded-[10px] p-3 space-y-2.5">
                <label className="flex items-center justify-between">
                  <span>{isZh ? '主机离线 / 恢复系统通知' : 'Host offline & recovery notifications'}</span>
                  <input
                    type="checkbox"
                    checked={offlineAlert}
                    onChange={(e) => setOfflineAlert(e.target.checked)}
                  />
                </label>
                <div className="grid grid-cols-3 gap-2">
                  <label className="space-y-0.5">
                    <span className="text-[10.5px] text-[var(--text-muted)]">CPU (%)</span>
                    <input
                      type="number"
                      min="10"
                      max="100"
                      value={cpuTh}
                      onChange={(e) => setCpuTh(Number(e.target.value))}
                      className="w-full px-2 py-1 rounded bg-[var(--bg-card)] border border-[var(--border-hairline)] tabular-nums"
                    />
                  </label>
                  <label className="space-y-0.5">
                    <span className="text-[10.5px] text-[var(--text-muted)]">
                      {isZh ? '内存 (%)' : 'RAM (%)'}
                    </span>
                    <input
                      type="number"
                      min="10"
                      max="100"
                      value={memTh}
                      onChange={(e) => setMemTh(Number(e.target.value))}
                      className="w-full px-2 py-1 rounded bg-[var(--bg-card)] border border-[var(--border-hairline)] tabular-nums"
                    />
                  </label>
                  <label className="space-y-0.5">
                    <span className="text-[10.5px] text-[var(--text-muted)]">
                      {isZh ? '磁盘 (%)' : 'Disk (%)'}
                    </span>
                    <input
                      type="number"
                      min="10"
                      max="100"
                      value={diskTh}
                      onChange={(e) => setDiskTh(Number(e.target.value))}
                      className="w-full px-2 py-1 rounded bg-[var(--bg-card)] border border-[var(--border-hairline)] tabular-nums"
                    />
                  </label>
                </div>
              </div>
            </div>
          )}
        </div>

        {/* Footer Buttons */}
        <div className="px-5 py-3 border-t border-[var(--border-hairline)] flex items-center justify-between">
          <button
            type="button"
            onClick={() => (step === 1 ? closeOnboarding(true) : setStep((s) => (s === 3 ? 2 : 1)))}
            className="px-3 py-1.5 rounded-[8px] text-[12px] bg-[var(--bg-well)] text-[var(--text-primary)]"
          >
            {step === 1 ? (isZh ? '暂不引导' : 'Skip') : isZh ? '上一步' : 'Back'}
          </button>

          {step === 1 && (
            <button
              type="button"
              data-testid="onboarding-next-1"
              onClick={goToStep2}
              className="px-4 py-1.5 rounded-[8px] text-[12px] font-semibold bg-[var(--status-accent)] text-white"
            >
              {isZh ? '测试连通性 →' : 'Test Connection →'}
            </button>
          )}
          {step === 2 && (
            <button
              type="button"
              data-testid="onboarding-next-2"
              onClick={() => setStep(3)}
              className="px-4 py-1.5 rounded-[8px] text-[12px] font-semibold bg-[var(--status-accent)] text-white"
            >
              {isZh ? '下一步 →' : 'Next →'}
            </button>
          )}
          {step === 3 && (
            <button
              type="button"
              data-testid="onboarding-finish"
              disabled={finishing}
              onClick={finishOnboarding}
              className="px-4 py-1.5 rounded-[8px] text-[12px] font-semibold bg-[var(--status-ok)] text-white disabled:opacity-60"
            >
              {finishing
                ? isZh ? '保存中…' : 'Saving…'
                : isZh ? '完成并开始监控' : 'Finish & Monitor'}
            </button>
          )}
        </div>
      </div>
    </div>
  );
};
