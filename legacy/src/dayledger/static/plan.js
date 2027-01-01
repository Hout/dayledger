// The reschedule dialog: preview the moves, pin todos, apply.

import { api } from "./client.js";
import { byId, el, notify } from "./dom.js";
import { refresh } from "./nav.js";
import { drafts, setDraft } from "./store.js";

const dialog = byId("plan");
const body = byId("plan-body");
const summary = byId("plan-summary");
const submit = byId("plan-apply");

let unfinished = false;
// ID to shown text of the todos the user pinned.
let kept = new Map();
let preview = null;
let latest = 0;

const query = () => ({
  ...(unfinished ? { unfinished: "true" } : {}),
  ...(kept.size ? { keep: [...kept.keys()].join(",") } : {}),
});

function keepBox(id, text, label) {
  const box = el("input", {
    type: "checkbox",
    checked: kept.has(id),
    "data-keep": id,
  });
  box.onchange = () => {
    if (box.checked) kept.set(id, text);
    else kept.delete(id);
    load();
  };
  return el(
    "li",
    {},
    el("label", {}, box, " Keep ", el("span", { textContent: label })),
  );
}

function section(title, items) {
  return items.length
    ? [el("h3", { textContent: title }), el("ul", {}, ...items)]
    : [];
}

function render() {
  const focused = document.activeElement?.dataset?.keep;
  const { days, moves, conflicts } = preview;
  const load = days.map(({ label, before, after, limit }) => {
    const of = limit ? `/${limit}` : "";
    return el("li", {
      textContent: `${label}: ${before}${of} → ${after}${of}`,
    });
  });
  const moving = moves.map((move) =>
    keepBox(
      move.id,
      move.text_display,
      `${move.text_display}: ${move.old_display} → ${move.new_display}`,
    ),
  );
  const pinned = [...kept].map(([id, text]) => keepBox(id, text, text));
  const stuck = conflicts.map((todo) =>
    el("li", {
      textContent: `${todo.text_display} (due ${todo.due_display ?? "–"})`,
    }),
  );
  body.replaceChildren(
    ...section("Load", load),
    ...section("Moves", moving),
    ...section("Kept", pinned),
    ...section("No free workday before the due date", stuck),
  );
  summary.textContent = moves.length ? "" : "Nothing to move.";
  submit.disabled = !moves.length;
  if (focused)
    body.querySelector(`[data-keep="${CSS.escape(focused)}"]`)?.focus();
}

async function load(message) {
  const request = ++latest;
  preview = null;
  submit.disabled = true;
  try {
    const found = await api(`/plan?${new URLSearchParams(query())}`);
    if (request !== latest) return;
    preview = found;
    render();
    if (message) summary.textContent = message;
  } catch (error) {
    if (request === latest) summary.textContent = error.message;
  }
}

async function apply() {
  if (submit.disabled || !preview) return;
  submit.disabled = true;
  try {
    const done = await api("/plan", {
      method: "POST",
      data: { ...query(), version: preview.version },
    });
    dialog.close();
    // An unsaved planned day would undo the move on the next save.
    for (const { id } of done.moves)
      if (drafts.todos[id]) setDraft(id, "scheduled", undefined);
    notify(
      `Rescheduled ${done.moves.length} ${done.moves.length === 1 ? "todo" : "todos"}.`,
    );
    await refresh();
  } catch (error) {
    if (error.status === 409)
      await load("The todos changed. Check the new preview.");
    else {
      summary.textContent = error.message;
      submit.disabled = false;
    }
  }
}

export function openPlan(leftovers) {
  unfinished = leftovers;
  kept = new Map();
  body.replaceChildren();
  summary.textContent = "";
  byId("plan-title").textContent = leftovers
    ? "Move unfinished todos"
    : "Reschedule full days";
  dialog.showModal();
  load();
}

byId("plan-cancel").onclick = () => dialog.close();
byId("plan-form").onsubmit = (event) => {
  event.preventDefault();
  apply();
};
