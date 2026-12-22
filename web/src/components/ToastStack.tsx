import React from 'react';
import { AlertTriangle, CheckCircle2, Info, X } from 'lucide-react';
import { useMoniStore } from '../store/useMoniStore';
import { pickLocalized } from '../lib/i18n';

export const ToastStack: React.FC = () => {
  const { state, dispatch, focusTarget } = useMoniStore();
  const lang = state.preferences.language;

  if (state.toasts.length === 0) return null;

  return (
    <div
      data-testid="notification-toast-stack"
      className="fixed top-9 right-3 z-50 flex flex-col gap-2 w-[330px] pointer-events-none"
    >
      {state.toasts.map((ev) => {
        const title = pickLocalized(lang, ev.title_zh, ev.title_en);
        const body = pickLocalized(lang, ev.body_zh, ev.body_en);
        const Icon =
          ev.severity === 'critical'
            ? AlertTriangle
            : ev.severity === 'warning'
              ? AlertTriangle
              : ev.category === 'host_recovery' || ev.category === 'task_succeeded'
                ? CheckCircle2
                : Info;
        const accent =
          ev.severity === 'critical'
            ? 'text-[var(--status-err)]'
            : ev.severity === 'warning'
              ? 'text-[var(--status-warn)]'
              : 'text-[var(--status-ok)]';

        return (
          <div
            key={ev.id}
            data-testid={`alert-toast-${ev.id}`}
            role="button"
            tabIndex={0}
            onClick={() => {
              focusTarget({ hostId: ev.host_id || undefined, taskId: ev.task_id || undefined });
              dispatch({ type: 'DISMISS_TOAST', payload: ev.id });
            }}
            onKeyDown={(e) => {
              if (e.key === 'Enter' || e.key === ' ') {
                focusTarget({ hostId: ev.host_id || undefined, taskId: ev.task_id || undefined });
                dispatch({ type: 'DISMISS_TOAST', payload: ev.id });
              }
            }}
            className="macos-glass-menu pointer-events-auto rounded-[12px] p-3 flex items-start gap-2.5 cursor-pointer hover:brightness-105 transition"
          >
            <Icon className={`w-4 h-4 mt-0.5 shrink-0 ${accent}`} />
            <div className="min-w-0 flex-1">
              <div className="text-[12.5px] font-semibold text-[var(--text-primary)] truncate">
                {title}
              </div>
              <div className="text-[11.5px] text-[var(--text-secondary)] line-clamp-2 mt-0.5">
                {body}
              </div>
            </div>
            <button
              type="button"
              aria-label="Close"
              onClick={(e) => {
                e.stopPropagation();
                dispatch({ type: 'DISMISS_TOAST', payload: ev.id });
              }}
              className="p-0.5 rounded hover:bg-black/10 dark:hover:bg-white/10 text-[var(--text-muted)]"
            >
              <X className="w-3.5 h-3.5" />
            </button>
          </div>
        );
      })}
    </div>
  );
};
