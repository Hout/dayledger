# ADR-025: Edit the day in a browser page served on this machine

## Status

Accepted. Supersedes [ADR-014](014-live-day-file.md); `day --live` is removed.

## Date

2027-01-01

## Context

`day --live` depends on an external editor's reload behaviour, and it reports messages and questions in a terminal the user is not looking at. A browser page can show both next to the text, show the open todos beside it, and merge outside changes into unsaved text.

## Decision

- `dayledger serve` listens on `127.0.0.1` only (default port 8765, `--port 0` picks a free one). The page is the same day text as `day`, in CodeMirror 6, with an explicit save (⌘S).
- **Access**: a random bearer token per run, in the URL fragment (the page keeps it in `sessionStorage` and strips it); an exact `Host` check; Go's cross-origin protection; a strict CSP. `--open` writes a redirect file in a private temp directory (`0600`) and opens that, so the token is never in a process's arguments.
- **Protocol**: the client keeps `base`, the last stored text. The server merges with `day.Merge`. A question (`confirm_delete`, `conflict`) is answered with 409 and details, and nothing is stored. `Idempotency-Key` makes a resent save harmless. Stored sections that a stale `base` could not know are named in the answer (`Editor.Noted`).
- **Changes**: `GET /api/v1/changes?since=` is a long poll on the change log ([ADR-017](017-trigger-fed-change-log.md)). The page merges an outside change into unsaved text as a text diff mapped through the typing since the request, so typing is never lost. When the user typed during a request, the answer is put in the typed order and the server's order returns at the next save.
- **Drafts**: unsaved text is kept in `days/.YYYY-MM-DD.web` (`0600`, in the `0700` folder), so a closed tab loses nothing.
- **Todos, plan, backup, search**: `GET /board` and `PATCH /todos/{id}` (status or postpone, with the day the page saw as `expected`), `POST /plan`, `POST /backup` (default path only), `GET /entries`, `POST /entries/{id}/restore`. All use the store operations the CLI uses, so every invariant holds.
- **Days**: any day can be opened (`/days/{date}`), each with its own draft; the page follows midnight only while it shows today.
- The only JavaScript dependencies are CodeMirror 6 (state, view, commands, autocomplete for `DONE[` IDs), built with esbuild into a bundle that is committed and embedded. `mise run web:build` rebuilds it; `mise run web:test` tests the text handling.

## Alternatives Considered

### Keep improving `day --live`

- Rejected: the editor decides when to reload, so unsaved text and outside changes stay hard to reconcile.

### A textarea instead of CodeMirror

- Rejected: no mapped changes, no undo that survives a merge.

### Put the token in the query string

- Rejected: it would reach logs, history and the `Referer` header.

## Consequences

- Anything on this machine that can read the terminal output or the redirect file can use the page; the token is per run.
- The page shows one day at a time, chosen with a date field; a draft is kept per day.
- Word dates such as `tomorrow` are not resolved by the postpone button; it takes ISO or the configured format.

## References

Commits `58a19d4` through the search and restore commit on branch `feat/web-day`. Guide: `docs/web.md`.
