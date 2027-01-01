// diffChanges gives the changes that turn text a into text b, as CodeMirror
// change specs over a: a line diff, then the characters of lines that differ.
export function diffChanges(a, b) {
  if (a === b) return [];
  const x = a.split("\n");
  const y = b.split("\n");
  const offsets = [0];
  for (const line of x)
    offsets.push(offsets[offsets.length - 1] + line.length + 1);

  let head = 0;
  while (head < x.length && head < y.length && x[head] === y[head]) head++;
  let tail = 0;
  while (
    tail < x.length - head &&
    tail < y.length - head &&
    x[x.length - 1 - tail] === y[y.length - 1 - tail]
  )
    tail++;

  const changes = [];
  for (const [from, to, lines] of hunks(
    x.slice(head, x.length - tail),
    y.slice(head, y.length - tail),
  )) {
    changes.push(...hunkChanges(x, offsets, head + from, head + to, lines));
  }
  return changes;
}

// hunks walks the lines that differ by their longest common subsequence and
// returns [from, to, newLines] for every stretch of x that is replaced.
function hunks(x, y) {
  const n = x.length;
  const m = y.length;
  if (n * m > 4_000_000) return [[0, n, y]];
  const lcs = Array.from({ length: n + 1 }, () => new Uint32Array(m + 1));
  for (let i = n - 1; i >= 0; i--) {
    for (let j = m - 1; j >= 0; j--) {
      lcs[i][j] =
        x[i] === y[j]
          ? lcs[i + 1][j + 1] + 1
          : Math.max(lcs[i + 1][j], lcs[i][j + 1]);
    }
  }
  const out = [];
  let i = 0;
  let j = 0;
  let open = null;
  const close = () => {
    if (open) out.push(open);
    open = null;
  };
  while (i < n || j < m) {
    if (i < n && j < m && x[i] === y[j]) {
      close();
      i++;
      j++;
      continue;
    }
    open ??= [i, i, []];
    if (j < m && (i === n || lcs[i][j + 1] >= lcs[i + 1][j])) {
      open[2].push(y[j++]);
    } else {
      open[1] = ++i;
    }
  }
  close();
  return out;
}

// hunkChanges turns lines [from, to) of x becoming `lines` into changes. The same
// number of lines change one by one, so typing around them keeps its place.
function hunkChanges(x, offsets, from, to, lines) {
  const start = offsets[from];
  const end = to > from ? offsets[to] - 1 : start;
  if (to - from === lines.length && lines.length > 0) {
    const out = [];
    for (let k = 0; k < lines.length; k++) {
      const old = x[from + k];
      if (old === lines[k]) continue;
      out.push(...characters(offsets[from + k], old, lines[k]));
    }
    return out;
  }
  if (to === from) {
    // Only inserted: the lines go before line `from`.
    const at = from < x.length ? offsets[from] : offsets[x.length] - 1;
    const insert =
      from < x.length ? lines.join("\n") + "\n" : "\n" + lines.join("\n");
    return [{ from: at, insert }];
  }
  if (lines.length === 0) {
    // Only removed: take the line break that goes with them.
    if (to < x.length) return [{ from: start, to: offsets[to] }];
    return [{ from: Math.max(start - 1, 0), to: end }];
  }
  return characters(start, x.slice(from, to).join("\n"), lines.join("\n"));
}

// characters changes what lies between the common start and end of two texts.
function characters(at, old, next) {
  let head = 0;
  while (head < old.length && head < next.length && old[head] === next[head])
    head++;
  let tail = 0;
  while (
    tail < old.length - head &&
    tail < next.length - head &&
    old[old.length - 1 - tail] === next[next.length - 1 - tail]
  )
    tail++;
  return [
    {
      from: at + head,
      to: at + old.length - tail,
      insert: next.slice(head, next.length - tail),
    },
  ];
}
