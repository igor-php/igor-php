package analyzer

import (
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

// guard is an if a statement runs under: its condition, and whether the statement is in its
// else branch.
type guard struct {
	cond *sitter.Node
	els  bool
}

// guardsOf returns the ifs n runs under, outermost first, up to boundary. It fails when n also
// depends on another branching construct (loop, switch, match, ternary, short-circuit operator,
// elseif, catch), whose paths it does not follow.
func guardsOf(n, boundary *sitter.Node) ([]guard, bool) {
	var guards []guard
	child := n
	for p := n.Parent(); p != nil && !sameNode(p, boundary); child, p = p, p.Parent() {
		switch p.Kind() {
		case "if_statement":
			if cond := p.ChildByFieldName("condition"); cond != nil && !sameNode(cond, child) {
				guards = append([]guard{{cond: cond, els: child.Kind() == "else_clause"}}, guards...)
			}
		case "else_if_clause", "foreach_statement", "for_statement", "while_statement", "do_statement",
			"switch_statement", "match_expression", "conditional_expression", "catch_clause",
			"anonymous_function", "arrow_function":
			return nil, false
		case "binary_expression":
			op := p.ChildByFieldName("operator")
			right := p.ChildByFieldName("right")
			if op != nil && right != nil && sameNode(right, child) {
				switch strings.ToLower(op.Kind()) {
				case "&&", "||", "and", "or", "??":
					return nil, false
				}
			}
		}
	}
	return guards, true
}

// restoreRunsWhenNeeded tells whether a restore in the finally block fin runs on every path that
// needs it: the only ifs around it test the saved value (if (false === $prev) { putenv('X'); }
// else { putenv('X='.$prev); }) or whether the function exists (if (\function_exists('putenv'))).
func (v *PHPVisitor) restoreRunsWhenNeeded(n, fin *sitter.Node, saved map[string]bool) bool {
	guards, ok := guardsOf(n, fin)
	if !ok {
		return false
	}
	for _, g := range guards {
		if !v.mentionsLocal(g.cond, saved) && !v.isFunctionExistsCheck(g.cond) {
			return false
		}
	}
	return true
}

// mentionsLocal tells whether n mentions one of the locals.
func (v *PHPVisitor) mentionsLocal(n *sitter.Node, locals map[string]bool) bool {
	found := false
	walkSameScope(n, func(c *sitter.Node) {
		found = found || (c.Kind() == "variable_name" && locals[v.getContent(c)])
	})
	return found
}

// isFunctionExistsCheck tells whether a condition only checks that a function exists.
func (v *PHPVisitor) isFunctionExistsCheck(cond *sitter.Node) bool {
	for cond != nil && cond.Kind() == "parenthesized_expression" && cond.NamedChildCount() == 1 {
		cond = cond.NamedChild(0)
	}
	return cond != nil && cond.Kind() == "function_call_expression" && v.isFunction(cond, "function_exists")
}

// savedValue returns the saved local an expression is, unchanged: $prev, or an element of it
// ($prev[0], $prev['env']). It returns "" for anything else, such as $prev.'-changed'.
func (v *PHPVisitor) savedValue(n *sitter.Node, candidates map[string]bool) string {
	for n != nil && n.Kind() == "parenthesized_expression" && n.NamedChildCount() == 1 {
		n = n.NamedChild(0)
	}
	if n == nil {
		return ""
	}
	switch n.Kind() {
	case "variable_name":
		if candidates[v.getContent(n)] {
			return v.getContent(n)
		}
	case "subscript_expression":
		base := n.Child(0)
		if n.NamedChildCount() == 2 && base != nil && base.Kind() == "variable_name" && candidates[v.getContent(base)] && isLiteralKey(n.NamedChild(1)) {
			return v.getContent(base)
		}
	}
	return ""
}

func isLiteralKey(n *sitter.Node) bool {
	return n != nil && (n.Kind() == "integer" || n.Kind() == "string")
}

// concatParts flattens a string concatenation: 'X='.$prev gives 'X=' and $prev.
func concatParts(n *sitter.Node) []*sitter.Node {
	for n != nil && n.Kind() == "parenthesized_expression" && n.NamedChildCount() == 1 {
		n = n.NamedChild(0)
	}
	if n != nil && n.Kind() == "binary_expression" {
		if op := n.ChildByFieldName("operator"); op != nil && op.Kind() == "." {
			return append(concatParts(n.ChildByFieldName("left")), concatParts(n.ChildByFieldName("right"))...)
		}
	}
	return []*sitter.Node{n}
}

// putenvRestoredValue returns the saved local a putenv() call writes back unchanged:
// putenv('X='.$prev), or putenv('X'.(false === $prev ? ” : '='.$prev)), which unsets X when it
// did not exist. It returns "" when the value written is anything else.
func (v *PHPVisitor) putenvRestoredValue(call *sitter.Node, candidates map[string]bool) string {
	list := call.ChildByFieldName("arguments")
	if list == nil || list.NamedChildCount() != 1 {
		return ""
	}
	arg := list.NamedChild(0)
	if arg.Kind() == "argument" && arg.NamedChildCount() == 1 {
		arg = arg.NamedChild(0)
	}
	parts := concatParts(arg)
	if len(parts) < 2 || parts[0] == nil || parts[0].Kind() != "string" {
		return ""
	}
	name := unquote(v.getContent(parts[0]))
	if strings.HasSuffix(name, "=") {
		if len(parts) == 2 {
			return v.savedValue(parts[1], candidates)
		}
		return ""
	}
	if strings.Contains(name, "=") {
		return ""
	}
	if len(parts) == 3 && parts[1].Kind() == "string" && unquote(v.getContent(parts[1])) == "=" {
		return v.savedValue(parts[2], candidates)
	}
	if len(parts) == 2 {
		return v.unsetOrRestore(parts[1], candidates)
	}
	return ""
}

// unsetOrRestore returns the saved local of (cond ? ” : '='.$prev) or (cond ? '='.$prev : ”),
// whose condition tests that saved value.
func (v *PHPVisitor) unsetOrRestore(n *sitter.Node, candidates map[string]bool) string {
	for n != nil && n.Kind() == "parenthesized_expression" && n.NamedChildCount() == 1 {
		n = n.NamedChild(0)
	}
	if n == nil || n.Kind() != "conditional_expression" {
		return ""
	}
	cond, body, alt := n.ChildByFieldName("condition"), n.ChildByFieldName("body"), n.ChildByFieldName("alternative")
	if cond == nil || body == nil || alt == nil {
		return ""
	}
	empty := func(b *sitter.Node) bool { return b.Kind() == "string" && unquote(v.getContent(b)) == "" }
	restore := func(b *sitter.Node) string {
		parts := concatParts(b)
		if len(parts) == 2 && parts[0] != nil && parts[0].Kind() == "string" && unquote(v.getContent(parts[0])) == "=" {
			return v.savedValue(parts[1], candidates)
		}
		return ""
	}
	local := ""
	switch {
	case empty(body):
		local = restore(alt)
	case empty(alt):
		local = restore(body)
	}
	if local == "" || !v.mentionsLocal(cond, map[string]bool{local: true}) {
		return ""
	}
	return local
}

// sameCounterPath tells whether a decrement in a finally block runs on the same paths as an
// increment: under the same ifs, the innermost one allowed to test the same variable another way
// (null !== ($fiber = \Fiber::getCurrent()) when incrementing, isset($fiber) when decrementing).
func (v *PHPVisitor) sameCounterPath(inc, dec []guard) bool {
	if len(inc) != len(dec) {
		return false
	}
	compact := func(n *sitter.Node) string { return strings.Join(strings.Fields(v.getContent(n)), "") }
	for i := range inc {
		if inc[i].els != dec[i].els {
			return false
		}
		if compact(inc[i].cond) == compact(dec[i].cond) {
			continue
		}
		if i != len(inc)-1 || !v.shareLocal(inc[i].cond, dec[i].cond) {
			return false
		}
	}
	return true
}

// shareLocal tells whether two conditions test a same local variable.
func (v *PHPVisitor) shareLocal(a, b *sitter.Node) bool {
	locals := make(map[string]bool)
	walkSameScope(a, func(c *sitter.Node) {
		if c.Kind() == "variable_name" && v.getContent(c) != "$this" {
			locals[v.getContent(c)] = true
		}
	})
	return v.mentionsLocal(b, locals)
}
