# How to: CLI and browser page

The same everyday actions in both. Rules and edge cases are in the [README](../README.md#manual), [day-workflow.md](day-workflow.md), and [web.md](web.md).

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

**Page.** One browser tab, starting on today, saved to the journal with ⌘S:

```sh
alias jd='dayledger serve --open'
jd
```

Type, save, wait for the IDs, type on. Messages and questions appear above the text. Ctrl-C in the terminal ends it ([web.md](web.md)).

## At a glance

"CLI" in the Page column means the page cannot do it.

| Action              | CLI                                  | Page                      |
| ------------------- | ------------------------------------ | ------------------------- |
| Add entry           | `add "..."`                          | `## HH:MM` header, text   |
| Backdate entry      | `add --at`                           | header; `day <date>`      |
| Read and search     | `list`, `search`                     | Search button             |
| Group by subject    | `add --subject`, `list --by-subject` | subject on the header     |
| Edit entry          | `entry edit`                         | edit the section          |
| Delete entry        | `entry delete`                       | remove the section        |
| Undo, redo          | `undo`, `redo`                       | Undo, Redo                |
| Restore entry       | `entry restore`                      | Search, deleted, Restore  |
| Create todo         | `add "TODO: ..."`                    | `TODO: ...` line          |
| List todos          | `todos`                              | CLI                       |
| Change todo         | `todo edit`                          | edit the `TODO[id]:` line |
| Finish or cancel    | `todo edit --status`                 | ✓ ✗ buttons, or lines     |
| Reopen              | `todo edit --status open`            | CLI                       |
| Todo history        | `todo history`                       | CLI                       |
| Block, unblock      | `todo edit --blocked/--unblock`      | `BLOCKED[id]: reason`     |
| Postpone            | `todo postpone`                      | +1d +1w buttons, `plan:`  |
| Reschedule many     | `plan`                               | Plan button               |
| Rename or merge tag | `tag rename`                         | CLI                       |
| Export              | `export`                             | CLI                       |
| Backup              | `backup`                             | Backup button             |

CLI commands start with `dayledger`.

## Entries

### Add an entry

**CLI**

```sh
dayledger add "Took the #bus to work."
printf 'Line one\nLine two\n' | dayledger add
dayledger add --editor
```

**Page**

```
## 09:15
Took the #bus to work.
```

Text above the first header is stamped with the current time.

### Backdate an entry

**CLI**

```sh
dayledger add --at "2026-12-28 09:15" "Forgot to write this down."
```

**Page.** For earlier today, type the earlier time in the header. For another day, pick it in the date field; every new entry there needs a header.

### Read and search

**CLI**

```sh
dayledger list
dayledger list --date 2026-12-28
dayledger search garage --tag car
dayledger entry show 1
```

**Page.** The Search button finds entries by text and tags; other days open from the date field. Use the CLI for the rest.

### Edit an entry

**CLI**

```sh
dayledger entry edit 1 --text "Took the #train to work."   # TODO lines are kept
dayledger entry edit 1 --editor                            # text and TODO lines
dayledger entry edit 1 --at "2026-12-28 10:30"             # only without todos, or same day
```

**Page.** Change the text in its section, or the time in its header, and save. An entry cannot move to another day.

### Delete and restore an entry

Deleting is soft: the entry and its todos are hidden until restored.

**CLI**

```sh
dayledger entry delete 1
dayledger entry deleted
dayledger entry restore 1
```

**Page.** Remove the whole section, save, and confirm in the banner. Restore from Search (tick "deleted").

## Todos

### Create a todo

A todo is a `TODO:` line in an entry. It may end in `due:` (deadline), `plan:` (day you intend to do it) and `prio:`.

**CLI**

```sh
dayledger add "TODO: Book MOT #car due:fri prio:high"
dayledger add "TODO: Call the dentist plan:tomorrow"
```

**Page**

```
## 11:00
TODO: Book MOT #car due:fri prio:high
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

**Page.** The panel beside the text lists open todos as overdue, blocked, today and later. For anything else, use the CLI.

**Watch.** `dayledger todos --watch` in a second terminal pane shows open todos as overdue, blocked, today and later, and redraws within about a second of any change, from the page or CLI. The header names the journal folder, so check it matches your session. Filters such as `--tag` and `--search` work; Ctrl-C ends it. It is view-only and clips to the pane (`… N more`); long todos are cut at the pane edge unless you add `--wrap`, which wraps them and indents continuation lines to the text after the ID; restart it after editing `config.toml`.

### Change a todo

**CLI**

```sh
dayledger todo edit 261230-1 --text "Book MOT at the garage #car"
dayledger todo edit 261230-1 --priority low --note "Not urgent after all"
dayledger todo edit 261230-1 --due 2027-01-08 --plan 2027-01-06
dayledger todo edit 261230-1 --due none
```

**Page.** Edit the text or the tokens on its `TODO[id]:` line. Deleting a token clears the field.

```
TODO[261230-1]: Book MOT at the garage #car due:2027-01-08 plan:2027-01-06
```

The line is in the day the todo was created. For an older todo, open that day (`dayledger day 2026-12-28`) or use the CLI.

### Finish, cancel and reopen

**CLI**

```sh
dayledger todo edit 261230-1 --status done --note "Booked Friday"
dayledger todo edit 261230-1 --status open
dayledger todo edit 261230-1 --status cancelled
dayledger add "DONE[261230-2]: called them"     # close from text
```

Marking a todo done or cancelled this way also writes a `DONE[id]: …` or `CANCELLED[id]: …` entry with your note, or else the todo's text.

**Page.** Add a line to any entry, also for todos from earlier days, and keep the `TODO` line:

```
DONE[261230-1]: booked Friday
CANCELLED[261230-2]: no longer needed
```

Removing the line does not reopen the todo; use the CLI.

### Todo history

**CLI**

```sh
dayledger todo history 261230-1
dayledger todos --completed --from 2026-12-28
```

**Page.** Use the CLI.

## Blockers

Only open todos can be blocked.

**CLI**

```sh
dayledger todo edit 261230-1 --blocked "waiting for parts"
dayledger todos --blocked
dayledger todo edit 261230-1 --unblock
```

**Page**

```
BLOCKED[261230-1]: waiting for parts
```

and later:

```
UNBLOCKED[261230-1]: they arrived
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

**Page.** Change the `plan:` token to a date or a word such as `tomorrow` or `2w`, counted from today. There is no shift from the current date.

```
TODO[261230-1]: Book MOT #car plan:2027-01-04
```

### Reschedule several todos

`plan` spreads todos from full days over workdays with room. Preview first.

**CLI**

```sh
dayledger plan                        # preview
dayledger plan --keep 261230-1 --apply
dayledger plan --unfinished --apply   # end of day: move what is left
```

**Page.** The Plan button shows the moves and applies them; the other options are in the CLI.

## Maintenance

### Undo a change

```sh
dayledger undo --list
dayledger undo
dayledger redo
```

Ctrl-Z in an editor only undoes typing; `undo` reverts what was saved.

### Rename or merge a tag

A backup is made first.

**CLI**

```sh
dayledger tags
dayledger tag rename bus tram --dry-run
dayledger tag rename bus tram
dayledger tag rename auto car --merge
```

**Page.** Use the CLI. Editing `#tags` in a section changes only that entry.

### Export

**CLI**

```sh
dayledger export --out journal.md
```

**Page.** Use the CLI.

### Backup

**CLI**

```sh
dayledger backup                   # data/backups/
dayledger backup ~/journal-backup.db   # PowerShell: $HOME\journal-backup.db
```

**Page.** The Backup button writes to the default place and shows the path; a chosen path needs the CLI.
