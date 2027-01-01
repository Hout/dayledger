package trust

import "testing"

// Expected values are what Python's json.dumps writes.
func TestQuote(t *testing.T) {
	for path, want := range map[string]string{
		"/a b~":        `"/a b~"`,
		"/a\x7fb":      `"/a\u007fb"`,
		"/\"\\\n\x01":  `"/\"\\\n\u0001"`,
		"/\u00e9":      `"/\u00e9"`,
		"/\U0001f600":  `"/\ud83d\ude00"`,
		"/bad\xffbyte": `"/bad\udcffbyte"`,
	} {
		if got := quote(path); got != want {
			t.Errorf("quote(%q) = %s, want %s", path, got, want)
		}
	}
}
