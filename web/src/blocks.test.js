import { test } from "node:test";
import assert from "node:assert/strict";
import {
  arrange,
  blocksOf,
  findTodo,
  locate,
  resolve,
  sameBlock,
  sameContent,
  subjectOfLine,
} from "./blocks.js";

const day = "# 2027-01-01\n";
const entry = (time, id, body) => `## ${time}${id ? " #" + id : ""}\n${body}`;
const join = (...blocks) => blocks.join("\n\n") + "\n";

test("blocks", () => {
  assert.deepEqual(blocksOf(day), ["# 2027-01-01"]);
  assert.equal(
    blocksOf(join("# d", entry("09:00", 1, "a"), entry("10:00", 2, "b")))
      .length,
    3,
  );
});

test("a typed entry keeps its place and gets its ID", () => {
  const mine = join(
    "# d",
    entry("13:04", 1, "seed"),
    entry("13:00", 0, "third"),
  );
  const stored = join(
    "# d",
    entry("13:00", 3, "third"),
    entry("13:04", 1, "seed"),
  );
  assert.equal(
    arrange(mine, stored),
    join("# d", entry("13:04", 1, "seed"), entry("13:00", 3, "third")),
  );
  assert.ok(sameContent(arrange(mine, stored), stored));
});

test("same order gives the stored text", () => {
  const stored = join("# d", entry("09:00", 1, "a"), entry("10:00", 2, "b"));
  assert.equal(arrange(stored, stored), stored);
});

test("new entries from elsewhere follow the block before them", () => {
  const mine = join("# d", entry("10:00", 2, "b"), entry("09:00", 1, "a"));
  const stored = join(
    "# d",
    entry("09:00", 1, "a"),
    entry("09:30", 3, "new"),
    entry("10:00", 2, "b"),
  );
  assert.equal(
    arrange(mine, stored),
    join(
      "# d",
      entry("10:00", 2, "b"),
      entry("09:00", 1, "a"),
      entry("09:30", 3, "new"),
    ),
  );
});

test("entries gone from the stored text stay as typed", () => {
  const mine = join("# d", entry("09:00", 1, "a"));
  assert.equal(arrange(mine, "# d\n"), join("# d", entry("09:00", 1, "a")));
});

// An entry under a "## Subject" heading is written with three #.
const under = (time, id, body) => `### ${time}${id ? " #" + id : ""}\n${body}`;

test("a typed entry under a heading is matched by its time, and takes its ID", () => {
  const mine = join(
    "# d",
    "## Home",
    under("09:00", 1, "a"),
    under("10:00", 0, "b"),
  );
  const stored = join(
    "# d",
    "## Home",
    under("10:00", 2, "b"),
    under("09:00", 1, "a"),
  );
  assert.equal(
    arrange(mine, stored),
    join("# d", "## Home", under("09:00", 1, "a"), under("10:00", 2, "b")),
  );
});

test("the server may move a typed entry to the top level", () => {
  // Typed under no heading, a "###" entry is stored as "##".
  const typed = join("# d", under("15:10", 0, "new"));
  const stored = join("# d", entry("15:10", 7, "new"));
  const where = locate(typed, typed.indexOf("new") + 3);
  const at = resolve(stored, where);
  assert.equal(stored.slice(at - 3, at), "new");
  assert.equal(arrange(typed, stored), stored);
});

test("subjects of heading lines", () => {
  assert.equal(subjectOfLine("## Home office"), "Home office");
  assert.equal(subjectOfLine("##   Home  "), "Home");
  assert.equal(subjectOfLine("## 09:00 #3"), null);
  assert.equal(subjectOfLine("## 09:00 Home"), null);
  assert.equal(subjectOfLine("## #3"), null);
  assert.equal(subjectOfLine("### Notes"), null);
  assert.equal(subjectOfLine("# 2027-01-01"), null);
  assert.equal(subjectOfLine("text"), null);
});

test("a cursor follows its entry when the entry moves", () => {
  const before = join(
    "# d",
    "## A",
    under("09:00", 1, "one\ntwo"),
    entry("10:00", 2, "three\nfour"),
  );
  const after = join(
    "# d",
    entry("10:00", 2, "three\nfour"),
    "## A",
    under("09:00", 1, "one\ntwo"),
  );
  const pos = before.indexOf("two") + 2; // inside "two"
  const where = locate(before, pos);
  assert.equal(where.id, "1");
  assert.equal(where.line, 2);
  const at = resolve(after, where);
  assert.equal(after.slice(at - 2, at), "tw");
  assert.ok(sameBlock(where, after, at));
  assert.ok(!sameBlock(where, after, after.indexOf("three")));
});

test("a typed entry is found again once it has its ID", () => {
  const typed = join("# d", "## A", under("15:10", 0, "new"));
  const where = locate(typed, typed.indexOf("new") + 3);
  const stored = join("# d", "## A", under("15:10", 7, "new"));
  const at = resolve(stored, where);
  assert.equal(stored.slice(at - 3, at), "new");
  // At the end of the header, the cursor stays at the end of it.
  const header = locate(typed, typed.indexOf("\nnew"));
  assert.ok(header.atEnd);
  assert.equal(resolve(stored, header), stored.indexOf("\nnew"));
  assert.equal(resolve("# d\n", where), null);
});

test("a ### line in a body is no block", () => {
  assert.equal(
    blocksOf(join("# d", entry("09:00", 1, "### Notes\nx"))).length,
    2,
  );
});

test("moving an entry to another subject is a change", () => {
  const a = join(
    "# d",
    "## A",
    under("09:00", 1, "x"),
    "## B",
    under("10:00", 2, "y"),
  );
  const b = join(
    "# d",
    "## A",
    "## B",
    under("09:00", 1, "x"),
    under("10:00", 2, "y"),
  );
  assert.ok(!sameContent(a, b));
  assert.ok(sameContent(a, a.replace("\n\n## B", "\n\n## B")));
  // The same entries in another order under the same headings are the same.
  const c = join(
    "# d",
    "## B",
    under("10:00", 2, "y"),
    "## A",
    under("09:00", 1, "x"),
  );
  assert.ok(sameContent(a, c));
  // Another day is another place.
  assert.ok(
    !sameContent(
      join("# d", entry("09:00", 1, "x")),
      join("# e", entry("09:00", 1, "x")),
    ),
  );
});

test("arrange keeps the subject the server gave an entry", () => {
  const mine = join("# d", "## A", under("09:00", 1, "x"), "## B");
  const stored = join("# d", "## A", "## B", under("09:00", 1, "x"));
  assert.equal(arrange(mine, stored), stored);
});

test("a typed entry is matched within its own subject", () => {
  const mine = join(
    "# d",
    "## A",
    under("09:00", 0, "in a"),
    "## B",
    under("09:00", 0, "in b"),
  );
  const stored = join(
    "# d",
    "## A",
    under("09:00", 5, "in a"),
    "## B",
    under("09:00", 6, "in b"),
  );
  assert.equal(arrange(mine, stored), stored);
  // Only B's entry is new in the stored text; it must not take A's.
  const stored2 = join(
    "# d",
    "## A",
    under("09:00", 5, "in a"),
    "## B",
    under("09:00", 6, "in b"),
  );
  const typed = join(
    "# d",
    "## B",
    under("09:00", 0, "in b"),
    "## A",
    under("09:00", 5, "in a"),
  );
  const out = arrange(typed, stored2);
  assert.equal(
    out,
    join(
      "# d",
      "## B",
      under("09:00", 6, "in b"),
      "## A",
      under("09:00", 5, "in a"),
    ),
  );
});

test("a cursor does not move to another entry with the same time", () => {
  const before = join(
    "# d",
    entry("09:00", 1, "one"),
    entry("09:00", 2, "two"),
  );
  const after = join("# d", entry("09:00", 2, "two"));
  const where = locate(before, before.indexOf("one") + 1);
  assert.equal(where.id, "1");
  assert.equal(resolve(after, where), null);
});

// landing is the line findTodo points into, with | at the cursor.
function landing(text, id, entryID) {
  const found = findTodo(text, id, entryID);
  if (!found) return null;
  const from = text.lastIndexOf("\n", found.at - 1) + 1;
  const end = text.indexOf("\n", found.at);
  return [
    found.kind,
    text.slice(from, found.at) +
      "|" +
      text.slice(found.at, end < 0 ? undefined : end),
  ];
}

test("a todo is found by its whole ID, at the end of its text", () => {
  const body = [
    "see TODO[270101-1]: in prose",
    "TODO[270101-10]: ten",
    "DONE[270101-1]: earlier",
    "- todo[270101-1]: call #car due:2027-01-05 prio:high",
    "TODO[270101-2]: ends due: soon",
    "TODO[270101-3]: due:2027-01-05",
    "TODO[270101-4]:",
  ].join("\n");
  const text = join("# d", entry("09:00", 1, body));
  assert.deepEqual(landing(text, "270101-1", 1), [
    "line",
    "- todo[270101-1]: call #car| due:2027-01-05 prio:high",
  ]);
  assert.deepEqual(landing(text, "270101-10", 1), [
    "line",
    "TODO[270101-10]: ten|",
  ]);
  // "due:" without a value is text.
  assert.deepEqual(landing(text, "270101-2", 1), [
    "line",
    "TODO[270101-2]: ends due: soon|",
  ]);
  assert.deepEqual(landing(text, "270101-3", 1), [
    "line",
    "TODO[270101-3]: |due:2027-01-05",
  ]);
  assert.deepEqual(landing(text, "270101-4", 1), ["line", "TODO[270101-4]:|"]);
});

test("a todo is found under a subject and in a second day", () => {
  const text = join(
    "# 2027-01-01",
    "## Home",
    under("09:00", 1, "TODO[270101-1]: one"),
    "# 2027-01-02",
    entry("00:10", 2, "TODO[270102-1]: two"),
  );
  assert.equal(landing(text, "270101-1", 1)[1], "TODO[270101-1]: one|");
  assert.equal(landing(text, "270102-1", 2)[1], "TODO[270102-1]: two|");
});

test("without its line, a todo is at its closing line or its entry", () => {
  const closed = entry("09:00", 1, "text\n- DONE[270101-1]: paid");
  const other = entry("10:00", 2, "CANCELLED[270101-2]: no");
  const text = join("# d", closed, other);
  assert.deepEqual(landing(text, "270101-1", 1), [
    "closed",
    "- DONE[270101-1]: paid|",
  ]);
  // A closing line in another entry is not where the todo is.
  assert.deepEqual(landing(text, "270101-2", 1), ["entry", "## 09:00 #1|"]);
  assert.equal(landing(text, "270101-1", 9), null);
});

// typed is the TODO line after typing "X" where findTodo points, as the editor
// does: with a space after the cursor when the result asks for one.
function typed(body, id, known) {
  const text = join("# d", entry("09:00", 1, body));
  const found = findTodo(text, id, 1, known);
  const at = found.at;
  const out = text.slice(0, at) + "X" + (found.pad ? " " : "") + text.slice(at);
  return out.split("\n").find((line) => line.includes("X"));
}

test("a todo's fields may be mixed with tags at the end of its line", () => {
  assert.equal(
    typed("TODO[270101-1]: call due:2027-01-05 #work", "270101-1"),
    "TODO[270101-1]: callX due:2027-01-05 #work",
  );
  assert.equal(
    typed(
      "TODO[270101-1]: call #car due:2027-01-05 #work prio:high",
      "270101-1",
    ),
    "TODO[270101-1]: call #carX due:2027-01-05 #work prio:high",
  );
  // Tags alone are text.
  assert.equal(
    typed("TODO[270101-1]: call #work", "270101-1"),
    "TODO[270101-1]: call #workX",
  );
  // A word that is not a tag ends the run.
  assert.equal(
    typed("TODO[270101-1]: call due:2027-01-05 now", "270101-1"),
    "TODO[270101-1]: call due:2027-01-05 nowX",
  );
});

test("a Unicode tag is part of the run of fields at the end", () => {
  assert.equal(
    typed("TODO[270101-1]: phone due:2027-01-05 #café", "270101-1"),
    "TODO[270101-1]: phoneX due:2027-01-05 #café",
  );
  assert.equal(
    typed("TODO[270101-1]: phone #日本 due:2027-01-05", "270101-1"),
    "TODO[270101-1]: phone #日本X due:2027-01-05",
  );
});

test("words typed after the known text stay inside the text", () => {
  assert.equal(
    typed("TODO[270101-1]: call Alice due:2027-01-05", "270101-1", "call"),
    "TODO[270101-1]: call AliceX due:2027-01-05",
  );
  // Fields that are literal in the stored text stay text.
  assert.equal(
    typed("TODO[270101-1]: call due:soon", "270101-1", "call due:soon"),
    "TODO[270101-1]: call due:soonX",
  );
  // A line cut short of the known text ends where its own text ends.
  assert.equal(
    typed("TODO[270101-1]: call due:2027-01-05", "270101-1", "call Alice"),
    "TODO[270101-1]: callX due:2027-01-05",
  );
});

test("a TODO marker needs a space after its colon", () => {
  const text = join("# d", entry("09:00", 1, "TODO[270101-1]:example"));
  assert.equal(findTodo(text, "270101-1", 1).kind, "entry");
});

test("the todo's own text tells its words from its fields", () => {
  const line = "TODO[270101-1]: set due:soon due:2027-01-05";
  assert.equal(
    typed(line, "270101-1", "set due:soon"),
    "TODO[270101-1]: set due:soonX due:2027-01-05",
  );
  // Text that does not start the line is not trusted.
  assert.equal(
    typed(line, "270101-1", "other"),
    "TODO[270101-1]: setX due:soon due:2027-01-05",
  );
  assert.equal(
    typed("TODO[270101-1]: a due:x", "270101-1", "a due:x"),
    "TODO[270101-1]: a due:xX",
  );
});

test("typing on a line of fields only keeps a space on both sides", () => {
  assert.equal(
    typed("TODO[270101-1]: due:2027-01-05", "270101-1"),
    "TODO[270101-1]: X due:2027-01-05",
  );
  assert.equal(
    typed("TODO[270101-1]: plain", "270101-1"),
    "TODO[270101-1]: plainX",
  );
});
