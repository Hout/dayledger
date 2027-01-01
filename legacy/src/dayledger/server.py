"""Loopback HTTP server: request checks, static files and the API."""

from __future__ import annotations

import hmac
import json
import re
import secrets
import socketserver
import sqlite3
import sys
import threading
from collections.abc import Callable
from contextlib import closing, suppress
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from importlib import resources
from pathlib import Path
from typing import cast

from . import api
from .changes import Feed, stamp
from .config import Config
from .db import connect
from .errors import DatabaseError, InputError

HOST = "127.0.0.1"
MAX_BODY = 1024 * 1024
CHANGES_PATH = "/api/v1/changes"
# Longest a change request is held open, and how often the database is looked at.
POLL_WAIT = 25.0
WATCH_SECONDS = 0.25
# Only these paths serve files; the request path never names one.
STATIC_FILES = {
    "/": ("index.html", "text/html; charset=utf-8"),
    "/app.js": ("app.js", "text/javascript; charset=utf-8"),
    "/client.js": ("client.js", "text/javascript; charset=utf-8"),
    "/dom.js": ("dom.js", "text/javascript; charset=utf-8"),
    "/journal.js": ("journal.js", "text/javascript; charset=utf-8"),
    "/live.js": ("live.js", "text/javascript; charset=utf-8"),
    "/nav.js": ("nav.js", "text/javascript; charset=utf-8"),
    "/overview.js": ("overview.js", "text/javascript; charset=utf-8"),
    "/plan.js": ("plan.js", "text/javascript; charset=utf-8"),
    "/store.js": ("store.js", "text/javascript; charset=utf-8"),
    "/tags.js": ("tags.js", "text/javascript; charset=utf-8"),
    "/todos.js": ("todos.js", "text/javascript; charset=utf-8"),
    "/app.css": ("app.css", "text/css; charset=utf-8"),
}
SECURITY_HEADERS = (
    (
        "Content-Security-Policy",
        "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; "
        "form-action 'none'; object-src 'none'",
    ),
    ("X-Content-Type-Options", "nosniff"),
    ("Referrer-Policy", "no-referrer"),
    ("Cache-Control", "no-store"),
)


def _load_static() -> dict[str, api.Response]:
    root = resources.files(__package__) / "static"
    return {
        path: api.Response(200, (root / name).read_bytes(), content_type)
        for path, (name, content_type) in STATIC_FILES.items()
    }


class ChangeHub:
    """One thread watches the database and wakes every waiting request."""

    def __init__(self, path: Path) -> None:
        self.path = path
        self.stamp = ""
        self._changed = threading.Condition()
        self._closing = threading.Event()
        self._ready = threading.Event()
        self._thread = threading.Thread(target=self._watch, daemon=True)
        self._thread.start()
        self._ready.wait(5)

    def _watch(self) -> None:
        try:
            # A connection may only be used by the thread that opened it.
            with Feed(self.path) as feed:
                seen: object = None
                while not self._closing.is_set():
                    # Retried at the next round, so seen only moves after a good read.
                    with suppress(sqlite3.Error):
                        version = feed.version()
                        if version != seen:
                            latest = f"{version[0]}-{stamp(feed.conn)}".replace(" ", "")
                            seen = version
                            with self._changed:
                                self.stamp = latest
                                self._changed.notify_all()
                    self._ready.set()
                    self._closing.wait(WATCH_SECONDS)
        finally:
            self._ready.set()

    def wait(self, since: str, seconds: float) -> str:
        """The current stamp, once it differs from since or the time is up."""
        with self._changed:
            self._changed.wait_for(
                lambda: self.stamp != since or self._closing.is_set(), timeout=seconds
            )
            return self.stamp

    def close(self) -> None:
        self._closing.set()
        with self._changed:
            self._changed.notify_all()
        self._thread.join(5)


class JournalServer(ThreadingHTTPServer):
    def __init__(self, cfg: Config, db_path: Path, port: int) -> None:
        self.cfg = cfg
        self.db_path = db_path
        self.token = secrets.token_urlsafe(32)
        self.static = _load_static()
        self.poll_wait = POLL_WAIT
        super().__init__((HOST, port), _Handler)
        self.hub = ChangeHub(db_path)

    def server_close(self) -> None:
        # Also called when binding fails, before there is a hub.
        if hub := getattr(self, "hub", None):
            hub.close()
        super().server_close()

    def server_bind(self) -> None:
        # HTTPServer looks up the host's full name here, which can stall startup.
        socketserver.TCPServer.server_bind(self)
        self.server_name, self.server_port = HOST, self.server_address[1]

    def handle_error(self, request: object, client_address: object) -> None:
        exc = sys.exception()
        if not isinstance(exc, ConnectionError | TimeoutError):
            sys.stderr.write(f"error: request failed: {type(exc).__name__}\n")

    def api_response(self, method: str, path: str, query: str, body: bytes) -> api.Response:
        try:
            # connect() would create a missing database.
            if not self.db_path.is_file():
                raise DatabaseError("Database file is missing")
            with closing(connect(self.db_path)) as conn:
                return api.handle(conn, self.cfg, method, path, query, body=body)
        except Exception as exc:
            return api.error_response(exc)


class _Handler(BaseHTTPRequestHandler):
    # Socket timeout in seconds; the standard library sets none.
    timeout = 10

    @property
    def journal(self) -> JournalServer:
        return cast(JournalServer, self.server)

    def version_string(self) -> str:
        return "dayledger"

    def log_message(self, format: str, *args: object) -> None:
        """Log nothing: request lines can hold search terms."""

    def send_error(self, code: int, message: str | None = None, explain: str | None = None) -> None:
        """Used by the base class for requests it cannot parse or handle."""
        self._send(api.error(code, "input", "Bad request"))

    def _send(self, response: api.Response) -> None:
        self.send_response(response.status)
        for name, value in (*SECURITY_HEADERS, *response.headers):
            self.send_header(name, value)
        self.send_header("Content-Type", response.content_type)
        self.send_header("Content-Length", str(len(response.body)))
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(response.body)

    def _read_body(self) -> bytes | api.Response:
        """Read the body first, so that rejections reach the client cleanly."""
        if self.headers.get("Transfer-Encoding") is not None:
            return api.error(400, "input", "Transfer-Encoding is not supported")
        lengths = self.headers.get_all("Content-Length", [])
        if not lengths and self.command not in {"POST", "PUT", "PATCH"}:
            return b""
        if len(lengths) != 1 or not re.fullmatch(r"[0-9]{1,10}", lengths[0]):
            return api.error(400, "input", "A valid Content-Length is required")
        length = int(lengths[0])
        if length > MAX_BODY:
            return api.error(413, "too_large", "Request body is larger than 1 MiB")
        body = self.rfile.read(length)
        if len(body) != length:
            return api.error(400, "input", "Request body is incomplete")
        return body

    def _check_host(self) -> api.Response | None:
        if self.headers.get_all("Host", []) != [f"{HOST}:{self.journal.server_port}"]:
            return api.error(403, "forbidden", "Unexpected Host header")
        return None

    def _check_token(self) -> api.Response | None:
        expected = f"Bearer {self.journal.token}".encode()
        given = self.headers.get("Authorization", "").encode("utf-8", "replace")
        if not hmac.compare_digest(given, expected):
            return api.error(401, "unauthorized", "Missing or wrong token")
        return None

    def _check_write(self, body: bytes) -> api.Response | None:
        if self.command == "GET":
            return None
        own = f"http://{HOST}:{self.journal.server_port}"
        if any(origin != own for origin in self.headers.get_all("Origin", [])):
            return api.error(403, "forbidden", "Unexpected Origin header")
        if body and self.headers.get_content_type() != "application/json":
            return api.error(415, "unsupported_media_type", "Body must be application/json")
        return None

    def _static(self, path: str) -> api.Response:
        found = self.journal.static.get(path)
        if found is None:
            return api.error(404, "not_found", "No such page")
        # _send leaves the body out of a HEAD answer.
        if self.command not in {"GET", "HEAD"}:
            allow = (("Allow", "GET, HEAD"),)
            return api.error(405, "method_not_allowed", "Use GET or HEAD", allow)
        return found

    def _respond(self) -> api.Response:
        body = self._read_body()
        if isinstance(body, api.Response):
            return body
        if rejected := self._check_host():
            return rejected
        path, _, query = self.path.partition("?")
        if not path.startswith("/api/"):
            return self._static(path)
        if rejected := self._check_token() or self._check_write(body):
            return rejected
        if path == CHANGES_PATH:
            return self._changes(query)
        return self.journal.api_response(self.command, path, query, body)

    def _changes(self, query: str) -> api.Response:
        """Held open until something changes; reads nothing from the request's thread."""
        if self.command != "GET":
            allow = (("Allow", "GET"),)
            return api.error(405, "method_not_allowed", "Use GET", allow)
        try:
            since = api.parse_query(query, frozenset({"since"})).get("since", "")
        except InputError as exc:
            return api.error_response(exc)
        latest = self.journal.hub.wait(since, self.journal.poll_wait)
        body = json.dumps({"stamp": latest}).encode()
        return api.Response(200, body, "application/json; charset=utf-8")

    def _handle(self) -> None:
        self._send(self._respond())

    do_GET = do_HEAD = do_POST = do_PUT = do_PATCH = do_DELETE = do_OPTIONS = _handle


def serve(cfg: Config, db_path: Path, port: int, announce: Callable[[str], None]) -> None:
    """Serve until interrupted; announce receives the URL to open."""
    if not 0 <= port <= 65535:
        raise InputError("--port must be between 0 and 65535")
    try:
        server = JournalServer(cfg, db_path, port)
    except OSError as exc:
        raise InputError(f"Cannot listen on {HOST}:{port}: {exc.strerror or exc}") from exc
    with server:
        try:
            announce(f"http://{HOST}:{server.server_port}/#token={server.token}")
            server.serve_forever()
        except KeyboardInterrupt:
            pass
