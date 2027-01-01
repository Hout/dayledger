# Working with `dayledger day`

One text per day, edited in your editor and saved back to entries and todos. SQLite is the only lasting copy; the text is a temporary view of it.

Command reference: [README](../README.md#edit-a-day-as-one-text). The open editor session, its messages and its pitfalls: [day-live.md](day-live.md). The same actions on the CLI and web API: [howto.md](howto.md).

## Setup (once)

```sh
# zsh config
export DAYLEDGER_EDITOR="codium --wait"
alias jd='dayledger day --live'
```

Build `dayledger` and put it on your `PATH` ([README](../README.md#quick-start)).

Windows PowerShell (untested):

```powershell
# $PROFILE
$env:DAYLEDGER_EDITOR = "codium.cmd --wait"
function jd { dayledger day --live @args }
```

In VSCodium, keep **Auto Save** off (the default). Any auto save mode turns half-typed lines into entries and todos.

Which journal is used depends on the folder you start from (`data/` in it; parent folders are not searched). For one daily journal, always start from the same folder, or add `--dir PATH` to the alias. `--dir` skips the trust check.

## A day

### Morning: open

```sh
dayledger todos --status open    # earlier todos are not in today's text
jd
```

Keep the terminal visible: results, errors and questions appear there, not in the editor.

### During the day: write and save

Start every new thought with a header, then save:

```
## 09:15
Standup. Release moved to next week. #work
TODO: Update the release notes #work

## 11:00
Called the garage. #car
TODO: Book MOT #car due:fri prio:high
```

After the save the file is rewritten with IDs:

```
## 09:15 #1
Standup. Release moved to next week. #work
TODO[261229-1]: Update the release notes #work plan:2026-12-31

## 11:00 #2
Called the garage. #car
TODO[261229-2]: Book MOT #car due:2027-01-01 plan:2026-12-31 prio:high
```

Wait for the IDs to appear before typing on. The tokens at the end of a `TODO` line are the todo's stored fields, with relative days turned into dates. The dates depend on your config.

| Want                           | Do                                                                                                                                                           |
| ------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| New entry                      | Add a `## HH:MM` header and text below it                                                                                                                    |
| New entry stamped now          | Type above the first header (after midnight it goes to the new day)                                                                                          |
| Add to an entry                | Type inside its section. Text at the bottom of the file belongs to the **last** entry                                                                        |
| New todo                       | `TODO: text`, optionally ending in `due:`, `plan:`, `prio:`                                                                                                  |
| Change a todo                  | Edit the text after `TODO[id]:`                                                                                                                              |
| Change a date or priority      | Edit its `due:`, `plan:` or `prio:` token; delete the token to clear the field. A `plan:` date later than the `due:` date is rejected, so move both together |
| Finish a todo                  | Add `DONE[id]: note` in any section; keep the `TODO` line                                                                                                    |
| Drop a todo                    | Add `CANCELLED[id]: reason`                                                                                                                                  |
| Record a blocker               | Add `BLOCKED[id]: reason`; `UNBLOCKED[id]` when it clears                                                                                                    |
| Reopen a todo                  | `dayledger todo edit <id> --status open` (removing the `DONE` line does nothing)                                                                             |
| Change an entry's time         | Edit the header time                                                                                                                                         |
| Delete an entry                | Remove its whole section, save, answer `y` in the terminal                                                                                                   |
| A line like `## 10:00` as text | Write `\## 10:00`                                                                                                                                            |

`DONE` and `CANCELLED` also work for todos from earlier days, using their ID.

### End of day: close

1. Save, and check the terminal shows no `not saved:` line.
2. Close the tab. The command ends and the day file is removed.
3. Optional:

```sh
dayledger plan --unfinished          # preview moving what is left
dayledger plan --unfinished --apply
dayledger backup
```

### Looking back or fixing an earlier day

```sh
dayledger day 2026-12-28             # edit, then close to apply
```

Without `--live` changes are applied once, when the editor closes. Any editor works, `vi` included; if it exits with an error (such as `:cq`), the text is discarded. Every new entry on a past day needs a `## HH:MM` header. For what happens at midnight, see [day-live.md](day-live.md#past-midnight).

## Points of attention

For saving, reloading, closing and leftover files, see [day-live.md](day-live.md).

**A new section can take over an entry added in the same session.** If that entry's `## … #N` section is gone and a section without `#N` has the same time, or starts with the same text, it is treated as that entry (a save from before the reload looks like this): updated, with no delete confirmation, and the old text is not kept. To replace such an entry, delete it in one save and add the new one in the next. Older entries always ask before deleting.

**A rejected save applies nothing**, including the correct parts.

**A half-typed todo is permanent.** Saving `TODO: Bo` creates todo "Bo". Fix the text on the `TODO[id]:` line, or cancel it. Todos are never deleted.

**A `TODO[id]:` line cannot just be removed.** Replace it with `CANCELLED[id]`, or keep it and add `DONE[id]`.

**Sections reorder by time** after a save, and blank lines at the start and end of a section are trimmed.

**Todos added to old entries** get default due and planned dates counted from today. Relative tokens such as `plan:tomorrow` or `due:two-weeks` also count from today.

**Entries cannot move to another day** from the text; only the time changes. Use `dayledger entry edit <id> --at` (not possible for entries with todos).

## Recovery

| Situation                      | Action                                                                                   |
| ------------------------------ | ---------------------------------------------------------------------------------------- |
| Deleted an entry by mistake    | `dayledger entry deleted`, then `dayledger entry restore <id>`                           |
| Closed a todo by mistake       | `dayledger todo edit <id> --status open`                                                 |
| Todo text or field was changed | `dayledger todo history <id>` shows old values                                           |
| Entry text was overwritten     | No history. Copy it back from a backup or `dayledger export` output                      |
| Save rejected without `--live` | Text is in the temp file whose path was printed. Temp files can be cleaned by the system |
| Leftover day file              | [day-live.md](day-live.md#leftover-file)                                                 |

Entry text has no version history, so run `dayledger backup` regularly.
