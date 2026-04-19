package gotmplfmt

import (
	"strings"
	"testing"
)

// TestErrorMapping_Helpers covers the offset/line/column helpers and the
// error-message format directly.
func TestErrorMapping_Helpers(t *testing.T) {
	buf := []byte("line1\nline2\nline3\n")
	cases := []struct {
		line, col, want int
	}{
		{1, 1, 0},
		{1, 5, 4},
		{2, 1, 6},
		{3, 5, 16},
	}
	for _, tc := range cases {
		got := lineColToOffset(buf, tc.line, tc.col)
		if got != tc.want {
			t.Errorf("lineColToOffset(%d,%d) = %d want %d", tc.line, tc.col, got, tc.want)
		}
	}
	reverseCases := []struct {
		off, line, col int
	}{
		{0, 1, 1},
		{4, 1, 5},
		{6, 2, 1},
	}
	for _, tc := range reverseCases {
		l, c := offsetToLineCol(buf, tc.off)
		if l != tc.line || c != tc.col {
			t.Errorf("offsetToLineCol(%d) = (%d,%d) want (%d,%d)", tc.off, l, c, tc.line, tc.col)
		}
	}
	if l, c, ok := parseLineCol("  5:12: expected IDENT"); !ok || l != 5 || c != 12 {
		t.Errorf("parseLineCol failed: %d,%d,%v", l, c, ok)
	}
	if _, _, ok := parseLineCol("no numbers here"); ok {
		t.Errorf("parseLineCol should fail for message with no position")
	}
	_ = strings.Index
}
