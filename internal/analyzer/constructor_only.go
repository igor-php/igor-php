package analyzer

import (
	"maps"
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

// scanConstructorOnlyMethods returns the private methods, in lower case, that nothing but the
// constructor calls: what they write is written once, when the service is built, as in the constructor.
// A name that something else may call keeps its findings: another method, a closure, another object of
// the class (a clone), a callable written as a string or as $this->init(...).
func (v *PHPVisitor) scanConstructorOnlyMethods(class *sitter.Node) map[string]bool {
	body := v.getClassBody(class)
	if body == nil || class.Kind() != "class_declaration" {
		return nil
	}
	methods := map[string]bool{}
	for i := uint(0); i < body.NamedChildCount(); i++ {
		member := body.NamedChild(i)
		if member.Kind() == "use_declaration" {
			// The methods of a trait may call the private methods of the class
			return nil
		}
		if name := member.ChildByFieldName("name"); member.Kind() == "method_declaration" && name != nil && v.isPrivateMember(member) {
			methods[strings.ToLower(v.getContent(name))] = false
		}
	}
	delete(methods, "__construct")
	if len(methods) == 0 {
		return nil
	}

	calls := constructorCalls{v: v, methods: methods}
	calls.walk(body, false)
	if calls.dynamic {
		return nil
	}
	maps.DeleteFunc(methods, func(_ string, called bool) bool { return !called })
	return methods
}

// constructorCalls reads the calls of a class. methods holds the private methods nothing but the
// constructor was seen to call, true once it did; dynamic is set by a call whose name is computed.
type constructorCalls struct {
	v       *PHPVisitor
	methods map[string]bool
	dynamic bool
}

func (c *constructorCalls) walk(n *sitter.Node, inConstructor bool) {
	switch n.Kind() {
	case "method_declaration":
		name := n.ChildByFieldName("name")
		inConstructor = name != nil && strings.EqualFold(c.v.getContent(name), "__construct")
	case "anonymous_function", "arrow_function", "anonymous_class":
		inConstructor = false
	case "member_call_expression", "nullsafe_member_call_expression", "scoped_call_expression":
		c.readCall(n, inConstructor)
	case "string", "encapsed_string":
		// [$this, 'init'], 'self::init'
		text := strings.ToLower(unquote(c.v.getContent(n)))
		method := text[strings.LastIndex(text, ":")+1:]
		delete(c.methods, method)
		// 'self::'.$method, "self::$method"
		c.dynamic = c.dynamic || strings.Contains(text, "::") && (method == "" || strings.Contains(method, "$"))
	case "array_creation_expression":
		c.dynamic = c.dynamic || c.isComputedCallable(n)
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		c.walk(n.NamedChild(i), inConstructor)
	}
}

// isComputedCallable reports [$this, $method], or [self::class, 'in'.'it']: a callable, or what may be
// one, whose method is not written as a plain string. The object may be a variable: $self = $this.
func (c *constructorCalls) isComputedCallable(array *sitter.Node) bool {
	var values []*sitter.Node
	for i := uint(0); i < array.NamedChildCount(); i++ {
		element := array.NamedChild(i)
		if element.Kind() == "comment" {
			continue
		}
		if element.NamedChildCount() != 1 {
			return false // a key
		}
		values = append(values, unwrapParens(element.NamedChild(0)))
	}
	if len(values) != 2 || values[0] == nil || values[1] == nil || isLiteral(values[1]) {
		return false
	}
	switch values[0].Kind() {
	case "variable_name", "clone_expression", "object_creation_expression", "class_constant_access_expression":
		return true
	}
	return false
}

func (c *constructorCalls) readCall(call *sitter.Node, inConstructor bool) {
	name := call.ChildByFieldName("name")
	if name == nil || name.Kind() != "name" {
		c.dynamic = true
		return
	}
	method := strings.ToLower(c.v.getContent(name))
	if _, private := c.methods[method]; !private {
		return
	}
	obj := call.ChildByFieldName("object")
	if inConstructor && obj != nil && c.v.getContent(obj) == "$this" && !hasVariadicPlaceholder(call) {
		c.methods[method] = true
		return
	}
	delete(c.methods, method)
}

func (v *PHPVisitor) isPrivateMember(member *sitter.Node) bool {
	for i := uint(0); i < member.NamedChildCount(); i++ {
		if c := member.NamedChild(i); c.Kind() == "visibility_modifier" {
			return strings.EqualFold(v.getContent(c), "private")
		}
	}
	return false
}
