import { ChangeSet, EditorState, Transaction } from "@codemirror/state";
import {
  EditorView,
  drawSelection,
  highlightSpecialChars,
  keymap,
} from "@codemirror/view";
import { defaultKeymap, history, historyKeymap } from "@codemirror/commands";
import { autocompletion } from "@codemirror/autocomplete";
import { diffChanges } from "./diff.js";
import { arrange, locate, resolve, sameBlock, sameContent } from "./blocks.js";
import { subjectHeadings } from "./subjects.js";
import { closing } from "./closing.js";
import { latest } from "./latest.js";

export { diffChanges, arrange, sameContent, latest };

// createEditor puts the day document in `parent`.
//   onChange()   called after every change of the text
//   onSave()     called for Mod-s
// It returns { text(), replace(text), begin(), view }.
export function createEditor(
  parent,
  { text, onChange, onSave, todos = () => [] },
) {
  let tracker = null;
  const view = new EditorView({
    parent,
    state: EditorState.create({
      doc: text,
      extensions: [
        history(),
        autocompletion({ override: [closing(todos)], icons: false }),
        drawSelection(),
        subjectHeadings,
        highlightSpecialChars(),
        EditorView.lineWrapping,
        EditorView.contentAttributes.of({
          "aria-label": "Day text",
          spellcheck: "false",
        }),
        keymap.of([
          {
            key: "Mod-s",
            preventDefault: true,
            run: () => {
              onSave();
              return true;
            },
          },
          ...defaultKeymap,
          ...historyKeymap,
        ]),
        EditorView.updateListener.of((update) => {
          if (!update.docChanged) return;
          if (tracker) tracker.typed = tracker.typed.compose(update.changes);
          onChange();
        }),
      ],
    }),
  });

  // followBlock puts the cursor back in its entry when the server moved the
  // entry, which the changes map to a place in another entry.
  function followBlock(where) {
    if (!where) return;
    const doc = view.state.doc.toString();
    if (sameBlock(where, doc, view.state.selection.main.head)) return;
    const at = resolve(doc, where);
    if (at === null) return;
    view.dispatch({
      selection: { anchor: at },
      effects: EditorView.scrollIntoView(at, { y: "nearest" }),
      annotations: Transaction.addToHistory.of(false),
    });
  }

  return {
    view,
    text: () => view.state.doc.toString(),
    // replace swaps the whole text, as a fresh start; it can not be undone.
    replace(next) {
      view.dispatch({
        changes: { from: 0, to: view.state.doc.length, insert: next },
        annotations: Transaction.addToHistory.of(false),
      });
    },
    // begin notes the text now; what is typed after that is kept by apply.
    begin() {
      const token = {
        text: view.state.doc.toString(),
        typed: ChangeSet.empty(view.state.doc.length),
      };
      tracker = token;
      return token;
    },
    // apply turns the text of begin() into `next`, leaving what was typed since
    // in place: the cursor, the selection and the undo history stay as they are.
    apply(token, next) {
      if (tracker === token) tracker = null;
      // Typing since the request stays where it is: the stored text comes in the
      // order of the typed text, and is put in its own order later.
      if (!token.typed.empty) next = arrange(token.text, next);
      if (token.text === next) return;
      const wanted = ChangeSet.of(
        diffChanges(token.text, next),
        token.text.length,
      );
      const { head, empty } = view.state.selection.main;
      const where = empty ? locate(view.state.doc.toString(), head) : null;
      view.dispatch({
        changes: wanted.map(token.typed),
        annotations: Transaction.addToHistory.of(false),
      });
      followBlock(where);
    },
    // end stops following typing, when no answer will be applied.
    end(token) {
      if (tracker === token) tracker = null;
    },
  };
}
