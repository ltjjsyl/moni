import React from 'react';
import { Crown, X } from 'lucide-react';
import { useMoniStore } from '../store/useMoniStore';
import { pickLocalized } from '../lib/i18n';

export const ProUpgradeModal: React.FC = () => {
  const { state, dispatch, openSettings } = useMoniStore();
  if (!state.proPrompt) return null;
  const isZh = state.preferences.language === 'zh-CN';
  const msg = pickLocalized(
    state.preferences.language,
    state.proPrompt.messageZh,
    state.proPrompt.messageEn,
  );

  const close = () => dispatch({ type: 'SET_PRO_PROMPT', payload: null });

  return (
    <div
      data-testid="pro-upgrade-modal"
      className="fixed inset-0 z-50 bg-black/45 backdrop-blur-xs flex items-center justify-center p-4"
    >
      <div className="macos-glass-popover w-full max-w-[360px] rounded-[14px] p-4 space-y-3">
        <div className="flex items-start justify-between gap-2">
          <div className="flex items-center gap-2 text-[var(--pro-accent)]">
            <Crown className="w-5 h-5" />
            <h3 className="text-[14px] font-semibold text-[var(--text-primary)]">
              {isZh ? '需要 Moni Pro 权益' : 'Moni Pro Required'}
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

        <p className="text-[12.5px] text-[var(--text-secondary)] leading-relaxed">{msg}</p>

        <div className="flex items-center justify-end gap-2 pt-1">
          <button
            type="button"
            onClick={close}
            className="px-3 py-1.5 rounded-[8px] text-[12px] bg-[var(--bg-well)] text-[var(--text-primary)]"
          >
            {isZh ? '稍后再说' : 'Later'}
          </button>
          <button
            type="button"
            data-testid="pro-upgrade-open-license"
            onClick={() => {
              close();
              openSettings('license');
            }}
            className="px-3.5 py-1.5 rounded-[8px] text-[12px] font-semibold bg-[var(--pro-accent)] text-white hover:brightness-110"
          >
            {isZh ? '前往解锁 Pro' : 'Unlock Pro'}
          </button>
        </div>
      </div>
    </div>
  );
};
