package gotmplfmt

import (
	"fmt"
	"strings"
)

// entry is a single row in the substitution table.
type entry struct {
	ID         string     // e.g. "_gtx01"
	Kind       entryKind  // expr / if / range / with / elseif / else / ...
	Action     *rawAction // original action (nil for synthesized entries such as else)
	PairID     string     // open entry ID that a close entry (end) pairs with; empty when unused
	GoOpenText string     // Go snippet produced for the open side (e.g. "// _gtif01_begin")
	GoCloseTxt string     // Go snippet produced for the close side (e.g. "// _gtif01_end")
	IsStmt     bool       // true when the action sits at a statement position (Go-syntax conversion); false for marker mode
}

type entryKind int

const (
	kindExpr entryKind = iota
	kindIf
	kindElse
	kindEnd
	kindRange
	kindWith
	kindComment
	kindTemplate // {{ template "name" . }}
	kindBlock    // a whole inline block collapsed into one opaque identifier, e.g. {{ if }} x {{ else }} y {{ end }}
)

// idTable tracks numbering of placeholder IDs and maps them back to original actions.
type idTable struct {
	entries   map[string]*entry // id -> entry
	order     []string          // insertion order
	prefix    string            // "_gt"
	exprN     int               // counter for inline expressions
	ifN       int
	rangeN    int
	withN     int
	commentN  int
	templateN int
	blockN    int
	elseN     int
	width     int // zero-pad width (kept fixed at 2 for now)
}

func newIDTable(src []byte) *idTable {
	// Prefix collision avoidance: if "_gt" already appears in the source, switch prefix.
	prefix := "_gt"
	if strings.Contains(string(src), prefix) {
		// Fall back to "_gotmplfmt".
		prefix = "_gotmplfmt"
		if strings.Contains(string(src), prefix) {
			// Further collision: panic to surface the issue early.
			panic(fmt.Sprintf("gotmplfmt: placeholder prefix %q collides with source", prefix))
		}
	}
	return &idTable{
		entries: map[string]*entry{},
		prefix:  prefix,
		width:   2, // default 2 digits; could be widened based on total count
	}
}

func (t *idTable) nextExpr(a *rawAction) *entry {
	t.exprN++
	id := fmt.Sprintf("%sx%0*d", t.prefix, t.width, t.exprN)
	e := &entry{ID: id, Kind: kindExpr, Action: a}
	t.entries[id] = e
	t.order = append(t.order, id)
	return e
}

func (t *idTable) nextIf(a *rawAction, stmt bool) *entry {
	t.ifN++
	id := fmt.Sprintf("%sif%0*d", t.prefix, t.width, t.ifN)
	e := &entry{ID: id, Kind: kindIf, Action: a, IsStmt: stmt}
	if stmt {
		e.GoOpenText = fmt.Sprintf("if %s {", id)
	} else {
		// Marker mode: line comments at the start of a line. gofmt preserves line comments in place.
		e.GoOpenText = fmt.Sprintf("// %s_begin", id)
		e.GoCloseTxt = fmt.Sprintf("// %s_end", id)
	}
	t.entries[id] = e
	t.order = append(t.order, id)
	return e
}

func (t *idTable) nextElse(a *rawAction, openID string) *entry {
	t.elseN++
	// Include a per-call counter so chained `{{ else if }}` branches (which
	// all share the same openID) each get a unique entry.
	id := fmt.Sprintf("%selse%d_%s", t.prefix, t.elseN, openID)
	openEntry := t.entries[openID]
	stmt := openEntry != nil && openEntry.IsStmt
	e := &entry{ID: id, Kind: kindElse, Action: a, IsStmt: stmt, PairID: openID}
	if stmt {
		e.GoOpenText = "} else {"
	} else {
		e.GoOpenText = fmt.Sprintf("// %s", id)
	}
	t.entries[id] = e
	t.order = append(t.order, id)
	return e
}

func (t *idTable) nextEnd(a *rawAction, openID string) *entry {
	id := fmt.Sprintf("%send_%s", t.prefix, openID)
	openEntry := t.entries[openID]
	stmt := openEntry != nil && openEntry.IsStmt
	e := &entry{ID: id, Kind: kindEnd, Action: a, IsStmt: stmt, PairID: openID}
	if stmt {
		e.GoCloseTxt = "}"
	} else if openEntry != nil {
		e.GoCloseTxt = openEntry.GoCloseTxt // marker-mode close
	}
	t.entries[id] = e
	t.order = append(t.order, id)
	return e
}

func (t *idTable) nextRange(a *rawAction, stmt bool) *entry {
	t.rangeN++
	id := fmt.Sprintf("%srv%0*d", t.prefix, t.width, t.rangeN)
	e := &entry{ID: id, Kind: kindRange, Action: a, IsStmt: stmt}
	if stmt {
		e.GoOpenText = fmt.Sprintf("for range %s {", id)
	} else {
		e.GoOpenText = fmt.Sprintf("// %s_begin", id)
		e.GoCloseTxt = fmt.Sprintf("// %s_end", id)
	}
	t.entries[id] = e
	t.order = append(t.order, id)
	return e
}

// nextBlock creates an entry that collapses a whole inline block
// ({{ if }} x {{ else }} y {{ end }}) into a single opaque identifier.
// rawText is the raw byte range of the original block; it is written back
// verbatim at restore time.
func (t *idTable) nextBlock(rawText string) *entry {
	t.blockN++
	id := fmt.Sprintf("%sblk%0*d", t.prefix, t.width, t.blockN)
	e := &entry{ID: id, Kind: kindBlock}
	e.GoOpenText = rawText // repurposed field: stash the original text here
	t.entries[id] = e
	t.order = append(t.order, id)
	return e
}

func (t *idTable) nextTemplate(a *rawAction, asExpr bool) *entry {
	t.templateN++
	id := fmt.Sprintf("%stmpl%0*d", t.prefix, t.width, t.templateN)
	e := &entry{ID: id, Kind: kindTemplate, Action: a, IsStmt: asExpr}
	if asExpr {
		// Function call: valid as both an expression (e.g. `var x = f()`)
		// and a standalone statement inside a function body.
		e.GoOpenText = fmt.Sprintf("%s()", id)
	} else {
		// Position where a function call would be a Go syntax error —
		// between top-level declarations, or inside a struct/interface
		// body. Use a line-comment marker.
		e.GoOpenText = fmt.Sprintf("// %s", id)
	}
	t.entries[id] = e
	t.order = append(t.order, id)
	return e
}

func (t *idTable) nextComment(a *rawAction) *entry {
	t.commentN++
	id := fmt.Sprintf("%scm%0*d", t.prefix, t.width, t.commentN)
	e := &entry{ID: id, Kind: kindComment, Action: a}
	// Emit as a Go line comment (safe in every context).
	e.GoOpenText = fmt.Sprintf("// %s", id)
	// GoCloseTxt is used by nextEnd when this comment serves as the open of a
	// {{ define }}/{{ block }} pair.
	e.GoCloseTxt = fmt.Sprintf("// %s_end", id)
	t.entries[id] = e
	t.order = append(t.order, id)
	return e
}

func (t *idTable) nextWith(a *rawAction, stmt bool) *entry {
	t.withN++
	id := fmt.Sprintf("%sw%0*d", t.prefix, t.width, t.withN)
	e := &entry{ID: id, Kind: kindWith, Action: a, IsStmt: stmt}
	if stmt {
		e.GoOpenText = fmt.Sprintf("if %s {", id)
	} else {
		e.GoOpenText = fmt.Sprintf("// %s_begin", id)
		e.GoCloseTxt = fmt.Sprintf("// %s_end", id)
	}
	t.entries[id] = e
	t.order = append(t.order, id)
	return e
}
