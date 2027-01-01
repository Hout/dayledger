import { StateField } from "@codemirror/state";
import { Decoration, EditorView } from "@codemirror/view";
import { subjectOfLine } from "./blocks.js";

// A heading above the first entry of each subject. It is drawn by CSS above the
// entry's header line (from data-subject), never part of the text, so it cannot
// be saved or mistaken for an entry's own text. It is no widget between lines,
// which the cursor would enter or jump over: the line stays one line.
const first = (subject) =>
  Decoration.line({
    class: subject ? "cm-subject" : "cm-subject cm-none",
    attributes: { "data-subject": subject },
  });

// headings marks the header where an entry's subject differs from the entry
// before it on the same day. The server puts entries without one first, so none
// is drawn for them, except after a subject: text typed there is not grouped
// until saved.
export function headings(doc) {
  const found = [];
  let previous = "";
  for (let n = 1; n <= doc.lines; n++) {
    const line = doc.line(n);
    if (/^# /.test(line.text)) {
      previous = "";
      continue;
    }
    const subject = subjectOfLine(line.text);
    if (subject === null) continue;
    if (subject.toLowerCase() !== previous.toLowerCase()) {
      found.push(first(subject).range(line.from));
    }
    previous = subject;
  }
  return Decoration.set(found);
}

export const subjectHeadings = StateField.define({
  create: (state) => headings(state.doc),
  update: (value, tr) => (tr.docChanged ? headings(tr.newDoc) : value),
  provide: (field) => EditorView.decorations.from(field),
});
