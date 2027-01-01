// closing completes the ID in a DONE[ or CANCELLED[ line (or CLOSE, CANCEL)
// from `todos()`, a list of { id, text }.
export function closing(todos) {
  return (context) => {
    const at = context.matchBefore(/\b(?:DONE|CLOSE|CANCELLED|CANCEL)\[[\d-]*/);
    if (!at) return null;
    const from = at.from + at.text.indexOf("[") + 1;
    return {
      from,
      filter: true,
      options: todos().map((todo) => ({
        label: todo.id,
        detail: todo.text,
        apply: todo.id + "]: ",
      })),
    };
  };
}
