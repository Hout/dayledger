import {
  createEditor,
  findTodo,
  latest,
  parseFilter,
  sameContent,
} from "/editor.js";

const $ = (id) => document.getElementById(id);
const DRAFT_DELAY = 800;
const FILTER_DELAY = 250;

// The token arrives in the address fragment; keep it for this tab only.
if (location.hash.startsWith("#token=")) {
  sessionStorage.setItem("token", location.hash.slice(7));
  history.replaceState(null, "", location.pathname);
}
const token = sessionStorage.getItem("token");

class ApiError extends Error {
  constructor(status, body) {
    const failure = body?.error ?? {};
    super(failure.message ?? `request failed (${status})`);
    this.status = status;
    this.code = failure.code ?? "";
    this.details = failure.details;
  }
}

async function api(method, path, body, headers = {}) {
  let response;
  try {
    response = await fetch("/api/v1" + path, {
      method,
      headers: {
        Authorization: "Bearer " + token,
        "Content-Type": "application/json",
        ...headers,
      },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  } catch {
    throw new ApiError(0, {
      error: { code: "offline", message: "cannot reach the server" },
    });
  }
  const data = await response.json().catch(() => null);
  if (!response.ok) throw new ApiError(response.status, data);
  return data;
}

const state = {
  date: "",
  base: "", // the text as last stored
  stamp: "",
  today: "", // the day the server calls today, from the stamp
  busy: false, // one save or sync at a time
  key: null, // { text, id } of a save whose answer may have been lost
  editor: null,
  todos: [],
};

// What undo and redo would do now; null where there is nothing.
const offered = { undo: null, redo: null };

const dirty = () =>
  state.editor !== null && !sameContent(state.editor.text(), state.base);

function say(text) {
  $("state").textContent = text;
}

function refresh() {
  $("save").disabled = !dirty() || state.busy;
  for (const direction of ["undo", "redo"])
    $(direction).disabled = !offered[direction] || state.busy;
  document.title = (dirty() ? "• " : "") + state.date + " · dayledger";
}

function clearBanner() {
  $("banner").hidden = true;
  $("banner").replaceChildren();
}

function showBanner(message, parts, actions) {
  const banner = $("banner");
  banner.replaceChildren();
  const p = document.createElement("p");
  p.textContent = message;
  banner.append(p);
  for (const part of parts) {
    const pre = document.createElement("pre");
    pre.textContent = part;
    banner.append(pre);
  }
  for (const [label, run] of actions) {
    const button = document.createElement("button");
    button.type = "button";
    button.textContent = label;
    button.addEventListener("click", () => {
      clearBanner();
      run();
    });
    banner.append(button);
  }
  banner.hidden = false;
  banner.querySelector("button")?.focus();
}

// exclusive runs one save or sync at a time and keeps the page honest about it.
async function exclusive(work) {
  if (state.busy) return false;
  state.busy = true;
  refresh();
  try {
    await work();
  } finally {
    state.busy = false;
    refresh();
  }
  return true;
}

let draftTimer = 0;
function typed() {
  refresh();
  clearTimeout(draftTimer);
  draftTimer = setTimeout(keepDraft, DRAFT_DELAY);
}

async function keepDraft() {
  try {
    await api("PUT", `/days/${state.date}/draft`, {
      // With nothing unsaved this drops a draft from before the last save.
      text: dirty() ? state.editor.text() : state.base,
      base: state.base,
    });
    return true;
  } catch {
    // A draft is a convenience; the next change tries again.
    return false;
  }
}

function conflictParts(details) {
  return (details ?? []).flatMap((c) => [
    `#${c.id} elsewhere:\n${c.theirs}`,
    `#${c.id} here:\n${c.mine}`,
  ]);
}

// sync reports whether the text is up to date with what is stored.
async function sync(extra = {}, recovered = false) {
  const mark = state.editor.begin();
  try {
    const answer = await api("POST", `/days/${state.date}/sync`, {
      text: mark.text,
      base: state.base,
      ...(recovered ? { recovered } : {}),
      ...extra,
    });
    state.editor.apply(mark, answer.text);
    state.base = answer.base;
    return true;
  } catch (error) {
    state.editor.end(mark);
    if (error.code === "conflict") {
      const ids = (error.details ?? []).map((c) => c.id);
      showBanner("Changed here and elsewhere:", conflictParts(error.details), [
        ["Keep mine", () => exclusive(() => sync({ mine: true }))],
        ["Take theirs", () => exclusive(() => sync({ take: ids }))],
      ]);
      return false;
    }
    say(error.message);
    return false;
  }
}

async function save(extra = {}) {
  const mark = state.editor.begin();
  if (mark.text === state.base) {
    state.editor.end(mark);
    return;
  }
  // A save that got no answer is sent again with its key, and stored once.
  if (!state.key || state.key.text !== mark.text || Object.keys(extra).length) {
    state.key = { text: mark.text, id: crypto.randomUUID() };
  }
  try {
    const answer = await api(
      "POST",
      `/days/${state.date}/save`,
      { text: mark.text, base: state.base, ...extra },
      { "Idempotency-Key": state.key.id },
    );
    state.key = null;
    state.editor.apply(mark, answer.text);
    state.base = answer.text;
    say((answer.messages ?? []).join(" · ") || "saved");
  } catch (error) {
    state.editor.end(mark);
    if (error.code === "confirm_delete") {
      const ids = error.details ?? [];
      showBanner(
        `Saving deletes ${ids.map((id) => "#" + id).join(", ")}. Delete?`,
        [],
        [
          ["Delete", () => exclusive(() => save({ delete: ids }))],
          ["Cancel", () => {}],
        ],
      );
    } else if (error.code === "conflict") {
      const ids = (error.details ?? []).map((c) => c.id);
      showBanner("Changed here and elsewhere:", conflictParts(error.details), [
        ["Keep mine", () => exclusive(() => save({ replace: true }))],
        ["Take theirs", () => exclusive(() => sync({ take: ids }))],
        ["Cancel", () => {}],
      ]);
    } else {
      say(error.message);
    }
  }
}

// showHistory says on the buttons what they would do. Requests can overlap, and
// only the answer to the newest counts: an older one would show a state from
// before the change that the newer one already saw.
const historyRequest = latest();
async function showHistory() {
  const current = historyRequest();
  const answer = await api("GET", "/history");
  if (!current()) return;
  Object.assign(offered, answer);
  for (const [direction, label] of [
    ["undo", "Undo"],
    ["redo", "Redo"],
  ]) {
    const action = offered[direction];
    const button = $(direction);
    button.title = action ? `${label}: ${describe(action)}` : "";
  }
  refresh();
}

function describe(action) {
  const names = [...action.entries.map((id) => "#" + id), ...action.todos];
  return `${action.label} (${names.join(", ")})`;
}

// step undoes or redoes a stored change. What is typed and not saved stays, and
// the change reaches the text the way any outside change does.
async function step(direction) {
  const shown = offered[direction];
  if (!shown) return;
  try {
    const answer = await api("POST", "/" + direction, { expected: shown.id });
    // A save sent again after this is a new save.
    state.key = null;
    clearBanner();
    const done = direction === "undo" ? "undid" : "redid";
    say(`${done}: ${describe(answer.action)}`);
  } catch (error) {
    say(error.message);
  }
  await showHistory().catch(() => {});
}

// The board lists the open todos; what is done with one shows in the day text
// through the same changes that every other command makes.
async function showBoard() {
  showHistory().catch(() => {});
  const view = await api("GET", "/board");
  const board = $("board");
  board.replaceChildren();
  state.todos = view.groups.flatMap((group) => group.todos);
  for (const group of view.groups) {
    if (group.todos.length === 0) continue;
    const heading = document.createElement("h2");
    heading.className = group.title;
    heading.textContent = group.title;
    const list = document.createElement("ul");
    for (const todo of group.todos) list.append(todoItem(todo));
    board.append(heading, list);
  }
  if (!board.hasChildNodes()) board.textContent = "Nothing open.";
}

function todoItem(todo) {
  const item = document.createElement("li");
  const text = document.createElement("button");
  text.type = "button";
  text.className = "open";
  text.textContent = todo.text || todo.id;
  text.title = "Edit in " + todo.local_date;
  text.addEventListener("click", () => openTodo(todo));
  const meta = document.createElement("span");
  meta.className = "meta";
  meta.textContent = [
    todo.id,
    todo.due && "due " + todo.due,
    todo.scheduled && "plan " + todo.scheduled,
    todo.blocked && "blocked: " + todo.blocked,
  ]
    .filter(Boolean)
    .join(" · ");
  const actions = document.createElement("span");
  actions.className = "actions";
  const expected = todo.scheduled ?? todo.due ?? "";
  for (const [label, title, change] of [
    ["✓", "Done", { status: "done" }],
    ["✗", "Cancel", { status: "cancelled" }],
    ["+1d", "Postpone one day", { postpone: { by: "1d" }, expected }],
    ["+1w", "Postpone one week", { postpone: { by: "1w" }, expected }],
  ]) {
    const button = document.createElement("button");
    button.type = "button";
    button.textContent = label;
    button.title = title;
    button.addEventListener("click", () => changeTodo(todo.id, change));
    actions.append(button);
  }
  item.append(text, meta, actions);
  return item;
}

// planLines lists a plan the way `plan` prints it.
function planLines(plan) {
  const lines = plan.loads.map(
    (l) =>
      `${l.day}  ${l.before}${l.limit ? "/" + l.limit : ""} -> ${l.after}${l.limit ? "/" + l.limit : ""}`,
  );
  const moves = plan.moves.map(
    (m) => `${m.id}  ${m.old} -> ${m.new}  ${m.text}`,
  );
  const stuck = plan.conflicts.map((c) => `${c.id}  due ${c.due}  ${c.text}`);
  const parts = [];
  if (lines.length) parts.push(lines.join("\n"));
  if (moves.length) parts.push("moves:\n" + moves.join("\n"));
  if (stuck.length)
    parts.push("no free workday up to the due date:\n" + stuck.join("\n"));
  return parts;
}

async function showPlan() {
  try {
    const plan = await api("POST", "/plan", {});
    if (plan.moves.length === 0) {
      showBanner("Nothing to move.", planLines(plan), [["Close", () => {}]]);
      return;
    }
    showBanner("Plan (dry run):", planLines(plan), [
      ["Apply", applyPlan],
      ["Close", () => {}],
    ]);
  } catch (error) {
    say(error.message);
  }
}

async function applyPlan() {
  try {
    const plan = await api("POST", "/plan", { apply: true });
    say(`planned: ${plan.moves.length} moved`);
  } catch (error) {
    say(error.message);
  }
  showBoard().catch(() => {});
}

async function makeBackup() {
  try {
    say("backup: " + (await api("POST", "/backup")).path);
  } catch (error) {
    say(error.message);
  }
}

// The filter field decides what the side pane shows: the open todos while it
// is empty, else the entries it finds. Matching is done by the server.
let filterTimer = 0;
let filterRun = 0;

function showResults(shown) {
  $("search").hidden = !shown;
  $("board").hidden = shown;
}

function filterChanged() {
  clearTimeout(filterTimer);
  filterTimer = setTimeout(runFilter, FILTER_DELAY);
}

async function runFilter() {
  clearTimeout(filterTimer);
  const run = ++filterRun;
  const filter = parseFilter($("filter").value);
  showResults(!filter.empty);
  if (filter.empty) return;
  const list = $("results");
  const count = $("count");
  if (filter.error) {
    list.replaceChildren();
    count.textContent = filter.error;
    return;
  }
  try {
    const found = await api("GET", "/entries?" + filter.params);
    if (run !== filterRun) return; // a newer filter is on its way
    list.replaceChildren();
    for (const entry of found.entries) list.append(resultItem(entry));
    const n = found.entries.length;
    count.textContent =
      n === 0
        ? "Nothing found."
        : found.more
          ? `newest ${n}`
          : `${n} ${n === 1 ? "entry" : "entries"}`;
  } catch (error) {
    if (run !== filterRun) return;
    list.replaceChildren();
    count.textContent = error.message;
  }
}

function clearFilter() {
  $("filter").value = "";
  runFilter();
}

function resultItem(entry) {
  const item = document.createElement("li");
  const meta = document.createElement("span");
  meta.className = "meta";
  meta.textContent = [
    `#${entry.id}`,
    entry.subject,
    entry.local_date,
    entry.created_at,
  ]
    .filter(Boolean)
    .join(" · ");
  const body = document.createElement("pre");
  body.textContent = entry.body;
  item.append(meta, body);
  if (!entry.deleted_at) {
    const open = document.createElement("button");
    open.type = "button";
    open.textContent = "Open day";
    open.addEventListener("click", () => show(entry.local_date));
    item.append(open);
  }
  if (entry.deleted_at) {
    const button = document.createElement("button");
    button.type = "button";
    button.textContent = "Restore";
    button.addEventListener("click", async () => {
      try {
        await api("POST", `/entries/${entry.id}/restore`);
        item.remove();
        say(`#${entry.id} restored`);
      } catch (error) {
        say(error.message);
      }
    });
    item.append(button);
  }
  return item;
}

async function changeTodo(id, change) {
  try {
    const answer = await api(
      "PATCH",
      "/todos/" + encodeURIComponent(id),
      change,
    );
    say(
      (answer.messages ?? []).join(" · ") ||
        `${id} ${change.status ?? "moved"}`,
    );
  } catch (error) {
    say(error.message);
  }
  showBoard().catch(() => {});
}

async function load() {
  await openDay(await api("GET", "/days/today"));
}

async function openDay(view) {
  state.date = view.date;
  state.today = view.stamp.split(".").pop();
  $("day").value = view.date;
  state.stamp = view.stamp;
  state.base = view.text;
  const draft = view.draft;
  if (!state.editor) {
    state.editor = createEditor($("editor"), {
      text: draft ? draft.text : view.text,
      onChange: typed,
      onSave: () => exclusive(() => save()),
      todos: () => state.todos,
    });
  } else {
    state.editor.open(draft ? draft.text : view.text, places.get(view.date));
  }
  $("title").textContent = view.date;
  showBoard().catch((error) => say(error.message));
  if (draft) {
    // The draft started from an older version: bring it up to date.
    state.base = draft.base;
    if (await sync({}, true)) say("draft restored");
  }
  refresh();
}

// follow long-polls for changes made elsewhere and syncs them in.
async function follow() {
  for (;;) {
    try {
      const { stamp } = await api(
        "GET",
        "/changes?since=" + encodeURIComponent(state.stamp),
      );
      if (stamp !== state.stamp) {
        const today = stamp.split(".").pop();
        const newDay = today !== state.today && state.date === state.today;
        state.stamp = stamp;
        showBoard().catch(() => {});
        if (!parseFilter($("filter").value).empty) runFilter();
        if (newDay && !dirty()) {
          await exclusive(() => turnTo("today"));
        } else {
          await waitIdle();
          await exclusive(() => sync());
        }
      }
    } catch {
      await new Promise((resolve) => setTimeout(resolve, 2000));
    }
  }
}

async function waitIdle() {
  while (state.busy) await new Promise((resolve) => setTimeout(resolve, 50));
}

// turnTo leaves the day for another; what is typed stays as a draft on the server.
async function turnTo(which) {
  const view = await api("GET", "/days/" + which);
  // The draft goes last, and again if more was typed meanwhile, so that nothing
  // typed while the other day was on its way is lost.
  let kept;
  do {
    clearTimeout(draftTimer);
    kept = state.editor.text();
    if (!(await keepDraft()) && dirty())
      throw new Error("cannot keep the unsaved text; save it first");
  } while (state.editor.text() !== kept);
  clearTimeout(draftTimer);
  places.set(state.date, state.editor.place());
  clearBanner();
  say("");
  await openDay(view);
}

const places = new Map(); // where the cursor was, by day
let turns = 0; // counts requests to go somewhere; the newest one wins

// show opens a day, once a running save or sync is done. It reports whether the
// day is shown, and not replaced by a newer request.
async function show(which) {
  const turn = ++turns;
  if (!which || !state.editor) return false;
  try {
    for (;;) {
      await waitIdle();
      if (turn !== turns) return false;
      if (which === state.date) break;
      if (await exclusive(() => turnTo(which))) break;
    }
  } catch (error) {
    say(error.message);
  }
  if (turn !== turns) return false;
  $("day").value = state.date;
  return which === state.date;
}

// focusText is for after a jump: an open question keeps the focus.
function focusText() {
  if ($("banner").hidden) state.editor.focus();
  else $("banner").querySelector("button")?.focus();
}

async function showToday() {
  // The stamp knows of midnight, also while an older day is shown.
  if (await show(state.stamp.split(".").pop())) focusText();
}

// openTodo puts the cursor in the line of a todo, in the text of its day.
async function openTodo(todo) {
  const turn = ++turns;
  await waitIdle();
  if (turn !== turns) return;
  const find = () =>
    findTodo(state.editor.text(), todo.id, todo.entry_id, todo.text);
  const messages = [];
  let found = find();
  if (found?.kind !== "line" && todo.local_date !== state.date) {
    if (!(await show(todo.local_date))) return;
    // What opening the day had to say, such as a restored draft.
    messages.push($("state").textContent);
    found = find();
  }
  if (found) state.editor.goTo(found.at, found.pad);
  focusText();
  messages.push(
    !found
      ? `${todo.id} is not in the text of ${todo.local_date}`
      : found.kind === "line"
        ? `${todo.local_date}: ${todo.id}`
        : `no TODO line for ${todo.id} here; this is its entry`,
  );
  say(messages.filter(Boolean).join(" · "));
}

$("day").addEventListener("change", () => show($("day").value));
$("today").addEventListener("click", showToday);
$("filter").addEventListener("input", filterChanged);
$("filter").addEventListener("keydown", (event) => {
  if (event.key === "Enter") {
    event.preventDefault();
    runFilter();
  } else if (event.key === "Escape") {
    event.preventDefault();
    clearFilter();
    state.editor?.focus();
  }
});
addEventListener("keydown", (event) => {
  const field = $("filter");
  // Find, as in the browser: ⌘F on a Mac, Ctrl+F elsewhere (Ctrl+F moves the
  // cursor right in text on a Mac, so it stays alone there).
  const mac = /mac|iphone|ipad/i.test(navigator.platform);
  const find = mac ? event.metaKey && !event.ctrlKey : event.ctrlKey;
  if (find && !event.altKey && event.key.toLowerCase() === "f") {
    event.preventDefault();
    field.focus();
    field.select();
    return;
  }
  const target = event.target;
  const typing =
    target instanceof HTMLInputElement ||
    target instanceof HTMLTextAreaElement ||
    target.isContentEditable;
  if (event.key === "/" && !typing && !event.metaKey && !event.ctrlKey) {
    event.preventDefault();
    field.focus();
    field.select();
  }
});
$("plan").addEventListener("click", showPlan);
$("backup").addEventListener("click", makeBackup);
$("undo").addEventListener("click", () => exclusive(() => step("undo")));
$("redo").addEventListener("click", () => exclusive(() => step("redo")));
$("save").addEventListener("click", () => exclusive(() => save()));
addEventListener("beforeunload", (event) => {
  if (state.editor && dirty()) event.preventDefault();
});

if (!token) {
  say("open the address that `dayledger serve` printed");
} else {
  exclusive(load).then(follow, (error) => say(error.message));
}
