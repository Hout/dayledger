import { test } from "node:test";
import assert from "node:assert/strict";
import { arrange, blocksOf, sameContent } from "./blocks.js";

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
