package analyzer

import (
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

// maxFollowedResetCalls bounds the methods read for one reset method: each call reads the class again,
// so a generated file with thousands of calls would take minutes. Past it, nothing is taken as cleared.
const maxFollowedResetCalls = 50

// resetDelegation is the state of the scan of a reset method that follows the methods it calls.
type resetDelegation struct {
	// class is the body of the class, nil outside the scan of a reset method
	class *sitter.Node
	// inCalled is set in a method the reset method calls: what it calls in turn proves no reset
	inCalled bool
	// params are the parameters of the called method that hold the value a property starts with
	params map[string]bool
	// budget is the number of methods that may still be read for the reset method
	budget *int
}

// clearedByReset is clearedOnEveryPath for a reset method: it also follows, one level deep, a
// statement that calls a method of the same class ($this->clear(), $this->setToken(null)).
func (v *PHPVisitor) clearedByReset(class, block *sitter.Node) map[string]bool {
	previous, budget := v.resetDelegation, maxFollowedResetCalls
	v.resetDelegation = resetDelegation{class: class, budget: &budget}
	defer func() { v.resetDelegation = previous }()
	return v.clearedOnEveryPath(block)
}

// followResetCall updates the cleared properties with what a method of the class called by a reset
// method does to them. It returns false when the statement is no such call.
func (v *PHPVisitor) followResetCall(stmt *sitter.Node, cleared map[string]bool) bool {
	d := v.resetDelegation
	if d.class == nil || d.inCalled || *d.budget == 0 || stmt.Kind() != "expression_statement" || stmt.NamedChildCount() != 1 {
		return false
	}
	call := stmt.NamedChild(0)
	method := v.calledOwnMethod(d.class, call)
	if call.Kind() != "member_call_expression" || method == nil {
		return false
	}
	*d.budget--
	body := method.ChildByFieldName("body")
	v.resetDelegation = resetDelegation{class: d.class, inCalled: true, params: v.initialParams(d.class, method, call), budget: d.budget}
	props := v.clearedOnEveryPath(body)
	v.resetDelegation = d

	v.forgetRefilled(body, cleared)
	v.forgetFilledByCalls(body, cleared)
	for prop := range props {
		cleared[prop] = true
	}
	return true
}

// forgetFilledByCalls removes the properties that the methods of the class called in n may fill again,
// under a condition or through other methods: if ($this->enabled) { $this->populate(); }.
func (v *PHPVisitor) forgetFilledByCalls(n *sitter.Node, cleared map[string]bool) {
	d := v.resetDelegation
	if d.class == nil || len(cleared) == 0 {
		return
	}
	seen := map[uint]bool{}
	var follow func(n *sitter.Node)
	follow = func(n *sitter.Node) {
		walkSameScope(n, func(c *sitter.Node) {
			if len(cleared) == 0 {
				return
			}
			method := v.calledOwnMethod(d.class, c)
			if method == nil || seen[method.StartByte()] {
				return
			}
			if *d.budget == 0 {
				clear(cleared)
				return
			}
			*d.budget--
			seen[method.StartByte()] = true
			body := method.ChildByFieldName("body")
			walkSameScope(body, func(w *sitter.Node) {
				if w.Kind() == "assignment_expression" {
					if right := w.ChildByFieldName("right"); right != nil && v.isClearedValue(right) {
						return
					}
				}
				v.forgetWrite(w, cleared)
			})
			follow(body)
		})
	}
	follow(n)
}

// calledOwnMethod returns the method of the class that $this->name(), self::name() or static::name()
// calls, nil for any other node.
func (v *PHPVisitor) calledOwnMethod(class, call *sitter.Node) *sitter.Node {
	var receiver *sitter.Node
	switch call.Kind() {
	case "member_call_expression", "nullsafe_member_call_expression":
		receiver = call.ChildByFieldName("object")
	case "scoped_call_expression":
		receiver = call.ChildByFieldName("scope")
	}
	name := call.ChildByFieldName("name")
	if receiver == nil || name == nil || name.Kind() != "name" {
		return nil
	}
	switch strings.ToLower(v.getContent(receiver)) {
	case "$this", "self", "static":
		return v.methodNamed(class, v.getContent(name))
	}
	return nil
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
		if name := v.parameterVarName(param); param.Kind() == "simple_parameter" && value != nil && !v.changesLocal(method, name) && v.isInitialValue(class, value) {
			initial[name] = true
		}
	}
	return initial
}

// changesLocal reports a local that a method writes in any way: an entry ($items[] = $x), a reference,
// or a by-reference argument of a PHP function.
func (v *PHPVisitor) changesLocal(method *sitter.Node, name string) bool {
	changed := false
	walkSameScope(method.ChildByFieldName("body"), func(n *sitter.Node) {
		for _, target := range v.writtenTargets(n) {
			changed = changed || v.writtenRoot(target) == name
		}
		if n.Kind() == "reference_assignment_expression" {
			changed = changed || v.writtenRoot(n.ChildByFieldName("right")) == name
		}
	})
	return changed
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
