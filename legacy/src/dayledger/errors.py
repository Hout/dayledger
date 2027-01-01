"""Error types with CLI exit-code mapping."""


class JournalError(Exception):
    """Base error for expected failures."""

    exit_code = 1


class ConfigError(JournalError):
    """Invalid or unresolvable configuration."""


class InputError(JournalError):
    """Invalid user input or usage."""


class ConflictError(InputError):
    """The record changed since the caller read it."""


class DeletionsNeeded(InputError):
    """Saving a day text would delete entries that were not confirmed."""

    def __init__(self, entry_ids: tuple[int, ...]) -> None:
        self.entry_ids = entry_ids
        names = ", ".join(f"#{entry_id}" for entry_id in entry_ids)
        super().__init__(f"Removed or emptied: {names}")


class NotFoundError(JournalError):
    """Requested record does not exist."""

    exit_code = 2


class AmbiguousError(JournalError):
    """An ID prefix matches multiple records."""

    exit_code = 2


class DatabaseError(JournalError):
    """Database lock, corruption, or version error."""

    exit_code = 3
