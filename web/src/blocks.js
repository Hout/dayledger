// A day text has a date heading, "## Subject" headings and entries; each starts
// a block. An entry is "## HH:MM #ID", or "### HH:MM #ID" under a subject
// heading. The server keeps entries in time order and in groups, which can move
// the one just typed.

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
  const block =
    (where.id !== null && all.find((r) => idOf(r.header) === where.id)) ||
    all.find((r) => idOf(r.header) === null && keyOf(r.header) === where.key) ||
    all.find((r) => keyOf(r.header) === where.key);
  if (!block) return null;
  if (where.atEnd) return block.start + block.header.length;
  const lines = text.slice(block.start, block.end).split("\n");
  const line = Math.min(where.line, lines.length - 1);
  const before = lines.slice(0, line).reduce((n, l) => n + l.length + 1, 0);
  return block.start + before + Math.min(where.col, lines[line].length);
}

// sameContent is true when two texts hold the same blocks, in any order.
export function sameContent(a, b) {
  if (a === b) return true;
  const x = blocksOf(a).sort();
  const y = blocksOf(b).sort();
  return x.length === y.length && x.every((block, i) => block === y[i]);
}

// arrange gives the stored text with its blocks in the order of mine, so that a
// change from the stored text lands without moving what is being typed.
// Blocks that are new in the stored text keep their place after the block that
// came before them there.
export function arrange(mine, stored) {
  const wanted = blocksOf(mine);
  const have = blocksOf(stored);
  const taken = new Array(have.length).fill(false);
  const match = wanted.map((block) => {
    const id = idOf(block);
    let at =
      id === null
        ? -1
        : have.findIndex((other, i) => !taken[i] && idOf(other) === id);
    if (at < 0 && id === null)
      at = have.findIndex(
        (other, i) => !taken[i] && keyOf(other) === keyOf(block),
      );
    if (at >= 0) taken[at] = true;
    return at;
  });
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
