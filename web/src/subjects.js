import { StateField } from "@codemirror/state";
import { Decoration, EditorView } from "@codemirror/view";
import { subjectOfLine } from "./blocks.js";

// A "## Subject" heading is text like any other; this only makes it stand out.
const mark = Decoration.line({ class: "cm-subject" });

export function headings(doc) {
  const found = [];
  for (let n = 1; n <= doc.lines; n++) {
    const line = doc.line(n);
    if (subjectOfLine(line.text) !== null) found.push(mark.range(line.from));
  }
  return Decoration.set(found);
}

export const subjectHeadings = StateField.define({
  create: (state) => headings(state.doc),
  update: (value, tr) => (tr.docChanged ? headings(tr.newDoc) : value),
  provide: (field) => EditorView.decorations.from(field),
});
