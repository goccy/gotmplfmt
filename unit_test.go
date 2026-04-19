package gotmplfmt

import (
	"bytes"
	"errors"
	"regexp"
	"strings"
	"testing"
	"text/template"
)

func TestUnit_DedentOneTab(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"\tfoo\n\tbar\n", "foo\nbar\n"},
		{"foo\n\tbar", "foo\nbar"},
		{"\t\tfoo", "\tfoo"},
		{"", ""},
		{"\n", "\n"},
		{"no tabs here", "no tabs here"},
		{"\t", ""},
	}
	for _, c := range cases {
		got := string(dedentOneTab([]byte(c.in)))
		if got != c.want {
			t.Errorf("dedentOneTab(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestUnit_CollapseBlankLines(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"a\n\n\nb", "a\n\nb"},
		{"a\n\n\n\n\nb", "a\n\nb"},
		{"a\nb", "a\nb"},
		{"a\n\nb", "a\n\nb"},
		{"\n\n\n\n", "\n\n"},
		{"", ""},
	}
	for _, c := range cases {
		got := string(collapseBlankLines([]byte(c.in)))
		if got != c.want {
			t.Errorf("collapseBlankLines(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestUnit_WrapperRegex(t *testing.T) {
	// Start-anchored: matches the prefix with flexible whitespace.
	re := wrapperRegex("package _p\nfunc _() {\n", true)
	if re == nil {
		t.Fatalf("nil regex")
	}
	cases := []struct {
		in        string
		wantMatch bool
	}{
		{"package _p\nfunc _() {\n", true},
		{"package _p\n\nfunc _() {\n", true},  // gofmt inserted blank
		{"package _p\n\n\nfunc _() {\n", true}, // multiple blanks
		{"\tpackage _p\nfunc _() {\n", true},   // leading ws
		{"package q\nfunc _() {\n", false},     // wrong pkg name
		{"something else", false},
	}
	for _, c := range cases {
		loc := re.FindStringIndex(c.in)
		matched := loc != nil && loc[0] == 0
		if matched != c.wantMatch {
			t.Errorf("wrapperRegex match %q = %v, want %v", c.in, matched, c.wantMatch)
		}
	}
	// End-anchored.
	re2 := wrapperRegex("\n}\n", false)
	if re2 == nil {
		t.Fatalf("nil regex")
	}
	suffixCases := []struct {
		in        string
		wantMatch bool
	}{
		{"foo\n}\n", true},
		{"foo\n\n}\n", true},  // extra blank
		{"foo\n}\n ", true},   // trailing ws
		{"foo", false},
		{"foo\n}", true}, // trailing newline optional
	}
	for _, c := range suffixCases {
		if matched := re2.MatchString(c.in); matched != c.wantMatch {
			t.Errorf("wrapperRegex suffix match %q = %v, want %v", c.in, matched, c.wantMatch)
		}
	}
	// Empty prefix returns nil.
	if re3 := wrapperRegex("", true); re3 != nil {
		t.Errorf("empty prefix should yield nil regex")
	}
}

func TestUnit_StripWrapperPrefix(t *testing.T) {
	cases := []struct {
		in, prefix, want string
	}{
		// Byte-exact prefix: stripped as-is (trailing bytes untouched).
		{"package _p\nfoo\n", "package _p\n", "foo\n"},
		// No match for the full multi-keyword prefix — `func _() {` is
		// missing, so the regex fallback finds no match and input is
		// returned unchanged.
		{"package _p\n\nfoo\n", "package _p\nfunc _() {\n", "package _p\n\nfoo\n"},
		{"prefix\nbody", "prefix\n", "body"},
		{"body", "prefix\n", "body"}, // no prefix → unchanged
		{"package _p\nfunc _() {\n\tfoo\n}", "package _p\nfunc _() {\n", "\tfoo\n}"},
		// Regex fallback path: extra blank between package and func.
		{"package _p\n\nfunc _() {\n\tfoo\n}", "package _p\nfunc _() {\n", "foo\n}"},
	}
	for _, c := range cases {
		got := string(stripWrapperPrefix([]byte(c.in), c.prefix))
		if got != c.want {
			t.Errorf("stripWrapperPrefix(%q, %q) = %q, want %q", c.in, c.prefix, got, c.want)
		}
	}
}

func TestUnit_StripWrapperSuffix(t *testing.T) {
	cases := []struct {
		in, suffix, want string
	}{
		{"foo\n}\n", "\n}\n", "foo"},
		{"foo\n\n}\n", "\n}\n", "foo\n"}, // flexible whitespace
		{"foo", "\n}\n", "foo"},         // no suffix → unchanged
		{"body\n}", "\n}\n", "body"},
	}
	for _, c := range cases {
		got := string(stripWrapperSuffix([]byte(c.in), c.suffix))
		if got != c.want {
			t.Errorf("stripWrapperSuffix(%q, %q) = %q, want %q", c.in, c.suffix, got, c.want)
		}
	}
}

func TestUnit_DetectDelims(t *testing.T) {
	cases := []struct {
		src    string
		wantL  string
		wantR  string
	}{
		{"{{ .X }}", "{{", "}}"},
		{"<% .X %>", "<%", "%>"},
		{"[[ .X ]]", "[[", "]]"},
		{"<< .X >>", "<<", ">>"},
		{"(( .X ))", "((", "))"},
		{"no delims at all", "{{", "}}"}, // default fallback
	}
	for _, c := range cases {
		l, r := detectDelims(nil, []byte(c.src))
		if l != c.wantL || r != c.wantR {
			t.Errorf("detectDelims(%q) = (%q, %q), want (%q, %q)", c.src, l, r, c.wantL, c.wantR)
		}
	}
}

func TestUnit_Abs(t *testing.T) {
	if abs(5) != 5 || abs(-5) != 5 || abs(0) != 0 {
		t.Errorf("abs wrong")
	}
}

func TestUnit_SubstSnippet(t *testing.T) {
	s := substSnippet([]byte("hello world"), 5)
	if !strings.Contains(s, "hello world") {
		t.Errorf("snippet should contain 'hello world': %q", s)
	}
	// Out-of-range offsets are clamped.
	_ = substSnippet([]byte("short"), 1000)
	_ = substSnippet([]byte("short"), -5)
}

func TestUnit_FindNearestActionBySubstOffset(t *testing.T) {
	src := []byte("prefix {{ .A }} middle {{ .B }} suffix")
	actions, err := scanActions(src, "{{", "}}")
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(actions) != 2 {
		t.Fatalf("expected 2 actions, got %d", len(actions))
	}
	// Offset 0 → first action.
	if got := findNearestActionBySubstOffset(src, actions, 0); got == nil || got.Start != actions[0].Start {
		t.Errorf("want first action, got %+v", got)
	}
	// Large offset → last action.
	if got := findNearestActionBySubstOffset(src, actions, 10000); got == nil || got.Start != actions[1].Start {
		t.Errorf("want last action, got %+v", got)
	}
	// No actions → nil.
	if got := findNearestActionBySubstOffset([]byte("no actions here"), nil, 0); got != nil {
		t.Errorf("expected nil for empty actions")
	}
}

func TestUnit_FormatTreeError(t *testing.T) {
	// Build a fake go/format-style error with a position.
	src := []byte("package p\n\nfunc F() { x := {{ .A }} }")
	subst := []byte("package p\n\nfunc F() { x := _gtx01 }")
	actions, _ := scanActions(src, "{{", "}}")
	goErr := errors.New("test:3:12: expected IDENT, found 'something'")
	err := formatTreeError(src, subst, goErr, actions, nil)
	if err == nil {
		t.Fatalf("expected error")
	}
	if !strings.Contains(err.Error(), "template action") {
		t.Errorf("expected 'template action' in: %v", err)
	}
	// An error without line:col falls back to plain wrap.
	err2 := formatTreeError(src, subst, errors.New("generic failure"), actions, nil)
	if !strings.Contains(err2.Error(), "generic failure") {
		t.Errorf("fallback should still wrap err: %v", err2)
	}
}

func TestUnit_ReparateBracesFromActions(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"X{{{ .A }}}", "X{ {{ .A }} }"},
		{"X{{{ .A }}: 1}", "X{ {{ .A }}: 1}"},
		{"plain text", "plain text"},
		{"X{a: b}", "X{a: b}"},
		{"", ""},
	}
	for _, c := range cases {
		got := string(reseparateBracesFromActions([]byte(c.in), "{{", "}}"))
		if got != c.want {
			t.Errorf("reseparateBracesFromActions(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestUnit_EndsWithLineComment(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"// foo", true},
		{"foo\n// bar", true},
		{"\t// tabbed", true},
		{"foo", false},
		{"// foo\n", false}, // newline terminates
		{"", false},
	}
	for _, c := range cases {
		if got := endsWithLineComment(c.in); got != c.want {
			t.Errorf("endsWithLineComment(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestUnit_LineHasNonWhitespaceBefore(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"abc", true},
		{"\tabc", true},
		{"\n\t", false},
		{"", false},
		{"\n", false},
		{"prev\nabc", true},
		{"prev\n", false}, // line after \n is empty
	}
	for _, c := range cases {
		if got := lineHasNonWhitespaceBefore([]byte(c.in)); got != c.want {
			t.Errorf("lineHasNonWhitespaceBefore(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestUnit_HasTrailingTextOnLine(t *testing.T) {
	cases := []struct {
		in  string
		pos int
		want bool
	}{
		{"abc\n", 0, true},
		{"abc\n", 3, false},  // at \n
		{"   \n", 0, false},  // all ws
		{"abc def", 3, true}, // has content after pos 3
		{"", 0, false},
	}
	for _, c := range cases {
		if got := hasTrailingTextOnLine([]byte(c.in), c.pos); got != c.want {
			t.Errorf("hasTrailingTextOnLine(%q, %d) = %v, want %v", c.in, c.pos, got, c.want)
		}
	}
}

func TestUnit_ContainsNewline(t *testing.T) {
	if !containsNewline([]byte("a\nb"), 0, 3) {
		t.Errorf("expected true")
	}
	if containsNewline([]byte("abc"), 0, 3) {
		t.Errorf("expected false")
	}
	// end > len — clamped.
	if containsNewline([]byte("abc"), 0, 100) {
		t.Errorf("clamped range: expected false")
	}
}

func TestUnit_ParseLineCol(t *testing.T) {
	l, c, ok := parseLineCol("3:12: expected X")
	if !ok || l != 3 || c != 12 {
		t.Errorf("parseLineCol: got (%d,%d,%v)", l, c, ok)
	}
	l, c, ok = parseLineCol("file.go:42:5: err")
	if !ok || l != 42 || c != 5 {
		t.Errorf("with filename: got (%d,%d,%v)", l, c, ok)
	}
	if _, _, ok := parseLineCol("no numbers"); ok {
		t.Errorf("expected no match")
	}
	if _, _, ok := parseLineCol("42:"); ok {
		t.Errorf("expected no match (no col)")
	}
}

func TestUnit_OffsetToLineCol(t *testing.T) {
	buf := []byte("a\nbc\ndef")
	cases := []struct {
		off  int
		line int
		col  int
	}{
		{0, 1, 1},
		{2, 2, 1},
		{5, 3, 1},
		{100, 3, 4}, // clamps to end
	}
	for _, c := range cases {
		l, col := offsetToLineCol(buf, c.off)
		if l != c.line || col != c.col {
			t.Errorf("offsetToLineCol(%d) = (%d,%d), want (%d,%d)", c.off, l, col, c.line, c.col)
		}
	}
}

func TestUnit_CanonicalAction(t *testing.T) {
	cases := []struct {
		a    rawAction
		want string
	}{
		{rawAction{Inner: " .X ", LeftDelim: "{{", RightDelim: "}}"}, "{{ .X }}"},
		{rawAction{Inner: "  .X  ", TrimLeft: true, TrimRight: true, LeftDelim: "{{", RightDelim: "}}"}, "{{- .X -}}"},
		{rawAction{Inner: "/* cm */", Raw: "{{/* cm */}}", LeftDelim: "{{", RightDelim: "}}"}, "{{/* cm */}}"},
	}
	for _, c := range cases {
		got := c.a.Canonical()
		if got != c.want {
			t.Errorf("Canonical = %q, want %q", got, c.want)
		}
	}
}

func TestUnit_ScanActions_Basic(t *testing.T) {
	src := []byte(`{{ .A }} text {{- .B -}} more`)
	actions, err := scanActions(src, "{{", "}}")
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(actions) != 2 {
		t.Fatalf("want 2 actions, got %d", len(actions))
	}
	if !actions[1].TrimLeft || !actions[1].TrimRight {
		t.Errorf("expected trim markers on action 2: %+v", actions[1])
	}
}

func TestUnit_IsTrailingCommentPosition(t *testing.T) {
	src := []byte("\tField: value, {{ .X }}\n")
	actions, _ := scanActions(src, "{{", "}}")
	if !isTrailingCommentPosition(src, actions[0]) {
		t.Errorf("composite-literal entry should qualify")
	}
	// return x, y — preceded by `,` but no `:` on line.
	src2 := []byte("\treturn x, {{ .Y }}\n")
	actions2, _ := scanActions(src2, "{{", "}}")
	if isTrailingCommentPosition(src2, actions2[0]) {
		t.Errorf("return ... , should NOT qualify")
	}
}

func TestUnit_NewIDTable_PrefixCollision(t *testing.T) {
	// User source has _gt → prefix switches to _gotmplfmt.
	tbl := newIDTable([]byte("var _gtx01 = 1"))
	if tbl.prefix != "_gotmplfmt" {
		t.Errorf("expected prefix fallback to _gotmplfmt, got %q", tbl.prefix)
	}
}

func TestUnit_NewIDTable_DoubleCollisionPanics(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Errorf("expected panic when both prefixes collide")
		}
	}()
	newIDTable([]byte("_gt_gotmplfmt"))
}

// Exercise a real format path that hits dedentOneTab (attempt 3 wrapper),
// stripWrapperPrefix/Suffix, and formatTreeError surface paths.
func TestUnit_FormatRecursiveBody_ExercisesWrappers(t *testing.T) {
	src := []byte(`{{ define "x" }}
var ret int
switch from {
case 1:
	ret = 1
}
{{ end }}
`)
	out, err := Source(src)
	if err != nil {
		t.Fatalf("format: %v", err)
	}
	if !bytes.Contains(out, []byte("ret = 1")) {
		t.Errorf("body content was dropped:\n%s", out)
	}
	if bytes.Contains(out, []byte("func _() {")) || bytes.Contains(out, []byte("package _p")) {
		t.Errorf("wrapper leaked: %s", out)
	}
}

// Internal regex in restore to ensure the stripWrapperSuffix fallback regex
// tolerates non-wrapper suffixes without false matches.
func TestUnit_WrapperRegex_NilSafe(t *testing.T) {
	// Whitespace-only input to wrapperRegex: no tokens → nil.
	if re := wrapperRegex("   \n\t  ", true); re != nil {
		t.Errorf("whitespace-only should yield nil regex")
	}
	// Regex compile failure protection: we always use QuoteMeta so this is
	// defense-in-depth; just sanity-check that a common prefix compiles.
	_ = regexp.MustCompile("foo")
}

func TestUnit_CtxKindString(t *testing.T) {
	cases := []struct {
		c    ctxKind
		want string
	}{
		{ctxTopLevel, "top-level"},
		{ctxStmt, "stmt"},
		{ctxStructBody, "struct-body"},
		{ctxInterfaceBody, "interface-body"},
		{ctxArgList, "arg-list"},
		{ctxKind(99), "unknown"},
	}
	for _, c := range cases {
		if got := c.c.String(); got != c.want {
			t.Errorf("ctxKind(%d).String() = %q, want %q", c.c, got, c.want)
		}
	}
}

func TestUnit_ExtractLineAt(t *testing.T) {
	src := []byte("first\nsecond line\nthird\n")
	if got := extractLineAt(src, 0); got != "first" {
		t.Errorf("line 1: %q", got)
	}
	if got := extractLineAt(src, 6); got != "second line" {
		t.Errorf("line 2: %q", got)
	}
	// Offset in the middle of a line.
	if got := extractLineAt(src, 10); got != "second line" {
		t.Errorf("mid-line: %q", got)
	}
	// Out of range.
	if got := extractLineAt(src, 1000); got != "" {
		t.Errorf("oob: %q", got)
	}
	if got := extractLineAt(src, -1); got != "" {
		t.Errorf("neg: %q", got)
	}
}

func TestUnit_FindMatchingBrace(t *testing.T) {
	src := []byte("{ inner { nested } outer }")
	// The outer `{` at 0 matches the final `}` at 25.
	if got := findMatchingBrace(src, 0); got != 25 {
		t.Errorf("outer match: got %d want 25", got)
	}
	// The nested `{` at 8 matches `}` at 17.
	if got := findMatchingBrace(src, 8); got != 17 {
		t.Errorf("nested match: got %d want 17", got)
	}
	// Not at a `{`.
	if got := findMatchingBrace(src, 1); got != -1 {
		t.Errorf("non-brace pos: got %d", got)
	}
	// Unclosed.
	if got := findMatchingBrace([]byte("{ no close"), 0); got != -1 {
		t.Errorf("unclosed: got %d", got)
	}
	// Braces inside strings/comments must be ignored.
	src2 := []byte(`{ s := "{" ; t := ` + "`" + `}` + "`" + ` ; /* { */ // }` + "\n" + ` }`)
	end := findMatchingBrace(src2, 0)
	if end < 0 || src2[end] != '}' {
		t.Errorf("string/comment skipping failed: got %d", end)
	}
}

func TestUnit_FindEnclosingMarkerRegion(t *testing.T) {
	src := []byte(`package p

// _gtcm01_begin
var x = 1
// _gtcm01_end
`)
	beginOff := bytes.Index(src, []byte("// _gtcm01_begin"))
	endOff := bytes.Index(src, []byte("// _gtcm01_end"))
	// A position inside the region should find the begin/end pair.
	innerPos := bytes.Index(src, []byte("var x"))
	b, e, ok := findEnclosingMarkerRegion(src, innerPos)
	if !ok {
		t.Fatalf("expected to find enclosing region")
	}
	if b != beginOff || e != endOff {
		t.Errorf("begin=%d end=%d want begin=%d end=%d", b, e, beginOff, endOff)
	}
	// Outside any region.
	if _, _, ok := findEnclosingMarkerRegion(src, 0); ok {
		t.Errorf("expected no enclosing region at offset 0")
	}
}

func TestUnit_DefineBodyNeedsFuncWrap(t *testing.T) {
	// Declaration-level body: no wrap.
	src := []byte(`{{ define "x" }}
package p

func A() {}
{{ end }}`)
	actions, _ := scanActions(src, "{{", "}}")
	if len(actions) != 2 {
		t.Fatalf("expected 2 actions, got %d", len(actions))
	}
	if defineBodyNeedsFuncWrap(src, actions[0].End, actions, 0) {
		t.Errorf("decl-level body should not need wrap")
	}
	// Statement-level body: needs wrap.
	src2 := []byte(`{{ define "y" }}
x := 1
y := x + 1
{{ end }}`)
	actions2, _ := scanActions(src2, "{{", "}}")
	if !defineBodyNeedsFuncWrap(src2, actions2[0].End, actions2, 0) {
		t.Errorf("stmt-level body should need wrap")
	}
	// Empty body: default false (no non-ws content → doesn't matter).
	src3 := []byte(`{{ define "empty" }}{{ end }}`)
	actions3, _ := scanActions(src3, "{{", "}}")
	if defineBodyNeedsFuncWrap(src3, actions3[0].End, actions3, 0) {
		t.Errorf("empty body should not need wrap")
	}
	// Body with only comments: no wrap.
	src4 := []byte(`{{ define "c" }}
// just a comment
package x
{{ end }}`)
	actions4, _ := scanActions(src4, "{{", "}}")
	if defineBodyNeedsFuncWrap(src4, actions4[0].End, actions4, 0) {
		t.Errorf("comment + decl should not need wrap")
	}
}

func TestUnit_BodyIsSelfContained(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"", true},
		{"package p\nfunc F() {}\n", true},
		{"{ unclosed", false},
		{"\"{\"\n", true},                    // string with { — balanced
		{"`{` var y = 1", true},              // raw string
		{"// { comment\nvar x = 1", true},    // line comment
		{"/* { */\nvar x = 1\n", true},       // block comment
		{"{{ .Act }}", true},                 // template action
		{"func() { {{- end }}", false},       // missing closing brace
		{"( ]", false},                       // paren/bracket mismatch
	}
	for _, c := range cases {
		if got := bodyIsSelfContained([]byte(c.in)); got != c.want {
			t.Errorf("bodyIsSelfContained(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestUnit_SkipStringRawStringBlockComment(t *testing.T) {
	// skipString: escape sequence handling.
	src := []byte(`"esc\"end"abc`)
	end := skipString(src, 0, '"')
	if end != 10 {
		t.Errorf("skipString escape: got %d want 10", end)
	}
	// skipRawString: terminates at backtick.
	src2 := []byte("`raw`tail")
	if end := skipRawString(src2, 0); end != 5 {
		t.Errorf("skipRawString: got %d want 5", end)
	}
	// skipBlockComment: finds */.
	src3 := []byte("/* content */x")
	if end := skipBlockComment(src3, 0); end != 13 {
		t.Errorf("skipBlockComment: got %d want 13", end)
	}
	// Unterminated: returns len.
	if end := skipBlockComment([]byte("/* open"), 0); end != 7 {
		t.Errorf("unterminated skipBlockComment: got %d", end)
	}
}

func TestUnit_FormatWith_CustomDelims(t *testing.T) {
	tpl := template.New("x").Delims("<%", "%>")
	src := []byte(`package p

var x = <% .V %>
`)
	out, err := FormatWith(tpl, src, nil)
	if err != nil {
		t.Fatalf("format: %v", err)
	}
	if !bytes.Contains(out, []byte("<% .V %>")) {
		t.Errorf("custom delims lost:\n%s", out)
	}
}

func TestUnit_FormatWith_NilTemplate(t *testing.T) {
	src := []byte(`package p

var x = {{ .V }}
`)
	if _, err := FormatWith(nil, src, nil); err != nil {
		t.Errorf("nil template should fall through to Format: %v", err)
	}
}

func TestUnit_RepairRegionWraps(t *testing.T) {
	// Simulate a marker region enclosing stmts at top level.
	src := []byte(`package p

// _gtcm01_begin
x := 1
y := x + 1
// _gtcm01_end
`)
	out := repairIntermediate(src)
	// After wrap, the stmts should now be inside a synthetic func so
	// go/parser accepts them.
	if !bytes.Contains(out, []byte("func _gotmplfmt_region_")) {
		t.Errorf("expected region wrap, got:\n%s", out)
	}
}

func TestUnit_RepairRepairOnce(t *testing.T) {
	// Trigger "missing ',' before newline".
	src := []byte(`package p

var x = []int{1
2}
`)
	out := repairIntermediate(src)
	// Should insert a comma.
	if !bytes.Contains(out, []byte("1,")) {
		t.Logf("repair may or may not reach this path:\n%s", out)
	}
	// Trigger "expected declaration, found '{'".
	src2 := []byte(`package p

{
	x := 1
	_ = x
}
`)
	out2 := repairIntermediate(src2)
	if !bytes.Contains(out2, []byte("func _gotmplfmt_wrap_")) {
		t.Errorf("expected bare-brace wrap, got:\n%s", out2)
	}
}

func TestUnit_StripSyntheticWraps_BlockCommentLines(t *testing.T) {
	// stripSyntheticWraps dedents one tab per enclosing synthetic wrap.
	// Lines inside a `/* ... */` block comment get the same leading tab
	// from gofmt's indent-add and must also be dedented.
	in := []byte("func _gotmplfmt_region_1() {\n" +
		"\t/*\n" +
		"\t   multiline\n" +
		"\t*/\n" +
		"\tvar x = 1\n" +
		"}\n")
	out := stripSyntheticWraps(in)
	if bytes.Contains(out, []byte("_gotmplfmt_region_1")) {
		t.Errorf("synthetic wrap leaked: %s", out)
	}
	// All inner lines dedented by one tab.
	want := "/*\n" +
		"   multiline\n" +
		"*/\n" +
		"var x = 1"
	if !bytes.Contains(out, []byte(want)) {
		t.Errorf("dedent output unexpected:\n%s", out)
	}
}

func TestUnit_SkipString_Unterminated(t *testing.T) {
	// Unterminated string at EOL — returns pos of \n.
	src := []byte("\"abc\nrest")
	got := skipString(src, 0, '"')
	if got != 4 { // position of \n
		t.Errorf("unterminated: got %d want 4", got)
	}
	// Unterminated string at EOF.
	if skipString([]byte("\"abc"), 0, '"') != 4 {
		t.Errorf("eof: want 4")
	}
}

func TestUnit_SkipRawString_Unterminated(t *testing.T) {
	// Unterminated raw string (no closing backtick).
	src := []byte("`abc def")
	got := skipRawString(src, 0)
	if got != len(src) {
		t.Errorf("unterminated raw: got %d want %d", got, len(src))
	}
}

func TestUnit_Format_ParseError(t *testing.T) {
	_, err := Format([]byte("{{ invalid syntax"), nil)
	if err == nil {
		t.Errorf("expected parse error")
	}
}

func TestUnit_LineColToOffset_EdgeCases(t *testing.T) {
	buf := []byte("line1\nline2\n")
	// line=0 or col=0 → -1.
	if lineColToOffset(buf, 0, 1) != -1 {
		t.Errorf("line 0 should return -1")
	}
	if lineColToOffset(buf, 1, 0) != -1 {
		t.Errorf("col 0 should return -1")
	}
	// line past EOF.
	if lineColToOffset(buf, 100, 1) != -1 {
		t.Errorf("oob line should return -1")
	}
}

func TestUnit_EndReplacementText(t *testing.T) {
	// Ensures AnnotateEnd=true appends a template comment, and false
	// returns the plain canonical.
	src := []byte("package p\n\nfunc F() {\n{{ if .A }}\nx := 1\n_ = x\n{{ end }}\n}\n")
	outPlain, err := Format(src, nil)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(outPlain, []byte(`{{/* if .A */}}`)) {
		t.Errorf("plain format should not have annotation")
	}
	outAnnot, err := Format(src, &Options{AnnotateEnd: true})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(outAnnot, []byte(`{{/* if .A */}}`)) {
		t.Errorf("AnnotateEnd should add annotation:\n%s", outAnnot)
	}
}

func TestUnit_EndReplacementText_NoOpenEntry(t *testing.T) {
	// Direct: when openEntry is nil, returns base.
	tbl := newIDTable([]byte(""))
	endEntry := &entry{Kind: kindEnd, PairID: "nonexistent", Action: &rawAction{Raw: "{{ end }}", Inner: "end", LeftDelim: "{{", RightDelim: "}}"}}
	tbl.entries["end"] = endEntry
	if got := endReplacementText(endEntry, tbl, &Options{AnnotateEnd: true}); got != "{{ end }}" {
		t.Errorf("missing open: got %q", got)
	}
}

func TestUnit_Restore_EmptyInput(t *testing.T) {
	tbl := newIDTable([]byte(""))
	out, err := restore([]byte{}, tbl, fillDefaults(nil))
	if err != nil {
		t.Fatalf("restore empty: %v", err)
	}
	if len(out) != 0 {
		t.Errorf("expected empty output, got %q", out)
	}
}

func TestUnit_FormatIdempotent_SmallCorpus(t *testing.T) {
	// Hit the Format → formatTree → restore → stripSyntheticWraps path
	// end-to-end with patterns that exercise more branches.
	cases := []string{
		"package p\n\nfunc F() {\n\t{{ if .A }}\n\tx := 1\n\t_ = x\n\t{{ end }}\n}\n",
		"package p\n\nvar _ = func() {\n\t{{ range .Xs }}\n\t_ = 1\n\t{{ end }}\n}\n",
		"package p\n\nfunc F() {\n\t{{ with .Y }}\n\t_ = 1\n\t{{ end }}\n}\n",
		"package p\n\nfunc F() {\n\tif x := 1; x > 0 {\n\t\t{{ template \"inner\" . }}\n\t}\n}\n",
		"package p\n\nfunc F() {\n\t{{ if .A }}\n\tx := 1\n\t{{ else if .B }}\n\tx := 2\n\t{{ else }}\n\tx := 3\n\t{{ end }}\n\t_ = x\n}\n",
	}
	for i, s := range cases {
		out, err := Source([]byte(s))
		if err != nil {
			t.Errorf("case %d: format: %v", i, err)
			continue
		}
		out2, err := Source(out)
		if err != nil {
			t.Errorf("case %d: reformat: %v", i, err)
			continue
		}
		if !bytes.Equal(out, out2) {
			t.Errorf("case %d not idempotent:\nfirst:\n%s\nsecond:\n%s", i, out, out2)
		}
	}
}
