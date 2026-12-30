package analyzer

import (
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

// isStatelessClosure reports a closure that keeps nothing of the call that builds it: a static one,
// which has no $this, that captures no variable and declares no static variable, bound or not to a class
// named in the code: \Closure::bind(static function ($request) { ... }, null, Request::class).
func (v *PHPVisitor) isStatelessClosure(n *sitter.Node) bool {
	n = unwrapParens(n)
	if n == nil {
		return false
	}
	if n.Kind() == "scoped_call_expression" {
		return v.bindsStatelessClosure(n)
	}
	if (n.Kind() != "anonymous_function" && n.Kind() != "arrow_function") || !hasChildKind(n, "static_modifier") {
		return false
	}
	if hasChildKind(n, "anonymous_function_use_clause") {
		return false
	}
	return !v.capturesOrKeeps(n, n.Kind() == "arrow_function")
}

func (v *PHPVisitor) bindsStatelessClosure(call *sitter.Node) bool {
	scope, name, args := call.ChildByFieldName("scope"), call.ChildByFieldName("name"), call.ChildByFieldName("arguments")
	if scope == nil || name == nil || args == nil || !strings.EqualFold(v.getContent(name), "bind") ||
		!strings.EqualFold(strings.TrimPrefix(v.resolveFQCN(v.getContent(scope)), `\`), "Closure") {
		return false
	}
	var values []*sitter.Node
	for i := uint(0); i < args.NamedChildCount(); i++ {
		arg := args.NamedChild(i)
		if arg.Kind() == "comment" {
			continue
		}
		if arg.Kind() != "argument" || arg.ChildByFieldName("name") != nil {
			return false
		}
		values = append(values, lastNamedChild(arg))
	}
	if len(values) < 2 || len(values) > 3 || !isNullLiteral(v, values[1]) || (len(values) == 3 && !v.isStaticConstantExpr(values[2])) {
		return false
	}
	closure := unwrapParens(values[0])
	return closure != nil && closure.Kind() != "scoped_call_expression" && v.isStatelessClosure(closure)
}

// capturesOrKeeps reports a closure that declares a static variable, or an arrow function that reads a
// variable other than its parameters: it captures it from the function around it.
func (v *PHPVisitor) capturesOrKeeps(closure *sitter.Node, arrow bool) bool {
	found := false
	var walk func(n *sitter.Node)
	walk = func(n *sitter.Node) {
		switch n.Kind() {
		case "static_variable_declaration", "dynamic_variable_name":
			found = true
		case "variable_name":
			// self::$formats is a property, not a variable
			property := n.Parent().Kind() == "scoped_property_access_expression" && sameNode(n.Parent().ChildByFieldName("name"), n)
			found = found || (arrow && !property && !v.isParameterInside(closure, n))
		}
		for i := uint(0); i < n.NamedChildCount() && !found; i++ {
			walk(n.NamedChild(i))
		}
	}
	walk(closure)
	return found
}

// isParameterInside reports a variable named after a parameter of the closure, or of a function nested
// in it that holds the variable.
func (v *PHPVisitor) isParameterInside(closure, variable *sitter.Node) bool {
	name := v.getContent(variable)
	for p := variable.Parent(); p != nil; p = p.Parent() {
		if (p.Kind() == "anonymous_function" || p.Kind() == "arrow_function") && v.isParameterOf(p, name) {
			return true
		}
		if sameNode(p, closure) {
			return false
		}
	}
	return false
}

// isCalled reports a variable called as a function: $copy($to, $from) leaves $copy as it is.
func isCalled(n *sitter.Node) bool {
	p := n.Parent()
	return p != nil && p.Kind() == "function_call_expression" && sameNode(p.ChildByFieldName("function"), n)
}
