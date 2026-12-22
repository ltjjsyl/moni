import React, { useCallback, useEffect, useState } from 'react';
import { AlertTriangle, Copy, RefreshCw, X } from 'lucide-react';
import type { TaskLogResponse } from '../types/api';
import { useMoniStore } from '../store/useMoniStore';
import { api } from '../lib/api';
import { pickLocalized } from '../lib/i18n';

export const LogViewerModal: React.FC = () => {
  const { state, dispatch, handleApiError, showStatusMessage } = useMoniStore();
  const task = state.logViewerTask;

  const [lines, setLines] = useState(100);
  const [loading, setLoading] = useState(false);
  const [data, setData] = useState<TaskLogResponse | null>(null);

  const lang = state.preferences.language;
  const isZh = lang === 'zh-CN';

  const fetchLogs = useCallback(async () => {
    if (!task) return;
    setLoading(true);
    try {
      const res = await api.getTaskLogs(task.id, lines);
      setData(res);
    } catch (err) {
      handleApiError(err);
      dispatch({ type: 'SET_LOG_VIEWER_TASK', payload: null });
    } finally {
      setLoading(false);
    }
  }, [task, lines, handleApiError, dispatch]);

  useEffect(() => {
    if (task) {
      fetchLogs();
    } else {
      setData(null);
    }
  }, [task, fetchLogs]);

  if (!task) return null;

  const copyAll = async () => {
    const text = (data?.lines ?? []).join('\n');
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text);
    }
    showStatusMessage(isZh ? '已复制日志内容' : 'Copied log tail to clipboard', 'success');
  };

  return (
    <div
      data-testid="log-viewer-modal"
      className="fixed inset-0 z-50 bg-black/45 backdrop-blur-xs flex items-center justify-center p-4"
    >
      <div className="macos-glass-popover w-full max-w-[640px] max-h-[80vh] rounded-[14px] flex flex-col overflow-hidden">
        {/* Header */}
        <div className="px-4 py-3 border-b border-[var(--border-hairline)] flex items-center justify-between gap-2">
          <div className="min-w-0">
            <h3 className="text-[13.5px] font-semibold text-[var(--text-primary)] truncate">
              {task.name} — {isZh ? '只读日志预览' : 'Read-Only Log Tail'}
            </h3>
            <div className="text-[11px] font-mono text-[var(--text-muted)] truncate">
              {task.log_path || (task.container_name ? `docker://${task.container_name}` : 'probe')}
            </div>
          </div>

          <div className="flex items-center gap-1.5 shrink-0">
            <select
              data-testid="log-lines-select"
              value={lines}
              onChange={(e) => setLines(Number(e.target.value))}
              className="text-[11px] px-2 py-1 rounded-[6px] macos-well text-[var(--text-primary)]"
            >
              <option value={50}>50 {isZh ? '行' : 'lines'}</option>
              <option value={100}>100 {isZh ? '行' : 'lines'}</option>
              <option value={200}>200 {isZh ? '行' : 'lines'}</option>
            </select>

            <button
              type="button"
              data-testid="log-refresh-btn"
              onClick={fetchLogs}
              disabled={loading}
              className="p-1.5 rounded-[6px] bg-[var(--bg-well)] hover:brightness-95 text-[var(--text-primary)]"
              title={isZh ? '刷新' : 'Refresh'}
            >
              <RefreshCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin' : ''}`} />
            </button>

            <button
              type="button"
              data-testid="log-copy-btn"
              onClick={copyAll}
              className="px-2 py-1 rounded-[6px] text-[11px] bg-[var(--bg-well)] hover:brightness-95 text-[var(--text-primary)] flex items-center gap-1"
            >
              <Copy className="w-3 h-3" />
              <span>{isZh ? '复制' : 'Copy'}</span>
            </button>

            <button
              type="button"
              data-testid="log-close-btn"
              onClick={() => dispatch({ type: 'SET_LOG_VIEWER_TASK', payload: null })}
              className="p-1.5 rounded-[6px] hover:bg-black/10 dark:hover:bg-white/10 text-[var(--text-muted)]"
            >
              <X className="w-4 h-4" />
            </button>
          </div>
        </div>

        {/* Truncation Notice (EC5) */}
        {data?.truncated && (
          <div
            data-testid="log-truncated-banner"
            className="px-4 py-1.5 bg-[var(--status-warn)]/12 border-b border-[var(--status-warn)]/25 text-[11px] text-[var(--status-warn)] flex items-center gap-1.5"
          >
            <AlertTriangle className="w-3.5 h-3.5 shrink-0" />
            <span>
              {isZh
                ? '输出较长，已自动截断，仅展示最新部分。'
                : 'Output was truncated automatically; showing latest portion only.'}
            </span>
          </div>
        )}

        {/* Body */}
        <div className="flex-1 overflow-y-auto macos-scroll p-3 bg-black/5 dark:bg-black/35">
          {data?.error ? (
            <div
              data-testid="log-error-box"
              className="rounded-[10px] p-3 bg-[var(--status-err)]/10 border border-[var(--status-err)]/25 text-[12px] space-y-1"
            >
              <div className="font-semibold text-[var(--status-err)]">
                {pickLocalized(lang, data.error.message_zh, data.error.message_en)}
              </div>
              <div className="text-[11px] text-[var(--text-secondary)]">
                {pickLocalized(lang, data.error.hint_zh, data.error.hint_en)}
              </div>
            </div>
          ) : loading && !data ? (
            <div className="text-center py-10 text-[12px] text-[var(--text-muted)]">
              {isZh ? '正在读取远端日志尾部…' : 'Fetching remote log tail…'}
            </div>
          ) : (
            <pre
              data-testid="log-content-pre"
              className="font-mono text-[11px] leading-relaxed text-[var(--text-primary)] whitespace-pre-wrap break-all"
            >
              {(data?.lines ?? []).length > 0
                ? data!.lines.join('\n')
                : isZh
                  ? '（日志为空）'
                  : '(empty log)'}
            </pre>
          )}
        </div>
      </div>
    </div>
  );
};
