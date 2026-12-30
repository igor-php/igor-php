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

// inConstructorHelper reports whether the current method is one of them.
func (v *PHPVisitor) inConstructorHelper() bool {
	return v.constructorOnly[strings.ToLower(v.curMethod)]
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
		delete(c.methods, text[strings.LastIndex(text, ":")+1:])
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		c.walk(n.NamedChild(i), inConstructor)
	}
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
