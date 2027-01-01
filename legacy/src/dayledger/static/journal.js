// The journal and trash views: entries, editors, delete and restore.

import { api } from "./client.js";
import {
  button,
  byId,
  clickable,
  el,
  from,
  newText,
  notify,
  notifyUntilDismissed,
  rawColumn,
  report,
  to,
} from "./dom.js";
import { openEntry, refresh } from "./nav.js";
import { addMatch, drafts, narrowed, state, storeDrafts } from "./store.js";
import { todoLine, todoLink } from "./todos.js";

const TODO_LINE = /^(?:\s*[-*]\s*)?TODO\[(\d{6}-[1-9]\d*)\]:\s/i;
// As CLOSING_RE and BLOCKER_RE in parse.py: the text before the ID, the ID, the rest.
const CLOSING_LINE =
  /^(\s*(?:[-*]\s*)?(?:DONE|CLOSE|CANCELLED|CANCEL|BLOCKED|UNBLOCKED)\[)(\d{6}-[1-9]\d*)(\](?::.*|\s*))$/i;

// Open editors by entry id. Their elements are reused, so typing survives a refresh.
export const editors = new Map();

function listPath(range) {
  const params = new URLSearchParams({ limit: String(state.limit) });
  // A chosen period has its dates before the inputs show them.
  const dates = range ?? { from: from.value, to: to.value };
  if (dates.from) params.set("from", dates.from);
  if (dates.to) params.set("to", dates.to);
  addMatch(params);
  return `/entries?${params}`;
}

async function loadJournal(range) {
  if (state.entryId) {
    try {
      return {
        items: [await api(`/entries/${state.entryId}`)],
        has_more: false,
      };
    } catch (error) {
      if (error.status !== 404) throw error;
      // Deleted meanwhile: go back to the list.
      state.entryId = null;
    }
  }
  return api(listPath(range));
}

export async function loadEntries(range) {
  const list = await loadJournal(range);
  return () => {
    state.entries = list.items;
    state.hasMore = list.has_more;
    renderEntries();
  };
}

// TODO lines are listed below the text, from the todos themselves.
// Also returns which line of the editable text each shown line is.
function prose(entry) {
  const ids = new Set(entry.todos.map((todo) => todo.id));
  const source = entry.editable_body_display.split("\n");
  const lines = [...source.keys()].filter(
    (index) => !ids.has(TODO_LINE.exec(source[index])?.[1]),
  );
  return {
    text: lines
      .map((index) => source[index])
      .join("\n")
      .trimEnd(),
    lines,
  };
}

// The editor position of an offset in the shown prose.
function caretIn(entry, lines, shown, offset) {
  const before = shown.slice(0, offset).split("\n");
  const row = before.length - 1;
  const raw = entry.editable_body.split("\n");
  const line = lines[row];
  const start = raw
    .slice(0, line)
    .reduce((total, text) => total + text.length + 1, 0);
  return (
    start + rawColumn(raw[line], shown.split("\n")[row], before[row].length)
  );
}

// The text, with the ID on each closing or blocker line linking to its todo.
function withTodoLinks(text) {
  return text.split("\n").flatMap((line, index) => {
    const start = index ? "\n" : "";
    const match = CLOSING_LINE.exec(line);
    if (!match) return [start + line];
    const [, before, id, after] = match;
    return [
      start + before,
      todoLink({ id }, { textContent: id, "data-action": `ref-${id}` }),
      after,
    ];
  });
}

function entryCard(entry) {
  const id = String(entry.id);
  const head = el(
    "div",
    { className: "entry-head" },
    el("strong", { textContent: `#${entry.id}` }),
    el("time", {
      dateTime: entry.created_at,
      textContent: entry.display_time,
      title: entry.created_display,
    }),
    el("span", { className: "spacer" }),
  );
  const card = el(
    "article",
    {
      className: "entry",
      tabIndex: -1,
      "data-id": id,
      "data-nav": "",
      "aria-label": `Entry ${id}`,
    },
    head,
  );
  if (drafts.edits[id]) {
    card.append(editorFor(id).element);
    return card;
  }
  head.append(
    button("Edit", () => startEdit(entry), {
      "aria-label": `Edit entry ${id}`,
      "data-action": "edit",
    }),
    button("Delete", (event) => remove(entry.id, event.target), {
      "aria-label": `Delete entry ${id}`,
      "data-action": "delete",
    }),
  );
  const { text, lines } = prose(entry);
  if (text) {
    const body = el("p", { className: "body" }, ...withTodoLinks(text));
    const open = (column, shown) =>
      startEdit(entry, caretIn(entry, lines, shown, column));
    card.append(clickable(body, open, id));
  }
  if (entry.todos.length)
    card.append(el("ul", { className: "todos" }, ...entry.todos.map(todoLine)));
  return card;
}

function renderEntries() {
  const active = document.activeElement;
  const focusedCard = active?.closest?.("#entries [data-id]")?.dataset.id;
  const focusedAction = active?.dataset?.action;
  const nodes = [];
  const shown = new Set(state.entries.map((entry) => String(entry.id)));
  // Never hide unsaved text, whatever the filters show.
  for (const id of Object.keys(drafts.edits).filter((id) => !shown.has(id))) {
    nodes.push(
      el(
        "article",
        {
          className: "editor-orphan",
          tabIndex: -1,
          "data-id": id,
          "data-nav": "",
        },
        el("p", {
          className: "hint",
          textContent: `Unsaved edit of #${id}, not in this view`,
        }),
        editorFor(id).element,
      ),
    );
  }
  // A day is already named by the period bar; this heading sets its entries apart from what is due.
  const oneDay = state.period === "day" && !state.entryId;
  if (oneDay && state.entries.length)
    nodes.push(el("h2", { textContent: "Entries" }));
  let day = null;
  for (const entry of state.entries) {
    if (!oneDay && entry.display_date !== day) {
      day = entry.display_date;
      nodes.push(el("h2", { textContent: entry.display_day }));
    }
    nodes.push(entryCard(entry));
  }
  byId("entries").replaceChildren(...nodes);
  byId("empty").hidden = nodes.length > 0;
  byId("empty").textContent = narrowed("journal")
    ? "No entries match these filters."
    : "No entries.";
  byId("more").hidden = !state.hasMore;
  restoreFocus(active, focusedCard, focusedAction);
}

// Rebuilding the list drops the focus; put it back.
function restoreFocus(active, cardId, action) {
  if (!cardId) return;
  if (active.isConnected) {
    active.focus();
    return;
  }
  const card = byId("entries").querySelector(
    `[data-id="${CSS.escape(cardId)}"]`,
  );
  (card?.querySelector(`[data-action="${action}"]`) || card)?.focus();
}

// Keeps an entry where it is on screen while the list around it changes.
export function anchored(id, change) {
  const top = () =>
    id &&
    byId("entries")
      .querySelector(`[data-id="${CSS.escape(id)}"]`)
      ?.getBoundingClientRect().top;
  const before = top();
  change();
  const after = top();
  if (before !== undefined && after !== undefined)
    window.scrollBy(0, after - before);
}

function startEdit(entry, caret) {
  const id = String(entry.id);
  drafts.edits[id] ??= {
    text: entry.editable_body,
    original: entry.editable_body,
    base: entry.editable_body,
  };
  storeDrafts();
  renderEntries();
  const { textarea } = editors.get(id);
  if (caret === undefined) {
    textarea.focus();
    return;
  }
  textarea.focus({ preventScroll: true });
  textarea.setSelectionRange(caret, caret);
}

function closeEditor(id) {
  delete drafts.edits[id];
  editors.delete(id);
  storeDrafts();
  renderEntries();
}

export function closeUnchanged(id) {
  const draft = drafts.edits[id];
  if (draft && draft.text === draft.original) closeEditor(id);
}

export function cancelEdit(id) {
  const draft = drafts.edits[id];
  closeEditor(id);
  byId("entries")
    .querySelector(`[data-id="${CSS.escape(id)}"]`)
    ?.focus();
  if (draft.text === draft.original) return;
  notifyUntilDismissed(
    `Discarded changes to #${id}.`,
    button("Undo", () => {
      // An editor opened since the cancel still shows the stored text.
      editors.delete(id);
      drafts.edits[id] = draft;
      storeDrafts();
      notify("");
      renderEntries();
    }),
  );
}

function editorFor(id) {
  let editor = editors.get(id);
  if (editor) return editor;
  const textarea = el("textarea", {
    rows: 6,
    value: drafts.edits[id].text,
    "aria-label": `Text of entry ${id}`,
  });
  textarea.oninput = () => {
    drafts.edits[id].text = textarea.value;
    storeDrafts();
  };
  const save = el("button", { type: "submit", textContent: "Save" });
  const problem = el("div", { role: "alert" });
  const form = el(
    "form",
    { "data-edit": id },
    textarea,
    el(
      "div",
      { className: "actions" },
      el("span", {
        className: "hint",
        textContent:
          "TODO: adds a todo; DONE[id] or CANCELLED[id] closes one. ⌘/Ctrl+↵ saves, Esc cancels.",
      }),
      button("Cancel", () => cancelEdit(id)),
      save,
    ),
    problem,
  );
  editor = { element: form, textarea, save, problem, busy: false };
  form.onsubmit = (event) => {
    event.preventDefault();
    saveEdit(id);
  };
  editors.set(id, editor);
  return editor;
}

function setBusy(editor, busy) {
  editor.busy = busy;
  editor.save.disabled = busy;
  editor.textarea.readOnly = busy;
}

export async function saveEdit(id) {
  const editor = editors.get(id);
  if (!editor || editor.busy) return false;
  const draft = drafts.edits[id];
  if (draft.text === draft.original) {
    closeEditor(id);
    return true;
  }
  setBusy(editor, true);
  editor.problem.replaceChildren();
  try {
    const { warnings } = await api(`/entries/${id}`, {
      method: "PATCH",
      data: { text: draft.text, base_body: draft.base },
    });
    closeEditor(id);
    announce(`Saved #${id}.`, warnings);
    await refresh();
    return true;
  } catch (error) {
    if (error.status === 409) await showConflict(id, editor);
    else
      editor.problem.replaceChildren(
        el("p", { className: "problem", textContent: error.message }),
      );
    return false;
  } finally {
    setBusy(editor, false);
  }
}

// Date warnings stay until dismissed.
function announce(message, warnings, ...actions) {
  if (!warnings?.length) notify(message, ...actions);
  else
    notifyUntilDismissed(
      [message, ...warnings.map((line) => `Warning: ${line}.`)].join(" "),
      ...actions,
    );
}

function todoLinesById(text) {
  const lines = new Map(
    text.split("\n").map((line) => [TODO_LINE.exec(line)?.[1], line]),
  );
  lines.delete(undefined);
  return lines;
}

// TODO lines the user left alone take the current version; edited ones are kept.
function withCurrentTodoLines(text, original, current) {
  const before = todoLinesById(original);
  const lines = todoLinesById(current);
  return text
    .split("\n")
    .map((line) => {
      const id = TODO_LINE.exec(line)?.[1];
      return (line === before.get(id) && lines.get(id)) || line;
    })
    .join("\n");
}

// Show the stored version beside the user's text; saving again then replaces it.
async function showConflict(id, editor) {
  try {
    const current = await api(`/entries/${id}`);
    const draft = drafts.edits[id];
    // Untouched TODO lines must not undo a change made elsewhere.
    draft.text = withCurrentTodoLines(
      draft.text,
      draft.original,
      current.editable_body,
    );
    draft.base = current.editable_body;
    draft.original = current.editable_body;
    editor.textarea.value = drafts.edits[id].text;
    storeDrafts();
    editor.problem.replaceChildren(
      el("p", {
        className: "problem",
        textContent:
          "This entry changed elsewhere. Current version below. Save again to replace it with your text.",
      }),
      el("p", {
        className: "body current",
        textContent: current.editable_body_display,
      }),
    );
  } catch (error) {
    editor.problem.replaceChildren(
      el("p", { className: "problem", textContent: error.message }),
    );
  }
}

async function remove(id, control) {
  control.disabled = true;
  try {
    await api(`/entries/${id}`, { method: "DELETE" });
    notify(
      `Deleted #${id}.`,
      button("Undo", (event) => restore(id, event.target), { id: "undo" }),
    );
    await refresh();
    byId("undo")?.focus();
  } catch (error) {
    control.disabled = false;
    report(error);
  }
}

async function restore(id, control) {
  control.disabled = true;
  try {
    await api(`/entries/${id}/restore`, { method: "POST" });
    notify(`Restored #${id}.`);
    await refresh();
    byId("entries").querySelector(`[data-id="${id}"]`)?.focus();
  } catch (error) {
    control.disabled = false;
    report(error);
  }
}

function trashCard(entry) {
  const id = String(entry.id);
  const head = el(
    "div",
    { className: "entry-head" },
    el("strong", { textContent: `#${id}` }),
    el("time", {
      dateTime: entry.created_at,
      textContent: entry.created_display,
    }),
    el("span", { className: "spacer" }),
    button(
      "Restore",
      async (event) => {
        await restore(entry.id, event.target);
        (
          byId("trash").querySelector("[data-nav]") ||
          byId("tabs").querySelector('[data-view="trash"]')
        ).focus();
      },
      { "aria-label": `Restore entry ${id}` },
    ),
  );
  return el(
    "article",
    {
      className: "entry",
      tabIndex: -1,
      "data-nav": "",
      "data-id": id,
      "aria-label": `Deleted entry ${id}`,
    },
    head,
    el("p", {
      className: "hint",
      textContent: `Deleted ${entry.deleted_display}`,
    }),
    el("p", { className: "body", textContent: entry.body_display }),
  );
}

function renderTrash(list) {
  byId("trash").replaceChildren(...list.items.map(trashCard));
  byId("no-trash").hidden = list.items.length > 0;
  byId("more-trash").hidden = !list.has_more;
}

export async function loadTrash() {
  const list = await api(`/entries/deleted?limit=${state.trashLimit}`);
  return () => renderTrash(list);
}

let adding = false;

export async function addEntry() {
  const text = newText.value;
  if (adding || !text.trim()) return;
  const submit = byId("new").querySelector("button");
  adding = submit.disabled = newText.readOnly = true;
  try {
    const entry = await api("/entries", { method: "POST", data: { text } });
    newText.value = drafts.new = "";
    storeDrafts();
    announce(`Added #${entry.id}.`, entry.warnings);
    await refresh();
    // The filters may hide what was just added.
    if (!byId("entries").querySelector(`[data-id="${entry.id}"]`)) {
      announce(
        `Added #${entry.id}, not in this view.`,
        entry.warnings,
        button("Show", () => openEntry(entry.id)),
      );
    }
  } catch (error) {
    report(error);
  } finally {
    adding = submit.disabled = newText.readOnly = false;
  }
}
