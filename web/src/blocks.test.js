import { test } from "node:test";
import assert from "node:assert/strict";
import {
  arrange,
  blocksOf,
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

const withSubject = (time, id, subject, body) =>
  `## ${time}${id ? " #" + id : ""}${subject ? " " + subject : ""}\n${body}`;

test("a header with a subject keeps its ID and key", () => {
  const mine = join(
    "# d",
    withSubject("09:00", 1, "Home", "a"),
    withSubject("10:00", 0, "Work #5", "b"),
  );
  const stored = join(
    "# d",
    withSubject("10:00", 2, "Work #5", "b"),
    withSubject("09:00", 1, "Home", "a"),
  );
  // The typed entry is matched by its header, and takes the stored ID.
  assert.equal(
    arrange(mine, stored),
    join(
      "# d",
      withSubject("09:00", 1, "Home", "a"),
      withSubject("10:00", 2, "Work #5", "b"),
    ),
  );
});

test("subjects of header lines", () => {
  assert.equal(subjectOfLine("## 09:00 #3 Home office"), "Home office");
  assert.equal(subjectOfLine("## 09:00 Home"), "Home");
  assert.equal(subjectOfLine("## 09:00 #3"), "");
  assert.equal(subjectOfLine("## 09:00"), "");
  assert.equal(subjectOfLine("## 09:00 #tag"), null);
  assert.equal(subjectOfLine("# 2027-01-01"), null);
  assert.equal(subjectOfLine("text"), null);
});

test("a cursor follows its entry when the entry moves", () => {
  const before = join(
    "# d",
    withSubject("09:00", 1, "A", "one\ntwo"),
    withSubject("10:00", 2, "", "three\nfour"),
  );
  const after = join(
    "# d",
    withSubject("10:00", 2, "", "three\nfour"),
    withSubject("09:00", 1, "A", "one\ntwo"),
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
  const typed = join("# d", withSubject("15:10", 0, "A", "new"));
  const where = locate(typed, typed.indexOf("new") + 3);
  const stored = join("# d", withSubject("15:10", 7, "A", "new"));
  const at = resolve(stored, where);
  assert.equal(stored.slice(at - 3, at), "new");
  // At the end of the header, the cursor stays at the end of it.
  const header = locate(typed, typed.indexOf("\nnew"));
  assert.ok(header.atEnd);
  assert.equal(resolve(stored, header), stored.indexOf("\nnew"));
  assert.equal(resolve("# d\n", where), null);
});
