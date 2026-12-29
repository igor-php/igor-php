package analyzer

import (
	"slices"
	"strings"

	"github.com/igor-php/igor-php/pkg/symbol"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

// cacheTarget identifies a property (on $this or self::/static::) and the leading keyed subscript
// dimensions written or guarded on it, e.g. attributesByResourceClass with keys ["$resourceClass"].
type cacheTarget struct {
	prop     string
	static   bool
	keys     []string
	keyNodes []*sitter.Node
	cacheKey string
	appended bool // followed by an unkeyed append dimension, e.g. $this->prop[$k][]
}

// covers reports whether a memoization guard on g also guards writes to w: same property and
// scope, and g's keys are a non-empty prefix of w's keys.
func (g cacheTarget) covers(w cacheTarget) bool {
	if g.prop != w.prop || g.static != w.static || len(g.keys) == 0 || len(w.keys) < len(g.keys) {
		return false
	}
	return slices.Equal(g.keys, w.keys[:len(g.keys)])
}

// tagKeyedCacheWrite marks the findings an assignment produced (from index before) as a keyed cache
// write when it stores into $this->prop[$key] or self::$prop[$key] and looks like memoization: the
// property is named after a cache, the value is computed once with ??=, or the enclosing method
// guards the write with isset() or array_key_exists(). The finding stays as it is (same message,
// same severity): the category and the key only change how it is presented, so the reviewer can
// check that no key derives from the request.
func (v *PHPVisitor) tagKeyedCacheWrite(assignment, left *sitter.Node, before int) {
	if len(v.findings) == before {
		return
	}
	target, ok := v.keyedCacheTarget(left)
	if !ok {
		return
	}
	lowerProp := strings.ToLower(target.prop)
	namedCache := strings.Contains(lowerProp, "cache") || strings.Contains(lowerProp, "memo")
	// ??= computes a value once per key; initializing a counter or a list (??= 0, ??= []) is no memoization,
	// and $this->prop[$k][] ??= ... appends a new null slot on every call.
	coalesced := !target.appended &&
		assignment.Kind() == "augmented_assignment_expression" &&
		hasChildOfKind(assignment, "??=") &&
		!isLiteral(assignment.ChildByFieldName("right"))
	if !namedCache && !coalesced && !v.hasMemoizationGuard(assignment, target) {
		return
	}
	for i := before; i < len(v.findings); i++ {
		v.findings[i].Category = symbol.CategoryCache
		v.findings[i].Property = target.prop
		v.findings[i].CacheKey = target.cacheKey
	}
}

// keyedCacheTarget extracts the property and leading keyed subscript prefix of $this->prop[$k]...
// or self::$prop[$k]... (including multi-dimensional appends $this->prop[$k][] = ..., where
// appended is true; a top-level append $this->prop[] = ... has no key and returns false).
func (v *PHPVisitor) keyedCacheTarget(left *sitter.Node) (cacheTarget, bool) {
	left = unwrapParens(left)
	if left == nil || left.Kind() != "subscript_expression" {
		return cacheTarget{}, false
	}
	var subs []*sitter.Node
	root := left
	for root != nil && root.Kind() == "subscript_expression" {
		subs = append(subs, root)
		root = root.NamedChild(0)
	}
	prop, static, ok := v.cachePropertyRoot(root)
	if !ok {
		return cacheTarget{}, false
	}

	var keys []string
	var keyNodes []*sitter.Node
	var lastKeyed *sitter.Node
	appended := false
	for i := len(subs) - 1; i >= 0; i-- {
		sub := subs[i]
		if sub.NamedChildCount() < 2 {
			appended = true
			break
		}
		keyNode := sub.NamedChild(1)
		keys = append(keys, v.normalizedKey(keyNode))
		keyNodes = append(keyNodes, keyNode)
		lastKeyed = sub
	}
	if lastKeyed == nil {
		return cacheTarget{}, false
	}

	cacheKey := strings.TrimSpace(string(v.content[root.EndByte():lastKeyed.EndByte()]))
	return cacheTarget{
		prop:     prop,
		static:   static,
		keys:     keys,
		keyNodes: keyNodes,
		cacheKey: cacheKey,
		appended: appended,
	}, true
}

// cachePropertyRoot returns the property name and whether it is static for $this->prop,
// self::$prop, or static::$prop.
func (v *PHPVisitor) cachePropertyRoot(root *sitter.Node) (string, bool, bool) {
	root = unwrapParens(root)
	if root == nil {
		return "", false, false
	}
	switch root.Kind() {
	case "member_access_expression":
		if obj := root.ChildByFieldName("object"); obj == nil || v.getContent(obj) != "$this" {
			return "", false, false
		}
		if name := root.ChildByFieldName("name"); name != nil {
			prop := v.getContent(name)
			if prop != "" && !strings.HasPrefix(prop, "{") && !strings.HasPrefix(prop, "$") {
				return prop, false, true
			}
		}
	case "scoped_property_access_expression":
		scope := root.ChildByFieldName("scope")
		name := root.ChildByFieldName("name")
		if scope == nil || name == nil {
			return "", false, false
		}
		if s := strings.ToLower(v.getContent(scope)); s != "self" && s != "static" {
			return "", false, false
		}
		prop := strings.TrimPrefix(v.getContent(name), "$")
		if prop != "" && !strings.HasPrefix(prop, "{") && !strings.HasPrefix(prop, "$") {
			return prop, true, true
		}
	}
	return "", false, false
}

// runsWhenIfConditionFalse reports whether assignment executes only when ifStmt's condition was
// false: either after an ifStmt whose body returns, or inside an else/elseif body of ifStmt.
func runsWhenIfConditionFalse(ifStmt, assignment *sitter.Node) bool {
	if ifStmt.EndByte() <= assignment.StartByte() {
		return true
	}
	for i := uint(0); i < ifStmt.NamedChildCount(); i++ {
		clause := ifStmt.NamedChild(i)
		switch clause.Kind() {
		case "else_clause", "else_if_clause":
			if containsNode(clause.ChildByFieldName("body"), assignment) {
				return true
			}
		}
	}
	return false
}

// keyExistsCondition parses a memoization guard condition built from isset() or array_key_exists()
// (with optional `!` negation or `=== true` / `=== false` boolean comparisons), returning the
// guarded cacheTarget and whether the condition tests absence.
func (v *PHPVisitor) keyExistsCondition(n *sitter.Node) (cacheTarget, bool, bool) {
	n = unwrapParens(n)
	if n == nil {
		return cacheTarget{}, false, false
	}
	switch n.Kind() {
	case "function_call_expression":
		if fn := n.ChildByFieldName("function"); fn != nil && strings.EqualFold(v.getContent(fn), "isset") {
			return v.issetCacheCondition(n)
		}
		target, ok := v.arrayKeyExistsTarget(n)
		return target, false, ok
	case "unary_op_expression":
		if n.NamedChildCount() == 1 && hasChildOfKind(n, "!") {
			target, neg, ok := v.keyExistsCondition(n.NamedChild(0))
			return target, !neg, ok
		}
	case "binary_expression":
		return v.binaryKeyExistsCondition(n)
	}
	return cacheTarget{}, false, false
}

// issetCacheCondition parses `isset($this->prop[$k])` (or chained `isset($this->p[$k1], $this->p[$k1][$k2])`).
func (v *PHPVisitor) issetCacheCondition(call *sitter.Node) (cacheTarget, bool, bool) {
	args := call.ChildByFieldName("arguments")
	if args == nil || args.NamedChildCount() == 0 {
		return cacheTarget{}, false, false
	}
	var prev cacheTarget
	for i := uint(0); i < args.NamedChildCount(); i++ {
		arg := args.NamedChild(i)
		if arg.Kind() != "argument" || arg.NamedChildCount() != 1 || arg.ChildByFieldName("name") != nil {
			return cacheTarget{}, false, false
		}
		cur, ok := v.keyedCacheTarget(arg.NamedChild(0))
		if !ok || cur.appended {
			return cacheTarget{}, false, false
		}
		if i > 0 && !prev.covers(cur) {
			return cacheTarget{}, false, false
		}
		prev = cur
	}
	return prev, false, true
}

// arrayKeyExistsTarget parses `array_key_exists($k, $this->prop)` (and nested `$this->prop[$k1]`).
func (v *PHPVisitor) arrayKeyExistsTarget(call *sitter.Node) (cacheTarget, bool) {
	if v.builtinName(call) != "array_key_exists" || hasVariadicPlaceholder(call) {
		return cacheTarget{}, false
	}
	keyArg, arrayArg, ok := v.arrayKeyExistsArgs(call)
	if !ok {
		return cacheTarget{}, false
	}
	arrayArg = unwrapParens(arrayArg)
	if arrayArg.Kind() == "subscript_expression" {
		prefix, ok := v.keyedCacheTarget(arrayArg)
		if !ok || prefix.appended {
			return cacheTarget{}, false
		}
		return cacheTarget{
			prop:     prefix.prop,
			static:   prefix.static,
			keys:     append(append([]string(nil), prefix.keys...), v.normalizedKey(keyArg)),
			keyNodes: append(append([]*sitter.Node(nil), prefix.keyNodes...), keyArg),
		}, true
	}
	prop, static, ok := v.cachePropertyRoot(arrayArg)
	if !ok {
		return cacheTarget{}, false
	}
	return cacheTarget{
		prop:     prop,
		static:   static,
		keys:     []string{v.normalizedKey(keyArg)},
		keyNodes: []*sitter.Node{keyArg},
	}, true
}

// arrayKeyExistsArgs returns the (key, array) argument expressions of an array_key_exists() call.
func (v *PHPVisitor) arrayKeyExistsArgs(call *sitter.Node) (*sitter.Node, *sitter.Node, bool) {
	args := call.ChildByFieldName("arguments")
	if args == nil || countArguments(call) != 2 {
		return nil, nil, false
	}
	var keyArg, arrayArg *sitter.Node
	pos := 0
	for i := uint(0); i < args.NamedChildCount(); i++ {
		arg := args.NamedChild(i)
		if arg.Kind() != "argument" || arg.NamedChildCount() == 0 {
			return nil, nil, false
		}
		val := arg.NamedChild(arg.NamedChildCount() - 1)
		if val.Kind() == "variadic_unpacking" {
			return nil, nil, false
		}
		if argName := arg.ChildByFieldName("name"); argName != nil {
			switch v.getContent(argName) {
			case "key":
				keyArg = val
			case "array":
				arrayArg = val
			default:
				return nil, nil, false
			}
			continue
		}
		if pos == 0 {
			keyArg = val
		} else {
			arrayArg = val
		}
		pos++
	}
	return keyArg, arrayArg, keyArg != nil && arrayArg != nil
}

// binaryKeyExistsCondition handles `($this->p[$k] ?? null) !== null`, boolean literal comparisons (`=== true`, `=== false`, ...) and
// multi-dimensional prefix chains (`isset($this->p[$k1]) && array_key_exists($k2, $this->p[$k1])`).
func (v *PHPVisitor) binaryKeyExistsCondition(n *sitter.Node) (cacheTarget, bool, bool) {
	opNode := n.ChildByFieldName("operator")
	left := n.ChildByFieldName("left")
	right := n.ChildByFieldName("right")
	if opNode == nil || left == nil || right == nil {
		return cacheTarget{}, false, false
	}
	op := strings.ToLower(v.getContent(opNode))
	switch op {
	case "===", "!==", "==", "!=", "<>":
		if target, ok := v.nullCoalescedEntry(nullComparand(left, right)); ok {
			return target, op == "===" || op == "==", true
		}
		if b, ok := v.boolLiteral(right); ok {
			return v.compareKeyExists(left, op, b)
		}
		if b, ok := v.boolLiteral(left); ok {
			return v.compareKeyExists(right, op, b)
		}
	case "&&", "and":
		return v.chainedKeyExists(left, right, false)
	case "||", "or":
		return v.chainedKeyExists(left, right, true)
	}
	return cacheTarget{}, false, false
}

// chainedKeyExists reads the checks of each dimension: all of them for a hit, any of them, negated,
// for a miss.
func (v *PHPVisitor) chainedKeyExists(left, right *sitter.Node, negated bool) (cacheTarget, bool, bool) {
	outer, outerNegated, ok := v.keyExistsCondition(left)
	if !ok || outerNegated != negated {
		return cacheTarget{}, false, false
	}
	inner, innerNegated, ok := v.keyExistsCondition(right)
	if !ok || innerNegated != negated || !outer.covers(inner) {
		return cacheTarget{}, false, false
	}
	return inner, negated, true
}

func (v *PHPVisitor) compareKeyExists(expr *sitter.Node, op string, val bool) (cacheTarget, bool, bool) {
	target, neg, ok := v.keyExistsCondition(expr)
	if !ok {
		return cacheTarget{}, false, false
	}
	equals := op == "===" || op == "=="
	if equals != val {
		neg = !neg
	}
	return target, neg, true
}

func (v *PHPVisitor) boolLiteral(n *sitter.Node) (bool, bool) {
	n = unwrapParens(n)
	if n == nil || n.Kind() != "boolean" {
		return false, false
	}
	switch strings.ToLower(v.getContent(n)) {
	case "true":
		return true, true
	case "false":
		return false, true
	}
	return false, false
}

// isSameCacheTarget reports whether expr reads the exact same property and subscript keys as ref.
func (v *PHPVisitor) isSameCacheTarget(expr *sitter.Node, ref cacheTarget) bool {
	got, ok := v.keyedCacheTarget(expr)
	if !ok || got.appended || got.prop != ref.prop || got.static != ref.static {
		return false
	}
	return slices.Equal(got.keys, ref.keys)
}

// normalizedKey renders an expression token-by-token without inter-token whitespace or outer
// parentheses, while preserving spaces inside string literals.
func (v *PHPVisitor) normalizedKey(n *sitter.Node) string {
	n = unwrapParens(n)
	if n == nil {
		return ""
	}
	var b strings.Builder
	v.writeNormalizedTokens(n, &b)
	return b.String()
}

func (v *PHPVisitor) writeNormalizedTokens(n *sitter.Node, b *strings.Builder) {
	if n == nil || n.Kind() == "comment" {
		return
	}
	if n.ChildCount() == 0 {
		b.WriteString(v.getContent(n))
		return
	}
	for i := uint(0); i < n.ChildCount(); i++ {
		v.writeNormalizedTokens(n.Child(i), b)
	}
}

func containsNode(outer, inner *sitter.Node) bool {
	return outer != nil && inner != nil && inner.StartByte() >= outer.StartByte() && inner.EndByte() <= outer.EndByte()
}

func hasElseIfClause(ifStmt *sitter.Node) bool {
	for i := uint(0); i < ifStmt.NamedChildCount(); i++ {
		if ifStmt.NamedChild(i).Kind() == "else_if_clause" {
			return true
		}
	}
	return false
}

func findElseClause(ifStmt *sitter.Node) *sitter.Node {
	for i := uint(0); i < ifStmt.NamedChildCount(); i++ {
		if c := ifStmt.NamedChild(i); c.Kind() == "else_clause" {
			return c
		}
	}
	return nil
}

// hasChildOfKind reports whether one of the node's direct children has the given kind.
func hasChildOfKind(n *sitter.Node, kind string) bool {
	for i := uint(0); i < n.ChildCount(); i++ {
		if n.Child(i).Kind() == kind {
			return true
		}
	}
	return false
}

// isLiteral reports whether a value is a constant literal: a number, a string without
// interpolation, a boolean, null, or an array of such literals.
func isLiteral(n *sitter.Node) bool {
	if n == nil {
		return false
	}
	switch n.Kind() {
	case "integer", "float", "string", "boolean", "null":
		return true
	case "encapsed_string":
		for i := uint(0); i < n.NamedChildCount(); i++ {
			switch n.NamedChild(i).Kind() {
			case "string_content", "string_value", "escape_sequence":
			default:
				return false
			}
		}
		return true
	case "array_creation_expression":
		for i := uint(0); i < n.NamedChildCount(); i++ {
			element := n.NamedChild(i)
			for j := uint(0); j < element.NamedChildCount(); j++ {
				if !isLiteral(element.NamedChild(j)) {
					return false
				}
			}
		}
		return true
	}
	return false
}
