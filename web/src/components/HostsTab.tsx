import React, { useMemo, useState } from 'react';
import { Plus, Search, Server, Sparkles } from 'lucide-react';
import { useMoniStore } from '../store/useMoniStore';
import { HostCard } from './HostCard';

export const HostsTab: React.FC = () => {
  const { state, reorderHosts, openSettings, openOnboarding } = useMoniStore();
  const [search, setSearch] = useState('');
  const [activeTag, setActiveTag] = useState<string>('__all__');
  const [draggedId, setDraggedId] = useState<string | null>(null);

  const isZh = state.preferences.language === 'zh-CN';

  const allTags = useMemo(() => {
    const s = new Set<string>();
    for (const h of state.hosts) {
      for (const tg of h.tags) {
        if (tg.trim()) s.add(tg.trim());
      }
    }
    return Array.from(s);
  }, [state.hosts]);

  const sortedHosts = useMemo(() => {
    const list = [...state.hosts].sort((a, b) => {
      if (a.pinned !== b.pinned) return a.pinned ? -1 : 1;
      return a.sort_order - b.sort_order;
    });
    return list.filter((h) => {
      if (activeTag !== '__all__' && !h.tags.includes(activeTag)) return false;
      if (search.trim()) {
        const q = search.trim().toLowerCase();
        const hay = `${h.alias} ${h.hostname} ${h.username} ${h.tags.join(' ')}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });
  }, [state.hosts, activeTag, search]);

  const showFilterBar = state.hosts.length > 5 || allTags.length > 0;

  const handleDropOn = (targetId: string) => {
    if (!draggedId || draggedId === targetId) return;
    const ids = state.hosts.map((h) => h.id);
    const fromIdx = ids.indexOf(draggedId);
    const toIdx = ids.indexOf(targetId);
    if (fromIdx < 0 || toIdx < 0) return;
    ids.splice(fromIdx, 1);
    ids.splice(toIdx, 0, draggedId);
    setDraggedId(null);
    reorderHosts(ids);
  };

  if (state.hosts.length === 0) {
    return (
      <div className="py-10 px-4 text-center space-y-3" data-testid="hosts-empty-state">
        <div className="w-11 h-11 rounded-2xl bg-[var(--status-accent)]/12 text-[var(--status-accent)] mx-auto flex items-center justify-center">
          <Server className="w-5 h-5" />
        </div>
        <div className="space-y-1">
          <div className="text-[13.5px] font-semibold text-[var(--text-primary)]">
            {isZh ? '尚未添加监控主机' : 'No Monitored Hosts Yet'}
          </div>
          <div className="text-[11.5px] text-[var(--text-secondary)]">
            {isZh
              ? '自动导入本机 ~/.ssh/config 或添加首台服务器，1 分钟内查看实时指标'
              : 'Import from ~/.ssh/config or add your first server to see live metrics in under 2 minutes'}
          </div>
        </div>
        <div className="flex items-center justify-center gap-2 pt-1">
          <button
            type="button"
            data-testid="empty-open-onboarding"
            onClick={openOnboarding}
            className="px-3 py-1.5 rounded-[8px] text-[12px] font-semibold bg-[var(--status-accent)] text-white flex items-center gap-1.5"
          >
            <Sparkles className="w-3.5 h-3.5" />
            <span>{isZh ? '3 步快速接入' : '3-Step Quick Setup'}</span>
          </button>
          <button
            type="button"
            onClick={() => openSettings('hosts')}
            className="px-3 py-1.5 rounded-[8px] text-[12px] bg-[var(--bg-well)] text-[var(--text-primary)] flex items-center gap-1"
          >
            <Plus className="w-3.5 h-3.5" />
            <span>{isZh ? '手动添加' : 'Add Manually'}</span>
          </button>
        </div>
      </div>
    );
  }

  return (
    <div className="space-y-2" data-testid="hosts-tab-content">
      {/* P7 Tag Grouping & Keyword Search Bar */}
      {showFilterBar && (
        <div className="space-y-1.5">
          <div className="relative">
            <Search className="w-3.5 h-3.5 text-[var(--text-muted)] absolute left-2.5 top-1/2 -translate-y-1/2" />
            <input
              type="text"
              data-testid="host-search-input"
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder={isZh ? '搜索主机名、地址或标签…' : 'Filter by alias, host, or tag…'}
              className="w-full pl-7 pr-2.5 py-1 text-[11.5px] rounded-[8px] macos-well text-[var(--text-primary)] placeholder:text-[var(--text-muted)] focus:outline-none focus:border-[var(--status-accent)]"
            />
          </div>
          {allTags.length > 0 && (
            <div className="flex items-center gap-1 overflow-x-auto pb-0.5" data-testid="host-tag-pills">
              <button
                type="button"
                onClick={() => setActiveTag('__all__')}
                className={`px-2 py-0.5 rounded-full text-[10.5px] shrink-0 transition ${
                  activeTag === '__all__'
                    ? 'bg-[var(--status-accent)] text-white font-medium'
                    : 'bg-[var(--bg-well)] text-[var(--text-secondary)] hover:brightness-95'
                }`}
              >
                {isZh ? `全部 (${state.hosts.length})` : `All (${state.hosts.length})`}
              </button>
              {allTags.map((tag) => (
                <button
                  key={tag}
                  type="button"
                  data-testid={`tag-pill-${tag}`}
                  onClick={() => setActiveTag(tag)}
                  className={`px-2 py-0.5 rounded-full text-[10.5px] shrink-0 transition ${
                    activeTag === tag
                      ? 'bg-[var(--status-accent)] text-white font-medium'
                      : 'bg-[var(--bg-well)] text-[var(--text-secondary)] hover:brightness-95'
                  }`}
                >
                  {tag}
                </button>
              ))}
            </div>
          )}
        </div>
      )}

      {/* Host Cards */}
      <div className="space-y-2">
        {sortedHosts.map((host) => (
          <HostCard
            key={host.id}
            host={host}
            runtime={state.runtime[host.id]}
            expanded={Boolean(state.expandedHostIds[host.id])}
            highlighted={state.focusedHostId === host.id}
            onDragStart={() => setDraggedId(host.id)}
            onDragOver={(e) => e.preventDefault()}
            onDrop={() => handleDropOn(host.id)}
          />
        ))}
        {sortedHosts.length === 0 && (
          <div className="text-center py-6 text-[11.5px] text-[var(--text-muted)]">
            {isZh ? '没有匹配当前筛选条件的主机' : 'No hosts match the current filter'}
          </div>
        )}
      </div>
    </div>
  );
};
