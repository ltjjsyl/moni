import React, {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useReducer,
  useRef,
} from 'react';
import type {
  AlertEvent,
  AlertRuleConfig,
  AlertRuleUpdatePayload,
  AppStateResponse,
  HostConfig,
  HostRuntimeState,
  HostUpsertPayload,
  LicenseStatus,
  MenuBarSummary,
  Preferences,
  PreferencesUpdatePayload,
  QuickActionConfig,
  QuickActionResult,
  QuickActionUpsertPayload,
  SystemLifecycleState,
  TaskConfig,
  TaskHistoryEntry,
  TaskRuntimeState,
  TaskUpsertPayload,
} from '../types/api';
import {
  api,
  ApiError,
  isConfirmationRequiredError,
  isProRequiredError,
  normalizeAppState,
  normalizeHostRuntime,
} from '../lib/api';
import { MoniSSEClient, type SSEConnectionState, type SSEEventName } from '../lib/sse';
import { applyTheme } from '../lib/theme';
import {
  isNativeWebViewMode,
  postNativeMessage,
  registerNativeDispatch,
} from '../lib/mode';
import { resolveEntitlements, type Entitlements } from '../lib/entitlements';
import { pickLocalized } from '../lib/i18n';

export type ActiveTab = 'hosts' | 'tasks' | 'alerts';
export type SettingsTabId =
  | 'general'
  | 'hosts'
  | 'refresh'
  | 'alerts'
  | 'diagnostics'
  | 'license';

export interface ConfirmActionState {
  host: HostConfig;
  action: QuickActionConfig;
}

export interface ProPromptState {
  feature: string;
  messageZh: string;
  messageEn: string;
}

export interface StatusBannerMessage {
  id: string;
  text: string;
  tone: 'info' | 'success' | 'error';
}

export interface MoniState {
  loading: boolean;
  sseState: SSEConnectionState;
  hosts: HostConfig[];
  runtime: Record<string, HostRuntimeState>;
  tasks: TaskConfig[];
  taskRuntime: Record<string, TaskRuntimeState>;
  taskHistory: TaskHistoryEntry[];
  alertRules: AlertRuleConfig;
  alertEvents: AlertEvent[];
  alertsUnread: number;
  toasts: AlertEvent[];
  actions: QuickActionConfig[];
  actionOutputs: Record<string, QuickActionResult>;
  system: SystemLifecycleState;
  menubarSummary: MenuBarSummary;
  preferences: Preferences;
  license: LicenseStatus;
  // UI ephemeral state
  popoverOpen: boolean;
  activeTab: ActiveTab;
  expandedHostIds: Record<string, boolean>;
  focusedHostId: string | null;
  focusedTaskId: string | null;
  settingsOpen: boolean;
  settingsTab: SettingsTabId;
  onboardingOpen: boolean;
  onboardingDismissed: boolean;
  confirmAction: ConfirmActionState | null;
  proPrompt: ProPromptState | null;
  logViewerTask: TaskConfig | null;
  refreshing: boolean;
  statusMessage: StatusBannerMessage | null;
}

export const DEFAULT_PREFERENCES: Preferences = {
  menu_bar_mode: 'icon_metric',
  menu_bar_metric: 'max_cpu',
  menu_bar_compact: false,
  menu_bar_show_unit: true,
  menu_bar_rotate: false,
  menu_bar_rotate_sec: 5,
  hide_dock_icon: true,
  launch_at_login: false,
  theme: 'system',
  language: 'zh-CN',
  temp_unit: 'C',
  capacity_unit: 'GB',
  refresh_preset: '15s',
  battery_downclock: true,
  popover_adaptive_refresh: true,
  history_retention_min: 60,
  wake_grace_sec: 20,
  onboarding_completed: true,
  license_tier: 'free',
  license_key_masked: '',
};

export const DEFAULT_ALERT_RULES: AlertRuleConfig = {
  host_offline_enabled: true,
  cpu_threshold: 85,
  mem_threshold: 90,
  disk_threshold: 90,
  sustained_duration_sec: 60,
  cooldown_sec: 900,
  recovery_enabled: true,
  task_abnormal_enabled: true,
  task_complete_enabled: true,
  task_fail_enabled: true,
  task_overtime_enabled: true,
  dnd_enabled: false,
  quiet_hours_enabled: false,
  quiet_start: '23:00',
  quiet_end: '08:00',
  webhook_enabled: false,
  webhook_url: '',
  has_webhook_secret: false,
};

export const DEFAULT_SYSTEM: SystemLifecycleState = {
  sleeping: false,
  in_wake_grace: false,
  wake_grace_until: null,
  wake_grace_remaining_sec: 0,
  local_offline: false,
  on_battery: false,
  global_paused: false,
  paused_until: null,
  popover_open: true,
  last_refresh_at: null,
};

export const DEFAULT_MENUBAR_SUMMARY: MenuBarSummary = {
  badge_status: 'all_normal',
  online_count: 0,
  offline_count: 0,
  warning_count: 0,
  total_hosts: 0,
  running_tasks: 0,
  max_cpu_percent: 0,
  max_load1: 0,
  dnd_active: false,
  paused: false,
  last_refresh_at: null,
};

export const DEFAULT_LICENSE: LicenseStatus = {
  tier: 'free',
  key_masked: '',
  max_hosts: 1,
  max_tasks: 1,
  features: {},
};

export function createInitialState(overrides?: Partial<MoniState>): MoniState {
  return {
    loading: true,
    sseState: 'connecting',
    hosts: [],
    runtime: {},
    tasks: [],
    taskRuntime: {},
    taskHistory: [],
    alertRules: { ...DEFAULT_ALERT_RULES },
    alertEvents: [],
    alertsUnread: 0,
    toasts: [],
    actions: [],
    actionOutputs: {},
    system: { ...DEFAULT_SYSTEM },
    menubarSummary: { ...DEFAULT_MENUBAR_SUMMARY },
    preferences: { ...DEFAULT_PREFERENCES },
    license: { ...DEFAULT_LICENSE },
    popoverOpen: true,
    activeTab: 'hosts',
    expandedHostIds: {},
    focusedHostId: null,
    focusedTaskId: null,
    settingsOpen: false,
    settingsTab: 'general',
    onboardingOpen: false,
    onboardingDismissed: false,
    confirmAction: null,
    proPrompt: null,
    logViewerTask: null,
    refreshing: false,
    statusMessage: null,
    ...overrides,
  };
}

/**
 * STRICT NO-ZEROING INVARIANT (P8, H3, EC6):
 * 1. Out-of-order guard: ignores strictly stale attempt timestamps unless a newer good snapshot arrives.
 * 2. Preserves `last_snapshot` and `last_good_at` whenever an error/timeout/auth_failed/unreachable/paused
 *    or status-only update arrives without a new snapshot.
 */
export function mergeHostRuntime(
  prev: HostRuntimeState | undefined,
  incoming: HostRuntimeState,
): HostRuntimeState {
  const normalized = normalizeHostRuntime(incoming);
  if (
    prev?.last_attempt_at &&
    normalized.last_attempt_at &&
    Date.parse(normalized.last_attempt_at) < Date.parse(prev.last_attempt_at) &&
    (!normalized.last_good_at ||
      !prev.last_good_at ||
      Date.parse(normalized.last_good_at) <= Date.parse(prev.last_good_at))
  ) {
    return prev;
  }

  const preservedSnapshot =
    normalized.last_snapshot !== null && normalized.last_snapshot !== undefined
      ? normalized.last_snapshot
      : (prev?.last_snapshot ?? null);

  const preservedGoodAt = normalized.last_good_at ?? prev?.last_good_at ?? null;

  return {
    ...normalized,
    last_good_at: preservedGoodAt,
    last_snapshot: preservedSnapshot,
  };
}

export type MoniAction =
  | { type: 'HYDRATE_STATE'; payload: AppStateResponse }
  | { type: 'SET_LOADING'; payload: boolean }
  | { type: 'SET_SSE_STATE'; payload: SSEConnectionState }
  | { type: 'HOST_UPDATED'; payload: HostRuntimeState }
  | { type: 'TASK_UPDATED'; payload: TaskRuntimeState & { task_id: string } }
  | { type: 'ALERT_FIRED'; payload: AlertEvent }
  | { type: 'ALERT_RESOLVED'; payload: AlertEvent }
  | { type: 'SYSTEM_STATE'; payload: SystemLifecycleState }
  | { type: 'SUMMARY_UPDATED'; payload: MenuBarSummary }
  | { type: 'SET_ACTIONS'; payload: QuickActionConfig[] }
  | { type: 'SET_ALERT_RULES'; payload: AlertRuleConfig }
  | { type: 'SET_ALERT_EVENTS'; payload: AlertEvent[] }
  | { type: 'SET_TASK_HISTORY'; payload: TaskHistoryEntry[] }
  | { type: 'SET_PREFERENCES'; payload: Preferences }
  | { type: 'SET_POPOVER_OPEN'; payload: boolean }
  | { type: 'SET_ACTIVE_TAB'; payload: ActiveTab }
  | { type: 'TOGGLE_HOST_EXPANDED'; payload: { hostId: string; force?: boolean } }
  | { type: 'SET_HOSTS_ORDER'; payload: HostConfig[] }
  | { type: 'FOCUS_TARGET'; payload: { hostId?: string; taskId?: string } }
  | { type: 'CLEAR_FOCUS' }
  | { type: 'DISMISS_TOAST'; payload: string }
  | { type: 'MARK_ALERTS_READ'; payload?: string[] }
  | { type: 'OPEN_SETTINGS'; payload?: SettingsTabId }
  | { type: 'CLOSE_SETTINGS' }
  | { type: 'SET_ONBOARDING_OPEN'; payload: { open: boolean; dismissed?: boolean } }
  | { type: 'SET_CONFIRM_ACTION'; payload: ConfirmActionState | null }
  | { type: 'SET_ACTION_OUTPUT'; payload: { hostId: string; result: QuickActionResult } }
  | { type: 'CLEAR_ACTION_OUTPUT'; payload: string }
  | { type: 'SET_PRO_PROMPT'; payload: ProPromptState | null }
  | { type: 'SET_LOG_VIEWER_TASK'; payload: TaskConfig | null }
  | { type: 'SET_REFRESHING'; payload: boolean }
  | { type: 'SET_STATUS_MESSAGE'; payload: StatusBannerMessage | null };

export function moniReducer(state: MoniState, action: MoniAction): MoniState {
  switch (action.type) {
    case 'HYDRATE_STATE': {
      const data = normalizeAppState(action.payload);
      const mergedRuntime: Record<string, HostRuntimeState> = {};
      for (const [hostId, incomingRt] of Object.entries(data.runtime)) {
        mergedRuntime[hostId] = mergeHostRuntime(state.runtime[hostId], incomingRt);
      }
      const shouldAutoOnboard =
        !state.onboardingDismissed &&
        !data.preferences.onboarding_completed &&
        data.hosts.length === 0;

      return {
        ...state,
        loading: false,
        hosts: data.hosts,
        runtime: mergedRuntime,
        tasks: data.tasks,
        taskRuntime: data.task_runtime,
        alertsUnread: data.alerts_unread,
        alertEvents: data.recent_alerts ?? state.alertEvents,
        actions: data.actions ?? state.actions,
        alertRules: data.alert_rules ?? state.alertRules,
        system: data.system ?? state.system,
        menubarSummary: data.menubar_summary ?? state.menubarSummary,
        preferences: data.preferences ?? state.preferences,
        license: data.license ?? state.license,
        onboardingOpen: state.onboardingOpen || shouldAutoOnboard,
      };
    }

    case 'SET_LOADING':
      return { ...state, loading: action.payload };

    case 'SET_SSE_STATE':
      return { ...state, sseState: action.payload };

    case 'HOST_UPDATED': {
      const hostId = action.payload.host_id;
      if (!hostId) return state;
      const merged = mergeHostRuntime(state.runtime[hostId], action.payload);
      return {
        ...state,
        runtime: {
          ...state.runtime,
          [hostId]: merged,
        },
      };
    }

    case 'TASK_UPDATED': {
      const taskId = action.payload.task_id;
      if (!taskId) return state;
      return {
        ...state,
        taskRuntime: {
          ...state.taskRuntime,
          [taskId]: action.payload,
        },
      };
    }

    case 'ALERT_FIRED': {
      const ev = action.payload;
      const exists = state.alertEvents.some((e) => e.id === ev.id);
      const nextEvents = exists
        ? state.alertEvents.map((e) => (e.id === ev.id ? ev : e))
        : [ev, ...state.alertEvents].slice(0, 200);
      const shouldToast = !ev.suppressed_reason && !exists;
      const nextToasts = shouldToast
        ? [ev, ...state.toasts.filter((t) => t.id !== ev.id)].slice(0, 3)
        : state.toasts;
      return {
        ...state,
        alertEvents: nextEvents,
        alertsUnread: exists ? state.alertsUnread : state.alertsUnread + 1,
        toasts: nextToasts,
      };
    }

    case 'ALERT_RESOLVED': {
      const ev = action.payload;
      const exists = state.alertEvents.some((e) => e.id === ev.id);
      const nextEvents = exists
        ? state.alertEvents.map((e) => (e.id === ev.id ? ev : e))
        : [ev, ...state.alertEvents].slice(0, 200);
      const shouldToast = !ev.suppressed_reason && !exists;
      const nextToasts = shouldToast
        ? [ev, ...state.toasts.filter((t) => t.id !== ev.id)].slice(0, 3)
        : state.toasts;
      return {
        ...state,
        alertEvents: nextEvents,
        toasts: nextToasts,
      };
    }

    case 'SYSTEM_STATE':
      return {
        ...state,
        system: { ...state.system, ...action.payload },
      };

    case 'SUMMARY_UPDATED':
      return {
        ...state,
        menubarSummary: { ...state.menubarSummary, ...action.payload },
      };

    case 'SET_ACTIONS':
      return { ...state, actions: action.payload };

    case 'SET_ALERT_RULES':
      return {
        ...state,
        alertRules: action.payload,
        menubarSummary: {
          ...state.menubarSummary,
          dnd_active: action.payload.dnd_enabled,
        },
      };

    case 'SET_ALERT_EVENTS':
      return { ...state, alertEvents: action.payload };

    case 'SET_TASK_HISTORY':
      return { ...state, taskHistory: action.payload };

    case 'SET_PREFERENCES':
      return {
        ...state,
        preferences: action.payload,
        license: {
          ...state.license,
          tier: action.payload.license_tier,
          key_masked: action.payload.license_key_masked,
        },
      };

    case 'SET_POPOVER_OPEN':
      return { ...state, popoverOpen: action.payload };

    case 'SET_ACTIVE_TAB':
      return { ...state, activeTab: action.payload };

    case 'TOGGLE_HOST_EXPANDED': {
      const { hostId, force } = action.payload;
      const cur = Boolean(state.expandedHostIds[hostId]);
      return {
        ...state,
        expandedHostIds: {
          ...state.expandedHostIds,
          [hostId]: force !== undefined ? force : !cur,
        },
      };
    }

    case 'SET_HOSTS_ORDER':
      return { ...state, hosts: action.payload };

    case 'FOCUS_TARGET': {
      const { hostId, taskId } = action.payload;
      if (taskId) {
        return {
          ...state,
          popoverOpen: true,
          settingsOpen: false,
          activeTab: 'tasks',
          focusedTaskId: taskId,
          focusedHostId: null,
        };
      }
      if (hostId) {
        return {
          ...state,
          popoverOpen: true,
          settingsOpen: false,
          activeTab: 'hosts',
          expandedHostIds: { ...state.expandedHostIds, [hostId]: true },
          focusedHostId: hostId,
          focusedTaskId: null,
        };
      }
      return { ...state, popoverOpen: true };
    }

    case 'CLEAR_FOCUS':
      return { ...state, focusedHostId: null, focusedTaskId: null };

    case 'DISMISS_TOAST':
      return {
        ...state,
        toasts: state.toasts.filter((t) => t.id !== action.payload),
      };

    case 'MARK_ALERTS_READ': {
      const ids = action.payload;
      if (!ids || ids.length === 0) {
        return {
          ...state,
          alertsUnread: 0,
          alertEvents: state.alertEvents.map((e) => ({ ...e, read: true })),
        };
      }
      const idSet = new Set(ids);
      let decremented = 0;
      const nextEvents = state.alertEvents.map((e) => {
        if (idSet.has(e.id) && !e.read) {
          decremented += 1;
          return { ...e, read: true };
        }
        return e;
      });
      return {
        ...state,
        alertsUnread: Math.max(0, state.alertsUnread - decremented),
        alertEvents: nextEvents,
      };
    }

    case 'OPEN_SETTINGS':
      return {
        ...state,
        settingsOpen: true,
        settingsTab: action.payload ?? state.settingsTab,
      };

    case 'CLOSE_SETTINGS':
      return { ...state, settingsOpen: false };

    case 'SET_ONBOARDING_OPEN':
      return {
        ...state,
        onboardingOpen: action.payload.open,
        onboardingDismissed:
          action.payload.dismissed !== undefined
            ? action.payload.dismissed
            : state.onboardingDismissed,
      };

    case 'SET_CONFIRM_ACTION':
      return { ...state, confirmAction: action.payload };

    case 'SET_ACTION_OUTPUT':
      return {
        ...state,
        actionOutputs: {
          ...state.actionOutputs,
          [action.payload.hostId]: action.payload.result,
        },
      };

    case 'CLEAR_ACTION_OUTPUT': {
      const next = { ...state.actionOutputs };
      delete next[action.payload];
      return { ...state, actionOutputs: next };
    }

    case 'SET_PRO_PROMPT':
      return { ...state, proPrompt: action.payload };

    case 'SET_LOG_VIEWER_TASK':
      return { ...state, logViewerTask: action.payload };

    case 'SET_REFRESHING':
      return { ...state, refreshing: action.payload };

    case 'SET_STATUS_MESSAGE':
      return { ...state, statusMessage: action.payload };

    default:
      return state;
  }
}

export interface MoniContextValue {
  state: MoniState;
  entitlements: Entitlements;
  dispatch: React.Dispatch<MoniAction>;
  refreshState: () => Promise<void>;
  triggerRefresh: (hostId?: string) => Promise<void>;
  setPopoverOpen: (open: boolean) => void;
  setActiveTab: (tab: ActiveTab) => void;
  toggleHostExpanded: (hostId: string, force?: boolean) => void;
  focusTarget: (target: { hostId?: string; taskId?: string }) => void;
  openSettings: (tab?: SettingsTabId) => void;
  closeSettings: () => void;
  openOnboarding: () => void;
  closeOnboarding: (dismissed?: boolean) => void;
  showStatusMessage: (text: string, tone?: 'info' | 'success' | 'error') => void;
  handleApiError: (err: unknown) => void;
  // Host mutations
  saveHost: (payload: HostUpsertPayload, editId?: string) => Promise<HostConfig | null>;
  deleteHost: (id: string) => Promise<void>;
  duplicateHost: (id: string) => Promise<void>;
  toggleHostPin: (host: HostConfig) => Promise<void>;
  toggleHostEnabled: (host: HostConfig) => Promise<void>;
  toggleHostMuted: (host: HostConfig) => Promise<void>;
  toggleHostPaused: (host: HostConfig) => Promise<void>;
  updateHostMount: (host: HostConfig, mount: string) => Promise<void>;
  reorderHosts: (orderedIds: string[]) => Promise<void>;
  // Task mutations
  saveTask: (payload: TaskUpsertPayload, editId?: string) => Promise<TaskConfig | null>;
  deleteTask: (id: string) => Promise<void>;
  toggleTaskMuted: (task: TaskConfig) => Promise<void>;
  dismissTask: (id: string) => Promise<void>;
  loadTaskHistory: () => Promise<void>;
  // Action mutations
  saveAction: (
    payload: QuickActionUpsertPayload,
    editId?: string,
  ) => Promise<QuickActionConfig | null>;
  deleteAction: (id: string) => Promise<void>;
  executeQuickAction: (
    host: HostConfig,
    action: QuickActionConfig,
    confirmed?: boolean,
  ) => Promise<void>;
  // Alerts & Prefs & Lifecycle
  updateAlertRules: (payload: AlertRuleUpdatePayload) => Promise<AlertRuleConfig | null>;
  toggleGlobalDnd: () => Promise<void>;
  markAlertsRead: (ids?: string[]) => Promise<void>;
  updatePreferences: (payload: PreferencesUpdatePayload) => Promise<Preferences | null>;
  sendLifecycle: (
    event: 'pause_1h' | 'resume' | 'quit' | 'sleep' | 'wake' | 'network_offline' | 'network_online',
  ) => Promise<void>;
}

const MoniContext = createContext<MoniContextValue | null>(null);

export interface MoniProviderProps {
  children: React.ReactNode;
  initialState?: Partial<MoniState>;
  disableAutoFetch?: boolean;
}

export const MoniProvider: React.FC<MoniProviderProps> = ({
  children,
  initialState,
  disableAutoFetch = false,
}) => {
  const [state, dispatch] = useReducer(
    moniReducer,
    initialState,
    (init) => createInitialState(init),
  );

  const focusTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const statusTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const langRef = useRef(state.preferences.language);
  langRef.current = state.preferences.language;

  const entitlements = useMemo(
    () => resolveEntitlements(state.license, state.preferences.license_tier),
    [state.license, state.preferences.license_tier],
  );

  const showStatusMessage = useCallback(
    (text: string, tone: 'info' | 'success' | 'error' = 'info') => {
      if (statusTimerRef.current) clearTimeout(statusTimerRef.current);
      dispatch({
        type: 'SET_STATUS_MESSAGE',
        payload: { id: String(Date.now()), text, tone },
      });
      statusTimerRef.current = setTimeout(() => {
        dispatch({ type: 'SET_STATUS_MESSAGE', payload: null });
      }, 3600);
    },
    [],
  );

  const handleApiError = useCallback(
    (err: unknown) => {
      if (isProRequiredError(err)) {
        dispatch({
          type: 'SET_PRO_PROMPT',
          payload: {
            feature: err.feature ?? 'pro',
            messageZh: err.messageZh ?? '此功能需要 Moni Pro 专业版',
            messageEn: err.messageEn ?? 'This feature requires Moni Pro',
          },
        });
        return;
      }
      if (err instanceof ApiError) {
        const msg = pickLocalized(langRef.current, err.messageZh, err.messageEn) || err.message;
        showStatusMessage(msg, 'error');
        return;
      }
      if (err instanceof Error) {
        showStatusMessage(err.message, 'error');
      }
    },
    [showStatusMessage],
  );

  const refreshState = useCallback(async () => {
    try {
      const appState = await api.getState();
      dispatch({ type: 'HYDRATE_STATE', payload: appState });
      const results = await Promise.allSettled([
        appState.actions ? Promise.resolve(appState.actions) : api.listActions(),
        appState.alert_rules ? Promise.resolve(appState.alert_rules) : api.getAlertRules(),
        appState.recent_alerts ? Promise.resolve(appState.recent_alerts) : api.getAlertEvents(),
      ]);
      if (results[0].status === 'fulfilled' && results[0].value) {
        dispatch({ type: 'SET_ACTIONS', payload: results[0].value });
      }
      if (results[1].status === 'fulfilled' && results[1].value) {
        dispatch({ type: 'SET_ALERT_RULES', payload: results[1].value });
      }
      if (results[2].status === 'fulfilled' && results[2].value) {
        dispatch({ type: 'SET_ALERT_EVENTS', payload: results[2].value });
      }
    } catch {
      dispatch({ type: 'SET_LOADING', payload: false });
    }
  }, []);

  // Theme application
  useEffect(() => {
    return applyTheme(state.preferences.theme);
  }, [state.preferences.theme]);

  // HTML lang attribute sync
  useEffect(() => {
    if (typeof document !== 'undefined') {
      document.documentElement.lang = state.preferences.language;
    }
  }, [state.preferences.language]);

  // Initial hydration + resilient SSE subscription
  useEffect(() => {
    if (disableAutoFetch) return;
    void refreshState();

    const sse = new MoniSSEClient({
      url: '/api/events',
      onStateChange: (s) => dispatch({ type: 'SET_SSE_STATE', payload: s }),
      onReconnect: () => {
        void refreshState();
      },
      onEvent: (eventName: SSEEventName, payload: unknown) => {
        if (!payload || typeof payload !== 'object') return;
        switch (eventName) {
          case 'state_sync':
            dispatch({ type: 'HYDRATE_STATE', payload: payload as AppStateResponse });
            break;
          case 'host_updated':
            dispatch({ type: 'HOST_UPDATED', payload: payload as HostRuntimeState });
            break;
          case 'task_updated':
            dispatch({
              type: 'TASK_UPDATED',
              payload: payload as TaskRuntimeState & { task_id: string },
            });
            break;
          case 'alert_fired':
            dispatch({ type: 'ALERT_FIRED', payload: payload as AlertEvent });
            break;
          case 'alert_resolved':
            dispatch({ type: 'ALERT_RESOLVED', payload: payload as AlertEvent });
            break;
          case 'system_state':
            dispatch({ type: 'SYSTEM_STATE', payload: payload as SystemLifecycleState });
            break;
          case 'summary_updated':
            dispatch({ type: 'SUMMARY_UPDATED', payload: payload as MenuBarSummary });
            break;
        }
      },
    });
    sse.connect();

    return () => {
      sse.close();
    };
  }, [disableAutoFetch, refreshState]);

  const focusTarget = useCallback((target: { hostId?: string; taskId?: string }) => {
    dispatch({ type: 'FOCUS_TARGET', payload: target });
    if (focusTimerRef.current) clearTimeout(focusTimerRef.current);
    focusTimerRef.current = setTimeout(() => {
      dispatch({ type: 'CLEAR_FOCUS' });
    }, 2500);
  }, []);

  // Register unified Swift -> JS native dispatch bridge
  useEffect(() => {
    return registerNativeDispatch((event) => {
      if (event.type === 'focus_target') {
        focusTarget({ hostId: event.host_id, taskId: event.task_id });
      } else if (event.type === 'open_settings') {
        dispatch({
          type: 'OPEN_SETTINGS',
          payload: (event.tab as SettingsTabId | undefined) ?? 'general',
        });
      }
    });
  }, [focusTarget]);

  const triggerRefresh = useCallback(
    async (hostId?: string) => {
      dispatch({ type: 'SET_REFRESHING', payload: true });
      try {
        await api.triggerRefresh(hostId);
        await refreshState();
      } catch (err) {
        handleApiError(err);
      } finally {
        dispatch({ type: 'SET_REFRESHING', payload: false });
      }
    },
    [handleApiError, refreshState],
  );

  const setPopoverOpen = useCallback((open: boolean) => {
    dispatch({ type: 'SET_POPOVER_OPEN', payload: open });
    api.setPopoverVisibility(open).catch(() => {});
    if (open) {
      api.triggerRefresh().catch(() => {});
    } else if (isNativeWebViewMode()) {
      postNativeMessage('close_popover');
    }
  }, []);

  const setActiveTab = useCallback((tab: ActiveTab) => {
    dispatch({ type: 'SET_ACTIVE_TAB', payload: tab });
  }, []);

  const toggleHostExpanded = useCallback((hostId: string, force?: boolean) => {
    dispatch({ type: 'TOGGLE_HOST_EXPANDED', payload: { hostId, force } });
  }, []);

  const openSettings = useCallback((tab?: SettingsTabId) => {
    dispatch({ type: 'OPEN_SETTINGS', payload: tab });
  }, []);

  const closeSettings = useCallback(() => {
    dispatch({ type: 'CLOSE_SETTINGS' });
  }, []);

  const openOnboarding = useCallback(() => {
    dispatch({ type: 'SET_ONBOARDING_OPEN', payload: { open: true, dismissed: false } });
  }, []);

  const closeOnboarding = useCallback((dismissed = true) => {
    dispatch({ type: 'SET_ONBOARDING_OPEN', payload: { open: false, dismissed } });
  }, []);

  const saveHost = useCallback(
    async (payload: HostUpsertPayload, editId?: string): Promise<HostConfig | null> => {
      try {
        const saved = editId
          ? await api.updateHost(editId, payload)
          : await api.createHost(payload);
        await refreshState();
        return saved;
      } catch (err) {
        handleApiError(err);
        return null;
      }
    },
    [handleApiError, refreshState],
  );

  const deleteHost = useCallback(
    async (id: string) => {
      try {
        await api.deleteHost(id);
        await refreshState();
      } catch (err) {
        handleApiError(err);
      }
    },
    [handleApiError, refreshState],
  );

  const duplicateHost = useCallback(
    async (id: string) => {
      try {
        await api.duplicateHost(id);
        await refreshState();
      } catch (err) {
        handleApiError(err);
      }
    },
    [handleApiError, refreshState],
  );

  const toggleHostPin = useCallback(
    async (host: HostConfig) => {
      try {
        await api.updateHost(host.id, { ...host, pinned: !host.pinned });
        await refreshState();
      } catch (err) {
        handleApiError(err);
      }
    },
    [handleApiError, refreshState],
  );

  const toggleHostEnabled = useCallback(
    async (host: HostConfig) => {
      try {
        await api.updateHost(host.id, { ...host, enabled: !host.enabled });
        await refreshState();
      } catch (err) {
        handleApiError(err);
      }
    },
    [handleApiError, refreshState],
  );

  const toggleHostMuted = useCallback(
    async (host: HostConfig) => {
      try {
        await api.updateHost(host.id, { ...host, muted: !host.muted });
        await refreshState();
      } catch (err) {
        handleApiError(err);
      }
    },
    [handleApiError, refreshState],
  );

  const toggleHostPaused = useCallback(
    async (host: HostConfig) => {
      try {
        if (host.paused) {
          await api.resumeHost(host.id);
        } else {
          await api.pauseHost(host.id);
        }
        await refreshState();
      } catch (err) {
        handleApiError(err);
      }
    },
    [handleApiError, refreshState],
  );

  const updateHostMount = useCallback(
    async (host: HostConfig, mount: string) => {
      try {
        await api.updateHost(host.id, { ...host, selected_mount: mount });
        await refreshState();
      } catch (err) {
        handleApiError(err);
      }
    },
    [handleApiError, refreshState],
  );

  const reorderHosts = useCallback(
    async (orderedIds: string[]) => {
      const byId = new Map(state.hosts.map((h) => [h.id, h]));
      const nextHosts: HostConfig[] = [];
      orderedIds.forEach((id, idx) => {
        const h = byId.get(id);
        if (h) nextHosts.push({ ...h, sort_order: idx });
      });
      state.hosts.forEach((h) => {
        if (!orderedIds.includes(h.id)) {
          nextHosts.push({ ...h, sort_order: nextHosts.length });
        }
      });
      dispatch({ type: 'SET_HOSTS_ORDER', payload: nextHosts });
      try {
        await api.reorderHosts(orderedIds);
      } catch (err) {
        handleApiError(err);
        await refreshState();
      }
    },
    [handleApiError, refreshState, state.hosts],
  );

  const saveTask = useCallback(
    async (payload: TaskUpsertPayload, editId?: string): Promise<TaskConfig | null> => {
      try {
        const saved = editId
          ? await api.updateTask(editId, payload)
          : await api.createTask(payload);
        await refreshState();
        return saved;
      } catch (err) {
        handleApiError(err);
        return null;
      }
    },
    [handleApiError, refreshState],
  );

  const deleteTask = useCallback(
    async (id: string) => {
      try {
        await api.deleteTask(id);
        await refreshState();
      } catch (err) {
        handleApiError(err);
      }
    },
    [handleApiError, refreshState],
  );

  const toggleTaskMuted = useCallback(
    async (task: TaskConfig) => {
      try {
        await api.updateTask(task.id, { ...task, muted: !task.muted });
        await refreshState();
      } catch (err) {
        handleApiError(err);
      }
    },
    [handleApiError, refreshState],
  );

  const dismissTask = useCallback(
    async (id: string) => {
      try {
        await api.dismissTask(id);
        await refreshState();
      } catch (err) {
        handleApiError(err);
      }
    },
    [handleApiError, refreshState],
  );

  const loadTaskHistory = useCallback(async () => {
    try {
      const history = await api.getTaskHistory();
      dispatch({ type: 'SET_TASK_HISTORY', payload: history });
    } catch (err) {
      handleApiError(err);
    }
  }, [handleApiError]);

  const saveAction = useCallback(
    async (
      payload: QuickActionUpsertPayload,
      editId?: string,
    ): Promise<QuickActionConfig | null> => {
      try {
        const saved = editId
          ? await api.updateAction(editId, payload)
          : await api.createAction(payload);
        const list = await api.listActions();
        dispatch({ type: 'SET_ACTIONS', payload: list });
        return saved;
      } catch (err) {
        handleApiError(err);
        return null;
      }
    },
    [handleApiError],
  );

  const deleteAction = useCallback(
    async (id: string) => {
      try {
        await api.deleteAction(id);
        const list = await api.listActions();
        dispatch({ type: 'SET_ACTIONS', payload: list });
      } catch (err) {
        handleApiError(err);
      }
    },
    [handleApiError],
  );

  const executeQuickAction = useCallback(
    async (host: HostConfig, action: QuickActionConfig, confirmed = false) => {
      if (action.require_confirmation && !confirmed) {
        dispatch({ type: 'SET_CONFIRM_ACTION', payload: { host, action } });
        return;
      }
      try {
        const res = await api.runQuickAction(
          host.id,
          action.id,
          confirmed ? { confirmed: true, target_host_name: host.alias } : {},
        );
        dispatch({ type: 'SET_CONFIRM_ACTION', payload: null });
        if (action.show_output || res.exit_code !== 0 || res.timed_out || res.truncated) {
          dispatch({ type: 'SET_ACTION_OUTPUT', payload: { hostId: host.id, result: res } });
        } else {
          showStatusMessage(`${action.name} ✓`, 'success');
        }
      } catch (err) {
        if (isConfirmationRequiredError(err)) {
          dispatch({ type: 'SET_CONFIRM_ACTION', payload: { host, action } });
          return;
        }
        handleApiError(err);
      }
    },
    [handleApiError, showStatusMessage],
  );

  const updateAlertRules = useCallback(
    async (payload: AlertRuleUpdatePayload): Promise<AlertRuleConfig | null> => {
      try {
        const updated = await api.updateAlertRules({ ...state.alertRules, ...payload });
        dispatch({ type: 'SET_ALERT_RULES', payload: updated });
        return updated;
      } catch (err) {
        handleApiError(err);
        return null;
      }
    },
    [handleApiError, state.alertRules],
  );

  const toggleGlobalDnd = useCallback(async () => {
    await updateAlertRules({ dnd_enabled: !state.alertRules.dnd_enabled });
  }, [state.alertRules.dnd_enabled, updateAlertRules]);

  const markAlertsRead = useCallback(
    async (ids?: string[]) => {
      dispatch({ type: 'MARK_ALERTS_READ', payload: ids });
      try {
        await api.markAlertsRead(ids);
      } catch (err) {
        handleApiError(err);
      }
    },
    [handleApiError],
  );

  const updatePreferences = useCallback(
    async (payload: PreferencesUpdatePayload): Promise<Preferences | null> => {
      try {
        const updated = await api.updatePreferences({ ...state.preferences, ...payload });
        dispatch({ type: 'SET_PREFERENCES', payload: updated });
        if (typeof payload.hide_dock_icon === 'boolean') {
          postNativeMessage('set_hide_dock', { value: payload.hide_dock_icon });
        }
        if (typeof payload.launch_at_login === 'boolean') {
          postNativeMessage('set_launch_at_login', { value: payload.launch_at_login });
        }
        // Re-fetch full state when license tier changes so entitlements/features refresh cleanly
        if (payload.license_tier || payload.license_key) {
          await refreshState();
        }
        return updated;
      } catch (err) {
        handleApiError(err);
        return null;
      }
    },
    [handleApiError, refreshState, state.preferences],
  );

  const sendLifecycle = useCallback(
    async (
      event:
        | 'pause_1h'
        | 'resume'
        | 'quit'
        | 'sleep'
        | 'wake'
        | 'network_offline'
        | 'network_online',
    ) => {
      try {
        if (event === 'quit' && isNativeWebViewMode()) {
          postNativeMessage('quit');
        }
        await api.sendLifecycleEvent(event);
        if (event !== 'quit') {
          await refreshState();
        }
      } catch (err) {
        handleApiError(err);
      }
    },
    [handleApiError, refreshState],
  );

  const value = useMemo<MoniContextValue>(
    () => ({
      state,
      entitlements,
      dispatch,
      refreshState,
      triggerRefresh,
      setPopoverOpen,
      setActiveTab,
      toggleHostExpanded,
      focusTarget,
      openSettings,
      closeSettings,
      openOnboarding,
      closeOnboarding,
      showStatusMessage,
      handleApiError,
      saveHost,
      deleteHost,
      duplicateHost,
      toggleHostPin,
      toggleHostEnabled,
      toggleHostMuted,
      toggleHostPaused,
      updateHostMount,
      reorderHosts,
      saveTask,
      deleteTask,
      toggleTaskMuted,
      dismissTask,
      loadTaskHistory,
      saveAction,
      deleteAction,
      executeQuickAction,
      updateAlertRules,
      toggleGlobalDnd,
      markAlertsRead,
      updatePreferences,
      sendLifecycle,
    }),
    [
      state,
      entitlements,
      refreshState,
      triggerRefresh,
      setPopoverOpen,
      setActiveTab,
      toggleHostExpanded,
      focusTarget,
      openSettings,
      closeSettings,
      openOnboarding,
      closeOnboarding,
      showStatusMessage,
      handleApiError,
      saveHost,
      deleteHost,
      duplicateHost,
      toggleHostPin,
      toggleHostEnabled,
      toggleHostMuted,
      toggleHostPaused,
      updateHostMount,
      reorderHosts,
      saveTask,
      deleteTask,
      toggleTaskMuted,
      dismissTask,
      loadTaskHistory,
      saveAction,
      deleteAction,
      executeQuickAction,
      updateAlertRules,
      toggleGlobalDnd,
      markAlertsRead,
      updatePreferences,
      sendLifecycle,
    ],
  );

  return <MoniContext.Provider value={value}>{children}</MoniContext.Provider>;
};

export function useMoniStore(): MoniContextValue {
  const ctx = useContext(MoniContext);
  if (!ctx) {
    throw new Error('useMoniStore must be used inside MoniProvider');
  }
  return ctx;
}
