package auditor

import (
	"regexp"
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
func (decl *classDecl) docblockReturnType(node *sitter.Node, content []byte, lines []string, namespace, className string) string {
	return decl.resolveDocblockType(docblockReturnTypes(docblockBefore(node, content)), content, lines, namespace, className)
}

// docblockPropType resolves a @var (or @phpstan-var / @psalm-var) type from member's PHPDoc
// when a property or promoted parameter has no native PHP type.
func (decl *classDecl) docblockPropType(member *sitter.Node, propName string, content []byte, lines []string, namespace, className string) string {
	return decl.resolveDocblockType(docblockVarTypes(docblockBefore(member, content), propName), content, lines, namespace, className)
}

// resolveDocblockType resolves the first of the types a PHPDoc gives that names one class or only
// scalars. Any other one tells nothing the analysis can rely on, and the type stays unknown.
func (decl *classDecl) resolveDocblockType(types []string, content []byte, lines []string, namespace, className string) string {
	if len(types) > 0 && decl.docblockNames == nil {
		decl.docblockNames = declaredDocblockNames(content)
	}
	for _, raw := range types {
		if t := normalizeDocblockType(raw); t != "" && !decl.docblockNames[t] {
			return resolveDeclaredType(t, lines, namespace, className)
		}
	}
	return ""
}

// docblockTypeName matches the names a PHPDoc declares: @template T, @phpstan-type Row array{...},
// @phpstan-import-type Row from Other as OtherRow.
var docblockTypeName = regexp.MustCompile(`@(?:phpstan-|psalm-)?(?:template(?:-covariant|-contravariant)?|type|import-type)[ \t]+(\w+)(?:[ \t]+from[ \t]+[\w\\]+[ \t]+as[ \t]+(\w+))?`)

// declaredDocblockNames returns the names the PHPDocs of a file declare: T is not a class.
func declaredDocblockNames(content []byte) map[string]bool {
	names := map[string]bool{}
	for _, m := range docblockTypeName.FindAllSubmatch(content, -1) {
		names[string(m[1])], names[string(m[2])] = true, true
	}
	return names
}

// docblockReturnTypes lists the return types a PHPDoc gives, the most precise tag first.
func docblockReturnTypes(doc string) []string {
	var types []string
	for _, tag := range []string{"@phpstan-return", "@psalm-return", "@return"} {
		for _, line := range docblockLines(doc) {
			if hasDocTag(line, tag) {
				t, _ := readDocblockTypeToken(strings.TrimPrefix(line, tag))
				types = append(types, t)
			}
		}
	}
	return types
}

// docblockVarTypes lists the types a PHPDoc gives to a property, the most precise tag first.
func docblockVarTypes(doc, propName string) []string {
	target := "$" + strings.TrimPrefix(propName, "$")
	var types []string
	for _, tag := range []string{"@phpstan-var", "@psalm-var", "@var"} {
		for _, line := range docblockLines(doc) {
			if !hasDocTag(line, tag) {
				continue
			}
			if t, matched := parseVarTagPayload(strings.TrimSpace(strings.TrimPrefix(line, tag)), target); matched {
				types = append(types, t)
			}
		}
	}
	return types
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

// readDocblockTypeToken reads a PHPDoc type from the start of s, and returns the text that follows.
// It keeps the spaces inside brackets (array<int, Foo>) and around | and & (int | Foo). A type that
// goes on after the line (array{) is returned as "".
func readDocblockTypeToken(s string) (string, string) {
	s = strings.TrimSpace(s)
	depth, end := 0, len(s)
	for i := 0; i < len(s) && end == len(s); i++ {
		switch s[i] {
		case '<', '{', '(', '[':
			depth++
		case '>', '}', ')', ']':
			depth--
		case ' ', '\t':
			if depth == 0 && !joinsTypes(s, i) {
				end = i
			}
		}
	}
	t := s[:end]
	if depth != 0 || strings.HasSuffix(t, "|") || strings.HasSuffix(t, "&") {
		t = ""
	}
	return t, strings.TrimSpace(s[end:])
}

// joinsTypes reports whether the blank at i stands before or after the | or & of a type. The & of
// "Foo &$ref" belongs to the variable.
func joinsTypes(s string, i int) bool {
	before, after := strings.TrimRight(s[:i], " \t"), strings.TrimLeft(s[i:], " \t")
	return strings.HasSuffix(before, "|") || strings.HasSuffix(before, "&") || strings.HasPrefix(after, "|") ||
		(strings.HasPrefix(after, "&") && !strings.HasPrefix(after, "&$"))
}

// docblockWord matches a class or scalar name. key-of, 'draft', 12 or self::DRAFT are not one.
var docblockWord = regexp.MustCompile(`^\\?[A-Za-z_\x80-\xff][\w\x80-\xff]*(\\[A-Za-z_\x80-\xff][\w\x80-\xff]*)*$`)

// normalizeDocblockType strips generic arguments, maps the PHPDoc types to PHP ones, and drops null
// (Foo|null -> Foo). It returns "" for a type that names neither a single class nor only values
// without a class: a union with a class (int|Foo), an intersection, mixed, object, key-of<T>...
func normalizeDocblockType(raw string) string {
	stripped := strings.TrimSpace(stripGenericArgs(raw))
	if stripped == "" || strings.ContainsAny(stripped, "&()") {
		return ""
	}
	var parts []string
	seen, classes := map[string]bool{}, 0
	for _, p := range strings.Split(stripped, "|") {
		p = strings.TrimPrefix(strings.TrimSpace(p), "?")
		if strings.EqualFold(p, "null") {
			continue
		}
		mapped := mapDocblockAlias(p)
		if mapped == "" {
			return ""
		}
		if key := strings.ToLower(mapped); !seen[key] {
			seen[key] = true
			parts = append(parts, mapped)
			if !docblockValues[key] {
				classes++
			}
		}
	}
	if classes > 0 && len(parts) > 1 {
		return ""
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

// docblockValues are the types whose values are no object.
var docblockValues = map[string]bool{
	"int": true, "float": true, "string": true, "bool": true, "true": true, "false": true,
	"int|float|string|bool": true, "array": true, "void": true, "never": true,
}

// mapDocblockAlias returns the PHP type of a PHPDoc one, "" when it may hold any object.
func mapDocblockAlias(t string) string {
	if strings.HasSuffix(t, "[]") {
		return "array"
	}
	switch strings.ToLower(t) {
	case "$this", "static", "self":
		return "self"
	case "list", "non-empty-list", "non-empty-array":
		return "array"
	case "class-string", "interface-string", "trait-string", "enum-string", "non-empty-string", "literal-string", "numeric-string", "callable-string":
		return "string"
	case "positive-int", "negative-int", "non-negative-int", "non-positive-int", "int-mask", "int-mask-of", "integer":
		return "int"
	case "boolean":
		return "bool"
	case "double":
		return "float"
	case "scalar":
		return "int|float|string|bool"
	case "mixed", "object", "iterable", "callable", "resource", "numeric", "parent":
		return ""
	}
	if !docblockWord.MatchString(t) {
		return ""
	}
	return t
}
