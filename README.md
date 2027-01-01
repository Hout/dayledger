# dayledger

A local-first command-line journal in Go. Add timestamped text entries, tag them with `#hashtags`, and capture todo items right inside your writing. Everything lives in one SQLite database in the working folder — no accounts, no hosted service, one self-contained program.

## Features

- **Timestamped entries** with stable numeric IDs and the location timezone identifier shown next to the time.
- **Entry updates and deletion** (soft delete hides the entry and its todos while preserving todo history).
- **Hashtags** (`#bus`, `#car`) extracted from entries and todos, lowercase-normalized for filtering.
- **Todos from text**: write `TODO: Call the garage #car` on a line; `dayledger add` assigns an immutable `YYMMDD-N` ID and embeds it as `TODO[261228-1]: ...`.
- **Blocked todos**: `BLOCKED[261228-1]: waiting for ops` in today's text marks an older todo blocked; `dayledger todos --blocked` lists them.
- **Close from text**: a `DONE[261228-1]: note` or `CANCELLED[261228-1]: reason` line (or `CLOSE` / `CANCEL`) in a new or edited entry closes that todo.
- **Todo management**: status (`open`, `done`, `cancelled`), priority (`low`, `normal`, `high`), due date, free-text notes, and a full timestamped change history.
- **Planned day and due date**: new todos are planned 2 working days ahead; a due date is a real deadline you set. A warning tells you when a workday holds more than 5 open todos.
- **Configurable date/time formats and IANA timezone** for all input and output; canonical ISO storage so changing config never breaks existing data.
- **Filtering, search, Markdown export, WAL-safe SQLite backup**.
- **One text per day** in your editor (`dayledger day`), saved back to entries and todos.
- **Web page** on your own machine for entries, todos and deleted entries, for now only in the [legacy Python version](#web-page-and-demo-legacy).

## Quick start

You need [mise](https://mise.jdx.dev/), which installs the pinned Go, or your own Go 1.27.5 or newer.

```sh
git clone https://github.com/Hout/dayledger.git
cd dayledger
mise install
mise run build        # writes bin/dayledger; without mise: go build -o bin/dayledger ./cmd/dayledger
```

Copy or link `bin/dayledger` into a folder on your `PATH`; the rest of this page calls it `dayledger`.

Shell examples are for Unix-like systems (macOS, Linux). Where file or folder commands differ, a Windows PowerShell form follows. Windows is untested. The owner check and the private file permissions described below do not apply on Windows.

```sh
dayledger add "Took the #bus to work.
TODO: Call the garage about the #car"
```

Output of the `add` above:

```
#1 2026-12-28 09:15 Europe/Amsterdam
  [261228-1] Call the garage about the #car  due -  plan 2026-12-30  normal  open  #car
```

## Changes from the Python version

Journals, config and trust list carry over unchanged. These differ:

- `serve` and `demo` are not ported; see [below](#web-page-and-demo-legacy).
- Options must be written in full.
- Dates are accepted only in the documented forms, so not as `20261228` or week dates.
- `format.date` and `format.datetime` reject directives outside the supported set, including `%s`, `%P`, `%^` and `%#`.
- `--json` output is compact, and messages quoted from the system, TOML and SQLite are worded differently.

## Configuration

`dayledger` looks for `data/` in the current directory only; parent folders are not searched. A journal from an earlier version at `.dayledger/` is not used: rename it (`mv .dayledger data`) and run `dayledger trust`. A first run creates `data/` and warns on stderr. Override with `--dir PATH` or `DAYLEDGER_DIR`. PATH is the journal directory itself (the one holding `dayledger.db`), and `--dir` and `--config` go before the command: `dayledger --dir ~/notes/data list` (Windows: `dayledger --dir $HOME\notes\data list`).

A journal found this way is used only if you trust it, so a `data/` shipped inside a cloned repository or archive cannot collect your notes. Journals you create are trusted automatically. For any other, including those made by earlier versions, run `dayledger trust` once from that folder. A found journal must also belong to you; `dayledger trust` refuses one owned by another user. `--dir` and `DAYLEDGER_DIR` skip both checks.

The trust list is `$XDG_STATE_HOME/dayledger/trusted` (default `~/.local/state`; Windows: `%USERPROFILE%\.local\state`). Trust is per path: if you replace a trusted folder with another repository, remove its line.

A new journal directory gets a `.gitignore` so it is not committed by accident. For an existing journal, run `echo '*' > data/.gitignore` (PowerShell: `Set-Content data\.gitignore '*'`).

New journal directories, databases and backups are readable by you only. Journals created by earlier versions keep their old permissions; tighten them with:

```sh
chmod 700 data data/backups
chmod 600 data/dayledger.db* data/backups/*.db
```

Config lives at `data/config.toml` (override `--config PATH`). A missing `config.toml` uses the values below, except that there are no holidays; a `--config` path that does not exist is an error:

```toml
[format]
date = "%Y-%m-%d"              # strftime format for --date, --due, dates in output
datetime = "%Y-%m-%d %H:%M"    # strftime format for entry headings and history
timezone = "local"             # IANA name ("Europe/Amsterdam"), "local", or "UTC"

[todos]
default_priority = "normal"
default_plan_working_days = 2  # 0 disables automatic planned days
default_due_working_days = 0   # 0 disables automatic due dates
max_per_workday = 5            # 0 disables the warning
done_entry = true              # completing a todo writes a DONE[id] entry
working_days = ["mon", "tue", "wed", "thu", "fri"]
holidays = []                  # e.g. ["01-01", "12-25", 2027-03-29]; MM-DD: every year
```

- `local` resolves from `TZ`, then the `/etc/localtime` link, then `/etc/timezone`. A `TZ` that is not an IANA identifier is an error. If none of these gives a zone, set `timezone` in config.
- `format.date` / `format.datetime` must not contain `%Z` or `%z`; the resolved IANA zone identifier is always appended to displayed timestamps.
- A format may leave out the year, e.g. `%d-%m`. A date you type then gets the year that puts it nearest to today, at most half a year (183 days) away; on a tie the later one. On 2026-12-31, `05-01` is 5 January 2027 and `20-12` is 20 December 2026. For anything further away, write `YYYY-MM-DD`, which `--date`, `--from`/`--to`, `--due-before`/`--due-after` and `day` accept beside any configured format; this is also needed for `29-02` when no leap day is that near. Editor text shows dates as `YYYY-MM-DD`, so saving it again never changes the year. Such a format may not use `%j`, `%U`, `%W` or `%V`, which depend on the year.
- `working_days` must be a non-empty list of `mon`..`sun`; other days are non-working.
- `holidays` (default empty) are also non-working. Movable days such as Easter Monday need a full date for each year. Default planned and due dates, `dayledger plan` and the workload limit skip them. Dates you give yourself (`due:`, `plan:`, `tomorrow`, `fri`) are kept, and stored dates do not change when you edit the list.

**Canonical storage vs display**: timestamps are stored as UTC ISO `Z` plus the entry's IANA zone; calendar dates (`local_date`, `due`) are stored as `YYYY-MM-DD`. Dates you type and most output use the configured formats and timezone. These stay ISO: the old and new values in `todo history`, the `# YYYY-MM-DD` headings in day text and Markdown export, and `--json` output. Changing config never requires migrating old entries. Schema version 2 added `entries.deleted_at` for soft deletion, version 3 `todos.scheduled`, version 4 `todos.blocked` and version 5 a log of changes to entries and todos. Older databases migrate automatically, after a backup to `backups/dayledger-pre-v5-*.db` next to the database. Older versions of dayledger cannot open a migrated database.

## Manual

Task by task, for the CLI, `day --live` and the web API: [docs/howto.md](docs/howto.md).

### Add entries

```sh
dayledger add "Took the #bus.
TODO: Call the garage #car"
printf 'Line one\nTODO: Book dentist\n' | dayledger add
dayledger add --at "2026-12-28T09:15:00+01:00" "Backdated entry"
dayledger add --tz Europe/Amsterdam --at "2026-12-28 09:15" "Entry in another zone"
dayledger add "DONE[261228-1]: Booked Friday
CANCEL[261228-2]: no longer needed"
```

- Text goes as a quoted argument, `--text`, `--editor`, or on stdin. Stdin is read only when none of the others is given (or with `--text -`); empty text is rejected.
- `add --editor` composes the entry in an editor: the first of `$DAYLEDGER_EDITOR`, `$VISUAL`, `$EDITOR` and `vi`. If saving fails, your text is kept in a temp file whose path is printed. If the editor itself exits with an error (such as `:cq` in vim), the text is discarded.
- `TODO:` lines (optionally prefixed with `- ` or `* `, case-insensitive) become todos. `TODO[<id>]:` accepts an explicit ID matching the entry date (`YYMMDD-N`), unique across all todos, with `N` at most 999999.
- `DONE[<id>]` (or `CLOSE[<id>]`) and `CANCELLED[<id>]` (or `CANCEL[<id>]`) lines, optionally followed by `: note` (same optional bullet, case-insensitive), in a new entry set that todo's status and add the note to its history. The full ID is required. An unknown or deleted todo, or closing the same ID twice, rejects the whole entry. A todo that already has that status only gets the note.
- An edit that adds one of these lines closes that todo too, under the same rules. A line is new when the entry did not already close that ID with the same status, so rewording its note or keyword (`DONE` to `CLOSE`) does nothing, and removing it does not reopen the todo. Deleting the entry does not reopen it; use `dayledger todo edit <id> --status open`.
- Marking a todo done with `todo edit --status done` or on the web page writes a `DONE[<id>]` entry, with your note if you give one, so the day shows what you finished. It stays when you reopen the todo, and each completion writes its own; delete it like any entry. Cancelling writes none. Set `done_entry = false` under `[todos]` to turn this off.
- A `TODO:` line may end with `due:`, `plan:` and `prio:` (or `priority:`) tokens, in any order and mixed with `#tags`: `TODO: Call the garage #car due:fri prio:high`. They set the todo's fields and are not part of its text. Elsewhere in the line they are plain text.\
  Editors (`day`, `entry edit --editor`, the web page) show a todo's set fields as these tokens after its text (`prio:` only if not `normal`). Change a token to change the field; delete it to clear the field.
- `due:` is the deadline, `plan:` the day you intend to do the todo; a plan date after the due date is rejected.
- `due:` and `plan:` take a date (configured format or `YYYY-MM-DD`), `today`, `none`, or one of the relative values below. Relative days count from the day you save, not the entry date, and ignore working days; only the resulting date is stored. `todo edit --due`/`--plan` and `todo postpone --to` take the same words, and there spaces work too (`--due "two months"`); `--date` and other date options take only a date. `prio:` takes `low`, `normal` or `high`.

  | Value                                              | Meaning                                        |
  | -------------------------------------------------- | ---------------------------------------------- |
  | `tomorrow`, `day-after-tomorrow`                   | 1 or 2 days on                                 |
  | `mon`..`sun`, `monday`..`sunday`                   | the next such day after today                  |
  | `3d`, `2w`, `2m`, `1y`                             | days, weeks, months, years                     |
  | `three-days`, `two-weeks`, `in-one-week`, `a-year` | the same in words (`a`, `an`, `one`..`twelve`) |
  | `3-workdays`                                       | working days, skipping `holidays`              |

  In a `TODO:` line a value is one word: `due:two-months`. `due: two months` stays todo text and gives a warning. A month or year lands on the same day number, or the last day of a shorter month (30 December + 2 months is 28 February). You are warned about that, and when a value counted in days, weeks, months or years lands on a day off; the date is kept.

- A bad or repeated token, or a todo with no other text, rejects the whole entry. To keep such a token as text, set it with `dayledger todo edit <id> --text`.
- `#tags` are lowercased for matching. One todo per line.
- An indented `TODO:` or closing line without a `-` or `*` bullet is plain text; `add`, `day` and `entry edit` warn about new ones.
- Default planned day = the later of today and the entry date, plus `default_plan_working_days` working days (the start day is not counted: Mon → Wed, Fri → Tue), but never after the due date. There is no due date unless you give one or set `default_due_working_days`. Earlier versions set it to 2; existing due dates stay as they are, and `todo edit <id> --due none --plan auto` turns one into a plan.
- A workday's load is the open todos planned on it, or due on it when unplanned; today also carries everything earlier. `add`, `day`, `entry edit`, `todo edit` and `todo postpone` warn when it passes `max_per_workday`. Nothing is moved automatically.

### Edit a day as one text

```sh
dayledger day                 # today: edit, close the file, changes are applied
dayledger day 2026-12-28      # another day
dayledger day --live          # VSCodium or VS Code: every save is applied
```

```
# 2026-12-28

## 09:15 #1
Took the #bus.
TODO[261228-1]: Call the garage #car plan:2026-12-30

## 14:30
TODO: Book MOT #car due:fri
DONE[261228-1]: booked
```

Each `## HH:MM #N` section is an entry, under a `# YYYY-MM-DD` heading for its day. Daily routine: [docs/day-workflow.md](docs/day-workflow.md); the live session: [docs/day-live.md](docs/day-live.md). On save:

- A `## HH:MM` header without `#N` creates an entry at that time on the day above it. Text without a header (above a day's first one) creates an entry stamped now.
- A text opened on today also takes the days that pass while it is open: after midnight, headerless text is saved on the new day under its own `# YYYY-MM-DD` heading, which you can also type yourself. Other dates are refused, text for a past day needs a header, and entries cannot move between dates.
- Changing a section or its time updates that entry. `TODO`, `DONE` and `CANCELLED` lines follow the `entry edit --editor` rules above.
- Removing or emptying a section deletes the entry after you confirm (it can be restored).
- A body line that looks like a header or date heading is written as `\## 10:00` or `\# 2026-12-28`.
- A mistake saves nothing. Without `--live` your text is kept in a temp file whose path is printed.
- Entries changed by another command meanwhile are merged per section. If both sides changed one, you see the difference and are asked whether yours replaces it.

With `--live` every save is applied while the editor stays open, changes made with the CLI or web page show up in the file, and messages and questions appear in the terminal. Leave the file's first line, `<!-- journal rev N ... -->`, as it is. A session opened on today first lists the overdue todos, the blocked ones and those due or planned up to today. Keep Auto Save off, or half-typed todos are created. Saving, reloading, closing and leftover files are described in [docs/day-live.md](docs/day-live.md).

The editor is the first of `--editor-cmd`, `$DAYLEDGER_EDITOR`, `$VISUAL`, `$EDITOR` and `vi`; `--wait` is added for `code` and `codium`. `--live` refuses `vi`, `vim`, `view`, `nvim` and `nano`; other terminal editors are not detected, so do not use them with it. Without `--live`, an editor that exits with an error discards the text.

```sh
export DAYLEDGER_EDITOR="codium --wait"
alias jd='dayledger day --live'
```

### Read and search

```sh
dayledger list
dayledger list --date 2026-12-28 --tag bus --limit 50
dayledger list --from 2026-12-20 --to 2026-12-28
dayledger list --tag car --tag garage --not-tag work
dayledger list --untagged
dayledger search garage
dayledger search invoice --tag car --from 2026-12-01
dayledger tags
```

`list` and `search` take the same filters, and all of them must hold. Repeat `--tag` to require several tags and `--not-tag` to exclude several; `--untagged` cannot be combined with `--tag`. Todos are filtered by the tags on their own line. A leading `#` is optional.

Search ignores case. In `list` and `search` it matches the entry text and its todos; in `todos --search` and `todo find` it matches the todo's text and tags.

`--date` matches the entry's stored local calendar date. `--from` / `--to` are inclusive local calendar dates in the configured timezone. `list` and `search` show the 20 most recent entries by default and say on stderr when there are more; `--limit 0` means no limit. For scripts, `list` and `search` take `--json`, or `--oneline` for one line per entry.

### Rename or merge tags

```sh
dayledger tag rename bus tram --dry-run  # count what would change
dayledger tag rename bus tram
dayledger tag rename auto car --merge    # 'car' already exists
```

Renames `#tag` in entries and todos, including soft-deleted entries, so that `entry restore` does not bring the old tag back. Names are lowercased and the `#` is optional. A backup is written to `data/backups/` first, because a merge cannot be undone by renaming back. Todo history gets a `text` event; earlier history keeps the old tag. The web page does the same: select one tag, then **Rename #tag…**. Every `#old` match is rewritten, also in code snippets and URL fragments. The rename is refused if it would add or remove another tag.

### Update and delete entries

Every entry gets a stable numeric ID (`#1`, `#2`, …), shown by `add`, `list`, `search`, and `export`.

```sh
dayledger entry show 1
dayledger entry edit 1 --text "Took the #train to work."
printf 'Line one\nLine two\n' | dayledger entry edit 1 --text -
dayledger entry edit 1 --at "2026-12-28T10:30:00+01:00"
dayledger entry edit 1 --tz Europe/Amsterdam
dayledger entry delete 1
dayledger entry deleted                  # list soft-deleted entries
dayledger entry restore 1                # bring back the entry and its todos
```

- `entry edit --text` replaces the prose and refreshes `#tags`; existing `TODO[id]:` lines are preserved from canonical todo state and move to the end of the entry (use `dayledger todo edit` to change todo text, or `dayledger add` for new todos). `TODO:` lines in `--text` are rejected; use `--editor`.
- `entry edit --editor` opens the full entry, `TODO[id]:` lines in place with their current text. Saving applies your changes to them:
  - a new `TODO:` line creates a todo, with relative days counted from today, and default dates from the entry date or today, whichever is later;
  - changed text on a `TODO[id]:` line updates that todo, and the `due:`, `plan:` and `prio:` tokens at its end are its fields: a deleted token clears the field;
  - a `TODO[id]:` line may only be removed if a `DONE[id]` or `CANCELLED[id]` line names it. A line that only lost its `[id]` is matched by its exact text.
- A missing, unknown or repeated ID rejects the whole edit, as does saving after the entry changed elsewhere. Your text is then saved to a temp file whose path is printed.
- `--at` is interpreted in the entry's zone (or `--tz` if given). The local date cannot change while the entry has todos, because todo IDs encode that date.
- `entry delete` is a soft delete: the entry and its todos disappear from views, exports, and ID lookups, while SQLite rows and append-only todo history remain intact. IDs are never reused.
- `entry deleted` lists soft-deleted entries, most recently deleted first; it takes `--limit` (default 20, 0 = all), `--json`, and `--oneline`. `entry restore` undoes a delete.

### Todos

```sh
dayledger todos                          # all todos, highest priority first
dayledger todos --status open --overdue
dayledger todos --priority high --no-due
dayledger todos --due-after 2026-12-31
dayledger todos --tag car --due-before 2026-12-31
dayledger todos --search invoice --not-tag work --status open
dayledger todos --untagged
dayledger todos --watch                  # full-screen open todos in a second pane; redraws on change, Ctrl-C ends
dayledger todos --watch --wrap           # same, long todos wrap and indent to the text past the ID
dayledger todos --completed              # what got done, latest first
dayledger todos --completed --from 2026-12-22 --to 2026-12-28 --tag work
dayledger todo find garage               # search todo text/tags -> IDs
dayledger todo show 261228-1
dayledger todo edit 261228-1 --status done --note "Called, booked Friday"
dayledger todo edit 261228-1 --priority high --due 2027-01-02
dayledger todo edit 261228-1 --due auto   # recompute from current config
dayledger todo edit 261228-1 --due none
dayledger todo edit 261228-1 --plan 2026-12-30  # or 'auto' / 'none'
dayledger todo edit 261228-1 --text "Call the garage about the #car"
dayledger todo history 261228-1
```

`todo show` also prints the entry that created the todo, then every later entry line and todo that names its ID, so `TODO: Ask Sam, re 261228-1` shows up there as a follow-up.

`--due-before` and `--due-after` exclude the date you give. `todos --json` and `todo show --json` give JSON.

`--completed` lists todos that are still done, dated by their last completion; a reopened todo drops out. `--from` / `--to` are inclusive completion days in the configured timezone, not planned or due dates. A `DONE[<id>]` line counts when it is recorded, also in an entry backdated with `add --at`. With `--json`, each todo has `completed_at`.

IDs have the form `YYMMDD-N`, e.g. `261228-1`: the entry's local date plus a daily ordinal. An exact ID always wins; otherwise a unique prefix resolves (zero matches → "not found", multiple → "ambiguous"). IDs never change. Todo text must be a single line. Status transitions are unrestricted. Every field change appends a timestamped event to the history.

`--due` and `--plan` take a date in the configured format (not ISO if you changed it), any relative value above (counted from today), `+1w` or `-1w` (moves the todo's own date), `auto` or `none`. A plan date may not be after the due date, so setting a due date earlier than the current plan is refused. Move both at once:

```sh
dayledger todo edit 261228-1 --due 2026-12-29 --plan auto
```

In editor text, change or delete the `plan:` token together with `due:`.

### Blocked todos

```sh
dayledger add "BLOCKED[261228-1]: waiting for the certificate from #ops
TODO: Ask Sam about it, re 261228-1"
dayledger todos --blocked                  # longest blocked first, with age and reason
dayledger add "UNBLOCKED[261228-1]: it arrived"
dayledger todo edit 261228-1 --blocked "waiting for parts"   # or --unblock
```

- `BLOCKED[id]: reason` and `UNBLOCKED[id]` (optionally `: note`, same optional bullet, case-insensitive) work like closing lines: they act once, when the entry is added or when an edit adds the line. The full ID and, for `BLOCKED`, a reason are required.
- Only open todos can be blocked. `DONE`, `CANCELLED` and closing in the CLI or web page clear the block, and reopening does not restore it. Removing the line, deleting its entry or finishing a follow-up todo leaves the todo blocked.
- Blocking a blocked todo replaces the reason and keeps the start date. Rewording a `BLOCKED` line updates the reason only while that line's reason is the current one.
- Two status lines for one todo in one entry reject the entry.
- `#tags` in a reason are not todo tags, so `--tag` does not match them; `tag rename` rewrites them.

### Plan and postpone

```sh
dayledger plan                        # load per day and proposed moves; writes nothing
dayledger plan --keep 261228-1        # leave one todo where it is (repeatable)
dayledger plan --apply                # write the moves
dayledger plan --unfinished --apply   # end of day: move everything left
dayledger todo postpone 261228-1      # next workday with room
dayledger todo postpone 261228-1 --to 2027-01-04
dayledger todo postpone 261228-1 --to 1w    # a week from today
dayledger todo postpone 261228-1 --by 1w    # a week after its planned day
dayledger todo advance 261228-1 --by 2d     # two days before its planned day
dayledger todo edit 261228-1 --plan +1w --due +1w
```

`plan` only changes planned days, never due dates, and only moves todos forward into free workdays; it never pushes another todo out. On a full day the todos that stay are those due by then, then high priority, then planned longest ago. Todos with the nearest deadline get the first free slots. One with no free workday up to its due date stays and is listed as a conflict: do it, cancel it or change its due date. `--unfinished` moves everything planned for today or earlier, except what is due today or past due; like a plain `plan`, it also spreads other days that are over the limit. `--apply` computes and writes in one step, so the moves it prints may differ from an earlier preview if todos changed in between.

`--by` (and `+1w`, `-1w`) counts from the todo's own date: the planned day, else the due date; `--due +1w` from the due date. It takes `3d`, `2w`, `1m`, `1y` or `3-workdays`, warns like other relative values, and is refused if the todo has no such date or the result would be in the past. A `TODO:` line cannot shift a date.

`postpone` without `--to` or `--by` skips non-working days, including your configured `holidays`. `postpone --to` accepts any day from today on, and warns if it is a full workday.

### Export and backup

```sh
dayledger export                         # Markdown to stdout
dayledger export --out backup.md         # atomic write
dayledger backup                         # data/backups/journal-YYYYMMDD-HHMMSS.db
dayledger backup ~/journal-backup.db --force   # PowerShell: $HOME\journal-backup.db
```

Export is one-way Markdown of non-deleted entries. To restore from a backup, stop every `dayledger` process (including `serve`, `day --live` and `todos --watch`), move the database and any leftover `-wal` and `-shm` files aside, then copy the backup in:

```sh
mkdir data/old
mv data/dayledger.db* data/old/
cp data/backups/journal-YYYYMMDD-HHMMSS.db data/dayledger.db
```

Windows PowerShell:

```powershell
mkdir data\old
mv data\dayledger.db* data\old\
cp data\backups\journal-YYYYMMDD-HHMMSS.db data\dayledger.db
```

A leftover `-wal` file must not stay next to the restored database. Backup uses SQLite's `.backup()` API so WAL state is consistent; do not copy `dayledger.db` directly while journal is running. There is no command to delete todos.

A backup is always readable by you only. `--force` replaces the target itself (a symlink is not followed) and refuses the live journal, a file that is not a database, or a target with a leftover `-wal` or `-journal` file.

Control characters, bidirectional overrides and zero-width characters in entries, todos and messages are shown as visible escapes such as `\x1b` or `\u202e`, so stored text cannot control or disguise your terminal output. `--json`, `export --out` and piped `export` keep the data unchanged.

### Web page and demo (legacy)

`serve` and `demo` exist only in the Python version under `legacy/`, kept for one release. It needs [uv](https://docs.astral.sh/uv/) and Python 3.15, both installed by `mise install`. It can use the same journal as the Go program, also at the same time. Run it from your journal folder:

```sh
uv run --project ~/path/to/dayledger/legacy dayledger serve               # port 8765
uv run --project ~/path/to/dayledger/legacy dayledger serve --port 9000   # 0 picks a free port
uv run --project ~/path/to/dayledger/legacy dayledger demo                # sample data, removed on exit
```

It prints a URL such as `http://127.0.0.1:8765/#token=...`; open it in a browser. Stop with Ctrl-C. It uses the same journal as the other commands, so both can be used at once, and the page reloads by itself when the CLI or an editor changes something. An open editor keeps your typing.

- The page lists, adds, edits, deletes and restores entries, edits todos and shows their history, searches, filters, renames or merges tags, exports Markdown and makes backups (to the default path only, never overwriting).

#### Editing

- Editing an entry on the page follows the `entry edit --editor` rules for `TODO` lines.
- Click the text of an entry, or of a todo in Todos, to edit it there. Clicking outside an editor closes it, and asks to save if it has changes.
- In the journal, a todo line, or the ID on a closing or blocker line, links to the todo in Todos.
- A todo's form has its blocked reason (empty unblocks) and the entry lines and todos that mention it. In Todos, **Due** › **Blocked** lists blocked todos.
- It cannot set or change an entry's time or zone; use `add --at` or `entry edit --at` / `--tz`.

#### Search and filters

- Search stays within the active filters: the period or dates and tags in the journal, and also status (**Open** by default), priority and due in Todos. **Search everything** drops them and keeps the search text; **Clear filters** drops both.
- The tag list filters the journal and Todos alike. Click tags to require all of them, `−` to exclude one, or **Untagged**. In Todos, only the tags on the todo's own line count.

#### Periods and overview

- **All / Day / Week / Month** filter the journal to a period; `‹` `›` move to the previous or next one and **Today** returns. Weeks start on Monday (ISO numbers). Editing From or To gives a custom range. The search and tag filters combine with a period.
- **Day**, **Week** and **Month** show an overview above the entries: totals and what is planned, or else due, per day (**Week** and **Month** with the entry count). From today on, workdays show their load against `max_per_workday`, ignoring search and tags. The entries below are those written in the period. In a period that includes today, the totals also count all overdue and slipped todos (planned day passed) and link to them in Todos, and **Reschedule…** and **Move unfinished…** preview the moves of `dayledger plan`; tick **Keep** to pin a todo, then **Apply**. A todo's form has **Plan** and **Postpone**. In an overview, click a day or week number to open it. "Completed" counts todos still done whose last completion fell in the period, and links to that list in Todos.
- In Todos, status **Done** groups todos by the day they were completed, latest first, and can be limited with **Completed from / to**.

#### Keys, drafts and restarts

- Keys: `n` new entry, `/` search, `j` / `k` move, `[` / `]` previous / next period, `t` today, `⌘↵` or `Ctrl+↵` save, `Esc` cancel.
- Unsaved text stays in the browser tab, also across reloads and server restarts on the same port. Closing the tab discards it.
- Config is read at start; restart `serve` after changing it. Stop `serve` before restoring a backup.

**Access**: the server listens on `127.0.0.1` only. Every run has a new random token, and requests without it get no journal data. After a restart the page asks for the new URL. The token is in the printed URL, so do not share it. There is no remote or phone access.

The page is built on a JSON API, described in [docs/api.md](docs/api.md).

`demo` serves the page on a temporary journal with sample data and does not touch your own.

### Exit codes

`0` success · `1` input/config error · `2` entry/todo not found, ambiguous todo ID, or invalid command-line usage · `3` database lock/corruption/unsupported schema version.

## Development

```sh
mise install
mise run check        # lint, type check, tests with coverage gates, Go against Python
mise run format       # fix formatting; check only reports it
mise run build
```

The program is in `cmd/` and `internal/`, and has Go's tests. The Python version in `legacy/` provides the reference for `mise run parity` and has its own tests (`mise run py:test`). GitHub Actions runs `mise run check` on Linux, and on macOS too for pushes to `main`. See `AGENTS.md` for implementation conventions.

## License

[MIT](LICENSE)
