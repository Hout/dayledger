# Web API

`dayledger serve`, in the [legacy Python version](../README.md#web-page-and-demo-legacy), offers a JSON API under `/api/v1` on `127.0.0.1`. The web page is its only intended client, so it may change without notice. Worked examples: [howto.md](howto.md).

## Requests

- Every request needs `Authorization: Bearer <token>`. The token is the part after `#token=` in the printed URL and changes on every run.
- `Host` must be `127.0.0.1:<port>`. An `Origin` header on a write, if present, must be the server's own.
- A body is a JSON object, sent as `application/json`, at most 1 MiB. All values are strings; only `due`, `scheduled` and `blocked` may be `null`. Unknown fields and query parameters are rejected.
- A `POST` or `PATCH` needs `Content-Length`, also without fields: send `{}`.
- Dates are `YYYY-MM-DD`, whatever `format.date` says. `at` takes ISO 8601 with an offset or the configured datetime format.

## Responses

Lists are `{"items": [...], "has_more": false}`. `limit` defaults to 20; `0` means all.

Entries and todos keep their raw fields and add escaped `*_display` fields formatted with your config. Show the display fields; edit from the raw ones, or `editable_body` for an entry.

Errors are `{"error": {"code": "...", "message": "..."}}`:

| Status       | Meaning                                               |
| ------------ | ----------------------------------------------------- |
| `400`        | Invalid input                                         |
| `401`, `403` | Missing or wrong token; unexpected `Host` or `Origin` |
| `404`, `405` | Not found or ambiguous ID; method not allowed         |
| `409`        | Changed since you read it                             |
| `413`, `415` | Body too large; not `application/json`                |
| `500`, `503` | Internal error; database unavailable                  |

## Shared filters

`GET /entries`, `/todos` and `/overview` take `q`, `tag`, `not_tag` and `untagged`. They combine with each other and with the route's other parameters. Separate several tags with commas: `?q=invoice&tag=car,garage&not_tag=work`.

## Routes

Paths are relative to `/api/v1`.

### Entries

| Route                        | Input                                  | Notes                                                          |
| ---------------------------- | -------------------------------------- | -------------------------------------------------------------- |
| `GET /entries`               | filters, `date`, `from`, `to`, `limit` |                                                                |
| `GET /entries/deleted`       | `limit`                                |                                                                |
| `GET /entries/<id>`          |                                        |                                                                |
| `POST /entries`              | `text`, `at`, `tz`                     | `text` required; answers `201`                                 |
| `PATCH /entries/<id>`        | `text`, `base_body`, `at`, `tz`        | `text` needs `base_body`: the `editable_body` you started from |
| `DELETE /entries/<id>`       |                                        | Soft delete                                                    |
| `POST /entries/<id>/restore` |                                        |                                                                |

`POST /entries` and `PATCH /entries/<id>` also return `warnings`: a list of date warnings, empty when there are none.

### Todos

| Route                       | Input                                                                                                                                   | Notes                                                                                                                                                                                 |
| --------------------------- | --------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `GET /todos`                | filters, `status`, `priority`, `due_before`, `due_after`, `overdue`, `no_due`, `slipped`, `blocked`, `completed`, `from`, `to`, `limit` | `from` and `to` are completion days and need `completed=true`. `blocked=true` lists longest blocked first, with `blocked_since`                                                       |
| `GET /todos/<id>`           |                                                                                                                                         |                                                                                                                                                                                       |
| `GET /todos/<id>/history`   |                                                                                                                                         |                                                                                                                                                                                       |
| `GET /todos/<id>/mentions`  |                                                                                                                                         | The creating entry (`origin`), then entry lines and todos naming the ID                                                                                                               |
| `PATCH /todos/<id>`         | `status`, `priority`, `due`, `scheduled`, `text`, `base_text`, `note`, `blocked`                                                        | `text` needs `base_text`. For `due` and `scheduled`, `null` clears and `"auto"` recomputes. `blocked` is the reason; `null` unblocks. Completing writes a `DONE` entry (`done_entry`) |
| `POST /todos/<id>/postpone` | `to`                                                                                                                                    | Without `to`: the next workday with room                                                                                                                                              |

### Planning and overview

| Route           | Input                                              | Notes                                          |
| --------------- | -------------------------------------------------- | ---------------------------------------------- |
| `GET /overview` | filters, `period` (`day`, `week`, `month`), `date` | `period` required                              |
| `GET /plan`     | `unfinished`, `keep`                               | Preview. `keep` is comma-separated IDs         |
| `POST /plan`    | `version`, `unfinished`, `keep`                    | Applies the preview; `409` if the plan changed |

### Other

| Route               | Input                            | Notes                                           |
| ------------------- | -------------------------------- | ----------------------------------------------- |
| `GET /meta`         |                                  | Today, zone, formats and todo settings          |
| `GET /changes`      | `since`                          | Waits for a change, see below                   |
| `GET /tags`         |                                  | Tags with counts                                |
| `POST /tags/rename` | `old`, `new`, `merge`, `dry_run` | `merge` and `dry_run` are `"true"` or `"false"` |
| `GET /export`       |                                  | Markdown, not JSON                              |
| `POST /backup`      |                                  | Writes to the default path only; answers `201`  |

`GET /changes` answers `{"stamp": "..."}`. Without `since` it answers at once. With the last stamp as `since` it waits until the journal changes, whoever changed it, or answers the same stamp after 25 seconds. A new stamp means: read again what you show. Compare stamps only for equality.
