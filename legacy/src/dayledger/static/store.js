// View state and unsaved drafts.

import {
  byId,
  from,
  newText,
  notifyUntilDismissed,
  search,
  to,
} from "./dom.js";

export const PAGE_SIZE = 20;
const DRAFTS_KEY = "dayledger.drafts";
export const VIEW_KEY = "dayledger.view";
export const VIEWS = ["journal", "todos", "trash"];

export const state = {
  view: VIEWS.includes(sessionStorage.getItem(VIEW_KEY))
    ? sessionStorage.getItem(VIEW_KEY)
    : "journal",
  // Tag filters, shared by the journal and the todos.
  tags: [],
  notTags: [],
  untagged: false,
  // Set to show a single entry, reached from a todo.
  entryId: null,
  // "day", "week" or "month"; a null date follows today.
  period: null,
  date: null,
  limit: PAGE_SIZE,
  trashLimit: PAGE_SIZE,
  todoLimit: PAGE_SIZE,
  entries: [],
  hasMore: false,
  todos: [],
  selected: null,
  today: "",
  latest: 0,
};

export const tagFiltered = () =>
  Boolean(state.tags.length || state.notTags.length || state.untagged);

// Adds the search text and tag filters to an API query.
export function addMatch(params) {
  if (search.value) params.set("q", search.value);
  if (state.tags.length) params.set("tag", state.tags.join(","));
  if (state.notTags.length) params.set("not_tag", state.notTags.join(","));
  if (state.untagged) params.set("untagged", "true");
}

// The completion range applies to done todos only, so it goes with that status.
export function syncTodoFilters() {
  byId("due-date").hidden = !byId("due").value.startsWith("due_");
  const done = byId("status").value === "done";
  byId("completed-range").hidden = !done;
  if (!done) byId("completed-from").value = byId("completed-to").value = "";
}

// Replaces the todo filters other than search and tags.
export function setTodoFilters({ status, due = "", from = "", to = "" }) {
  byId("status").value = status;
  byId("priority").value = "";
  byId("due").value = due;
  byId("completed-from").value = from;
  byId("completed-to").value = to;
  syncTodoFilters();
}

// Whether a view has filters besides the search text; "open" todos count as one.
export function filtered(view) {
  if (view === "todos")
    return (
      tagFiltered() ||
      ["status", "priority", "due"].some((id) => byId(id).value)
    );
  return (
    tagFiltered() ||
    Boolean(from.value || to.value || state.period || state.entryId)
  );
}

// Whether a view shows less than it does by default.
export function narrowed(view) {
  if (search.value) return true;
  if (view !== "todos") return filtered(view);
  return (
    tagFiltered() ||
    byId("status").value !== "open" ||
    Boolean(byId("priority").value || byId("due").value)
  );
}

// Drafts belong to one journal, so they are loaded once the server has named it.
let journal = null;
export let drafts = { new: "", edits: {}, todos: {} };

const draftsKey = () => `${DRAFTS_KEY}.${journal}`;

function loadDrafts() {
  try {
    const saved = JSON.parse(sessionStorage.getItem(draftsKey()));
    return {
      new: saved?.new || "",
      edits: saved?.edits || {},
      todos: saved?.todos || {},
    };
  } catch {
    return { new: "", edits: {}, todos: {} };
  }
}

export function storeDrafts() {
  try {
    sessionStorage.setItem(draftsKey(), JSON.stringify(drafts));
  } catch {
    notifyUntilDismissed("This draft is too large to keep across a reload.");
  }
}

export function bindDrafts(id) {
  if (journal) return;
  journal = id;
  drafts = loadDrafts();
  newText.value = drafts.new;
  newText.readOnly = false;
}

export function setDraft(id, field, value) {
  const draft = drafts.todos[id] || {};
  if (value === undefined) delete draft[field];
  else draft[field] = value;
  if (field === "text" && value === undefined) delete draft.base;
  if (Object.keys(draft).length) drafts.todos[id] = draft;
  else delete drafts.todos[id];
  storeDrafts();
}
