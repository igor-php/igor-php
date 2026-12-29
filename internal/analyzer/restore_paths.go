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

// restoreRunsWhenNeeded tells whether a restore in the finally block fin runs every time: nothing
// before it in the finally block exits, and the only ifs around it check whether a function
// exists (if (\function_exists('putenv'))). With testsSaved, an if testing the saved value is
// also allowed: unset($_ENV['X']) under if ($empty === $_ENV['X'] = $prev[0]) only completes a
// restore that already ran.
func (v *PHPVisitor) restoreRunsWhenNeeded(n, fin *sitter.Node, saved map[string]bool, testsSaved bool) bool {
	guards, ok := guardsOf(n, fin)
	if !ok || v.exitsBefore(fin, n.StartByte()) {
		return false
	}
	for _, g := range guards {
		if !v.isFunctionExistsCheck(g.cond) && (!testsSaved || !v.mentionsLocal(g.cond, saved)) {
			return false
		}
	}
	return true
}

// exitsBetween tells whether n holds, between from and to, a statement that can leave the
// method or the loop before reaching to: return, throw, exit, break, continue, goto.
func exitsBetween(n *sitter.Node, from, to uint) bool {
	found := false
	walkSameScope(n, func(c *sitter.Node) {
		found = found || (c.StartByte() >= from && c.StartByte() < to && isExit(c))
	})
	return found
}

// blockKey names a block of the file.
type blockKey struct {
	from, to uint
	kind     uint16
}

// exitsBefore tells whether block holds a statement that can leave it before an offset. A block is
// read once: each restore it holds asks what lies before it.
func (v *PHPVisitor) exitsBefore(block *sitter.Node, to uint) bool {
	key := blockKey{from: block.StartByte(), to: block.EndByte(), kind: block.KindId()}
	first, ok := v.firstExits[key]
	if !ok {
		first = block.EndByte()
		walkSameScope(block, func(c *sitter.Node) {
			if isExit(c) {
				first = min(first, c.StartByte())
			}
		})
		if v.firstExits == nil {
			v.firstExits = map[blockKey]uint{}
		}
		v.firstExits[key] = first
	}
	return first < to
}

func isExit(n *sitter.Node) bool {
	switch n.Kind() {
	case "return_statement", "throw_expression", "exit_statement", "break_statement", "continue_statement", "goto_statement":
		return true
	}
	return false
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

// sameCounterPath tells whether a decrement runs on the same paths as an increment: under the
// same ifs, except that Monolog's fiber check may be spelled two ways
// (null !== ($fiber = \Fiber::getCurrent()) when incrementing, isset($fiber) when decrementing).
//
// Two separate ifs only count as one path when the locals they test are not written in between:
// if ($on) { ++$x; } $on = false; if ($on) { try {} finally { --$x; } } is unbalanced.
func (v *PHPVisitor) sameCounterPath(method *sitter.Node, inc, dec []guard, from, to uint) bool {
	if len(inc) != len(dec) {
		return false
	}
	for i := range inc {
		if inc[i].els != dec[i].els {
			return false
		}
		if !sameNode(inc[i].cond, dec[i].cond) && v.writesLocalOf(method, inc[i].cond, from, to) {
			return false
		}
		if compactCode(v.getContent(inc[i].cond)) != compactCode(v.getContent(dec[i].cond)) && !v.sameFiberCheck(inc[i].cond, dec[i].cond) {
			return false
		}
	}
	return true
}

// writesLocalOf tells whether the method writes, between from and to, a local that cond reads.
func (v *PHPVisitor) writesLocalOf(method, cond *sitter.Node, from, to uint) bool {
	locals := make(map[string]bool)
	walkSameScope(cond, func(c *sitter.Node) {
		if c.Kind() == "variable_name" && v.getContent(c) != "$this" {
			locals[v.getContent(c)] = true
		}
	})
	if len(locals) == 0 {
		return false
	}
	writes := v.stopsOf(method).writes
	for local := range locals {
		for _, end := range writes[local] {
			if end > from && end <= to {
				return true
			}
		}
	}
	return false
}

func compactCode(s string) string { return strings.Join(strings.Fields(s), "") }

// sameFiberCheck tells whether two conditions both test that the code runs in a fiber:
// null !== ($fiber = \Fiber::getCurrent()), then isset($fiber) or null !== $fiber.
func (v *PHPVisitor) sameFiberCheck(inc, dec *sitter.Node) bool {
	fiber := ""
	walkSameScope(inc, func(c *sitter.Node) {
		if c.Kind() == "assignment_expression" && c.ChildByFieldName("left") != nil && c.ChildByFieldName("left").Kind() == "variable_name" {
			if strings.TrimPrefix(compactCode(v.getContent(c.ChildByFieldName("right"))), `\`) == "Fiber::getCurrent()" {
				fiber = v.getContent(c.ChildByFieldName("left"))
			}
		}
	})
	if fiber == "" {
		return false
	}
	assign := "(" + fiber + "=\\Fiber::getCurrent())"
	switch strings.ReplaceAll(compactCode(v.getContent(inc)), "("+fiber+"=Fiber::getCurrent())", assign) {
	case "(null!==" + assign + ")", "(" + assign + "!==null)":
	default:
		return false
	}
	switch compactCode(v.getContent(dec)) {
	case "(isset(" + fiber + "))", "(null!==" + fiber + ")", "(" + fiber + "!==null)":
		return true
	}
	return false
}
