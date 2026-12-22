// Resilient SSE client subscribing to all 7 canonical backend events from PROJECT.md §3.

export type SSEEventName =
  | 'state_sync'
  | 'host_updated'
  | 'task_updated'
  | 'alert_fired'
  | 'alert_resolved'
  | 'system_state'
  | 'summary_updated';

export type SSEConnectionState = 'connecting' | 'connected' | 'reconnecting' | 'closed';

export const CANONICAL_SSE_EVENTS: readonly SSEEventName[] = [
  'state_sync',
  'host_updated',
  'task_updated',
  'alert_fired',
  'alert_resolved',
  'system_state',
  'summary_updated',
] as const;

export interface EventSourceLike {
  onopen: ((ev: Event) => unknown) | null;
  onerror: ((ev: Event) => unknown) | null;
  onmessage: ((ev: MessageEvent) => unknown) | null;
  addEventListener: (type: string, listener: (ev: MessageEvent) => void) => void;
  close: () => void;
}

export type EventSourceConstructor = new (url: string) => EventSourceLike;

export interface MoniSSEOptions {
  url?: string;
  onEvent: (event: SSEEventName, data: unknown) => void;
  onStateChange?: (state: SSEConnectionState) => void;
  onReconnect?: () => void;
  EventSourceCtor?: EventSourceConstructor;
  baseDelayMs?: number;
  maxDelayMs?: number;
  jitterRatio?: number;
}

export class MoniSSEClient {
  private readonly url: string;
  private readonly onEvent: (event: SSEEventName, data: unknown) => void;
  private readonly onStateChange?: (state: SSEConnectionState) => void;
  private readonly onReconnect?: () => void;
  private readonly EventSourceCtor?: EventSourceConstructor;
  private readonly baseDelayMs: number;
  private readonly maxDelayMs: number;
  private readonly jitterRatio: number;

  private es: EventSourceLike | null = null;
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null;
  private attempt = 0;
  private hasConnectedOnce = false;
  private disposed = false;

  constructor(options: MoniSSEOptions) {
    this.url = options.url ?? '/api/events';
    this.onEvent = options.onEvent;
    this.onStateChange = options.onStateChange;
    this.onReconnect = options.onReconnect;
    this.EventSourceCtor =
      options.EventSourceCtor ??
      (typeof EventSource !== 'undefined'
        ? (EventSource as unknown as EventSourceConstructor)
        : undefined);
    this.baseDelayMs = options.baseDelayMs ?? 1000;
    this.maxDelayMs = options.maxDelayMs ?? 15000;
    this.jitterRatio = options.jitterRatio ?? 0.2;
  }

  connect(): void {
    if (this.disposed || !this.EventSourceCtor) return;
    this.cleanupSource();
    this.onStateChange?.(this.hasConnectedOnce ? 'reconnecting' : 'connecting');

    const source = new this.EventSourceCtor(this.url);
    this.es = source;

    source.onopen = () => {
      if (this.disposed) return;
      const wasReconnect = this.hasConnectedOnce;
      this.hasConnectedOnce = true;
      this.attempt = 0;
      this.onStateChange?.('connected');
      if (wasReconnect) {
        this.onReconnect?.();
      }
    };

    for (const eventName of CANONICAL_SSE_EVENTS) {
      source.addEventListener(eventName, (ev: MessageEvent) => {
        if (this.disposed) return;
        this.handleRawPayload(eventName, ev.data);
      });
    }

    source.onmessage = (ev: MessageEvent) => {
      if (this.disposed) return;
      const parsed = this.safeParse(ev.data);
      if (
        parsed &&
        typeof parsed === 'object' &&
        !Array.isArray(parsed) &&
        typeof (parsed as Record<string, unknown>).type === 'string'
      ) {
        const env = parsed as { type: string; data?: unknown };
        if ((CANONICAL_SSE_EVENTS as readonly string[]).includes(env.type)) {
          this.onEvent(env.type as SSEEventName, env.data ?? parsed);
        }
      }
    };

    source.onerror = () => {
      if (this.disposed) return;
      this.cleanupSource();
      this.onStateChange?.('reconnecting');
      this.scheduleReconnect();
    };
  }

  close(): void {
    this.disposed = true;
    if (this.reconnectTimer !== null) {
      clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
    this.cleanupSource();
    this.onStateChange?.('closed');
  }

  private cleanupSource(): void {
    if (this.es) {
      try {
        this.es.close();
      } catch {
        // ignore close errors
      }
      this.es = null;
    }
  }

  private scheduleReconnect(): void {
    if (this.disposed || this.reconnectTimer !== null) return;
    const exp = Math.min(this.maxDelayMs, this.baseDelayMs * Math.pow(2, this.attempt));
    const jitter =
      this.jitterRatio > 0 ? exp * this.jitterRatio * (Math.random() * 2 - 1) : 0;
    const delay = Math.max(100, Math.round(exp + jitter));
    this.attempt += 1;
    this.reconnectTimer = setTimeout(() => {
      this.reconnectTimer = null;
      this.connect();
    }, delay);
  }

  private handleRawPayload(eventName: SSEEventName, raw: unknown): void {
    const parsed = this.safeParse(raw);
    if (parsed !== undefined) {
      this.onEvent(eventName, parsed);
    }
  }

  private safeParse(raw: unknown): unknown {
    if (typeof raw !== 'string') return raw;
    if (raw.trim().length === 0) return undefined;
    try {
      return JSON.parse(raw);
    } catch {
      return undefined;
    }
  }
}
