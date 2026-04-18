package gotmplfmt

import (
	"bytes"
	"fmt"
	"strings"
	"text/template/parse"
)

// substitute produces a "Go-equivalent" byte stream by walking the parse.Tree
// and replacing each action with an appropriate placeholder, and also builds
// the substitution table used to restore the original actions afterwards.
func substitute(src []byte, pr *parseResult, actions []rawAction, o *Options) ([]byte, *idTable, error) {
	table := newIDTable(src)

	// Precompute the Go context at each action position.
	ctxMap := contextAt(src, actions)
	// Precompute which actions are inside a Go `/* ... */` block comment.
	// Those actions are skipped; the entire enclosing block comment is
	// replaced by an opaque single-line placeholder below so gofmt can't
	// reformat the comment's inner content (e.g. adding alignment spaces
	// to lines inside the comment).
	inBlockComment, blockCmtSpans := findBlockCommentsWithActions(src, actions)

	// parse.Tree node Pos points to the inner pipeline of an action, so we look
	// up the action whose [Start, End) interval contains that position.
	findActionContaining := func(pos int) (rawAction, int, bool) {
		for i, a := range actions {
			if pos >= a.Start && pos < a.End {
				return a, i, true
			}
		}
		return rawAction{}, -1, false
	}

	// First pass: build an entry per action (preserving order).
	// open/close pairing is tracked via the recursive walk structure.
	var ops []op

	var walk func(n parse.Node) error
	walk = func(n parse.Node) error {
		switch x := n.(type) {
		case *parse.ListNode:
			if x == nil {
				return nil
			}
			for _, c := range x.Nodes {
				if err := walk(c); err != nil {
					return err
				}
			}
		case *parse.TextNode:
			// no-op: a TextNode is preserved verbatim from src.
		case *parse.ActionNode:
			a, _, ok := findActionContaining(int(x.Pos))
			if !ok {
				return fmt.Errorf("action at pos %d not found in raw scan", x.Pos)
			}
			// Actions inside Go block comments pass through unchanged.
			if inBlockComment[a.Start] {
				return nil
			}
			// Template variable declarations/assignments ({{ $x := expr }}) produce
			// no rendered output. Treat them like control flow — emit a line-comment
			// marker instead of an identifier placeholder.
			if x.Pipe != nil && len(x.Pipe.Decl) > 0 {
				e := table.nextComment(&a)
				ops = append(ops, op{start: a.Start, end: a.End, replacement: e.GoOpenText})
			} else if isStandaloneAtDeclScope(src, a, ctxMap[a.Start]) {
				// Bare `{{ .Decl }}` sitting alone on its own line between
				// declarations (or inside a struct/interface body) renders
				// to a full declaration at execute time. A bare identifier
				// placeholder there would be invalid Go; substitute with a
				// line-comment marker instead.
				e := table.nextExpr(&a)
				ops = append(ops, op{start: a.Start, end: a.End, replacement: "// " + e.ID})
			} else if isTrailingCommentPosition(src, a) {
				// Line-trailing action after a complete composite-literal
				// entry or statement (e.g. `Field: value, {{ .ProtoComment }}`
				// or `x := foo(); {{ .Log }}`). Substituting as a bare
				// identifier would let gofmt silently insert a spurious
				// trailing comma in multi-line composite literals. Use a
				// distinctive block-comment placeholder instead — gofmt
				// treats it as a trailing comment and leaves it alone.
				e := table.nextExpr(&a)
				ops = append(ops, op{start: a.Start, end: a.End, replacement: "/*" + e.ID + "*/"})
			} else {
				// Default: bare identifier placeholder. The repair pass in
				// repair.go converts identifiers to `/*id*/` block comments
				// after parse errors like "expected ';', found _gt" for
				// stmt-level trailing-comment positions.
				e := table.nextExpr(&a)
				ops = append(ops, op{start: a.Start, end: a.End, replacement: e.ID})
			}
		case *parse.IfNode:
			if err := walkBranch(x.Pos, &x.BranchNode, "if", &ops, table, actions, findActionContaining, ctxMap, walk, src); err != nil {
				return err
			}
		case *parse.RangeNode:
			if err := walkBranch(x.Pos, &x.BranchNode, "range", &ops, table, actions, findActionContaining, ctxMap, walk, src); err != nil {
				return err
			}
		case *parse.WithNode:
			if err := walkBranch(x.Pos, &x.BranchNode, "with", &ops, table, actions, findActionContaining, ctxMap, walk, src); err != nil {
				return err
			}
		case *parse.TemplateNode:
			a, _, ok := findActionContaining(int(x.Pos))
			if !ok {
				return fmt.Errorf("template at pos %d not found", x.Pos)
			}
			// `{{ block "X" . }} ... {{ end }}` also produces a TemplateNode
			// for the invocation. Leave block to the "uncovered" pass below
			// where it pairs with its matching {{ end }} and becomes a
			// marker region — emitting a bare `_gttmplNN()` call here would
			// leave an orphan `}` (from the end's close) and unbalance the
			// brace count.
			if strings.HasPrefix(strings.TrimSpace(a.Inner), "block ") {
				return nil
			}
			// `_gttmplNN()` is valid as expression or statement. It's only
			// invalid as a declaration-scope standalone form — i.e. an
			// action placed alone on its own line at top-level or inside
			// a struct/interface body. Use the call form whenever the
			// action shares its line with other source code (indicating
			// an expression context like `var x = {{ template ... }}`).
			ctx := ctxMap[a.Start]
			asExpr := true
			if ctx == ctxTopLevel || ctx == ctxStructBody || ctx == ctxInterfaceBody {
				if !hasPrecedingTextOnLine(src, a.Start) && !hasTrailingTextOnLine(src, a.End) {
					asExpr = false
				}
			}
			e := table.nextTemplate(&a, asExpr)
			ops = append(ops, op{start: a.Start, end: a.End, replacement: e.GoOpenText})
		case *parse.CommentNode:
			a, _, ok := findActionContaining(int(x.Pos))
			if !ok {
				return fmt.Errorf("comment at pos %d not found", x.Pos)
			}
			e := table.nextComment(&a)
			ops = append(ops, op{start: a.Start, end: a.End, replacement: e.GoOpenText})
		case *parse.BreakNode:
			a, _, ok := findActionContaining(int(x.Pos))
			if !ok {
				return fmt.Errorf("break at pos %d not found", x.Pos)
			}
			// `{{ break }}` appears only inside a `{{ range }}` whose body
			// we substitute as a marker region — it has no Go statement
			// semantics in our intermediate. Use a line-comment marker so
			// the raw `{{ break }}` text can be restored verbatim instead
			// of being left in the source for gofmt to mangle into
			// `{ { break } }`.
			e := table.nextComment(&a)
			ops = append(ops, op{start: a.Start, end: a.End, replacement: e.GoOpenText})
		case *parse.ContinueNode:
			a, _, ok := findActionContaining(int(x.Pos))
			if !ok {
				return fmt.Errorf("continue at pos %d not found", x.Pos)
			}
			e := table.nextComment(&a)
			ops = append(ops, op{start: a.Start, end: a.End, replacement: e.GoOpenText})
		default:
			// Other node types will be handled as they become relevant.
		}
		return nil
	}

	// Walk the root tree.
	if err := walk(pr.root.Root); err != nil {
		return nil, nil, err
	}
	// Walk any {{ define }} sub-trees — their node positions reference the same
	// source bytes, so the ops merge naturally. Skip the root tree itself
	// (parse.Tree.Parse adds it to treeSet too).
	for name, dt := range pr.treeSet {
		if name == pr.root.Name || dt == pr.root || dt.Root == nil {
			continue
		}
		if err := walk(dt.Root); err != nil {
			return nil, nil, err
		}
	}

	// Actions consumed by walk are tracked by their presence in ops. Any action
	// NOT yet covered (e.g. {{ define "x" }}, {{ block "x" . }}, and their
	// matching {{ end }}) must also be substituted so that go/format sees valid
	// Go. Turn them into line-comment markers.
	//
	// Build a set of all action positions already covered by an op.
	// An op's byte range [start, end) may span multiple actions (opaque blocks),
	// so we mark every action whose byte range overlaps with any existing op.
	covered := make(map[int]bool, len(ops))
	for _, o := range ops {
		for j := range actions {
			if actions[j].Start >= o.start && actions[j].Start < o.end {
				covered[actions[j].Start] = true
			}
		}
	}
	// Process uncovered actions. For define/block we pair with the matching
	// {{ end }} via balance-matching over the actions list (depth tracking
	// of all if/range/with/define/block opens and ends). This is more
	// robust than a simple stack because it doesn't rely on walkBranch
	// having consumed every non-define {{ end }} first.
	// Pair define/block opens with their {{ end }} via depth tracking across
	// ALL actions (ignoring `covered`). Every if/range/with/define/block open
	// counts as +1 depth; every `end` counts as -1. This is robust even when
	// walkBranch covered some ends at wrong positions.
	paired := map[int]int{} // end action index -> open action index (for define/block)
	for i := range actions {
		a := &actions[i]
		inner := strings.TrimSpace(a.Inner)
		if !strings.HasPrefix(inner, "define ") && !strings.HasPrefix(inner, "block ") {
			continue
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
					paired[j] = i
				}
			}
			if depth == 0 {
				break
			}
		}
	}

	for i := range actions {
		a := &actions[i]
		if covered[a.Start] {
			continue
		}
		inner := strings.TrimSpace(a.Inner)

		switch {
		case strings.HasPrefix(inner, "define ") || strings.HasPrefix(inner, "block "):
			// Emit open. Wrap in func if the body is statement-level AND the
			// surrounding Go context is declaration-scope (top-level or a
			// struct/interface body). In stmt-scope (inside a function) the
			// body already parses as statements, and a nested
			// `func _gotmplfmt_body_X()` declaration would be a Go error.
			e := table.nextComment(a)
			outerCtx := ctxMap[a.Start]
			canWrap := outerCtx == ctxTopLevel || outerCtx == ctxStructBody || outerCtx == ctxInterfaceBody
			if canWrap && defineBodyNeedsFuncWrap(src, a.End, actions, i) {
				e.GoOpenText = fmt.Sprintf("// %s\nfunc _gotmplfmt_body_%s() {", e.ID, e.ID)
				e.GoCloseTxt = fmt.Sprintf("}\n// %s_end", e.ID)
			}
			ops = append(ops, op{start: a.Start, end: a.End, replacement: e.GoOpenText})

		case inner == "end":
			if openIdx, ok := paired[i]; ok {
				// Find the open's entry ID by matching start position.
				openAct := actions[openIdx]
				var openEntry *entry
				for _, id := range table.order {
					if e := table.entries[id]; e.Action != nil && e.Action.Start == openAct.Start {
						openEntry = e
						break
					}
				}
				if openEntry != nil {
					endEntry := table.nextEnd(a, openEntry.ID)
					ops = append(ops, op{start: a.Start, end: a.End, replacement: endEntry.GoCloseTxt})
					continue
				}
			}
			// Orphan {{ end }} — comment marker.
			e := table.nextComment(a)
			ops = append(ops, op{start: a.Start, end: a.End, replacement: e.GoOpenText})

		default:
			switch {
			case strings.HasPrefix(inner, "$"):
				e := table.nextComment(a)
				ops = append(ops, op{start: a.Start, end: a.End, replacement: e.GoOpenText})
			case inner == "else",
				strings.HasPrefix(inner, "else "),
				strings.HasPrefix(inner, "else\t"),
				strings.HasPrefix(inner, "else if"):
				e := table.nextComment(a)
				ops = append(ops, op{start: a.Start, end: a.End, replacement: e.GoOpenText})
			}
		}
	}

	// For each Go block comment that contains a template action, replace
	// the entire `/* ... */` with an opaque token so gofmt cannot reformat
	// the comment's interior (e.g. adding spaces to align inner lines).
	// The original text is stashed on the entry for later restoration.
	// Replace each block comment that contains a template action with a
	// single-line opaque block-comment token (`/*_gtblkNN*/`). Go treats
	// block comments as whitespace in every syntactic position, so the
	// token is accepted at top level, inside expressions, struct bodies,
	// etc. On restore the token is expanded back to the original multi-
	// line comment verbatim — preserving any alignment or template action
	// text that gofmt would otherwise normalize.
	for _, s := range blockCmtSpans {
		raw := string(src[s.start:s.end])
		e := table.nextBlock(raw)
		ops = append(ops, op{start: s.start, end: s.end, replacement: "/*" + e.ID + "*/"})
	}

	// Apply ops to src in ascending byte-offset order.
	return applyOps(src, ops), table, nil
}

// walkBranch handles the shared logic for if/range/with (open, body, else, end).
func walkBranch(openPos parse.Pos, b *parse.BranchNode, kind string, ops *[]op, table *idTable, actions []rawAction, findActionContaining func(int) (rawAction, int, bool), ctxMap map[int]ctxKind, walk func(parse.Node) error, src []byte) error {
	openAct, _, ok := findActionContaining(int(openPos))
	if !ok {
		return fmt.Errorf("%s open at pos %d not found", kind, openPos)
	}
	endAct, found := findEndAction(b, actions, openAct)
	if !found {
		return fmt.Errorf("%s end not found for open at pos %d", kind, openPos)
	}

	// Detect whether either open or end shares its line with other source code.
	sharesLineOpen := hasTrailingTextOnLine(src, openAct.End) || hasPrecedingTextOnLine(src, openAct.Start)
	sharesLineEnd := hasTrailingTextOnLine(src, endAct.End) || hasPrecedingTextOnLine(src, endAct.Start)
	oneLiner := !containsNewline(src, openAct.Start, endAct.End)

	if oneLiner && (sharesLineOpen || sharesLineEnd) {
		// One-liner with mixed code on its line: collapse the whole block into one opaque identifier.
		// Examples:
		//   {{ if .A }} x {{ else }} y {{ end }}          (single-line one-liner)
		//   var x = {{ if .A }}1{{ else }}2{{ end }}      (expression position)
		//   []int{ {{ range .Items }}{{ . }},{{ end }} }  (inside a composite literal)
		return emitOpaqueBlock(ops, table, src, openAct, endAct)
	}
	if sharesLineOpen || sharesLineEnd {
		// Multi-line block whose opening/closing line also contains other source code
		// cannot be safely restored using either marker mode (line comments eat the
		// remainder of the line) or multi-line opaque mode (the continuation lines
		// would lose their indent). Surface an explicit error; the user should move
		// {{ range ... }} or {{ end }} onto its own line.
		return fmt.Errorf("%s block spans multiple lines but shares its opening/closing line with other code at offsets [%d, %d]; place {{ %s ... }} and {{ end }} on their own lines", kind, openAct.Start, endAct.End, kind)
	}

	// Otherwise always use marker mode (line-comment markers around the block).
	// Previously we also had a stmt mode that substituted `if _gtif01 { ... }` to
	// let gofmt apply nested indentation, but that made the template structure
	// itself carry indent semantics, double-indenting alongside the Go structure.
	// New policy: templates are pure markers; indentation inside Go code is left
	// entirely to gofmt's natural decisions.
	var openEntry *entry
	switch kind {
	case "if":
		openEntry = table.nextIf(&openAct, false)
	case "range":
		openEntry = table.nextRange(&openAct, false)
	case "with":
		openEntry = table.nextWith(&openAct, false)
	}
	*ops = append(*ops, op{start: openAct.Start, end: openAct.End, replacement: openEntry.GoOpenText})

	// body
	if err := walk(b.List); err != nil {
		return err
	}

	// else: if b.ElseList is non-nil there must be an {{ else }} action before it.
	if b.ElseList != nil {
		// Find the {{ else }} action that sits immediately before the first ElseList node.
		elseAct, found := findElseAction(b, actions)
		if found {
			elseEntry := table.nextElse(&elseAct, openEntry.ID)
			*ops = append(*ops, op{start: elseAct.Start, end: elseAct.End, replacement: elseEntry.GoOpenText})
		}
		// Distinguish `{{ else if X }}` (chain, shares outer {{ end }}) from
		// `{{ else }}{{ if X }}` (regular nested if with its own {{ end }}).
		// The parse tree represents both identically; the source's else-action
		// inner text disambiguates ("else if ..." vs "else").
		elseIfChain := found && strings.HasPrefix(strings.TrimSpace(elseAct.Inner), "else if")
		if elseIfChain {
			// Walk the else-if chain without calling walkBranch on the inner
			// IfNodes (they share the outer {{ end }}).
			list := b.ElseList
			firstIteration := true
			for list != nil {
				inner := extractElseIfInner(list)
				if inner == nil {
					if err := walk(list); err != nil {
						return err
					}
					break
				}
				if !firstIteration {
					elseIfAct, _, ok := findActionContaining(int(inner.Pos))
					if ok {
						markerEntry := table.nextElse(&elseIfAct, openEntry.ID)
						*ops = append(*ops, op{start: elseIfAct.Start, end: elseIfAct.End, replacement: markerEntry.GoOpenText})
					}
				}
				if inner.List != nil {
					if err := walk(inner.List); err != nil {
						return err
					}
				}
				list = inner.ElseList
				firstIteration = false
			}
		} else {
			// Plain `{{ else }}` — walk the ElseList normally; nested {{ if }}
			// actions within it have their own {{ end }} and are safe to walkBranch.
			if err := walk(b.ElseList); err != nil {
				return err
			}
		}
	}

	endEntry := table.nextEnd(&endAct, openEntry.ID)
	*ops = append(*ops, op{start: endAct.Start, end: endAct.End, replacement: endEntry.GoCloseTxt})

	return nil
}

// extractElseIfInner returns the inner IfNode if ElseList is the parse-tree
// representation of `{{ else if }}` — i.e. it contains exactly one IfNode
// (possibly surrounded by whitespace-only TextNodes). Returns nil otherwise.
func extractElseIfInner(list *parse.ListNode) *parse.IfNode {
	if list == nil {
		return nil
	}
	var inner *parse.IfNode
	for _, n := range list.Nodes {
		switch nn := n.(type) {
		case *parse.TextNode:
			if strings.TrimSpace(string(nn.Text)) != "" {
				return nil
			}
		case *parse.IfNode:
			if inner != nil {
				return nil
			}
			inner = nn
		default:
			return nil
		}
	}
	return inner
}

// isTrailingCommentPosition reports whether the action sits at a line-trailing
// comment position in a composite-literal entry (or similar construct where
// gofmt would otherwise insert a spurious trailing comma). Specifically the
// line must look like `KEY: VALUE, {{ .Action }}` — a `key: value` element
// followed by `,` and then the action as the sole trailing token.
//
// Statement positions that merely end in `,` (e.g. `return x, {{ .B }}`) do
// NOT qualify — the action there is an expression value and needs to be
// substituted as an identifier so Go can parse it.
func isTrailingCommentPosition(src []byte, a rawAction) bool {
	if !hasPrecedingTextOnLine(src, a.Start) || hasTrailingTextOnLine(src, a.End) {
		return false
	}
	// Immediately preceding byte (skipping ws) must be `,` or `;`.
	i := a.Start - 1
	for i >= 0 && (src[i] == ' ' || src[i] == '\t' || src[i] == '\r') {
		i--
	}
	if i < 0 || src[i] == '\n' {
		return false
	}
	if src[i] != ',' && src[i] != ';' {
		return false
	}
	// The same line before the `,` must contain a `key: value` style entry:
	// a `:` appears, and it is not part of `:=`. Return statements and other
	// multi-value expressions don't satisfy this and fall through to the
	// default identifier substitution.
	lineStart := i
	for lineStart > 0 && src[lineStart-1] != '\n' {
		lineStart--
	}
	line := src[lineStart:i]
	hasKV := false
	for j := 0; j < len(line); j++ {
		if line[j] == ':' {
			if j+1 < len(line) && line[j+1] == '=' {
				continue
			}
			hasKV = true
			break
		}
	}
	return hasKV
}

// isStandaloneAtDeclScope reports whether the action sits alone on its own
// line in a scope where a bare identifier wouldn't parse as Go — i.e. between
// top-level declarations or inside a struct/interface body. Such actions are
// substituted as line-comment markers.
func isStandaloneAtDeclScope(src []byte, a rawAction, ctx ctxKind) bool {
	if ctx != ctxTopLevel && ctx != ctxStructBody && ctx != ctxInterfaceBody {
		return false
	}
	return !hasPrecedingTextOnLine(src, a.Start) && !hasTrailingTextOnLine(src, a.End)
}

// blockCmtSpan is a byte range of a Go `/* ... */` block comment that
// contains at least one template action. The entire range is replaced by an
// opaque identifier during substitute so gofmt cannot reformat its content.
type blockCmtSpan struct{ start, end int }

// findBlockCommentsWithActions scans src for every Go `/* ... */` block
// comment, then returns (a) the set of action-start offsets that fall
// inside any such comment, and (b) the spans of those comments that
// contain at least one action. The comment's raw text is the unit that
// gets replaced by an opaque placeholder during substitution.
func findBlockCommentsWithActions(src []byte, actions []rawAction) (map[int]bool, []blockCmtSpan) {
	inside := map[int]bool{}
	var allSpans []blockCmtSpan
	i := 0
	for i < len(src) {
		c := src[i]
		switch c {
		case '"':
			i = skipString(src, i, '"')
		case '\'':
			i = skipString(src, i, '\'')
		case '`':
			i = skipRawString(src, i)
		case '/':
			if i+1 < len(src) && src[i+1] == '/' {
				i = skipLineComment(src, i)
			} else if i+1 < len(src) && src[i+1] == '*' {
				start := i
				i = skipBlockComment(src, i)
				allSpans = append(allSpans, blockCmtSpan{start: start, end: i})
			} else {
				i++
			}
		default:
			i++
		}
	}
	var hot []blockCmtSpan
	for _, s := range allSpans {
		hasAction := false
		for _, a := range actions {
			if a.Start >= s.start && a.End <= s.end {
				inside[a.Start] = true
				hasAction = true
			}
		}
		if hasAction {
			hot = append(hot, s)
		}
	}
	return inside, hot
}

// containsNewline reports whether src[start:end] contains a newline byte.
func containsNewline(src []byte, start, end int) bool {
	if end > len(src) {
		end = len(src)
	}
	for i := start; i < end; i++ {
		if src[i] == '\n' {
			return true
		}
	}
	return false
}

// emitOpaqueBlock emits a single op that replaces the raw byte range
// src[openAct.Start:endAct.End] with one identifier placeholder. The inner
// actions are not walked recursively.
func emitOpaqueBlock(ops *[]op, table *idTable, src []byte, openAct, endAct rawAction) error {
	rawText := string(src[openAct.Start:endAct.End])
	e := table.nextBlock(rawText)
	*ops = append(*ops, op{start: openAct.Start, end: endAct.End, replacement: e.ID})
	return nil
}

// findElseAction returns the {{ else }} action that sits directly between
// b.List and b.ElseList. It searches backwards from ElseList's first node to
// avoid matching a nested inner {{ else }}.
func findElseAction(b *parse.BranchNode, actions []rawAction) (rawAction, bool) {
	elseListPos := int(b.ElseList.Position())
	// Search backwards from elseListPos — the closest {{ else }} before the
	// ElseList is the one that belongs to this branch (not to an inner block).
	var best *rawAction
	for i := range actions {
		a := &actions[i]
		if a.Start >= elseListPos {
			break
		}
		inner := strings.TrimSpace(a.Inner)
		if inner == "else" || strings.HasPrefix(inner, "else ") || strings.HasPrefix(inner, "else\t") || strings.HasPrefix(inner, "else if") {
			best = a
		}
	}
	if best != nil {
		return *best, true
	}
	return rawAction{}, false
}

// findEndAction locates the closing {{ end }} for a branch. It scans actions
// forward from just after the open action, tracking nesting depth so that an
// inner block's {{ end }} is not mistaken for the outer block's.
func findEndAction(b *parse.BranchNode, actions []rawAction, openAct rawAction) (rawAction, bool) {
	_ = b
	depth := 0
	for _, a := range actions {
		if a.Start <= openAct.Start {
			continue
		}
		inner := strings.TrimSpace(a.Inner)
		switch {
		case strings.HasPrefix(inner, "if ") || inner == "if",
			strings.HasPrefix(inner, "range ") || inner == "range",
			strings.HasPrefix(inner, "with ") || inner == "with",
			strings.HasPrefix(inner, "define ") || inner == "define",
			strings.HasPrefix(inner, "block ") || inner == "block":
			depth++
		case inner == "end":
			if depth == 0 {
				return a, true
			}
			depth--
		}
	}
	return rawAction{}, false
}

type op struct {
	start       int
	end         int
	replacement string
}

func applyOps(src []byte, ops []op) []byte {
	// Sort by ascending start offset, then copy src while splicing in each
	// op's replacement. Placeholder ranges should cover disjoint byte
	// regions, but a few code paths produce opaque-block ops that swallow
	// inner action ops (e.g. a one-liner `{{ if }} ... {{ end }}` compiles to
	// a single opaque replacement covering every inner action). When that
	// happens, ops may overlap — the inner ops are redundant and we drop
	// them by keeping only the outermost op for each overlapping cluster.
	sortOps(ops)
	deduped := ops[:0]
	for _, o := range ops {
		if len(deduped) > 0 && o.start < deduped[len(deduped)-1].end {
			continue
		}
		deduped = append(deduped, o)
	}
	ops = deduped
	var buf bytes.Buffer
	buf.Grow(len(src))
	cur := 0
	for _, o := range ops {
		if o.start < cur {
			continue
		}
		buf.Write(src[cur:o.start])
		repl := o.replacement
		// If the replacement begins with a line-comment marker `//` and
		// there is already non-whitespace content on this line in the
		// buffer, the `//` would extend the preceding line comment (or
		// attach to a preceding identifier). Insert a newline separator.
		if strings.HasPrefix(repl, "//") && lineHasNonWhitespaceBefore(buf.Bytes()) {
			buf.WriteByte('\n')
		}
		buf.WriteString(repl)
		// If the replacement ends as a line comment and the next byte in
		// src is a `/` (i.e. another marker follows adjacently, as in
		// `{{ define "x" }}{{ end }}`), the two `//` comments would fuse.
		// Terminate this marker with a newline.
		if endsWithLineComment(repl) {
			next := src[o.end:]
			if len(next) > 0 && next[0] == '/' {
				buf.WriteByte('\n')
			}
		}
		cur = o.end
	}
	buf.Write(src[cur:])
	return buf.Bytes()
}

// endsWithLineComment reports whether the replacement text's last non-empty
// line is a Go line comment (`// ...`). A trailing `\n` means the comment is
// already terminated and we don't need to worry about the following byte.
func endsWithLineComment(s string) bool {
	if s == "" || strings.HasSuffix(s, "\n") {
		return false
	}
	i := strings.LastIndexByte(s, '\n')
	last := s[i+1:]
	return strings.HasPrefix(strings.TrimLeft(last, " \t"), "//")
}

// lineHasNonWhitespaceBefore reports whether the current line in buf (the
// bytes after the last `\n`) contains any non-whitespace character.
func lineHasNonWhitespaceBefore(buf []byte) bool {
	for i := len(buf) - 1; i >= 0; i-- {
		c := buf[i]
		if c == '\n' {
			return false
		}
		if c != ' ' && c != '\t' && c != '\r' {
			return true
		}
	}
	return false
}

// defineBodyNeedsFuncWrap heuristically decides whether a {{ define }} body
// (starting at bodyStart in src) is statement-level and therefore needs a
// synthetic `func _() { ... }` wrapper to parse as Go.
//
// We scan the body until the matching {{ end }} action. Lines that begin with
// a top-level declaration keyword (func, type, var, const, import, package)
// mean the body is declaration-level — no wrap needed.
func defineBodyNeedsFuncWrap(src []byte, bodyStart int, actions []rawAction, openIdx int) bool {
	// Find matching {{ end }} for this define by scanning forward through
	// actions with depth tracking.
	endOff := len(src)
	depth := 1
	for j := openIdx + 1; j < len(actions); j++ {
		a := actions[j]
		in := strings.TrimSpace(a.Inner)
		switch {
		case strings.HasPrefix(in, "if ") || in == "if",
			strings.HasPrefix(in, "range ") || in == "range",
			strings.HasPrefix(in, "with ") || in == "with",
			strings.HasPrefix(in, "define ") || in == "define",
			strings.HasPrefix(in, "block ") || in == "block":
			depth++
		case in == "end":
			depth--
			if depth == 0 {
				endOff = a.Start
			}
		}
		if depth == 0 {
			break
		}
	}
	// Scan lines in src[bodyStart:endOff]; if any line's first non-whitespace
	// token is a Go declaration keyword, don't wrap.
	i := bodyStart
	for i < endOff {
		lineStart := i
		for i < endOff && src[i] != '\n' {
			i++
		}
		line := string(src[lineStart:i])
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			i++
			continue
		}
		// Skip template actions and Go comments.
		if strings.HasPrefix(trimmed, "{{") || strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "/*") {
			i++
			continue
		}
		// Declaration keywords at line start indicate declaration-level body.
		for _, kw := range []string{"func ", "type ", "var ", "const ", "import ", "package "} {
			if strings.HasPrefix(trimmed, kw) {
				return false
			}
		}
		// Found a non-declaration line → needs wrap.
		return true
	}
	// Empty body — doesn't matter.
	return false
}

// hasTrailingTextOnLine reports whether any non-whitespace byte appears between
// pos and the next newline (or EOF).
func hasTrailingTextOnLine(src []byte, pos int) bool {
	for i := pos; i < len(src); i++ {
		c := src[i]
		if c == '\n' {
			return false
		}
		if c == ' ' || c == '\t' || c == '\r' {
			continue
		}
		return true
	}
	return false
}

// hasPrecedingTextOnLine reports whether any non-whitespace byte appears between
// the previous newline (or BOF) and pos.
func hasPrecedingTextOnLine(src []byte, pos int) bool {
	for i := pos - 1; i >= 0; i-- {
		c := src[i]
		if c == '\n' {
			return false
		}
		if c == ' ' || c == '\t' || c == '\r' {
			continue
		}
		return true
	}
	return false
}

func sortOps(ops []op) {
	// Simple insertion sort; ops count is bounded by the action count (typically small).
	for i := 1; i < len(ops); i++ {
		for j := i; j > 0 && ops[j-1].start > ops[j].start; j-- {
			ops[j-1], ops[j] = ops[j], ops[j-1]
		}
	}
}
