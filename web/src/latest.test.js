import { test } from "node:test";
import assert from "node:assert/strict";
import { latest } from "./latest.js";

test("only the newest request is current", () => {
  const start = latest();
  const first = start();
  assert.equal(first(), true);
  const second = start();
  assert.equal(first(), false);
  assert.equal(second(), true);
});

test("an older answer arriving last is dropped", async () => {
  const start = latest();
  const shown = [];
  const request = async (name, delay) => {
    const current = start();
    await new Promise((resolve) => setTimeout(resolve, delay));
    if (current()) shown.push(name);
  };
  await Promise.all([request("old", 20), request("new", 1)]);
  assert.deepEqual(shown, ["new"]);
});
