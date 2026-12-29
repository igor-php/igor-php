package analyzer

import (
	"slices"
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

// defaultResetMethod is the method of ResetInterface.
const defaultResetMethod = "reset"

// resetMethodsOf returns, for each service of the class, the methods that reset it between requests:
// those its kernel.reset tags name, or reset() when they name none. A tagged method that calls
// $this->reset() resets what reset() does.
func (v *PHPVisitor) resetMethodsOf(class *sitter.Node, fullName string) [][]string {
	if !v.isReset || v.engine == nil {
		return nil
	}
	var services [][]string
	for _, tagged := range v.engine.ResetMethods(fullName) {
		methods := slices.Clone(tagged)
		if len(methods) == 0 || (!containsFold(methods, defaultResetMethod) && v.callsReset(v.getClassBody(class), methods)) {
			methods = append(methods, defaultResetMethod)
		}
		services = append(services, methods)
	}
	return services
}

// callsReset reports whether one of the methods always calls $this->reset().
func (v *PHPVisitor) callsReset(body *sitter.Node, methods []string) bool {
	if body == nil {
		return false
	}
	for i := uint(0); i < body.NamedChildCount(); i++ {
		member := body.NamedChild(i)
		nameNode, block := member.ChildByFieldName("name"), member.ChildByFieldName("body")
		if member.Kind() == "method_declaration" && nameNode != nil && block != nil &&
			containsFold(methods, v.getContent(nameNode)) && v.alwaysCallsReset(block) {
			return true
		}
	}
	return false
}

// alwaysCallsReset reports $this->reset() among the statements of a method body, returned or not,
// before anything that may leave the method.
func (v *PHPVisitor) alwaysCallsReset(block *sitter.Node) bool {
	for i := uint(0); i < block.NamedChildCount(); i++ {
		stmt := block.NamedChild(i)
		if (stmt.Kind() == "expression_statement" || stmt.Kind() == "return_statement") && v.isResetCall(stmt.NamedChild(0)) {
			return true
		}
		if v.mayLeave(stmt, nil) {
			return false
		}
	}
	return false
}

// mayLeave reports a return, an exit or a throw in a statement, outside the closures it defines.
// caught lists the classes the enclosing try statements catch: a throw they stop leaves nothing.
func (v *PHPVisitor) mayLeave(n *sitter.Node, caught []string) bool {
	switch n.Kind() {
	case "anonymous_function", "arrow_function":
		return false
	case "return_statement", "exit_statement":
		return true
	case "throw_expression", "throw_statement":
		return !v.isCaught(n, caught)
	case "try_statement":
		inBody := slices.Concat(caught, v.caughtClasses(n))
		for i := uint(0); i < n.NamedChildCount(); i++ {
			child, stops := n.NamedChild(i), caught
			if child.Kind() == "compound_statement" {
				stops = inBody
			}
			if v.mayLeave(child, stops) {
				return true
			}
		}
		return false
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if v.mayLeave(n.NamedChild(i), caught) {
			return true
		}
	}
	return false
}

// caughtClasses lists the classes named by the catch clauses of a try statement.
func (v *PHPVisitor) caughtClasses(try *sitter.Node) []string {
	var classes []string
	for i := uint(0); i < try.NamedChildCount(); i++ {
		clause := try.NamedChild(i)
		if clause.Kind() != "catch_clause" {
			continue
		}
		if types := clause.ChildByFieldName("type"); types != nil {
			for _, name := range strings.Split(v.getContent(types), "|") {
				classes = append(classes, v.resolveFQCN(strings.TrimSpace(name)))
			}
		}
	}
	return classes
}

// isCaught reports a throw stopped by a catch of Throwable, or of the very class it creates: igor
// does not follow the hierarchy of the exceptions.
func (v *PHPVisitor) isCaught(throw *sitter.Node, caught []string) bool {
	if containsFold(caught, "Throwable") {
		return true
	}
	created := throw.NamedChild(0)
	if created == nil || created.Kind() != "object_creation_expression" || created.NamedChild(0) == nil {
		return false
	}
	return containsFold(caught, v.resolveFQCN(v.getContent(created.NamedChild(0))))
}

func (v *PHPVisitor) isResetCall(call *sitter.Node) bool {
	if call == nil || call.Kind() != "member_call_expression" {
		return false
	}
	obj, name := call.ChildByFieldName("object"), call.ChildByFieldName("name")
	return obj != nil && name != nil && v.getContent(obj) == "$this" && strings.EqualFold(v.getContent(name), defaultResetMethod)
}

// noteReset records that the current method resets a property. The property only counts as reset
// once every service of the class has a method doing so.
func (v *PHPVisitor) noteReset(key string) {
	v.resetBy[key] = append(v.resetBy[key], v.curMethod)
	if v.resetsEveryService(v.resetBy[key]) {
		v.resetted[key] = true
	}
}

// resetsEveryService reports whether each service of the class is reset by one of the methods.
func (v *PHPVisitor) resetsEveryService(methods []string) bool {
	if len(v.resetMethods) == 0 {
		return containsFold(methods, defaultResetMethod)
	}
	for _, service := range v.resetMethods {
		if !slices.ContainsFunc(service, func(m string) bool { return containsFold(methods, m) }) {
			return false
		}
	}
	return true
}

// inResetMethod reports whether the current method is one that resets the class.
func (v *PHPVisitor) inResetMethod() bool {
	return v.curMethod != "" && v.isResetMethod(v.curMethod)
}

func (v *PHPVisitor) isResetMethod(name string) bool {
	if len(v.resetMethods) == 0 {
		return strings.EqualFold(name, defaultResetMethod)
	}
	return slices.ContainsFunc(v.resetMethods, func(service []string) bool { return containsFold(service, name) })
}

// resetMethodFor names, for the messages, the method expected to reset a property: one of a
// service that does not reset it.
func (v *PHPVisitor) resetMethodFor(key string) string {
	for _, service := range v.resetMethods {
		if slices.ContainsFunc(service, func(m string) bool { return containsFold(v.resetBy[key], m) }) {
			continue
		}
		if !containsFold(service, defaultResetMethod) {
			return service[0]
		}
		break
	}
	return defaultResetMethod
}

func containsFold(names []string, name string) bool {
	return slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, name) })
}
