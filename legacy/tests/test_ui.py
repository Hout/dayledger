"""Web page: served files, CSP-friendly markup and packaging."""

from __future__ import annotations

import re
import shutil
import subprocess
import sys
import zipfile
from pathlib import Path

import pytest

from dayledger.server import STATIC_FILES, JournalServer
from tests.test_server import request, server

__all__ = ["server"]

ROOT = Path(__file__).parents[1]
STATIC = ROOT / "src" / "dayledger" / "static"
SCRIPTS = sorted(path.name for path in STATIC.glob("*.js"))


@pytest.mark.parametrize(
    ("path", "content_type"),
    [
        ("/", "text/html; charset=utf-8"),
        ("/app.css", "text/css; charset=utf-8"),
        *((f"/{name}", "text/javascript; charset=utf-8") for name in SCRIPTS),
    ],
)
def test_static_files_are_served(server: JournalServer, path: str, content_type: str) -> None:
    response, data = request(server, path=path, headers={"Authorization": ""})
    assert response.status == 200
    assert response.headers["Content-Type"] == content_type
    assert "default-src 'self'" in response.headers["Content-Security-Policy"]
    assert data == (STATIC / STATIC_FILES[path][0]).read_bytes()


def test_page_has_nothing_the_csp_blocks() -> None:
    html = (STATIC / "index.html").read_text(encoding="utf-8")
    assert re.findall(r"<script\b[^>]*>", html) == ['<script src="/app.js" type="module">']
    assert not re.search(r"<style\b|\sstyle\s*=|\son[a-z]+\s*=", html, re.IGNORECASE)
    for name in ("index.html", "app.css", *SCRIPTS):
        assert not re.search(r"https?://|@import", (STATIC / name).read_text(encoding="utf-8"))


@pytest.mark.parametrize("name", SCRIPTS)
def test_script_never_parses_markup(name: str) -> None:
    script = (STATIC / name).read_text(encoding="utf-8")
    assert not re.search(r"innerHTML|outerHTML|insertAdjacentHTML|document\.write|eval\(", script)


def test_every_imported_module_is_served() -> None:
    """One module that is not served leaves the whole page dead."""
    imported: set[str] = set()
    for name in SCRIPTS:
        script = (STATIC / name).read_text(encoding="utf-8")
        for target in re.findall(r'^import\b[^"]*"([^"]+)";', script, re.MULTILINE):
            assert target.startswith("./"), f"{name} imports {target}"
            imported.add(target[1:])
    assert imported == {f"/{name}" for name in SCRIPTS if name != "app.js"}
    assert imported <= STATIC_FILES.keys()


@pytest.mark.skipif(shutil.which("uv") is None, reason="needs uv")
def test_wheel_contains_static_files(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    # mise keeps its own trust list under XDG_STATE_HOME, which the tests redirect.
    monkeypatch.delenv("XDG_STATE_HOME")
    command = ["uv", "build", "--offline", "--wheel", "--python", sys.executable]
    command += ["--out-dir", str(tmp_path)]
    subprocess.run(command, cwd=ROOT, check=True, capture_output=True, timeout=60)
    (wheel,) = tmp_path.glob("*.whl")
    with zipfile.ZipFile(wheel) as archive:
        names = set(archive.namelist())
    assert {f"dayledger/static/{name}" for name, _ in STATIC_FILES.values()} <= names
