// TAG_WORD is a word that is one #tag: letters, numbers, _ and -, as the server
// reads them (parse.tagSpans), not only ASCII.
export const TAG_WORD = /^#[\p{L}\p{N}_-]+$/u;
