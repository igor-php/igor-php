package analyzer

import (
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

// maxFollowedResetCalls bounds the methods read for one reset method: each call reads the class again,
// so a generated file with thousands of calls would take minutes. The next calls are not followed.
const maxFollowedResetCalls = 50

// resetDelegation is the state of the scan of a reset method that follows the methods it calls.
type resetDelegation struct {
	// class is the body of the class whose methods are followed, nil when calls are not followed
	class *sitter.Node
	// params are the parameters of the followed method that hold the value a property starts with
	params map[string]bool
	// followed is the number of calls already followed in the reset method
	followed int
}

// clearedByReset is clearedOnEveryPath for a reset method: it also follows, one level deep, a
// statement that calls a method of the same class ($this->clear(), $this->setToken(null)).
func (v *PHPVisitor) clearedByReset(class, block *sitter.Node) map[string]bool {
	previous := v.resetDelegation
	v.resetDelegation = resetDelegation{class: class}
	defer func() { v.resetDelegation = previous }()
	return v.clearedOnEveryPath(block)
}

// followResetCall updates the cleared properties with what a method of the class called by a reset
// method does to them. It returns false when the statement is no such call.
func (v *PHPVisitor) followResetCall(stmt *sitter.Node, cleared map[string]bool) bool {
	class, followed := v.resetDelegation.class, v.resetDelegation.followed
	if class == nil || followed >= maxFollowedResetCalls || stmt.Kind() != "expression_statement" || stmt.NamedChildCount() != 1 {
		return false
	}
	call := stmt.NamedChild(0)
	if call.Kind() != "member_call_expression" {
		return false
	}
	obj, name := call.ChildByFieldName("object"), call.ChildByFieldName("name")
	if obj == nil || name == nil || name.Kind() != "name" || v.getContent(obj) != "$this" {
		return false
	}
	method := v.methodNamed(class, v.getContent(name))
	if method == nil {
		return false
	}
	body := method.ChildByFieldName("body")
	v.resetDelegation = resetDelegation{params: v.initialParams(class, method, call)}
	props := v.clearedOnEveryPath(body)
	v.resetDelegation = resetDelegation{class: class, followed: followed + 1}

	v.forgetRefilled(body, cleared)
	for prop := range props {
		cleared[prop] = true
	}
	return true
}

// methodNamed returns the method of a class body with that name and a body, or nil.
func (v *PHPVisitor) methodNamed(class *sitter.Node, method string) *sitter.Node {
	for i := uint(0); i < class.NamedChildCount(); i++ {
		member := class.NamedChild(i)
		if name := member.ChildByFieldName("name"); member.Kind() == "method_declaration" && name != nil &&
			member.ChildByFieldName("body") != nil && strings.EqualFold(v.getContent(name), method) {
			return member
		}
	}
	return nil
}

// initialParams returns the parameters that a call gives an initial value, and that the method does
// not change: setToken(null), or setLocale($this->defaultLocale) when only the constructor writes it.
func (v *PHPVisitor) initialParams(class, method, call *sitter.Node) map[string]bool {
	params, args := method.ChildByFieldName("parameters"), call.ChildByFieldName("arguments")
	initial := map[string]bool{}
	if params == nil || args == nil {
		return initial
	}
	var values []*sitter.Node
	for i := uint(0); i < args.NamedChildCount(); i++ {
		arg := args.NamedChild(i)
		if arg.Kind() == "comment" {
			continue
		}
		value := lastNamedChild(arg)
		if arg.Kind() != "argument" || arg.ChildByFieldName("name") != nil || value == nil || value.Kind() == "variadic_unpacking" {
			return initial
		}
		values = append(values, value)
	}
	writes := map[string][]uint{}
	v.recordAssigns(method.ChildByFieldName("body"), writes)
	position := 0
	for i := uint(0); i < params.NamedChildCount(); i++ {
		param := params.NamedChild(i)
		if param.Kind() == "comment" {
			continue
		}
		value := param.ChildByFieldName("default_value")
		if position < len(values) {
			value = values[position]
		}
		position++
		if name := v.parameterVarName(param); param.Kind() == "simple_parameter" && value != nil && len(writes[name]) == 0 && v.isInitialValue(class, value) {
			initial[name] = true
		}
	}
	return initial
}

// isInitialValue reports a literal, or a property of $this that only the constructor writes.
func (v *PHPVisitor) isInitialValue(class, value *sitter.Node) bool {
	if isLiteral(value) || v.isClearedValue(value) {
		return true
	}
	prop, ok := v.ownPropertyName(value)
	if !ok {
		return false
	}
	unwritten := map[string]bool{prop: true}
	for i := uint(0); i < class.NamedChildCount(); i++ {
		member := class.NamedChild(i)
		name, body := member.ChildByFieldName("name"), member.ChildByFieldName("body")
		if member.Kind() == "method_declaration" && name != nil && body != nil && !strings.EqualFold(v.getContent(name), "__construct") {
			v.forgetRefilled(body, unwritten)
		}
	}
	return unwritten[prop]
}

// isResetValue reports, in a method called by a reset method, a value that puts a property back to its
// start: an empty one (0 and false included), or a parameter that holds an initial value.
func (v *PHPVisitor) isResetValue(n *sitter.Node) bool {
	params := v.resetDelegation.params
	return params != nil && (params[v.getContent(n)] || v.isEmptyValue(n))
}
