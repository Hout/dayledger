// The todos view: list, detail form and history.

import { api } from "./client.js";
import {
  button,
  byId,
  clickable,
  el,
  link,
  notify,
  notifyUntilDismissed,
  rawColumn,
  report,
  search,
} from "./dom.js";
import { openEntry, refresh, switchView } from "./nav.js";
import {
  addMatch,
  drafts,
  narrowed,
  setDraft,
  setTodoFilters,
  state,
  storeDrafts,
} from "./store.js";

const MARKS = { open: "☐", done: "☑", cancelled: "✕" };

// The open todo form. Reused while the same todo stays selected.
export let detail = null;

export function markButton(todo, props) {
  const next = todo.status === "open" ? "done" : "open";
  const label = `${todo.text_display}: ${todo.status}. Mark ${next}`;
  return button(
    MARKS[todo.status],
    (event) => toggle(todo, next, event.target),
    {
      className: "mark",
      title: label,
      "aria-label": label,
      ...props,
    },
  );
}

function dueText(todo) {
  const open = todo.status === "open";
  const parts = [];
  if (todo.scheduled_display) {
    const slipped =
      open &&
      todo.scheduled < state.today &&
      !(todo.due && todo.due < state.today);
    parts.push(`plan ${todo.scheduled_display}${slipped ? " (slipped)" : ""}`);
  }
  if (todo.due_display) {
    const late = open && todo.due < state.today;
    parts.push(`due ${todo.due_display}${late ? " (overdue)" : ""}`);
  }
  const when = parts.join(" · ") || "no date";
  return todo.blocked_display === null
    ? when
    : `blocked: ${todo.blocked_display} · ${when}`;
}

async function toggle(todo, status, control) {
  // The same todo may be listed twice; the focus goes back to the mark used.
  const { focus, action } = control.dataset;
  const own = focus
    ? `[data-focus="${CSS.escape(focus)}"]`
    : `[data-action="${CSS.escape(action)}"]`;
  control.disabled = true;
  try {
    await api(`/todos/${todo.id}`, { method: "PATCH", data: { status } });
    // An unsaved status choice would undo this on the next save.
    const draft = drafts.todos[todo.id];
    if (draft) setDraft(todo.id, "status", undefined);
    // A closed todo cannot be blocked, so an unsaved reason would be refused.
    if (draft && status !== "open") setDraft(todo.id, "blocked", undefined);
    notify(`${todo.id} marked ${status}.`);
    await refresh();
  } catch (error) {
    report(error);
  } finally {
    control.disabled = false;
    // Disabling dropped the focus. A todo that left the list gives it to its neighbour.
    const view = byId(`view-${state.view}`);
    const mark = view.querySelector(own);
    (mark || view.querySelector("[data-nav]"))?.focus();
  }
}

// The text of a todo; clicking it opens the todo with the caret there.
export function todoText(todo) {
  const text = el("span", { textContent: todo.text_display });
  return clickable(text, (column, shown) => openTodo(todo.id, column, shown));
}

// A link that opens the todo.
export function todoLink(todo, props, ...content) {
  return link(() => openTodo(todo.id), props, ...content);
}

// Without a column the caret goes to the end of the text.
async function openTodo(id, column, shown) {
  state.selected = id;
  if (state.view === "todos") {
    renderTodos();
    await refresh();
  } else {
    await switchView("todos");
  }
  if (detail?.id !== id) return;
  const caret =
    shown === undefined
      ? detail.text.value.length
      : rawColumn(detail.text.value, shown, column);
  detail.text.focus();
  detail.text.setSelectionRange(caret, caret);
}

export function todoLine(todo) {
  return el(
    "li",
    {},
    markButton(todo, { "data-action": `toggle-${todo.id}` }),
    todoLink(
      todo,
      { "data-action": `open-${todo.id}` },
      el("span", { textContent: todo.text_display }),
      " ",
      el("span", {
        className: "meta",
        textContent: `${dueText(todo)} · ${todo.priority} · ${todo.id}`,
      }),
    ),
  );
}

export const showOverdue = () => showDue("overdue");
export const showSlipped = () => showDue("slipped");

const showDue = (due) => showList({ status: "open", due });
export const showCompleted = (from, to) =>
  showList({ status: "done", from, to });

// Opens the list a count in the overview stands for; search and tags carry over.
async function showList(filters) {
  setTodoFilters(filters);
  await switchView("todos", search.value);
  byId("todos").querySelector("[data-nav]")?.focus();
}

function todosPath() {
  const params = new URLSearchParams({ limit: String(state.todoLimit) });
  addMatch(params);
  for (const name of ["status", "priority"]) {
    if (byId(name).value) params.set(name, byId(name).value);
  }
  if (byId("status").value === "done") {
    params.set("completed", "true");
    for (const name of ["from", "to"]) {
      if (byId(`completed-${name}`).value)
        params.set(name, byId(`completed-${name}`).value);
    }
  }
  const due = byId("due").value;
  if (["overdue", "slipped", "no_due", "blocked"].includes(due))
    params.set(due, "true");
  else if (due && byId("due-date").value)
    params.set(due, byId("due-date").value);
  return `/todos?${params}`;
}

// The selected todo may no longer match the filters, so it is fetched by itself.
async function loadSelected(id) {
  if (!id) return null;
  try {
    const path = `/todos/${encodeURIComponent(id)}`;
    const [todo, history, mentions] = await Promise.all([
      api(path),
      api(`${path}/history`),
      api(`${path}/mentions`),
    ]);
    return { id, todo, history: history.items, mentions: mentions.items };
  } catch (error) {
    if (error.status === 404) return { id, todo: null, history: [] };
    throw error;
  }
}

export async function loadTodos() {
  const [list, selected] = await Promise.all([
    api(todosPath()),
    loadSelected(state.selected),
  ]);
  return () => {
    state.todos = list.items;
    byId("more-todos").hidden = !list.has_more;
    renderTodos();
    renderDetail(selected);
  };
}

function selectTodo(id) {
  state.selected = id;
  renderTodos();
  refresh().then(() => detail?.id === id && detail.text?.focus());
}

function todoRow(todo) {
  const done = todo.completed_time ? `${todo.completed_time} · ` : "";
  const unsaved = drafts.todos[todo.id] ? " · unsaved" : "";
  const meta = `${done}${dueText(todo)} · ${todo.priority} · ${todo.id}${unsaved}`;
  const row = button("", () => selectTodo(todo.id), {
    className: "row",
    "data-nav": "",
    "data-focus": `row-${todo.id}`,
    "aria-current": String(state.selected === todo.id),
  });
  const mark = todo.priority === "high" ? "! " : "";
  row.append(
    el("span", {}, mark, todoText(todo)),
    el("span", { className: "meta", textContent: meta }),
  );
  return el(
    "li",
    {},
    markButton(todo, { "data-focus": `toggle-${todo.id}` }),
    row,
  );
}

// Completed todos arrive newest first and are headed by the day they were done.
function todoRows(todos) {
  let day;
  return todos.flatMap((todo) => {
    if (todo.completed_day === day) return [todoRow(todo)];
    day = todo.completed_day;
    return [
      el("li", { className: "day-head" }, el("h2", { textContent: day })),
      todoRow(todo),
    ];
  });
}

function renderTodos() {
  const focused = document.activeElement?.dataset?.focus;
  byId("todos").replaceChildren(...todoRows(state.todos));
  byId("no-todos").hidden = state.todos.length > 0;
  byId("no-todos").textContent = narrowed("todos")
    ? "No todos match these filters."
    : "No todos.";
  // Unsaved changes stay reachable when the filters hide their todo.
  const shown = new Set(state.todos.map((todo) => todo.id));
  byId("unsaved").replaceChildren(
    ...Object.keys(drafts.todos)
      .filter((id) => !shown.has(id) && id !== state.selected)
      .map((id) => button(`Unsaved changes to ${id}`, () => selectTodo(id))),
  );
  if (focused)
    byId("todos")
      .querySelector(`[data-focus="${CSS.escape(focused)}"]`)
      ?.focus();
}

function closeDetail() {
  state.selected = detail = null;
  byId("detail").replaceChildren();
  renderTodos();
}

export function closeUnchangedTodo(id) {
  if (state.selected === id && !drafts.todos[id]) closeDetail();
}

export function cancelTodo() {
  const id = state.selected;
  const draft = drafts.todos[id];
  delete drafts.todos[id];
  storeDrafts();
  closeDetail();
  byId("todos").querySelector(`[data-focus="row-${id}"]`)?.focus();
  if (!draft) return;
  notifyUntilDismissed(
    `Discarded changes to ${id}.`,
    button("Undo", () => {
      drafts.todos[id] = draft;
      storeDrafts();
      notify("");
      selectTodo(id);
    }),
  );
}

function options(values) {
  return el("select", {}, ...values.map((value) => new Option(value, value)));
}

function buildDetail(id) {
  const form = el("form", { "data-todo": id });
  const view = {
    id,
    form,
    busy: false,
    shownText: "",
    text: el("input", { type: "text", autocomplete: "off" }),
    status: options(["open", "done", "cancelled"]),
    priority: options(["low", "normal", "high"]),
    scheduled: el("input", { type: "date" }),
    scheduledHint: el("p", { className: "hint" }),
    due: el("input", { type: "date" }),
    dueHint: el("p", { className: "hint" }),
    note: el("input", { type: "text", autocomplete: "off" }),
    blocked: el("input", { type: "text", autocomplete: "off" }),
    mentions: el("ul", { className: "mentions" }),
    entry: el("button", { type: "button" }),
    history: el("ol"),
    problem: el("div", { role: "alert" }),
  };
  const changed = (field, value, stored) =>
    setDraft(id, field, value === stored ? undefined : value);
  view.text.oninput = () => {
    const draft = drafts.todos[id];
    // The base is the text the user started from.
    const base = draft?.base ?? view.shownText;
    changed("text", view.text.value, base);
    if (drafts.todos[id]?.text !== undefined) {
      drafts.todos[id].base = base;
      storeDrafts();
    }
  };
  view.status.onchange = () =>
    changed("status", view.status.value, view.todo.status);
  view.priority.onchange = () =>
    changed("priority", view.priority.value, view.todo.priority);
  for (const name of ["scheduled", "due"]) {
    view[name].oninput = () => {
      // A half-typed date reads as empty; do not take that to mean "clear".
      if (view[name].validity.badInput) setDraft(id, name, undefined);
      else changed(name, view[name].value || null, view.todo[name]);
      syncDates(view);
    };
  }
  view.blocked.oninput = () =>
    changed("blocked", view.blocked.value.trim() || null, view.todo.blocked);
  view.note.oninput = () =>
    setDraft(id, "note", view.note.value.trim() ? view.note.value : undefined);
  const setDate = (name, value) => {
    changed(name, value, view.todo[name]);
    view[name].value = value === null || value === "auto" ? "" : value;
    syncDates(view);
  };
  view.postpone = button("Postpone", postpone);
  view.fields = el(
    "fieldset",
    {},
    el("label", {}, "Text", view.text),
    el("label", {}, "Status", view.status),
    el("label", {}, "Priority", view.priority),
    el("label", {}, "Blocked because", view.blocked),
    el("label", {}, "Plan", view.scheduled),
    el(
      "div",
      { className: "actions" },
      view.postpone,
      button("Auto plan", () => setDate("scheduled", "auto")),
      button("Clear plan", () => setDate("scheduled", null)),
    ),
    view.scheduledHint,
    el("label", {}, "Due", view.due),
    el(
      "div",
      { className: "actions" },
      button("Auto due date", () => setDate("due", "auto")),
      button("Clear due date", () => setDate("due", null)),
    ),
    view.dueHint,
    el("label", {}, "Note", view.note),
    el(
      "div",
      { className: "actions" },
      el("span", {
        className: "hint",
        textContent: "⌘/Ctrl+↵ saves, Esc cancels.",
      }),
      button("Cancel", cancelTodo),
      el("button", { type: "submit", textContent: "Save" }),
    ),
  );
  form.append(
    el(
      "div",
      { className: "entry-head" },
      el("strong", { textContent: id }),
      el("span", { className: "spacer" }),
      view.entry,
    ),
    view.fields,
    view.problem,
    el("h2", { textContent: "Mentions" }),
    view.mentions,
    el("h2", { textContent: "History" }),
    view.history,
  );
  form.onsubmit = (event) => {
    event.preventDefault();
    saveTodo();
  };
  return view;
}

function syncDates(view) {
  const hints = {
    auto: "Will be recalculated on save.",
    null: "Will be cleared on save.",
  };
  for (const [name, hint] of [
    ["scheduled", view.scheduledHint],
    ["due", view.dueHint],
  ]) {
    const value = drafts.todos[view.id]?.[name];
    hint.textContent =
      value === undefined ? "" : hints[value] || "Changed, not saved.";
  }
}

export const incompleteDate = (view) =>
  view.scheduled.validity.badInput || view.due.validity.badInput;

async function postpone() {
  const view = detail;
  if (!view || view.busy) return;
  view.busy = view.fields.disabled = true;
  view.problem.replaceChildren();
  try {
    const todo = await api(`/todos/${view.id}/postpone`, { method: "POST" });
    // An unsaved planned day would undo this on the next save.
    if (drafts.todos[view.id]) setDraft(view.id, "scheduled", undefined);
    notify(`${view.id} planned ${todo.scheduled_display}.`);
    await refresh();
  } catch (error) {
    view.problem.replaceChildren(
      el("p", { className: "problem", textContent: error.message }),
    );
  } finally {
    view.busy = view.fields.disabled = false;
    detail?.text.focus();
  }
}

// Show stored values, except where the user has an unsaved one or is typing.
function syncDetail(view) {
  const draft = drafts.todos[view.id] || {};
  for (const name of [
    "text",
    "status",
    "priority",
    "scheduled",
    "due",
    "note",
    "blocked",
  ]) {
    const field = view[name];
    if (draft[name] === undefined && field === document.activeElement) continue;
    const stored = name === "note" ? "" : (view.todo[name] ?? "");
    let value = draft[name] === undefined ? stored : (draft[name] ?? "");
    if (value === "auto") value = field.type === "date" ? "" : value;
    if (field.value !== value) field.value = value;
    // After a reload only the draft knows which text it started from.
    if (name === "text")
      view.shownText = draft.text === undefined ? value : draft.base;
  }
  view.postpone.disabled = view.blocked.disabled = view.todo.status !== "open";
  syncDates(view);
}

function historyLine(event) {
  const values = [event.old_display, event.new_display].filter(
    (value) => value !== null,
  );
  const parts = [
    event.at_display,
    event.action,
    values.join(" → "),
    event.note_display,
  ];
  return el("li", { textContent: parts.filter(Boolean).join(" · ") });
}

function mentionLine(item) {
  let where = `#${item.entry_id}`;
  if (item.kind === "origin") where = `entry #${item.entry_id}`;
  if (item.kind === "todo") where = `todo ${item.todo_id} (${item.status})`;
  const head = `${item.created_display} · ${where}`;
  const open = () =>
    item.kind === "todo" ? openTodo(item.todo_id) : openEntry(item.entry_id);
  return el(
    "li",
    {},
    link(open, { textContent: head }),
    el("p", { className: "body", textContent: item.text_display }),
  );
}

function goneDetail(id) {
  const draft = drafts.todos[id];
  return el(
    "div",
    { className: "gone" },
    el("p", {
      textContent: `${id} is not available. Its entry may be in the trash.`,
    }),
    ...(draft?.text === undefined
      ? []
      : [el("p", { textContent: `Your unsaved text: ${draft.text}` })]),
    button(draft ? "Discard" : "Close", cancelTodo),
  );
}

function renderDetail(selected) {
  // The selection may have changed while this was loading.
  if (!selected || selected.id !== state.selected) {
    if (!state.selected) byId("detail").replaceChildren();
    return;
  }
  if (!selected.todo) {
    detail = null;
    byId("detail").replaceChildren(goneDetail(selected.id));
    return;
  }
  if (detail?.id !== selected.id) detail = buildDetail(selected.id);
  const view = detail;
  view.todo = selected.todo;
  syncDetail(view);
  view.entry.textContent = `#${selected.todo.entry_id} →`;
  view.entry.setAttribute("aria-label", `Show entry ${selected.todo.entry_id}`);
  view.entry.onclick = () => openEntry(selected.todo.entry_id);
  view.history.replaceChildren(...selected.history.map(historyLine));
  view.mentions.replaceChildren(...selected.mentions.map(mentionLine));
  if (!view.form.isConnected) byId("detail").replaceChildren(view.form);
}

// Returns whether nothing is left unsaved. With close, the form does not reopen.
export async function saveTodo({ close = false } = {}) {
  const view = detail;
  if (!view || view.busy) return false;
  const problem = (message) =>
    view.problem.replaceChildren(
      el("p", { className: "problem", textContent: message }),
    );
  if (incompleteDate(view)) {
    problem("A date is incomplete.");
    return false;
  }
  const { base, ...data } = drafts.todos[view.id] || {};
  if (!Object.keys(data).length) {
    if (close) closeDetail();
    return true;
  }
  if (data.text !== undefined) data.base_text = base;
  view.busy = view.fields.disabled = true;
  view.problem.replaceChildren();
  try {
    await api(`/todos/${view.id}`, { method: "PATCH", data });
    delete drafts.todos[view.id];
    storeDrafts();
    detail = null;
    notify(`Saved ${view.id}.`);
    if (close) closeDetail();
    await refresh();
    return true;
  } catch (error) {
    if (error.status === 409) await showTodoConflict(view, problem);
    else problem(error.message);
    return false;
  } finally {
    view.busy = view.fields.disabled = false;
    // Disabling dropped the focus; a saved todo has a rebuilt form.
    detail?.text.focus();
  }
}

async function showTodoConflict(view, problem) {
  try {
    const current = await api(`/todos/${view.id}`);
    drafts.todos[view.id].base = current.text;
    storeDrafts();
    problem(
      `This todo changed elsewhere. Current text: “${current.text_display}”. Save again to replace it.`,
    );
  } catch (error) {
    problem(error.message);
  }
}
