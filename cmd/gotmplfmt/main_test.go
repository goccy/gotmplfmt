package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func binaryPath(t *testing.T) string {
	t.Helper()
	tmp := t.TempDir()
	bin := filepath.Join(tmp, "gotmplfmt")
	cmd := exec.Command("go", "build", "-o", bin, ".")
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("build: %v", err)
	}
	return bin
}

func runCLI(t *testing.T, bin string, args []string, stdin string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if exitErr, ok := err.(*exec.ExitError); ok {
		code = exitErr.ExitCode()
	} else if err != nil {
		t.Fatalf("run: %v", err)
	}
	return stdout.String(), stderr.String(), code
}

func TestCLI_Stdin(t *testing.T) {
	bin := binaryPath(t)
	in := "package p\n\nvar x = {{ .V }}\n"
	out, _, code := runCLI(t, bin, nil, in)
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(out, "{{ .V }}") {
		t.Errorf("template action not preserved:\n%s", out)
	}
}

func TestCLI_FileList(t *testing.T) {
	bin := binaryPath(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "a.go.tmpl")
	original := "package p\n\nvar x={{.V}}\n"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	// -l should list files whose formatting differs.
	out, _, code := runCLI(t, bin, []string{"-l", path}, "")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(out, path) {
		t.Errorf("expected path in output, got %q", out)
	}
	// File not yet written.
	content, _ := os.ReadFile(path)
	if string(content) != original {
		t.Errorf("file should not be modified by -l")
	}
}

func TestCLI_Write(t *testing.T) {
	bin := binaryPath(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "a.go.tmpl")
	if err := os.WriteFile(path, []byte("package p\n\nvar x={{.V}}\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	_, _, code := runCLI(t, bin, []string{"-w", path}, "")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	content, _ := os.ReadFile(path)
	if !bytes.Contains(content, []byte("var x = {{ .V }}")) {
		t.Errorf("file not reformatted in place:\n%s", content)
	}
}

func TestCLI_Diff(t *testing.T) {
	bin := binaryPath(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "a.go.tmpl")
	if err := os.WriteFile(path, []byte("package p\n\nvar x={{.V}}\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	out, _, code := runCLI(t, bin, []string{"-d", path}, "")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(out, "-") || !strings.Contains(out, "+") {
		t.Errorf("expected diff output, got:\n%s", out)
	}
}

func TestCLI_Directory(t *testing.T) {
	bin := binaryPath(t)
	dir := t.TempDir()
	path1 := filepath.Join(dir, "a.go.tmpl")
	path2 := filepath.Join(dir, "b.go.tmpl")
	skip := filepath.Join(dir, "c.txt") // not .go.tmpl
	for _, p := range []struct{ path, content string }{
		{path1, "package a\n\nvar x={{.V}}\n"},
		{path2, "package b\n\nvar y={{.W}}\n"},
		{skip, "package skip\n"},
	} {
		if err := os.WriteFile(p.path, []byte(p.content), 0o644); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	_, _, code := runCLI(t, bin, []string{"-w", dir}, "")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	// a and b should be rewritten.
	for _, p := range []string{path1, path2} {
		content, _ := os.ReadFile(p)
		if !bytes.Contains(content, []byte(" = ")) {
			t.Errorf("%s not reformatted:\n%s", p, content)
		}
	}
	// c.txt should be untouched.
	content, _ := os.ReadFile(skip)
	if string(content) != "package skip\n" {
		t.Errorf("non-.go.tmpl modified: %s", content)
	}
}

func TestCLI_CustomDelims(t *testing.T) {
	bin := binaryPath(t)
	in := "package p\n\nvar x=<% .V %>\n"
	out, _, code := runCLI(t, bin, []string{"-ldelim=<%", "-rdelim=%>"}, in)
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(out, "<% .V %>") {
		t.Errorf("custom delims not preserved:\n%s", out)
	}
}

func TestCLI_ImportsFlag(t *testing.T) {
	bin := binaryPath(t)
	in := "package p\n\nimport \"fmt\"\n\nfunc F() { fmt.Println({{ .Msg }}) }\n"
	out, _, code := runCLI(t, bin, []string{"-imports"}, in)
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(out, `"fmt"`) {
		t.Errorf("import stripped by goimports despite FormatOnly=true:\n%s", out)
	}
}

func TestCLI_AnnotateEnd(t *testing.T) {
	bin := binaryPath(t)
	in := "package p\n\nfunc F() {\n{{ if .A }}\nx:=1\n_=x\n{{ end }}\n}\n"
	out, _, code := runCLI(t, bin, []string{"-annotate-end"}, in)
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(out, "{{/* if .A */}}") {
		t.Errorf("annotation missing:\n%s", out)
	}
}

func TestCLI_Error(t *testing.T) {
	bin := binaryPath(t)
	_, stderr, code := runCLI(t, bin, nil, "{{ unclosed")
	if code == 0 {
		t.Errorf("expected non-zero exit on broken template")
	}
	if stderr == "" {
		t.Errorf("expected stderr on error")
	}
}

func TestCLI_IndentConversion(t *testing.T) {
	// The CLI converts literal `\t` in the flag value to a real tab.
	bin := binaryPath(t)
	in := "package p\n\nvar x={{.V}}\n"
	out, _, code := runCLI(t, bin, []string{`-indent=\t`}, in)
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(out, "{{ .V }}") {
		t.Errorf("output missing action:\n%s", out)
	}
}
