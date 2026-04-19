package gotmplfmt

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"strings"
)

// endReplacementText converts an end entry into its output string form. When
// o.AnnotateEnd is true, a template comment describing the matching open is
// appended right after {{ end }}: `{{ end }}{{/* range .Types */}}`.
func endReplacementText(endEntry *entry, table *idTable, o *Options) string {
	base := endEntry.Action.Canonical()
	if o == nil || !o.AnnotateEnd {
		return base
	}
	openEntry := table.entries[endEntry.PairID]
	if openEntry == nil || openEntry.Action == nil {
		return base
	}
	inner := strings.TrimSpace(openEntry.Action.Inner)
	if inner == "" {
		return base
	}
	comment := openEntry.Action.LeftDelim + "/* " + inner + " */" + openEntry.Action.RightDelim
	return base + comment
}

// restore rewrites the formatter output by consulting the substitution table
// and replacing placeholders with the original actions.
//
// It uses the AST only to locate the byte offsets of placeholders; the
// formatted bytes are spliced in place. go/printer is never invoked, so the
// formatter's output (whitespace, alignment, etc.) is preserved verbatim.
func restore(formatted []byte, table *idTable, o *Options) ([]byte, error) {
	fset := token.NewFileSet()
	// The formatted output might lack a package clause (e.g. a {{ define }}
	// block that emits only statements). We try increasingly aggressive
	// wrappers until parser.ParseFile succeeds.
	type wrapper struct {
		prefix string
		suffix string
	}
	wrappers := []wrapper{
		{"", ""},
		{"package _p\n", ""},
		{"package _p\nfunc _() {\n", "\n}\n"},
	}
	var file *ast.File
	var usedWrapper wrapper
	for _, w := range wrappers {
		candidate := make([]byte, 0, len(w.prefix)+len(formatted)+len(w.suffix))
		candidate = append(candidate, w.prefix...)
		candidate = append(candidate, formatted...)
		candidate = append(candidate, w.suffix...)
		f, err2 := parser.ParseFile(fset, "", candidate, parser.ParseComments|parser.SkipObjectResolution)
		if err2 == nil {
			file = f
			usedWrapper = w
			if w.prefix != "" || w.suffix != "" {
				formatted = candidate
			}
			break
		}
	}
	if file == nil {
		return nil, fmt.Errorf("restore: parse formatted output: %w", func() error {
			_, err := parser.ParseFile(token.NewFileSet(), "", formatted, parser.ParseComments|parser.SkipObjectResolution)
			return err
		}())
	}

	var ops []op
	addOp := func(start, end int, replacement string) {
		ops = append(ops, op{start: start, end: end, replacement: replacement})
	}

	offsetOf := func(pos token.Pos) int {
		return fset.Position(pos).Offset
	}

	// Regexes that identify the placeholders we produced.
	prefix := regexp.QuoteMeta(table.prefix)
	reIdent := regexp.MustCompile(prefix + `(if|ei|rv|w|x|tmpl|blk)\d+`)
	// Marker comments: // _gtif01_begin / // _gtif01_end / // _gtrv01_begin / // _gtcm01_end / // _gtelse_gtif01 / ...
	reMarker := regexp.MustCompile(`^//\s*(` + prefix + `(?:if|rv|w|cm)\d+)_(begin|end)$`)
	// Else marker: // _gtelse<N>__gtif01
	reElseMarker := regexp.MustCompile(`^//\s*(` + prefix + `else\d+_` + prefix + `(?:if|rv|w)\d+)$`)
	// Template-comment placeholder: // _gtcm01
	reTmplComment := regexp.MustCompile(`^//\s*(` + prefix + `cm\d+)$`)
	// Template-invocation marker (non-stmt position): // _gttmpl01
	reTmplInvoke := regexp.MustCompile(`^//\s*(` + prefix + `tmpl\d+)$`)
	// Standalone inline-expr marker (e.g. `{{ .Decl }}` alone at top-level
	// that renders to a whole declaration): // _gtx01
	reStandaloneExpr := regexp.MustCompile(`^//\s*(` + prefix + `x\d+)$`)

	ast.Inspect(file, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.IfStmt:
			// If Cond is one of our open placeholders (_gtifN / _gtwN), replace the
			// whole `if _gtifN {` with the original {{ if ... }} and the matching `}`
			// with {{ end }}.
			if id, ok := ourIdent(x.Cond, table); ok {
				e := table.entries[id]
				if e == nil {
					return true
				}
				switch e.Kind {
				case kindIf, kindWith:
					// Byte range covering `if _gtifN {`.
					start := offsetOf(x.If)
					end := offsetOf(x.Body.Lbrace) + 1 // just after "{"
					addOp(start, end, e.Action.Canonical())
					// The matching `}` is at Body.Rbrace.
					rb := offsetOf(x.Body.Rbrace)
					// Locate the end entry: a kindEnd whose PairID matches e.ID.
					if endEntry := findEndEntry(table, e.ID); endEntry != nil {
						addOp(rb, rb+1, endReplacementText(endEntry, table, o))
					}
				}
			}
			// else if / else handling is left out until it is exercised by a fixture.
		case *ast.RangeStmt:
			if id, ok := ourIdent(x.X, table); ok {
				e := table.entries[id]
				if e == nil {
					return true
				}
				if e.Kind == kindRange {
					start := offsetOf(x.For)
					end := offsetOf(x.Body.Lbrace) + 1
					addOp(start, end, e.Action.Canonical())
					rb := offsetOf(x.Body.Rbrace)
					if endEntry := findEndEntry(table, e.ID); endEntry != nil {
						addOp(rb, rb+1, endReplacementText(endEntry, table, o))
					}
				}
			}
		case *ast.Ident:
			// Inline-expression / opaque-block placeholders may appear anywhere
			// inside a Go identifier due to token splits on both sides of the
			// action:
			//   {{ .X }}Handler   → _gtxNNHandler  (placeholder at START)
			//   def_{{ .X }}      → def__gtxNN     (placeholder in MIDDLE)
			//   a_{{ .X }}_b      → a__gtxNN_b     (placeholder in MIDDLE)
			//   a_{{ .X }}{{ .Y }}_b → a__gtxNN_gtxMM_b  (adjacent placeholders)
			// So we scan the identifier for ALL placeholder matches, not just
			// a prefix match. Template placeholders (_gttmpl*) are handled in
			// the CallExpr case.
			for _, m := range reIdent.FindAllStringIndex(x.Name, -1) {
				id := x.Name[m[0]:m[1]]
				e := table.entries[id]
				if e == nil {
					continue
				}
				off := offsetOf(x.NamePos) + m[0]
				switch e.Kind {
				case kindExpr:
					addOp(off, off+len(id), e.Action.Canonical())
				case kindBlock:
					addOp(off, off+len(id), e.GoOpenText)
				}
			}
		case *ast.CallExpr:
			// `_gttmpl01()` call -> {{ template ... }}.
			if id, ok := ourIdent(x.Fun, table); ok {
				e := table.entries[id]
				if e != nil && e.Kind == kindTemplate {
					// CallExpr.Fun is an Ident so the ast.Ident case also fires for it;
					// replace the whole `ident()` range here to include the parentheses.
					start := offsetOf(x.Fun.Pos())
					end := offsetOf(x.Rparen) + 1
					addOp(start, end, e.Action.Canonical())
				}
			}
		case *ast.BasicLit:
			// Placeholders embedded in string literals.
			if x.Kind == token.STRING {
				restoreInString(x, offsetOf(x.Pos()), table, reIdent, addOp)
			}
		}
		return true
	})

	// Comments are not visited by ast.Walk, so iterate File.Comments separately.
	for _, cg := range file.Comments {
		for _, c := range cg.List {
			if m := reMarker.FindStringSubmatch(c.Text); m != nil {
				openID := m[1]
				kind := m[2] // "begin" or "end"
				openEntry := table.entries[openID]
				if openEntry == nil {
					continue
				}
				off := offsetOf(c.Slash)
				var replacement string
				if kind == "begin" {
					replacement = openEntry.Action.Canonical()
				} else {
					if endEntry := findEndEntry(table, openID); endEntry != nil {
						replacement = endReplacementText(endEntry, table, o)
					}
				}
				if replacement != "" {
					addOp(off, off+len(c.Text), replacement)
				}
			} else if m := reTmplComment.FindStringSubmatch(c.Text); m != nil {
				id := m[1]
				e := table.entries[id]
				if e != nil && e.Kind == kindComment {
					off := offsetOf(c.Slash)
					addOp(off, off+len(c.Text), e.Action.Canonical())
				}
			} else if m := reElseMarker.FindStringSubmatch(c.Text); m != nil {
				id := m[1]
				e := table.entries[id]
				if e != nil && e.Kind == kindElse {
					off := offsetOf(c.Slash)
					addOp(off, off+len(c.Text), e.Action.Canonical())
				}
			} else if m := reTmplInvoke.FindStringSubmatch(c.Text); m != nil {
				id := m[1]
				e := table.entries[id]
				if e != nil && e.Kind == kindTemplate {
					off := offsetOf(c.Slash)
					addOp(off, off+len(c.Text), e.Action.Canonical())
				}
			} else if m := reStandaloneExpr.FindStringSubmatch(c.Text); m != nil {
				id := m[1]
				e := table.entries[id]
				if e != nil && e.Kind == kindExpr {
					off := offsetOf(c.Slash)
					addOp(off, off+len(c.Text), e.Action.Canonical())
				}
			} else {
				// Block / line comments may contain placeholders:
				//   (a) repair-inserted wrappers with the DISTINCTIVE format
				//       `/*_gtxNN*/` (no spaces around the id) — replace the
				//       WHOLE comment with the original action.
				//   (b) original Go comments in the template that happened to
				//       contain a placeholder (e.g. `/* {{ .X }} */` or
				//       multi-line `/*\n{{ .X }}\n*/`) — splice ONLY the
				//       placeholder so the surrounding `/* */` is preserved.
				off := offsetOf(c.Slash)
				matches := reIdent.FindAllStringIndex(c.Text, -1)
				if len(matches) == 0 {
					continue
				}
				// Case (a): the whole comment is exactly `/*<id>*/` with no
				// whitespace, as emitted by repair or by the block-comment
				// opaque substitution.
				if len(matches) == 1 {
					m := matches[0]
					id := c.Text[m[0]:m[1]]
					if c.Text == "/*"+id+"*/" {
						e := table.entries[id]
						if e != nil && e.Kind == kindExpr {
							addOp(off, off+len(c.Text), e.Action.Canonical())
							continue
						}
						if e != nil && e.Kind == kindBlock {
							// Opaque block comment (or whole-block) — write
							// back the original raw bytes verbatim.
							addOp(off, off+len(c.Text), e.GoOpenText)
							continue
						}
					}
				}
				// Case (b): in-place splice of each placeholder inside the comment.
				for _, m := range matches {
					id := c.Text[m[0]:m[1]]
					e := table.entries[id]
					if e != nil && e.Kind == kindExpr {
						addOp(off+m[0], off+m[1], e.Action.Canonical())
					}
				}
			}
		}
	}

	result := applyOpsBytes(formatted, ops)
	// Strip any synthetic wrapper we prepended/appended.
	if usedWrapper.prefix != "" {
		result = bytes.TrimPrefix(result, []byte(usedWrapper.prefix))
	}
	if usedWrapper.suffix != "" {
		result = bytes.TrimSuffix(result, []byte(usedWrapper.suffix))
	}
	return result, nil
}

// ourIdent reports whether expr is an *ast.Ident whose Name matches one of our
// placeholder IDs, and returns that ID.
func ourIdent(expr ast.Expr, table *idTable) (string, bool) {
	id, ok := expr.(*ast.Ident)
	if !ok {
		return "", false
	}
	if _, exists := table.entries[id.Name]; exists {
		return id.Name, true
	}
	return "", false
}

func findEndEntry(table *idTable, openID string) *entry {
	for _, id := range table.order {
		e := table.entries[id]
		if e.Kind == kindEnd && e.PairID == openID {
			return e
		}
	}
	return nil
}

// restoreInString scans the bytes of a string literal (quotes included) for
// placeholder occurrences and records a replacement op for each one.
func restoreInString(lit *ast.BasicLit, litOffset int, table *idTable, re *regexp.Regexp, addOp func(int, int, string)) {
	s := lit.Value // includes the surrounding quotes
	for _, m := range re.FindAllStringIndex(s, -1) {
		id := s[m[0]:m[1]]
		e := table.entries[id]
		if e == nil || e.Kind != kindExpr {
			continue
		}
		addOp(litOffset+m[0], litOffset+m[1], e.Action.Canonical())
	}
}

// applyOpsBytes is the restore-side splicer. Multiple ops may, in rare cases,
// overlap (for example when the same identifier is matched both as an Ident
// and inside a string literal). Overlaps are conservatively dropped.
func applyOpsBytes(src []byte, ops []op) []byte {
	sortOps(ops)
	for i := 1; i < len(ops); i++ {
		if ops[i].start < ops[i-1].end {
			// Drop the later overlapping op by collapsing its range.
			ops[i] = op{start: ops[i-1].end, end: ops[i-1].end, replacement: ""}
		}
	}
	var buf bytes.Buffer
	buf.Grow(len(src))
	cur := 0
	for _, o := range ops {
		if o.end <= o.start {
			continue
		}
		buf.Write(src[cur:o.start])
		buf.WriteString(o.replacement)
		cur = o.end
	}
	buf.Write(src[cur:])
	return buf.Bytes()
}
