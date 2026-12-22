import React, { useEffect, useState } from 'react';
import {
  AlertCircle,
  BellOff,
  CheckCircle2,
  Clock,
  FileText,
  History,
  Loader2,
  Plus,
  Trash2,
  WifiOff,
  X,
} from 'lucide-react';
import type { TaskConfig, TaskSourceType, TaskState } from '../types/api';
import { useMoniStore } from '../store/useMoniStore';
import { formatDuration } from '../lib/format';

function taskStateBadge(state: TaskState | undefined, isZh: boolean) {
  switch (state) {
    case 'running':
      return {
        label: isZh ? '运行中' : 'Running',
        cls: 'bg-[var(--status-accent)]/15 text-[var(--status-accent)]',
        Icon: Loader2,
        spin: true,
      };
    case 'succeeded':
      return {
        label: isZh ? '已成功' : 'Succeeded',
        cls: 'bg-[var(--status-ok)]/15 text-[var(--status-ok)]',
        Icon: CheckCircle2,
        spin: false,
      };
    case 'failed':
      return {
        label: isZh ? '异常失败' : 'Failed',
        cls: 'bg-[var(--status-err)]/15 text-[var(--status-err)]',
        Icon: AlertCircle,
        spin: false,
      };
    case 'timed_out':
      return {
        label: isZh ? '已超时' : 'Timed Out',
        cls: 'bg-[var(--status-warn)]/15 text-[var(--status-warn)]',
        Icon: Clock,
        spin: false,
      };
    default:
      return {
        label: isZh ? '无法探测' : 'Unreachable',
        cls: 'bg-[var(--status-muted)]/15 text-[var(--text-muted)]',
        Icon: WifiOff,
        spin: false,
      };
  }
}

export const TasksTab: React.FC = () => {
  const {
    state,
    dispatch,
    saveTask,
    deleteTask,
    dismissTask,
    toggleTaskMuted,
    loadTaskHistory,
  } = useMoniStore();

  const [creating, setCreating] = useState(false);
  const [showHistory, setShowHistory] = useState(false);

  const [name, setName] = useState('');
  const [hostId, setHostId] = useState(state.hosts[0]?.id ?? '');
  const [sourceType, setSourceType] = useState<TaskSourceType>('process');
  const [matchPattern, setMatchPattern] = useState('');
  const [containerName, setContainerName] = useState('');
  const [lockFile, setLockFile] = useState('');
  const [logPath, setLogPath] = useState('');
  const [doneMarker, setDoneMarker] = useState('');
  const [failMarker, setFailMarker] = useState('');
  const [probeCommand, setProbeCommand] = useState('');
  const [expectedMin, setExpectedMin] = useState('0');

  const lang = state.preferences.language;
  const isZh = lang === 'zh-CN';

  useEffect(() => {
    if (!hostId && state.hosts[0]) {
      setHostId(state.hosts[0].id);
    }
  }, [hostId, state.hosts]);

  useEffect(() => {
    if (showHistory) {
      loadTaskHistory();
    }
  }, [showHistory, loadTaskHistory]);

  const hostNameById = (id: string) =>
    state.hosts.find((h) => h.id === id)?.alias ?? id;

  const visibleTasks = state.tasks.filter((t) => {
    const rt = state.taskRuntime[t.id];
    return !(rt?.dismissed);
  });

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!name.trim() || !hostId) return;
    const created = await saveTask({
      name: name.trim(),
      host_id: hostId,
      source_type: sourceType,
      match_pattern: matchPattern.trim(),
      container_name: containerName.trim(),
      lock_file: lockFile.trim(),
      log_path: logPath.trim(),
      done_marker: doneMarker.trim(),
      fail_marker: failMarker.trim(),
      probe_command: probeCommand.trim(),
      expected_duration_sec: Math.max(0, Math.round(Number(expectedMin || 0) * 60)),
    });
    if (created) {
      setName('');
      setMatchPattern('');
      setContainerName('');
      setLockFile('');
      setLogPath('');
      setDoneMarker('');
      setFailMarker('');
      setProbeCommand('');
      setExpectedMin('0');
      setCreating(false);
    }
  };

  return (
    <div className="space-y-2.5" data-testid="tasks-tab-content">
      {/* Toolbar */}
      <div className="flex items-center justify-between gap-2">
        <button
          type="button"
          data-testid="toggle-create-task"
          onClick={() => setCreating((v) => !v)}
          className="px-2.5 py-1 rounded-[7px] text-[11.5px] font-medium bg-[var(--status-accent)] text-white hover:brightness-110 flex items-center gap-1"
        >
          <Plus className="w-3.5 h-3.5" />
          <span>{isZh ? '新建任务监控' : 'Add Task'}</span>
        </button>

        <button
          type="button"
          data-testid="toggle-task-history"
          onClick={() => setShowHistory((v) => !v)}
          className="px-2 py-1 rounded-[7px] text-[11px] bg-[var(--bg-well)] text-[var(--text-secondary)] hover:text-[var(--text-primary)] flex items-center gap-1"
        >
          <History className="w-3.5 h-3.5" />
          <span>{isZh ? '完成历史' : 'History'}</span>
        </button>
      </div>

      {/* Inline Task Creator (T1: 4 sources) */}
      {creating && (
        <form
          onSubmit={handleCreate}
          data-testid="create-task-form"
          className="macos-card p-3 space-y-2 text-[11.5px]"
        >
          <div className="flex items-center justify-between">
            <span className="font-semibold text-[var(--text-primary)]">
              {isZh ? '配置远端后台任务' : 'Configure Background Task'}
            </span>
            <button type="button" onClick={() => setCreating(false)} className="text-[var(--text-muted)]">
              <X className="w-3.5 h-3.5" />
            </button>
          </div>

          <div className="grid grid-cols-2 gap-2">
            <input
              type="text"
              required
              data-testid="task-input-name"
              placeholder={isZh ? '任务名称（如 模型训练）' : 'Task name'}
              value={name}
              onChange={(e) => setName(e.target.value)}
              className="px-2 py-1 rounded-[6px] macos-well text-[var(--text-primary)]"
            />
            <select
              data-testid="task-select-host"
              value={hostId}
              onChange={(e) => setHostId(e.target.value)}
              className="px-2 py-1 rounded-[6px] macos-well text-[var(--text-primary)]"
            >
              {state.hosts.map((h) => (
                <option key={h.id} value={h.id}>
                  {h.alias}
                </option>
              ))}
            </select>
          </div>

          <div className="grid grid-cols-4 gap-1">
            {(['process', 'docker', 'rule', 'probe'] as TaskSourceType[]).map((st) => (
              <button
                key={st}
                type="button"
                data-testid={`task-source-${st}`}
                onClick={() => setSourceType(st)}
                className={`py-1 rounded-[6px] text-[10.5px] font-medium transition ${
                  sourceType === st
                    ? 'bg-[var(--status-accent)] text-white'
                    : 'bg-[var(--bg-well)] text-[var(--text-secondary)]'
                }`}
              >
                {st === 'process'
                  ? isZh ? '进程' : 'Process'
                  : st === 'docker'
                    ? 'Docker'
                    : st === 'rule'
                      ? isZh ? '规则' : 'Rule'
                      : isZh ? '探针' : 'Probe'}
              </button>
            ))}
          </div>

          {sourceType === 'process' && (
            <input
              type="text"
              required
              data-testid="task-input-pattern"
              placeholder={isZh ? '进程名或命令关键字（如 train.py）' : 'Process / command keyword'}
              value={matchPattern}
              onChange={(e) => setMatchPattern(e.target.value)}
              className="w-full px-2 py-1 rounded-[6px] macos-well text-[var(--text-primary)]"
            />
          )}

          {sourceType === 'docker' && (
            <input
              type="text"
              required
              data-testid="task-input-container"
              placeholder={isZh ? '容器名称（如 pytorch-train）' : 'Container name'}
              value={containerName}
              onChange={(e) => setContainerName(e.target.value)}
              className="w-full px-2 py-1 rounded-[6px] macos-well text-[var(--text-primary)]"
            />
          )}

          {sourceType === 'rule' && (
            <div className="space-y-1.5">
              <input
                type="text"
                placeholder={isZh ? '锁文件路径（可选，如 /tmp/job.lock）' : 'Lock file path (optional)'}
                value={lockFile}
                onChange={(e) => setLockFile(e.target.value)}
                className="w-full px-2 py-1 rounded-[6px] macos-well text-[var(--text-primary)]"
              />
              <div className="grid grid-cols-2 gap-1.5">
                <input
                  type="text"
                  placeholder={isZh ? '完成标记文本（如 DONE）' : 'Done marker'}
                  value={doneMarker}
                  onChange={(e) => setDoneMarker(e.target.value)}
                  className="px-2 py-1 rounded-[6px] macos-well text-[var(--text-primary)]"
                />
                <input
                  type="text"
                  placeholder={isZh ? '失败标记文本（如 ERROR）' : 'Fail marker'}
                  value={failMarker}
                  onChange={(e) => setFailMarker(e.target.value)}
                  className="px-2 py-1 rounded-[6px] macos-well text-[var(--text-primary)]"
                />
              </div>
            </div>
          )}

          {sourceType === 'probe' && (
            <input
              type="text"
              required
              data-testid="task-input-probe"
              placeholder={isZh ? '自定义探测命令（如 cat /tmp/train.status）' : 'Probe command'}
              value={probeCommand}
              onChange={(e) => setProbeCommand(e.target.value)}
              className="w-full px-2 py-1 rounded-[6px] macos-well font-mono text-[var(--text-primary)]"
            />
          )}

          <div className="grid grid-cols-2 gap-1.5">
            <input
              type="text"
              data-testid="task-input-logpath"
              placeholder={isZh ? '关联日志路径（可选）' : 'Log path (optional)'}
              value={logPath}
              onChange={(e) => setLogPath(e.target.value)}
              className="px-2 py-1 rounded-[6px] macos-well text-[var(--text-primary)]"
            />
            <input
              type="number"
              min="0"
              placeholder={isZh ? '预期超时（分钟，0不限）' : 'Expected mins (0=off)'}
              value={expectedMin}
              onChange={(e) => setExpectedMin(e.target.value)}
              className="px-2 py-1 rounded-[6px] macos-well text-[var(--text-primary)]"
            />
          </div>

          <div className="flex justify-end gap-1.5 pt-1">
            <button
              type="button"
              onClick={() => setCreating(false)}
              className="px-2.5 py-1 rounded-[6px] bg-[var(--bg-well)] text-[var(--text-secondary)]"
            >
              {isZh ? '取消' : 'Cancel'}
            </button>
            <button
              type="submit"
              data-testid="task-submit-btn"
              className="px-3 py-1 rounded-[6px] bg-[var(--status-accent)] text-white font-medium"
            >
              {isZh ? '保存任务' : 'Save Task'}
            </button>
          </div>
        </form>
      )}

      {/* Active & Recent Task Cards (T2, T3, T4, T5) */}
      {visibleTasks.length === 0 ? (
        <div className="text-center py-8 text-[12px] text-[var(--text-muted)]">
          {isZh
            ? '暂无监控中的后台任务。可点击上方新建，或在主机卡片的进程/容器旁一键加入。'
            : 'No background tasks yet. Add one above or click Watch next to any process or container.'}
        </div>
      ) : (
        <div className="space-y-2">
          {visibleTasks.map((t: TaskConfig) => {
            const rt = state.taskRuntime[t.id];
            const badge = taskStateBadge(rt?.state, isZh);
            const BadgeIcon = badge.Icon;
            const isFinished =
              rt?.state === 'succeeded' || rt?.state === 'failed' || rt?.state === 'timed_out';
            const highlighted = state.focusedTaskId === t.id;

            return (
              <div
                key={t.id}
                data-testid={`task-card-${t.id}`}
                data-task-state={rt?.state ?? 'unreachable'}
                data-highlighted={highlighted ? 'true' : 'false'}
                className="macos-card p-2.5 space-y-2"
              >
                <div className="flex items-start justify-between gap-2">
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center gap-1.5">
                      <span
                        className="text-[12.5px] font-semibold text-[var(--text-primary)] truncate"
                        title={t.name}
                      >
                        {t.name}
                      </span>
                      <span className="text-[10px] px-1.5 py-0.2 rounded bg-[var(--bg-well)] text-[var(--text-secondary)] shrink-0">
                        {hostNameById(t.host_id)}
                      </span>
                    </div>
                    <div className="flex items-center gap-2 text-[10.5px] text-[var(--text-muted)] mt-0.5 tabular-nums">
                      <span>{t.source_type}</span>
                      {rt && rt.elapsed_sec > 0 && (
                        <span>· {formatDuration(rt.elapsed_sec, lang)}</span>
                      )}
                      {rt && rt.cpu_percent > 0 && <span>· CPU {rt.cpu_percent.toFixed(1)}%</span>}
                    </div>
                  </div>

                  <span
                    data-testid={`task-state-${t.id}`}
                    className={`px-2 py-0.5 rounded-full text-[10.5px] font-medium flex items-center gap-1 shrink-0 ${badge.cls}`}
                  >
                    <BadgeIcon className={`w-3 h-3 ${badge.spin ? 'animate-spin' : ''}`} />
                    {badge.label}
                  </span>
                </div>

                {/* Output Summary */}
                {rt?.summary && (
                  <div
                    className="text-[11px] font-mono text-[var(--text-secondary)] bg-[var(--bg-well)] rounded-[6px] px-2 py-1 truncate"
                    title={rt.summary}
                  >
                    {rt.summary}
                  </div>
                )}

                {/* T3 Simplified Progress Bar */}
                {rt?.progress_percent !== null && rt?.progress_percent !== undefined && (
                  <div className="space-y-1" data-testid={`task-progress-${t.id}`}>
                    <div className="flex items-center justify-between text-[10px] text-[var(--text-secondary)] tabular-nums">
                      <span className="truncate">{rt.progress_label || (isZh ? '进度' : 'Progress')}</span>
                      <span className="font-semibold">{rt.progress_percent.toFixed(0)}%</span>
                    </div>
                    <div className="h-1.5 rounded-full bg-black/8 dark:bg-white/10 overflow-hidden">
                      <div
                        className="h-full rounded-full transition-all"
                        style={{
                          width: `${Math.min(100, Math.max(0, rt.progress_percent))}%`,
                          backgroundColor:
                            rt.state === 'failed'
                              ? 'var(--status-err)'
                              : rt.state === 'succeeded'
                                ? 'var(--status-ok)'
                                : 'var(--status-accent)',
                        }}
                      />
                    </div>
                  </div>
                )}

                {/* Task Card Actions (T4 Logs, T5 Dismiss, Mute, Delete) */}
                <div className="flex items-center justify-between gap-1.5 pt-0.5">
                  <div className="flex items-center gap-1.5">
                    {(t.log_path || t.source_type === 'docker' || t.source_type === 'probe') && (
                      <button
                        type="button"
                        data-testid={`task-logs-btn-${t.id}`}
                        onClick={() => dispatch({ type: 'SET_LOG_VIEWER_TASK', payload: t })}
                        className="px-2 py-0.5 rounded-[6px] text-[10.5px] bg-[var(--bg-well)] hover:brightness-95 text-[var(--text-primary)] flex items-center gap-1"
                      >
                        <FileText className="w-3 h-3" />
                        <span>{isZh ? '查看日志' : 'Logs'}</span>
                      </button>
                    )}
                    <button
                      type="button"
                      data-testid={`task-mute-btn-${t.id}`}
                      onClick={() => toggleTaskMuted(t)}
                      className={`px-2 py-0.5 rounded-[6px] text-[10.5px] flex items-center gap-1 ${
                        t.muted
                          ? 'bg-[var(--status-warn)]/15 text-[var(--status-warn)]'
                          : 'bg-[var(--bg-well)] text-[var(--text-secondary)]'
                      }`}
                    >
                      <BellOff className="w-3 h-3" />
                      <span>{t.muted ? (isZh ? '已静音' : 'Muted') : isZh ? '静音' : 'Mute'}</span>
                    </button>
                  </div>

                  <div className="flex items-center gap-1">
                    {isFinished && (
                      <button
                        type="button"
                        data-testid={`task-dismiss-btn-${t.id}`}
                        onClick={() => dismissTask(t.id)}
                        className="px-2 py-0.5 rounded-[6px] text-[10.5px] bg-[var(--status-ok)]/15 text-[var(--status-ok)] font-medium"
                      >
                        {isZh ? '确认清除' : 'Clear'}
                      </button>
                    )}
                    <button
                      type="button"
                      data-testid={`task-delete-btn-${t.id}`}
                      onClick={() => deleteTask(t.id)}
                      className="p-1 rounded hover:bg-[var(--status-err)]/15 text-[var(--text-muted)] hover:text-[var(--status-err)]"
                      title={isZh ? '删除任务' : 'Delete task'}
                    >
                      <Trash2 className="w-3 h-3" />
                    </button>
                  </div>
                </div>
              </div>
            );
          })}
        </div>
      )}

      {/* T5 Task Completion History */}
      {showHistory && (
        <div
          data-testid="task-history-section"
          className="macos-well rounded-[10px] p-2.5 space-y-1.5"
        >
          <div className="text-[11px] font-semibold text-[var(--text-primary)]">
            {isZh ? '近期任务完成记录' : 'Recent Task Completion History'}
          </div>
          {state.taskHistory.length === 0 ? (
            <div className="text-[11px] text-[var(--text-muted)]">
              {isZh ? '暂无已完成任务记录' : 'No completed tasks recorded yet'}
            </div>
          ) : (
            <div className="space-y-1 max-h-40 overflow-y-auto macos-scroll">
              {state.taskHistory.map((h) => (
                <div
                  key={h.id}
                  className="flex items-center justify-between gap-2 text-[10.5px] py-1 border-b border-[var(--border-hairline)] last:border-b-0"
                >
                  <div className="min-w-0">
                    <div className="font-medium text-[var(--text-primary)] truncate">
                      {h.task_name} <span className="text-[var(--text-muted)]">({h.host_alias})</span>
                    </div>
                    <div className="text-[9.5px] text-[var(--text-muted)] tabular-nums">
                      {new Date(h.started_at).toLocaleTimeString()} → {new Date(h.ended_at).toLocaleTimeString()} ·{' '}
                      {formatDuration(h.duration_sec, lang)}
                    </div>
                  </div>
                  <span
                    className={`px-1.5 py-0.5 rounded text-[10px] shrink-0 ${
                      h.final_state === 'succeeded'
                        ? 'bg-[var(--status-ok)]/15 text-[var(--status-ok)]'
                        : 'bg-[var(--status-err)]/15 text-[var(--status-err)]'
                    }`}
                  >
                    {h.final_state}
                  </span>
                </div>
              ))}
            </div>
          )}
        </div>
      )}
    </div>
  );
};
