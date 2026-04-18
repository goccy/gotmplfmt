package gotmplfmt

import (
	"bytes"
	"go/parser"
	"go/scanner"
	"go/token"
	"sort"
	"strconv"
	"strings"
)

// repairIntermediate applies repairs to the substituted Go source so that it
// parses without errors. Inspired by language-server incremental-parsing
// error recovery: parse, collect errors, apply minimal fixes, repeat.
func repairIntermediate(src []byte) []byte {
	// Iterative region-wrap: wrap marker regions that contain top-level
	// statement errors. Dedup across iterations by wrapped region's text
	// signature so we never wrap the same line range twice.
	wrapped := map[string]bool{}
	for iter := 0; iter < 20; iter++ {
		before := len(src)
		src = repairRegionWrapsOnce(src, wrapped)
		if len(src) == before {
			break
		}
	}
	// Token-level fixes (missing commas, bare braces).
	const maxIter = 10
	prevErrCount := -1
	for iter := 0; iter < maxIter; iter++ {
		repaired, changed, errCount := repairOnce(src)
		if !changed {
			return repaired
		}
		if prevErrCount >= 0 && errCount >= prevErrCount {
			return repaired
		}
		prevErrCount = errCount
		src = repaired
	}
	return src
}

// repairRegionWrapsOnce wraps outermost marker regions containing top-level
// statement errors. `wrapped` tracks regions we've already wrapped (by a text
// signature) to avoid duplicate wraps on subsequent iterations.
func repairRegionWrapsOnce(src []byte, wrapped map[string]bool) []byte {
	fset := token.NewFileSet()
	_, err := parser.ParseFile(fset, "", src, parser.AllErrors|parser.SkipObjectResolution)
	if err == nil {
		return src
	}
	errs, ok := err.(scanner.ErrorList)
	if !ok {
		return src
	}
	type span struct{ begin, end int }
	seenSpans := map[span]bool{}
	var spans []span
	for _, e := range errs {
		off := e.Pos.Offset
		if off < 0 || off > len(src) {
			continue
		}
		msg := e.Msg
		if !strings.Contains(msg, "expected declaration, found") || strings.Contains(msg, "expected declaration, found '{'") {
			continue
		}
		b, en, ok := findEnclosingMarkerRegion(src, off)
		if !ok {
			continue
		}
		if off < b || off > en {
			continue
		}
		// Region signature: the two marker lines' text. Stable across parse iterations.
		beginLine := extractLineAt(src, b)
		endLine := extractLineAt(src, en)
		sig := beginLine + "|" + endLine
		if wrapped[sig] {
			continue
		}
		s := span{b, en}
		if seenSpans[s] {
			continue
		}
		seenSpans[s] = true
		spans = append(spans, s)
		wrapped[sig] = true
	}
	if len(spans) == 0 {
		return src
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].begin > spans[j].begin })
	result := src
	for _, s := range spans {
		beginLineEnd := s.begin
		for beginLineEnd < len(result) && result[beginLineEnd] != '\n' {
			beginLineEnd++
		}
		insertAfter := beginLineEnd + 1
		if insertAfter > len(result) {
			insertAfter = len(result)
		}
		endLineStart := s.end
		for endLineStart > 0 && result[endLineStart-1] != '\n' {
			endLineStart--
		}
		if insertAfter > endLineStart {
			continue
		}
		buf := make([]byte, 0, len(result)+64)
		buf = append(buf, result[:insertAfter]...)
		buf = append(buf, []byte("func _gotmplfmt_region_"+strconv.Itoa(s.begin)+"() {\n")...)
		buf = append(buf, result[insertAfter:endLineStart]...)
		buf = append(buf, []byte("}\n")...)
		buf = append(buf, result[endLineStart:]...)
		result = buf
	}
	return result
}

// extractLineAt returns the line content at byte offset off in src (without newline).
func extractLineAt(src []byte, off int) string {
	if off < 0 || off >= len(src) {
		return ""
	}
	start := off
	for start > 0 && src[start-1] != '\n' {
		start--
	}
	end := off
	for end < len(src) && src[end] != '\n' {
		end++
	}
	return string(src[start:end])
}

func repairOnce(src []byte) ([]byte, bool, int) {
	fset := token.NewFileSet()
	_, err := parser.ParseFile(fset, "", src, parser.AllErrors|parser.SkipObjectResolution)
	if err == nil {
		return src, false, 0
	}
	errs, ok := err.(scanner.ErrorList)
	if !ok {
		return src, false, 1
	}

	// Collect fixes as (offset, replacement) tuples. Apply in reverse offset order.
	type fix struct {
		start int
		end   int
		repl  []byte
	}
	var fixes []fix

	for _, e := range errs {
		off := e.Pos.Offset
		if off < 0 || off > len(src) {
			continue
		}
		msg := e.Msg

		switch {
		case strings.Contains(msg, "missing ',' before newline"):
			// Insert `,` at the error position.
			fixes = append(fixes, fix{start: off, end: off, repl: []byte(",")})

		case strings.Contains(msg, "expected declaration, found '{'"):
			// Wrap the bare `{ ... }` block at top level in a synthetic func.
			matchEnd := findMatchingBrace(src, off)
			if matchEnd < 0 {
				continue
			}
			prefix := []byte("func _gotmplfmt_wrap_" + strconv.Itoa(off) + "() ")
			fixes = append(fixes, fix{start: off, end: off, repl: prefix})

		case strings.Contains(msg, "expected ';', found _gt"):
			// A trailing template action like `{{ .ProtoComment }}` was
			// substituted as a bare identifier after valid Go code on the
			// same line, e.g. `x := s.Y(Z) _gtx123`. Wrap the identifier in
			// a distinctive block comment (no whitespace around the id) so
			// that restore can distinguish it from original template block
			// comments of the form `/* {{ .X }} */` (which after substitute
			// look like `/* _gtxNN */` — with spaces).
			end := off
			for end < len(src) && isGoIdentByte(src[end]) {
				end++
			}
			if end > off {
				id := src[off:end]
				fixes = append(fixes, fix{start: off, end: end, repl: []byte("/*" + string(id) + "*/")})
			}
		}
		// Other error kinds are left alone — the wrapper-tries loop in
		// formatTree will fall through to the next wrapper choice if this
		// one still doesn't parse.
	}

	if len(fixes) == 0 {
		return src, false, len(errs)
	}

	// Deduplicate by (start,end,repl) and sort by start desc.
	sort.Slice(fixes, func(i, j int) bool { return fixes[i].start > fixes[j].start })
	seen := map[int]bool{}
	var buf bytes.Buffer
	buf.Write(src)
	result := buf.Bytes()
	for _, f := range fixes {
		if seen[f.start] {
			continue
		}
		seen[f.start] = true
		// Insert at f.start: result[:start] + repl + result[end:]
		newBuf := make([]byte, 0, len(result)+len(f.repl))
		newBuf = append(newBuf, result[:f.start]...)
		newBuf = append(newBuf, f.repl...)
		newBuf = append(newBuf, result[f.end:]...)
		result = newBuf
	}
	return result, true, len(errs)
}

// findEnclosingMarkerRegion looks around pos for the closest `// _gtXX_begin`
// marker comment that wraps pos. Returns (beginOffset, endOffset, ok).
func findEnclosingMarkerRegion(src []byte, pos int) (int, int, bool) {
	// Find all `// _gt..._begin` markers before pos, in reverse order.
	// Pair each with its matching `_end` marker. Return the innermost pair
	// that encloses pos.
	type marker struct {
		off  int
		id   string
		kind string // "begin" or "end"
	}
	var markers []marker
	i := 0
	for i < len(src) {
		nl := bytes.IndexByte(src[i:], '\n')
		var lineEnd int
		if nl < 0 {
			lineEnd = len(src)
		} else {
			lineEnd = i + nl
		}
		line := bytes.TrimSpace(src[i:lineEnd])
		if bytes.HasPrefix(line, []byte("//")) {
			body := bytes.TrimSpace(line[2:])
			if bytes.HasPrefix(body, []byte("_gt")) {
				b := string(body)
				switch {
				case strings.HasSuffix(b, "_begin"):
					id := strings.TrimSuffix(b, "_begin")
					markers = append(markers, marker{off: i, id: id, kind: "begin"})
				case strings.HasSuffix(b, "_end"):
					id := strings.TrimSuffix(b, "_end")
					markers = append(markers, marker{off: i, id: id, kind: "end"})
				default:
					// Skip else/template-invoke/inline-comment markers — they
					// are standalone (no paired _end).
					if strings.HasPrefix(b, "_gtelse") || strings.HasPrefix(b, "_gttmpl") {
						break
					}
					// A bare `// _gtcmN` is the open of a {{ define }}/{{ block }}
					// only if a matching `// _gtcmN_end` exists further in the source.
					if bytes.Contains(src, []byte("// "+b+"_end")) {
						markers = append(markers, marker{off: i, id: b, kind: "begin"})
					}
				}
			}
		}
		i = lineEnd + 1
	}
	// Find begin/end pairs enclosing pos via stack.
	type span struct{ begin, end int }
	var stack []marker
	var enclosing []span
	for _, m := range markers {
		switch m.kind {
		case "begin":
			stack = append(stack, m)
		case "end":
			if len(stack) > 0 && stack[len(stack)-1].id == m.id {
				top := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				if top.off <= pos && pos <= m.off {
					enclosing = append(enclosing, span{begin: top.off, end: m.off})
				}
			}
		}
	}
	if len(enclosing) == 0 {
		return 0, 0, false
	}
	// Return the OUTERMOST (largest span). Wrapping the outermost marker
	// region avoids nested named-function wraps that would themselves be
	// invalid Go.
	best := enclosing[0]
	for _, s := range enclosing[1:] {
		if s.end-s.begin > best.end-best.begin {
			best = s
		}
	}
	return best.begin, best.end, true
}

// findMatchingBrace returns the offset of the `}` matching the `{` at pos.
// Returns -1 if not found. Uses simple brace-depth tracking, ignoring quotes
// and comments for simplicity.
func isGoIdentByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func findMatchingBrace(src []byte, pos int) int {
	if pos >= len(src) || src[pos] != '{' {
		return -1
	}
	depth := 0
	i := pos
	for i < len(src) {
		c := src[i]
		switch c {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		case '"':
			i = skipString(src, i, '"')
			continue
		case '\'':
			i = skipString(src, i, '\'')
			continue
		case '`':
			i = skipRawString(src, i)
			continue
		case '/':
			if i+1 < len(src) && src[i+1] == '/' {
				i = skipLineComment(src, i)
				continue
			}
			if i+1 < len(src) && src[i+1] == '*' {
				i = skipBlockComment(src, i)
				continue
			}
		}
		i++
	}
	return -1
}
