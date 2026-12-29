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

// hasMemoizationGuard reports whether the enclosing method_declaration guards assignment with an
// isset() or array_key_exists() memoization check on the same property and key prefix.
func (v *PHPVisitor) hasMemoizationGuard(assignment *sitter.Node, target cacheTarget) bool {
	method := enclosingMethod(assignment)
	if method == nil {
		return false
	}
	for p := assignment.Parent(); p != nil && !sameNode(p, method); p = p.Parent() {
		switch p.Kind() {
		case "conditional_expression":
			if v.isTernaryCacheGuard(method, p, assignment, target) {
				return true
			}
		case "compound_statement", "colon_block":
			if v.blockHasCacheGuard(method, p, assignment, target) {
				return true
			}
		}
	}
	return false
}

// blockHasCacheGuard checks the statements of an enclosing block up to assignment for either an
// early-return cache-hit guard (`if (isset(...)) { return ...; }`) or a negated populate-then-return
// guard (`if (!isset(...)) { ... } return ...;`).
func (v *PHPVisitor) blockHasCacheGuard(method, block, assignment *sitter.Node, target cacheTarget) bool {
	stmts := nonCommentStatements(block)
	for i, stmt := range stmts {
		if stmt.StartByte() > assignment.StartByte() {
			break
		}
		if stmt.Kind() != "if_statement" {
			continue
		}
		if v.isEarlyReturnCacheGuard(method, stmt, assignment, target) {
			return true
		}
		if containsNode(stmt, assignment) && v.isNegatedPopulateCacheGuard(method, stmts, i, assignment, target) {
			return true
		}
	}
	return false
}

// isEarlyReturnCacheGuard matches `if (isset($this->p[$k])) { return $this->p[$k]; }` (and the
// array_key_exists equivalent) when assignment runs only after that check misses.
func (v *PHPVisitor) isEarlyReturnCacheGuard(method, ifStmt, assignment *sitter.Node, target cacheTarget) bool {
	cond := ifStmt.ChildByFieldName("condition")
	guardRef, negated, ok := v.keyExistsCondition(cond)
	if !ok || negated || !guardRef.covers(target) {
		return false
	}
	if !v.singleReturnOfCacheTarget(ifStmt.ChildByFieldName("body"), guardRef) {
		return false
	}
	if !runsWhenIfConditionFalse(ifStmt, assignment) {
		return false
	}
	return !v.writesKeyLocalsBetween(method, guardRef.keyNodes, cond.EndByte(), assignment.StartByte())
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

// isNegatedPopulateCacheGuard matches `if (!isset($this->p[$k])) { $this->p[$k] = ...; } return $this->p[$k];`
// when assignment sits inside the negated if body and the property is returned afterwards without
// further mutation (distinguishing memoization from counter/list initialization followed by updates).
func (v *PHPVisitor) isNegatedPopulateCacheGuard(method *sitter.Node, stmts []*sitter.Node, idx int, assignment *sitter.Node, target cacheTarget) bool {
	ifStmt := stmts[idx]
	cond := ifStmt.ChildByFieldName("condition")
	guardRef, negated, ok := v.keyExistsCondition(cond)
	if !ok || !negated || !guardRef.covers(target) || hasElseIfClause(ifStmt) {
		return false
	}
	thenBody := ifStmt.ChildByFieldName("body")
	if !containsNode(thenBody, assignment) {
		return false
	}
	if elseClause := findElseClause(ifStmt); elseClause != nil {
		if !v.singleReturnOfCacheTarget(elseClause.ChildByFieldName("body"), guardRef) || !v.endsWithCacheReturn(thenBody, guardRef) {
			return false
		}
		return !v.writesKeyLocalsBetween(method, guardRef.keyNodes, cond.EndByte(), ifStmt.EndByte())
	}
	for j := idx + 1; j < len(stmts); j++ {
		after := stmts[j]
		if v.mutatesProperty(after, target.prop, target.static) {
			return false
		}
		if v.returnsCacheTarget(after, guardRef) {
			return !v.writesKeyLocalsBetween(method, guardRef.keyNodes, cond.EndByte(), after.EndByte())
		}
		if hasExit(after) {
			return false
		}
	}
	return false
}

// isTernaryCacheGuard matches `isset($this->p[$k]) ? $this->p[$k] : ($this->p[$k] = ...)` and its
// negated form.
func (v *PHPVisitor) isTernaryCacheGuard(method, condExpr, assignment *sitter.Node, target cacheTarget) bool {
	cond := condExpr.ChildByFieldName("condition")
	body := condExpr.ChildByFieldName("body")
	alt := condExpr.ChildByFieldName("alternative")
	guardRef, negated, ok := v.keyExistsCondition(cond)
	if !ok || !guardRef.covers(target) || body == nil || alt == nil {
		return false
	}
	hitBranch, missBranch := body, alt
	if negated {
		hitBranch, missBranch = alt, body
	}
	if !v.isSameCacheTarget(hitBranch, guardRef) || !containsNode(missBranch, assignment) {
		return false
	}
	return !v.writesKeyLocalsBetween(method, guardRef.keyNodes, cond.EndByte(), assignment.StartByte())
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

// binaryKeyExistsCondition handles boolean literal comparisons (`=== true`, `=== false`, ...) and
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
		if b, ok := v.boolLiteral(right); ok {
			return v.compareKeyExists(left, op, b)
		}
		if b, ok := v.boolLiteral(left); ok {
			return v.compareKeyExists(right, op, b)
		}
	case "&&", "and":
		lt, lneg, lok := v.keyExistsCondition(left)
		rt, rneg, rok := v.keyExistsCondition(right)
		if lok && rok && !lneg && !rneg && lt.covers(rt) {
			return rt, false, true
		}
	case "||", "or":
		lt, lneg, lok := v.keyExistsCondition(left)
		rt, rneg, rok := v.keyExistsCondition(right)
		if lok && rok && lneg && rneg && lt.covers(rt) {
			return rt, true, true
		}
	}
	return cacheTarget{}, false, false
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

// singleReturnOfCacheTarget reports whether body is a single `return $this->prop[$k];` matching ref.
func (v *PHPVisitor) singleReturnOfCacheTarget(body *sitter.Node, ref cacheTarget) bool {
	if body == nil {
		return false
	}
	if body.Kind() == "compound_statement" || body.Kind() == "colon_block" {
		stmts := nonCommentStatements(body)
		return len(stmts) == 1 && v.returnsCacheTarget(stmts[0], ref)
	}
	return v.returnsCacheTarget(body, ref)
}

// endsWithCacheReturn reports whether body ends with `return $this->prop[$k];` matching ref.
func (v *PHPVisitor) endsWithCacheReturn(body *sitter.Node, ref cacheTarget) bool {
	if body == nil {
		return false
	}
	if body.Kind() == "compound_statement" || body.Kind() == "colon_block" {
		stmts := nonCommentStatements(body)
		return len(stmts) > 0 && v.returnsCacheTarget(stmts[len(stmts)-1], ref)
	}
	return v.returnsCacheTarget(body, ref)
}

// returnsCacheTarget reports whether stmt is `return $this->prop[$k];` matching ref.
func (v *PHPVisitor) returnsCacheTarget(stmt *sitter.Node, ref cacheTarget) bool {
	if stmt == nil || stmt.Kind() != "return_statement" {
		return false
	}
	children := nonCommentStatements(stmt)
	return len(children) == 1 && v.isSameCacheTarget(children[0], ref)
}

// isSameCacheTarget reports whether expr reads the exact same property and subscript keys as ref.
func (v *PHPVisitor) isSameCacheTarget(expr *sitter.Node, ref cacheTarget) bool {
	got, ok := v.keyedCacheTarget(expr)
	if !ok || got.appended || got.prop != ref.prop || got.static != ref.static {
		return false
	}
	return slices.Equal(got.keys, ref.keys)
}

// mutatesProperty reports whether n writes or mutates prop (in the same scope, excluding closures).
func (v *PHPVisitor) mutatesProperty(n *sitter.Node, prop string, static bool) bool {
	mutated := false
	walkSameScope(n, func(c *sitter.Node) {
		if mutated {
			return
		}
		switch c.Kind() {
		case "assignment_expression", "augmented_assignment_expression", "reference_assignment_expression":
			mutated = v.targetsProperty(c.ChildByFieldName("left"), prop, static)
		case "update_expression", "unset_statement":
			for i := uint(0); i < c.NamedChildCount(); i++ {
				if v.targetsProperty(c.NamedChild(i), prop, static) {
					mutated = true
					return
				}
			}
		case "foreach_statement":
			for _, t := range foreachTargets(c) {
				if v.targetsProperty(t, prop, static) {
					mutated = true
					return
				}
			}
			if foreachByRef(c, v.getContent) && c.NamedChildCount() > 0 && v.targetsProperty(c.NamedChild(0), prop, static) {
				mutated = true
			}
		case "function_call_expression":
			for _, written := range v.byRefStateArguments(c) {
				if v.targetsProperty(written, prop, static) {
					mutated = true
					return
				}
			}
		}
	})
	return mutated
}

func (v *PHPVisitor) targetsProperty(target *sitter.Node, prop string, static bool) bool {
	target = unwrapParens(target)
	if target == nil {
		return false
	}
	if target.Kind() == "by_ref" {
		return v.targetsProperty(lastNamedChild(target), prop, static)
	}
	if target.Kind() == "list_literal" {
		for _, t := range destructuringTargets(target) {
			if v.targetsProperty(t, prop, static) {
				return true
			}
		}
		return false
	}
	for target != nil && target.Kind() == "subscript_expression" {
		target = target.NamedChild(0)
	}
	p, st, ok := v.cachePropertyRoot(target)
	return ok && p == prop && st == static
}

// writesKeyLocalsBetween reports whether any local variable read by keyNodes is written in scope
// between byte offsets [from, to).
func (v *PHPVisitor) writesKeyLocalsBetween(scope *sitter.Node, keyNodes []*sitter.Node, from, to uint) bool {
	locals := v.collectKeyLocals(keyNodes)
	if len(locals) == 0 {
		return false
	}
	written := false
	checkTarget := func(t *sitter.Node) {
		t = unwrapParens(t)
		if t == nil {
			return
		}
		if t.Kind() == "by_ref" {
			t = lastNamedChild(t)
		}
		if t != nil && t.Kind() == "variable_name" && locals[v.getContent(t)] {
			written = true
		}
	}
	walkSameScope(scope, func(c *sitter.Node) {
		if written || c.EndByte() <= from || c.StartByte() >= to {
			return
		}
		switch c.Kind() {
		case "assignment_expression", "augmented_assignment_expression", "reference_assignment_expression":
			left := c.ChildByFieldName("left")
			if left != nil && left.Kind() == "list_literal" {
				for _, t := range destructuringTargets(left) {
					checkTarget(t)
				}
				return
			}
			checkTarget(left)
		case "update_expression":
			checkTarget(c.NamedChild(0))
		case "foreach_statement":
			for _, t := range foreachTargets(c) {
				checkTarget(t)
			}
		}
	})
	return written
}

func (v *PHPVisitor) collectKeyLocals(keyNodes []*sitter.Node) map[string]bool {
	locals := make(map[string]bool)
	for _, kn := range keyNodes {
		walkSameScope(kn, func(c *sitter.Node) {
			if c.Kind() == "variable_name" && v.getContent(c) != "$this" {
				locals[v.getContent(c)] = true
			}
		})
	}
	return locals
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

func nonCommentStatements(n *sitter.Node) []*sitter.Node {
	var out []*sitter.Node
	if n == nil {
		return out
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if c := n.NamedChild(i); c.Kind() != "comment" {
			out = append(out, c)
		}
	}
	return out
}

func unwrapParens(n *sitter.Node) *sitter.Node {
	for n != nil && n.Kind() == "parenthesized_expression" {
		children := nonCommentStatements(n)
		if len(children) != 1 {
			break
		}
		n = children[0]
	}
	return n
}

func containsNode(outer, inner *sitter.Node) bool {
	return outer != nil && inner != nil && inner.StartByte() >= outer.StartByte() && inner.EndByte() <= outer.EndByte()
}

func enclosingMethod(n *sitter.Node) *sitter.Node {
	for p := n.Parent(); p != nil; p = p.Parent() {
		switch p.Kind() {
		case "method_declaration":
			return p
		case "anonymous_function", "arrow_function", "function_definition", "class_declaration", "anonymous_class":
			return nil
		}
	}
	return nil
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
