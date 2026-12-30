package analyzer

import (
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

// requestBoundTypes are the classes whose instances end with the request: PHP drops the entry of a
// \WeakMap with its key. Any other key may live as long as the worker (a service, a Doctrine metadata,
// an enum case), and its entry with it: \WeakMap alone proves nothing.
var requestBoundTypes = map[string]bool{
	`symfony\component\httpfoundation\request`:          true,
	`symfony\component\httpfoundation\response`:         true,
	`symfony\component\httpfoundation\jsonresponse`:     true,
	`symfony\component\httpfoundation\redirectresponse`: true,
	`symfony\component\httpfoundation\streamedresponse`: true,
	`illuminate\http\request`:                           true,
	`illuminate\http\response`:                          true,
	`illuminate\http\jsonresponse`:                      true,
	`illuminate\http\redirectresponse`:                  true,
	`psr\http\message\serverrequestinterface`:           true,
}

const kernelEventNamespace = `symfony\component\httpkernel\event\`

// isWeakMapWrite reports a write that a \WeakMap property forgets with the request: an entry whose key
// is a request, a response or a kernel event, or the map replaced by an empty one.
func (v *PHPVisitor) isWeakMapWrite(n, left, right *sitter.Node) bool {
	if v.inResetMethod() {
		return false // reset() owes the property a reset: see handleMutation
	}
	if v.isThisProperty(left) || v.isOwnStaticProperty(left) {
		return n.Kind() == "assignment_expression" && v.isWeakMapProperty(left) && v.isNewWeakMap(right)
	}
	key := v.requestBoundKey(left)
	return key != nil && !v.holdsKey(right, key)
}

// requestBoundKey returns the key of an entry of a \WeakMap property ($this->contexts[$request], or
// $this->contexts[$request]['host']) when its class ends with the request, nil otherwise.
func (v *PHPVisitor) requestBoundKey(entry *sitter.Node) *sitter.Node {
	for entry != nil && entry.Kind() == "subscript_expression" {
		base := entry.NamedChild(0)
		if base == nil || base.Kind() == "subscript_expression" {
			entry = base
			continue
		}
		if entry.NamedChildCount() != 2 || !v.isWeakMapProperty(base) {
			return nil
		}
		key := entry.NamedChild(1)
		class := strings.ToLower(strings.TrimPrefix(v.keyClass(key), `\`))
		if requestBoundTypes[class] || strings.HasPrefix(class, kernelEventNamespace) {
			return key
		}
		return nil
	}
	return nil
}

// keyClass returns the class of a key, or "" when it is not known for sure: a parameter by its
// declared type, a local by the only value it is given, a getter by its return type.
func (v *PHPVisitor) keyClass(n *sitter.Node) string {
	switch n.Kind() {
	case "variable_name":
		name := v.getContent(n)
		fn := enclosingFunction(n)
		if fn == nil || name == "$this" {
			return ""
		}
		writes := map[string][]uint{}
		v.recordAssigns(fn.ChildByFieldName("body"), writes)
		param := v.parameterNamed(fn, name)
		switch {
		case param != nil && len(writes[name]) == 0:
			if t := param.ChildByFieldName("type"); t != nil && param.Kind() != "variadic_parameter" {
				return v.typeClass(v.getContent(t))
			}
		case param == nil && len(writes[name]) == 1:
			return v.assignedClass(fn, name)
		}
		return ""
	case "member_call_expression", "nullsafe_member_call_expression":
		obj, method := n.ChildByFieldName("object"), n.ChildByFieldName("name")
		if v.engine == nil || obj == nil || method == nil || method.Kind() != "name" {
			return ""
		}
		class := v.resolveReceiverType(obj)
		if obj.Kind() == "variable_name" {
			class = v.keyClass(obj)
		}
		if class == "" {
			return ""
		}
		return v.engine.GetMethodReturnType(class, v.getContent(method))
	}
	return ""
}

// assignedClass returns the class of the value a function gives a local: $request = $event->getRequest().
func (v *PHPVisitor) assignedClass(fn *sitter.Node, local string) string {
	class := ""
	walkSameScope(fn.ChildByFieldName("body"), func(n *sitter.Node) {
		left, right := n.ChildByFieldName("left"), n.ChildByFieldName("right")
		if n.Kind() == "assignment_expression" && left != nil && right != nil && left.Kind() == "variable_name" &&
			v.getContent(left) == local && right.Kind() == "member_call_expression" && v.baseVariable(right) != local {
			class = v.keyClass(right)
		}
	})
	return class
}

// parameterNamed returns the parameter of a function with that name, nil if it has none.
func (v *PHPVisitor) parameterNamed(fn *sitter.Node, name string) *sitter.Node {
	params := fn.ChildByFieldName("parameters")
	for i := uint(0); params != nil && i < params.NamedChildCount(); i++ {
		if n := params.NamedChild(i).ChildByFieldName("name"); n != nil && v.getContent(n) == name {
			return params.NamedChild(i)
		}
	}
	return nil
}

func enclosingFunction(n *sitter.Node) *sitter.Node {
	for p := n.Parent(); p != nil; p = p.Parent() {
		switch p.Kind() {
		case "method_declaration", "function_definition", "anonymous_function", "arrow_function":
			return p
		}
	}
	return nil
}

func (v *PHPVisitor) isWeakMapProperty(n *sitter.Node) bool {
	if !v.isThisProperty(n) && !v.isOwnStaticProperty(n) {
		return false
	}
	name := n.ChildByFieldName("name")
	if name == nil {
		return false
	}
	return strings.EqualFold(v.propertyClass(strings.TrimPrefix(v.getContent(name), "$")), "WeakMap")
}

func (v *PHPVisitor) isNewWeakMap(n *sitter.Node) bool {
	return n != nil && n.Kind() == "object_creation_expression" && n.NamedChild(0) != nil &&
		strings.EqualFold(strings.TrimPrefix(v.resolveFQCN(v.getContent(n.NamedChild(0))), `\`), "WeakMap")
}

// holdsKey reports a value that may refer to the key of its entry: before PHP 8.3, the garbage
// collector never frees such an entry. Reading the map with that key is not a reference to it.
func (v *PHPVisitor) holdsKey(value, key *sitter.Node) bool {
	if value == nil {
		return false
	}
	if v.requestBoundKey(value) != nil {
		return false // $this->failures[$request]
	}
	if value.Kind() == "variable_name" {
		name := v.getContent(value)
		return name != "$this" && name == v.baseVariable(key)
	}
	if value.Kind() == key.Kind() && compactCode(v.getContent(value)) == compactCode(v.getContent(key)) {
		return true
	}
	for i := uint(0); i < value.NamedChildCount(); i++ {
		if v.holdsKey(value.NamedChild(i), key) {
			return true
		}
	}
	return false
}

// baseVariable returns the variable an expression starts from: $event for $event->getRequest().
func (v *PHPVisitor) baseVariable(n *sitter.Node) string {
	for n != nil && n.Kind() != "variable_name" {
		n = n.NamedChild(0)
	}
	if n == nil {
		return ""
	}
	return v.getContent(n)
}
