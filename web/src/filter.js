import { TAG_WORD } from "./tags.js";

// parseFilter turns what is typed in the filter field into the parameters of
// GET /entries. `#tag` words are tags, `is:untagged` and `is:deleted` are
// switches, and the rest is the text. Matching itself stays on the server.
export function parseFilter(input) {
  const tags = [];
  const words = [];
  let untagged = false;
  let deleted = false;
  for (const word of input.split(/\s+/).filter(Boolean)) {
    const lower = word.toLowerCase();
    if (lower === "is:untagged") untagged = true;
    else if (lower === "is:deleted") deleted = true;
    else if (TAG_WORD.test(word)) tags.push(word.slice(1));
    else words.push(word);
  }
  const text = words.join(" ");
  const params = new URLSearchParams();
  if (deleted) {
    params.set("deleted", "1");
    const others = text !== "" || tags.length > 0 || untagged;
    return {
      empty: false,
      params,
      error: others ? "is:deleted takes no other filter" : "",
    };
  }
  if (text) params.set("q", text);
  for (const tag of tags) params.append("tag", tag);
  if (untagged) params.set("untagged", "1");
  return { empty: [...params].length === 0, params, error: "" };
}
