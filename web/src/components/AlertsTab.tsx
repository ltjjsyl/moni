import React from 'react';
import { AlertTriangle, Bell, CheckCheck, CheckCircle2, ExternalLink } from 'lucide-react';
import { useMoniStore } from '../store/useMoniStore';
import { pickLocalized } from '../lib/i18n';
import { formatRelativeTime } from '../lib/format';

export const AlertsTab: React.FC = () => {
  const { state, markAlertsRead, focusTarget, openSettings } = useMoniStore();
  const lang = state.preferences.language;
  const isZh = lang === 'zh-CN';

  return (
    <div className="space-y-2.5" data-testid="alerts-tab-content">
      <div className="flex items-center justify-between gap-2">
        <span className="text-[11.5px] text-[var(--text-secondary)]">
          {isZh
            ? `未读告警 ${state.alertsUnread} 条`
            : `${state.alertsUnread} unread alert(s)`}
        </span>
        <div className="flex items-center gap-1.5">
          {state.alertsUnread > 0 && (
            <button
              type="button"
              data-testid="alerts-mark-all-read"
              onClick={() => markAlertsRead()}
              className="px-2 py-1 rounded-[6px] text-[11px] bg-[var(--bg-well)] text-[var(--text-primary)] flex items-center gap-1"
            >
              <CheckCheck className="w-3 h-3" />
              <span>{isZh ? '全部已读' : 'Mark All Read'}</span>
            </button>
          )}
          <button
            type="button"
            onClick={() => openSettings('alerts')}
            className="px-2 py-1 rounded-[6px] text-[11px] bg-[var(--status-accent)]/12 text-[var(--status-accent)] font-medium"
          >
            {isZh ? '告警规则' : 'Rules'}
          </button>
        </div>
      </div>

      {state.alertEvents.length === 0 ? (
        <div className="py-10 text-center space-y-2">
          <Bell className="w-7 h-7 mx-auto text-[var(--text-muted)] opacity-60" />
          <div className="text-[12px] text-[var(--text-muted)]">
            {isZh ? '暂无告警事件，一切运行平稳' : 'No alert events — all systems steady'}
          </div>
        </div>
      ) : (
        <div className="space-y-1.5">
          {state.alertEvents.map((ev) => {
            const title = pickLocalized(lang, ev.title_zh, ev.title_en);
            const body = pickLocalized(lang, ev.body_zh, ev.body_en);
            const isRecovery = ev.category === 'host_recovery' || ev.category === 'task_succeeded';
            return (
              <div
                key={ev.id}
                data-testid={`alert-event-${ev.id}`}
                onClick={() => {
                  markAlertsRead([ev.id]);
                  if (ev.host_id || ev.task_id) {
                    focusTarget({ hostId: ev.host_id || undefined, taskId: ev.task_id || undefined });
                  }
                }}
                className={`macos-card p-2.5 cursor-pointer space-y-1 ${
                  !ev.read && !ev.suppressed_reason ? 'border-l-2 border-l-[var(--status-accent)]' : ''
                }`}
              >
                <div className="flex items-start justify-between gap-2">
                  <div className="flex items-center gap-1.5 min-w-0">
                    {isRecovery ? (
                      <CheckCircle2 className="w-3.5 h-3.5 text-[var(--status-ok)] shrink-0" />
                    ) : (
                      <AlertTriangle
                        className={`w-3.5 h-3.5 shrink-0 ${
                          ev.severity === 'critical'
                            ? 'text-[var(--status-err)]'
                            : 'text-[var(--status-warn)]'
                        }`}
                      />
                    )}
                    <span className="text-[12px] font-semibold text-[var(--text-primary)] truncate">
                      {title}
                    </span>
                  </div>
                  <span className="text-[10px] text-[var(--text-muted)] shrink-0 tabular-nums">
                    {formatRelativeTime(ev.timestamp, lang)}
                  </span>
                </div>

                <div className="text-[11px] text-[var(--text-secondary)] leading-snug">{body}</div>

                <div className="flex items-center justify-between pt-0.5 text-[10px]">
                  <div className="flex items-center gap-1.5">
                    {ev.suppressed_reason && (
                      <span className="px-1.5 py-0.2 rounded bg-[var(--bg-well)] text-[var(--text-muted)]">
                        {isZh ? `已降噪: ${ev.suppressed_reason}` : `Suppressed: ${ev.suppressed_reason}`}
                      </span>
                    )}
                    {ev.webhook_sent && (
                      <span className="px-1.5 py-0.2 rounded bg-[var(--status-ok)]/15 text-[var(--status-ok)]">
                        Webhook ✓
                      </span>
                    )}
                  </div>
                  {(ev.host_id || ev.task_id) && (
                    <span className="text-[var(--status-accent)] flex items-center gap-0.5">
                      {isZh ? '定位' : 'Locate'} <ExternalLink className="w-2.5 h-2.5" />
                    </span>
                  )}
                </div>
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
};
