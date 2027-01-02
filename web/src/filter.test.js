import { test } from "node:test";
import assert from "node:assert/strict";
import { parseFilter } from "./filter.js";

const pairs = (f) => [...f.params];

test("empty input is empty", () => {
  assert.equal(parseFilter("").empty, true);
  assert.equal(parseFilter("   ").empty, true);
});

test("text and tags are split", () => {
  const f = parseFilter("  garage  #Car door #work-2 ");
  assert.equal(f.empty, false);
  assert.deepEqual(pairs(f), [
    ["q", "garage door"],
    ["tag", "Car"],
    ["tag", "work-2"],
  ]);
});

test("a lone # stays text", () => {
  assert.deepEqual(pairs(parseFilter("# 100%")), [["q", "# 100%"]]);
});

test("is:untagged", () => {
  assert.deepEqual(pairs(parseFilter("bus is:untagged")), [
    ["q", "bus"],
    ["untagged", "1"],
  ]);
});

test("is:deleted stands alone", () => {
  const f = parseFilter("is:deleted");
  assert.deepEqual(pairs(f), [["deleted", "1"]]);
  assert.equal(f.error, "");
  assert.notEqual(parseFilter("is:deleted #a").error, "");
  assert.notEqual(parseFilter("bus is:deleted").error, "");
});

test("tags may hold any letter or number, as on the server", () => {
  assert.deepEqual(pairs(parseFilter("#café #日本 #a_b-2")), [
    ["tag", "café"],
    ["tag", "日本"],
    ["tag", "a_b-2"],
  ]);
  assert.deepEqual(pairs(parseFilter("#a#b")), [["q", "#a#b"]]);
});
