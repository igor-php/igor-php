package analyzer

import (
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

// saveRestore is what a method saves before changing shared state and puts back in a finally
// block, so that the change never outlives the call:
//
//	$prev = getenv('SHELL_VERBOSITY');            $orig = $this->app->areExceptionsCaught();
//	putenv('SHELL_VERBOSITY=3');                  $this->app->setCatchExceptions(false);
//	try { ... } finally { putenv(... $prev); }    try { ... } finally { $this->app->setCatchExceptions($orig); }
type saveRestore struct {
	method *sitter.Node
	// saved are the locals holding a previous value (read from a superglobal, getenv() or a
	// dependency) that a finally block of the method writes back where it was read from
	saved map[string]bool
	// restores are the dependency setters a finally block calls with a value read from the same
	// setting: the calls of that setter between the save and that finally block are undone
	restores []depRestore
	// restoredGlobals are the superglobal entries ($_ENV['X']) a finally block writes a saved value back to
	restoredGlobals map[string]bool
	// restoringWrites are where those writes start: another write to the same entry is not a restore
	restoringWrites map[uint]bool
	// sources maps each local read from superglobals or getenv() to the entries it read ('X' for
	// $_SERVER['X'] and getenv('X')): a restore must write back to one of them
	sources map[string]map[string]bool
	// readFrom maps each local read from a dependency ($orig = $this->app->areExceptionsCaught())
	// to those reads, in source order: a local can be saved again later in the method
	readFrom map[string][]depRead
	// assigns are where each write to a local ends, in source order: a restore must still hold the saved value
	assigns map[string][]uint
	// calls are the dependency calls ($this->app->setCatchExceptions) made outside the finally blocks
	calls map[string]bool
	// filterToggles are paired disable()/enable() calls on a Doctrine FilterCollection undone in finally
	filterToggles []filterToggleRestore
}

// filterToggleRestore pairs a disable($name) / enable($name) call on a Doctrine FilterCollection
// with its inverse call in an enclosing or following finally block.
type filterToggleRestore struct {
	openMethod string
	openAt     uint
	closeAt    uint
}

// depRead is a getter call on a dependency whose result a local saves.
type depRead struct {
	object string
	// args are the getter's arguments: the setter restoring the value must pass the same ones
	args []string
	// end is where the save ends: the setter calls after it are the temporary changes
	end uint
}

// depRestore is a setter call in a finally block that writes back a saved value.
type depRestore struct {
	key string
	// pattern are the setter's arguments, "*" where it passes the saved value
	pattern []string
	// from and to bound the calls the restore undoes: after the save, before the finally block
	from, to uint
	// tryStart is where the try statement of that finally block starts: a call followed by a
	// return before it is never undone
	tryStart uint
	// at is where the restoring call itself starts
	at uint
}

// scanSaveRestore finds the values a method saves and restores in its finally blocks.
func (v *PHPVisitor) scanSaveRestore(method *sitter.Node) saveRestore {
	sr := saveRestore{method: method, saved: make(map[string]bool), restoredGlobals: make(map[string]bool),
		restoringWrites: make(map[uint]bool), sources: make(map[string]map[string]bool), readFrom: make(map[string][]depRead), calls: make(map[string]bool),
		assigns: make(map[string][]uint)}
	body := method.ChildByFieldName("body")
	if body == nil {
		return sr
	}

	v.recordAssigns(body, sr.assigns)
	v.scanFilterToggleRestores(method, body, &sr)

	// 1. The locals assigned a previous value
	candidates := make(map[string]bool)
	walkSameScope(body, func(n *sitter.Node) {
		if n.Kind() != "assignment_expression" {
			return
		}
		left, right := n.ChildByFieldName("left"), n.ChildByFieldName("right")
		if left != nil && right != nil && left.Kind() == "variable_name" && v.readsPreviousValue(right) {
			local := v.getContent(left)
			candidates[local] = true
			if right.Kind() == "member_call_expression" {
				if obj := right.ChildByFieldName("object"); obj != nil {
					sr.readFrom[local] = append(sr.readFrom[local], depRead{object: v.getContent(obj), args: v.callArgs(right), end: n.EndByte()})
				}
			}
			v.recordSources(right, local, sr.sources)
		}
	})
	walkSameScope(body, func(n *sitter.Node) {
		if n.Kind() != "member_call_expression" || enclosingFinally(n, method) != nil {
			return
		}
		if obj, name := n.ChildByFieldName("object"), n.ChildByFieldName("name"); obj != nil && name != nil {
			sr.calls[v.getContent(obj)+"->"+v.getContent(name)] = true
		}
	})
	if len(candidates) == 0 {
		return sr
	}

	// 2. Those a finally block writes back: into a superglobal, putenv(), or a dependency setter
	walkSameScope(body, func(n *sitter.Node) {
		if n.Kind() == "finally_clause" {
			fin := n
			walkSameScope(n, func(w *sitter.Node) { v.scanRestore(w, fin, candidates, &sr) })
		}
	})
	return sr
}

// scanRestore records what a node of the finally block fin writes back from the candidates.
func (v *PHPVisitor) scanRestore(w, fin *sitter.Node, candidates map[string]bool, sr *saveRestore) {
	switch w.Kind() {
	case "assignment_expression":
		// $_ENV['X'] = $prev: only a value read from $_ENV['X'], $_SERVER['X'] or getenv('X')
		left := w.ChildByFieldName("left")
		if left == nil || !v.isSuperglobalAccess(left) {
			return
		}
		// the saved value itself, written back on every path: not $prev.'-changed', not under if ($restore)
		local := v.savedValue(w.ChildByFieldName("right"), candidates)
		if local != "" && v.restoreRunsWhenNeeded(w, fin, candidates, false) && v.markRestored(local, v.envEntry(left), sr) {
			sr.restoredGlobals[v.getContent(left)] = true
			sr.restoringWrites[w.StartByte()] = true
		}
	case "function_call_expression":
		if !v.isPutenv(w) {
			return
		}
		local := v.putenvRestoredValue(w, candidates)
		if local != "" && v.restoreRunsWhenNeeded(w, fin, candidates, false) && v.markRestored(local, v.putenvEntry(w), sr) {
			sr.restoringWrites[w.StartByte()] = true
		}
	case "member_call_expression":
		v.scanDependencyRestore(w, fin, candidates, sr)
	}
}

// markRestored marks saved a local written back to the entry it was read from, and tells whether
// it was.
func (v *PHPVisitor) markRestored(local, entry string, sr *saveRestore) bool {
	// A local written once: the value read is still the one written back
	if entry == "" || !sr.sources[local][entry] || len(sr.assigns[local]) != 1 {
		return false
	}
	sr.saved[local] = true
	return true
}

// scanDependencyRestore records a setter call of a finally block that writes back a value read
// from the same setting: the setter called before, with the getter's arguments and the saved
// value ($this->config->set('locale', $old) after $old = $this->config->get('locale')).
// $this->state->removePending($id) only cleans up, it restores nothing.
func (v *PHPVisitor) scanDependencyRestore(w, fin *sitter.Node, candidates map[string]bool, sr *saveRestore) {
	obj, name := w.ChildByFieldName("object"), w.ChildByFieldName("name")
	if obj == nil || name == nil || !strings.HasPrefix(v.getContent(obj), "$this->") {
		return
	}
	key := v.getContent(obj) + "->" + v.getContent(name)
	if !sr.calls[key] || !v.restoreRunsWhenNeeded(w, fin, candidates, false) {
		return
	}
	args := v.callArgs(w)
	for i, arg := range args {
		read, ok := lastReadBefore(sr.readFrom[arg], w.StartByte())
		if !candidates[arg] || !ok || lastWriteBefore(sr.assigns[arg], w.StartByte()) != read.end || read.object != v.getContent(obj) || !sameArgs(read.args, without(args, i)) {
			continue
		}
		pattern := append([]string(nil), args...)
		pattern[i] = "*"
		sr.saved[arg] = true
		sr.restores = append(sr.restores, depRestore{key: key, pattern: pattern, from: read.end, to: fin.StartByte(), tryStart: fin.Parent().StartByte(), at: w.StartByte()})
		return
	}
}

// recordAssigns records where each write to a local ends: $x = ..., $x .= ..., $x++.
func (v *PHPVisitor) recordAssigns(body *sitter.Node, assigns map[string][]uint) {
	walkSameScope(body, func(n *sitter.Node) {
		var target *sitter.Node
		switch n.Kind() {
		case "assignment_expression", "augmented_assignment_expression", "reference_assignment_expression":
			target = n.ChildByFieldName("left")
		case "update_expression":
			target = n.NamedChild(0)
		}
		if target != nil && target.Kind() == "variable_name" {
			assigns[v.getContent(target)] = append(assigns[v.getContent(target)], n.EndByte())
		}
	})
}

// lastWriteBefore returns where the last of the writes that end before at ends, 0 if none.
func lastWriteBefore(writes []uint, at uint) uint {
	last := uint(0)
	for _, end := range writes {
		if end <= at {
			last = end
		}
	}
	return last
}

// lastReadBefore returns the last of the reads that ends before at: the save a restore puts back.
func lastReadBefore(reads []depRead, at uint) (depRead, bool) {
	for i := len(reads) - 1; i >= 0; i-- {
		if reads[i].end <= at {
			return reads[i], true
		}
	}
	return depRead{}, false
}

// callArgs returns the arguments of a call as written, without spaces.
func (v *PHPVisitor) callArgs(call *sitter.Node) []string {
	var args []string
	if list := call.ChildByFieldName("arguments"); list != nil {
		for i := uint(0); i < list.NamedChildCount(); i++ {
			args = append(args, strings.Join(strings.Fields(v.getContent(list.NamedChild(i))), ""))
		}
	}
	return args
}

// without returns args without the one at i.
func without(args []string, i int) []string {
	return append(append([]string(nil), args[:i]...), args[i+1:]...)
}

func sameArgs(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// recordSources records the superglobal entries and environment variables an expression reads
// into local: 'X' for $_SERVER['X'] ?? null and for getenv('X').
func (v *PHPVisitor) recordSources(n *sitter.Node, local string, sources map[string]map[string]bool) {
	walkSameScope(n, func(c *sitter.Node) {
		entry := ""
		switch {
		case c.Kind() == "subscript_expression" && v.isSuperglobalAccess(c) && c.Child(0) != nil && c.Child(0).Kind() == "variable_name":
			entry = v.envEntry(c)
		case c.Kind() == "function_call_expression" && v.isFunction(c, "getenv"):
			if list := c.ChildByFieldName("arguments"); list != nil && list.NamedChildCount() > 0 {
				entry = unquote(v.getContent(list.NamedChild(0)))
			}
		}
		if entry == "" {
			return
		}
		if sources[local] == nil {
			sources[local] = make(map[string]bool)
		}
		sources[local][entry] = true
	})
}

// envEntry returns the entry a superglobal access names: X for $_ENV['X'], "" for a whole
// superglobal.
func (v *PHPVisitor) envEntry(n *sitter.Node) string {
	for n != nil && n.Kind() == "subscript_expression" {
		if base := n.Child(0); base != nil && base.Kind() == "variable_name" {
			if n.NamedChildCount() < 2 {
				return ""
			}
			return unquote(v.getContent(n.NamedChild(1)))
		}
		n = n.Child(0)
	}
	return ""
}

// putenvEntry returns the variable a putenv() call sets: X for putenv('X='.$prev).
func (v *PHPVisitor) putenvEntry(call *sitter.Node) string {
	list := call.ChildByFieldName("arguments")
	if list == nil || list.NamedChildCount() == 0 {
		return ""
	}
	entry := ""
	walkSameScope(list.NamedChild(0), func(c *sitter.Node) {
		if entry == "" && (c.Kind() == "string" || c.Kind() == "encapsed_string") {
			entry, _, _ = strings.Cut(unquote(v.getContent(c)), "=")
		}
	})
	return entry
}

func (v *PHPVisitor) isPutenv(call *sitter.Node) bool { return v.isFunction(call, "putenv") }

func (v *PHPVisitor) isFunction(call *sitter.Node, fn string) bool {
	name := call.ChildByFieldName("function")
	return name != nil && strings.TrimPrefix(strings.ToLower(v.getContent(name)), `\`) == fn
}

// unquote returns a string literal's content, and any other expression as written.
func unquote(s string) string {
	if len(s) >= 2 && (s[0] == '\'' || s[0] == '"') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	return s
}

// readsPreviousValue tells whether an expression reads the current value of shared state: a
// superglobal, getenv(), or a getter of a dependency ($this->app->areExceptionsCaught()).
func (v *PHPVisitor) readsPreviousValue(n *sitter.Node) bool {
	found := false
	walkSameScope(n, func(c *sitter.Node) {
		switch c.Kind() {
		case "variable_name":
			found = found || isSuperglobal(v.getContent(c))
		case "function_call_expression":
			if name := c.ChildByFieldName("function"); name != nil {
				found = found || strings.TrimPrefix(strings.ToLower(v.getContent(name)), `\`) == "getenv"
			}
		case "member_call_expression":
			if obj := c.ChildByFieldName("object"); obj != nil && strings.HasPrefix(v.getContent(obj), "$this->") {
				found = true
			}
		}
	})
	return found
}

// outermostSubscript returns the whole access n starts: $_ENV['X'] for the $_ENV of $_ENV['X'].
func outermostSubscript(n *sitter.Node) *sitter.Node {
	for p := n.Parent(); p != nil && p.Kind() == "subscript_expression" && sameNode(p.Child(0), n); p = n.Parent() {
		n = p
	}
	return n
}

// isSuperglobalAccess tells whether n is a superglobal or an element of one ($_ENV['X']).
func (v *PHPVisitor) isSuperglobalAccess(n *sitter.Node) bool {
	for n != nil && n.Kind() == "subscript_expression" {
		n = n.Child(0)
	}
	return n != nil && n.Kind() == "variable_name" && isSuperglobal(v.getContent(n))
}

// savesOrRestores tells whether a superglobal access or a process state call only saves the
// previous value into a saved local, or writes a saved value back in a finally block.
func (v *PHPVisitor) savesOrRestores(n *sitter.Node) bool {
	sr := v.saveRestore
	if sr.method == nil || len(sr.saved) == 0 {
		return false
	}
	if n.Kind() == "function_call_expression" {
		return v.restoresEnv(n)
	}
	for p := n.Parent(); p != nil && !sameNode(p, sr.method); p = p.Parent() {
		switch p.Kind() {
		case "assignment_expression":
			left := p.ChildByFieldName("left")
			if left == nil {
				return false
			}
			// $prev = [$_SERVER['X'] ?? null, getenv('X')]: the save
			if left.Kind() == "variable_name" && sr.saved[v.getContent(left)] {
				return true
			}
			// $_ENV['X'] = $prev[0] in a finally, $prev read from X: the restore
			return v.isSuperglobalAccess(left) && enclosingFinally(p, sr.method) != nil && sr.restoringWrites[p.StartByte()]
		case "unset_statement":
			// unset($_ENV['X']) in a finally restoring $_ENV['X']: the entry did not exist before
			fin := enclosingFinally(p, sr.method)
			return fin != nil && sr.restoredGlobals[v.getContent(outermostSubscript(n))] && v.restoreRunsWhenNeeded(p, fin, sr.saved, true)
		case "expression_statement", "compound_statement", "return_statement":
			return false
		}
	}
	return false
}

// restoresEnv tells whether a call is a putenv() of a finally block writing a saved value back.
func (v *PHPVisitor) restoresEnv(n *sitter.Node) bool {
	return v.isPutenv(n) && v.saveRestore.restoringWrites[n.StartByte()]
}

// restoresDependencyCall tells whether a call on a dependency ($this->app->setCatchExceptions())
// is undone by a finally block of the method: the restoring call itself, or a call of the same
// setting between the save and that finally block. A call after the finally block keeps its finding.
func (v *PHPVisitor) restoresDependencyCall(call *sitter.Node) bool {
	if v.restoresFilterToggle(call) {
		return true
	}
	obj, name := call.ChildByFieldName("object"), call.ChildByFieldName("name")
	if obj == nil || name == nil || len(v.saveRestore.restores) == 0 {
		return false
	}
	key, args, at := v.getContent(obj)+"->"+v.getContent(name), v.callArgs(call), call.StartByte()
	for _, r := range v.saveRestore.restores {
		if r.key != key {
			continue
		}
		if at == r.at || (at >= r.from && at < r.to && matchesPattern(args, r.pattern) && (at >= r.tryStart || !exitsBetween(v.saveRestore.method, call.EndByte(), r.tryStart))) {
			return true
		}
	}
	return false
}

// restoresFilterToggle reports whether call is part of a paired FilterCollection disable()/enable()
// toggle undone in a finally block (including a setParameter() chained directly on a temporary enable()).
func (v *PHPVisitor) restoresFilterToggle(call *sitter.Node) bool {
	if len(v.saveRestore.filterToggles) == 0 {
		return false
	}
	at := call.StartByte()
	obj, name := call.ChildByFieldName("object"), call.ChildByFieldName("name")
	for _, t := range v.saveRestore.filterToggles {
		if at == t.openAt || at == t.closeAt {
			return true
		}
		if t.openMethod == "enable" && obj != nil && name != nil && obj.StartByte() == t.openAt && hasBoundedPrefix(v.getContent(name), "set") {
			return true
		}
	}
	return false
}

type filterToggleCall struct {
	node    *sitter.Node
	argNode *sitter.Node
	target  string
	method  string
	arg     string
}

// scanFilterToggleRestores pairs disable($name)/enable($name) calls on a Doctrine FilterCollection
// with their inverse enable($name)/disable($name) in a finally block.
func (v *PHPVisitor) scanFilterToggleRestores(method, body *sitter.Node, sr *saveRestore) {
	localExprs := make(map[string]*sitter.Node)
	walkSameScope(body, func(n *sitter.Node) {
		if n.Kind() != "assignment_expression" {
			return
		}
		left, right := n.ChildByFieldName("left"), n.ChildByFieldName("right")
		if left != nil && right != nil && left.Kind() == "variable_name" {
			local := v.getContent(left)
			if len(sr.assigns[local]) == 1 {
				localExprs[local] = right
			}
		}
	})

	var opens []filterToggleCall
	walkSameScope(body, func(n *sitter.Node) {
		if n.Kind() == "member_call_expression" && enclosingFinally(n, method) == nil {
			if tc, ok := v.parseFilterToggleCall(n, localExprs); ok {
				opens = append(opens, tc)
			}
		}
	})
	if len(opens) == 0 {
		return
	}

	used := make([]bool, len(opens))
	walkSameScope(body, func(n *sitter.Node) {
		if n.Kind() != "finally_clause" {
			return
		}
		fin := n
		walkSameScope(fin, func(w *sitter.Node) {
			closeCall, ok := v.parseFilterToggleCall(w, localExprs)
			if !ok || exitsBetween(fin, fin.StartByte(), w.StartByte()) {
				return
			}
			for i := len(opens) - 1; i >= 0; i-- {
				if used[i] || !v.matchesFilterToggle(method, fin, opens[i], closeCall) {
					continue
				}
				used[i] = true
				sr.filterToggles = append(sr.filterToggles, filterToggleRestore{
					openMethod: opens[i].method,
					openAt:     opens[i].node.StartByte(),
					closeAt:    w.StartByte(),
				})
				return
			}
		})
	})
}

func (v *PHPVisitor) parseFilterToggleCall(call *sitter.Node, localExprs map[string]*sitter.Node) (filterToggleCall, bool) {
	obj, name := call.ChildByFieldName("object"), call.ChildByFieldName("name")
	args := call.ChildByFieldName("arguments")
	if obj == nil || name == nil || args == nil || args.NamedChildCount() != 1 {
		return filterToggleCall{}, false
	}
	method := v.getContent(name)
	if method != "disable" && method != "enable" {
		return filterToggleCall{}, false
	}
	argNode := args.NamedChild(0)
	if argNode.Kind() != "argument" || argNode.ChildByFieldName("name") != nil {
		return filterToggleCall{}, false
	}
	val := lastNamedChild(argNode)
	if val == nil || val.Kind() == "variadic_unpacking" {
		return filterToggleCall{}, false
	}
	target := v.canonicalFilterTarget(obj, localExprs, 0)
	if target == "" {
		return filterToggleCall{}, false
	}
	return filterToggleCall{
		node:    call,
		argNode: val,
		target:  target,
		method:  method,
		arg:     compactCode(v.getContent(val)),
	}, true
}

func (v *PHPVisitor) canonicalFilterTarget(expr *sitter.Node, localExprs map[string]*sitter.Node, depth int) string {
	if expr == nil || depth > 4 {
		return ""
	}
	switch expr.Kind() {
	case "variable_name":
		return v.canonicalFilterTarget(localExprs[v.getContent(expr)], localExprs, depth+1)
	case "member_access_expression":
		if prop, ok := v.isPropertyFetchOnThis(expr); ok && isDoctrineFilterCollection(normalizeFQCN(v.propertyClass(prop))) {
			return "$this->" + prop
		}
	case "member_call_expression":
		obj, name := expr.ChildByFieldName("object"), expr.ChildByFieldName("name")
		if obj == nil || name == nil || v.getContent(name) != "getFilters" || countArguments(expr) != 0 {
			return ""
		}
		holder := v.expandFilterHolder(obj, localExprs, depth+1)
		if holder == "" {
			return ""
		}
		return holder + "->getFilters()"
	}
	return ""
}

func (v *PHPVisitor) expandFilterHolder(obj *sitter.Node, localExprs map[string]*sitter.Node, depth int) string {
	if obj == nil || depth > 4 {
		return ""
	}
	if obj.Kind() == "variable_name" {
		name := v.getContent(obj)
		if rhs := localExprs[name]; rhs != nil {
			return v.expandFilterHolder(rhs, localExprs, depth+1)
		}
		return ""
	}
	if prop, ok := v.isPropertyFetchOnThis(obj); ok {
		cls := v.propertyClass(prop)
		if cls != "" && !isDoctrineNamespace(cls) {
			return ""
		}
		return "$this->" + prop
	}
	return compactCode(v.getContent(obj))
}

func (v *PHPVisitor) matchesFilterToggle(method, fin *sitter.Node, open, closeCall filterToggleCall) bool {
	if open.target != closeCall.target || open.arg != closeCall.arg || open.method == closeCall.method {
		return false
	}
	tryStmt := fin.Parent()
	if tryStmt == nil || open.node.EndByte() > fin.StartByte() {
		return false
	}
	if v.writesLocalOf(method, open.argNode, open.node.EndByte(), closeCall.node.StartByte()) {
		return false
	}
	if tryBody := tryStmt.ChildByFieldName("body"); tryBody != nil && open.node.StartByte() >= tryBody.StartByte() && open.node.EndByte() <= tryBody.EndByte() {
		return v.sameGuardPath(method, open.node, tryBody, closeCall.node, fin)
	}
	shared := enclosingSharedBlock(open.node, closeCall.node)
	if shared == nil || exitsBetween(method, open.node.EndByte(), tryStmt.StartByte()) {
		return false
	}
	return v.sameGuardPath(method, open.node, shared, closeCall.node, shared)
}

func (v *PHPVisitor) sameGuardPath(method, open, openBound, closeNode, closeBound *sitter.Node) bool {
	openGuards, ok1 := guardsOf(open, openBound)
	closeGuards, ok2 := guardsOf(closeNode, closeBound)
	return ok1 && ok2 && v.sameCounterPath(method, openGuards, closeGuards, open.EndByte(), closeNode.StartByte())
}

func enclosingSharedBlock(open, closeNode *sitter.Node) *sitter.Node {
	shared := open.Parent()
	for shared != nil && (shared.StartByte() > closeNode.StartByte() || shared.EndByte() < closeNode.EndByte()) {
		if shared.Kind() == "try_statement" {
			return nil
		}
		shared = shared.Parent()
	}
	if shared == nil || shared.Kind() != "compound_statement" {
		return nil
	}
	return shared
}

// matchesPattern tells whether a setter call passes the same arguments as the restore, apart from
// the value.
func matchesPattern(args, pattern []string) bool {
	if len(args) != len(pattern) {
		return false
	}
	for i := range args {
		if pattern[i] != "*" && args[i] != pattern[i] {
			return false
		}
	}
	return true
}

// walkSameScope calls fn on n and its descendants, without entering nested functions or classes,
// whose locals and $this are another scope's.
func walkSameScope(n *sitter.Node, fn func(*sitter.Node)) {
	if n == nil {
		return
	}
	fn(n)
	for i := uint(0); i < n.ChildCount(); i++ {
		c := n.Child(i)
		switch c.Kind() {
		case "anonymous_function", "arrow_function", "function_definition", "class_declaration", "anonymous_class", "method_declaration":
			continue
		}
		walkSameScope(c, fn)
	}
}
