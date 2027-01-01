// DOM helpers, the shared inputs and the notice line.

export const byId = (id) => document.getElementById(id);
export const newText = byId("new-text");
export const search = byId("search");
export const from = byId("from");
export const to = byId("to");

export function el(tag, props = {}, ...children) {
  const node = document.createElement(tag);
  for (const [name, value] of Object.entries(props)) {
    if (name.startsWith("aria-") || name.startsWith("data-"))
      node.setAttribute(name, value);
    else node[name] = value;
  }
  node.append(...children);
  return node;
}

export function button(label, onClick, props = {}) {
  return el("button", {
    type: "button",
    textContent: label,
    onclick: onClick,
    ...props,
  });
}

// Text that opens for editing where it is clicked.
const targets = new WeakMap();

// A button styled as a link. Mouse clicks go through textAt, the keyboard through onclick.
export function link(open, props, ...content) {
  const node = el(
    "button",
    { type: "button", className: "link", onclick: () => open(), ...props },
    ...content,
  );
  return clickable(node, () => open());
}

// open(column, shown) gets the clicked offset in the displayed text.
export function clickable(node, open, anchor) {
  node.classList.add("clickable");
  targets.set(node, { open, anchor });
  return node;
}

function caretAt(x, y) {
  const position = document.caretPositionFromPoint?.(x, y);
  if (position) return { node: position.offsetNode, offset: position.offset };
  const range = document.caretRangeFromPoint?.(x, y);
  return range && { node: range.startContainer, offset: range.startOffset };
}

// The clickable text under a click, read before anything moves it.
export function textAt(event) {
  const node = event.target.closest?.(".clickable");
  if (!node) return null;
  const { open, anchor } = targets.get(node);
  const shown = node.textContent;
  const caret = caretAt(event.clientX, event.clientY);
  // Where the browser reports no position in the text, use its end.
  let column = shown.length;
  if (
    caret &&
    caret.node.nodeType === Node.TEXT_NODE &&
    node.contains(caret.node)
  ) {
    const before = document.createRange();
    before.setStart(node, 0);
    before.setEnd(caret.node, caret.offset);
    column = before.toString().length;
  }
  return { anchor, open: () => open(column, shown) };
}

// The offset in stored text of a column in its escaped form, \xNN or \uNNNN.
export function rawColumn(raw, shown, column) {
  let i = 0;
  for (let j = 0; j < column && i < raw.length; i++) {
    if (raw[i] === shown[j]) j += 1;
    else j += raw.charCodeAt(i) <= 0xff ? 4 : 6;
  }
  return i;
}

const NOTICE_MS = 10000;
const notice = byId("notice");
let noticeTimer;
let expires = false;

function startNoticeTimer() {
  clearTimeout(noticeTimer);
  if (!expires) return;
  noticeTimer = setTimeout(() => {
    // Held while in use; leaving it starts the time again.
    if (!notice.matches(":hover, :focus-within")) notify("");
  }, NOTICE_MS);
}

notice.addEventListener("mouseleave", startNoticeTimer);
notice.addEventListener("focusout", startNoticeTimer);

function show(message, actions, timed) {
  expires = timed;
  notice.replaceChildren(
    ...(message
      ? [
          el("span", { textContent: message }),
          ...actions,
          button("Dismiss", () => notify("")),
        ]
      : []),
  );
  startNoticeTimer();
}

export function notify(message, ...actions) {
  show(message, actions, Boolean(message));
}

// For what must not be missed, or holds the only way back to unsaved text.
export function notifyUntilDismissed(message, ...actions) {
  show(message, actions, false);
}

export function report(error) {
  notifyUntilDismissed(error.message);
}
