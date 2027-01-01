// A day text is a header and entries; each entry starts at a "## " line. The
// server keeps entries in time order, which can move the one just typed.

const isHeader = (line) => /^#{1,2} /.test(line);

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

const idOf = (block) =>
  /^## .*#(\d+)\s*$/m.exec(block.split("\n")[0])?.[1] ?? null;
const keyOf = (block) => block.split("\n")[0].replace(/\s*#\d+\s*$/, "");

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
