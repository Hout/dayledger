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
import {
  arrange,
  findTodo,
  locate,
  resolve,
  sameBlock,
  sameContent,
} from "./blocks.js";
import { subjectHeadings } from "./subjects.js";
import { closing } from "./closing.js";
import { latest } from "./latest.js";
import { parseFilter } from "./filter.js";
import { markLine, target } from "./target.js";

const MARK_TIME = 1500;

export { diffChanges, arrange, findTodo, sameContent, latest, parseFilter };

// createEditor puts the day document in `parent`.
//   onChange()   called after every change of the text
//   onSave()     called for Mod-s
// It returns { view, text(), focus(), place(), open(), goTo(), begin(), apply(),
// end() }.
export function createEditor(
  parent,
  { text, onChange, onSave, todos = () => [] },
) {
  let tracker = null;
  let unmark = 0;
  const fresh = (doc) =>
    EditorState.create({
      doc,
      extensions: [
        history(),
        autocompletion({ override: [closing(todos)], icons: false }),
        drawSelection(),
        subjectHeadings,
        target,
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
    });
  const view = new EditorView({ parent, state: fresh(text) });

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
    focus: () => view.focus(),
    // place is where the cursor is, for open to come back to.
    place: () =>
      locate(view.state.doc.toString(), view.state.selection.main.head),
    // open shows another text as a fresh start, without the undo history of the
    // last one: that would put text of one day into another.
    open(next, place = null) {
      tracker = null;
      view.setState(fresh(next));
      const at = (place && resolve(next, place)) ?? 0;
      view.dispatch({
        selection: { anchor: at },
        effects: EditorView.scrollIntoView(at, { y: "center" }),
      });
    },
    // goTo puts the cursor at a position, in the middle of the view, and marks
    // its line for a moment. With `pad` a space goes behind the cursor, so that
    // what is typed stays apart from the text after it.
    goTo(at, pad = false) {
      view.dispatch({
        changes: pad ? { from: at, insert: " " } : undefined,
        selection: { anchor: at },
        effects: [
          EditorView.scrollIntoView(at, { y: "center" }),
          markLine.of(view.state.doc.lineAt(at).from),
        ],
      });
      clearTimeout(unmark);
      unmark = setTimeout(
        () => view.dispatch({ effects: markLine.of(null) }),
        MARK_TIME,
      );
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
