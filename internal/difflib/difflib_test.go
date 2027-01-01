package difflib

import (
	"slices"
	"strconv"
	"testing"
)

// Expected output is that of Python's difflib.unified_diff.
func TestUnified(t *testing.T) {
	var a []string
	for i := range 250 {
		a = append(a, strconv.Itoa(i), "same")
	}
	b := slices.Clone(a)
	b[10], b[400] = "x", "y"
	b = slices.Delete(b, 200, 202)
	want := []string{
		"--- a", "+++ b",
		"@@ -8,7 +8,7 @@", " same", " 4", " same", "-5", "+x", " same", " 6", " same",
		"@@ -198,8 +198,6 @@", " same", " 99", " same", "-100", "-same", " 101", " same", " 102",
		"@@ -398,7 +396,7 @@", " same", " 199", " same", "-200", "+y", " same", " 201", " same",
	}
	if got := Unified(a, b, "a", "b"); !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
	if got := Unified(a, a, "a", "b"); got != nil {
		t.Errorf("same input gave %q", got)
	}
	if got := Unified(nil, []string{"n"}, "a", "b"); !slices.Equal(got, []string{"--- a", "+++ b", "@@ -0,0 +1 @@", "+n"}) {
		t.Errorf("got %q", got)
	}
}
