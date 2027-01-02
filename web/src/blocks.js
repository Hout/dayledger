// A day text has a date heading, "## Subject" headings and entries; each starts
// a block. An entry is "## HH:MM #ID", or "### HH:MM #ID" under a subject
// heading. The server keeps entries in time order and in groups, which can move
// the one just typed.

import { TAG_WORD } from "./tags.js";

const isHeader = (line) => /^(#{1,2} |### \d{1,2}:\d{2})/.test(line);

export function blocksOf(text) {
  const lines = text.replace(/\n$/, "").split("\n");
  const blocks = [];
  for (const line of lines) {
    if (blocks.length === 0 || isHeader(line)) blocks.push([]);
    blocks[blocks.length - 1].push(line);
  }
  return blocks.map((block) => {
    while (block.length > 1 && block[block.length - 1] === "") block.pop();
    return block.join("\n");
  });
}

// contextsOf is, for each block of blocksOf, where it stands: its day and, for
// a "###" entry, the subject heading above it. The same block in another place
// is another change.
export function contextsOf(text) {
  const contexts = [];
  let day = "";
  let subject = "";
  let first = true;
  for (const line of text.replace(/\n$/, "").split("\n")) {
    if (!first && !isHeader(line)) continue;
    first = false;
    if (/^# /.test(line)) {
      day = line;
      subject = "";
    } else if (subjectOfLine(line) !== null) {
      subject = line;
    } else if (/^## /.test(line)) {
      subject = "";
    }
    contexts.push(/^### /.test(line) ? `${day}\n${subject}` : `${day}\n`);
  }
  return contexts;
}

const ENTRY = /^#{2,3} (\d{1,2}:\d{2})(?: #(\d+))?[ \t]*$/;
const firstLine = (block) => block.split("\n")[0];

const idOf = (block) => ENTRY.exec(firstLine(block))?.[2] ?? null;
// The key of a header is what stays when the server numbers an entry and puts
// it at its place: the time, without the ID and the level.
const keyOf = (block) =>
  firstLine(block)
    .replace(/^#{2,3} (\d{1,2}:\d{2}) #\d+(?=\s|$)/, "## $1")
    .replace(/^### (\d{1,2}:\d{2})/, "## $1")
    .trimEnd();

// subjectOfLine is the subject a "## Subject" heading names, and null for any
// other line. A "#" or a time after "## " is no subject: the server calls such
// a line a damaged header.
export function subjectOfLine(line) {
  const found = /^## +(\S.*?)[ \t]*$/.exec(line);
  if (!found || /^(#|\d{1,2}:\d{2})/.test(found[1])) return null;
  return found[1];
}

// ranges are the blocks of a text with where they start and end.
function ranges(text) {
  const out = [];
  let at = 0;
  for (const line of text.split("\n")) {
    if (isHeader(line)) out.push({ start: at, header: line });
    at += line.length + 1;
  }
  out.forEach((r, i) => (r.end = i + 1 < out.length ? out[i + 1].start : at));
  return out;
}

// locate says where a position is in a text: in which block, and where in it.
// Blocks move when the server groups them; this finds the place again.
export function locate(text, pos) {
  const block = ranges(text).find((r) => pos >= r.start && pos < r.end);
  if (!block) return null;
  const before = text.slice(block.start, pos).split("\n");
  const line = before.length - 1;
  const col = before[line].length;
  return {
    id: idOf(block.header),
    key: keyOf(block.header),
    line,
    col,
    atEnd: line === 0 && col === block.header.length,
  };
}

// sameBlock says whether a located place is in the block at `pos` of a text.
export function sameBlock(where, text, pos) {
  const now = locate(text, pos);
  if (!now) return false;
  return where.id !== null ? now.id === where.id : now.key === where.key;
}

// resolve is the position of a located place in a text, or null if its block is
// gone. A block is found by its ID, or else by its header without the ID, since
// an entry typed without one gets its ID when it is saved.
export function resolve(text, where) {
  const all = ranges(text);
  // A place that had an ID is found by it alone: another entry at the same
  // time is not the same entry.
  const block =
    where.id !== null
      ? all.find((r) => idOf(r.header) === where.id)
      : all.find(
          (r) => idOf(r.header) === null && keyOf(r.header) === where.key,
        ) || all.find((r) => keyOf(r.header) === where.key);
  if (!block) return null;
  if (where.atEnd) return block.start + block.header.length;
  const lines = text.slice(block.start, block.end).split("\n");
  const line = Math.min(where.line, lines.length - 1);
  const before = lines.slice(0, line).reduce((n, l) => n + l.length + 1, 0);
  return block.start + before + Math.min(where.col, lines[line].length);
}

const BULLET = String.raw`^(?:\s*[-*]\s*)?`;
const FIELD = /^(?:due|plan|prio|priority):\S+$/i;

// textEnd is where the text of a todo ends in what follows its marker, and
// whether a space must follow a cursor there. Fields are the words at the end
// that are due:, plan: or prio: values, mixed with tags; the text ends before
// the first of them. `known` is the text as the todo has it: it settles what
// is text and what is not, when the line starts with it.
function textEnd(rest, known) {
  const lead = rest.length - rest.trimStart().length;
  const words = [...rest.matchAll(/\S+/g)];
  let first = -1;
  for (let i = words.length - 1; i >= 0; i--) {
    if (FIELD.test(words[i][0])) first = i;
    else if (!TAG_WORD.test(words[i][0])) break;
  }
  let found = { end: rest.length };
  if (first === 0) found = { end: Math.min(lead, 1), pad: true };
  else if (first > 0) {
    const before = words[first - 1];
    found = { end: before.index + before[0].length };
  }
  // The known text is a lower bound: words typed after it are text too.
  if (known && rest.startsWith(known, lead)) {
    const end = lead + known.length;
    if ((end === rest.length || /\s/.test(rest[end])) && end >= found.end)
      return { end };
  }
  return found;
}

// findTodo is where to edit a todo in a text, or null. Its entry comes first.
//   kind "line"    the end of the todo's text, before the due:, plan: and prio:
//                  tokens: typed after them, they would turn into text
//   kind "closed"  no TODO line, but a closing line in its entry
//   kind "entry"   neither: the end of the entry's header
//   `known`        the todo's own text, if it is known (optional)
//   `pad`          true when a space must follow the cursor, so that what is
//                  typed does not run into a field
export function findTodo(text, id, entryID, known = "") {
  const home = ranges(text).find((r) => idOf(r.header) === String(entryID));
  const todo = new RegExp(BULLET + `TODO\\[${id}\\]:(?=\\s|$)`, "i");
  const closed = new RegExp(
    BULLET + `(?:DONE|CLOSE|CANCELLED|CANCEL)\\[${id}\\]\\s*(?::|$)`,
    "i",
  );
  const scan = (range, pattern) => {
    let start = range.start;
    for (const line of text.slice(range.start, range.end).split("\n")) {
      const found = pattern.exec(line);
      if (found) return { start, line, marker: found[0].length };
      start += line.length + 1;
    }
    return null;
  };
  const all = { start: 0, end: text.length };
  const at = (home && scan(home, todo)) || scan(all, todo);
  if (at) {
    const { end, pad } = textEnd(at.line.slice(at.marker), known);
    return { kind: "line", at: at.start + at.marker + end, pad: pad === true };
  }
  if (!home) return null;
  const end = scan(home, closed);
  if (end) return { kind: "closed", at: end.start + end.line.length };
  return { kind: "entry", at: home.start + home.header.length };
}

// sameContent is true when two texts hold the same blocks, in any order.
export function sameContent(a, b) {
  if (a === b) return true;
  const keys = (text) => {
    const contexts = contextsOf(text);
    return blocksOf(text)
      .map((block, i) => block + "\u0000" + contexts[i])
      .sort();
  };
  const x = keys(a);
  const y = keys(b);
  return x.length === y.length && x.every((block, i) => block === y[i]);
}

// arrange gives the stored text with its blocks in the order of mine, so that a
// change from the stored text lands without moving what is being typed.
// Blocks that are new in the stored text keep their place after the block that
// came before them there.
export function arrange(mine, stored) {
  const wanted = blocksOf(mine);
  const have = blocksOf(stored);
  const placed = contextsOf(mine);
  const kept = contextsOf(stored);
  const taken = new Array(have.length).fill(false);
  const match = wanted.map((block, w) => {
    const id = idOf(block);
    let at =
      id === null
        ? -1
        : have.findIndex((other, i) => !taken[i] && idOf(other) === id);
    if (at < 0 && id === null)
      at = have.findIndex(
        (other, i) =>
          !taken[i] && keyOf(other) === keyOf(block) && kept[i] === placed[w],
      );
    if (at >= 0) taken[at] = true;
    return at;
  });
  // The server decides which subject an entry is under; where it differs from
  // mine, its text is the one to show.
  if (match.some((at, w) => at >= 0 && kept[at] !== placed[w])) return stored;
  const order = match.filter((at) => at >= 0);
  if (
    order.every((at, i) => i === 0 || order[i - 1] < at) &&
    match.every((at) => at >= 0)
  ) {
    return stored;
  }
  const out = wanted.map((block, i) => ({
    text: match[i] >= 0 ? have[match[i]] : block,
    from: match[i],
  }));
  have.forEach((block, i) => {
    if (taken[i]) return;
    let after = i - 1;
    while (after >= 0 && !taken[after]) after--;
    const position =
      after < 0 ? 0 : out.findIndex((item) => item.from === after) + 1;
    out.splice(position, 0, { text: block, from: -1 });
  });
  return out.map((item) => item.text).join("\n\n") + "\n";
}
