import { StateField } from "@codemirror/state";
import { Decoration, EditorView, WidgetType } from "@codemirror/view";
import { subjectOfLine } from "./blocks.js";

// A heading above the first entry of each subject. It is drawn, never part of
// the text, so it cannot be saved or mistaken for an entry's own text.
class Heading extends WidgetType {
  constructor(subject) {
    super();
    this.subject = subject;
  }
  eq(other) {
    return other.subject === this.subject;
  }
  toDOM() {
    const heading = document.createElement("div");
    heading.className = this.subject ? "cm-subject" : "cm-subject cm-none";
    heading.textContent = this.subject || "no subject";
    return heading;
  }
  ignoreEvent() {
    return true;
  }
}

// headings draws one where an entry's subject differs from the entry before it
// on the same day. The server puts entries without one first, so none is drawn
// for them, except after a subject: text typed there is not grouped until saved.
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
      found.push(
        Decoration.widget({
          widget: new Heading(subject),
          block: true,
          side: -1,
        }).range(line.from),
      );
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
