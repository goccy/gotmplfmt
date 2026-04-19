package gotmplfmt

import (
	"testing"
	"text/template"
)

func TestPhase1_SimpleInline(t *testing.T) {
	in := `package foo

func Bar() {
x:={{.Val}}+1
_ = x
}
`
	want := `package foo

func Bar() {
	x := {{ .Val }} + 1
	_ = x
}
`
	got, err := Source([]byte(in))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(got) != want {
		t.Errorf("output mismatch\nGOT:\n%s\nWANT:\n%s", got, want)
	}
}

func TestPhase1_IfInFuncBody(t *testing.T) {
	in := `package foo

func Bar() {
{{ if .Cond }}
x := {{ .Val }}
_ = x
{{ end }}
}
`
	got, err := Source([]byte(in))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Basic round-trip: the {{ if }} and {{ end }} actions should survive and
	// the body should remain indented.
	out := string(got)
	t.Logf("output:\n%s", out)
	if !contains(out, "{{ if .Cond }}") {
		t.Errorf("expected {{ if .Cond }} preserved, got:\n%s", out)
	}
	if !contains(out, "{{ end }}") {
		t.Errorf("expected {{ end }} preserved, got:\n%s", out)
	}
}

func TestPhase1_RangeInFuncBody(t *testing.T) {
	in := `package foo

func Bar() {
{{ range .Items }}
_ = 1
{{ end }}
}
`
	got, err := Source([]byte(in))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := string(got)
	t.Logf("output:\n%s", out)
	if !contains(out, "{{ range .Items }}") {
		t.Errorf("expected {{ range .Items }} preserved, got:\n%s", out)
	}
}

// Policy: the body of a top-level {{ if }} is not extra-indented (Go's natural
// indent is preserved). Top-level declarations normally sit at column 0, so
// template structures must not introduce extra indent.
func TestIndent_TopLevelIfNotIndented(t *testing.T) {
	in := `package foo

{{ if .A }}
import "fmt"
{{ end }}
`
	got, err := Source([]byte(in))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := string(got)
	t.Logf("output:\n%s", out)
	if !contains(out, "{{ if .A }}") {
		t.Errorf("expected {{ if .A }} preserved:\n%s", out)
	}
	if !contains(out, "{{ end }}") {
		t.Errorf("expected {{ end }} preserved:\n%s", out)
	}
	// The body lives at column 0 (the natural indent of top-level Go decls).
	if !contains(out, "\nimport \"fmt\"") {
		t.Errorf("expected 'import \"fmt\"' at column 0:\n%s", out)
	}
	// No tab-indented import line should exist.
	if contains(out, "\timport \"fmt\"") {
		t.Errorf("top-level import should NOT be indented with a tab:\n%s", out)
	}
}

// Policy: when template syntax sits inside Go's if/for/func, the template
// action itself is indented at the surrounding Go indent level. Go's natural
// indentation still applies to the Go code around the action.
func TestIndent_TemplateInsideGoIf(t *testing.T) {
	in := `package foo

func F(cond bool) {
if cond {
{{ .Action }}
x := 1
_ = x
}
}
`
	got, err := Source([]byte(in))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := string(got)
	t.Logf("output:\n%s", out)
	// {{ .Action }} sits inside Go's if body, so it must be indented by two tabs.
	if !contains(out, "\t\t{{ .Action }}") {
		t.Errorf("expected {{ .Action }} indented at Go's if body level (tab 2):\n%s", out)
	}
}

// Template syntax itself does not contribute indentation. A {{ if }} inside a
// Go if body sits at tab 2 (matching the Go if body), and its body stays at
// the same tab 2 (no template-induced extra indent).
func TestIndent_TemplateIfInsideGoIf(t *testing.T) {
	in := `package foo

func F(cond bool) {
if cond {
{{ if .Flag }}
x := 1
_ = x
{{ end }}
}
}
`
	got, err := Source([]byte(in))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := string(got)
	t.Logf("output:\n%s", out)
	// {{ if .Flag }} is inside Go's if body, so it sits at tab 2.
	if !contains(out, "\t\t{{ if .Flag }}") {
		t.Errorf("expected {{ if .Flag }} indented at Go's if body level (tab 2):\n%s", out)
	}
	// The body `x := 1` receives no template-induced extra indent and stays at tab 2.
	if !contains(out, "\t\tx := 1") {
		t.Errorf("expected body 'x := 1' at same tab 2 as {{ if }} (no template-induced indent):\n%s", out)
	}
	// The body must not land at tab 3 (no Go-syntax conversion in marker mode).
	if contains(out, "\t\t\tx := 1") {
		t.Errorf("body should NOT be extra-indented by template structure:\n%s", out)
	}
	// {{ end }} also sits at tab 2.
	if !contains(out, "\t\t{{ end }}") {
		t.Errorf("expected {{ end }} at tab 2:\n%s", out)
	}
}

// Even with Go structures (if/for) nested inside template structures, Go's
// natural indentation is preserved; template {{ range }} adds no extra indent.
func TestIndent_GoIfInsideTemplateRange(t *testing.T) {
	in := `package foo

func F() {
{{ range .Items }}
if x > 0 {
fmt.Println(x)
}
{{ end }}
}
`
	got, err := Source([]byte(in))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := string(got)
	t.Logf("output:\n%s", out)
	// {{ range .Items }} sits inside the func body (tab 1).
	if !contains(out, "\t{{ range .Items }}") {
		t.Errorf("expected {{ range .Items }} at tab 1:\n%s", out)
	}
	// `if x > 0 {` also sits at tab 1 (no template-induced indent).
	if !contains(out, "\tif x > 0 {") {
		t.Errorf("expected 'if x > 0 {' at tab 1 (no template-induced indent):\n%s", out)
	}
	// `fmt.Println` sits inside Go's if body, so it gets Go's natural tab 2.
	if !contains(out, "\t\tfmt.Println(x)") {
		t.Errorf("expected 'fmt.Println(x)' at tab 2 (Go if's natural body indent):\n%s", out)
	}
	// It must not land at tab 3.
	if contains(out, "\t\t\tfmt.Println(x)") {
		t.Errorf("template range should not add extra indent to Go's if body:\n%s", out)
	}
}

// When a top-level {{ if }} wraps a Go func, the func declaration itself stays
// at column 0 (top level) and statements inside the func receive Go's natural indent.
func TestIndent_TopLevelIfContainingFunc(t *testing.T) {
	in := `package foo

{{ if .WithHelper }}
func Helper() int {
return 42
}
{{ end }}
`
	got, err := Source([]byte(in))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := string(got)
	t.Logf("output:\n%s", out)
	// {{ if .WithHelper }} sits at column 0.
	if !contains(out, "\n{{ if .WithHelper }}") {
		t.Errorf("expected {{ if .WithHelper }} at column 0:\n%s", out)
	}
	// func Helper() is a top-level decl and also sits at column 0.
	if !contains(out, "\nfunc Helper() int {") {
		t.Errorf("expected 'func Helper()' at column 0:\n%s", out)
	}
	// `return 42` sits inside the Go func body, so it receives tab 1.
	if !contains(out, "\treturn 42") {
		t.Errorf("expected 'return 42' indented at tab 1 (Go func body):\n%s", out)
	}
}

// {{ range }} inside a struct body also adds no extra indent.
func TestIndent_StructBodyNoExtraIndent(t *testing.T) {
	in := `package foo

type X struct {
{{ range .Fields }}
{{ .Name }} {{ .Type }}
{{ end }}
}
`
	got, err := Source([]byte(in))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := string(got)
	t.Logf("output:\n%s", out)
	// {{ range .Fields }} sits at struct body indent (tab 1).
	if !contains(out, "\t{{ range .Fields }}") {
		t.Errorf("expected {{ range }} at struct body indent (tab 1):\n%s", out)
	}
	// {{ .Name }} {{ .Type }} stays at tab 1 (no extra indent).
	if !contains(out, "\t{{ .Name }} {{ .Type }}") {
		t.Errorf("expected field line at tab 1 (no extra indent):\n%s", out)
	}
	// No tab-2 lines should exist.
	if contains(out, "\t\t{{ .Name }}") {
		t.Errorf("struct body range should NOT add extra indent:\n%s", out)
	}
}

// One-liner `{{ if }} x {{ else }} y {{ end }}` is supported. When not at a
// statement position (in an expression / mixed with other code on the same line
// / inside a top-level initializer), the whole block is kept verbatim via the
// opaque-block mode.
func TestInline_IfElseEndOneLiner(t *testing.T) {
	in := `package foo

var x = {{ if .A }}1{{ else }}2{{ end }}
`
	got, err := Source([]byte(in))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := string(got)
	t.Logf("output:\n%s", out)
	if !contains(out, `{{ if .A }}1{{ else }}2{{ end }}`) {
		t.Errorf("expected inline if/else/end preserved verbatim:\n%s", out)
	}
}

func TestInline_RangeInExpr(t *testing.T) {
	in := `package foo

var xs = []int{ {{ range .Items }}{{ . }},{{ end }} }
`
	got, err := Source([]byte(in))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := string(got)
	t.Logf("output:\n%s", out)
	if !contains(out, `{{ range .Items }}{{ . }},{{ end }}`) {
		t.Errorf("expected inline range preserved verbatim:\n%s", out)
	}
}

// Idempotent: formatting an inline one-liner twice yields the same output.
func TestInline_IdempotentOneLiner(t *testing.T) {
	in := `package foo

var x = {{ if .A }}1{{ else }}2{{ end }}
`
	first, err := Source([]byte(in))
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	second, err := Source(first)
	if err != nil {
		t.Fatalf("second: %v", err)
	}
	if string(first) != string(second) {
		t.Errorf("not idempotent:\nfirst:\n%s\nsecond:\n%s", first, second)
	}
}

// When AnnotateEnd is true, each {{ end }} is followed by a template comment
// describing the matching open action, like `{{ end }}{{/* range .Types */}}`.
func TestAnnotateEnd_Range(t *testing.T) {
	in := `package foo

type Types struct {
{{ range .Types }}
{{ .Name }} {{ .Kind }}
{{ end }}
}
`
	got, err := Format([]byte(in), &Options{AnnotateEnd: true})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := string(got)
	t.Logf("output:\n%s", out)
	if !contains(out, `{{ end }}{{/* range .Types */}}`) {
		t.Errorf("expected annotated end for range:\n%s", out)
	}
}

func TestAnnotateEnd_If(t *testing.T) {
	in := `package foo

func F(cond bool) {
{{ if .Cond }}
x := 1
_ = x
{{ end }}
}
`
	got, err := Format([]byte(in), &Options{AnnotateEnd: true})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := string(got)
	t.Logf("output:\n%s", out)
	if !contains(out, `{{ end }}{{/* if .Cond */}}`) {
		t.Errorf("expected annotated end for if:\n%s", out)
	}
}

func TestAnnotateEnd_With(t *testing.T) {
	in := `package foo

{{ with .User }}
var X = 42
{{ end }}
`
	got, err := Format([]byte(in), &Options{AnnotateEnd: true})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := string(got)
	t.Logf("output:\n%s", out)
	if !contains(out, `{{ end }}{{/* with .User */}}`) {
		t.Errorf("expected annotated end for with:\n%s", out)
	}
}

// When AnnotateEnd is false (the default) the output keeps a plain {{ end }}.
func TestAnnotateEnd_Disabled(t *testing.T) {
	in := `package foo

type X struct {
{{ range .Fields }}
{{ .Name }} {{ .Type }}
{{ end }}
}
`
	got, err := Format([]byte(in), nil) // AnnotateEnd is false (default)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := string(got)
	t.Logf("output:\n%s", out)
	if contains(out, `{{/*`) {
		t.Errorf("expected NO annotation when AnnotateEnd is false:\n%s", out)
	}
}

// The annotation must not change the rendered output: rendering with and
// without AnnotateEnd must produce byte-identical results (the annotation is
// a template comment which emits nothing).
func TestAnnotateEnd_RenderUnchanged(t *testing.T) {
	in := `package foo

var X = []string{
{{ range .Items }}
"{{ . }}",
{{ end }}
}
`
	data := map[string][]string{"Items": {"a", "b", "c"}}

	fmtWithAnn, err := Format([]byte(in), &Options{AnnotateEnd: true})
	if err != nil {
		t.Fatalf("format error: %v", err)
	}
	if !contains(string(fmtWithAnn), "{{/* range .Items */}}") {
		t.Errorf("expected annotation present:\n%s", fmtWithAnn)
	}

	fmtNoAnn, err := Format([]byte(in), nil)
	if err != nil {
		t.Fatalf("format no-ann error: %v", err)
	}

	withAnnRendered, err := renderTemplate(string(fmtWithAnn), data)
	if err != nil {
		t.Fatalf("render with-ann: %v", err)
	}
	noAnnRendered, err := renderTemplate(string(fmtNoAnn), data)
	if err != nil {
		t.Fatalf("render no-ann: %v", err)
	}
	// Template comments render to nothing, so the rendered output must be byte-identical.
	if string(withAnnRendered) != string(noAnnRendered) {
		t.Errorf("annotation comment must not affect render output\nwith-ann: %q\nno-ann:   %q", withAnnRendered, noAnnRendered)
	}
}

// Nested blocks get nested annotations
func TestAnnotateEnd_Nested(t *testing.T) {
	in := `package foo

func F() {
{{ range .Outer }}
{{ if .Cond }}
x := 1
_ = x
{{ end }}
{{ end }}
}
`
	got, err := Format([]byte(in), &Options{AnnotateEnd: true})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := string(got)
	t.Logf("output:\n%s", out)
	if !contains(out, `{{ end }}{{/* if .Cond */}}`) {
		t.Errorf("expected annotated inner end (if .Cond):\n%s", out)
	}
	if !contains(out, `{{ end }}{{/* range .Outer */}}`) {
		t.Errorf("expected annotated outer end (range .Outer):\n%s", out)
	}
}

// A {{ define }} whose body is statement-level (no top-level Go declarations)
// is wrapped in a synthetic func during substitution so it parses as Go.
func TestDefine_StatementBody(t *testing.T) {
	in := `{{- define "doStuff" }}
{{- $x := .Value }}
ret := foo()
if ret > 0 {
	fmt.Println(ret)
}
return ret, nil
{{- end }}
`
	got, err := Source([]byte(in))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := string(got)
	t.Logf("output:\n%s", out)
	if !contains(out, `{{- define "doStuff" }}`) && !contains(out, `{{ define "doStuff" }}`) {
		t.Errorf("expected define preserved:\n%s", out)
	}
	if !contains(out, `{{- end }}`) && !contains(out, `{{ end }}`) {
		t.Errorf("expected end preserved:\n%s", out)
	}
}

// Chained {{ else if }} (with more than one else-if branch) must format
// without swallowing interior substitutions.
func TestElseIf_Chain(t *testing.T) {
	in := `package foo
func F(x int) int {
{{ if .A }}
return 1
{{ else if .B }}
return 2
{{ else if .C }}
return 3
{{ else }}
return 4
{{ end }}
}
`
	got, err := Source([]byte(in))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := string(got)
	t.Logf("output:\n%s", out)
	for _, kw := range []string{"{{ if .A }}", "{{ else if .B }}", "{{ else if .C }}", "{{ else }}", "{{ end }}"} {
		if !contains(out, kw) {
			t.Errorf("expected %q preserved:\n%s", kw, out)
		}
	}
}

// A trailing inline action on the same line as Go code (typically producing a
// Go comment at render time) is rewritten to a Go block comment so that the
// intermediate Go parses.
func TestTrailingCommentAction(t *testing.T) {
	in := `package foo
func F() {
x, err := s.Call(ctx) {{ .ProtoComment }}
_ = x
_ = err
}
`
	got, err := Source([]byte(in))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := string(got)
	t.Logf("output:\n%s", out)
	if !contains(out, `{{ .ProtoComment }}`) {
		t.Errorf("expected {{ .ProtoComment }} preserved:\n%s", out)
	}
}

// {{ define }} blocks also get annotated {{ end }}.
func TestAnnotateEnd_Define(t *testing.T) {
	in := `{{- define "myHelper" }}
func Helper() {
	x := 1
	_ = x
}
{{- end }}
`
	got, err := Format([]byte(in), &Options{AnnotateEnd: true})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := string(got)
	t.Logf("output:\n%s", out)
	if !contains(out, `{{ end }}{{/* define "myHelper" */}}`) && !contains(out, `{{- end }}{{/* define "myHelper" */}}`) {
		t.Errorf("expected annotated end for define:\n%s", out)
	}
}

func TestPhase3_StructBodyRange(t *testing.T) {
	in := `package foo

type X struct {
{{ range .Fields }}
{{ .Name }} {{ .Type }}
{{ end }}
}
`
	got, err := Source([]byte(in))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := string(got)
	t.Logf("output:\n%s", out)
	if !contains(out, "{{ range .Fields }}") {
		t.Errorf("expected {{ range .Fields }} preserved:\n%s", out)
	}
}

func TestPhase4_TrimMarkers(t *testing.T) {
	in := `package foo

func Bar() {
	{{- if .A -}}
	x := {{- .Val -}}
	{{- end -}}
}
`
	got, err := Source([]byte(in))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := string(got)
	t.Logf("output:\n%s", out)
	if !contains(out, "{{-") {
		t.Errorf("expected {{- preserved:\n%s", out)
	}
	if !contains(out, "-}}") {
		t.Errorf("expected -}} preserved:\n%s", out)
	}
}

func TestPhase4_TemplateComment(t *testing.T) {
	in := `package foo

func Bar() {
	{{/* this is a comment */}}
	x := 1
	_ = x
}
`
	got, err := Source([]byte(in))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := string(got)
	t.Logf("output:\n%s", out)
	if !contains(out, "{{/* this is a comment */}}") {
		t.Errorf("expected template comment preserved:\n%s", out)
	}
}

func TestPhase4_Template(t *testing.T) {
	in := `package foo

func Bar() {
{{ template "header" .Data }}
_ = 1
}
`
	got, err := Source([]byte(in))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := string(got)
	t.Logf("output:\n%s", out)
	if !contains(out, `{{ template "header" .Data }}`) {
		t.Errorf("expected template invocation preserved:\n%s", out)
	}
}

func TestPhase5_CustomDelims(t *testing.T) {
	in := `package foo

func Bar() {
<% if .Cond %>
x:=1
<% end %>
}
`
	got, err := Format([]byte(in), &Options{LeftDelim: "<%", RightDelim: "%>"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := string(got)
	t.Logf("output:\n%s", out)
	if !contains(out, "<% if .Cond %>") {
		t.Errorf("expected <%% if .Cond %%> preserved:\n%s", out)
	}
	if !contains(out, "<% end %>") {
		t.Errorf("expected <%% end %%> preserved:\n%s", out)
	}
}

func TestPhase5_FormatWith(t *testing.T) {
	in := `package foo

func Bar() {
<% if .Cond %>
x:=1
<% end %>
}
`
	// Pass a *Template that the caller will configure (e.g. with .Delims).
	t1 := template.New("x")
	got, err := FormatWith(t1, []byte(in), &Options{LeftDelim: "<%", RightDelim: "%>"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := string(got)
	t.Logf("output:\n%s", out)
	if !contains(out, "<% if .Cond %>") {
		t.Errorf("expected <%% if .Cond %%> preserved:\n%s", out)
	}
}

// FormatWith with a pre-loaded *template.Template resolves {{ template }}
// cross-references just like ParseFS would. The formatted output preserves
// the {{ template }} invocation and formats the surrounding Go code.
func TestFormatWith_ParseFS(t *testing.T) {
	header := `{{- define "header" -}}
// Code generated; DO NOT EDIT.
package foo
{{- end -}}`
	main := `{{ template "header" . }}

import "fmt"

func main() {
{{ if .WithLog }}
fmt.Println("hello")
{{ end }}
}
`
	// Simulate ParseFS: parse associated templates into a *template.Template.
	base := template.New("main")
	if _, err := base.New("header").Parse(header); err != nil {
		t.Fatalf("parse header: %v", err)
	}
	got, err := FormatWith(base, []byte(main), nil)
	if err != nil {
		t.Fatalf("FormatWith error: %v", err)
	}
	out := string(got)
	t.Logf("output:\n%s", out)
	if !contains(out, `{{ template "header" . }}`) {
		t.Errorf("expected {{ template \"header\" . }} preserved:\n%s", out)
	}
	if !contains(out, `fmt.Println("hello")`) {
		t.Errorf("expected fmt.Println preserved:\n%s", out)
	}
}

func TestPhase1_Idempotent(t *testing.T) {
	in := `package foo

func Bar() {
{{ if .Cond }}
x := {{ .Val }}
_ = x
{{ end }}
}
`
	first, err := Source([]byte(in))
	if err != nil {
		t.Fatalf("first format error: %v", err)
	}
	second, err := Source(first)
	if err != nil {
		t.Fatalf("second format error: %v", err)
	}
	if string(first) != string(second) {
		t.Errorf("not idempotent\nfirst:\n%s\nsecond:\n%s", first, second)
	}
}

func contains(s, sub string) bool {
	return len(sub) == 0 || indexOf(s, sub) >= 0
}

func indexOf(s, sub string) int {
	n, m := len(s), len(sub)
	for i := 0; i+m <= n; i++ {
		if s[i:i+m] == sub {
			return i
		}
	}
	return -1
}
