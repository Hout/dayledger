package views

import "testing"

func TestEscaping(t *testing.T) {
	text := "a\tb\r\nc\x1b\u202e\u200d\u0085\U0001F600"
	if got, want := Clean(text), "a\tb\nc\\x1b\\u202e\u200d\\x85\U0001F600"; got != want {
		t.Errorf("Clean = %q, want %q", got, want)
	}
	if got, want := EscapeJSON("\x7f\u2066é"), `\u007f\u2066é`; got != want {
		t.Errorf("EscapeJSON = %q, want %q", got, want)
	}
}
