package gotmplfmt

import (
	"bytes"
	"fmt"
	"testing"
)

// TestIssueProbe runs a battery of tricky templates used to regression-guard
// historically-problematic patterns: trim markers, unicode, large alignment
// blocks, blocks inside function bodies, top-level standalone actions, etc.
func TestIssueProbe(t *testing.T) {
	cases := map[string]string{
		"deeply_nested_if_range": `package p

func F() {
	{{ if .A }}
	{{ range .Xs }}
	{{ if .B }}
	{{ range .Ys }}
	_ = {{ . }}
	{{ end }}
	{{ end }}
	{{ end }}
	{{ end }}
}
`,
		"string_with_backslash_quote_action": `package p

var s = "quoted \"{{ .V }}\" end"
`,
		"raw_string_multiline_complex": "package p\n\nvar q = `\nSELECT {{ .Cols }}\nFROM {{ .Table }}\nWHERE {{ .Cond }}\n`\n",
		"go_generate_directive": `package p

//go:generate foo -arg={{ .Arg }}
func F() {}
`,
		"action_at_struct_tag_boundary": `package p

type T struct {
	X int ` + "`{{ .Tag }}`" + `
}
`,
		"comment_directly_before_action": `package p

// Description of the following:
{{ .Decl }}

func F() {}
`,
		"block_action": `package p

func F() {
	{{ block "inner" . }}
	_ = 1
	{{ end }}
}
`,
		"block_toplevel_with_package": `{{ block "file_a" . }}
package alpha

func A() {}
{{ end }}
`,
		"define_with_doc_comment_before_decl": `{{ define "x" }}
// Doc comment preceding the declaration.
package p

func F() {}
{{ end }}
`,
		"trim_markers_inside_action_text": `package p

var x = {{- if .A -}}1{{- else -}}2{{- end -}}
`,
		"html_script_tag_style": `package p

var s = "<script>{{ .JS }}</script>"
`,
		"unicode_identifier_from_action": `package p

func {{ .Name }}() { var 名前 int; _ = 名前 }
`,
		"long_alignment_var_block": `package p

var (
	Short = {{ .A }}
	LongerName = {{ .B }}
	EvenLongerVariableName = {{ .C }}
)
`,
		"struct_large_alignment": `package p

type T struct {
	A int
	Long string
	VeryLongFieldName []byte
}
`,
		"many_adjacent_template_invokes": `package p

func F() {
	{{ template "a" . }}
	{{ template "b" . }}
	{{ template "c" . }}
}
`,
		"empty_else_branch": `package p

func F(b bool) int {
	{{ if .A }}
	return 1
	{{ else }}
	{{ end }}
	return 0
}
`,
		"with_else": `package p

func F(x interface{}) {
	{{ with .X }}
	_ = x
	{{ else }}
	panic("no x")
	{{ end }}
}
`,
		"numeric_action": `package p

var n = {{ 42 }}
`,
		"boolean_action": `package p

var b = {{ true }}
`,
		"raw_string_in_map_value": "package p\n\nvar m = map[string]string{\n\t\"k\": `{{ .V }}`,\n}\n",
		"action_inside_action_arg": `package p

var x = {{ foo (bar .X) (baz .Y) }}
`,
		"range_with_trim_on_body_only": `package p

func F() {
	{{ range .Xs }}
	_ = {{ . -}}
	{{ end }}
}
`,
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			first, err := Source([]byte(src))
			if err != nil {
				t.Errorf("format err: %v", err)
				return
			}
			second, err := Source(first)
			if err != nil {
				t.Errorf("reformat err: %v", err)
				return
			}
			if !bytes.Equal(first, second) {
				fmt.Printf("--- NOT IDEMPOTENT: %s ---\nfirst:\n%s\nsecond:\n%s\n", name, first, second)
				t.Errorf("not idempotent")
			}
		})
	}
}
