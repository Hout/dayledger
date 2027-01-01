# The live session: `dayledger day --live`

One editor tab stays open during the day. Each save goes to the database, and the file comes back with entry and todo IDs. Changes made elsewhere show up in the file too.

This page covers the session itself. For how to write entries and todos, see [day-workflow.md](day-workflow.md).

**Evidence.** _Tested_ = run on 2026-12-29 with real `dayledger` processes and a script writing the file. _Code_ = read from the source, not run. _Expected_ = depends on VSCodium and has not been tried.

## The short version

1. Start with `jd` from the same folder each time. Leave the terminal visible.
2. Type, save, **wait for the IDs**, type on.
3. After each save, glance at the terminal.
4. End by closing the **tab**. Not Ctrl-C, not the terminal window.
5. If asked `has unsaved text. Save it?`, see [Leftover file](#leftover-file).

## Before the first session

| Item                                                                            | Why                                                                                                                                    |
| ------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------- |
| `export DAYLEDGER_EDITOR="codium --wait"` and `alias jd='dayledger day --live'` | `--live` refuses `vi`, `vim`, `view`, `nvim`, `nano`. Other terminal editors are not detected; do not use them                         |
| Auto Save **off** (VSCodium's default)                                          | `afterDelay`, `onFocusChange` and `onWindowChange` all save half-typed lines, for example when you switch to the terminal or a browser |
| Format on save off for Markdown (the default)                                   | A formatter rewrites your text before journal reads it                                                                                 |
| [Exclude day files from Local History](#copies-outside-the-database)            | Otherwise the editor keeps its own copies                                                                                              |

Try it once on a throwaway journal: `dayledger --dir ~/journal-test day --live` (Windows: `dayledger --dir $HOME\journal-test day --live`).

## Lifecycle

### Start

```sh
jd                    # today
jd 2026-12-28         # another day
```

1. The day's entries are written to `data/days/YYYY-MM-DD.md` (file `0600`, folder `0700`), under a `# YYYY-MM-DD` heading. A day without entries gives just the heading. The first line is the [version line](#the-version-line).
2. The editor opens it. The command keeps running until the tab is closed.
3. For today, the terminal lists the overdue todos, the blocked ones and those due or planned up to today.

### Past midnight

A session started for today keeps going into the next day (_tested_ with a simulated clock):

- Text without a header is saved as now. The file gains a `# YYYY-MM-DD` heading for the new day with the entry under it.
- A `## HH:MM` header belongs to the date above it. For an entry at `00:10` on the new day, type the date heading too.
- The earlier day stays in the file until you close the tab. The next session shows only its own day.
- Another open `dayledger day` for a past day does not take text without a header.

### Each save

1. journal notices the change, normally well within a second, and waits until the file stops changing.
2. It applies the whole file in one transaction: everything or nothing.
3. It prints what happened in the terminal.
4. It rewrites the file with IDs, sorted by time. The editor reloads it.

If you save again while step 2 runs, the newer file is left alone and applied next (_code_).

### The version line

```
<!-- journal rev 3: keep this line -->
```

Leave it alone. It tells journal which version of the file your text started from. The number goes up each time the file takes in a change from elsewhere.

A tab with unsaved typing does not reload, so it can be a version behind. When you save it anyway (**Overwrite**), journal merges from the version in that line, so your save does not undo the newer change (_tested_ with a script as editor). Without the line, or with a number journal does not know, the save is refused once there is more than one version: undo the removal, or start the text with the line from the message if your tab is up to date.

### End

Save, then close the tab. journal applies the last save, removes the file if everything in it is stored, and exits.

| How it ends                       | Last save applied               | Day file                 | Exit code        | Evidence |
| --------------------------------- | ------------------------------- | ------------------------ | ---------------- | -------- |
| Tab closed, all stored            | yes                             | removed                  | 0                | tested   |
| Tab closed, last save rejected    | no                              | kept                     | 1                | tested   |
| Ctrl-C, all stored                | yes                             | removed                  | 0                | tested   |
| Ctrl-C, save rejected             | no                              | kept                     | 1                | tested   |
| Terminal window closed, or `kill` | only what was already processed | **kept, even if stored** | killed by signal | tested   |

After Ctrl-C the tab may still be open (_expected_). Saves from it are no longer applied, and they create a leftover file. Copy anything new, close the tab, start `jd` again.

## Terminal messages

| Message                                                                                  | Meaning                                    | Do                                                                                  |
| ---------------------------------------------------------------------------------------- | ------------------------------------------ | ----------------------------------------------------------------------------------- |
| `added #3`, `updated #1`, `deleted #2`                                                   | Stored. Changed todos are listed below it  | Nothing                                                                             |
| `no changes`                                                                             | The file differed but no entry did         | Nothing                                                                             |
| `changed elsewhere; the day file is updated`                                             | The CLI or web page changed this day       | Nothing. With unsaved typing, see [Changes from elsewhere](#changes-from-elsewhere) |
| `warning: …` about a full workday                                                        | Stored; that day is over `max_per_workday` | `dayledger plan` if you want to move things                                         |
| `not saved: …`                                                                           | **Nothing** from this save was stored      | Fix the text and save again                                                         |
| `Removed or emptied: #2. Delete? [y/N]`                                                  | A section is gone or empty                 | `y` deletes (restorable). `n` stores nothing: undo the removal and save             |
| A diff, then `Entry #1 was changed here and elsewhere. Replace it with your text? [y/N]` | CLI or web changed it too                  | See [Changes from elsewhere](#changes-from-elsewhere)                               |
| `unsaved text kept in …`                                                                 | Session ended with text not stored         | See [Leftover file](#leftover-file)                                                 |

While a `[y/N]` question is open, later saves are not processed. If saves seem to do nothing, look at the terminal.

## Points of attention

### Typing and saving

**Wait for the reload.** If you keep typing on the old text right after your own save, and save again:

| What you did before the reload                         | Result                                                                                |
| ------------------------------------------------------ | ------------------------------------------------------------------------------------- |
| Added `due:`, `plan:` or `prio:` to a new `TODO:` line | Applied to the todo (_tested_)                                                        |
| Changed the text of a new `TODO:` line                 | `not saved: … The TODO line of … is missing` (_tested_)                               |
| Added lines below, rest unchanged                      | Entry added this session is recognised by time or text start, no duplicate (_tested_) |

VSCodium refuses to save over a file that changed on disk and offers **Compare** or **Overwrite** (_tested_). After your own save, choose **Compare** and merge: **Overwrite** sends the old text, with the results above. After a change from elsewhere, see [Changes from elsewhere](#changes-from-elsewhere).

**A header without text is removed** on reload (_tested_). Write the first line before saving.

**A half-typed todo is permanent.** `TODO: Bo` becomes a todo. Fix the text on the `TODO[id]:` line, or add `CANCELLED[id]`.

**Undo after a reload** may step back to text without IDs (_expected_). Saving that is the same as saving stale text. Check the IDs are there before saving.

**Replacing an entry** added in this session: removing its section and adding one at the same time, in one save, overwrites it without asking (_tested_). Delete in one save, add in the next. Entries from before the session ask before deleting.

### Retrying

A rejected save is not tried again by itself, and saving **identical** text does nothing (_tested_). Change something.

This includes `not saved: Database is locked`: journal waits about 5 seconds for another writer, then gives up (_tested_). Add a space or a line and save.

### Changes from elsewhere

`dayledger add`, `entry edit`, `todo edit`, `todo postpone`, `plan --apply` and the web page may be used while the session is open. The file is updated within about a second, and an unedited VSCodium tab reloads by itself (_tested_).

- The file is **not** updated while it holds text that is not stored: after `not saved: …`, or with a `[y/N]` question open. It catches up after your next successful save.
- If you have unsaved typing, VSCodium keeps your tab as it is and, on save, offers **Compare** or **Overwrite** (_tested_ in VSCodium). **Choose Overwrite**: journal merges your text with the changes made elsewhere. **Compare** is not needed, and it is easy to lose the [version line](#the-version-line) or copy text twice there.
- At save, changes are merged per entry, then per line, and a `TODO[id]:` line per field: text, `due:`, `plan:` and `prio:`. So you can reword a todo that was rescheduled elsewhere.
- You get a diff and a question only when both sides changed the same field or the same lines, both added lines at the same place, or one side removed what the other changed. `n` stores nothing; `y` keeps your version of those entries.
- For a todo list of all days, run `dayledger todos --watch` in a second terminal pane.

### One session, one file

- **One `--live` session per day.** Two sessions both apply every save and get in each other's way: in the test, text was not stored and the file was left behind (_tested_).
- **Do not rename, move or "Save As"** the day file. journal watches that one path; text saved elsewhere is ignored, and the command ends without a warning (_tested_).
- **Which journal** depends on the folder you start from. Check the path in messages if entries seem missing.

## Leftover file

A `data/days/*.md` file after a session means: a save was rejected, or the session was killed. Next to it, `.YYYY-MM-DD.base` holds the stored text it was edited from. The next `jd` for that day:

- If the file has nothing of its own (it equals that base, or the database), it is replaced without asking (_tested_).
- Otherwise it asks:

```
….md has unsaved text. Save it? [y/N]
```

A file that reached past midnight can be saved by opening the day it was started on; its later dates are accepted. `dayledger day --live` names the leftover files of other days when it starts.

`y` merges your changes with what changed elsewhere since, as in [Changes from elsewhere](#changes-from-elsewhere) (_tested_). `n` asks `Discard it?`; `n` again stops the command and keeps the file.

If the message says `unknown what it was edited from`, the `.base` file is missing (a file from an earlier version, or saved by an editor tab after its session ended). Saving it then **overwrites** entries changed elsewhere, and entries added since show up as `Removed or emptied`. To be safe: answer `n` twice, move the file (`mv data/days/2026-12-29.md ~/recovered-day.md`; PowerShell: `mv data\days\2026-12-29.md $HOME\recovered-day.md`), start `jd`, copy over what you want, and delete the moved file.

Without `--live`, `dayledger day` does not look at leftover files, and no other command does either. If you stop using `--live`, check with `ls data/days/`.

## Copies outside the database

journal removes its day file, but other copies of the text can remain:

| Where                                      | What                                                                                                        | Evidence |
| ------------------------------------------ | ----------------------------------------------------------------------------------------------------------- | -------- |
| `User/History` in the VSCodium data folder | Local History: a copy per save, by default on, up to 50 per file. Includes text of entries you later delete | expected |
| `Backups` in the VSCodium data folder      | Unsaved changes, kept when you quit (hot exit)                                                              | expected |
| System backups or folder sync              | Whatever is in `data/` at that moment                                                                       | —        |

The VSCodium data folder is:

| System  | Folder                                   |
| ------- | ---------------------------------------- |
| macOS   | `~/Library/Application Support/VSCodium` |
| Linux   | `~/.config/VSCodium`                     |
| Windows | `%APPDATA%\VSCodium`                     |

These are not covered by journal's file permissions, export or `entry delete`. To turn off Local History for day files only, add to VSCodium's `settings.json`:

```json
"workbench.localHistory.exclude": { "**/data/days/**": true }
```

Trade-off: Local History is otherwise a way to get back overwritten entry text. journal keeps no entry history.

## Not yet tried in VSCodium

Please check these on a throwaway journal:

- [ ] IDs appear after a save, without a conflict dialog
- [ ] Cursor position after the reload is usable
- [ ] Undo after a reload
- [ ] Typing right after a save: which dialog appears
- [ ] Quitting VSCodium (not just the tab): does the command end, and is the tab restored next start
- [ ] Local History entries appear for the day file
