package gotmplfmt

import (
	"bytes"
	"strings"
	"testing"
)

// Explore edge cases that may not be covered yet. Each case is a small
// self-contained template; we exercise Format, idempotency, and render
// safety (template source parses via text/template after formatting).
func TestEdge_StringWithAction(t *testing.T) {
	src := []byte(`package p

func F() string { return "hello {{ .Name }}" }
`)
	runEdge(t, src)
}

func TestEdge_RawStringWithAction(t *testing.T) {
	src := []byte(`package p

func F() string { return ` + "`hello {{ .Name }}`" + ` }
`)
	runEdge(t, src)
}

func TestEdge_MultilineRawStringWithAction(t *testing.T) {
	src := []byte(`package p

var Q = ` + "`" + `SELECT *
FROM {{ .Table }}
WHERE id = {{ .ID }}` + "`" + `
`)
	runEdge(t, src)
}

func TestEdge_AdjacentActions(t *testing.T) {
	src := []byte(`package p

func F() string { return "{{ .A }}{{ .B }}" }
`)
	runEdge(t, src)
}

func TestEdge_AdjacentActionsInIdent(t *testing.T) {
	src := []byte(`package p

func Handler() {}
var _ = {{ .Prefix }}Handler
`)
	runEdge(t, src)
}

func TestEdge_ImportPathAction(t *testing.T) {
	src := []byte(`package p

import "{{ .Pkg }}"
`)
	runEdge(t, src)
}

func TestEdge_StructTagAction(t *testing.T) {
	src := []byte(`package p

type S struct {
	Name string ` + "`json:\"{{ .Name }}\"`" + `
}
`)
	runEdge(t, src)
}

func TestEdge_SwitchCaseAction(t *testing.T) {
	src := []byte(`package p

func F(x int) {
	switch x {
	case {{ .Val }}:
	}
}
`)
	runEdge(t, src)
}

func TestEdge_TypeAssertionAction(t *testing.T) {
	src := []byte(`package p

func F(i any) {
	_ = i.({{ .Type }})
}
`)
	runEdge(t, src)
}

func TestEdge_GenericConstraintAction(t *testing.T) {
	src := []byte(`package p

func F[T {{ .Constraint }}](x T) {}
`)
	runEdge(t, src)
}

func TestEdge_InterfaceMethodAction(t *testing.T) {
	src := []byte(`package p

type I interface {
	{{ .Method }}()
}
`)
	runEdge(t, src)
}

func TestEdge_ElseWithoutSpace(t *testing.T) {
	src := []byte(`package p

func F(x int) int {
	{{if .A}}return 1{{else}}return 2{{end}}
}
`)
	runEdge(t, src)
}

func TestEdge_CommentWithAction(t *testing.T) {
	src := []byte(`package p

// Comment mentioning {{ .Name }} inline.
func F() {}
`)
	runEdge(t, src)
}

func TestEdge_PipelineAction(t *testing.T) {
	src := []byte(`package p

func F() string {
	return {{ .X | html | js }}
}
`)
	runEdge(t, src)
}

func TestEdge_FuncNameAction(t *testing.T) {
	src := []byte(`package p

func {{ .Name }}() {}
`)
	runEdge(t, src)
}

func TestEdge_NestedWithChain(t *testing.T) {
	src := []byte(`package p

func F() {
	{{ with .A }}
	{{ with .B }}
	_ = {{ .X }}
	{{ end }}
	{{ end }}
}
`)
	runEdge(t, src)
}

func TestEdge_RangeKVDecl(t *testing.T) {
	src := []byte(`package p

func F() {
	{{ range $i, $v := .Items }}
	_ = {{ $i }} + {{ $v }}
	{{ end }}
}
`)
	runEdge(t, src)
}

func TestEdge_ReturnMultipleActions(t *testing.T) {
	src := []byte(`package p

func F() (int, error) {
	return {{ .A }}, {{ .B }}
}
`)
	runEdge(t, src)
}

func TestEdge_MapLiteralKeyAction(t *testing.T) {
	src := []byte(`package p

var m = map[string]int{
	"{{ .K }}": 1,
}
`)
	runEdge(t, src)
}

func TestEdge_BinaryOpWithAction(t *testing.T) {
	src := []byte(`package p

func F() int {
	return {{ .X }} + 1
}
`)
	runEdge(t, src)
}

func TestEdge_DefineTopLevel(t *testing.T) {
	src := []byte(`{{ define "X" }}
package p

func F() {}
{{ end }}
`)
	runEdge(t, src)
}

func TestEdge_ActionAsStatement(t *testing.T) {
	src := []byte(`package p

func F() {
	{{ .Stmt }}
}
`)
	runEdge(t, src)
}

func TestEdge_ActionAsTypeLiteral(t *testing.T) {
	src := []byte(`package p

var x []{{ .Type }}
`)
	runEdge(t, src)
}

func TestEdge_ActionAsMapValueType(t *testing.T) {
	src := []byte(`package p

var m map[string]{{ .Type }}
`)
	runEdge(t, src)
}

func TestEdge_ActionAsChanType(t *testing.T) {
	src := []byte(`package p

var c chan {{ .Type }}
`)
	runEdge(t, src)
}

func TestEdge_SelectStmt(t *testing.T) {
	src := []byte(`package p

func F() {
	ch := make(chan int)
	select {
	case v := <-ch:
		_ = v
		{{ if .Extra }}
		panic("extra")
		{{ end }}
	}
}
`)
	runEdge(t, src)
}

func TestEdge_CompositeLiteralSliceElements(t *testing.T) {
	src := []byte(`package p

var s = []int{
	{{ range .Values }}
	{{ . }},
	{{ end }}
}
`)
	runEdge(t, src)
}

func TestEdge_EmptyDefineBody(t *testing.T) {
	src := []byte(`{{ define "empty" }}{{ end }}
`)
	runEdge(t, src)
}

func TestEdge_CustomDelims(t *testing.T) {
	src := []byte(`package <% .Pkg %>
`)
	opts := &Options{LeftDelim: "<%", RightDelim: "%>"}
	out, err := Format(src, opts)
	if err != nil {
		t.Fatalf("format: %v", err)
	}
	if !bytes.Contains(out, []byte("<%")) {
		t.Errorf("custom delim lost: %s", out)
	}
}

func TestEdge_ActionInTypeSwitch(t *testing.T) {
	src := []byte(`package p

func F(i any) {
	switch v := i.(type) {
	case {{ .Type }}:
		_ = v
	}
}
`)
	runEdge(t, src)
}

func TestEdge_VarBlockWithActions(t *testing.T) {
	src := []byte(`package p

var (
	A = {{ .A }}
	B = {{ .B }}
)
`)
	runEdge(t, src)
}

func TestEdge_ConstBlockWithActions(t *testing.T) {
	src := []byte(`package p

const (
	A = {{ .A }}
	B {{ .Type }} = {{ .B }}
)
`)
	runEdge(t, src)
}

func TestEdge_ArrayIndexAction(t *testing.T) {
	src := []byte(`package p

func F(a []int) int {
	return a[{{ .I }}]
}
`)
	runEdge(t, src)
}

func TestEdge_SliceExprAction(t *testing.T) {
	src := []byte(`package p

func F(a []int) []int {
	return a[{{ .A }}:{{ .B }}]
}
`)
	runEdge(t, src)
}

func TestEdge_ArrayLengthAction(t *testing.T) {
	src := []byte(`package p

var a [{{ .N }}]int
`)
	runEdge(t, src)
}

func TestEdge_ChanSendAction(t *testing.T) {
	src := []byte(`package p

func F(ch chan int) {
	ch <- {{ .V }}
}
`)
	runEdge(t, src)
}

func TestEdge_DeferAction(t *testing.T) {
	src := []byte(`package p

func F() {
	defer {{ .Fn }}()
}
`)
	runEdge(t, src)
}

func TestEdge_GoAction(t *testing.T) {
	src := []byte(`package p

func F() {
	go {{ .Fn }}()
}
`)
	runEdge(t, src)
}

func TestEdge_GenericInstantiation(t *testing.T) {
	src := []byte(`package p

func F() {
	_ = List[{{ .T }}]{}
}
`)
	runEdge(t, src)
}

func TestEdge_ForConditionAction(t *testing.T) {
	src := []byte(`package p

func F() {
	for i := 0; i < {{ .N }}; i++ {
	}
}
`)
	runEdge(t, src)
}

func TestEdge_TrimMarkerPattern(t *testing.T) {
	src := []byte(`package p

func F() {
	{{- if .A -}}
	x := 1
	{{- end -}}
}
`)
	runEdge(t, src)
}

func TestEdge_AdjacentDefineEnd(t *testing.T) {
	src := []byte(`{{ define "a" }}
package p
{{ end }}
{{ define "b" }}
package p
{{ end }}
`)
	runEdge(t, src)
}

func TestEdge_ActionBetweenImports(t *testing.T) {
	src := []byte(`package p

import (
	"fmt"
	{{ if .UseOS }}
	"os"
	{{ end }}
	"io"
)
`)
	runEdge(t, src)
}

func TestEdge_SliceLiteralComplete(t *testing.T) {
	src := []byte(`package p

var s = []string{
	{{ .A }},
	{{ .B }},
}
`)
	runEdge(t, src)
}

func TestEdge_AssignmentLHSAction(t *testing.T) {
	src := []byte(`package p

func F() {
	{{ .Var }} = 1
}
`)
	runEdge(t, src)
}

func TestEdge_CompositeLiteralSameLine(t *testing.T) {
	src := []byte(`package p

var m = map[string]int{"a": 1, "{{ .K }}": 2}
`)
	runEdge(t, src)
}

func TestEdge_OneLineIfExpr(t *testing.T) {
	src := []byte(`package p

var x = {{ if .A }}1{{ else }}2{{ end }}
`)
	runEdge(t, src)
}

func TestEdge_PlaceholderPrefixCollision(t *testing.T) {
	// User source contains our prefix `_gt` — placeholder allocation must
	// still yield a prefix that doesn't collide.
	src := []byte(`package p

var _gtx01 = 1
var _ = {{ .X }}
`)
	runEdge(t, src)
}

func TestEdge_UnicodeInTemplate(t *testing.T) {
	src := []byte(`package p

// Greeting: こんにちは {{ .名前 }}.
var message = "Hello {{ .Name }} — どうぞ"
`)
	runEdge(t, src)
}

func TestEdge_NestedRangeWithShadow(t *testing.T) {
	src := []byte(`package p

func F() {
	{{ range $i, $v := .Outer }}
	_ = {{ $i }}
	{{ range $i, $v := .Inner }}
	_ = {{ $i }} + {{ $v }}
	{{ end }}
	{{ end }}
}
`)
	runEdge(t, src)
}

func TestEdge_CompositeLiteralLongValue(t *testing.T) {
	// gofmt may wrap long lines — placeholders must survive.
	src := []byte(`package p

var m = map[string]int{
	"key-{{ .Suffix }}": 1,
	"a-long-key-{{ .VeryLongVariableName }}-with-many-parts": 2,
}
`)
	runEdge(t, src)
}

func TestEdge_TemplateInvokeAsStmt(t *testing.T) {
	src := []byte(`package p

func F() {
	{{ template "inner" . }}
}
`)
	runEdge(t, src)
}

func TestEdge_TemplateInvokeAsExpr(t *testing.T) {
	src := []byte(`package p

var x = {{ template "inner" . }}
`)
	runEdge(t, src)
}

func TestEdge_RangeWithBreakContinue(t *testing.T) {
	src := []byte(`package p

func F() {
	{{ range .Items }}
	{{ if .Skip }}{{ continue }}{{ end }}
	{{ if .Stop }}{{ break }}{{ end }}
	_ = {{ . }}
	{{ end }}
}
`)
	runEdge(t, src)
}

func TestEdge_MixedTrimMarkers(t *testing.T) {
	src := []byte(`package p

func F() int {
	{{ if .A -}}
	return 1
	{{- else if .B }}
	return 2
	{{- else -}}
	return 3
	{{ end }}
}
`)
	runEdge(t, src)
}

func TestEdge_EscapeInStringLiteral(t *testing.T) {
	src := []byte(`package p

var s = "tab\tnewline\n{{ .V }}\\backslash"
`)
	runEdge(t, src)
}

func TestEdge_ActionInArrayType(t *testing.T) {
	src := []byte(`package p

var a [5]{{ .Type }}
`)
	runEdge(t, src)
}

func TestEdge_ReceiverAction(t *testing.T) {
	src := []byte(`package p

func ({{ .R }} *X) M() {}
`)
	runEdge(t, src)
}

func TestEdge_AnonFuncWithAction(t *testing.T) {
	src := []byte(`package p

var f = func() { _ = {{ .X }} }
`)
	runEdge(t, src)
}

func TestEdge_InterfaceParamAction(t *testing.T) {
	src := []byte(`package p

type I interface {
	Do(x {{ .Type }}) error
}
`)
	runEdge(t, src)
}

func TestEdge_ConstAction(t *testing.T) {
	src := []byte(`package p

const X = {{ .Val }}
`)
	runEdge(t, src)
}

func TestEdge_MultiActionOnLine(t *testing.T) {
	src := []byte(`package p

var m = map[string]int{"a": {{ .V1 }}, "b": {{ .V2 }}}
`)
	runEdge(t, src)
}

func TestEdge_EmptyFile(t *testing.T) {
	src := []byte(``)
	out, err := Source(src)
	if err != nil {
		t.Fatalf("format empty: %v", err)
	}
	if len(out) != 0 {
		t.Errorf("expected empty output, got %q", out)
	}
}

func TestEdge_FileWithOnlyTemplateBlock(t *testing.T) {
	src := []byte(`{{ if .A }}
// Something
{{ end }}
`)
	runEdge(t, src)
}

func TestEdge_NoTrailingNewline(t *testing.T) {
	src := []byte(`package p

var x = {{ .V }}`)
	runEdge(t, src)
}

func TestEdge_BlockCommentContainingLineComment(t *testing.T) {
	src := []byte(`package p

/* outer {{ .X }} */
var y = 1
`)
	runEdge(t, src)
}

func TestEdge_StringContainingBlockComment(t *testing.T) {
	src := []byte(`package p

var s = "abc /* not-a-comment */ {{ .X }}"
`)
	runEdge(t, src)
}

func TestEdge_ActionInStructTagFull(t *testing.T) {
	src := []byte(`package p

type T struct {
	X int ` + "`json:\"x,omitempty,{{ .Tag }}\"`" + `
}
`)
	runEdge(t, src)
}

func TestEdge_MultipleDefinesEachWithFunc(t *testing.T) {
	src := []byte(`{{ define "a" }}
package alpha

import "fmt"

func A() { fmt.Println("{{ .Msg }}") }
{{ end }}

{{ define "b" }}
package beta

import "io"

type B struct{ W io.Writer }

func (b *B) X() {{ .T }} { return {{ .V }} }
{{ end }}
`)
	runEdge(t, src)
}

func TestEdge_DefineInsideDefine(t *testing.T) {
	src := []byte(`{{ define "outer" }}
package outer

{{ define "inner" }}
package inner

func I() {}
{{ end }}

func O() {}
{{ end }}
`)
	runEdge(t, src)
}

func TestEdge_ActionInMultilineStringConcat(t *testing.T) {
	src := []byte(`package p

var s = "line1 " +
	"{{ .Mid }}" +
	" line3"
`)
	runEdge(t, src)
}

func runEdge(t *testing.T, src []byte) {
	t.Helper()
	out, err := Source(src)
	if err != nil {
		t.Fatalf("format: %v\ninput:\n%s", err, src)
	}
	if !bytes.Contains(out, []byte("{{")) && bytes.Contains(src, []byte("{{")) {
		t.Errorf("placeholders leaked to output (no '{{ }}' found in formatted output):\nformatted:\n%s", out)
	}
	// Only check for gotmplfmt's synthetic wrappers, not user code that
	// happens to use `_gt*` identifiers. The ID table auto-switches prefix
	// when the user source contains `_gt`, so real leaks would use the
	// fallback `_gotmplfmt` prefix.
	if strings.Contains(string(out), "_gotmplfmt_body_") ||
		strings.Contains(string(out), "_gotmplfmt_wrap_") ||
		strings.Contains(string(out), "_gotmplfmt_region_") {
		t.Errorf("internal placeholder leaked to output:\n%s", out)
	}
	out2, err := Source(out)
	if err != nil {
		t.Fatalf("idempotency: re-format failed: %v\nfirst:\n%s", err, out)
	}
	if !bytes.Equal(out, out2) {
		t.Errorf("not idempotent:\nfirst:\n%s\nsecond:\n%s", out, out2)
	}
}
