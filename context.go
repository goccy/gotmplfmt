package gotmplfmt

// ctxKind is the Go syntactic context at an action position.
type ctxKind int

const (
	ctxTopLevel      ctxKind = iota // package level (between declarations)
	ctxStmt                         // position where a statement can appear (e.g. function body)
	ctxStructBody                   // inside type X struct { ... }
	ctxInterfaceBody                // inside type X interface { ... }
	ctxArgList                      // inside ( ... ) (function parameters or call arguments)
)

func (c ctxKind) String() string {
	switch c {
	case ctxTopLevel:
		return "top-level"
	case ctxStmt:
		return "stmt"
	case ctxStructBody:
		return "struct-body"
	case ctxInterfaceBody:
		return "interface-body"
	case ctxArgList:
		return "arg-list"
	}
	return "unknown"
}

// contextAt scans src linearly and determines the Go context at each action
// position. The returned map is keyed by action.Start (byte offset).
func contextAt(src []byte, actions []rawAction) map[int]ctxKind {
	actIdx := make(map[int]int, len(actions))
	for i, a := range actions {
		actIdx[a.Start] = i
	}
	result := make(map[int]ctxKind, len(actions))

	type brace struct {
		kind ctxKind
	}
	var braceStack []brace
	parenDepth := 0

	record := func(pos int) {
		cur := ctxTopLevel
		if parenDepth > 0 {
			cur = ctxArgList
		} else if len(braceStack) > 0 {
			cur = braceStack[len(braceStack)-1].kind
		}
		result[pos] = cur
	}

	i := 0
	for i < len(src) {
		// At an action position: record the context at its start and skip over it.
		if idx, ok := actIdx[i]; ok {
			a := actions[idx]
			record(a.Start)
			i = a.End
			continue
		}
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
				i = skipBlockComment(src, i)
			} else {
				i++
			}
		case '{':
			kind := ctxStmt
			if looksLikeStructOrInterface(src, i) == "struct" {
				kind = ctxStructBody
			} else if looksLikeStructOrInterface(src, i) == "interface" {
				kind = ctxInterfaceBody
			}
			braceStack = append(braceStack, brace{kind: kind})
			i++
		case '}':
			if len(braceStack) > 0 {
				braceStack = braceStack[:len(braceStack)-1]
			}
			i++
		case '(':
			parenDepth++
			i++
		case ')':
			if parenDepth > 0 {
				parenDepth--
			}
			i++
		default:
			i++
		}
	}
	return result
}

// looksLikeStructOrInterface inspects src[pos] (expected to be '{') and returns
// the keyword name if the preceding text (skipping whitespace/newlines) is
// "struct" or "interface"; otherwise it returns an empty string.
func looksLikeStructOrInterface(src []byte, pos int) string {
	i := pos - 1
	// Skip whitespace backwards.
	for i >= 0 && (src[i] == ' ' || src[i] == '\t' || src[i] == '\n') {
		i--
	}
	for _, kw := range []string{"struct", "interface"} {
		n := len(kw)
		if i+1 >= n && string(src[i+1-n:i+1]) == kw {
			// Word boundary check: the byte before the keyword must not be an identifier byte.
			if i+1-n == 0 {
				return kw
			}
			prev := src[i-n]
			if !isIdentByte(prev) {
				return kw
			}
		}
	}
	return ""
}

func isIdentByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func skipString(src []byte, start int, quote byte) int {
	i := start + 1
	for i < len(src) {
		if src[i] == '\\' && i+1 < len(src) {
			i += 2
			continue
		}
		if src[i] == quote {
			return i + 1
		}
		if src[i] == '\n' {
			// unterminated; best-effort
			return i
		}
		i++
	}
	return i
}

func skipRawString(src []byte, start int) int {
	i := start + 1
	for i < len(src) && src[i] != '`' {
		i++
	}
	if i < len(src) {
		return i + 1
	}
	return i
}

func skipLineComment(src []byte, start int) int {
	i := start + 2
	for i < len(src) && src[i] != '\n' {
		i++
	}
	return i
}

func skipBlockComment(src []byte, start int) int {
	i := start + 2
	for i+1 < len(src) {
		if src[i] == '*' && src[i+1] == '/' {
			return i + 2
		}
		i++
	}
	return len(src)
}
