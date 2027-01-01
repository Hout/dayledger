// The period bar (day, week and month filters) and the overviews of a period.
//
// All date arithmetic and labels come from the server.

import { api } from "./client.js";
import { button, byId, el, from, link, to } from "./dom.js";
import { filtersChanged } from "./nav.js";
import { addMatch, state } from "./store.js";
import { openPlan } from "./plan.js";
import {
  markButton,
  showCompleted,
  showOverdue,
  showSlipped,
  todoLink,
} from "./todos.js";

const WEEKDAYS = ["Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"];

// The overview on screen; the arrows move from it.
let shown = null;

// Fetches the chosen period. Returns its dates, and a function that shows them.
export async function loadPeriod() {
  if (!state.period || state.entryId)
    return { range: null, render: () => show(null) };
  const params = new URLSearchParams({ period: state.period });
  if (state.date) params.set("date", state.date);
  addMatch(params);
  const overview = await api(`/overview?${params}`);
  return {
    range: { from: overview.start, to: overview.end },
    render() {
      // A period holding today keeps following it.
      if (overview.current) state.date = null;
      from.value = overview.start;
      to.value = overview.end;
      show(overview);
    },
  };
}

function show(overview) {
  paintBar(overview);
  renderOverview(overview);
}

function paintBar(overview) {
  shown = overview;
  const custom = !state.period && Boolean(from.value || to.value);
  for (const choice of byId("period-choice").children) {
    const pressed = !custom && choice.dataset.period === (state.period || "");
    choice.setAttribute("aria-pressed", String(pressed));
  }
  byId("period-nav").hidden = !overview;
  byId("period-custom").hidden = !custom;
  if (!overview) return;
  byId("period-label").textContent = overview.label;
  byId("prev-period").disabled = !overview.prev;
  byId("next-period").disabled = !overview.next;
  byId("this-period").disabled = overview.current;
}

export function choosePeriod(period) {
  state.period = period || null;
  state.entryId = null;
  if (!period) state.date = null;
  from.value = to.value = "";
  show(null);
  return filtersChanged();
}

export function movePeriod(direction) {
  const date = shown?.period === state.period ? shown?.[direction] : null;
  if (!date) return;
  state.date = date;
  filtersChanged();
}

export function currentPeriod() {
  if (!state.period) return;
  state.date = null;
  filtersChanged();
}

// Opens one day or week from an overview. Its control goes away, so move the focus.
function goTo(period, date) {
  state.period = period;
  state.date = date;
  byId("period-choice").querySelector(`[data-period="${period}"]`).focus();
  show(null);
  filtersChanged();
}

const count = (number, one, many = `${one}s`) =>
  `${number} ${number === 1 ? one : many}`;
const openTodos = (day) => day.todos.filter((todo) => todo.status === "open");
const isLate = (todo) =>
  todo.status === "open" && todo.due !== null && todo.due < state.today;
const isSlipped = (todo) =>
  todo.status === "open" &&
  todo.scheduled !== null &&
  todo.scheduled < state.today;
const isFull = (day) =>
  day.load !== null && day.limit !== null && day.load > day.limit;
// Open todos on a day against the workday limit; past days and days off have none.
const loadText = (day) =>
  day.load !== null && day.limit !== null ? `${day.load}/${day.limit}` : "";

// Late todos may predate the period, so a period holding today counts them all.
function totalsLine({ current, start, end, totals }) {
  const {
    entries,
    planned,
    planned_open: open,
    completed,
    overdue,
    slipped,
  } = totals;
  const parts = [
    count(entries, "entry", "entries"),
    `${count(planned, "todo")} planned, ${open} open`,
  ];
  const line = el("p", { className: "totals", textContent: parts.join(" · ") });
  const done = `${completed} completed`;
  const props = {
    className: "link",
    textContent: done,
    "data-focus": "overview-completed",
  };
  line.append(
    " · ",
    completed ? link(() => showCompleted(start, end), props) : done,
  );
  if (current && overdue) {
    const props = {
      className: "link late",
      textContent: `${overdue} overdue`,
      "data-focus": "overview-overdue",
    };
    line.append(" · ", link(showOverdue, props));
  }
  if (current && slipped) {
    const props = {
      className: "link late",
      textContent: `${slipped} slipped`,
      "data-focus": "overview-slipped",
    };
    line.append(" · ", link(showSlipped, props));
  }
  return line;
}

function planActions() {
  return el(
    "p",
    { className: "plan-actions" },
    button("Reschedule…", () => openPlan(false), {
      "data-focus": "overview-plan",
    }),
    " ",
    button("Move unfinished…", () => openPlan(true), {
      "data-focus": "overview-unfinished",
    }),
  );
}

function dayButton(day, text) {
  const facts = [
    day.label,
    count(day.entries, "entry", "entries"),
    `${count(day.todos.length, "todo")} planned`,
  ];
  if (loadText(day)) facts.push(`load ${loadText(day)}`);
  if (day.todos.some(isLate)) facts.push("overdue");
  return button(text, () => goTo("day", day.date), {
    className: "day",
    "aria-label": facts.join(", "),
    "data-focus": `overview-day-${day.date}`,
    ...(day.date === state.today ? { "aria-current": "date" } : {}),
  });
}

// What is pressing about a todo listed on the given day.
function flag(todo, date) {
  if (isLate(todo)) return "overdue";
  if (isSlipped(todo)) return "slipped";
  return todo.status === "open" && todo.due === date ? "deadline" : "";
}

function plannedTodo(todo, date) {
  const open = todoLink(todo, {
    textContent: todo.text_display,
    "data-focus": `overview-open-${todo.id}`,
  });
  const text = el("span", {}, todo.priority === "high" ? "! " : "", open);
  const mark = flag(todo, date);
  if (mark)
    text.append(el("span", { className: "late", textContent: ` ${mark}` }));
  return el(
    "li",
    {},
    markButton(todo, { "data-focus": `overview-toggle-${todo.id}` }),
    text,
  );
}

function weekStrip(days) {
  const columns = days.map((day) =>
    el(
      "li",
      { className: day.date === state.today ? "today" : "" },
      dayButton(day, day.short_display),
      el(
        "p",
        { className: "meta" },
        day.entries ? count(day.entries, "entry", "entries") : "–",
        loadText(day)
          ? el("span", {
              className: isFull(day) ? "late" : "",
              textContent: ` · ${loadText(day)}`,
            })
          : "",
      ),
      el("ul", {}, ...day.todos.map((todo) => plannedTodo(todo, day.date))),
    ),
  );
  return el("ol", { className: "week" }, ...columns);
}

function dayList(day) {
  const load = loadText(day)
    ? [
        el("p", {
          className: isFull(day) ? "late" : "hint",
          textContent: `Load ${loadText(day)}`,
        }),
      ]
    : [];
  if (!day.todos.length) return load;
  const todos = day.todos.map((todo) => plannedTodo(todo, day.date));
  return [
    ...load,
    el("h2", { textContent: "Planned" }),
    el("ul", { className: "todos" }, ...todos),
  ];
}

function monthCell(day) {
  if (!day) return el("td");
  const open = openTodos(day);
  const marks = el("span", { className: "counts" });
  if (day.entries) marks.append(el("span", { textContent: `▪${day.entries}` }));
  if (open.length) {
    const late = open.some(isLate);
    marks.append(
      el("span", {
        className: late ? "late" : "",
        textContent: `☐${open.length}${late ? "!" : ""}`,
      }),
    );
  }
  if (isFull(day))
    marks.append(el("span", { className: "late", textContent: loadText(day) }));
  const cell = dayButton(day, "");
  cell.append(el("span", { textContent: day.number }), marks);
  return el("td", { className: day.date === state.today ? "today" : "" }, cell);
}

function weekRow(cells) {
  const { week, date } = cells.find(Boolean);
  const choose = button(`W${week}`, () => goTo("week", date), {
    "aria-label": `W${week}, show week ${week}`,
    "data-focus": `overview-week-${week}`,
  });
  return el(
    "tr",
    {},
    el("th", { scope: "row" }, choose),
    ...cells.map(monthCell),
  );
}

function monthGrid(days) {
  const cells = [...Array(days[0].weekday).fill(null), ...days];
  while (cells.length % 7) cells.push(null);
  const rows = [];
  for (let start = 0; start < cells.length; start += 7)
    rows.push(weekRow(cells.slice(start, start + 7)));
  const heads = ["Week", ...WEEKDAYS].map((name) =>
    el("th", { scope: "col", textContent: name }),
  );
  return el(
    "table",
    { className: "month" },
    el("thead", {}, el("tr", {}, ...heads)),
    el("tbody", {}, ...rows),
  );
}

// What is planned in the period; the entries below show what was written.
function renderOverview(overview) {
  const node = byId("overview");
  const focused = node.contains(document.activeElement)
    ? document.activeElement.dataset.focus
    : null;
  if (!overview) {
    node.replaceChildren();
    return;
  }
  const parts = [totalsLine(overview)];
  if (overview.current) parts.push(planActions());
  if (overview.period === "day") parts.push(...dayList(overview.days[0]));
  else if (overview.period === "week") parts.push(weekStrip(overview.days));
  else {
    parts.push(monthGrid(overview.days));
    parts.push(
      el("p", {
        className: "hint",
        textContent:
          "▪ entries · ☐ open todos planned · ! overdue · 7/5 over the workday limit",
      }),
    );
  }
  node.replaceChildren(...parts);
  if (focused)
    node.querySelector(`[data-focus="${CSS.escape(focused)}"]`)?.focus();
}
