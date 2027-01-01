# ADR-010: Separate planned day from due date; count working days

## Status

Accepted

## Date

2026-12-28

## Context

Giving every new todo a default due date made deadlines meaningless: most "due" dates were really "when I intend to do it". Rescheduling then moved deadlines too. Planning also has to skip weekends and holidays, and those differ per user (for example Sun–Thu weeks).

## Decision

- Schema v3 adds `todos.scheduled` (planned day) next to `todos.due` (deadline). The planned day is never after the due date (`todos.CheckPlan`); a default planned day is capped at due.
- New todos get a default planned day (`default_plan_working_days`) instead of a default deadline. `default_due_working_days = 0` (the default) means no due date. Defaults count only working days after the later of the entry date and today.
- `working_days` is an allowlist of at least one weekday, minus `holidays` (`YYYY-MM-DD` once, `MM-DD` yearly). A day is tested only through `Config.IsWorkingDay`.
- `plan`, `postpone` and `advance` write only `scheduled`, never `due`. `to`/plain values count from today; `--by` and `+1w`/`-1w` (`todos.Shift`) count from the todo's own date, resolved in the write transaction, and are refused if the result is in the past.
- `plan --apply` computes and writes in one transaction and only moves todos forward into free workdays.
- `max_per_workday` only warns. A day's load is its open, visible todos by `scheduled`, else `due`; earlier days count as today, and non-working days are unlimited.

## Alternatives Considered

### Due date only

- Rejected: it mixes intention with deadline (the original problem).

### Hard cap per workday

- Rejected: the user decides. A warning is enough.

## Consequences

- Rescheduling never silently moves a deadline.
- Editor text never shifts dates, since a resent line would shift twice.
- Tests cover Mon–Fri, Sun–Thu, empty and non-working-start-day configs.

## References

Commits `9000b50`, `9f14ba3`, `ad27cbe`, `e4f5f36`, `9aa382f`, `789bbd3`.
