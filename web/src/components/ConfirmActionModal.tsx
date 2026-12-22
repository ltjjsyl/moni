import React, { useState } from 'react';
import { ShieldAlert, Terminal, X } from 'lucide-react';
import { useMoniStore } from '../store/useMoniStore';

export const ConfirmActionModal: React.FC = () => {
  const { state, dispatch, executeQuickAction } = useMoniStore();
  const [busy, setBusy] = useState(false);

  if (!state.confirmAction) return null;
  const { host, action } = state.confirmAction;
  const isZh = state.preferences.language === 'zh-CN';

  const close = () => {
    if (!busy) dispatch({ type: 'SET_CONFIRM_ACTION', payload: null });
  };

  const confirmRun = async () => {
    setBusy(true);
    try {
      await executeQuickAction(host, action, true);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div
      data-testid="confirm-action-modal"
      className="fixed inset-0 z-50 bg-black/45 backdrop-blur-xs flex items-center justify-center p-4"
    >
      <div className="macos-glass-popover w-full max-w-[380px] rounded-[14px] p-4 space-y-3">
        <div className="flex items-start justify-between gap-2">
          <div className="flex items-center gap-2 text-[var(--status-warn)]">
            <ShieldAlert className="w-5 h-5 shrink-0" />
            <h3 className="text-[14px] font-semibold text-[var(--text-primary)]">
              {isZh ? '执行前二次确认' : 'Confirm Remote Command'}
            </h3>
          </div>
          <button
            type="button"
            onClick={close}
            className="p-1 rounded-md hover:bg-black/10 dark:hover:bg-white/10 text-[var(--text-muted)]"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        <p className="text-[12.5px] text-[var(--text-secondary)] leading-relaxed">
          {isZh
            ? '即将对目标主机执行自定义命令，请确认主机名无误以防误操作生产节点：'
            : 'You are about to execute a custom command on the target host. Verify the host name before continuing:'}
        </p>

        <div className="macos-well rounded-[9px] p-2.5 space-y-1.5 text-[12px]">
          <div className="flex items-center justify-between">
            <span className="text-[var(--text-muted)]">{isZh ? '目标主机' : 'Target Host'}</span>
            <span
              data-testid="confirm-target-host"
              className="font-semibold text-[var(--status-err)] bg-[var(--status-err)]/10 px-2 py-0.5 rounded"
            >
              {host.alias}
            </span>
          </div>
          <div className="flex items-center justify-between">
            <span className="text-[var(--text-muted)]">{isZh ? '动作名称' : 'Action'}</span>
            <span className="font-medium text-[var(--text-primary)]">{action.name}</span>
          </div>
          <div className="pt-1 border-t border-[var(--border-hairline)]">
            <div className="flex items-center gap-1 text-[11px] text-[var(--text-muted)] mb-1">
              <Terminal className="w-3 h-3" />
              <span>{isZh ? '命令内容' : 'Command'}</span>
            </div>
            <pre className="font-mono text-[11px] bg-black/5 dark:bg-black/30 rounded p-2 overflow-x-auto text-[var(--text-primary)]">
              {action.command}
            </pre>
          </div>
        </div>

        <div className="flex items-center justify-end gap-2 pt-1">
          <button
            type="button"
            data-testid="confirm-action-cancel"
            onClick={close}
            disabled={busy}
            className="px-3 py-1.5 rounded-[8px] text-[12px] font-medium bg-[var(--bg-well)] hover:brightness-95 text-[var(--text-primary)]"
          >
            {isZh ? '取消' : 'Cancel'}
          </button>
          <button
            type="button"
            data-testid="confirm-action-submit"
            onClick={confirmRun}
            disabled={busy}
            className="px-3.5 py-1.5 rounded-[8px] text-[12px] font-semibold bg-[var(--status-err)] text-white hover:brightness-110 disabled:opacity-60"
          >
            {busy
              ? isZh
                ? '执行中…'
                : 'Running…'
              : isZh
                ? `确认在 ${host.alias} 执行`
                : `Run on ${host.alias}`}
          </button>
        </div>
      </div>
    </div>
  );
};
