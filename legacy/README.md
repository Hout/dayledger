# dayledger (legacy Python version)

The Python version that the Go program in the repository root replaced. It stays for one release, mainly because `serve` (web page and JSON API) and `demo` were not ported. Fixes only; no new features. The database schema stays at version 5, so both versions can use the same journal.

Run it from your journal folder, so that it finds `data/`:

```sh
uv run --project ~/path/to/dayledger/legacy dayledger serve
uv run --project ~/path/to/dayledger/legacy dayledger demo
```

Usage is described in the [main README](../README.md).
