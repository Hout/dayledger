// Package views holds the serializers and text escaping shared by output front ends.
package views

import (
	"fmt"
	"regexp"
	"strings"
)

// Bidi controls, zero-width characters and line separators. ZWNJ and ZWJ stay:
// emoji and several scripts need them.
const invisible = `\x{061c}\x{200b}\x{200e}\x{200f}\x{2028}-\x{202e}\x{2060}\x{2066}-\x{2069}\x{feff}`

var (
	// Control characters except tab and newline (C0, DEL and C1), plus the above.
	control = regexp.MustCompile(`[\x00-\x08\x0b-\x1f\x7f-\x{9f}` + invisible + `]`)
	// JSON encoding already escapes C0 but leaves these raw.
	jsonControl = regexp.MustCompile(`[\x7f-\x{9f}` + invisible + `]`)
)

// Clean makes control characters visible so stored text cannot drive the terminal.
func Clean(text string) string {
	return control.ReplaceAllStringFunc(strings.ReplaceAll(text, "\r\n", "\n"), func(found string) string {
		code := []rune(found)[0]
		if code <= 0xff {
			return fmt.Sprintf(`\x%02x`, code)
		}
		return fmt.Sprintf(`\u%04x`, code)
	})
}

// EscapeJSON escapes what JSON encoding leaves raw; the result is the same JSON.
func EscapeJSON(text string) string {
	return jsonControl.ReplaceAllStringFunc(text, func(found string) string {
		return fmt.Sprintf(`\u%04x`, []rune(found)[0])
	})
}
