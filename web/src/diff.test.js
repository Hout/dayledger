import { test } from "node:test";
import assert from "node:assert/strict";
import { ChangeSet } from "@codemirror/state";
import { diffChanges } from "./diff.js";

function applied(a, b) {
  let out = a;
  const set = ChangeSet.of(diffChanges(a, b), a.length);
  // Apply from the end, so positions stay valid.
  const list = [];
  set.iterChanges((fromA, toA, _f, _t, inserted) =>
    list.push([fromA, toA, inserted.toString()]),
  );
  for (const [from, to, insert] of list.reverse())
    out = out.slice(0, from) + insert + out.slice(to);
  return out;
}

test("examples", () => {
  const cases = [
    ["", "a"],
    ["a", ""],
    ["a\nb", "a\nb\nc"],
    ["a\nb\nc", "a\nc"],
    ["a\nb\nc", "b\nc"],
    ["a\nb\nc", "a\nb"],
    ["## 10:00\nx\n\n## 11:00\ny", "## 10:00 #1\nx\n\n## 11:00 #2\ny"],
    ["a\n\n\nb", "a\n\nb"],
    ["x", "y"],
  ];
  for (const [a, b] of cases)
    assert.equal(applied(a, b), b, JSON.stringify([a, b]));
});

test("random", () => {
  let seed = 7;
  const random = (n) => (
    (seed = (seed * 1103515245 + 12345) % 2147483648),
    seed % n
  );
  const word = () => ["a", "b", "", "cc", "d e"][random(5)];
  const text = () => Array.from({ length: random(8) }, word).join("\n");
  for (let i = 0; i < 3000; i++) {
    const a = text();
    const b =
      random(3) === 0
        ? text()
        : a
            .split("\n")
            .map((l) => (random(4) === 0 ? word() : l))
            .filter(() => random(8) !== 0)
            .join("\n");
    assert.equal(applied(a, b), b, JSON.stringify([a, b]));
  }
});
