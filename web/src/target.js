import { StateEffect, StateField } from "@codemirror/state";
import { Decoration, EditorView } from "@codemirror/view";

// markLine marks the line that starts at a position, or none for null.
export const markLine = StateEffect.define();
const mark = Decoration.line({ class: "cm-target" });

// target is the line a jump landed on, until the first edit.
export const target = StateField.define({
  create: () => Decoration.none,
  update(value, tr) {
    if (tr.docChanged) value = Decoration.none;
    for (const effect of tr.effects)
      if (effect.is(markLine))
        value =
          effect.value === null
            ? Decoration.none
            : Decoration.set([mark.range(effect.value)]);
    return value;
  },
  provide: (field) => EditorView.decorations.from(field),
});
