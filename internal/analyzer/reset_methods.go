package analyzer

import (
	"slices"
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

// defaultResetMethod is the method of ResetInterface.
const defaultResetMethod = "reset"

// resetMethodsOf returns the methods that reset the class between requests: those its kernel.reset
// tags name, or reset() when they name none. A tagged method that calls $this->reset() resets what
// reset() does.
func (v *PHPVisitor) resetMethodsOf(class *sitter.Node, fullName string) []string {
	if !v.isReset || v.engine == nil {
		return []string{defaultResetMethod}
	}
	methods := v.engine.ResetMethods(fullName)
	if len(methods) == 0 {
		return []string{defaultResetMethod}
	}
	methods = slices.Clone(methods)
	if !containsFold(methods, defaultResetMethod) && v.callsReset(v.getClassBody(class), methods) {
		methods = append(methods, defaultResetMethod)
	}
	return methods
}

// callsReset reports whether one of the methods calls $this->reset() as a statement of its body:
// a call under a condition may not run.
func (v *PHPVisitor) callsReset(body *sitter.Node, methods []string) bool {
	if body == nil {
		return false
	}
	for i := uint(0); i < body.NamedChildCount(); i++ {
		member := body.NamedChild(i)
		nameNode, block := member.ChildByFieldName("name"), member.ChildByFieldName("body")
		if member.Kind() != "method_declaration" || nameNode == nil || block == nil || !containsFold(methods, v.getContent(nameNode)) {
			continue
		}
		for j := uint(0); j < block.NamedChildCount(); j++ {
			stmt := block.NamedChild(j)
			if stmt.Kind() == "return_statement" {
				break
			}
			if stmt.Kind() != "expression_statement" || stmt.NamedChildCount() == 0 {
				continue
			}
			call := stmt.NamedChild(0)
			if call.Kind() != "member_call_expression" {
				continue
			}
			obj, name := call.ChildByFieldName("object"), call.ChildByFieldName("name")
			if obj != nil && name != nil && v.getContent(obj) == "$this" && strings.EqualFold(v.getContent(name), defaultResetMethod) {
				return true
			}
		}
	}
	return false
}

// inResetMethod reports whether the current method is one that resets the class.
func (v *PHPVisitor) inResetMethod() bool {
	return v.curMethod != "" && v.isResetMethod(v.curMethod)
}

func (v *PHPVisitor) isResetMethod(name string) bool {
	if len(v.resetMethods) == 0 {
		return strings.EqualFold(name, defaultResetMethod)
	}
	return containsFold(v.resetMethods, name)
}

// resetMethodName names, for the messages, the method expected to reset the class.
func (v *PHPVisitor) resetMethodName() string {
	if len(v.resetMethods) == 0 || containsFold(v.resetMethods, defaultResetMethod) {
		return defaultResetMethod
	}
	return v.resetMethods[0]
}

func containsFold(names []string, name string) bool {
	return slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, name) })
}
