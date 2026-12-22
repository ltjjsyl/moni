"""Pure-stdlib REST & SSE API client for Moni (`PROJECT.md §3`).

Covers all 25 documented REST/SSE endpoints, loopback `Origin`/`Host` header handling,
cross-origin / spoofed-host security helpers, chunked-safe W3C SSE streaming with clean
socket teardown, defensive state extractors, and `MONI_E2E_TIMEOUT_SCALE`-scaled waits.
"""

from __future__ import annotations

from dataclasses import dataclass
import http.client
import json
import queue
import socket
import threading
import time
from typing import Any, Callable, Iterable, Mapping, Sequence, TypeVar
from urllib.parse import quote, urlencode, urlparse

from helpers.moni_process import scale_timeout

T = TypeVar("T")
_MUTATING_METHODS = frozenset({"POST", "PUT", "PATCH", "DELETE"})


class APIError(RuntimeError):
    """Raised when an `APIResponse` fails `require_ok()` or `require_status()`."""

    def __init__(
        self,
        method: str,
        path: str,
        status: int,
        body_text: str,
        json_data: Any = None,
    ) -> None:
        self.method = method
        self.path = path
        self.status = status
        self.body_text = body_text
        self.json_data = json_data
        preview = body_text if len(body_text) <= 500 else f"{body_text[:500]}..."
        super().__init__(f"{method} {path} returned unexpected HTTP {status}: {preview}")


@dataclass(frozen=True)
class APIResponse:
    """Immutable HTTP response wrapper returned by every `MoniAPIClient` method."""

    method: str
    path: str
    status: int
    headers: dict[str, str]
    raw_body: bytes

    @property
    def ok(self) -> bool:
        return 200 <= self.status < 300

    @property
    def text(self) -> str:
        return self.raw_body.decode("utf-8", errors="replace")

    def header(self, name: str, default: str | None = None) -> str | None:
        return self.headers.get(name.lower(), default)

    def json(self) -> Any:
        text = self.text.strip()
        if not text:
            return None
        return json.loads(text)

    def _safe_json(self) -> Any:
        try:
            return self.json()
        except ValueError:
            return None

    def require_ok(self) -> Any:
        if not self.ok:
            raise APIError(self.method, self.path, self.status, self.text, self._safe_json())
        return self.json()

    def require_status(self, *expected_statuses: int) -> Any:
        if self.status not in expected_statuses:
            raise APIError(self.method, self.path, self.status, self.text, self._safe_json())
        return self.json()


@dataclass(frozen=True)
class SSEEvent:
    """Single Server-Sent Event parsed from `GET /api/events`."""

    event: str
    data: str
    id: str | None = None
    retry: int | None = None
    received_at: float = 0.0

    def json(self) -> Any:
        return json.loads(self.data)


class SSEStream:
    """Thread-safe chunked-SSE stream reader with clean socket shutdown."""

    def __init__(
        self,
        host: str,
        port: int,
        path: str = "/api/events",
        *,
        host_header: str | None = None,
        extra_headers: Mapping[str, str] | None = None,
        connect_timeout: float = 10.0,
    ) -> None:
        self._host = host
        self._port = port
        self._path = path
        self._stop_event = threading.Event()
        self._queue: queue.Queue[SSEEvent] = queue.Queue()
        self._history_lock = threading.Lock()
        self._history: list[SSEEvent] = []
        self._closed = False
        self._reader_error: BaseException | None = None

        conn = http.client.HTTPConnection(host, port, timeout=scale_timeout(connect_timeout))
        conn.connect()
        # Once connected, remove per-read socket timeout so idle SSE streams stay open;
        # close() unblocks readline() immediately via sock.shutdown(SHUT_RDWR).
        if conn.sock is not None:
            conn.sock.settimeout(None)

        conn.putrequest("GET", path, skip_host=True, skip_accept_encoding=True)
        conn.putheader("Host", host_header or f"{host}:{port}")
        conn.putheader("Accept", "text/event-stream")
        conn.putheader("Cache-Control", "no-cache")
        if extra_headers:
            for k, v in extra_headers.items():
                conn.putheader(k, v)
        conn.endheaders()

        resp = conn.getresponse()
        self._conn = conn
        self._resp = resp
        self.status: int = resp.status
        self.headers: dict[str, str] = {k.lower(): v for k, v in resp.getheaders()}

        if resp.status != 200:
            body = resp.read().decode("utf-8", errors="replace")
            self.close()
            raise APIError("GET", path, resp.status, body)

        self._thread = threading.Thread(
            target=self._reader_loop,
            name="moni-e2e-sse-reader",
            daemon=True,
        )
        self._thread.start()

    def _dispatch(
        self,
        event_type: str,
        data_lines: list[str],
        event_id: str | None,
        retry_ms: int | None,
    ) -> None:
        if not data_lines:
            return
        evt = SSEEvent(
            event=event_type or "message",
            data="\n".join(data_lines),
            id=event_id,
            retry=retry_ms,
            received_at=time.monotonic(),
        )
        with self._history_lock:
            self._history.append(evt)
        self._queue.put(evt)

    def _reader_loop(self) -> None:
        event_type = ""
        data_lines: list[str] = []
        event_id: str | None = None
        retry_ms: int | None = None

        try:
            while not self._stop_event.is_set():
                raw_line = self._resp.readline()
                if not raw_line:
                    break
                line = raw_line.decode("utf-8", errors="replace").rstrip("\r\n")

                if line == "":
                    self._dispatch(event_type, data_lines, event_id, retry_ms)
                    event_type = ""
                    data_lines = []
                    retry_ms = None
                    continue

                if line.startswith(":"):
                    # Comment / heartbeat line
                    continue

                if ":" in line:
                    field_name, field_value = line.split(":", 1)
                    if field_value.startswith(" "):
                        field_value = field_value[1:]
                else:
                    field_name, field_value = line, ""

                if field_name == "event":
                    event_type = field_value
                elif field_name == "data":
                    data_lines.append(field_value)
                elif field_name == "id":
                    if "\x00" not in field_value:
                        event_id = field_value
                elif field_name == "retry":
                    if field_value.isdigit():
                        retry_ms = int(field_value)
        except BaseException as exc:
            if not self._stop_event.is_set():
                self._reader_error = exc

    def next_event(self, *, timeout: float = 5.0) -> SSEEvent | None:
        """Pop the next `SSEEvent` within `scale_timeout(timeout)`, or return `None`."""
        try:
            return self._queue.get(timeout=scale_timeout(timeout))
        except queue.Empty:
            return None

    def wait_for_event(
        self,
        event_types: str | Iterable[str],
        *,
        predicate: Callable[[SSEEvent], bool] | None = None,
        timeout: float = 10.0,
    ) -> SSEEvent:
        """Consume events until one matches *event_types* and optional *predicate*."""
        allowed = {event_types} if isinstance(event_types, str) else set(event_types)
        scaled = scale_timeout(timeout)
        deadline = time.monotonic() + scaled

        while True:
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                hist = self.history()
                seen_summary = [f"{e.event}({len(e.data)}B)" for e in hist[-20:]]
                raise TimeoutError(
                    f"Timed out after {scaled:.2f}s waiting for SSE event in {sorted(allowed)}. "
                    f"Received {len(hist)} event(s); recent={seen_summary}"
                )
            try:
                evt = self._queue.get(timeout=min(remaining, 0.25))
            except queue.Empty:
                continue
            if evt.event in allowed and (predicate is None or predicate(evt)):
                return evt

    def collect_events(self, duration: float) -> list[SSEEvent]:
        """Collect all SSE events arriving over *duration* seconds."""
        collected: list[SSEEvent] = []
        deadline = time.monotonic() + max(0.05, float(duration))
        while True:
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                break
            try:
                collected.append(self._queue.get(timeout=min(remaining, 0.1)))
            except queue.Empty:
                continue
        return collected

    def drain(self) -> list[SSEEvent]:
        """Non-blockingly drain all currently queued events."""
        items: list[SSEEvent] = []
        while True:
            try:
                items.append(self._queue.get_nowait())
            except queue.Empty:
                break
        return items

    def history(self) -> list[SSEEvent]:
        """Thread-safe copy of all events received since stream open."""
        with self._history_lock:
            return list(self._history)

    def close(self) -> None:
        """Idempotently stop the reader thread via `sock.shutdown(SHUT_RDWR)` and close sockets."""
        if self._closed:
            return
        self._closed = True
        self._stop_event.set()

        sock = getattr(self._conn, "sock", None)
        if sock is not None:
            try:
                sock.shutdown(socket.SHUT_RDWR)
            except OSError:
                pass

        thread = getattr(self, "_thread", None)
        if thread is not None and thread.is_alive():
            thread.join(timeout=2.0)

        try:
            self._resp.close()
        except Exception:
            pass
        try:
            self._conn.close()
        except Exception:
            pass

    def __enter__(self) -> SSEStream:
        return self

    def __exit__(self, *exc: object) -> None:
        self.close()


# ---------------------------------------------------------------------------
# Defensive State Extractors & Scaled Wait Primitives
# ---------------------------------------------------------------------------

def extract_host_runtime(state: Mapping[str, Any], host_id: str) -> dict[str, Any] | None:
    """Extract `HostRuntimeState` whether `state['runtime']` is a dict or a list."""
    runtime = state.get("runtime")
    if isinstance(runtime, Mapping):
        entry = runtime.get(host_id)
        return dict(entry) if isinstance(entry, Mapping) else None
    if isinstance(runtime, list):
        for item in runtime:
            if isinstance(item, Mapping) and item.get("host_id") == host_id:
                return dict(item)
    return None


def extract_task_runtime(state: Mapping[str, Any], task_id: str) -> dict[str, Any] | None:
    """Extract `TaskRuntimeState` whether `state['task_runtime']` is a dict or a list."""
    runtime = state.get("task_runtime")
    if isinstance(runtime, Mapping):
        entry = runtime.get(task_id)
        return dict(entry) if isinstance(entry, Mapping) else None
    if isinstance(runtime, list):
        for item in runtime:
            if isinstance(item, Mapping) and item.get("task_id") == task_id:
                return dict(item)
    return None


def extract_list_payload(data: Any, *candidate_keys: str) -> list[dict[str, Any]]:
    """Return *data* if it is a list, else the first list found under *candidate_keys*."""
    if isinstance(data, list):
        return [item for item in data if isinstance(item, dict)]
    if isinstance(data, Mapping):
        for key in candidate_keys:
            val = data.get(key)
            if isinstance(val, list):
                return [item for item in val if isinstance(item, dict)]
    return []


def wait_for_condition(
    predicate: Callable[[], T | None],
    *,
    timeout: float = 10.0,
    interval: float = 0.2,
    description: str = "condition",
    on_timeout_info: Callable[[], str] | None = None,
) -> T:
    """Poll *predicate()* until it returns a truthy value; raise `TimeoutError` with context."""
    scaled = scale_timeout(timeout)
    deadline = time.monotonic() + scaled
    last_exc: Exception | None = None

    while True:
        try:
            result = predicate()
            if result:
                return result
            last_exc = None
        except Exception as exc:
            last_exc = exc

        if time.monotonic() >= deadline:
            extra = ""
            if on_timeout_info is not None:
                try:
                    extra = f"\nDiagnostics: {on_timeout_info()}"
                except Exception as diag_exc:
                    extra = f"\nDiagnostics failed: {diag_exc}"
            err_note = f" (last error: {last_exc!r})" if last_exc is not None else ""
            raise TimeoutError(
                f"Timed out after {scaled:.2f}s waiting for {description}{err_note}.{extra}"
            )
        time.sleep(max(0.02, interval))


class MoniAPIClient:
    """Complete opaque-box HTTP + SSE client covering all 25 routes in `PROJECT.md §3`."""

    _OMIT_ORIGIN = object()

    def __init__(self, base_url: str, *, default_timeout: float = 10.0) -> None:
        parsed = urlparse(base_url)
        if not parsed.hostname or not parsed.port:
            raise ValueError(f"Invalid Moni base_url: {base_url!r}")
        self.base_url = base_url.rstrip("/")
        self.host = parsed.hostname
        self.port = int(parsed.port)
        self.scheme = parsed.scheme or "http"
        self.default_origin = f"{self.scheme}://{self.host}:{self.port}"
        self.default_host_header = f"{self.host}:{self.port}"
        self.default_timeout = default_timeout

    def request(
        self,
        method: str,
        path: str,
        *,
        params: Mapping[str, Any] | None = None,
        json_body: Any = None,
        raw_body: bytes | None = None,
        headers: Mapping[str, str] | None = None,
        origin: str | None | object = _OMIT_ORIGIN,
        host_header: str | None = None,
        timeout: float | None = None,
    ) -> APIResponse:
        """Send an HTTP/1.1 request to loopback Moni with exact `Host` and `Origin` control."""
        method_up = method.upper()
        target = path if path.startswith("/") else f"/{path}"
        if params:
            query_pairs = [(k, str(v)) for k, v in params.items() if v is not None]
            if query_pairs:
                sep = "&" if "?" in target else "?"
                target = f"{target}{sep}{urlencode(query_pairs)}"

        if raw_body is not None and json_body is not None:
            raise ValueError("Specify either json_body or raw_body, not both")

        body_bytes: bytes = b""
        req_headers: dict[str, str] = {}
        if json_body is not None:
            body_bytes = json.dumps(json_body, ensure_ascii=False).encode("utf-8")
            req_headers["Content-Type"] = "application/json"
        elif raw_body is not None:
            body_bytes = bytes(raw_body)

        if method_up in ("GET", "HEAD"):
            req_headers["Accept"] = "application/json"

        effective_host = host_header if host_header is not None else self.default_host_header
        req_headers["Host"] = effective_host

        if origin is self._OMIT_ORIGIN:
            if method_up in _MUTATING_METHODS:
                req_headers["Origin"] = self.default_origin
        elif isinstance(origin, str):
            req_headers["Origin"] = origin
        # If origin is explicitly None, omit Origin header entirely.

        if body_bytes or method_up in _MUTATING_METHODS:
            req_headers["Content-Length"] = str(len(body_bytes))

        if headers:
            for k, v in headers.items():
                req_headers[k] = v

        eff_timeout = scale_timeout(self.default_timeout if timeout is None else timeout)
        conn = http.client.HTTPConnection(self.host, self.port, timeout=eff_timeout)
        try:
            conn.putrequest(method_up, target, skip_host=True, skip_accept_encoding=True)
            for hk, hv in req_headers.items():
                conn.putheader(hk, hv)
            conn.endheaders(body_bytes if body_bytes else None)
            resp = conn.getresponse()
            raw = resp.read()
            resp_headers = {k.lower(): v for k, v in resp.getheaders()}
            return APIResponse(
                method=method_up,
                path=target,
                status=resp.status,
                headers=resp_headers,
                raw_body=raw,
            )
        finally:
            conn.close()

    # --- Loopback Origin / Host Security Guard Helpers ---

    def send_cross_origin(
        self,
        method: str,
        path: str,
        *,
        json_body: Any = None,
        evil_origin: str = "https://evil.example",
        host_header: str | None = None,
        params: Mapping[str, Any] | None = None,
        timeout: float = 10.0,
    ) -> APIResponse:
        """Send a request with a non-loopback `Origin` header to test Origin-guard rejection."""
        return self.request(
            method,
            path,
            params=params,
            json_body=json_body,
            origin=evil_origin,
            host_header=host_header,
            timeout=timeout,
        )

    def send_with_spoofed_host(
        self,
        method: str,
        path: str,
        *,
        spoofed_host: str = "evil.example",
        origin: str | None = None,
        json_body: Any = None,
        timeout: float = 10.0,
    ) -> APIResponse:
        """Send a request with a non-loopback `Host` header (DNS-rebinding check)."""
        return self.request(
            method,
            path,
            json_body=json_body,
            origin=origin,
            host_header=spoofed_host,
            timeout=timeout,
        )

    def send_without_origin(
        self,
        method: str,
        path: str,
        *,
        json_body: Any = None,
        timeout: float = 10.0,
    ) -> APIResponse:
        """Send a request omitting the `Origin` header entirely."""
        return self.request(
            method,
            path,
            json_body=json_body,
            origin=None,
            timeout=timeout,
        )

    # --- All 25 Endpoints from PROJECT.md §3 ---

    # 1. GET /api/health
    def get_health(self) -> APIResponse:
        return self.request("GET", "/api/health")

    # 2. GET /api/state
    def get_state(self) -> APIResponse:
        return self.request("GET", "/api/state")

    # 3. GET /api/events
    def open_sse_stream(
        self,
        *,
        connect_timeout: float = 10.0,
        headers: Mapping[str, str] | None = None,
    ) -> SSEStream:
        return SSEStream(
            self.host,
            self.port,
            "/api/events",
            host_header=self.default_host_header,
            extra_headers=headers,
            connect_timeout=connect_timeout,
        )

    # 4. POST /api/refresh
    def trigger_refresh(self, host_id: str | None = None) -> APIResponse:
        body: dict[str, Any] = {"host_id": host_id} if host_id is not None else {}
        return self.request("POST", "/api/refresh", json_body=body)

    # 5. GET /api/ssh-config/discover
    def discover_ssh_config(self) -> APIResponse:
        return self.request("GET", "/api/ssh-config/discover")

    # 6. POST /api/hosts/test
    def test_host(self, payload: dict[str, Any], *, timeout: float = 20.0) -> APIResponse:
        return self.request("POST", "/api/hosts/test", json_body=payload, timeout=timeout)

    # 7. Host CRUD + duplicate
    def list_hosts(self) -> APIResponse:
        return self.request("GET", "/api/hosts")

    def create_host(self, payload: dict[str, Any]) -> APIResponse:
        return self.request("POST", "/api/hosts", json_body=payload)

    def update_host(self, host_id: str, payload: dict[str, Any]) -> APIResponse:
        return self.request("PUT", f"/api/hosts/{quote(host_id, safe='')}", json_body=payload)

    def delete_host(self, host_id: str) -> APIResponse:
        return self.request("DELETE", f"/api/hosts/{quote(host_id, safe='')}")

    def duplicate_host(self, host_id: str) -> APIResponse:
        return self.request("POST", f"/api/hosts/{quote(host_id, safe='')}/duplicate", json_body={})

    # 8. PUT /api/hosts/order
    def reorder_hosts(self, ids: Sequence[str]) -> APIResponse:
        return self.request("PUT", "/api/hosts/order", json_body={"ids": list(ids)})

    # 9. POST /api/hosts/:id/pause & resume
    def pause_host(self, host_id: str) -> APIResponse:
        return self.request("POST", f"/api/hosts/{quote(host_id, safe='')}/pause", json_body={})

    def resume_host(self, host_id: str) -> APIResponse:
        return self.request("POST", f"/api/hosts/{quote(host_id, safe='')}/resume", json_body={})

    # 10. GET /api/hosts/:id/trends?range=1h
    def get_host_trends(self, host_id: str, *, range_str: str = "1h") -> APIResponse:
        return self.request(
            "GET",
            f"/api/hosts/{quote(host_id, safe='')}/trends",
            params={"range": range_str},
        )

    # 11. GET /api/hosts/:id/ssh-command
    def get_host_ssh_command(self, host_id: str) -> APIResponse:
        return self.request("GET", f"/api/hosts/{quote(host_id, safe='')}/ssh-command")

    # 12. Task CRUD
    def list_tasks(self) -> APIResponse:
        return self.request("GET", "/api/tasks")

    def create_task(self, payload: dict[str, Any]) -> APIResponse:
        return self.request("POST", "/api/tasks", json_body=payload)

    def update_task(self, task_id: str, payload: dict[str, Any]) -> APIResponse:
        return self.request("PUT", f"/api/tasks/{quote(task_id, safe='')}", json_body=payload)

    def delete_task(self, task_id: str) -> APIResponse:
        return self.request("DELETE", f"/api/tasks/{quote(task_id, safe='')}")

    # 13. POST /api/tasks/:id/dismiss
    def dismiss_task(self, task_id: str) -> APIResponse:
        return self.request("POST", f"/api/tasks/{quote(task_id, safe='')}/dismiss", json_body={})

    # 14. GET /api/tasks/history
    def get_task_history(self) -> APIResponse:
        return self.request("GET", "/api/tasks/history")

    # 15. GET /api/tasks/:id/logs?lines=100
    def get_task_logs(
        self,
        task_id: str,
        *,
        lines: int = 100,
        timeout: float = 20.0,
    ) -> APIResponse:
        return self.request(
            "GET",
            f"/api/tasks/{quote(task_id, safe='')}/logs",
            params={"lines": int(lines)},
            timeout=timeout,
        )

    # 16. Alert rules
    def get_alert_rules(self) -> APIResponse:
        return self.request("GET", "/api/alerts/rules")

    def update_alert_rules(self, payload: dict[str, Any]) -> APIResponse:
        return self.request("PUT", "/api/alerts/rules", json_body=payload)

    # 17. Alert events + read
    def get_alert_events(self) -> APIResponse:
        return self.request("GET", "/api/alerts/events")

    def mark_alerts_read(self, ids: Sequence[str] | None = None) -> APIResponse:
        body: dict[str, Any] = {"ids": list(ids)} if ids is not None else {}
        return self.request("POST", "/api/alerts/events/read", json_body=body)

    # 18. POST /api/alerts/test-webhook
    def test_webhook(self, payload: dict[str, Any] | None = None) -> APIResponse:
        return self.request("POST", "/api/alerts/test-webhook", json_body=payload or {})

    # 19. Custom Quick Actions CRUD
    def list_actions(self) -> APIResponse:
        return self.request("GET", "/api/actions")

    def create_action(self, payload: dict[str, Any]) -> APIResponse:
        return self.request("POST", "/api/actions", json_body=payload)

    def update_action(self, action_id: str, payload: dict[str, Any]) -> APIResponse:
        return self.request("PUT", f"/api/actions/{quote(action_id, safe='')}", json_body=payload)

    def delete_action(self, action_id: str) -> APIResponse:
        return self.request("DELETE", f"/api/actions/{quote(action_id, safe='')}")

    # 20. POST /api/hosts/:id/actions/:actionId/run
    def run_action(
        self,
        host_id: str,
        action_id: str,
        *,
        confirmed: bool | None = None,
        target_host_name: str | None = None,
        extra: dict[str, Any] | None = None,
        timeout: float = 30.0,
    ) -> APIResponse:
        body: dict[str, Any] = {}
        if confirmed is not None:
            body["confirmed"] = bool(confirmed)
        if target_host_name is not None:
            body["target_host_name"] = target_host_name
        if extra:
            body.update(extra)
        return self.request(
            "POST",
            f"/api/hosts/{quote(host_id, safe='')}/actions/{quote(action_id, safe='')}/run",
            json_body=body,
            timeout=timeout,
        )

    # 21. Preferences
    def get_preferences(self) -> APIResponse:
        return self.request("GET", "/api/preferences")

    def update_preferences(self, payload: dict[str, Any]) -> APIResponse:
        return self.request("PUT", "/api/preferences", json_body=payload)

    # 22. POST /api/system/lifecycle
    def send_lifecycle_event(
        self,
        event: str,
        *,
        extra: dict[str, Any] | None = None,
    ) -> APIResponse:
        body: dict[str, Any] = {"event": event}
        if extra:
            body.update(extra)
        return self.request("POST", "/api/system/lifecycle", json_body=body)

    # 23. POST /api/system/popover
    def set_popover_open(self, is_open: bool) -> APIResponse:
        return self.request("POST", "/api/system/popover", json_body={"open": bool(is_open)})

    # 24. Config export/import
    def export_config(self) -> APIResponse:
        return self.request("GET", "/api/config/export")

    def import_config(self, payload: dict[str, Any]) -> APIResponse:
        return self.request("POST", "/api/config/import", json_body=payload)

    # 25. GET /api/diagnostics
    def get_diagnostics(self) -> APIResponse:
        return self.request("GET", "/api/diagnostics")

    # --- Higher-Level Convenience & Scaled Polling Helpers ---

    def set_license_tier(self, tier: str, *, license_key: str | None = None) -> APIResponse:
        payload: dict[str, Any] = {"license_tier": tier}
        if license_key is not None:
            payload["license_key"] = license_key
        return self.update_preferences(payload)

    def get_host_runtime(self, host_id: str) -> dict[str, Any] | None:
        state = self.get_state().require_ok()
        return extract_host_runtime(state, host_id) if isinstance(state, Mapping) else None

    def get_task_runtime(self, task_id: str) -> dict[str, Any] | None:
        state = self.get_state().require_ok()
        return extract_task_runtime(state, task_id) if isinstance(state, Mapping) else None

    def wait_for_condition(
        self,
        predicate: Callable[[], T | None],
        *,
        timeout: float = 10.0,
        interval: float = 0.2,
        description: str = "condition",
        on_timeout_info: Callable[[], str] | None = None,
    ) -> T:
        return wait_for_condition(
            predicate,
            timeout=timeout,
            interval=interval,
            description=description,
            on_timeout_info=on_timeout_info,
        )

    def wait_for_host_status(
        self,
        host_id: str,
        expected_statuses: str | Iterable[str],
        *,
        require_snapshot: bool = False,
        timeout: float = 15.0,
        interval: float = 0.25,
    ) -> dict[str, Any]:
        allowed = (
            {expected_statuses} if isinstance(expected_statuses, str) else set(expected_statuses)
        )
        last_seen: dict[str, Any] = {"runtime": None}

        def _check() -> dict[str, Any] | None:
            rt = self.get_host_runtime(host_id)
            last_seen["runtime"] = rt
            if rt is None:
                return None
            if rt.get("status") not in allowed:
                return None
            if require_snapshot and not rt.get("last_snapshot"):
                return None
            return rt

        return wait_for_condition(
            _check,
            timeout=timeout,
            interval=interval,
            description=f"host {host_id!r} status in {sorted(allowed)} (require_snapshot={require_snapshot})",
            on_timeout_info=lambda: json.dumps(last_seen["runtime"], ensure_ascii=False),
        )

    def wait_for_host_snapshot_update(
        self,
        host_id: str,
        previous_collected_at: str | None,
        *,
        timeout: float = 15.0,
        interval: float = 0.25,
    ) -> dict[str, Any]:
        last_seen: dict[str, Any] = {"runtime": None}

        def _check() -> dict[str, Any] | None:
            rt = self.get_host_runtime(host_id)
            last_seen["runtime"] = rt
            if not rt:
                return None
            snap = rt.get("last_snapshot")
            if not isinstance(snap, Mapping):
                return None
            collected_at = snap.get("collected_at")
            if collected_at and collected_at != previous_collected_at:
                return rt
            return None

        return wait_for_condition(
            _check,
            timeout=timeout,
            interval=interval,
            description=f"host {host_id!r} snapshot collected_at != {previous_collected_at!r}",
            on_timeout_info=lambda: json.dumps(last_seen["runtime"], ensure_ascii=False),
        )

    def wait_for_task_state(
        self,
        task_id: str,
        expected_states: str | Iterable[str],
        *,
        timeout: float = 15.0,
        interval: float = 0.25,
    ) -> dict[str, Any]:
        allowed = {expected_states} if isinstance(expected_states, str) else set(expected_states)
        last_seen: dict[str, Any] = {"runtime": None}

        def _check() -> dict[str, Any] | None:
            rt = self.get_task_runtime(task_id)
            last_seen["runtime"] = rt
            if rt and rt.get("state") in allowed:
                return rt
            return None

        return wait_for_condition(
            _check,
            timeout=timeout,
            interval=interval,
            description=f"task {task_id!r} state in {sorted(allowed)}",
            on_timeout_info=lambda: json.dumps(last_seen["runtime"], ensure_ascii=False),
        )

    def wait_for_alert(
        self,
        *,
        category: str | None = None,
        host_id: str | None = None,
        task_id: str | None = None,
        severity: str | None = None,
        include_suppressed: bool = False,
        after_ids: set[str] | None = None,
        predicate: Callable[[dict[str, Any]], bool] | None = None,
        timeout: float = 15.0,
        interval: float = 0.25,
    ) -> dict[str, Any]:
        last_events: dict[str, list[dict[str, Any]]] = {"events": []}

        def _check() -> dict[str, Any] | None:
            raw = self.get_alert_events().require_ok()
            events = extract_list_payload(raw, "events", "items", "alerts")
            last_events["events"] = events
            for evt in events:
                evt_id = str(evt.get("id", ""))
                if after_ids and evt_id in after_ids:
                    continue
                if not include_suppressed and evt.get("suppressed_reason"):
                    continue
                if category is not None and evt.get("category") != category:
                    continue
                if host_id is not None and evt.get("host_id") != host_id:
                    continue
                if task_id is not None and evt.get("task_id") != task_id:
                    continue
                if severity is not None and evt.get("severity") != severity:
                    continue
                if predicate is not None and not predicate(evt):
                    continue
                return evt
            return None

        return wait_for_condition(
            _check,
            timeout=timeout,
            interval=interval,
            description=(
                f"alert(category={category!r}, host_id={host_id!r}, task_id={task_id!r}, "
                f"severity={severity!r}, include_suppressed={include_suppressed})"
            ),
            on_timeout_info=lambda: json.dumps(last_events["events"][-10:], ensure_ascii=False),
        )
