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
	// dependency) that a finally block of the method writes back
	saved map[string]bool
	// restored are the dependency setters ($this->app->setCatchExceptions) a finally block calls
	// with a saved value: every call of that setter in the method is undone before it returns
	restored map[string]bool
	// restoredGlobals are the superglobal entries ($_ENV['X']) a finally block writes a saved value back to
	restoredGlobals map[string]bool
	// readFrom maps each saved local read from a dependency ($orig = $this->app->areExceptionsCaught())
	// to that dependency ($this->app)
	readFrom map[string]string
	// calls are the dependency calls ($this->app->setCatchExceptions) made outside the finally blocks
	calls map[string]bool
}

// scanSaveRestore finds the values a method saves and restores in its finally blocks.
func (v *PHPVisitor) scanSaveRestore(method *sitter.Node) saveRestore {
	sr := saveRestore{method: method, saved: make(map[string]bool), restored: make(map[string]bool), restoredGlobals: make(map[string]bool),
		readFrom: make(map[string]string), calls: make(map[string]bool)}
	body := method.ChildByFieldName("body")
	if body == nil {
		return sr
	}

	// 1. The locals assigned a previous value
	candidates := make(map[string]bool)
	walkSameScope(body, func(n *sitter.Node) {
		if n.Kind() != "assignment_expression" {
			return
		}
		left, right := n.ChildByFieldName("left"), n.ChildByFieldName("right")
		if left != nil && right != nil && left.Kind() == "variable_name" && v.readsPreviousValue(right) {
			candidates[v.getContent(left)] = true
			if right.Kind() == "member_call_expression" {
				if obj := right.ChildByFieldName("object"); obj != nil {
					sr.readFrom[v.getContent(left)] = v.getContent(obj)
				}
			}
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
			walkSameScope(n, func(w *sitter.Node) { v.scanRestore(w, candidates, &sr) })
		}
	})
	return sr
}

// scanRestore records what a node of a finally block writes back from the candidates.
func (v *PHPVisitor) scanRestore(w *sitter.Node, candidates map[string]bool, sr *saveRestore) {
	switch w.Kind() {
	case "assignment_expression":
		if left := w.ChildByFieldName("left"); left != nil && v.isSuperglobalAccess(left) {
			v.markSaved(w.ChildByFieldName("right"), candidates, sr.saved)
			if v.mentionsAny(w.ChildByFieldName("right"), sr.saved) {
				sr.restoredGlobals[v.getContent(left)] = true
			}
		}
	case "function_call_expression":
		if name := w.ChildByFieldName("function"); name != nil && strings.TrimPrefix(strings.ToLower(v.getContent(name)), `\`) == "putenv" {
			v.markSaved(w.ChildByFieldName("arguments"), candidates, sr.saved)
		}
	case "member_call_expression":
		obj, name := w.ChildByFieldName("object"), w.ChildByFieldName("name")
		if obj == nil || name == nil || !strings.HasPrefix(v.getContent(obj), "$this->") {
			return
		}
		// The setter called before, called again with the value read from the same dependency:
		// $this->state->removePending($id) only cleans up, it restores nothing
		key := v.getContent(obj) + "->" + v.getContent(name)
		if !sr.calls[key] {
			return
		}
		walkSameScope(w.ChildByFieldName("arguments"), func(c *sitter.Node) {
			if c.Kind() == "variable_name" && candidates[v.getContent(c)] && sr.readFrom[v.getContent(c)] == v.getContent(obj) {
				sr.saved[v.getContent(c)] = true
				sr.restored[key] = true
			}
		})
	}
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

// markSaved adds to saved the candidates n mentions.
func (v *PHPVisitor) markSaved(n *sitter.Node, candidates, saved map[string]bool) {
	walkSameScope(n, func(c *sitter.Node) {
		if c.Kind() == "variable_name" && candidates[v.getContent(c)] {
			saved[v.getContent(c)] = true
		}
	})
}

// mentionsAny tells whether n mentions one of the locals.
func (v *PHPVisitor) mentionsAny(n *sitter.Node, locals map[string]bool) bool {
	found := false
	walkSameScope(n, func(c *sitter.Node) {
		found = found || (c.Kind() == "variable_name" && locals[v.getContent(c)])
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
		// putenv('X='.$prev[2]) in a finally: the restore
		return enclosingFinally(n, sr.method) != nil && v.mentionsAny(n.ChildByFieldName("arguments"), sr.saved)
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
			// $_ENV['X'] = $prev[0] in a finally: the restore
			return v.isSuperglobalAccess(left) && enclosingFinally(p, sr.method) != nil && v.mentionsAny(p.ChildByFieldName("right"), sr.saved)
		case "unset_statement":
			// unset($_ENV['X']) in a finally restoring $_ENV['X']: the entry did not exist before
			return enclosingFinally(p, sr.method) != nil && sr.restoredGlobals[v.getContent(outermostSubscript(n))]
		case "expression_statement", "compound_statement", "return_statement":
			return false
		}
	}
	return false
}

// restoresDependencyCall tells whether a call on a dependency ($this->app->setCatchExceptions())
// is undone by a finally block of the method, which calls it again with the saved value.
func (v *PHPVisitor) restoresDependencyCall(call *sitter.Node) bool {
	obj, name := call.ChildByFieldName("object"), call.ChildByFieldName("name")
	if obj == nil || name == nil || len(v.saveRestore.restored) == 0 {
		return false
	}
	return v.saveRestore.restored[v.getContent(obj)+"->"+v.getContent(name)]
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
