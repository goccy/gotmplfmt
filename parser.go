package gotmplfmt

import (
	"fmt"
	"strings"
)

// rawAction represents one {{ ... }} action in the source.
// It carries raw position information (byte range including delimiters, trim
// markers, etc.) that parse.Tree does not expose.
type rawAction struct {
	Start     int    // byte offset of the opening "{{"
	End       int    // byte offset just after the closing "}}"
	Inner     string // body without delimiters and without trim markers (leading/trailing spaces preserved)
	Raw       string // src[Start:End] verbatim
	TrimLeft  bool   // true when the action begins with "{{-"
	TrimRight bool   // true when the action ends with "-}}"

	LeftDelim  string // e.g. "{{"
	RightDelim string // e.g. "}}"
}

// Canonical rebuilds the action in a normalized form.
// e.g. "{{.Val}}" -> "{{ .Val }}", "{{-  .Val -}}" -> "{{- .Val -}}"
// Template comments `{{/* ... */}}` are kept as-is, since the template parser
// requires the leading `/*` to sit directly after the delimiter.
func (a rawAction) Canonical() string {
	inner := strings.TrimSpace(a.Inner)
	// Template comments are a special case: preserve `{{/* ... */}}` without adding spaces.
	if strings.HasPrefix(inner, "/*") && strings.HasSuffix(inner, "*/") {
		return a.Raw
	}
	var sb strings.Builder
	sb.WriteString(a.LeftDelim)
	if a.TrimLeft {
		sb.WriteByte('-')
	}
	sb.WriteByte(' ')
	sb.WriteString(inner)
	sb.WriteByte(' ')
	if a.TrimRight {
		sb.WriteByte('-')
	}
	sb.WriteString(a.RightDelim)
	return sb.String()
}

// scanActions scans the entire src and collects actions in source order.
// Go string literals and comments are not treated specially, matching the
// template engine which recognizes actions regardless of surrounding context.
func scanActions(src []byte, ldelim, rdelim string) ([]rawAction, error) {
	var out []rawAction
	s := string(src)
	i := 0
	for i < len(s) {
		start := strings.Index(s[i:], ldelim)
		if start < 0 {
			break
		}
		start += i
		// find matching rdelim
		end := strings.Index(s[start+len(ldelim):], rdelim)
		if end < 0 {
			return nil, fmt.Errorf("unterminated action at offset %d", start)
		}
		end = start + len(ldelim) + end + len(rdelim)

		body := s[start+len(ldelim) : end-len(rdelim)]
		trimL := strings.HasPrefix(body, "-") && len(body) > 1 && (body[1] == ' ' || body[1] == '\t')
		trimR := strings.HasSuffix(body, "-") && len(body) > 1 && (body[len(body)-2] == ' ' || body[len(body)-2] == '\t')
		inner := body
		if trimL {
			inner = strings.TrimPrefix(inner, "-")
		}
		if trimR {
			inner = strings.TrimSuffix(inner, "-")
		}

		out = append(out, rawAction{
			Start:      start,
			End:        end,
			Inner:      inner,
			Raw:        s[start:end],
			TrimLeft:   trimL,
			TrimRight:  trimR,
			LeftDelim:  ldelim,
			RightDelim: rdelim,
		})
		i = end
	}
	return out, nil
}
