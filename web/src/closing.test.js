import { test } from "node:test";
import assert from "node:assert/strict";
import { closing } from "./closing.js";

const todos = [{ id: "261230-1", text: "Call" }];
const at = (line) => ({
  matchBefore(re) {
    const m = line.match(new RegExp("(?:" + re.source + ")$"));
    return m ? { from: m.index, text: m[0] } : null;
  },
});

test("offers ids after a closing word", () => {
  const found = closing(() => todos)(at("DONE[26"));
  assert.equal(found.from, 5);
  assert.equal(found.options[0].apply, "261230-1]: ");
  assert.equal(closing(() => todos)(at("CANCEL[")).from, 7);
});

test("nothing elsewhere", () => {
  assert.equal(closing(() => todos)(at("TODO[26")), null);
  assert.equal(closing(() => todos)(at("DONE")), null);
});
