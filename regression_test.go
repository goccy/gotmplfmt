package gotmplfmt

import (
	"bytes"
	"strings"
	"testing"
)

// TestRegression_NoTrailingCommaAfterProtoComment guards against gofmt
// silently inserting a trailing `,` after a `{{ .ProtoComment }}`-style
// action that sits at the end of a composite-literal entry.
//
// The pattern:
//
//	S{
//		Field: value, {{ .ProtoComment }}
//	}
//
// must round-trip verbatim. Previously the identifier substitution made
// gofmt treat the action as the last multi-line element and append a
// trailing comma.
func TestRegression_NoTrailingCommaAfterProtoComment(t *testing.T) {
	src := []byte(`package p

type Args struct {
	Name  string
	Value int
}

func F() *Args {
	return &Args{
		{{- range .Items }}
		{{ .Name }}: {{ .Value }}, {{ .ProtoComment }}
		{{- end }}
	}
}
`)
	out, err := Source(src)
	if err != nil {
		t.Fatalf("format: %v", err)
	}
	s := string(out)
	// The original `{{ .Value }}, {{ .ProtoComment }}` must be preserved
	// without an extra trailing comma after `{{ .ProtoComment }}`.
	if !strings.Contains(s, `{{ .Value }}, {{ .ProtoComment }}`) {
		t.Errorf("expected `{{ .Value }}, {{ .ProtoComment }}` unchanged\noutput:\n%s", s)
	}
	if strings.Contains(s, `{{ .ProtoComment }},`) {
		t.Errorf("unexpected trailing `,` after ProtoComment\noutput:\n%s", s)
	}
	// Also must be idempotent.
	out2, err := Source(out)
	if err != nil {
		t.Fatalf("idempotent reformat: %v", err)
	}
	if !bytes.Equal(out, out2) {
		t.Errorf("not idempotent:\nfirst:\n%s\nsecond:\n%s", out, out2)
	}
}

// TestRegression_NoTrailingCommaAfterProtoComment_ReturnIsSafe ensures the
// fix for the ProtoComment case doesn't over-trigger and corrupt multi-value
// return statements, which look superficially similar (`, ACTION` at the
// end of a line) but are expression positions, not composite-literal
// trailing comments.
func TestRegression_NoTrailingCommaAfterProtoComment_ReturnIsSafe(t *testing.T) {
	src := []byte(`package p

func F() (int, int) {
	return {{ .A }}, {{ .B }}
}
`)
	out, err := Source(src)
	if err != nil {
		t.Fatalf("format: %v", err)
	}
	s := string(out)
	if !strings.Contains(s, `return {{ .A }}, {{ .B }}`) {
		t.Errorf("return ... , ... was rewritten\noutput:\n%s", s)
	}
}

// TestRegression_BlockCommentContentNotReindented guards against gofmt
// adding alignment spaces inside a `/* ... */` block comment that contains
// a template action.
//
// Input:
//
//	/*
//	{{ .ProtoComment }}
//	*/
//
// Previously gofmt would re-align the inner line to match the `/*` column,
// producing `   {{ .ProtoComment }}`. The fix replaces the whole block
// comment with a single-line opaque token before gofmt sees it.
func TestRegression_BlockCommentContentNotReindented(t *testing.T) {
	src := []byte(`{{ define "x" }}
{{- $def := . }}
/*
{{ .ProtoComment }}
*/
def := func(ctx context.Context) error {
	return nil
}
{{ end }}
`)
	out, err := Source(src)
	if err != nil {
		t.Fatalf("format: %v", err)
	}
	s := string(out)
	// Must contain the exact block-comment content — no injected spaces on
	// the `{{ .ProtoComment }}` line.
	want := "/*\n{{ .ProtoComment }}\n*/"
	if !strings.Contains(s, want) {
		t.Errorf("block comment content was reformatted:\nwant contain: %q\nout:\n%s", want, s)
	}
	out2, err := Source(out)
	if err != nil {
		t.Fatalf("idempotent reformat: %v", err)
	}
	if !bytes.Equal(out, out2) {
		t.Errorf("not idempotent:\nfirst:\n%s\nsecond:\n%s", out, out2)
	}
}

// TestRegression_BlockCommentTopLevel verifies the opaque-block substitution
// works even when the `/* ... */` with a template action is at Go top level
// (not inside a function).
func TestRegression_BlockCommentTopLevel(t *testing.T) {
	src := []byte(`package p

/* outer {{ .X }} inner */
var y = 1
`)
	out, err := Source(src)
	if err != nil {
		t.Fatalf("format: %v", err)
	}
	s := string(out)
	if !strings.Contains(s, `/* outer {{ .X }} inner */`) {
		t.Errorf("top-level block comment damaged:\n%s", s)
	}
}

// TestRegression_BlockCommentMultilineTopLevel covers the same pattern as
// the define-body case above but at Go top level.
func TestRegression_BlockCommentMultilineTopLevel(t *testing.T) {
	src := []byte(`package p

/*
{{ .Doc }}
*/
func F() {}
`)
	out, err := Source(src)
	if err != nil {
		t.Fatalf("format: %v", err)
	}
	s := string(out)
	want := "/*\n{{ .Doc }}\n*/"
	if !strings.Contains(s, want) {
		t.Errorf("multi-line top-level block comment was reformatted:\nwant contain: %q\nout:\n%s", want, s)
	}
	out2, err := Source(out)
	if err != nil {
		t.Fatalf("idempotent reformat: %v", err)
	}
	if !bytes.Equal(out, out2) {
		t.Errorf("not idempotent:\nfirst:\n%s\nsecond:\n%s", out, out2)
	}
}

// TestRegression_BreakContinue guards against parse.BreakNode /
// parse.ContinueNode being ignored by the substitution walker, which
// previously let the raw `{{ break }}` / `{{ continue }}` text reach gofmt.
// gofmt interprets the `{{` and `}}` as plain Go braces, silently
// mangling `{{ break }}` into `{ { break } }`.
func TestRegression_BreakContinue(t *testing.T) {
	src := []byte(`package p

func F() {
	{{ range .Items }}
	x := 1
	{{ break }}
	{{ continue }}
	y := x
	{{ end }}
}
`)
	out, err := Source(src)
	if err != nil {
		t.Fatalf("format: %v", err)
	}
	s := string(out)
	if !strings.Contains(s, `{{ break }}`) {
		t.Errorf("`{{ break }}` was not preserved:\n%s", s)
	}
	if !strings.Contains(s, `{{ continue }}`) {
		t.Errorf("`{{ continue }}` was not preserved:\n%s", s)
	}
	if strings.Contains(s, `{ { break`) || strings.Contains(s, `{ { continue`) {
		t.Errorf("break/continue was mangled into separate Go braces:\n%s", s)
	}
}
