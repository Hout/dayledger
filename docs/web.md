# The browser page

`dayledger serve` shows a day's text in your browser (today at first), with the open todos beside it. The text is the same as in `dayledger day` ([day-workflow.md](day-workflow.md)); rules for headers, `TODO:` lines and closing lines are in the [README](../README.md#edit-a-day-as-one-text).

## Start

```sh
dayledger serve --open        # opens the page in the default browser
dayledger serve --port 9000   # another port; 0 picks a free one
```

Without `--open`, open the printed address (it ends in `#token=…`). The token changes on every run, so an old tab stops working after a restart; reload it from the new address. Ctrl-C ends the server.

The page is served on `127.0.0.1` only.

## Edit

- **Save** with ⌘S (Ctrl-S) or the button. New entries get their `#ID` in the text.
- **Questions** appear in a banner above the text: removing an entry asks for confirmation, and a change made here and elsewhere shows both versions. Nothing is stored until you answer.
- **Subjects**: entries of a subject are under a `## Subject` heading, with `### HH:MM` headers; type one of each to add an entry to a subject. A new entry moves into its group when you save, and the cursor stays in it. Entries without a subject come first.
- **Closing lines**: typing `DONE[` or `CANCELLED[` (also `CLOSE[`, `CANCEL[`) offers the open todos; Enter fills in the ID.
- **Other changes** (from the CLI, or the buttons on the right) arrive within a second, merged beside what you typed and have not saved.
- **Drafts**: unsaved text is kept and comes back after a closed tab or a restart.

## Buttons

- **Open todos** (right): click a todo's text to edit it. Its day opens with the cursor at the end of that text, before any `due:` or `plan:`. If its line is gone from the text, the cursor goes to its closing line or its entry.
- **Todo buttons**: ✓ done, ✗ cancel, +1d and +1w move the planned day. ✓ and ✗ write a `DONE[…]: todo text` or `CANCELLED[…]: todo text` entry, like `todo edit --status`.
- **Undo, Redo** (top): take back the last stored change, from the page or the CLI, and apply it again; hold the pointer over a button to see which change. Same history as `dayledger undo` ([README](../README.md#undo-and-redo)). Text you have not saved stays; where it clashes, the page asks. Ctrl-Z (⌘Z) still undoes typing only.
- **Filter** (field in the top bar; ⌘F (Ctrl-F off a Mac) or `/` focuses it, replacing the browser's own find, Esc clears it): words search the text, `#tag` words must all match, `is:untagged` keeps entries without tags, `is:deleted` (alone) lists deleted entries, each with Restore. Results show in place of the open todos, with their subject and an Open day button; an empty field brings the todos back.
- **Plan**: shows what `plan` would move, with Apply to write it.
- **Backup**: writes a backup to the default place and shows its path.

## Other days

Pick a day in the date field above the text, or press Today. A day you return to opens with the cursor where you left it. Each day has its own ⌘Z. The browser's Back button leaves the page. Unsaved text stays as a draft for its day and returns when you open that day again. The page follows midnight only while it shows today.

## Not here

Editing todo dates other than by their text line, and deleting an entry outside the day text. Use the CLI.

Decision record: [ADR-025](decisions/025-browser-page.md).
