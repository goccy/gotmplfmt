package gotmplfmt

import (
	"bytes"
	"fmt"
	"go/format"
	"regexp"
	"strconv"
	"strings"
	"text/template"
	"text/template/parse"
)

type Formatter func(text []byte) ([]byte, error)

type Options struct {
	LeftDelim  string
	RightDelim string
	IndentUnit string
	GoFormat   Formatter

	// AnnotateEnd: when true, each {{ end }} in the output is followed by a template
	// comment showing which open action it closes.
	//   example: {{ range .Types }} ... {{ end }}{{/* range .Types */}}
	// Since template syntax does not allow inline comments inside end like
	// `{{ end /* ... */ }}`, the annotation is emitted as an adjacent template
	// comment action right after end. The rendered output is unaffected.
	AnnotateEnd bool
}

func Source(src []byte) ([]byte, error) {
	return Format(src, nil)
}

func Format(src []byte, opts *Options) ([]byte, error) {
	o := fillDefaults(opts)
	// Top-level `{{ define "X" }}...{{ end }}` blocks render as independent
	// Go source files at template-execution time. If any are present, format
	// each body on its own before the outer pass so that (a) a body can
	// carry its own `package` clause without conflicting with the outer
	// file's package clause, and (b) the rest of the outer formatting sees
	// the defines as empty regions.
	actions, err := scanActions(src, o.LeftDelim, o.RightDelim)
	if err != nil {
		return nil, err
	}
	ctxMap := contextAt(src, actions)
	if pairs := findTopLevelDefinePairs(src, actions, ctxMap); len(pairs) > 0 {
		return formatWithDefines(src, pairs, opts, o)
	}
	pr, err := parseTemplate("", src, o)
	if err != nil {
		return nil, err
	}
	return formatTree(src, pr, o)
}

// definePair locates the byte ranges of a `{{ define "X" }} ... {{ end }}`
// (or `{{ block "X" . }} ... {{ end }}`) at the top level.
type definePair struct {
	openStart, openEnd int // [{{ define "X" }}]
	endStart, endEnd   int // [{{ end }}]
}

// findTopLevelDefinePairs returns every {{ define }} or top-level {{ block }}
// opened at template depth 0 and at Go declaration scope in `actions`, paired
// with its matching {{ end }}. Inner actions (including nested defines) are
// part of the body region; the recursive Format call will process them.
//
// We only return a pair when recursive whole-file formatting of the body is
// safe — specifically, the body must be self-contained Go source (balanced
// braces and parens). Templates that use an editor wrapper pattern like
// `package _p\nfunc _() {` around a fragment with unbalanced braces fail
// this check and fall through to the default whole-file formatting path,
// which handles them correctly.
//
// `ctxMap` maps each action's Start offset to its surrounding Go context.
// Blocks inside function bodies (ctxStmt) must NOT be split — their body is
// statement-level and recursive formatting would misinterpret indentation.
func findTopLevelDefinePairs(src []byte, actions []rawAction, ctxMap map[int]ctxKind) []definePair {
	var out []definePair
	for i := 0; i < len(actions); i++ {
		a := actions[i]
		inner := strings.TrimSpace(a.Inner)
		isDefine := strings.HasPrefix(inner, "define ")
		isBlock := strings.HasPrefix(inner, "block ")
		if !isDefine && !isBlock {
			continue
		}
		if isBlock {
			// Only split a {{ block }} when it sits at Go declaration scope.
			// Inside a function body the block's rendered output is
			// statements, and recursive whole-file formatting of just the
			// body would produce the wrong indentation.
			ctx := ctxMap[a.Start]
			if ctx != ctxTopLevel && ctx != ctxStructBody && ctx != ctxInterfaceBody {
				continue
			}
		}
		depth := 1
		for j := i + 1; j < len(actions); j++ {
			jInner := strings.TrimSpace(actions[j].Inner)
			switch {
			case strings.HasPrefix(jInner, "if ") || jInner == "if",
				strings.HasPrefix(jInner, "range ") || jInner == "range",
				strings.HasPrefix(jInner, "with ") || jInner == "with",
				strings.HasPrefix(jInner, "define ") || jInner == "define",
				strings.HasPrefix(jInner, "block ") || jInner == "block":
				depth++
			case jInner == "end":
				depth--
				if depth == 0 {
					body := src[a.End:actions[j].Start]
					if bodyIsSelfContained(body) {
						out = append(out, definePair{
							openStart: a.Start, openEnd: a.End,
							endStart: actions[j].Start, endEnd: actions[j].End,
						})
					}
					i = j
					goto next
				}
			}
		}
	next:
	}
	return out
}

// bodyIsSelfContained reports whether a define body can be treated as an
// independent Go source file. We check that Go braces, brackets, and parens
// are balanced, skipping over strings, rune literals, raw strings, line
// comments, block comments, and template action text. An unbalanced body
// indicates an "editor wrapper" pattern (e.g. `package _p\nfunc _() {\n...}`
// where the user writes only a fragment inside the define) — recursively
// formatting that body as a standalone file would fail or silently drop
// content, so the caller should fall back to whole-file formatting.
func bodyIsSelfContained(body []byte) bool {
	braces, brackets, parens := 0, 0, 0
	i := 0
	for i < len(body) {
		c := body[i]
		switch c {
		case '"':
			i = skipString(body, i, '"')
			continue
		case '\'':
			i = skipString(body, i, '\'')
			continue
		case '`':
			i = skipRawString(body, i)
			continue
		case '/':
			if i+1 < len(body) && body[i+1] == '/' {
				i = skipLineComment(body, i)
				continue
			}
			if i+1 < len(body) && body[i+1] == '*' {
				i = skipBlockComment(body, i)
				continue
			}
		case '{':
			if i+1 < len(body) && body[i+1] == '{' {
				// Template action — scan past the closing }}.
				end := strings.Index(string(body[i+2:]), "}}")
				if end < 0 {
					return false
				}
				i += 2 + end + 2
				continue
			}
			braces++
		case '}':
			braces--
		case '[':
			brackets++
		case ']':
			brackets--
		case '(':
			parens++
		case ')':
			parens--
		}
		i++
	}
	return braces == 0 && brackets == 0 && parens == 0
}

// formatWithDefines handles the recursive-by-define flow. Each define body is
// formatted as an independent unit, the outer file is formatted with the
// bodies emptied out (so the outer's Go context is undisturbed by body
// declarations), and the formatted bodies are spliced back into the outer
// output.
func formatWithDefines(src []byte, pairs []definePair, opts *Options, o *Options) ([]byte, error) {
	// Format each body independently.
	formattedBodies := make([][]byte, len(pairs))
	for i, p := range pairs {
		body := src[p.openEnd:p.endStart]
		fb, err := Format(body, opts)
		if err != nil {
			return nil, fmt.Errorf("define body #%d: %w", i+1, err)
		}
		formattedBodies[i] = fb
	}
	// Build a "reduced" outer source with each define body replaced by an
	// empty body (still keeping the `{{ define }}` / `{{ end }}` actions).
	var reduced bytes.Buffer
	cur := 0
	for _, p := range pairs {
		reduced.Write(src[cur:p.openEnd])
		cur = p.endStart
	}
	reduced.Write(src[cur:])
	// Format the outer.
	pr, err := parseTemplate("", reduced.Bytes(), o)
	if err != nil {
		return nil, err
	}
	outer, err := formatTree(reduced.Bytes(), pr, o)
	if err != nil {
		return nil, err
	}
	// Walk the formatted outer to find each define pair's position and
	// splice in the corresponding formatted body.
	outerActions, err := scanActions(outer, o.LeftDelim, o.RightDelim)
	if err != nil {
		return nil, err
	}
	outerCtxMap := contextAt(outer, outerActions)
	outerPairs := findTopLevelDefinePairs(outer, outerActions, outerCtxMap)
	if len(outerPairs) != len(pairs) {
		return nil, fmt.Errorf("define count mismatch after outer format: %d vs %d", len(outerPairs), len(pairs))
	}
	var buf bytes.Buffer
	cur = 0
	for i, op := range outerPairs {
		buf.Write(outer[cur:op.openEnd])
		body := formattedBodies[i]
		// Ensure the body is surrounded by newlines so the open/end actions
		// and the body each sit on their own line in the output.
		if len(body) == 0 {
			// Empty define — leave as-is; avoid inserting two blank lines.
		} else {
			if !bytes.HasPrefix(body, []byte("\n")) {
				buf.WriteByte('\n')
			}
			buf.Write(body)
			if !bytes.HasSuffix(body, []byte("\n")) {
				buf.WriteByte('\n')
			}
		}
		cur = op.endStart
	}
	buf.Write(outer[cur:])
	return buf.Bytes(), nil
}

// parseResult holds the parse output: the root tree plus {{ define }} sub-trees
// that originated from the target source (not from associated templates).
type parseResult struct {
	root    *parse.Tree
	treeSet map[string]*parse.Tree // only trees defined by the target source
}

// parseTemplate parses a template with ParseComments | SkipFuncCheck mode.
// An optional pre-populated treeSet (e.g. from associated templates loaded via
// ParseFS) can be passed so that {{ template "x" }} cross-references resolve.
func parseTemplate(name string, src []byte, o *Options) (*parseResult, error) {
	t := parse.New(name)
	t.Mode = parse.ParseComments | parse.SkipFuncCheck
	treeSet := map[string]*parse.Tree{}
	if _, err := t.Parse(string(src), o.LeftDelim, o.RightDelim, treeSet); err != nil {
		return nil, fmt.Errorf("template parse: %w", err)
	}
	return &parseResult{root: t, treeSet: treeSet}, nil
}

// FormatWith formats src using the configuration of t. If opts does not
// specify delimiters, FormatWith infers them from t — so a caller that does
// `t := template.New(...).Delims("<%", "%>")` can then call
// `FormatWith(t, src, nil)` without re-specifying the delimiters.
//
// opts takes precedence where it is non-empty, so callers can still override
// indent unit, the Formatter callback, etc.
func FormatWith(t *template.Template, src []byte, opts *Options) ([]byte, error) {
	merged := &Options{}
	if opts != nil {
		*merged = *opts
	}
	if merged.LeftDelim == "" && t != nil {
		if tc, err := t.Clone(); err == nil {
			if parsed, err := tc.Parse(string(src)); err == nil {
				l, r := detectDelims(parsed.Tree, src)
				merged.LeftDelim = l
				merged.RightDelim = r
			}
		}
	}
	return Format(src, merged)
}

// formatTreeError wraps a go/format failure with context that points the
// user at the likely template action responsible. The raw go/format error
// references byte offsets inside the substituted Go source, which is opaque
// to a template author — so we convert the first error's offset into the
// nearest template action's line in the original template source.
func formatTreeError(src, subst []byte, goErr error, actions []rawAction, o *Options) error {
	_ = o
	// The error may wrap a scanner.ErrorList. Extract the first error's
	// position by searching its string for `line:col:` prefix.
	msg := goErr.Error()
	line, col, ok := parseLineCol(msg)
	if !ok {
		return fmt.Errorf("go format: %w", goErr)
	}
	// Translate (line, col) in subst into a byte offset.
	substOff := lineColToOffset(subst, line, col)
	if substOff < 0 {
		return fmt.Errorf("go format: %w\n(intermediate Go source excerpt unavailable)", goErr)
	}
	// Find nearest action to substOff. The substituted source was produced
	// by applying ops to src sequentially, so approximate the mapping by
	// comparing the bytes emitted so far against the action starts.
	nearestAction := findNearestActionBySubstOffset(src, actions, substOff)
	snippet := substSnippet(subst, substOff)
	if nearestAction != nil {
		srcLine, srcCol := offsetToLineCol(src, nearestAction.Start)
		return fmt.Errorf(
			"go format failed near template action at %s:%d:%d (%q):\n  %s\nintermediate Go source at the error position:\n%s",
			"<source>", srcLine, srcCol, nearestAction.Raw, goErr, snippet,
		)
	}
	return fmt.Errorf("go format: %w\nintermediate Go source at the error position:\n%s", goErr, snippet)
}

// parseLineCol looks for "NN:MM:" at the beginning of an error message or
// after a wrapped-error separator and returns (line, col, true). Returns
// (0, 0, false) if no position is found.
func parseLineCol(msg string) (int, int, bool) {
	// scanner.Error.Error() format: "<name>:<line>:<col>: <msg>"
	// (or "<line>:<col>: <msg>" when name is empty).
	// Walk the string looking for the first `DD:DD:` pattern.
	for i := 0; i < len(msg); i++ {
		if msg[i] < '0' || msg[i] > '9' {
			continue
		}
		j := i
		for j < len(msg) && msg[j] >= '0' && msg[j] <= '9' {
			j++
		}
		if j < len(msg) && msg[j] == ':' {
			a, _ := strconv.Atoi(msg[i:j])
			k := j + 1
			l := k
			for l < len(msg) && msg[l] >= '0' && msg[l] <= '9' {
				l++
			}
			if l > k && l < len(msg) && msg[l] == ':' {
				b, _ := strconv.Atoi(msg[k:l])
				if a > 0 && b > 0 {
					return a, b, true
				}
			}
		}
	}
	return 0, 0, false
}

func lineColToOffset(buf []byte, line, col int) int {
	if line < 1 || col < 1 {
		return -1
	}
	off := 0
	curLine := 1
	for off < len(buf) && curLine < line {
		if buf[off] == '\n' {
			curLine++
		}
		off++
	}
	if curLine != line {
		return -1
	}
	return off + col - 1
}

func offsetToLineCol(buf []byte, off int) (int, int) {
	line, col := 1, 1
	if off > len(buf) {
		off = len(buf)
	}
	for i := 0; i < off; i++ {
		if buf[i] == '\n' {
			line++
			col = 1
		} else {
			col++
		}
	}
	return line, col
}

// findNearestActionBySubstOffset approximates the byte offset in the original
// src that corresponds to substOff by walking the actions in source order.
// Since we don't retain ops here we re-derive them: every action consumes its
// [Start, End) range in src and emits a placeholder of some length in subst;
// non-action stretches are copied 1:1. This gives a piecewise-linear mapping
// close enough for "nearest action" reporting.
func findNearestActionBySubstOffset(src []byte, actions []rawAction, substOff int) *rawAction {
	_ = src
	substCursor := 0
	srcCursor := 0
	for i := range actions {
		a := actions[i]
		gap := a.Start - srcCursor
		if substCursor+gap >= substOff {
			if i > 0 {
				srcPos := srcCursor + (substOff - substCursor)
				if abs(srcPos-actions[i-1].End) < abs(srcPos-a.Start) {
					return &actions[i-1]
				}
			}
			return &actions[i]
		}
		substCursor += gap
		// The action contributes a placeholder. Assume an upper bound
		// (original action length + a generous marker overhead) so the
		// cursor advances past this action's substituted region.
		substCursor += 24 + (a.End - a.Start)
		if substCursor >= substOff {
			return &actions[i]
		}
		srcCursor = a.End
	}
	if len(actions) > 0 {
		return &actions[len(actions)-1]
	}
	return nil
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func substSnippet(subst []byte, off int) string {
	if off < 0 {
		off = 0
	}
	if off > len(subst) {
		off = len(subst)
	}
	start := off - 80
	if start < 0 {
		start = 0
	}
	end := off + 80
	if end > len(subst) {
		end = len(subst)
	}
	return "  " + string(subst[start:end])
}

// detectDelims finds the delimiter pair used in src. Parse has already
// accepted src (so we know it has matching delimiters somewhere), but the
// parse tree's Pos fields don't reliably indicate the open-delim position —
// parse.TemplateNode.Pos for example points to the pipeline argument, not
// the action's opening byte.
//
// We probe a small set of common delimiter pairs and pick the first whose
// open appears in src. This covers {{/}}, <%/%>, [[/]], <</>>, ((/)).
// Falls back to {{/}} if nothing matches — the caller's subsequent parse
// will fail and surface a real error in that case.
func detectDelims(tree *parse.Tree, src []byte) (string, string) {
	_ = tree
	candidates := [...]struct{ l, r string }{
		{"{{", "}}"},
		{"<%", "%>"},
		{"[[", "]]"},
		{"<<", ">>"},
		{"((", "))"},
	}
	for _, c := range candidates {
		if bytes.Contains(src, []byte(c.l)) && bytes.Contains(src, []byte(c.r)) {
			return c.l, c.r
		}
	}
	return "{{", "}}"
}

// wrapSpec describes a synthetic prefix/suffix added around the intermediate Go
// source so that go/format.Source (or the user's Formatter) receives valid Go.
type wrapSpec struct {
	prefix string
	suffix string
}

var defaultWrappers = []wrapSpec{
	{"", ""},
	{"package _p\n", ""},
	{"package _p\nfunc _() {\n", "\n}\n"},
}

func formatTree(src []byte, pr *parseResult, o *Options) ([]byte, error) {
	actions, err := scanActions(src, o.LeftDelim, o.RightDelim)
	if err != nil {
		return nil, err
	}
	subst, table, err := substitute(src, pr, actions, o)
	if err != nil {
		return nil, err
	}
	// Try formatting with progressively more aggressive wrappers until one
	// succeeds. Each wrapper is combined with a repair pass that iteratively
	// fixes common parse errors (missing commas, stray top-level blocks, etc.)
	// so that go/format.Source succeeds on templates whose substituted form
	// isn't valid Go on its own.
	var formatted []byte
	var usedWrap wrapSpec
	var lastErr error
	for _, w := range defaultWrappers {
		candidate := make([]byte, 0, len(w.prefix)+len(subst)+len(w.suffix))
		candidate = append(candidate, w.prefix...)
		candidate = append(candidate, subst...)
		candidate = append(candidate, w.suffix...)
		candidate = repairIntermediate(candidate)
		out, err := o.GoFormat(candidate)
		if err == nil {
			formatted = out
			usedWrap = w
			break
		}
		lastErr = err
	}
	if formatted == nil {
		return nil, formatTreeError(src, subst, lastErr, actions, o)
	}
	restored, err := restore(formatted, table, o)
	if err != nil {
		return nil, err
	}
	// Strip the synthetic wrapper. gofmt may have normalized whitespace
	// inside the wrapper (e.g. inserted a blank line between `package _p`
	// and `func _() {`), so fall back to a flexible regex strip when the
	// byte-exact TrimPrefix fails.
	wrappedInFunc := strings.Contains(usedWrap.prefix, "func _() {")
	if usedWrap.prefix != "" {
		restored = stripWrapperPrefix(restored, usedWrap.prefix)
	}
	if usedWrap.suffix != "" {
		restored = stripWrapperSuffix(restored, usedWrap.suffix)
	}
	// When attempt 3 (`package _p\nfunc _() {...}`) was used, gofmt added
	// one tab of indent to every line inside the func. Dedent now that
	// the wrapper is gone.
	if wrappedInFunc {
		restored = dedentOneTab(restored)
	}
	// Strip synthetic funcs inserted by substitute (`func _gotmplfmt_body_N() {`)
	// and by repair (`func _gotmplfmt_wrap_N() {`, `func _gotmplfmt_region_N() {`).
	restored = stripSyntheticWraps(restored)
	// Preserve separation between Go composite-literal braces and adjacent
	// template action delimiters. gofmt compacts `X{ a: b }` to `X{a: b}`,
	// which after restoration can produce `{{{ .X }}` or `}}}` sequences
	// that re-parse as malformed actions. Insert a single space between
	// `{` and the action's opening `{{` (and between a closing `}}` and
	// the following `}`) whenever the user had a space there originally.
	restored = reseparateBracesFromActions(restored, o.LeftDelim, o.RightDelim)
	// Collapse runs of 3+ consecutive newlines to 2. Synthetic-wrapper
	// stripping occasionally leaves an extra blank line where the `}` of
	// a `func _gotmplfmt_region_X() {` was removed — collapsing keeps
	// idempotency on successive Format passes.
	restored = collapseBlankLines(restored)
	return restored, nil
}

// dedentOneTab removes one leading tab from every line of src. Lines with
// no leading tab are left unchanged. We intentionally only strip tabs (not
// spaces) because gofmt uses tabs for its structural indentation.
func dedentOneTab(src []byte) []byte {
	var out bytes.Buffer
	out.Grow(len(src))
	atLineStart := true
	for _, c := range src {
		if atLineStart && c == '\t' {
			atLineStart = false
			continue
		}
		out.WriteByte(c)
		atLineStart = (c == '\n')
	}
	return out.Bytes()
}

// collapseBlankLines normalizes runs of 3+ consecutive `\n` to exactly 2,
// preserving both the original content spacing and idempotency. Go files
// conventionally use at most one blank line between declarations.
func collapseBlankLines(src []byte) []byte {
	var out bytes.Buffer
	out.Grow(len(src))
	nl := 0
	for _, c := range src {
		if c == '\n' {
			nl++
			if nl <= 2 {
				out.WriteByte(c)
			}
			continue
		}
		nl = 0
		out.WriteByte(c)
	}
	return out.Bytes()
}

// reseparateBracesFromActions restores a whitespace separator between a Go
// `{` / `}` and an adjacent template action delimiter. The input here is
// the fully-restored template source; we only need to defensively re-insert
// a space anywhere `{{...}}` would otherwise merge with a Go brace into an
// ambiguous `{{{` / `}}}` sequence. Since tolerating harmless extra spaces
// is safer than merging, we apply the rule uncondtionally when it would
// disambiguate.
func reseparateBracesFromActions(src []byte, ldelim, rdelim string) []byte {
	if len(src) == 0 {
		return src
	}
	// Pattern 1: `{` + `{{` → `{ {{` (also handles `{` + `{{-`).
	// Pattern 2: `}}` + `}` → `}} }` (also handles `-}}` + `}`).
	var out bytes.Buffer
	out.Grow(len(src))
	i := 0
	for i < len(src) {
		// Check for Pattern 1 at current position.
		if i+len(ldelim) < len(src) && src[i] == '{' && string(src[i+1:i+1+len(ldelim)]) == ldelim {
			out.WriteByte('{')
			out.WriteByte(' ')
			i++
			continue
		}
		// Check for Pattern 2: about to emit `}}` (end of action) followed by `}`.
		if i+len(rdelim) < len(src) && string(src[i:i+len(rdelim)]) == rdelim && src[i+len(rdelim)] == '}' {
			out.WriteString(rdelim)
			out.WriteByte(' ')
			i += len(rdelim)
			continue
		}
		out.WriteByte(src[i])
		i++
	}
	return out.Bytes()
}

// stripSyntheticWraps removes synthetic `func _gotmplfmt_XXX() { ... }` wrappers
// that were inserted during substitute (for {{ define }} statement bodies) or
// during repair (for bare {} blocks and marker regions).
//
// The wrap open/close lines are removed, and lines inside each wrap are
// dedented by one tab per enclosing wrap — gofmt adds one indentation level
// when it sees the synthetic func, so we must undo it for the content to sit
// at the user's intended depth.
func stripSyntheticWraps(src []byte) []byte {
	syntheticFuncRe := regexp.MustCompile(`(?m)^\s*func _gotmplfmt_(?:body|wrap|region)_[A-Za-z0-9_]+\(\) \{\s*$`)
	lines := bytes.Split(src, []byte("\n"))

	type openInfo struct{ lineIdx, braceDepth int }
	var stack []openInfo
	dropClose := make(map[int]bool)
	// dedentCount[i] = number of synthetic wraps enclosing line i (so we can
	// remove that many leading tabs added by gofmt).
	dedentCount := make([]int, len(lines))
	// insideBlockComment[i] = true when this line lies inside a multi-line
	// `/* ... */` block comment (not the opening or closing line). We must
	// NOT dedent such lines because Go block comment content is preserved
	// verbatim by gofmt and indentation inside the comment is user-authored.
	insideBlockComment := make([]bool, len(lines))
	inBlock := false
	for i, line := range lines {
		s := string(line)
		if !inBlock {
			// Check if a `/*` starts on this line and no matching `*/` closes it.
			if idx := strings.Index(s, "/*"); idx >= 0 {
				if !strings.Contains(s[idx+2:], "*/") {
					inBlock = true
				}
			}
		} else {
			// Inside a block: mark this line, then check for close.
			insideBlockComment[i] = true
			if strings.Contains(s, "*/") {
				inBlock = false
			}
		}
	}
	depth := 0
	for i, line := range lines {
		if syntheticFuncRe.Match(line) {
			stack = append(stack, openInfo{lineIdx: i, braceDepth: depth})
			depth++
			continue
		}
		dedentCount[i] = len(stack)
		if insideBlockComment[i] {
			// Inside a multi-line block comment: braces here don't
			// contribute to Go brace depth; just skip the line.
			continue
		}
		for _, c := range line {
			if c == '{' {
				depth++
			} else if c == '}' {
				depth--
				if len(stack) > 0 && depth == stack[len(stack)-1].braceDepth {
					// `}` on this line closes the most recent synthetic wrap.
					dropClose[i] = true
					stack = stack[:len(stack)-1]
					break
				}
			}
		}
	}

	var out bytes.Buffer
	for i, line := range lines {
		if syntheticFuncRe.Match(line) {
			continue
		}
		if dropClose[i] && strings.TrimSpace(string(line)) == "}" {
			continue
		}
		// Dedent this line by removing up to dedentCount[i] leading tabs —
		// undoing the indent that gofmt added because of the synthetic
		// func wrap. Lines inside block comments receive the same added
		// leading tab and must be dedented too.
		if n := dedentCount[i]; n > 0 {
			k := 0
			for k < n && k < len(line) && line[k] == '\t' {
				k++
			}
			line = line[k:]
		}
		if i > 0 {
			out.WriteByte('\n')
		}
		out.Write(line)
	}
	return out.Bytes()
}

// stripWrapperPrefix removes the synthetic prefix we prepended before
// formatting. gofmt often normalizes whitespace inside the wrapper (e.g. it
// inserts a blank line after `package _p`), so byte-exact TrimPrefix fails.
// Fall back to regex stripping that tolerates flexible whitespace between
// the wrapper's keywords.
func stripWrapperPrefix(b []byte, prefix string) []byte {
	if bytes.HasPrefix(b, []byte(prefix)) {
		return b[len(prefix):]
	}
	// Build a regex from the prefix by replacing every whitespace run with `\s+`.
	pat := wrapperRegex(prefix, true)
	if re := pat; re != nil {
		if loc := re.FindIndex(b); loc != nil && loc[0] == 0 {
			return b[loc[1]:]
		}
	}
	return b
}

// stripWrapperSuffix is the symmetric form for the suffix. gofmt may
// similarly reformat the closing `}` and preceding whitespace.
func stripWrapperSuffix(b []byte, suffix string) []byte {
	if bytes.HasSuffix(b, []byte(suffix)) {
		return b[:len(b)-len(suffix)]
	}
	pat := wrapperRegex(suffix, false)
	if re := pat; re != nil {
		locs := re.FindAllIndex(b, -1)
		if n := len(locs); n > 0 {
			last := locs[n-1]
			if last[1] == len(b) {
				return b[:last[0]]
			}
		}
	}
	return b
}

// wrapperRegex builds a regex that matches the given wrapper fragment with
// flexible whitespace. `anchoredStart=true` anchors to start of input (`^`).
func wrapperRegex(wrap string, anchoredStart bool) *regexp.Regexp {
	if wrap == "" {
		return nil
	}
	// Tokenize: split on whitespace runs.
	var parts []string
	i := 0
	for i < len(wrap) {
		if wrap[i] == ' ' || wrap[i] == '\t' || wrap[i] == '\n' || wrap[i] == '\r' {
			i++
			continue
		}
		j := i
		for j < len(wrap) && wrap[j] != ' ' && wrap[j] != '\t' && wrap[j] != '\n' && wrap[j] != '\r' {
			j++
		}
		parts = append(parts, regexp.QuoteMeta(wrap[i:j]))
		i = j
	}
	if len(parts) == 0 {
		return nil
	}
	sep := `\s+`
	body := strings.Join(parts, sep)
	// Allow leading/trailing whitespace.
	if anchoredStart {
		body = `\A\s*` + body + `\s*`
	} else {
		body = `\s*` + body + `\s*\z`
	}
	re, err := regexp.Compile(body)
	if err != nil {
		return nil
	}
	return re
}

func fillDefaults(opts *Options) *Options {
	o := &Options{}
	if opts != nil {
		*o = *opts
	}
	if o.LeftDelim == "" {
		o.LeftDelim = "{{"
	}
	if o.RightDelim == "" {
		o.RightDelim = "}}"
	}
	if o.IndentUnit == "" {
		o.IndentUnit = "\t"
	}
	if o.GoFormat == nil {
		o.GoFormat = format.Source
	}
	return o
}
