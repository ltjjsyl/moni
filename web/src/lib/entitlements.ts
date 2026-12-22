import type { LicenseStatus, LicenseTier } from '../types/api';

export interface Entitlements {
  tier: LicenseTier;
  isPro: boolean;
  maxHosts: number; // Infinity for pro
  maxTasks: number; // Infinity for pro
  gpuView: boolean;
  dockerView: boolean;
  logTail: boolean;
  customActions: boolean;
  advancedTasks: boolean;
  advancedAlerts: boolean;
  tagGrouping: boolean;
  trends: boolean;
  batteryDownclock: boolean;
  configPortability: boolean;
  menubarCompact: boolean;
  webhook: boolean;
}

export function resolveEntitlements(
  license: LicenseStatus | null | undefined,
  fallbackTier: LicenseTier = 'free',
): Entitlements {
  const tier: LicenseTier = license?.tier ?? fallbackTier;
  const isPro = tier === 'pro';
  const f = license?.features ?? {};
  const has = (key: string) => (typeof f[key] === 'boolean' ? f[key] : isPro);

  return {
    tier,
    isPro,
    maxHosts: isPro ? Infinity : (license?.max_hosts && license.max_hosts > 0 ? license.max_hosts : 1),
    maxTasks: isPro ? Infinity : (license?.max_tasks && license.max_tasks > 0 ? license.max_tasks : 1),
    gpuView: has('gpu_view'),
    dockerView: has('docker_view'),
    logTail: has('log_tail'),
    customActions: has('custom_actions'),
    advancedTasks: has('advanced_tasks'),
    advancedAlerts: has('advanced_alerts'),
    tagGrouping: has('tag_grouping'),
    trends: has('trends'),
    batteryDownclock: has('battery_downclock'),
    configPortability: has('config_portability'),
    menubarCompact: has('menubar_compact'),
    webhook: has('webhook'),
  };
}

export interface LicenseComparisonRow {
  id: string;
  module_zh: string;
  module_en: string;
  free_zh: string;
  free_en: string;
  pro_zh: string;
  pro_en: string;
}

// Exact 8-row Free vs Pro matrix from ORIGINAL_REQUEST.md §5 (lines 122-130)
export const LICENSE_COMPARISON_ROWS: LicenseComparisonRow[] = [
  {
    id: 'hosts',
    module_zh: '可监控主机数',
    module_en: 'Monitored Hosts',
    free_zh: '1 台',
    free_en: '1 host',
    pro_zh: '不限数量',
    pro_en: 'Unlimited',
  },
  {
    id: 'base_metrics',
    module_zh: '基础硬件指标（CPU/内存/负载/磁盘/Uptime）',
    module_en: 'Base Hardware Metrics (CPU / RAM / Load / Disk / Uptime)',
    free_zh: '支持',
    free_en: 'Included',
    pro_zh: '支持',
    pro_en: 'Included',
  },
  {
    id: 'base_alerts',
    module_zh: '基础离线与阈值通知',
    module_en: 'Basic Offline & Threshold Notifications',
    free_zh: '支持',
    free_en: 'Included',
    pro_zh: '支持',
    pro_en: 'Included',
  },
  {
    id: 'tasks',
    module_zh: '后台任务监控',
    module_en: 'Background Task Monitoring',
    free_zh: '最多 1 个基础进程监控',
    free_en: 'Up to 1 basic process monitor',
    pro_zh: '不限数量（含容器健康、自定义探针、进度与历史记录）',
    pro_en: 'Unlimited (Docker health, custom probes, progress & history)',
  },
  {
    id: 'gpu_docker',
    module_zh: 'GPU 与 Docker 容器视图',
    module_en: 'GPU & Docker Container Views',
    free_zh: '预览或关闭',
    free_en: 'Preview / locked',
    pro_zh: '完整解锁',
    pro_en: 'Fully unlocked',
  },
  {
    id: 'logs_actions',
    module_zh: '日志尾部预览与自定义快捷命令',
    module_en: 'Log Tail Preview & Custom Quick Actions',
    free_zh: '不含或仅内置只读动作',
    free_en: 'Built-in actions only',
    pro_zh: '完整解锁（含二次确认保护）',
    pro_en: 'Fully unlocked (with confirmation guardrail)',
  },
  {
    id: 'alerts_grouping',
    module_zh: '多级告警规则 / 冷却 / 独立静音 / 分组标签',
    module_en: 'Advanced Alert Rules / Cooldown / Per-Item Mute / Tag Groups',
    free_zh: '基础开关',
    free_en: 'Basic toggles',
    pro_zh: '完整解锁',
    pro_en: 'Fully unlocked',
  },
  {
    id: 'battery_trends_export',
    module_zh: '电池降频、趋势图与配置导入导出',
    module_en: 'Battery Downclock, Sparklines & Config Export/Import',
    free_zh: '基础刷新档位',
    free_en: 'Base refresh presets',
    pro_zh: '完整解锁',
    pro_en: 'Fully unlocked',
  },
];
