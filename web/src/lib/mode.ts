// Unified Web <-> macOS Native Bridge (WKWebView `moniNative` & `__moniNativeDispatch`).

export type NativeAction =
  | 'open_terminal'
  | 'set_hide_dock'
  | 'set_launch_at_login'
  | 'copy_clipboard'
  | 'resize_popover'
  | 'close_popover'
  | 'quit';

export interface NativeDispatchEvent {
  type: 'focus_target' | 'open_settings';
  host_id?: string;
  task_id?: string;
  tab?: string;
}

interface WebKitMessageHandler {
  postMessage: (message: Record<string, unknown>) => void;
}

interface MoniWindow extends Window {
  webkit?: {
    messageHandlers?: {
      moniNative?: WebKitMessageHandler;
    };
  };
  __moniNativeDispatch?: (event: NativeDispatchEvent) => void;
}

export function isNativeWebViewMode(): boolean {
  if (typeof window === 'undefined') return false;
  return new URLSearchParams(window.location.search).get('mode') === 'native';
}

export function hasNativeBridge(): boolean {
  if (typeof window === 'undefined') return false;
  const w = window as MoniWindow;
  return Boolean(w.webkit?.messageHandlers?.moniNative);
}

export function postNativeMessage(
  action: NativeAction,
  payload?: Record<string, unknown>,
): boolean {
  if (typeof window === 'undefined') return false;
  const w = window as MoniWindow;
  const handler = w.webkit?.messageHandlers?.moniNative;
  if (!handler) return false;
  try {
    handler.postMessage({ action, ...(payload ?? {}) });
    return true;
  } catch {
    return false;
  }
}

export function registerNativeDispatch(
  handler: (event: NativeDispatchEvent) => void,
): () => void {
  if (typeof window === 'undefined') return () => {};
  const w = window as MoniWindow;
  w.__moniNativeDispatch = handler;
  return () => {
    if (w.__moniNativeDispatch === handler) {
      delete w.__moniNativeDispatch;
    }
  };
}
