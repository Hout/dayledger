// Switching views, filtering and refreshing.

import { api } from "./client.js";
import { button, byId, el, from, report, search, to } from "./dom.js";
import {
  PAGE_SIZE,
  VIEWS,
  VIEW_KEY,
  bindDrafts,
  filtered,
  narrowed,
  setTodoFilters,
  state,
} from "./store.js";

// Loaders by view name. Each fetches, then returns a function that renders.
export const loaders = {};

let searchTimer;
// The tags as last listed by the server.
let listed = [];

export async function refresh() {
  const request = ++state.latest;
  try {
    const [meta, tags, render] = await Promise.all([
      api("/meta"),
      api("/tags"),
      loaders[state.view](),
    ]);
    // A newer request has been made; its answer wins.
    if (request !== state.latest) return;
    byId("auth").hidden = true;
    bindDrafts(meta.journal);
    byId("today").textContent = `${meta.today_display} · ${meta.zone}`;
    state.today = meta.today;
    listed = tags.items;
    renderTags();
    render();
    paintSummary();
  } catch (error) {
    if (request === state.latest) report(error);
  }
}

export function showView(view) {
  state.view = view;
  sessionStorage.setItem(VIEW_KEY, view);
  for (const name of VIEWS) byId(`view-${name}`).hidden = name !== view;
  for (const tab of byId("tabs").children) {
    if (tab.dataset.view === view) tab.setAttribute("aria-current", "page");
    else tab.removeAttribute("aria-current");
  }
  byId("journal-filters").hidden = view !== "journal";
  byId("tag-filters").hidden = view === "trash";
  search.hidden = view === "trash";
  paintSummary();
}

export function switchView(view, query = "") {
  search.value = query;
  state.entryId = null;
  showView(view);
  return filtersChanged();
}

export function openEntry(id) {
  clearTimeout(searchTimer);
  state.period = state.date = null;
  search.value = from.value = to.value = "";
  state.entryId = id;
  showView("journal");
  refresh().then(() =>
    byId("entries").querySelector(`[data-id="${id}"]`)?.focus(),
  );
}

export function filtersChanged() {
  // A search still waiting to run belongs to the filters just replaced.
  clearTimeout(searchTimer);
  state.limit = state.todoLimit = PAGE_SIZE;
  paintSummary();
  return refresh();
}

// Drops the view's filters, but not the search text. Todos get the given status.
function dropFilters(status) {
  state.tags = [];
  state.notTags = [];
  state.untagged = false;
  if (state.view === "todos") {
    setTodoFilters({ status });
  } else {
    state.entryId = state.period = state.date = null;
    from.value = to.value = "";
  }
  renderTags();
  return filtersChanged();
}

export function clearFilters() {
  search.value = "";
  return dropFilters("open");
}

export function searchEverything() {
  search.focus();
  return dropFilters("");
}

// Names what narrows the list, so that it shows with the sidebar closed.
function paintSummary() {
  const view = state.view;
  byId("filter-summary").hidden = view === "trash" || !narrowed(view);
  byId("search-all").hidden = !(search.value && filtered(view));
  const parts = [
    ...(search.value ? [`“${search.value}”`] : []),
    ...(state.entryId && view === "journal"
      ? [`entry #${state.entryId}`]
      : [
          ...state.tags.map((tag) => `#${tag}`),
          ...state.notTags.map((tag) => `not #${tag}`),
          ...(state.untagged ? ["untagged"] : []),
        ]),
  ];
  const text = parts.join(" · ");
  // Unchanged text is left alone, so that it is not announced again.
  if (byId("filter-text").textContent !== text)
    byId("filter-text").textContent = text;
}

const without = (tags, tag) => tags.filter((other) => other !== tag);

// A tag is included, excluded or neither; "untagged" rules out included tags.
function pickTag(kind, tag) {
  if (kind === "untagged") {
    state.untagged = !state.untagged;
    if (state.untagged) state.tags = [];
  } else {
    const other = kind === "tags" ? "notTags" : "tags";
    const on = state[kind].includes(tag);
    state[kind] = on ? without(state[kind], tag) : [...state[kind], tag];
    state[other] = without(state[other], tag);
    if (!on && kind === "tags") state.untagged = false;
  }
  state.entryId = null;
  renderTags();
  filtersChanged();
}

function pickButton(key, pressed, onClick, props = {}) {
  return button("", onClick, {
    "data-pick": key,
    "aria-pressed": String(pressed),
    ...props,
  });
}

function tagRow({ tag, count }) {
  const include = pickButton(
    `tag:${tag}`,
    state.tags.includes(tag),
    () => pickTag("tags", tag),
    {
      className: "choose",
    },
  );
  include.append(
    el("span", { textContent: `#${tag}` }),
    el("span", { textContent: count }),
  );
  const exclude = pickButton(
    `not:${tag}`,
    state.notTags.includes(tag),
    () => pickTag("notTags", tag),
    {
      className: "exclude",
      title: `Exclude #${tag}`,
      "aria-label": `Exclude #${tag}`,
    },
  );
  exclude.textContent = "−";
  return el("li", {}, include, exclude);
}

export function renderTags() {
  const focused = document.activeElement?.dataset?.pick;
  const untagged = pickButton(
    "untagged",
    state.untagged,
    () => pickTag("untagged"),
    { className: "choose" },
  );
  untagged.textContent = "Untagged";
  // A chosen tag stays listed, so that it can be let go of.
  const names = new Set(listed.map((item) => item.tag));
  const gone = [...state.tags, ...state.notTags].filter(
    (tag) => !names.has(tag),
  );
  const rows = [...listed, ...gone.map((tag) => ({ tag, count: 0 }))];
  byId("tags").replaceChildren(el("li", {}, untagged), ...rows.map(tagRow));
  if (focused)
    byId("tags")
      .querySelector(`[data-pick="${CSS.escape(focused)}"]`)
      ?.focus();
  const rename = byId("rename-tag");
  const [only] = state.tags;
  rename.hidden = state.tags.length !== 1;
  rename.textContent = only ? `Rename #${only}…` : "";
}

// Waits for a pause in typing.
export function searchSoon() {
  clearTimeout(searchTimer);
  searchTimer = setTimeout(() => {
    state.entryId = null;
    filtersChanged();
  }, 250);
}
