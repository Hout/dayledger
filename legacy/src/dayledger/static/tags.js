// Renaming or merging the selected tag.

import { api } from "./client.js";
import { byId, notifyUntilDismissed } from "./dom.js";
import { closeUnchanged } from "./journal.js";
import { refresh } from "./nav.js";
import { drafts, state } from "./store.js";

const dialog = byId("rename");
const input = byId("rename-new");
const summary = byId("rename-summary");
const submit = byId("rename-submit");

let old = null;
// What the server said the rename would change; the next submit does it.
let preview = null;

function reset() {
  preview = null;
  summary.textContent = "";
  submit.textContent = "Preview";
}

const count = (number, one, many) => `${number} ${number === 1 ? one : many}`;

function describe({
  new: name,
  entries,
  todos,
  deleted_entries: deleted,
  merges,
}) {
  const trashed = deleted ? ` (${deleted} in Trash)` : "";
  const changes = `${count(entries, "entry", "entries")}${trashed} and ${count(todos, "todo", "todos")} change.`;
  const merged = merges ? ` #${name} already exists: the tags are merged.` : "";
  return `${changes}${merged} A backup is made first.`;
}

async function rename() {
  if (submit.disabled) return;
  submit.disabled = input.readOnly = true;
  const data = { old, new: input.value.trim() };
  try {
    if (!preview) {
      preview = await api("/tags/rename", {
        method: "POST",
        data: { ...data, merge: "true", dry_run: "true" },
      });
      summary.textContent = describe(preview);
      submit.textContent = preview.merges ? "Merge" : "Rename";
      return;
    }
    const done = await api("/tags/rename", {
      method: "POST",
      data: { ...data, merge: String(preview.merges) },
    });
    dialog.close();
    await apply(done);
  } catch (error) {
    reset();
    summary.textContent = error.message;
  } finally {
    submit.disabled = input.readOnly = false;
  }
}

// Moves the filters to the new name and drops editors that only show old text.
async function apply(done) {
  const renamed = (tags) => [
    ...new Set(tags.map((tag) => (tag === done.old ? done.new : tag))),
  ];
  state.tags = renamed(state.tags);
  // Merged into an included tag, an excluded one would contradict it.
  state.notTags = renamed(state.notTags).filter(
    (tag) => !state.tags.includes(tag),
  );
  for (const id of Object.keys(drafts.edits)) closeUnchanged(id);
  notifyUntilDismissed(
    `Renamed #${done.old} to #${done.new}. Backup: ${done.backup}`,
  );
  await refresh();
}

export function bindTagRename() {
  byId("rename-tag").onclick = () => {
    [old] = state.tags;
    byId("rename-title").textContent = `Rename #${old}`;
    input.value = old;
    reset();
    dialog.showModal();
    input.select();
  };
  input.oninput = reset;
  byId("rename-cancel").onclick = () => dialog.close();
  byId("rename-form").onsubmit = (event) => {
    event.preventDefault();
    rename();
  };
}
