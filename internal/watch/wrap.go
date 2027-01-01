package watch

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/Hout/dayledger/internal/pytext"
)

var whitespace = regexp.MustCompile(`[\t\n\v\f\r ]+`)

func expandTabs(text string) string {
	var out strings.Builder
	column := 0
	for _, r := range text {
		switch r {
		case '\t':
			spaces := 8 - column%8
			out.WriteString(strings.Repeat(" ", spaces))
			column += spaces
		case '\n', '\r':
			out.WriteRune(r)
			column = 0
		default:
			out.WriteRune(r)
			column++
		}
	}
	return out.String()
}

// chunks are the words of a text and the whitespace between them.
func chunks(text string) []string {
	var out []string
	at := 0
	for _, found := range whitespace.FindAllStringIndex(text, -1) {
		if found[0] > at {
			out = append(out, text[at:found[0]])
		}
		out = append(out, text[found[0]:found[1]])
		at = found[1]
	}
	if at < len(text) {
		out = append(out, text[at:])
	}
	return out
}

func blank(chunk string) bool { return pytext.Strip(chunk) == "" }

// fill takes the chunks of one line of at most width characters.
func fill(rest []string, width int) (line, remaining []string) {
	length := 0
	for len(rest) > 0 && length+utf8.RuneCountInString(rest[0]) <= width {
		length += utf8.RuneCountInString(rest[0])
		line, rest = append(line, rest[0]), rest[1:]
	}
	// A word longer than any line is broken.
	if len(rest) > 0 && utf8.RuneCountInString(rest[0]) > width {
		left := 1
		if width >= 1 {
			left = width - length
		}
		if left > 0 {
			runes := []rune(rest[0])
			line = append(line, string(runes[:left]))
			rest = append([]string{string(runes[left:])}, rest[1:]...)
		}
	}
	return line, rest
}

// Wrap is Python's textwrap.wrap with replace_whitespace and break_on_hyphens off.
func Wrap(text string, width int, initial, subsequent string) []string {
	rest := chunks(expandTabs(text))
	var lines []string
	for len(rest) > 0 {
		indent := initial
		if len(lines) > 0 {
			indent = subsequent
		}
		if blank(rest[0]) && len(lines) > 0 {
			rest = rest[1:]
		}
		var line []string
		line, rest = fill(rest, width-utf8.RuneCountInString(indent))
		if len(line) > 0 && blank(line[len(line)-1]) {
			line = line[:len(line)-1]
		}
		if len(line) > 0 {
			lines = append(lines, indent+strings.Join(line, ""))
		}
	}
	return lines
}
