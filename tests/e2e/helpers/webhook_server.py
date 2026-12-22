"""Loopback HTTP webhook capture server for Moni alert forwarding (`A6`) E2E tests.

Uses Python 3.12 standard library only (`http.server.ThreadingHTTPServer`).
"""

from __future__ import annotations

from dataclasses import dataclass
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import threading
import time
from typing import Any, Callable


@dataclass(frozen=True)
class CapturedWebhookRequest:
    """Immutable record of an HTTP request received by `WebhookReceiver`."""

    method: str
    path: str
    headers: dict[str, str]
    headers_lower: dict[str, str]
    raw_body: bytes
    text_body: str
    json_body: Any
    received_at: float
    monotonic_at: float
    remote_addr: str

    def header(self, name: str, default: str | None = None) -> str | None:
        """Case-insensitive header lookup."""
        return self.headers_lower.get(name.lower(), default)


class _ReusableThreadingHTTPServer(ThreadingHTTPServer):
    daemon_threads = True
    allow_reuse_address = True


def _read_chunked_body(rfile: Any) -> bytes:
    """Decode an HTTP/1.1 `Transfer-Encoding: chunked` request body."""
    chunks: list[bytes] = []
    while True:
        size_line = rfile.readline()
        if not size_line:
            break
        size_token = size_line.split(b";", 1)[0].strip()
        if not size_token:
            continue
        chunk_size = int(size_token, 16)
        if chunk_size == 0:
            # Consume trailing headers up to the terminating empty line.
            while True:
                trailer = rfile.readline()
                if not trailer or trailer in (b"\r\n", b"\n"):
                    break
            break
        data = rfile.read(chunk_size)
        chunks.append(data)
        # Consume trailing CRLF after chunk payload.
        rfile.readline()
    return b"".join(chunks)


class WebhookReceiver:
    """Thread-safe loopback HTTP server that captures incoming webhook deliveries."""

    def __init__(self, host: str = "127.0.0.1", port: int = 0) -> None:
        self.host = host
        self._requested_port = port
        self.port: int = port

        self._lock = threading.Lock()
        self._cond = threading.Condition(self._lock)
        self._stop_event = threading.Event()

        self._requests: list[CapturedWebhookRequest] = []
        self._status: int = 200
        self._response_body: bytes = b'{"ok":true}'
        self._response_headers: dict[str, str] = {"Content-Type": "application/json"}
        self._delay_sec: float = 0.0

        self._server: _ReusableThreadingHTTPServer | None = None
        self._thread: threading.Thread | None = None

    @property
    def base_url(self) -> str:
        return f"http://{self.host}:{self.port}"

    @property
    def url(self) -> str:
        return f"http://{self.host}:{self.port}/webhook"

    def start(self) -> WebhookReceiver:
        """Start the background `ThreadingHTTPServer` bound strictly to loopback."""
        if self._server is not None:
            return self

        self._stop_event.clear()
        receiver = self

        class _Handler(BaseHTTPRequestHandler):
            protocol_version = "HTTP/1.1"

            def log_message(self, format: str, *args: object) -> None:  # noqa: A002
                return

            def _read_body(self) -> bytes:
                transfer_encoding = (self.headers.get("Transfer-Encoding") or "").lower()
                if "chunked" in transfer_encoding:
                    return _read_chunked_body(self.rfile)
                content_length_raw = self.headers.get("Content-Length")
                if not content_length_raw:
                    return b""
                try:
                    length = max(0, int(content_length_raw))
                except ValueError:
                    return b""
                return self.rfile.read(length) if length > 0 else b""

            def _handle(self, method: str) -> None:
                raw_body = self._read_body()
                text_body = raw_body.decode("utf-8", errors="replace")
                try:
                    json_body = json.loads(text_body) if text_body.strip() else None
                except json.JSONDecodeError:
                    json_body = None

                headers_dict = {k: v for k, v in self.headers.items()}
                headers_lower = {k.lower(): v for k, v in self.headers.items()}
                remote_addr = (
                    f"{self.client_address[0]}:{self.client_address[1]}"
                    if self.client_address
                    else ""
                )

                record = CapturedWebhookRequest(
                    method=method,
                    path=self.path,
                    headers=headers_dict,
                    headers_lower=headers_lower,
                    raw_body=raw_body,
                    text_body=text_body,
                    json_body=json_body,
                    received_at=time.time(),
                    monotonic_at=time.monotonic(),
                    remote_addr=remote_addr,
                )

                with receiver._cond:
                    receiver._requests.append(record)
                    status = receiver._status
                    resp_body = receiver._response_body
                    resp_headers = dict(receiver._response_headers)
                    delay_sec = receiver._delay_sec
                    receiver._cond.notify_all()

                if delay_sec > 0:
                    receiver._stop_event.wait(delay_sec)

                try:
                    self.send_response(status)
                    has_content_type = any(k.lower() == "content-type" for k in resp_headers)
                    if not has_content_type:
                        self.send_header("Content-Type", "application/json")
                    for hk, hv in resp_headers.items():
                        if hk.lower() == "content-length":
                            continue
                        self.send_header(hk, hv)
                    self.send_header("Content-Length", str(len(resp_body)))
                    self.send_header("Connection", "close")
                    self.end_headers()
                    if method != "HEAD" and resp_body:
                        self.wfile.write(resp_body)
                    self.wfile.flush()
                except (BrokenPipeError, ConnectionResetError, OSError):
                    pass

            def do_POST(self) -> None:  # noqa: N802
                self._handle("POST")

            def do_PUT(self) -> None:  # noqa: N802
                self._handle("PUT")

            def do_PATCH(self) -> None:  # noqa: N802
                self._handle("PATCH")

            def do_GET(self) -> None:  # noqa: N802
                self._handle("GET")

            def do_DELETE(self) -> None:  # noqa: N802
                self._handle("DELETE")

            def do_HEAD(self) -> None:  # noqa: N802
                self._handle("HEAD")

        server = _ReusableThreadingHTTPServer((self.host, self._requested_port), _Handler)
        self.port = int(server.server_address[1])
        self._server = server
        self._thread = threading.Thread(
            target=server.serve_forever,
            kwargs={"poll_interval": 0.05},
            name="moni-e2e-webhook",
            daemon=True,
        )
        self._thread.start()
        return self

    def stop(self) -> None:
        """Idempotently abort any delayed handlers and shut down the HTTP server."""
        self._stop_event.set()
        server = self._server
        thread = self._thread
        self._server = None
        self._thread = None
        if server is not None:
            try:
                server.shutdown()
            except Exception:
                pass
            try:
                server.server_close()
            except Exception:
                pass
        if thread is not None and thread.is_alive():
            thread.join(timeout=3.0)

    def set_response(
        self,
        status: int = 200,
        body: bytes | str = b'{"ok":true}',
        headers: dict[str, str] | None = None,
        delay_sec: float = 0.0,
    ) -> None:
        """Configure the HTTP response status, body, headers, and optional delay."""
        body_bytes = body.encode("utf-8") if isinstance(body, str) else bytes(body)
        with self._lock:
            self._status = int(status)
            self._response_body = body_bytes
            self._response_headers = (
                dict(headers) if headers is not None else {"Content-Type": "application/json"}
            )
            self._delay_sec = max(0.0, float(delay_sec))

    def requests(self) -> list[CapturedWebhookRequest]:
        """Return a thread-safe snapshot of all captured requests."""
        with self._lock:
            return list(self._requests)

    def clear(self) -> None:
        """Clear all previously captured requests."""
        with self._lock:
            self._requests.clear()

    def wait_for_request(
        self,
        predicate: Callable[[CapturedWebhookRequest], bool] | None = None,
        timeout: float = 10.0,
    ) -> CapturedWebhookRequest:
        """Wait until a captured request satisfies *predicate* (or any request if None)."""
        deadline = time.monotonic() + max(0.05, timeout)
        with self._cond:
            while True:
                for req in self._requests:
                    if predicate is None or predicate(req):
                        return req
                remaining = deadline - time.monotonic()
                if remaining <= 0:
                    summary = [
                        f"{r.method} {r.path} body={r.text_body[:120]!r}" for r in self._requests
                    ]
                    raise TimeoutError(
                        f"Timed out after {timeout:.2f}s waiting for matching webhook request. "
                        f"Captured {len(self._requests)} request(s): {summary}"
                    )
                self._cond.wait(timeout=remaining)

    def wait_for_count(
        self,
        count: int,
        timeout: float = 10.0,
    ) -> list[CapturedWebhookRequest]:
        """Wait until at least *count* requests have been captured."""
        deadline = time.monotonic() + max(0.05, timeout)
        with self._cond:
            while len(self._requests) < count:
                remaining = deadline - time.monotonic()
                if remaining <= 0:
                    summary = [
                        f"{r.method} {r.path} body={r.text_body[:120]!r}" for r in self._requests
                    ]
                    raise TimeoutError(
                        f"Timed out after {timeout:.2f}s waiting for {count} webhook request(s); "
                        f"only received {len(self._requests)}: {summary}"
                    )
                self._cond.wait(timeout=remaining)
            return list(self._requests)

    def __enter__(self) -> WebhookReceiver:
        return self.start()

    def __exit__(self, *exc: object) -> None:
        self.stop()
