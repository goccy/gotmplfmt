package gotmplfmt

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// TestCorpusSmoke formats every template under testdata/corpus/ and checks
// that the formatter does not error and that the output is idempotent.
func TestCorpusSmoke(t *testing.T) {
	entries, err := filepath.Glob("testdata/corpus/*.go.tmpl")
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	if len(entries) == 0 {
		t.Skip("no corpus files")
	}
	for _, p := range entries {
		p := p
		t.Run(filepath.Base(p), func(t *testing.T) {
			src, err := os.ReadFile(p)
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			out1, err := Source(src)
			if err != nil {
				t.Fatalf("first format: %v", err)
			}
			out2, err := Source(out1)
			if err != nil {
				t.Fatalf("second format: %v", err)
			}
			if !bytes.Equal(out1, out2) {
				t.Errorf("not idempotent:\n--- first ---\n%s\n--- second ---\n%s", out1, out2)
			}
			t.Logf("%s formatted OK (%d bytes)", p, len(out1))
		})
	}
}

