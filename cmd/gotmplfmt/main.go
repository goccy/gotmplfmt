package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/goccy/gotmplfmt"
	"golang.org/x/tools/imports"
)

var (
	flagList        = flag.Bool("l", false, "list files whose formatting differs from gotmplfmt's")
	flagWrite       = flag.Bool("w", false, "write result to (source) file instead of stdout")
	flagDiff        = flag.Bool("d", false, "display diffs instead of rewriting files")
	flagLdelim      = flag.String("ldelim", "{{", "template left delimiter")
	flagRdelim      = flag.String("rdelim", "}}", "template right delimiter")
	flagIndent      = flag.String("indent", "\t", "indent unit ('\\t' or spaces)")
	flagAnnotateEnd = flag.Bool("annotate-end", false, "add template-comment annotations after {{ end }} showing the matching open (e.g. {{ end }}{{/* range .Types */}})")
	flagImports     = flag.Bool("imports", false, "run goimports after gofmt (placeholder imports are preserved by FormatOnly=true)")
)

func main() {
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: gotmplfmt [flags] [path ...]\n\n")
		flag.PrintDefaults()
	}
	flag.Parse()

	indent := *flagIndent
	// Simple escape conversion: if the literal `\t` is passed treat it as a tab.
	if indent == `\t` {
		indent = "\t"
	}

	opts := &gotmplfmt.Options{
		LeftDelim:   *flagLdelim,
		RightDelim:  *flagRdelim,
		IndentUnit:  indent,
		AnnotateEnd: *flagAnnotateEnd,
	}
	if *flagImports {
		opts.GoFormat = func(src []byte) ([]byte, error) {
			// FormatOnly=true prevents goimports from rewriting the
			// import block — otherwise placeholder idents that appear
			// only inside template actions would be flagged as unused
			// and our substituted identifiers (`_gtxNN`) could be
			// rewritten.
			return imports.Process("", src, &imports.Options{
				Fragment:   true,
				TabIndent:  true,
				TabWidth:   8,
				Comments:   true,
				FormatOnly: true,
			})
		}
	}

	paths := flag.Args()
	if len(paths) == 0 {
		if err := processStdin(opts); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		return
	}

	exit := 0
	for _, p := range paths {
		if err := processPath(p, opts); err != nil {
			fmt.Fprintln(os.Stderr, err)
			exit = 2
		}
	}
	os.Exit(exit)
}

func processStdin(opts *gotmplfmt.Options) error {
	src, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}
	out, err := gotmplfmt.Format(src, opts)
	if err != nil {
		return err
	}
	_, err = os.Stdout.Write(out)
	return err
}

func processPath(p string, opts *gotmplfmt.Options) error {
	info, err := os.Stat(p)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return filepath.WalkDir(p, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			if !strings.HasSuffix(path, ".go.tmpl") {
				return nil
			}
			return processFile(path, opts)
		})
	}
	return processFile(p, opts)
}

func processFile(path string, opts *gotmplfmt.Options) error {
	src, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	out, err := gotmplfmt.Format(src, opts)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	switch {
	case *flagList:
		if !bytes.Equal(src, out) {
			fmt.Println(path)
		}
	case *flagWrite:
		if !bytes.Equal(src, out) {
			if err := os.WriteFile(path, out, fileMode(path)); err != nil {
				return err
			}
		}
	case *flagDiff:
		if !bytes.Equal(src, out) {
			fmt.Printf("diff -u %s.orig %s\n", path, path)
			fmt.Println(simpleDiff(string(src), string(out)))
		}
	default:
		_, err = os.Stdout.Write(out)
		return err
	}
	return nil
}

func fileMode(path string) os.FileMode {
	fi, err := os.Stat(path)
	if err != nil {
		return 0644
	}
	return fi.Mode().Perm()
}

// simpleDiff produces a minimal line-by-line diff used by the -d flag.
// A proper unified-diff implementation can be added later.
func simpleDiff(a, b string) string {
	var sb strings.Builder
	al := strings.Split(a, "\n")
	bl := strings.Split(b, "\n")
	n := len(al)
	if len(bl) > n {
		n = len(bl)
	}
	for i := 0; i < n; i++ {
		var av, bv string
		if i < len(al) {
			av = al[i]
		}
		if i < len(bl) {
			bv = bl[i]
		}
		if av != bv {
			if av != "" {
				sb.WriteString("- ")
				sb.WriteString(av)
				sb.WriteString("\n")
			}
			if bv != "" {
				sb.WriteString("+ ")
				sb.WriteString(bv)
				sb.WriteString("\n")
			}
		}
	}
	return sb.String()
}
