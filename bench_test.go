package gotmplfmt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func BenchmarkFormat_Small(b *testing.B) {
	src := []byte(`package p

func F() {
	{{ if .A }}
	return 1
	{{ else }}
	return 2
	{{ end }}
}
`)
	b.ReportAllocs()
	b.SetBytes(int64(len(src)))
	for i := 0; i < b.N; i++ {
		if _, err := Source(src); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkFormat_Medium(b *testing.B) {
	src := []byte(`package p

import (
	"fmt"
	{{ if .UseOS }}
	"os"
	{{ end }}
	"io"
)

type Cfg struct {
	{{ range .Fields }}
	{{ .Name }} {{ .Type }}
	{{ end }}
}

func Build(ctx context.Context, req *Request) (*Response, error) {
	{{- range .Steps }}
	{{ .VarName }}, err := s.{{ .FuncName }}(ctx, {{ .Arg }})
	if err != nil {
		return nil, err
	}
	{{- end }}
	return &Response{
		{{- range .Fields }}
		{{ .Name }}: {{ .Value }},
		{{- end }}
	}, nil
}
`)
	b.ReportAllocs()
	b.SetBytes(int64(len(src)))
	for i := 0; i < b.N; i++ {
		if _, err := Source(src); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkFormat_Corpus(b *testing.B) {
	dir := "testdata/corpus"
	entries, err := os.ReadDir(dir)
	if err != nil {
		b.Fatal(err)
	}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go.tmpl") {
			continue
		}
		path := filepath.Join(dir, name)
		src, err := os.ReadFile(path)
		if err != nil {
			b.Fatal(err)
		}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(src)))
			for i := 0; i < b.N; i++ {
				if _, err := Source(src); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

