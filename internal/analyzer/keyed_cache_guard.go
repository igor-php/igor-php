package analyzer

import (
	"slices"
	"sort"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

// methodGuards indexes what the memoization guards of a method depend on. It is read once per
// method, so a method with many guards and many writes stays linear to analyze.
type methodGuards struct {
	method uint
	// writes are the places where a local ("$key"), or a property of the class ("$this->key",
	// "self::$key"), is written, itself or an entry of it
	writes map[string][]byteRange
	blocks map[uint]*guardBlock
}

type byteRange struct{ start, end uint }

// guardBlock holds the statements of a block and the cache guards among them, by property.
type guardBlock struct {
	stmts  []*sitter.Node
	guards map[string][]*cacheGuard
	// exits are the indexes of the statements that may leave the method
	exits []int
}

// cacheGuard is an if statement that checks for an entry of a property.
type cacheGuard struct {
	ref cacheTarget
	// local holds the entry when the check goes through one ($hit = $this->p[$k] ?? null; if ($hit !== null))
	local   string
	negated bool
	ifStmt  *sitter.Node
	cond    *sitter.Node
	index   int
	// populates is settled once for a negated guard, however many writes its body holds
	populates *bool
}

// stateKey names the property of a target in methodGuards.
func (g cacheTarget) stateKey() string {
	return stateKey(g.prop, g.static)
}

func stateKey(prop string, static bool) string {
	if static {
		return "self::$" + prop
	}
	return "$this->" + prop
}

// hasMemoizationGuard reports whether the enclosing method checks for the entry before writing it:
// isset(), array_key_exists() or a comparison of `$this->prop[$k] ?? null` with null, on the same
// property and key prefix.
func (v *PHPVisitor) hasMemoizationGuard(assignment *sitter.Node, target cacheTarget) bool {
	var ternaries, blocks []*sitter.Node
	var method *sitter.Node
	for p := assignment.Parent(); p != nil && method == nil; p = p.Parent() {
		switch p.Kind() {
		case "method_declaration":
			method = p
		case "anonymous_function", "arrow_function", "function_definition", "class_declaration", "anonymous_class":
			return false
		case "conditional_expression":
			ternaries = append(ternaries, p)
		case "compound_statement", "colon_block":
			blocks = append(blocks, p)
		}
	}
	if method == nil {
		return false
	}
	index := v.guardsOf(method)
	for _, ternary := range ternaries {
		if v.isTernaryCacheGuard(index, ternary, assignment, target) {
			return true
		}
	}
	for _, block := range blocks {
		if v.blockHasCacheGuard(index, block, assignment, target) {
			return true
		}
	}
	return false
}

func (v *PHPVisitor) guardsOf(method *sitter.Node) *methodGuards {
	if v.methodGuards == nil || v.methodGuards.method != method.StartByte() {
		v.methodGuards = &methodGuards{
			method: method.StartByte(),
			writes: v.collectWrites(method),
			blocks: map[uint]*guardBlock{},
		}
	}
	return v.methodGuards
}

// collectWrites indexes what a method writes, outside its closures.
func (v *PHPVisitor) collectWrites(method *sitter.Node) map[string][]byteRange {
	writes := map[string][]byteRange{}
	walkSameScope(method, func(c *sitter.Node) {
		for _, target := range v.writtenTargets(c) {
			if name := v.writtenRoot(target); name != "" {
				at := byteRange{c.StartByte(), c.EndByte()}
				writes[name] = append(writes[name], at)
				if writesThroughObject(target) {
					writes[name+"->"] = append(writes[name+"->"], at)
				}
			}
		}
	})
	return writes
}

// writesThroughObject reports a write to a property of an object ($hit->count, $hit->tags['a']): it
// changes the object everywhere it is held, whereas $hit = ... and unset($hit) only change the local.
func writesThroughObject(target *sitter.Node) bool {
	for n := unwrapParens(target); n != nil; n = unwrapParens(n.NamedChild(0)) {
		switch n.Kind() {
		case "member_access_expression":
			return true
		case "subscript_expression":
		default:
			return false
		}
	}
	return false
}

// writtenTargets returns the expressions a node writes: the targets of an assignment, a
// destructuring, an increment, an unset(), a foreach and the arguments passed by reference.
func (v *PHPVisitor) writtenTargets(c *sitter.Node) []*sitter.Node {
	switch c.Kind() {
	case "assignment_expression", "augmented_assignment_expression", "reference_assignment_expression":
		return flattenTargets(c.ChildByFieldName("left"))
	case "update_expression", "unset_statement":
		var out []*sitter.Node
		for i := uint(0); i < c.NamedChildCount(); i++ {
			out = append(out, c.NamedChild(i))
		}
		return out
	case "foreach_statement":
		var out []*sitter.Node
		for _, t := range foreachTargets(c) {
			out = append(out, flattenTargets(t)...)
		}
		if foreachByRef(c, v.getContent) && c.NamedChildCount() > 0 {
			out = append(out, c.NamedChild(0))
		}
		return out
	case "function_call_expression":
		return v.byRefArguments(c)
	}
	return nil
}

func (v *PHPVisitor) byRefArguments(call *sitter.Node) []*sitter.Node {
	args := call.ChildByFieldName("arguments")
	if args == nil || v.leavesItsArrayAlone(call, args) {
		return nil
	}
	var out []*sitter.Node
	for i := uint(0); i < args.NamedChildCount(); i++ {
		if arg := args.NamedChild(i); arg.Kind() == "argument" && v.isByRefCallArgument(arg) {
			out = append(out, lastNamedChild(arg))
		}
	}
	return out
}

// flattenTargets returns what an assignment target writes, through the destructurings it nests.
func flattenTargets(target *sitter.Node) []*sitter.Node {
	target = unwrapParens(target)
	if target == nil {
		return nil
	}
	switch target.Kind() {
	case "by_ref":
		return flattenTargets(lastNamedChild(target))
	case "list_literal":
		var out []*sitter.Node
		for _, t := range destructuringTargets(target) {
			out = append(out, flattenTargets(t)...)
		}
		return out
	}
	return []*sitter.Node{target}
}

// writtenRoot names the local or the property of the class that a write to n changes:
// `$parts['id']` and `$parts->id` change $parts, `$this->items[$k]` changes $this->items.
func (v *PHPVisitor) writtenRoot(n *sitter.Node) string {
	for n = unwrapParens(n); n != nil; n = unwrapParens(n) {
		if prop, static, ok := v.cachePropertyRoot(n); ok {
			return stateKey(prop, static)
		}
		switch n.Kind() {
		case "variable_name":
			return v.getContent(n)
		case "subscript_expression", "member_access_expression":
			n = n.NamedChild(0)
		default:
			return ""
		}
	}
	return ""
}

// keyChanges reports whether what the keys of a guard read is written between two offsets.
func (v *PHPVisitor) keyChanges(index *methodGuards, keyNodes []*sitter.Node, from, to uint) bool {
	changed := false
	for _, key := range keyNodes {
		walkSameScope(key, func(c *sitter.Node) {
			if changed {
				return
			}
			switch c.Kind() {
			case "variable_name", "member_access_expression", "scoped_property_access_expression":
				if name := v.writtenRoot(c); name != "" && name != "$this" {
					changed = slices.ContainsFunc(index.writes[name], func(w byteRange) bool { return w.end > from && w.start < to })
				}
			}
		})
	}
	return changed
}

// guardBlockOf reads the statements of a block and its cache guards.
func (v *PHPVisitor) guardBlockOf(index *methodGuards, block *sitter.Node) *guardBlock {
	if known, ok := index.blocks[block.StartByte()]; ok {
		return known
	}
	out := &guardBlock{stmts: nonCommentStatements(block), guards: map[string][]*cacheGuard{}}
	for i, stmt := range out.stmts {
		if hasExit(stmt) {
			out.exits = append(out.exits, i)
		}
		if stmt.Kind() != "if_statement" {
			continue
		}
		var previous *sitter.Node
		if i > 0 {
			previous = out.stmts[i-1]
		}
		if guard, ok := v.readCacheGuard(stmt, previous); ok {
			guard.index = i
			out.guards[guard.ref.stateKey()] = append(out.guards[guard.ref.stateKey()], guard)
		}
	}
	index.blocks[block.StartByte()] = out
	return out
}

// readCacheGuard reads the check of an if statement: on the entry itself, or on a local that the
// condition or the previous statement reads it into.
func (v *PHPVisitor) readCacheGuard(ifStmt, previous *sitter.Node) (*cacheGuard, bool) {
	cond := ifStmt.ChildByFieldName("condition")
	guard := &cacheGuard{ifStmt: ifStmt, cond: cond}
	var ok bool
	if guard.ref, guard.negated, ok = v.keyExistsCondition(cond); ok {
		return guard, true
	}
	comparison := unwrapParens(cond)
	if comparison == nil || comparison.Kind() != "binary_expression" {
		return nil, false
	}
	switch v.getContent(comparison.ChildByFieldName("operator")) {
	case "===", "==":
		guard.negated = true
	case "!==", "!=", "<>":
	default:
		return nil, false
	}
	checked := nullComparand(comparison.ChildByFieldName("left"), comparison.ChildByFieldName("right"))
	if checked != nil && checked.Kind() == "assignment_expression" {
		guard.local, guard.ref, ok = v.entryReadIntoLocal(checked)
		return guard, ok
	}
	if checked == nil || checked.Kind() != "variable_name" || previous == nil || previous.Kind() != "expression_statement" {
		return nil, false
	}
	guard.local, guard.ref, ok = v.entryReadIntoLocal(previous.NamedChild(0))
	return guard, ok && guard.local == v.getContent(checked)
}

// entryReadIntoLocal parses `$local = $this->prop[$k] ?? null`.
func (v *PHPVisitor) entryReadIntoLocal(assignment *sitter.Node) (string, cacheTarget, bool) {
	if assignment == nil || assignment.Kind() != "assignment_expression" {
		return "", cacheTarget{}, false
	}
	left := assignment.ChildByFieldName("left")
	if left == nil || left.Kind() != "variable_name" {
		return "", cacheTarget{}, false
	}
	ref, ok := v.nullCoalescedEntry(assignment.ChildByFieldName("right"))
	return v.getContent(left), ref, ok
}

// nullComparand returns the operand compared with null, or nil when neither side is null.
func nullComparand(left, right *sitter.Node) *sitter.Node {
	left, right = unwrapParens(left), unwrapParens(right)
	switch {
	case left == nil || right == nil:
		return nil
	case right.Kind() == "null":
		return left
	case left.Kind() == "null":
		return right
	}
	return nil
}

// nullCoalescedEntry parses `$this->prop[$k] ?? null`.
func (v *PHPVisitor) nullCoalescedEntry(n *sitter.Node) (cacheTarget, bool) {
	n = unwrapParens(n)
	if n == nil || n.Kind() != "binary_expression" || v.getContent(n.ChildByFieldName("operator")) != "??" {
		return cacheTarget{}, false
	}
	if fallback := unwrapParens(n.ChildByFieldName("right")); fallback == nil || fallback.Kind() != "null" {
		return cacheTarget{}, false
	}
	target, ok := v.keyedCacheTarget(n.ChildByFieldName("left"))
	return target, ok && !target.appended
}

// blockHasCacheGuard checks the statements of an enclosing block up to assignment for either an
// early-return cache-hit guard (`if (isset(...)) { return ...; }`) or a negated populate-then-return
// guard (`if (!isset(...)) { ... } return ...;`).
func (v *PHPVisitor) blockHasCacheGuard(index *methodGuards, block, assignment *sitter.Node, target cacheTarget) bool {
	read := v.guardBlockOf(index, block)
	for _, guard := range read.guards[target.stateKey()] {
		if guard.ifStmt.StartByte() > assignment.StartByte() {
			break
		}
		if !guard.ref.covers(target) {
			continue
		}
		if guard.negated {
			if containsNode(guard.ifStmt.ChildByFieldName("body"), assignment) && v.populatesOnMiss(index, read, guard) {
				return true
			}
			continue
		}
		if v.returnsOnHit(guard) && runsWhenIfConditionFalse(guard.ifStmt, assignment) &&
			!v.keyChanges(index, guard.ref.keyNodes, guard.cond.EndByte(), assignment.StartByte()) {
			return true
		}
	}
	return false
}

// returnsOnHit matches the body of `if (isset($this->p[$k])) { return $this->p[$k]; }`.
func (v *PHPVisitor) returnsOnHit(guard *cacheGuard) bool {
	stmts := branchStatements(guard.ifStmt.ChildByFieldName("body"))
	return len(stmts) == 1 && v.returnsEntry(stmts[0], guard)
}

// populatesOnMiss matches `if (!isset($this->p[$k])) { $this->p[$k] = ...; } return $this->p[$k];`:
// the property is returned without further mutation, which tells memoization from the
// initialization of a counter or a list that is updated next.
func (v *PHPVisitor) populatesOnMiss(index *methodGuards, block *guardBlock, guard *cacheGuard) bool {
	if guard.populates == nil {
		populates := v.readPopulatesOnMiss(index, block, guard)
		guard.populates = &populates
	}
	return *guard.populates
}

func (v *PHPVisitor) readPopulatesOnMiss(index *methodGuards, block *guardBlock, guard *cacheGuard) bool {
	if hasElseIfClause(guard.ifStmt) {
		return false
	}
	from := guard.cond.EndByte()
	if elseClause := findElseClause(guard.ifStmt); elseClause != nil {
		hit := branchStatements(elseClause.ChildByFieldName("body"))
		miss := branchStatements(guard.ifStmt.ChildByFieldName("body"))
		return len(hit) == 1 && v.returnsEntry(hit[0], guard) &&
			len(miss) > 0 && v.returnsEntry(miss[len(miss)-1], guard) &&
			!v.keyChanges(index, guard.ref.keyNodes, from, guard.ifStmt.EndByte())
	}
	next := sort.SearchInts(block.exits, guard.index+1)
	if next == len(block.exits) {
		return false
	}
	after := block.stmts[block.exits[next]]
	if !v.returnsEntry(after, guard) {
		return false
	}
	// $hit->count++ updates the entry as well as $this->items[$k]->count++
	entryNames := []string{guard.ref.stateKey(), guard.local + "->"}
	if v.returnsLocal(after, guard) {
		entryNames = append(entryNames, guard.local)
	}
	for _, name := range entryNames {
		if slices.ContainsFunc(index.writes[name], func(w byteRange) bool {
			return w.start >= guard.ifStmt.EndByte() && w.start < after.EndByte()
		}) {
			return false
		}
	}
	return !v.keyChanges(index, guard.ref.keyNodes, from, after.EndByte())
}

// isTernaryCacheGuard matches `isset($this->p[$k]) ? $this->p[$k] : ($this->p[$k] = ...)` and its
// negated form.
func (v *PHPVisitor) isTernaryCacheGuard(index *methodGuards, condExpr, assignment *sitter.Node, target cacheTarget) bool {
	cond := condExpr.ChildByFieldName("condition")
	hitBranch := condExpr.ChildByFieldName("body")
	missBranch := condExpr.ChildByFieldName("alternative")
	guardRef, negated, ok := v.keyExistsCondition(cond)
	if !ok || !guardRef.covers(target) || hitBranch == nil || missBranch == nil {
		return false
	}
	if negated {
		hitBranch, missBranch = missBranch, hitBranch
	}
	if !v.isSameCacheTarget(hitBranch, guardRef) || !containsNode(missBranch, assignment) {
		return false
	}
	return !v.keyChanges(index, guardRef.keyNodes, cond.EndByte(), assignment.StartByte())
}

// returnsEntry reports whether stmt returns the guarded entry, or the local that holds it.
func (v *PHPVisitor) returnsEntry(stmt *sitter.Node, guard *cacheGuard) bool {
	if v.returnsLocal(stmt, guard) {
		return true
	}
	returned := returnedValue(stmt)
	return returned != nil && v.isSameCacheTarget(returned, guard.ref)
}

// returnsLocal reports a return of the local that holds the entry.
func (v *PHPVisitor) returnsLocal(stmt *sitter.Node, guard *cacheGuard) bool {
	returned := returnedValue(stmt)
	return returned != nil && guard.local != "" && returned.Kind() == "variable_name" && v.getContent(returned) == guard.local
}

func returnedValue(stmt *sitter.Node) *sitter.Node {
	if stmt.Kind() != "return_statement" {
		return nil
	}
	children := nonCommentStatements(stmt)
	if len(children) != 1 {
		return nil
	}
	return unwrapParens(children[0])
}

// branchStatements returns the statements of the body of an if or else, braces or not.
func branchStatements(body *sitter.Node) []*sitter.Node {
	if body == nil {
		return nil
	}
	if body.Kind() == "compound_statement" || body.Kind() == "colon_block" {
		return nonCommentStatements(body)
	}
	return []*sitter.Node{body}
}

// nonCommentStatements returns the named children of a node, comments left aside.
func nonCommentStatements(n *sitter.Node) []*sitter.Node {
	var out []*sitter.Node
	if n == nil {
		return out
	}
	cursor := n.Walk()
	defer cursor.Close()
	for _, c := range n.NamedChildren(cursor) {
		if c.Kind() != "comment" {
			out = append(out, &c)
		}
	}
	return out
}
