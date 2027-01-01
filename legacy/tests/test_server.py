"""HTTP server: security checks, headers, static files and the serve command."""

from __future__ import annotations

import json
import socket
import threading
from collections.abc import Generator
from http.client import HTTPConnection, HTTPResponse
from pathlib import Path

import pytest

from dayledger.config import load_config
from dayledger.server import HOST, STATIC_FILES, JournalServer
from tests.conftest import invoke

API = "/api/v1/tags"
MIB = 1024 * 1024


@pytest.fixture
def server(journal: Path) -> Generator[JournalServer]:
    assert invoke("add", "--at", "2026-12-28T09:15:00+01:00", "Hi #bus", journal=journal)[0] == 0
    instance = JournalServer(load_config(journal), journal / "dayledger.db", 0)
    thread = threading.Thread(target=instance.serve_forever, kwargs={"poll_interval": 0.01})
    thread.start()
    yield instance
    instance.shutdown()
    instance.server_close()
    thread.join()


def request(
    server: JournalServer,
    method: str = "GET",
    path: str = API,
    *,
    headers: dict[str, str] | None = None,
    body: bytes | None = None,
    token: str | None = None,
    host: str | None = None,
) -> tuple[HTTPResponse, bytes]:
    """Send exactly the given headers; Content-Length follows body unless overridden."""
    client = HTTPConnection(HOST, server.server_port, timeout=5)
    sent = {
        "Host": host or f"{HOST}:{server.server_port}",
        "Authorization": f"Bearer {server.token if token is None else token}",
    }
    if body is not None:
        sent["Content-Length"] = str(len(body))
    sent.update(headers or {})
    try:
        client.putrequest(method, path, skip_host=True, skip_accept_encoding=True)
        for name, value in sent.items():
            client.putheader(name, value)
        client.endheaders(body)
        response = client.getresponse()
        return response, response.read()
    finally:
        client.close()


def code_of(data: bytes) -> str:
    return json.loads(data)["error"]["code"]


def test_authorized_get(server: JournalServer) -> None:
    response, data = request(server)
    assert response.status == 200
    assert json.loads(data)["items"] == [{"tag": "bus", "count": 1}]
    assert response.headers["Content-Type"] == "application/json; charset=utf-8"


@pytest.mark.parametrize("token", ["", "wrong", "é"])
def test_bad_token(server: JournalServer, token: str) -> None:
    response, data = request(server, token=token)
    assert (response.status, code_of(data)) == (401, "unauthorized")


def test_missing_token_hides_routes(server: JournalServer) -> None:
    response, _ = request(server, path="/api/v1/nope", headers={"Authorization": ""})
    assert response.status == 401


@pytest.mark.parametrize("host", ["localhost:{port}", "evil.example", "127.0.0.1"])
@pytest.mark.parametrize("path", [API, "/"])
def test_wrong_host(server: JournalServer, host: str, path: str) -> None:
    response, data = request(server, path=path, host=host.format(port=server.server_port))
    assert (response.status, code_of(data)) == (403, "forbidden")


@pytest.mark.parametrize("origin", ["http://evil.example", "null"])
def test_foreign_origin_on_write(server: JournalServer, origin: str) -> None:
    response, data = request(server, "POST", headers={"Origin": origin}, body=b"")
    assert (response.status, code_of(data)) == (403, "forbidden")


def test_own_origin_reaches_routing(server: JournalServer) -> None:
    origin = f"http://{HOST}:{server.server_port}"
    response, _ = request(
        server,
        "POST",
        headers={"Origin": origin, "Content-Type": "application/json; charset=utf-8"},
        body=b"{}",
    )
    assert response.status == 405
    assert response.headers["Allow"] == "GET"


@pytest.mark.parametrize("content_type", [None, "text/plain", "application/jsonp"])
def test_body_must_be_json(server: JournalServer, content_type: str | None) -> None:
    headers = {"Content-Type": content_type} if content_type else {}
    response, data = request(server, "POST", headers=headers, body=b"{}")
    assert (response.status, code_of(data)) == (415, "unsupported_media_type")


def test_oversized_body(server: JournalServer) -> None:
    response, data = request(server, "POST", headers={"Content-Length": str(MIB + 1)})
    assert (response.status, code_of(data)) == (413, "too_large")


@pytest.mark.parametrize(
    "headers",
    [
        {},
        {"Content-Length": "-1"},
        {"Content-Length": "ten"},
        {"Content-Length": "+2"},
        {"Transfer-Encoding": "chunked"},
    ],
)
def test_bad_body_framing(server: JournalServer, headers: dict[str, str]) -> None:
    response, data = request(server, "POST", headers=headers)
    assert (response.status, code_of(data)) == (400, "input")


def test_transfer_encoding_on_get(server: JournalServer) -> None:
    assert request(server, headers={"Transfer-Encoding": "chunked"})[0].status == 400


def test_delete_without_body_reaches_routing(server: JournalServer) -> None:
    assert request(server, "DELETE")[0].status == 405


@pytest.mark.parametrize("path", [API, "/", "/nope"])
def test_security_headers(server: JournalServer, path: str) -> None:
    headers = request(server, path=path)[0].headers
    assert headers["Content-Security-Policy"] == (
        "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; "
        "form-action 'none'; object-src 'none'"
    )
    assert headers["X-Content-Type-Options"] == "nosniff"
    assert headers["Referrer-Policy"] == "no-referrer"
    assert headers["Cache-Control"] == "no-store"
    assert headers["Server"] == "dayledger"
    assert "Access-Control-Allow-Origin" not in headers


def test_unknown_method(server: JournalServer) -> None:
    response, _ = request(server, "BREW")
    assert response.status == 501
    assert response.headers["X-Content-Type-Options"] == "nosniff"


def test_index_needs_no_token(server: JournalServer) -> None:
    response, data = request(server, path="/", headers={"Authorization": ""})
    assert response.status == 200
    assert response.headers["Content-Type"] == "text/html; charset=utf-8"
    assert b"dayledger" in data


@pytest.mark.parametrize(
    "path",
    ["/../server.py", "/%2e%2e/server.py", "/static/index.html", "/index.html/..", "//etc/passwd"],
)
def test_no_path_traversal(server: JournalServer, path: str) -> None:
    assert request(server, path=path)[0].status == 404


def test_nothing_is_logged(server: JournalServer, capfd: pytest.CaptureFixture[str]) -> None:
    request(server, path="/api/v1/entries?q=secret")
    request(server, "BREW")
    captured = capfd.readouterr()
    assert captured.out + captured.err == ""


def test_write_over_http(server: JournalServer) -> None:
    response, data = request(
        server,
        "POST",
        "/api/v1/entries",
        headers={"Content-Type": "application/json"},
        body=json.dumps({"text": "From the web"}).encode(),
    )
    assert response.status == 201
    assert json.loads(data)["body"] == "From the web"


def test_missing_database_is_503_and_not_recreated(server: JournalServer) -> None:
    server.db_path.unlink()
    response, data = request(server)
    assert (response.status, code_of(data)) == (503, "database")
    assert not server.db_path.exists()


def test_corrupt_database_is_503(server: JournalServer) -> None:
    for suffix in ("-wal", "-shm"):
        server.db_path.with_name(server.db_path.name + suffix).unlink(missing_ok=True)
    server.db_path.write_bytes(b"not a database" * 100)
    response, data = request(server)
    assert (response.status, code_of(data)) == (503, "database")


def test_serve_prints_url_and_stops_on_ctrl_c(
    journal: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    def interrupt(self: JournalServer, poll_interval: float = 0.5) -> None:
        raise KeyboardInterrupt

    monkeypatch.setattr(JournalServer, "serve_forever", interrupt)
    code, out, _ = invoke("serve", "--port", "0", journal=journal)
    assert code == 0
    assert out.startswith(f"http://{HOST}:")
    assert "/#token=" in out


def test_serve_port_in_use(journal: Path) -> None:
    with socket.socket() as taken:
        taken.bind((HOST, 0))
        taken.listen()
        port = taken.getsockname()[1]
        code, out, err = invoke("serve", "--port", str(port), journal=journal)
    assert (code, out) == (1, "")
    assert f"Cannot listen on {HOST}:{port}" in err


@pytest.mark.parametrize("port", ["-1", "65536"])
def test_serve_bad_port(journal: Path, port: str) -> None:
    code, _, err = invoke("serve", "--port", port, journal=journal)
    assert code == 1
    assert "--port" in err


@pytest.mark.parametrize("path", list(STATIC_FILES))
def test_head_matches_get_without_a_body(server: JournalServer, path: str) -> None:
    got, content = request(server, path=path)
    head, nothing = request(server, "HEAD", path)
    assert (head.status, nothing) == (200, b"")
    for name in ("Content-Type", "Content-Length", "Content-Security-Policy"):
        assert head.headers[name] == got.headers[name]
    assert head.headers["Content-Length"] == str(len(content))


def test_static_rejects_writes(server: JournalServer) -> None:
    response, _ = request(server, "POST", "/", body=b"")
    assert (response.status, response.headers["Allow"]) == (405, "GET, HEAD")
