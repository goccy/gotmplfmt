package gotmplfmt

import (
	"bytes"
	"testing"
	"text/template"
)

// TestRenderSafety is a lightweight sanity check that the formatter does not
// destroy the template's structural behavior: rendering succeeds and the
// expected substituted data appears in the output.
//
// Note: gofmt normalizes whitespace/indentation in Go code (e.g. `x:=42` ->
// `x := 42`), so a byte-exact comparison of the rendered output is impossible
// in principle. This is the expected behavior of a formatter; idempotency
// (formatting twice yields the same bytes) is covered extensively by FuzzFormat.
func TestRenderSafety(t *testing.T) {
	cases := []struct {
		name     string
		src      string
		data     any
		contains []string
	}{
		{
			name: "simple inline",
			src: `package foo
func F() {
x:={{.Val}}+1
_ = x
}
`,
			data:     map[string]any{"Val": "42"},
			contains: []string{"package foo", "func F()", "42"},
		},
		{
			name: "range in struct body",
			src: `package foo
type X struct {
{{ range .Fields }}
{{ .Name }} {{ .Type }}
{{ end }}
}
`,
			data: map[string]any{"Fields": []map[string]string{
				{"Name": "A", "Type": "int"},
				{"Name": "B", "Type": "string"},
			}},
			contains: []string{"A int", "B string"},
		},
		{
			name: "top level if true",
			src: `package foo
{{ if .WithImports }}
import "fmt"
{{ end }}
`,
			data:     map[string]any{"WithImports": true},
			contains: []string{`import "fmt"`},
		},
		{
			name: "top level if false",
			src: `package foo
{{ if .WithImports }}
import "fmt"
{{ end }}
`,
			data:     map[string]any{"WithImports": false},
			contains: []string{"package foo"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			formatted, err := Source([]byte(tc.src))
			if err != nil {
				t.Fatalf("format error: %v", err)
			}
			out, err := renderTemplate(string(formatted), tc.data)
			if err != nil {
				t.Fatalf("render formatted: %v", err)
			}
			s := string(out)
			for _, want := range tc.contains {
				if !bytes.Contains(out, []byte(want)) {
					t.Errorf("rendered output missing %q\nrendered:\n%s\nformatted template:\n%s", want, s, formatted)
				}
			}
			// When the {{ if .WithImports }} branch is false, `import "fmt"` must not appear.
			if tc.name == "top level if false" && bytes.Contains(out, []byte(`import "fmt"`)) {
				t.Errorf("unexpected import in false branch:\n%s", s)
			}
		})
	}
}

func renderTemplate(src string, data any) ([]byte, error) {
	t, err := template.New("").Parse(src)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
