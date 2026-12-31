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
	// exemptCalls are the process-state function or static calls balanced by a finally block
	exemptCalls map[uint]bool
	// holders are the locals that only ever hold an object a dependency returned: $context, after
	// $context = $this->router->getContext()
	holders map[string]bool
	// changed are the locals that may change without being assigned again: $old['host'] = ...
	changed map[string]bool
	// filterToggles are paired disable()/enable() calls on a Doctrine FilterCollection undone in finally
	filterToggles []filterToggleRestore
}

// filterToggleRestore pairs a disable($name) / enable($name) call on a Doctrine FilterCollection
// with its inverse call in an enclosing or following finally block.
type filterToggleRestore struct {
	open, close *sitter.Node
	// enables is set when the pair turns the filter on, then off again
	enables bool
}

// depRead is a getter call on a dependency whose result a local saves.
type depRead struct {
	object string
	// args are the getter's arguments: the setter restoring the value must pass the same ones
	args []string
	// setting is what the getter reads (Host for getHost()), for a value saved in an array
	setting string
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
		assigns: make(map[string][]uint), exemptCalls: make(map[uint]bool)}
	body := method.ChildByFieldName("body")
	if body == nil {
		return sr
	}

	v.recordAssigns(body, sr.assigns)
	v.scanFilterToggleRestores(method, body, &sr)
	sr.holders, sr.changed = v.dependencyHolders(body, sr.assigns)
	v.scanProcessStateRestores(body, &sr)

	// 1. The locals assigned a previous value
	candidates := make(map[string]bool)
	walkSameScope(body, func(n *sitter.Node) {
		if n.Kind() != "assignment_expression" {
			return
		}
		left, right := n.ChildByFieldName("left"), n.ChildByFieldName("right")
		if left != nil && right != nil && left.Kind() == "variable_name" && v.readsPreviousValue(right, sr.holders) {
			local := v.getContent(left)
			candidates[local] = true
			if right.Kind() == "member_call_expression" {
				if obj := right.ChildByFieldName("object"); obj != nil {
					sr.readFrom[local] = append(sr.readFrom[local], depRead{object: v.getContent(obj), args: v.callArgs(right), end: n.EndByte()})
				}
			}
			v.recordArrayReads(right, local, n.EndByte(), candidates, &sr)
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
	if obj == nil || name == nil || !v.isDependencyObject(obj, sr.holders) {
		return
	}
	key := v.getContent(obj) + "->" + v.getContent(name)
	if !sr.calls[key] || !v.restoreRunsWhenNeeded(w, fin, candidates, false) {
		return
	}
	args := v.callArgs(w)
	for i, arg := range args {
		read, ok := lastReadBefore(sr.readFrom[arg], w.StartByte())
		if !candidates[arg] || !ok || lastWriteBefore(sr.assigns[baseLocal(arg)], w.StartByte()) != read.end || read.object != v.getContent(obj) || !sameArgs(read.args, without(args, i)) {
			continue
		}
		if read.setting != "" && settingOf(v.getContent(name)) != read.setting {
			// setHost($old['scheme'])
			continue
		}
		pattern := append([]string(nil), args...)
		pattern[i] = "*"
		sr.saved[arg] = true
		sr.restores = append(sr.restores, depRestore{key: key, pattern: pattern, from: read.end, to: fin.StartByte(), tryStart: fin.Parent().StartByte(), at: w.StartByte()})
		return
	}
}

// dependencyHolders returns the locals assigned once, from a call on a dependency, and the locals
// that may change without being assigned again: $old['port']++, unset($old['host']), sort($old).
func (v *PHPVisitor) dependencyHolders(body *sitter.Node, assigns map[string][]uint) (holders, changed map[string]bool) {
	holders, changed = map[string]bool{}, map[string]bool{}
	walkSameScope(body, func(n *sitter.Node) {
		switch n.Kind() {
		case "assignment_expression":
			left, right := n.ChildByFieldName("left"), n.ChildByFieldName("right")
			if left != nil && right != nil && left.Kind() == "variable_name" && right.Kind() == "member_call_expression" && len(assigns[v.getContent(left)]) == 1 {
				holders[v.getContent(left)] = v.isDependencyObject(right, nil)
			}
		case "variable_name":
			if !isAssignedOrPassedToMethod(n) && !v.isReadOnlyStaticUse(n) {
				changed[v.getContent(n)] = true
			}
		}
	})
	return holders, changed
}

// isAssignedOrPassedToMethod reports the uses of a saved array that keep its entries: the assignment
// that fills it, and an argument of a method call ($context->setHost($old['host'])).
func isAssignedOrPassedToMethod(n *sitter.Node) bool {
	parent := n.Parent()
	if parent != nil && parent.Kind() == "assignment_expression" {
		return sameNode(parent.ChildByFieldName("left"), n)
	}
	if use := outermostSubscript(n); use.Parent() != nil {
		parent = use.Parent()
	}
	if parent == nil || parent.Kind() != "argument" || parent.Parent() == nil {
		return false
	}
	call := parent.Parent().Parent()
	return call != nil && call.Kind() == "member_call_expression"
}

// isDependencyObject reports an object reached through a property ($this->router->getContext()), or
// a local that holds one.
func (v *PHPVisitor) isDependencyObject(obj *sitter.Node, holders map[string]bool) bool {
	content := v.getContent(obj)
	return strings.HasPrefix(content, "$this->") || (obj.Kind() == "variable_name" && holders[content])
}

// recordArrayReads records the values an array saves: $old = ['host' => $context->getHost()] is read
// back as $old['host'].
func (v *PHPVisitor) recordArrayReads(array *sitter.Node, local string, end uint, candidates map[string]bool, sr *saveRestore) {
	if array.Kind() != "array_creation_expression" || sr.changed[local] {
		return
	}
	for i := uint(0); i < array.NamedChildCount(); i++ {
		element := array.NamedChild(i)
		if element.Kind() != "array_element_initializer" || element.NamedChildCount() != 2 {
			continue
		}
		key, value := element.NamedChild(0), element.NamedChild(1)
		if !isLiteralKey(key) || value.Kind() != "member_call_expression" {
			continue
		}
		obj, name := value.ChildByFieldName("object"), value.ChildByFieldName("name")
		if obj == nil || name == nil || !v.isDependencyObject(obj, sr.holders) {
			continue
		}
		saved := compactCode(local + "[" + v.getContent(key) + "]")
		candidates[saved] = true
		sr.readFrom[saved] = append(sr.readFrom[saved], depRead{object: v.getContent(obj), args: v.callArgs(value), setting: settingOf(v.getContent(name)), end: end})
	}
}

// settingOf returns what an accessor reads or writes: Host for getHost() and setHost().
func settingOf(method string) string {
	for _, prefix := range []string{"get", "set", "is", "has"} {
		if len(method) > len(prefix) && hasBoundedPrefix(method, prefix) {
			return method[len(prefix):]
		}
	}
	return method
}

// baseLocal returns the local an argument reads: $old for $old['host'].
func baseLocal(arg string) string {
	base, _, _ := strings.Cut(arg, "[")
	return base
}

// recordAssigns records where each write to a local ends: $x = ..., $x .= ..., $x++, [$x] = ...,
// foreach (... as $x).
func (v *PHPVisitor) recordAssigns(body *sitter.Node, assigns map[string][]uint) {
	walkSameScope(body, func(n *sitter.Node) {
		var targets []*sitter.Node
		end := n.EndByte()
		switch n.Kind() {
		case "assignment_expression", "augmented_assignment_expression", "reference_assignment_expression":
			targets = localTargets(n.ChildByFieldName("left"))
		case "update_expression":
			targets = localTargets(n.NamedChild(0))
		case "foreach_statement":
			for _, target := range foreachTargets(n) {
				targets = append(targets, localTargets(target)...)
				end = target.EndByte() // written before the body runs
			}
		}
		for _, target := range targets {
			assigns[v.getContent(target)] = append(assigns[v.getContent(target)], end)
		}
	})
}

// localTargets returns the locals an assignment target writes, through the destructurings it nests.
func localTargets(target *sitter.Node) []*sitter.Node {
	if target == nil {
		return nil
	}
	switch target.Kind() {
	case "variable_name":
		return []*sitter.Node{target}
	case "by_ref":
		return localTargets(lastNamedChild(target))
	case "list_literal":
		var out []*sitter.Node
		for _, t := range destructuringTargets(target) {
			out = append(out, localTargets(t)...)
		}
		return out
	}
	return nil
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
func (v *PHPVisitor) readsPreviousValue(n *sitter.Node, holders map[string]bool) bool {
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
			if obj := c.ChildByFieldName("object"); obj != nil && v.isDependencyObject(obj, holders) {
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
	if sr.method == nil {
		return false
	}
	if n.Kind() == "function_call_expression" || n.Kind() == "scoped_call_expression" {
		return sr.exemptCalls[n.StartByte()] || (n.Kind() == "function_call_expression" && len(sr.saved) > 0 && v.restoresEnv(n))
	}
	if len(sr.saved) == 0 {
		return false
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
	obj, name := call.ChildByFieldName("object"), call.ChildByFieldName("name")
	for _, t := range v.saveRestore.filterToggles {
		if sameNode(call, t.open) || sameNode(call, t.close) {
			return true
		}
		// The filter enable() creates is dropped by disable(), with its parameters
		if t.enables && obj != nil && name != nil && sameNode(obj, t.open) && hasBoundedPrefix(v.getContent(name), "set") {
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
	if len(opens) == 0 || len(opens) > maxProcessStateCalls {
		return
	}

	used := make([]bool, len(opens))
	isToggle := func(w *sitter.Node) bool {
		if w.Kind() != "member_call_expression" {
			return false
		}
		_, ok := v.parseFilterToggleCall(w, localExprs)
		return ok
	}
	walkFinallyRestores(body, isToggle, func(w, fin, _ *sitter.Node) {
		if exitsBetween(fin, fin.StartByte(), w.StartByte()) {
			return
		}
		closeCall, _ := v.parseFilterToggleCall(w, localExprs)
		for i := len(opens) - 1; i >= 0; i-- {
			if used[i] || !v.matchesFilterToggle(method, fin, opens[i], closeCall) {
				continue
			}
			enables := opens[i].method == "enable"
			if enables && !v.knownDisabled(method, opens[i], closeCall, localExprs) {
				continue
			}
			used[i] = true
			sr.filterToggles = append(sr.filterToggles, filterToggleRestore{open: opens[i].node, close: w, enables: enables})
			return
		}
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
	if val == nil {
		return filterToggleCall{}, false
	}
	switch val.Kind() {
	case "string", "variable_name", "name", "qualified_name", "class_constant_access_expression":
	case "encapsed_string":
		if strings.Contains(v.getContent(val), "$") {
			return filterToggleCall{}, false
		}
	default:
		// $options['filter'] or $this->filter may change between the two calls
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

// knownDisabled reports an enable() that only runs when the filter was off: if (!$wasEnabled), with
// $wasEnabled = $filters->isEnabled('x'), or a test of isEnabled() around the whole toggle. Without
// it, the disable() of the finally block may turn off a filter that was on. The other way round
// needs no test: Doctrine's disable() throws when the filter is off.
func (v *PHPVisitor) knownDisabled(method *sitter.Node, open, closeCall filterToggleCall, localExprs map[string]*sitter.Node) bool {
	guards, ok := guardsOf(open.node, method)
	if !ok {
		return false
	}
	for _, g := range guards {
		cond, off := unwrapExpr(g.cond), g.els
		for cond != nil && cond.Kind() == "unary_op_expression" && strings.HasPrefix(v.getContent(cond), "!") {
			cond, off = unwrapExpr(lastNamedChild(cond)), !off
		}
		if cond == nil || !off {
			continue
		}
		if cond.Kind() == "variable_name" {
			cond = unwrapExpr(localExprs[v.getContent(cond)])
		} else if around := g.cond.Parent(); around == nil || around.EndByte() < closeCall.node.EndByte() {
			// Read again in the finally block, isEnabled() gives the new state
			continue
		}
		if cond != nil && cond.EndByte() <= open.node.StartByte() && v.isFilterEnabledCheck(cond, open, localExprs) {
			return true
		}
	}
	return false
}

func (v *PHPVisitor) isFilterEnabledCheck(n *sitter.Node, open filterToggleCall, localExprs map[string]*sitter.Node) bool {
	if n.Kind() != "member_call_expression" {
		return false
	}
	name, args := n.ChildByFieldName("name"), v.callArgs(n)
	return name != nil && v.getContent(name) == "isEnabled" && len(args) == 1 && args[0] == open.arg &&
		v.canonicalFilterTarget(n.ChildByFieldName("object"), localExprs, 0) == open.target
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

var obCloseFunctions = map[string]bool{
	"ob_end_clean": true,
	"ob_get_clean": true,
	"ob_end_flush": true,
	"ob_get_flush": true,
}

type localCallSave struct {
	local  string
	target string
	assign *sitter.Node
	call   *sitter.Node
	end    uint
}

// scanProcessStateRestores finds balanced finally cleanups for libxml_use_internal_errors,
// Carbon::setTestNow / CarbonImmutable::setTestNow, ob_start, set_error_handler and ini_set.
func (v *PHPVisitor) scanProcessStateRestores(body *sitter.Node, sr *saveRestore) {
	v.scanLibxmlRestores(body, sr)
	v.scanTestNowRestores(body, sr)
	v.scanOutputBufferCleanups(body, sr)
	v.scanErrorHandlerRestores(body, sr)
	v.scanIniRestores(body, sr)
}

// walkFinallyRestores calls fn on the nodes of the finally clauses that may restore a state, up to
// maxProcessStateCalls of them in a method: each one is compared with every change of the method.
func walkFinallyRestores(body *sitter.Node, restores func(*sitter.Node) bool, fn func(w, fin, tryStmt *sitter.Node)) {
	clauses, read := 0, 0
	walkSameScope(body, func(fin *sitter.Node) {
		if clauses == maxProcessStateCalls || fin.Kind() != "finally_clause" || fin.Parent() == nil || fin.Parent().Kind() != "try_statement" {
			return
		}
		clauses++
		walkSameScope(fin, func(w *sitter.Node) {
			if read < maxProcessStateCalls && restores(w) {
				read++
				fn(w, fin, fin.Parent())
			}
		})
	})
}

func (v *PHPVisitor) scanLibxmlRestores(body *sitter.Node, sr *saveRestore) {
	var saves []localCallSave
	var calls []*sitter.Node
	walkSameScope(body, func(n *sitter.Node) {
		switch n.Kind() {
		case "assignment_expression":
			left, right := n.ChildByFieldName("left"), unwrapExpr(n.ChildByFieldName("right"))
			if left != nil && left.Kind() == "variable_name" && v.isLibxmlCall(right) && countArguments(right) <= 1 {
				saves = append(saves, localCallSave{local: v.getContent(left), assign: n, call: right, end: n.EndByte()})
			}
		case "function_call_expression":
			if v.isLibxmlCall(n) && countArguments(n) > 0 {
				calls = append(calls, n)
			}
		}
	})
	if len(saves) == 0 || len(calls) > maxProcessStateCalls || len(saves) > maxProcessStateCalls {
		return
	}
	for _, save := range saves {
		v.exemptLibxmlNextTo(save, calls, sr)
	}
	walkFinallyRestores(body, v.isLibxmlCall, func(w, fin, tryStmt *sitter.Node) {
		v.checkLibxmlRestore(w, fin, tryStmt, saves, calls, sr)
	})
}

// exemptLibxmlNextTo exempts $prev = libxml_use_internal_errors(true); $xml = simplexml_load_string($text);
// libxml_use_internal_errors($prev);: nothing in between can skip the restore.
func (v *PHPVisitor) exemptLibxmlNextTo(save localCallSave, calls []*sitter.Node, sr *saveRestore) {
	var restore *sitter.Node
	if !v.closedNextTo(sr.method, save.call, func(c *sitter.Node) bool {
		if !v.isLibxmlCall(c) {
			return false
		}
		arg := singleCallArg(c)
		if arg == nil || arg.Kind() != "variable_name" || v.getContent(arg) != save.local {
			return false
		}
		restore = c
		return lastWriteBefore(sr.assigns[save.local], c.StartByte()) == save.end
	}) {
		return
	}
	for _, c := range calls {
		if c.StartByte() >= save.call.StartByte() && c.EndByte() <= restore.EndByte() {
			sr.exemptCalls[c.StartByte()] = true
		}
	}
}

func (v *PHPVisitor) checkLibxmlRestore(w, fin, tryStmt *sitter.Node, saves []localCallSave, calls []*sitter.Node, sr *saveRestore) {
	if !v.isLibxmlCall(w) || !v.restoreIsReached(sr.method, w, fin) {
		return
	}
	arg := singleCallArg(w)
	if arg == nil || arg.Kind() != "variable_name" {
		return
	}
	save, ok := lastCallSaveBefore(saves, v.getContent(arg), "", w.StartByte())
	if !ok || lastWriteBefore(sr.assigns[save.local], w.StartByte()) != save.end || !v.savedForTry(sr.method, save, tryStmt) {
		return
	}
	sr.exemptCalls[w.StartByte()] = true
	for _, c := range calls {
		if c.StartByte() >= save.call.StartByte() && c.EndByte() <= fin.StartByte() && enclosingFinally(c, sr.method) == nil &&
			(sameNode(c, save.call) || inTryBeforeFinally(c, tryStmt, fin) || v.changedBeforeTry(sr.method, c, tryStmt)) {
			sr.exemptCalls[c.StartByte()] = true
		}
	}
}

func (v *PHPVisitor) scanTestNowRestores(body *sitter.Node, sr *saveRestore) {
	var saves []localCallSave
	var calls []*sitter.Node
	walkSameScope(body, func(n *sitter.Node) {
		switch n.Kind() {
		case "assignment_expression":
			left, right := n.ChildByFieldName("left"), unwrapExpr(n.ChildByFieldName("right"))
			if left != nil && left.Kind() == "variable_name" && right != nil && right.Kind() == "scoped_call_expression" {
				if target := v.testNowGetterTarget(right); target != "" {
					saves = append(saves, localCallSave{local: v.getContent(left), target: target, assign: n, call: right, end: n.EndByte()})
				}
			}
		case "scoped_call_expression":
			if v.testNowTarget(n) != "" {
				calls = append(calls, n)
			}
		}
	})
	if len(calls) == 0 || len(calls) > maxProcessStateCalls || len(saves) > maxProcessStateCalls {
		return
	}
	isRestore := func(w *sitter.Node) bool { return v.testNowTarget(w) != "" }
	walkFinallyRestores(body, isRestore, func(w, fin, tryStmt *sitter.Node) {
		v.checkTestNowRestore(w, fin, tryStmt, saves, calls, sr)
	})
}

func (v *PHPVisitor) checkTestNowRestore(w, fin, tryStmt *sitter.Node, saves []localCallSave, calls []*sitter.Node, sr *saveRestore) {
	target := v.testNowTarget(w)
	if target == "" || !v.restoreIsReached(sr.method, w, fin) {
		return
	}
	if v.isTestNowResetCall(w) {
		v.exemptAnchoredTestNowCalls(calls, target, tryStmt, fin, w, sr)
		return
	}
	arg := singleCallArg(w)
	if arg == nil || arg.Kind() != "variable_name" {
		return
	}
	save, ok := lastCallSaveBefore(saves, v.getContent(arg), target, w.StartByte())
	if !ok || lastWriteBefore(sr.assigns[save.local], w.StartByte()) != save.end || !v.savedForTry(sr.method, save, tryStmt) {
		return
	}
	sr.exemptCalls[w.StartByte()] = true
	for _, c := range calls {
		if v.testNowTarget(c) == target && c.StartByte() >= save.end && c.EndByte() <= fin.StartByte() && enclosingFinally(c, sr.method) == nil &&
			(inTryBeforeFinally(c, tryStmt, fin) || v.changedBeforeTry(sr.method, c, tryStmt)) {
			sr.exemptCalls[c.StartByte()] = true
		}
	}
}

func (v *PHPVisitor) exemptAnchoredTestNowCalls(calls []*sitter.Node, target string, tryStmt, fin, w *sitter.Node, sr *saveRestore) {
	anchored := false
	for _, c := range calls {
		if v.testNowTarget(c) == target && enclosingFinally(c, sr.method) == nil && v.anchoredToTry(sr.method, c, tryStmt) {
			anchored = true
			break
		}
	}
	if !anchored {
		return
	}
	sr.exemptCalls[w.StartByte()] = true
	for _, c := range calls {
		if v.testNowTarget(c) == target && enclosingFinally(c, sr.method) == nil &&
			(v.anchoredToTry(sr.method, c, tryStmt) || inTryBeforeFinally(c, tryStmt, fin)) {
			sr.exemptCalls[c.StartByte()] = true
		}
	}
}

func (v *PHPVisitor) scanOutputBufferCleanups(body *sitter.Node, sr *saveRestore) {
	var starts []*sitter.Node
	var levelSaves []localCallSave
	walkSameScope(body, func(n *sitter.Node) {
		switch n.Kind() {
		case "assignment_expression":
			left, right := n.ChildByFieldName("left"), unwrapExpr(n.ChildByFieldName("right"))
			if left != nil && left.Kind() == "variable_name" && v.isObGetLevelCall(right) {
				levelSaves = append(levelSaves, localCallSave{local: v.getContent(left), assign: n, call: right, end: n.EndByte()})
			}
		case "function_call_expression":
			if v.builtinName(n) == "ob_start" && !hasVariadicPlaceholder(n) && enclosingFinally(n, sr.method) == nil && !v.setsBufferFlags(n) {
				starts = append(starts, n)
			}
		}
	})
	if len(starts) == 0 || len(starts) > maxProcessStateCalls || len(levelSaves) > maxProcessStateCalls {
		return
	}
	balancing := map[uint]bool{} // the closing calls that end a buffer the method opened
	paired := make([]bool, len(starts))
	for i, start := range starts {
		var closing *sitter.Node
		closed := v.closedNextTo(sr.method, start, func(c *sitter.Node) bool {
			if !v.isObCloseCall(c) {
				return false
			}
			closing = c
			return true
		})
		if closed {
			balancing[closing.StartByte()] = true
			paired[i] = true
		}
		if closed || v.reopensBuffer(start, balancing) {
			sr.exemptCalls[start.StartByte()] = true
		}
	}
	isRestore := func(w *sitter.Node) bool { return w.Kind() == "while_statement" || v.isObCloseCall(w) }
	walkFinallyRestores(body, isRestore, func(w, fin, tryStmt *sitter.Node) {
		v.checkObCleanupNode(w, fin, tryStmt, starts, paired, levelSaves, sr)
	})
}

// setsBufferFlags reports an ob_start() that passes flags, its third argument: they may forbid closing
// the buffer.
func (v *PHPVisitor) setsBufferFlags(start *sitter.Node) bool {
	args := start.ChildByFieldName("arguments")
	if args == nil || countArguments(start) >= 3 {
		return true
	}
	for i := uint(0); i < args.NamedChildCount(); i++ {
		arg := args.NamedChild(i)
		if name := arg.ChildByFieldName("name"); name != nil && v.getContent(name) == "flags" {
			return true
		}
		if hasChildKind(arg, "variadic_unpacking") {
			return true
		}
	}
	return false
}

// reopensBuffer matches ob_end_clean(); ob_start();: as many buffers are open after as before, unless
// the closing call ends a buffer the method opened itself.
func (v *PHPVisitor) reopensBuffer(start *sitter.Node, balancing map[uint]bool) bool {
	stmt := start.Parent()
	if stmt == nil || stmt.Kind() != "expression_statement" {
		return false
	}
	previous := stmt.PrevNamedSibling()
	if previous == nil || previous.Kind() != "expression_statement" {
		return false
	}
	closing := unwrapExpr(previous.NamedChild(0))
	return v.isObCloseCall(closing) && !balancing[closing.StartByte()]
}

func (v *PHPVisitor) checkObCleanupNode(w, fin, tryStmt *sitter.Node, starts []*sitter.Node, paired []bool, levelSaves []localCallSave, sr *saveRestore) {
	switch w.Kind() {
	case "function_call_expression":
		if !v.isObCloseCall(w) || !v.restoreIsReached(sr.method, w, fin) {
			return
		}
		for i := len(starts) - 1; i >= 0; i-- {
			if !paired[i] && starts[i].EndByte() <= fin.StartByte() && v.anchoredToTry(sr.method, starts[i], tryStmt) {
				paired[i] = true
				sr.exemptCalls[starts[i].StartByte()] = true
				return
			}
		}
	case "while_statement":
		save, ok := v.obLevelCleanupSave(w, fin, tryStmt, levelSaves, sr.assigns, sr.method)
		if !ok {
			return
		}
		for i, start := range starts {
			if start.StartByte() >= save.end && start.EndByte() <= fin.StartByte() &&
				(v.changedBeforeTry(sr.method, start, tryStmt) || inTryBeforeFinally(start, tryStmt, fin)) {
				paired[i] = true
				sr.exemptCalls[start.StartByte()] = true
			}
		}
	}
}

func (v *PHPVisitor) obLevelCleanupSave(ws, fin, tryStmt *sitter.Node, saves []localCallSave, assigns map[string][]uint, method *sitter.Node) (localCallSave, bool) {
	local := v.obLevelConditionLocal(method, ws, fin)
	if local == "" || !v.loopBodyClosesBuffer(method, ws.ChildByFieldName("body")) {
		return localCallSave{}, false
	}
	save, ok := lastCallSaveBefore(saves, local, "", ws.StartByte())
	if !ok || lastWriteBefore(assigns[local], ws.StartByte()) != save.end || !v.beforeTryOnSamePath(method, save.assign, tryStmt) {
		return localCallSave{}, false
	}
	return save, true
}

func (v *PHPVisitor) obLevelConditionLocal(method, ws, fin *sitter.Node) string {
	if !v.restoreIsReached(method, ws, fin) {
		return ""
	}
	cond := unwrapExpr(ws.ChildByFieldName("condition"))
	if cond == nil || cond.Kind() != "binary_expression" {
		return ""
	}
	left, op, right := unwrapExpr(cond.ChildByFieldName("left")), cond.ChildByFieldName("operator"), unwrapExpr(cond.ChildByFieldName("right"))
	if left == nil || op == nil || right == nil {
		return ""
	}
	if v.getContent(op) == ">" && v.isObGetLevelCall(left) && right.Kind() == "variable_name" {
		return v.getContent(right)
	}
	if v.getContent(op) == "<" && left.Kind() == "variable_name" && v.isObGetLevelCall(right) {
		return v.getContent(left)
	}
	return ""
}

// maxLoopCloses is how many calls that close a buffer are read in a cleanup loop: each one looks at
// the statements before it, and real loops hold one or two.
const maxLoopCloses = 32

func (v *PHPVisitor) loopBodyClosesBuffer(method, loopBody *sitter.Node) bool {
	if loopBody == nil || exitsBetween(loopBody, loopBody.StartByte(), loopBody.EndByte()) {
		return false
	}
	closes, read := false, 0
	walkSameScope(loopBody, func(c *sitter.Node) {
		if closes || read == maxLoopCloses || !v.isObCloseCall(c) {
			return
		}
		read++
		closes = v.restoreIsReached(method, c, loopBody)
	})
	return closes
}

func (v *PHPVisitor) isObCloseCall(n *sitter.Node) bool {
	return n != nil && n.Kind() == "function_call_expression" && obCloseFunctions[v.builtinName(n)] && !hasVariadicPlaceholder(n)
}

func (v *PHPVisitor) anchoredToTry(method, n, tryStmt *sitter.Node) bool {
	return v.changedBeforeTry(method, n, tryStmt) || isFirstStatementOfTry(n, tryStmt)
}

// changedBeforeTry reports a change made on the way to the try, with nothing in between that could
// throw and skip its finally.
func (v *PHPVisitor) changedBeforeTry(method, n, tryStmt *sitter.Node) bool {
	return v.beforeTryOnSamePath(method, n, tryStmt) && v.isQuiet(method, n.EndByte(), tryStmt.StartByte())
}

// savedForTry reports a save that the finally of the try can rely on. A getter changes nothing, so
// what runs between it and the try may throw.
func (v *PHPVisitor) savedForTry(method *sitter.Node, save localCallSave, tryStmt *sitter.Node) bool {
	if countArguments(save.call) == 0 {
		return v.beforeTryOnSamePath(method, save.assign, tryStmt) || isFirstStatementOfTry(save.assign, tryStmt)
	}
	return v.anchoredToTry(method, save.assign, tryStmt)
}

func (v *PHPVisitor) isLibxmlCall(n *sitter.Node) bool {
	return n != nil && n.Kind() == "function_call_expression" && v.builtinName(n) == "libxml_use_internal_errors" && !hasVariadicPlaceholder(n)
}

func (v *PHPVisitor) isObGetLevelCall(n *sitter.Node) bool {
	return n != nil && n.Kind() == "function_call_expression" && v.builtinName(n) == "ob_get_level" && !hasVariadicPlaceholder(n) && countArguments(n) == 0
}

func (v *PHPVisitor) testNowTarget(n *sitter.Node) string {
	if n == nil || n.Kind() != "scoped_call_expression" {
		return ""
	}
	key, _, ok := v.processStateStaticRule(n)
	if !ok {
		return ""
	}
	switch key {
	case "carbon\\carbon::settestnow", "illuminate\\support\\carbon::settestnow", "illuminate\\support\\facades\\date::settestnow":
		return "carbon"
	case "carbon\\carbonimmutable::settestnow":
		return "carbonimmutable"
	}
	return ""
}

func (v *PHPVisitor) testNowGetterTarget(n *sitter.Node) string {
	scope, nameNode := n.ChildByFieldName("scope"), n.ChildByFieldName("name")
	if scope == nil || nameNode == nil || (scope.Kind() != "name" && scope.Kind() != "qualified_name") ||
		hasVariadicPlaceholder(n) || countArguments(n) != 0 || strings.ToLower(v.getContent(nameNode)) != "gettestnow" {
		return ""
	}
	switch strings.TrimPrefix(strings.ToLower(v.resolveFQCN(v.getContent(scope))), "\\") {
	case "carbon\\carbon", "illuminate\\support\\carbon", "illuminate\\support\\facades\\date":
		return "carbon"
	case "carbon\\carbonimmutable":
		return "carbonimmutable"
	}
	return ""
}

func (v *PHPVisitor) isTestNowResetCall(call *sitter.Node) bool {
	if countArguments(call) == 0 {
		return true
	}
	arg := singleCallArg(call)
	return arg != nil && strings.EqualFold(strings.TrimPrefix(strings.TrimSpace(v.getContent(arg)), `\`), "null")
}

func lastCallSaveBefore(saves []localCallSave, local, target string, at uint) (localCallSave, bool) {
	for i := len(saves) - 1; i >= 0; i-- {
		if saves[i].local == local && (target == "" || saves[i].target == target) && saves[i].end <= at {
			return saves[i], true
		}
	}
	return localCallSave{}, false
}

func unwrapExpr(n *sitter.Node) *sitter.Node {
	for n != nil && (n.Kind() == "parenthesized_expression" || n.Kind() == "error_suppression_expression") && n.NamedChildCount() == 1 {
		n = n.NamedChild(0)
	}
	return n
}

func singleCallArg(call *sitter.Node) *sitter.Node {
	args := call.ChildByFieldName("arguments")
	if args == nil || countArguments(call) != 1 {
		return nil
	}
	for i := uint(0); i < args.NamedChildCount(); i++ {
		arg := args.NamedChild(i)
		if arg.Kind() != "argument" {
			continue
		}
		val := lastNamedChild(arg)
		if val == nil || val.Kind() == "variadic_unpacking" {
			return nil
		}
		return unwrapExpr(val)
	}
	return nil
}

func (v *PHPVisitor) beforeTryOnSamePath(method, n, tryStmt *sitter.Node) bool {
	if n.EndByte() > tryStmt.StartByte() || enclosingFinally(n, method) != nil {
		return false
	}
	if anyBetween(v.stopsOf(method).exits, n.EndByte(), tryStmt.StartByte()) || !sameEnclosingTries(n, tryStmt, method) {
		return false
	}
	nGuards, ok := guardsOf(n, method)
	if !ok {
		return false
	}
	tryGuards, ok := guardsOf(tryStmt, method)
	return ok && v.sameCounterPath(method, nGuards, tryGuards, n.EndByte(), tryStmt.StartByte())
}

func sameEnclosingTries(a, tryStmt, boundary *sitter.Node) bool {
	enclosingTries := func(start *sitter.Node) []*sitter.Node {
		var tries []*sitter.Node
		for p := start; p != nil && !sameNode(p, boundary); p = p.Parent() {
			if p.Kind() == "try_statement" {
				tries = append(tries, p)
			}
		}
		return tries
	}
	aTries := enclosingTries(a.Parent())
	bTries := enclosingTries(tryStmt.Parent())
	if len(aTries) != len(bTries) {
		return false
	}
	for i := range aTries {
		if !sameNode(aTries[i], bTries[i]) {
			return false
		}
	}
	return true
}

func isFirstStatementOfTry(node, tryStmt *sitter.Node) bool {
	body := tryStmt.ChildByFieldName("body")
	if body == nil {
		return false
	}
	var first *sitter.Node
	for i := uint(0); i < body.NamedChildCount() && first == nil; i++ {
		if stmt := body.NamedChild(i); stmt.Kind() != "comment" {
			first = stmt
		}
	}
	if first == nil || first.Kind() != "expression_statement" || first.NamedChildCount() == 0 {
		return false
	}
	return sameNode(unwrapExpr(first.NamedChild(0)), node)
}

func inTryBeforeFinally(n, tryStmt, fin *sitter.Node) bool {
	return n.StartByte() >= tryStmt.StartByte() && n.EndByte() <= fin.StartByte()
}
