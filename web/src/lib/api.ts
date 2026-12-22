import type {
  AlertEvent,
  AlertRuleConfig,
  AlertRuleUpdatePayload,
  AppStateResponse,
  DiagnosticsResponse,
  HostConfig,
  HostMetricsSnapshot,
  HostRuntimeState,
  HostTestRequest,
  HostTestResponse,
  HostUpsertPayload,
  HealthResponse,
  LifecycleEventType,
  Preferences,
  PreferencesUpdatePayload,
  QuickActionConfig,
  QuickActionResult,
  QuickActionRunRequest,
  QuickActionUpsertPayload,
  RedactedConfigExport,
  SSHCommandResponse,
  SSHConfigCandidate,
  TaskConfig,
  TaskHistoryEntry,
  TaskLogResponse,
  TaskRuntimeState,
  TaskUpsertPayload,
  TrendPoint,
} from '../types/api';

export class ApiError extends Error {
  readonly status: number;
  readonly code: string;
  readonly feature?: string;
  readonly targetHostName?: string;
  readonly messageZh?: string;
  readonly messageEn?: string;
  readonly hintZh?: string;
  readonly hintEn?: string;
  readonly raw?: unknown;

  constructor(
    status: number,
    body: Record<string, unknown> | null,
    fallbackMessage: string,
  ) {
    const code = String(body?.error ?? body?.code ?? `HTTP_${status}`);
    const msg = String(
      body?.message_en ?? body?.message ?? body?.error ?? fallbackMessage,
    );
    super(msg);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
    this.feature = typeof body?.feature === 'string' ? body.feature : undefined;
    this.targetHostName =
      typeof body?.target_host_name === 'string' ? body.target_host_name : undefined;
    this.messageZh =
      typeof body?.message_zh === 'string' ? body.message_zh : undefined;
    this.messageEn =
      typeof body?.message_en === 'string' ? body.message_en : undefined;
    this.hintZh = typeof body?.hint_zh === 'string' ? body.hint_zh : undefined;
    this.hintEn = typeof body?.hint_en === 'string' ? body.hint_en : undefined;
    this.raw = body;
  }
}

export function isProRequiredError(err: unknown): err is ApiError {
  return err instanceof ApiError && (err.status === 403 || err.code === 'PRO_REQUIRED');
}

export function isConfirmationRequiredError(err: unknown): err is ApiError {
  return (
    err instanceof ApiError &&
    err.status === 400 &&
    err.code === 'CONFIRMATION_REQUIRED'
  );
}

// ---- Go-to-JS Defensive Normalization Helpers ----

export function asArray<T>(val: unknown, wrapperKey?: string): T[] {
  if (Array.isArray(val)) return val as T[];
  if (val && typeof val === 'object') {
    const obj = val as Record<string, unknown>;
    if (wrapperKey && Array.isArray(obj[wrapperKey])) {
      return obj[wrapperKey] as T[];
    }
    if (Array.isArray(obj.items)) {
      return obj.items as T[];
    }
  }
  return [];
}

export function asRecord<T>(val: unknown): Record<string, T> {
  if (val && typeof val === 'object' && !Array.isArray(val)) {
    return val as Record<string, T>;
  }
  return {};
}

export function normalizeHostConfig(raw: HostConfig): HostConfig {
  return {
    ...raw,
    tags: Array.isArray(raw.tags) ? raw.tags : [],
    watched_mounts: Array.isArray(raw.watched_mounts) && raw.watched_mounts.length > 0
      ? raw.watched_mounts
      : ['/'],
    selected_mount: raw.selected_mount || '/',
    modules: {
      disk: raw.modules?.disk ?? true,
      network: raw.modules?.network ?? true,
      gpu: raw.modules?.gpu ?? true,
      docker: raw.modules?.docker ?? true,
    },
  };
}

export function normalizeSnapshot(
  snap: HostMetricsSnapshot | null | undefined,
): HostMetricsSnapshot | null {
  if (!snap) return null;
  return {
    ...snap,
    disks: Array.isArray(snap.disks) ? snap.disks : [],
    processes: Array.isArray(snap.processes) ? snap.processes : [],
    gpu: snap.gpu
      ? {
          ...snap.gpu,
          devices: Array.isArray(snap.gpu.devices) ? snap.gpu.devices : [],
        }
      : null,
    docker: snap.docker
      ? {
          ...snap.docker,
          containers: Array.isArray(snap.docker.containers)
            ? snap.docker.containers
            : [],
        }
      : null,
  };
}

export function normalizeHostRuntime(raw: HostRuntimeState): HostRuntimeState {
  return {
    ...raw,
    last_good_at: raw.last_good_at ?? null,
    last_attempt_at: raw.last_attempt_at ?? null,
    error: raw.error ?? null,
    last_snapshot: normalizeSnapshot(raw.last_snapshot),
  };
}

export function normalizeTaskLog(raw: unknown, fallbackTaskId: string): TaskLogResponse {
  const obj = asRecord<unknown>(raw);
  let lines: string[] = [];
  if (Array.isArray(obj.lines)) {
    lines = obj.lines.map((l) => String(l));
  } else if (typeof obj.content === 'string') {
    lines = obj.content.length > 0 ? obj.content.split('\n') : [];
  }
  const err = (obj.error as TaskLogResponse['error']) ?? null;
  const permDenied =
    Boolean(obj.permission_denied) ||
    err?.code === 'ERR_PERMISSION_DENIED' ||
    err?.code === 'PERMISSION_DENIED';
  return {
    task_id: typeof obj.task_id === 'string' ? obj.task_id : fallbackTaskId,
    lines,
    truncated: Boolean(obj.truncated),
    dropped_bytes: typeof obj.dropped_bytes === 'number' ? obj.dropped_bytes : undefined,
    fetched_at: typeof obj.fetched_at === 'string' ? obj.fetched_at : undefined,
    permission_denied: permDenied,
    error: err,
  };
}

export function normalizeAppState(raw: AppStateResponse): AppStateResponse {
  const hosts = asArray<HostConfig>(raw.hosts).map(normalizeHostConfig);
  const rawRuntime = asRecord<HostRuntimeState>(raw.runtime);
  const runtime: Record<string, HostRuntimeState> = {};
  for (const [id, rt] of Object.entries(rawRuntime)) {
    if (rt) runtime[id] = normalizeHostRuntime(rt);
  }
  const tasks = asArray<TaskConfig>(raw.tasks);
  const task_runtime = asRecord<TaskRuntimeState>(raw.task_runtime);
  const recent_alerts = raw.recent_alerts ? asArray<AlertEvent>(raw.recent_alerts) : undefined;
  const actions = raw.actions ? asArray<QuickActionConfig>(raw.actions) : undefined;

  return {
    ...raw,
    hosts,
    runtime,
    tasks,
    task_runtime,
    alerts_unread: typeof raw.alerts_unread === 'number' ? raw.alerts_unread : 0,
    recent_alerts,
    actions,
  };
}

// ---- Core Fetch Wrapper ----

async function request<T>(
  path: string,
  options: RequestInit = {},
): Promise<T> {
  const headers = new Headers(options.headers);
  headers.set('Accept', 'application/json');
  if (options.body !== undefined && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json');
  }

  const res = await fetch(path, {
    credentials: 'same-origin',
    ...options,
    headers,
  });

  if (res.status === 204) {
    return undefined as unknown as T;
  }

  const text = await res.text();
  let parsed: unknown = null;
  if (text.trim().length > 0) {
    try {
      parsed = JSON.parse(text);
    } catch {
      parsed = { message: text };
    }
  }

  if (!res.ok) {
    const bodyObj =
      parsed && typeof parsed === 'object' && !Array.isArray(parsed)
        ? (parsed as Record<string, unknown>)
        : null;
    throw new ApiError(res.status, bodyObj, `Request failed (${res.status})`);
  }

  return parsed as T;
}

export const api = {
  // Health & State
  getHealth: () => request<HealthResponse>('/api/health'),
  getState: async () => normalizeAppState(await request<AppStateResponse>('/api/state')),
  triggerRefresh: (hostId?: string) =>
    request<void>('/api/refresh', {
      method: 'POST',
      body: JSON.stringify(hostId ? { host_id: hostId } : {}),
    }),

  // Discovery & Hosts
  discoverSSHConfig: async () =>
    asArray<SSHConfigCandidate>(
      await request<unknown>('/api/ssh-config/discover'),
      'candidates',
    ),
  testHostConnection: (req: HostTestRequest) =>
    request<HostTestResponse>('/api/hosts/test', {
      method: 'POST',
      body: JSON.stringify(req),
    }),
  listHosts: async () =>
    asArray<HostConfig>(await request<unknown>('/api/hosts'), 'hosts').map(
      normalizeHostConfig,
    ),
  createHost: async (payload: HostUpsertPayload) =>
    normalizeHostConfig(
      await request<HostConfig>('/api/hosts', {
        method: 'POST',
        body: JSON.stringify(payload),
      }),
    ),
  updateHost: async (id: string, payload: Partial<HostUpsertPayload>) =>
    normalizeHostConfig(
      await request<HostConfig>(`/api/hosts/${encodeURIComponent(id)}`, {
        method: 'PUT',
        body: JSON.stringify(payload),
      }),
    ),
  deleteHost: (id: string) =>
    request<void>(`/api/hosts/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  duplicateHost: async (id: string) =>
    normalizeHostConfig(
      await request<HostConfig>(`/api/hosts/${encodeURIComponent(id)}/duplicate`, {
        method: 'POST',
      }),
    ),
  reorderHosts: (ids: string[]) =>
    request<void>('/api/hosts/order', {
      method: 'PUT',
      body: JSON.stringify({ ids }),
    }),
  pauseHost: (id: string) =>
    request<void>(`/api/hosts/${encodeURIComponent(id)}/pause`, { method: 'POST' }),
  resumeHost: (id: string) =>
    request<void>(`/api/hosts/${encodeURIComponent(id)}/resume`, { method: 'POST' }),
  getHostTrends: async (id: string, range: '15m' | '1h' | '6h' | '24h' = '1h') =>
    asArray<TrendPoint>(
      await request<unknown>(
        `/api/hosts/${encodeURIComponent(id)}/trends?range=${encodeURIComponent(range)}`,
      ),
      'points',
    ),
  getHostSSHCommand: (id: string) =>
    request<SSHCommandResponse>(`/api/hosts/${encodeURIComponent(id)}/ssh-command`),

  // Tasks
  listTasks: async () =>
    asArray<TaskConfig>(await request<unknown>('/api/tasks'), 'tasks'),
  createTask: (payload: TaskUpsertPayload) =>
    request<TaskConfig>('/api/tasks', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updateTask: (id: string, payload: Partial<TaskUpsertPayload>) =>
    request<TaskConfig>(`/api/tasks/${encodeURIComponent(id)}`, {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
  deleteTask: (id: string) =>
    request<void>(`/api/tasks/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  dismissTask: (id: string) =>
    request<void>(`/api/tasks/${encodeURIComponent(id)}/dismiss`, { method: 'POST' }),
  getTaskHistory: async () =>
    asArray<TaskHistoryEntry>(
      await request<unknown>('/api/tasks/history'),
      'history',
    ),
  getTaskLogs: async (id: string, lines = 100) =>
    normalizeTaskLog(
      await request<unknown>(
        `/api/tasks/${encodeURIComponent(id)}/logs?lines=${encodeURIComponent(String(lines))}`,
      ),
      id,
    ),

  // Alerts
  getAlertRules: () => request<AlertRuleConfig>('/api/alerts/rules'),
  updateAlertRules: (payload: AlertRuleUpdatePayload) =>
    request<AlertRuleConfig>('/api/alerts/rules', {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
  getAlertEvents: async () =>
    asArray<AlertEvent>(await request<unknown>('/api/alerts/events'), 'events'),
  markAlertsRead: (ids?: string[]) =>
    request<void>('/api/alerts/events/read', {
      method: 'POST',
      body: JSON.stringify(ids && ids.length > 0 ? { ids } : { all: true }),
    }),
  testWebhook: () =>
    request<{ ok?: boolean; status_code?: number; message?: string }>(
      '/api/alerts/test-webhook',
      { method: 'POST', body: JSON.stringify({}) },
    ),

  // Quick Actions
  listActions: async () =>
    asArray<QuickActionConfig>(await request<unknown>('/api/actions'), 'actions'),
  createAction: (payload: QuickActionUpsertPayload) =>
    request<QuickActionConfig>('/api/actions', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updateAction: (id: string, payload: Partial<QuickActionUpsertPayload>) =>
    request<QuickActionConfig>(`/api/actions/${encodeURIComponent(id)}`, {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
  deleteAction: (id: string) =>
    request<void>(`/api/actions/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  runQuickAction: (
    hostId: string,
    actionId: string,
    body: QuickActionRunRequest = {},
  ) =>
    request<QuickActionResult>(
      `/api/hosts/${encodeURIComponent(hostId)}/actions/${encodeURIComponent(actionId)}/run`,
      {
        method: 'POST',
        body: JSON.stringify(body),
      },
    ),

  // Preferences & System
  getPreferences: () => request<Preferences>('/api/preferences'),
  updatePreferences: (payload: PreferencesUpdatePayload) =>
    request<Preferences>('/api/preferences', {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
  sendLifecycleEvent: (
    event: LifecycleEventType,
    extra?: Record<string, unknown>,
  ) =>
    request<void>('/api/system/lifecycle', {
      method: 'POST',
      body: JSON.stringify({ event, ...(extra ?? {}) }),
    }),
  setPopoverVisibility: (open: boolean) =>
    request<void>('/api/system/popover', {
      method: 'POST',
      body: JSON.stringify({ open }),
    }),

  // Portability & Diagnostics
  exportConfig: () => request<RedactedConfigExport>('/api/config/export'),
  importConfig: (
    payload: RedactedConfigExport,
    mode: 'merge' | 'replace' = 'merge',
  ) =>
    request<void>(`/api/config/import?mode=${encodeURIComponent(mode)}`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  getDiagnostics: () => request<DiagnosticsResponse>('/api/diagnostics'),
};
