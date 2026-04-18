package gotmplfmt

import (
	"bytes"
	"os"
	"sync"
	"testing"
)

// TestConcurrent_Format runs many Format calls in parallel to catch any
// shared mutable state the implementation may accidentally rely on.
func TestConcurrent_Format(t *testing.T) {
	src := []byte(`package p

func F() {
	{{ if .A }}
	x := {{ .V }}
	{{ end }}
}
`)
	expected, err := Source(src)
	if err != nil {
		t.Fatal(err)
	}
	const workers = 16
	const iters = 32
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				out, err := Source(src)
				if err != nil {
					t.Errorf("worker err: %v", err)
					return
				}
				if !bytes.Equal(out, expected) {
					t.Errorf("worker produced divergent output")
					return
				}
			}
		}()
	}
	wg.Wait()
}

// TestFinalProbe hunts for any remaining unhandled patterns.
func TestFinalProbe(t *testing.T) {
	if os.Getenv("FINAL_PROBE") == "" {
		t.Skip("set FINAL_PROBE=1 to run")
	}
	cases := map[string]string{
		"struct_field_tag_action": `package p

type T struct {
	X int ` + "`{{ .Tag }}`" + `
}
`,
		"three_actions_struct_field": `package p

type T struct {
	{{ range .Fields }}
	{{ .Name }} {{ .Type }} {{ .Tag }}
	{{ end }}
}
`,
		"action_in_const_expr": `package p

const X = 1 << {{ .Shift }}
`,
		"action_as_type_in_generic": `package p

type Container[T {{ .Constraint }}] struct { V T }
`,
		"label_before_action_stmt": `package p

func F() {
L:
	{{ if .Cond }}
	break L
	{{ end }}
}
`,
		"multi_action_in_go_comment": `package p

// First {{ .A }}, second {{ .B }}, third {{ .C }}.
func F() {}
`,
		"raw_string_with_newline_action_mid": "package p\n\nvar q = `SELECT {{ .Col }}\nFROM {{ .Tbl }}`\n",
		"deeply_nested_defines": `{{ define "outer" }}
package outer
{{ define "middle" }}
package middle
{{ define "inner" }}
package inner
{{ end }}
{{ end }}
{{ end }}
`,
		"block_with_else": `package p

func F() {
	{{ if .A }}
	{{ block "name" . }}
	_ = 1
	{{ end }}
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
				t.Errorf("not idempotent")
			}
		})
	}
}
