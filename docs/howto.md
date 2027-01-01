# How to: CLI, live session and web API

The same everyday actions in all three. Rules and edge cases are in the [README](../README.md#manual), [day-workflow.md](day-workflow.md), [day-live.md](day-live.md) and [api.md](api.md).

The IDs below (`#1`, `261230-1`) are examples; use your own. Dates assume that today is Wednesday 2026-12-30 and the default config.

- [Setup](#setup)
- [At a glance](#at-a-glance)
- [Entries](#entries): [add](#add-an-entry), [backdate](#backdate-an-entry), [read and search](#read-and-search), [edit](#edit-an-entry), [delete and restore](#delete-and-restore-an-entry)
- [Todos](#todos): [create](#create-a-todo), [list](#list-todos), [change](#change-a-todo), [close and reopen](#finish-cancel-and-reopen), [history](#todo-history)
- [Blockers](#blockers)
- [Planning](#planning): [postpone and shift](#postpone-and-shift), [reschedule](#reschedule-several-todos)
- [Maintenance](#maintenance): [tags](#rename-or-merge-a-tag), [export](#export), [backup](#backup)

## Setup

**CLI.** Put `dayledger` on your `PATH` ([README](../README.md#quick-start)) and run it from the same folder each time.

**Live.** One editor tab for today, saved to the journal on every save:

```sh
export DAYLEDGER_EDITOR="codium --wait"
alias jd='dayledger day --live'
jd
```

Type, save, wait for the IDs, type on. Messages and questions appear in the terminal. Close the tab to end. Keep Auto Save off ([day-live.md](day-live.md#before-the-first-session)).

**API.** The API examples are for a Unix-like shell. The server is part of the [legacy Python version](../README.md#web-page-and-demo-legacy). Start it from your journal folder, then set a helper in a second zsh terminal (needs `curl`, and `jq` for the edits):

```sh
uv run --project ~/path/to/dayledger/legacy dayledger serve   # prints http://127.0.0.1:8765/#token=...
```

```sh
API=http://127.0.0.1:8765/api/v1
TOKEN='paste-the-part-after-#token='   # new on every run
api() { curl -sS -H "Authorization: Bearer $TOKEN" "$API$1" "${@:2}"; }
```

`--json` makes `curl` send a `POST` with a JSON body; add `-X PATCH` to change something. A `POST` without fields still needs `--json '{}'`.

## At a glance

"CLI" in the Live column means the live session cannot do it.

| Action              | CLI                             | Live                        | API                          |
| ------------------- | ------------------------------- | --------------------------- | ---------------------------- |
| Add entry           | `add "..."`                     | `## HH:MM` header, text     | `POST /entries`              |
| Backdate entry      | `add --at`                      | header; `day <date>`        | `POST /entries` with `at`    |
| Read and search     | `list`, `search`                | CLI                         | `GET /entries`               |
| Edit entry          | `entry edit`                    | edit the section            | `PATCH /entries/<id>`        |
| Delete entry        | `entry delete`                  | remove the section          | `DELETE /entries/<id>`       |
| Restore entry       | `entry restore`                 | CLI                         | `POST /entries/<id>/restore` |
| Create todo         | `add "TODO: ..."`               | `TODO: ...` line            | `POST /entries`              |
| List todos          | `todos`                         | CLI                         | `GET /todos`                 |
| Change todo         | `todo edit`                     | edit the `TODO[id]:` line   | `PATCH /todos/<id>`          |
| Finish or cancel    | `todo edit --status`            | `DONE[id]`, `CANCELLED[id]` | `PATCH /todos/<id>`          |
| Reopen              | `todo edit --status open`       | CLI                         | `PATCH /todos/<id>`          |
| Todo history        | `todo history`                  | CLI                         | `GET /todos/<id>/history`    |
| Block, unblock      | `todo edit --blocked/--unblock` | `BLOCKED[id]: reason`       | `PATCH /todos/<id>`          |
| Postpone            | `todo postpone`                 | edit `plan:`                | `POST /todos/<id>/postpone`  |
| Reschedule many     | `plan`                          | CLI                         | `GET`, `POST /plan`          |
| Rename or merge tag | `tag rename`                    | CLI                         | `POST /tags/rename`          |
| Export              | `export`                        | CLI                         | `GET /export`                |
| Backup              | `backup`                        | CLI                         | `POST /backup`               |

CLI commands start with `dayledger`.

## Entries

### Add an entry

**CLI**

```sh
dayledger add "Took the #bus to work."
printf 'Line one\nLine two\n' | dayledger add
dayledger add --editor
```

**Live**

```
## 09:15
Took the #bus to work.
```

Text above the first header is stamped with the current time.

**API**

```sh
api /entries --json '{"text": "Took the #bus to work."}'
```

### Backdate an entry

**CLI**

```sh
dayledger add --at "2026-12-28 09:15" "Forgot to write this down."
```

**Live.** For earlier today, type the earlier time in the header. For another day, open that day; every new entry there needs a header:

```sh
jd 2026-12-28
```

**API**

```sh
api /entries --json '{"text": "Forgot to write this down.", "at": "2026-12-28 09:15"}'
```

### Read and search

**CLI**

```sh
dayledger list
dayledger list --date 2026-12-28
dayledger search garage --tag car
dayledger entry show 1
```

**Live.** The session shows one day. Use the CLI in another terminal; the session can stay open.

**API**

```sh
api '/entries?limit=5'
api '/entries?date=2026-12-28'
api '/entries?q=garage&tag=car'
api /entries/1
```

### Edit an entry

**CLI**

```sh
dayledger entry edit 1 --text "Took the #train to work."   # TODO lines are kept
dayledger entry edit 1 --editor                            # text and TODO lines
dayledger entry edit 1 --at "2026-12-28 10:30"             # only without todos, or same day
```

**Live.** Change the text in its section, or the time in its header, and save. An entry cannot move to another day.

**API.** Send the text you started from as `base_body`. Keep the `TODO[id]:` lines in `text`; a removed line is rejected.

```sh
api /entries/1 |
  jq '{base_body: .editable_body, text: (.editable_body + "\nArrived late.")}' |
  api /entries/1 -X PATCH --json @-
```

A `409` means the entry changed meanwhile: run the command again.

### Delete and restore an entry

Deleting is soft: the entry and its todos are hidden until restored.

**CLI**

```sh
dayledger entry delete 1
dayledger entry deleted
dayledger entry restore 1
```

**Live.** Remove the whole section, save, answer `y` in the terminal. Restore with the CLI.

**API**

```sh
api /entries/1 -X DELETE
api /entries/deleted
api /entries/1/restore --json '{}'
```

## Todos

### Create a todo

A todo is a `TODO:` line in an entry. It may end in `due:` (deadline), `plan:` (day you intend to do it) and `prio:`.

**CLI**

```sh
dayledger add "TODO: Book MOT #car due:fri prio:high"
dayledger add "TODO: Call the dentist plan:tomorrow"
```

**Live**

```
## 11:00
TODO: Book MOT #car due:fri prio:high
```

**API**

```sh
api /entries --json '{"text": "TODO: Book MOT #car due:fri prio:high"}'
```

### List todos

**CLI**

```sh
dayledger todos --status open
dayledger todos --overdue
dayledger todos --tag car
dayledger todo find MOT
dayledger todo show 261230-1
```

**Live.** A session for today prints overdue, blocked, due and planned todos in the terminal when it starts. For anything else, use the CLI.

**Watch.** `dayledger todos --watch` in a second terminal pane shows open todos as overdue, blocked, today and later, and redraws within about a second of any change, from the live session, CLI or web page. The header names the journal folder, so check it matches your session. Filters such as `--tag` and `--search` work; Ctrl-C ends it. It is view-only and clips to the pane (`… N more`); long todos are cut at the pane edge unless you add `--wrap`, which wraps them and indents continuation lines to the text after the ID; restart it after editing `config.toml`.

**API**

```sh
api '/todos?status=open'
api '/todos?overdue=true'
api '/todos?tag=car&q=MOT'
api /todos/261230-1
```

### Change a todo

**CLI**

```sh
dayledger todo edit 261230-1 --text "Book MOT at the garage #car"
dayledger todo edit 261230-1 --priority low --note "Not urgent after all"
dayledger todo edit 261230-1 --due 2027-01-08 --plan 2027-01-06
dayledger todo edit 261230-1 --due none
```

**Live.** Edit the text or the tokens on its `TODO[id]:` line. Deleting a token clears the field.

```
TODO[261230-1]: Book MOT at the garage #car due:2027-01-08 plan:2027-01-06
```

The line is in the day the todo was created. For an older todo, open that day (`dayledger day 2026-12-28`) or use the CLI.

**API.** Text needs `base_text`. Dates are `YYYY-MM-DD`; `null` clears, `"auto"` recomputes. The planned day is `scheduled`.

```sh
api /todos/261230-1 |
  jq '{base_text: .text, text: "Book MOT at the garage #car"}' |
  api /todos/261230-1 -X PATCH --json @-

api /todos/261230-1 -X PATCH --json '{"priority": "low", "note": "Not urgent after all"}'
api /todos/261230-1 -X PATCH --json '{"due": "2027-01-08", "scheduled": "2027-01-06"}'
api /todos/261230-1 -X PATCH --json '{"due": null}'
```

### Finish, cancel and reopen

**CLI**

```sh
dayledger todo edit 261230-1 --status done --note "Booked Friday"
dayledger todo edit 261230-1 --status open
dayledger todo edit 261230-1 --status cancelled
dayledger add "DONE[261230-2]: called them"     # close from text
```

Marking a todo done this way, or on the web page, also writes a `DONE[id]` entry (`done_entry` in config).

**Live.** Add a line to any entry, also for todos from earlier days, and keep the `TODO` line:

```
DONE[261230-1]: booked Friday
CANCELLED[261230-2]: no longer needed
```

Removing the line does not reopen the todo; use the CLI.

**API**

```sh
api /todos/261230-1 -X PATCH --json '{"status": "done", "note": "Booked Friday"}'
api /todos/261230-1 -X PATCH --json '{"status": "open"}'
api /todos/261230-1 -X PATCH --json '{"status": "cancelled"}'
```

### Todo history

**CLI**

```sh
dayledger todo history 261230-1
dayledger todos --completed --from 2026-12-28
```

**Live.** Use the CLI.

**API**

```sh
api /todos/261230-1/history
api /todos/261230-1/mentions
api '/todos?completed=true&from=2026-12-28'
```

## Blockers

Only open todos can be blocked.

**CLI**

```sh
dayledger todo edit 261230-1 --blocked "waiting for parts"
dayledger todos --blocked
dayledger todo edit 261230-1 --unblock
```

**Live**

```
BLOCKED[261230-1]: waiting for parts
```

and later:

```
UNBLOCKED[261230-1]: they arrived
```

**API**

```sh
api /todos/261230-1 -X PATCH --json '{"blocked": "waiting for parts"}'
api '/todos?blocked=true'
api /todos/261230-1 -X PATCH --json '{"blocked": null}'
```

## Planning

### Postpone and shift

These move the planned day only, never the due date, and not past it.

**CLI**

```sh
dayledger todo postpone 261230-1                   # next workday with room
dayledger todo postpone 261230-1 --to 2027-01-04
dayledger todo postpone 261230-1 --by 1w           # from its planned day
dayledger todo advance 261230-1 --by 3d
dayledger todo edit 261230-1 --plan +1w --due +1w  # both; needs a due date
```

**Live.** Change the `plan:` token to a date or a word such as `tomorrow` or `2w`, counted from today. There is no shift from the current date.

```
TODO[261230-1]: Book MOT #car plan:2027-01-04
```

**API.** `to` is `YYYY-MM-DD`. There is no shift: read the date, then send the new one.

```sh
api /todos/261230-1/postpone --json '{}'
api /todos/261230-1/postpone --json '{"to": "2027-01-04"}'
```

### Reschedule several todos

`plan` spreads todos from full days over workdays with room. Preview first.

**CLI**

```sh
dayledger plan                        # preview
dayledger plan --keep 261230-1 --apply
dayledger plan --unfinished --apply   # end of day: move what is left
```

**Live.** Use the CLI; the file updates by itself.

**API.** `POST` needs the `version` from the preview, with the same `unfinished` and `keep`. `409` means the plan changed: preview again.

```sh
api '/plan?unfinished=true' |
  jq '{version, unfinished: "true"}' |
  api /plan --json @-
```

## Maintenance

### Rename or merge a tag

A backup is made first.

**CLI**

```sh
dayledger tags
dayledger tag rename bus tram --dry-run
dayledger tag rename bus tram
dayledger tag rename auto car --merge
```

**Live.** Use the CLI. Editing `#tags` in a section changes only that entry.

**API**

```sh
api /tags
api /tags/rename --json '{"old": "bus", "new": "tram", "dry_run": "true"}'
api /tags/rename --json '{"old": "bus", "new": "tram"}'
api /tags/rename --json '{"old": "auto", "new": "car", "merge": "true"}'
```

### Export

**CLI**

```sh
dayledger export --out journal.md
```

**Live.** Use the CLI.

**API**

```sh
api /export -o journal.md
```

### Backup

**CLI**

```sh
dayledger backup                   # data/backups/
dayledger backup ~/journal-backup.db   # PowerShell: $HOME\journal-backup.db
```

**Live.** Use the CLI.

**API.** Writes to the default path only.

```sh
api /backup --json '{}'
```

Restoring is manual: see [Export and backup](../README.md#export-and-backup).
