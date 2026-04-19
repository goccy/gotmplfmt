package gotmplfmt

import (
	"bytes"
	"go/format"
	"testing"
	"text/template"
)

// TestRenderEquivalence checks that, for a given template + data, the rendered
// output is semantically equivalent before and after formatting. "Equivalent"
// here means: both render outputs parse as Go and produce the same bytes
// after running through go/format.Source. This is the strictest meaningful
// check — byte-exact equality would fail because gofmt normalizes whitespace.
func TestRenderEquivalence(t *testing.T) {
	cases := []struct {
		name string
		src  string
		data any
	}{
		{
			name: "simple inline",
			src: `package foo
func F() {
x:={{.Val}}+1
_ = x
}
`,
			data: map[string]any{"Val": "42"},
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
		},
		{
			name: "top level if true",
			src: `package foo
{{ if .WithImports }}
import "fmt"
{{ end }}

func F() { _ = "{{ .Msg }}" }
`,
			data: map[string]any{"WithImports": true, "Msg": "hello"},
		},
		{
			name: "top level if false",
			src: `package foo
{{ if .WithImports }}
import "fmt"
{{ end }}

func F() { _ = "{{ .Msg }}" }
`,
			data: map[string]any{"WithImports": false, "Msg": "hello"},
		},
		{
			name: "multiple defines each with package",
			src: `{{ define "a" }}
package alpha

func A() { _ = "{{ .NameA }}" }
{{ end }}

{{ define "b" }}
package beta

func B() { _ = "{{ .NameB }}" }
{{ end }}
`,
			data: map[string]any{"NameA": "first", "NameB": "second"},
		},
		{
			name: "struct fields with trailing comment action",
			src: `package foo
type Cfg struct {
	{{ range .Fields }}
	{{ .Name }} {{ .Type }} {{ .ProtoComment }}
	{{ end }}
}
`,
			data: map[string]any{"Fields": []map[string]string{
				{"Name": "A", "Type": "int", "ProtoComment": "// a field"},
				{"Name": "B", "Type": "string", "ProtoComment": "// b field"},
			}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			formatted, err := Source([]byte(tc.src))
			if err != nil {
				t.Fatalf("format: %v", err)
			}
			origOut, err := renderTemplate(tc.src, tc.data)
			if err != nil {
				t.Fatalf("render orig: %v", err)
			}
			fmtOut, err := renderTemplate(string(formatted), tc.data)
			if err != nil {
				t.Fatalf("render formatted: %v", err)
			}
			// Define templates can't render from the root because the root
			// text just contains `{{ define }}` wrappers with empty root body.
			// For those we pick one define and render it by name to compare.
			// Skip the define case since rendering the root yields empty output.
			if tc.name == "multiple defines each with package" {
				for _, name := range []string{"a", "b"} {
					a, err := renderTemplateByName(tc.src, name, tc.data)
					if err != nil {
						t.Fatalf("render orig[%s]: %v", name, err)
					}
					b, err := renderTemplateByName(string(formatted), name, tc.data)
					if err != nil {
						t.Fatalf("render formatted[%s]: %v", name, err)
					}
					if !semanticallyEqual(a, b) {
						t.Errorf("define %q rendered output diverged:\norig:\n%s\nformatted:\n%s", name, a, b)
					}
				}
				return
			}
			if !semanticallyEqual(origOut, fmtOut) {
				t.Errorf("rendered output diverged:\norig:\n%s\nformatted:\n%s", origOut, fmtOut)
			}
		})
	}
}

// semanticallyEqual reports whether two rendered Go source fragments are
// equivalent after passing through go/format.Source. When either side can't
// be parsed as Go, we fall back to byte comparison on the whitespace-
// collapsed forms.
func semanticallyEqual(a, b []byte) bool {
	af, aerr := format.Source(a)
	bf, berr := format.Source(b)
	if aerr == nil && berr == nil {
		return bytes.Equal(af, bf)
	}
	return bytes.Equal(collapseSpace(a), collapseSpace(b))
}

func collapseSpace(b []byte) []byte {
	var out bytes.Buffer
	prevSpace := false
	for _, c := range b {
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			if !prevSpace {
				out.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		out.WriteByte(c)
		prevSpace = false
	}
	return bytes.TrimSpace(out.Bytes())
}

func renderTemplateByName(src, name string, data any) ([]byte, error) {
	t, err := template.New("").Parse(src)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, name, data); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
