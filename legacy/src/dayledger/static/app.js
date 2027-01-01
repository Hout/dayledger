// Entry point: export, backup, keyboard and event wiring.
//
// Stored text reaches the page through textContent and form values only.
// Dates and zones arrive formatted by the server.

import { api, send, takeToken, takeTokenFromAddress } from "./client.js";
import {
  byId,
  el,
  from,
  newText,
  notify,
  report,
  search,
  textAt,
  to,
} from "./dom.js";
import {
  addEntry,
  anchored,
  cancelEdit,
  closeUnchanged,
  editors,
  loadEntries,
  loadTrash,
  saveEdit,
} from "./journal.js";
import { follow } from "./live.js";
import {
  clearFilters,
  filtersChanged,
  loaders,
  refresh,
  searchEverything,
  searchSoon,
  showView,
  switchView,
} from "./nav.js";
import {
  choosePeriod,
  currentPeriod,
  loadPeriod,
  movePeriod,
} from "./overview.js";
import {
  PAGE_SIZE,
  drafts,
  state,
  storeDrafts,
  syncTodoFilters,
} from "./store.js";
import { bindTagRename } from "./tags.js";
import {
  cancelTodo,
  closeUnchangedTodo,
  detail,
  incompleteDate,
  loadTodos,
  saveTodo,
} from "./todos.js";

async function loadJournalView() {
  const period = await loadPeriod();
  const entries = await loadEntries(period.range);
  return () => {
    period.render();
    entries();
  };
}

Object.assign(loaders, {
  journal: loadJournalView,
  todos: loadTodos,
  trash: loadTrash,
});

async function exportMarkdown() {
  try {
    const blob = await (await send("/export")).blob();
    const url = URL.createObjectURL(blob);
    el("a", { href: url, download: "journal.md" }).click();
    // Revoking at once can cancel the download.
    setTimeout(() => URL.revokeObjectURL(url), 10000);
  } catch (error) {
    report(error);
  }
}

async function backup(event) {
  event.target.disabled = true;
  try {
    const { path } = await api("/backup", { method: "POST" });
    notify(`Backup written to ${path}`);
  } catch (error) {
    report(error);
  } finally {
    event.target.disabled = false;
  }
}

function moveSelection(step) {
  const cards = [...byId(`view-${state.view}`).querySelectorAll("[data-nav]")];
  if (!cards.length) return;
  const current = cards.indexOf(document.activeElement?.closest("[data-nav]"));
  const next =
    current < 0 ? 0 : Math.min(Math.max(current + step, 0), cards.length - 1);
  cards[next].focus();
}

function saveOrCancel(event) {
  const editing = event.target.closest?.("[data-edit]")?.dataset.edit;
  const inTodo = event.target.closest?.("[data-todo]");
  if ((event.metaKey || event.ctrlKey) && event.key === "Enter") {
    if (inTodo) saveTodo();
    else if (editing) saveEdit(editing);
    else if (event.target === newText) addEntry();
    else return;
  } else if (event.key === "Escape") {
    if (inTodo && !detail?.busy) cancelTodo();
    else if (editing && !editors.get(editing).busy) cancelEdit(editing);
    else if (event.target === search) {
      search.value = "";
      search.blur();
      filtersChanged();
    } else if (event.target === newText) newText.blur();
    else return;
  } else return;
  event.preventDefault();
}

function shortcut(event) {
  if (event.metaKey || event.ctrlKey || event.altKey) return;
  if (event.target.closest?.("input, textarea, select, [contenteditable]"))
    return;
  const actions = {
    n: () => {
      if (state.view !== "journal") switchView("journal");
      newText.focus();
    },
    "/": () => search.focus(),
    j: () => moveSelection(1),
    k: () => moveSelection(-1),
  };
  if (state.view === "journal") {
    Object.assign(actions, {
      "[": () => movePeriod("prev"),
      "]": () => movePeriod("next"),
      t: currentPeriod,
    });
  }
  if (!Object.hasOwn(actions, event.key)) return;
  event.preventDefault();
  actions[event.key]();
}

document.addEventListener("keydown", (event) => {
  if (event.isComposing || document.querySelector("dialog[open]")) return;
  saveOrCancel(event);
  if (!event.defaultPrevented) shortcut(event);
});

// The editor last worked in; a click outside it closes it.
let lastForm = null;
let press = null;
const leave = byId("leave");

document.addEventListener("focusin", (event) => {
  lastForm = event.target.closest?.("[data-edit], [data-todo]") ?? lastForm;
});

document.addEventListener(
  "pointerdown",
  (event) => {
    // Read before the press moves the focus to another editor.
    press = {
      target: event.target,
      x: event.clientX,
      y: event.clientY,
      form: lastForm,
    };
  },
  true,
);

function todoEditor(form) {
  const id = form.dataset.todo;
  return {
    form,
    // Its own row in the list belongs to the editor.
    row: byId("todos").querySelector(`[data-focus="row-${CSS.escape(id)}"]`)
      ?.parentElement,
    name: id,
    busy: detail.busy,
    changed: Boolean(drafts.todos[id]) || incompleteDate(detail),
    close: () => closeUnchangedTodo(id),
    save: () => saveTodo({ close: true }),
    discard: cancelTodo,
    focus: () => detail?.text.focus(),
  };
}

// The open editor in a form, if it is still on screen.
function editorAt(form) {
  if (!form?.isConnected || !form.getClientRects().length) return null;
  if (form.dataset.todo) return todoEditor(form);
  const id = form.dataset.edit;
  const draft = drafts.edits[id];
  return {
    form,
    name: `#${id}`,
    busy: editors.get(id).busy,
    changed: draft.text !== draft.original,
    close: () => closeUnchanged(id),
    save: () => saveEdit(id),
    discard: () => cancelEdit(id),
    focus: () => editors.get(id)?.textarea.focus(),
  };
}

function ask(name) {
  byId("leave-title").textContent = `Save changes to ${name}?`;
  // Esc leaves the value as it is, which must then mean keep editing.
  leave.returnValue = "";
  leave.showModal();
  return new Promise((resolve) =>
    leave.addEventListener("close", () => resolve(leave.returnValue), {
      once: true,
    }),
  );
}

// A click on text opens it for editing, and one outside an editor closes it.
// A drag is neither: it selects text.
async function pointed(event) {
  if (
    document.querySelector("dialog[open]") ||
    !event.detail ||
    event.shiftKey ||
    !press
  )
    return;
  if (Math.hypot(event.clientX - press.x, event.clientY - press.y) > 4) return;
  if (event.target.closest("#notice")) return;
  // Find the clicked text before closing anything moves it.
  const hit = textAt(event);
  let editor = editorAt(press.form);
  const own = [editor?.form, editor?.row];
  if (
    editor?.busy ||
    editor?.form.contains(press.target) ||
    own.some((node) => node?.contains(event.target))
  ) {
    editor = null;
  }
  if (!editor?.changed) {
    if (hit) {
      event.stopPropagation();
      anchored(hit.anchor, () => {
        editor?.close();
        hit.open();
      });
    } else if (editor) {
      // After the clicked control has done its own work.
      setTimeout(editor.close);
    }
    return;
  }
  event.preventDefault();
  event.stopPropagation();
  const answer = await ask(editor.name);
  if (answer === "discard") editor.discard();
  else if (answer !== "save" || !(await editor.save())) {
    editor.focus();
    return;
  }
  if (hit) anchored(hit.anchor, hit.open);
}

document.addEventListener("click", pointed, true);

byId("new").onsubmit = (event) => {
  event.preventDefault();
  addEntry();
};
newText.readOnly = true;
newText.oninput = () => {
  drafts.new = newText.value;
  storeDrafts();
};

search.oninput = searchSoon;

from.onchange = to.onchange = () => {
  state.entryId = state.period = state.date = null;
  filtersChanged();
};
byId("clear").onclick = clearFilters;
byId("search-all").onclick = searchEverything;
byId("more").onclick = () => {
  state.limit += PAGE_SIZE;
  refresh();
};
for (const tab of byId("tabs").children)
  tab.onclick = () => switchView(tab.dataset.view);
for (const id of ["priority", "due-date", "completed-from", "completed-to"])
  byId(id).onchange = filtersChanged;
for (const id of ["status", "due"]) {
  byId(id).onchange = () => {
    syncTodoFilters();
    filtersChanged();
  };
}
byId("more-todos").onclick = () => {
  state.todoLimit += PAGE_SIZE;
  refresh();
};
byId("more-trash").onclick = () => {
  state.trashLimit += PAGE_SIZE;
  refresh();
};
for (const choice of byId("period-choice").children)
  choice.onclick = () => choosePeriod(choice.dataset.period);
byId("prev-period").onclick = () => movePeriod("prev");
byId("next-period").onclick = () => movePeriod("next");
byId("this-period").onclick = currentPeriod;
byId("export").onclick = exportMarkdown;
byId("backup").onclick = backup;
bindTagRename();

byId("auth").onsubmit = (event) => {
  event.preventDefault();
  takeToken(byId("token").value);
  location.reload();
};

window.addEventListener("hashchange", () => {
  // A new token may mean another journal's server: start over with nothing in memory.
  if (takeTokenFromAddress()) location.reload();
});
window.addEventListener("focus", refresh);

byId("sidebar").open = !matchMedia("(max-width: 45rem)").matches;
takeTokenFromAddress();
// A reload may restore the selects but not what they show.
syncTodoFilters();
showView(state.view);
// Loads the view now, and again after every change by any process.
follow(refresh);
