# ADR-015: Todo fields as trailing tokens in editor text only

## Status

Accepted

## Date

2026-12-28 (editor round-trip added 2026-12-29)

## Context

Users wanted to set a due date, planned day and priority while writing (`TODO: Call the garage due: friday prio: high`), and to see and change them in the editor. If tokens were parsed from every stored text, a todo that legitimately contains "due:" would lose part of its text, and stored bodies would mix data and prose.

## Decision

- Trailing `due:`/`plan:`/`prio:` tokens on a `TODO:` line are read and stripped only when the line is added or changed in a way that should read them: in `AddEntry` and `applyTodoLines`, not in `parse.Text`. Todo text set otherwise stays literal.
- Editor text (`store.EditorBody`, used by `day` and `entry edit --editor`) shows set fields as tokens, and that text is the `EditorBase` for conflict checks.
- A token missing from a changed `TODO[id]:` line clears the field. This does not apply to a line that lost its ID.
- The stored body never holds the tokens.

## Alternatives Considered

### Keep tokens in the stored text

- Rejected: field changes from the CLI would have to rewrite text, and a canonical value would exist twice.

### Separate field syntax on its own line

- Rejected: more typing, and harder to see which todo a field belongs to.

## Consequences

- Deleting a token in the editor is how to clear a field.
- Todo text that repeats a field token stays literal, so its day can still be edited.

## References

Commits `f6d9378`, `7fc8c0c`, `a4503a8`.
