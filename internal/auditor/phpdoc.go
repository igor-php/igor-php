package auditor

import (
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

// docblockBefore returns the PHPDoc comment (/** ... */) immediately preceding node, or "".
func docblockBefore(node *sitter.Node, content []byte) string {
	for prev := node.PrevSibling(); prev != nil; prev = prev.PrevSibling() {
		if prev.Kind() != "comment" {
			return ""
		}
		text := string(content[prev.StartByte():prev.EndByte()])
		if strings.HasPrefix(text, "/**") {
			return text
		}
	}
	return ""
}

// docblockReturnType resolves a @return (or @phpstan-return / @psalm-return) type from node's
// PHPDoc when a method declaration has no native PHP return type.
func docblockReturnType(node *sitter.Node, content []byte, lines []string, namespace, className string) string {
	doc := docblockBefore(node, content)
	if doc == "" {
		return ""
	}
	raw := extractDocblockReturnTag(doc)
	norm := normalizeDocblockType(raw)
	if norm == "" {
		return ""
	}
	return resolveDeclaredType(norm, lines, namespace, className)
}

// docblockPropType resolves a @var (or @phpstan-var / @psalm-var) type from member's PHPDoc
// when a property or promoted parameter has no native PHP type.
func docblockPropType(member *sitter.Node, propName string, content []byte, lines []string, namespace, className string) string {
	doc := docblockBefore(member, content)
	if doc == "" {
		return ""
	}
	raw := extractDocblockVarTag(doc, propName)
	norm := normalizeDocblockType(raw)
	if norm == "" {
		return ""
	}
	return resolveDeclaredType(norm, lines, namespace, className)
}

func extractDocblockReturnTag(doc string) string {
	var fallback string
	for _, line := range docblockLines(doc) {
		switch {
		case hasDocTag(line, "@phpstan-return"):
			if t, _ := readDocblockTypeToken(strings.TrimPrefix(line, "@phpstan-return")); t != "" {
				return t
			}
		case hasDocTag(line, "@psalm-return"):
			if t, _ := readDocblockTypeToken(strings.TrimPrefix(line, "@psalm-return")); t != "" {
				return t
			}
		case hasDocTag(line, "@return"):
			if t, _ := readDocblockTypeToken(strings.TrimPrefix(line, "@return")); t != "" {
				fallback = t
			}
		}
	}
	return fallback
}

func extractDocblockVarTag(doc, propName string) string {
	target := "$" + strings.TrimPrefix(propName, "$")
	var fallback string
	for _, line := range docblockLines(doc) {
		for _, tag := range []string{"@phpstan-var", "@psalm-var", "@var"} {
			if !hasDocTag(line, tag) {
				continue
			}
			t, matched := parseVarTagPayload(strings.TrimSpace(strings.TrimPrefix(line, tag)), target)
			if !matched || t == "" {
				continue
			}
			if tag != "@var" {
				return t
			}
			fallback = t
		}
	}
	return fallback
}

// parseVarTagPayload reads "@var Type [$name]" or "@var $name Type". When a variable name is
// written in the tag, it must match target.
func parseVarTagPayload(payload, target string) (string, bool) {
	if payload == "" {
		return "", false
	}
	if strings.HasPrefix(payload, "$") {
		fields := strings.Fields(payload)
		if len(fields) < 2 || fields[0] != target {
			return "", false
		}
		rest := strings.TrimSpace(strings.TrimPrefix(payload, fields[0]))
		t, _ := readDocblockTypeToken(rest)
		return t, t != ""
	}
	t, rest := readDocblockTypeToken(payload)
	if t == "" {
		return "", false
	}
	restFields := strings.Fields(rest)
	if len(restFields) > 0 && strings.HasPrefix(restFields[0], "$") && restFields[0] != target {
		return "", false
	}
	return t, true
}

func docblockLines(doc string) []string {
	trimmed := strings.TrimPrefix(doc, "/**")
	trimmed = strings.TrimSuffix(trimmed, "*/")
	rawLines := strings.Split(trimmed, "\n")
	out := make([]string, 0, len(rawLines))
	for _, l := range rawLines {
		l = strings.TrimSpace(l)
		l = strings.TrimPrefix(l, "*")
		l = strings.TrimSpace(l)
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

func hasDocTag(line, tag string) bool {
	if !strings.HasPrefix(line, tag) {
		return false
	}
	if len(line) == len(tag) {
		return false
	}
	next := line[len(tag)]
	return next == ' ' || next == '\t'
}

// readDocblockTypeToken reads a single PHPDoc type expression from the start of s, keeping
// spaces inside generic angle brackets, array shapes, or parentheses (e.g. array<int, Foo>).
func readDocblockTypeToken(s string) (string, string) {
	s = strings.TrimSpace(s)
	angle, brace, paren := 0, 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '<':
			angle++
		case '>':
			if angle > 0 {
				angle--
			}
		case '{':
			brace++
		case '}':
			if brace > 0 {
				brace--
			}
		case '(':
			paren++
		case ')':
			if paren > 0 {
				paren--
			}
		case ' ', '\t':
			if angle == 0 && brace == 0 && paren == 0 {
				return s[:i], strings.TrimSpace(s[i:])
			}
		}
	}
	return s, ""
}

// normalizeDocblockType strips generic arguments, normalizes PHPDoc pseudo-types, and collapses
// nullable single types (Foo|null -> Foo) so resolveDeclaredType can resolve their FQCN.
func normalizeDocblockType(raw string) string {
	stripped := strings.TrimSpace(stripGenericArgs(raw))
	if stripped == "" {
		return ""
	}
	stripped = strings.TrimPrefix(stripped, "?")
	if strings.ContainsAny(stripped, "&()") {
		return stripped
	}
	rawParts := strings.Split(stripped, "|")
	var parts []string
	seen := map[string]bool{}
	for _, p := range rawParts {
		p = strings.TrimPrefix(strings.TrimSpace(p), "?")
		if p == "" || strings.EqualFold(p, "null") {
			continue
		}
		mapped := mapDocblockAlias(p)
		key := strings.ToLower(mapped)
		if !seen[key] {
			seen[key] = true
			parts = append(parts, mapped)
		}
	}
	if len(parts) == 0 {
		return "null"
	}
	return strings.Join(parts, "|")
}

func stripGenericArgs(s string) string {
	var b strings.Builder
	angle, brace := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '<':
			angle++
		case '>':
			if angle > 0 {
				angle--
			}
		case '{':
			brace++
		case '}':
			if brace > 0 {
				brace--
			}
		default:
			if angle == 0 && brace == 0 {
				b.WriteByte(s[i])
			}
		}
	}
	return b.String()
}

func mapDocblockAlias(t string) string {
	if strings.HasSuffix(t, "[]") {
		return "array"
	}
	switch strings.ToLower(t) {
	case "$this":
		return "self"
	case "list", "non-empty-list", "non-empty-array":
		return "array"
	case "class-string", "interface-string", "trait-string", "enum-string", "non-empty-string", "literal-string", "numeric-string", "callable-string":
		return "string"
	case "positive-int", "negative-int", "non-negative-int", "non-positive-int", "int-mask", "int-mask-of":
		return "int"
	case "boolean":
		return "bool"
	case "integer":
		return "int"
	case "double":
		return "float"
	case "scalar":
		return "int|float|string|bool"
	}
	return t
}
