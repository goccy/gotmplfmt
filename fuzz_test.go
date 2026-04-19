package gotmplfmt

import (
	"bytes"
	"testing"
)

// FuzzFormat checks idempotency: formatting twice must yield the same output.
// If the first format call errors we skip the input, since the fuzz corpus
// inevitably contains templates that are not valid Go.
func FuzzFormat(f *testing.F) {
	seeds := []string{
		`package foo`,
		`package foo
func F() { {{ .X }} }
`,
		`package foo
func F() {
{{ if .Cond }}
x := 1
{{ end }}
}
`,
		`package foo
{{ if .A }}
import "fmt"
{{ end }}
`,
		`package foo
type X struct {
{{ range .Fields }}
{{ .Name }} {{ .Type }}
{{ end }}
}
`,
		`package foo
func F() { {{ template "x" . }} }
`,
		`package foo
func F() { {{- if .A -}} x := 1 {{- end -}} }
`,
	}
	for _, s := range seeds {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, src []byte) {
		out1, err := Source(src)
		if err != nil {
			t.Skip()
		}
		out2, err := Source(out1)
		if err != nil {
			t.Fatalf("second format error: %v\nfirst output:\n%s", err, out1)
		}
		if !bytes.Equal(out1, out2) {
			t.Fatalf("not idempotent\nfirst:\n%s\nsecond:\n%s", out1, out2)
		}
	})
}
