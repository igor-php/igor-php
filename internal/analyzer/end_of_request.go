package analyzer

import (
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

// endOfRequestEvents are the events the Symfony kernel dispatches once a request is handled: a
// listener of one of them runs at the end of every request.
var endOfRequestEvents = map[string]bool{
	`Symfony\Component\HttpKernel\Event\ResponseEvent`:      true,
	`Symfony\Component\HttpKernel\Event\FinishRequestEvent`: true,
	`Symfony\Component\HttpKernel\Event\TerminateEvent`:     true,
}

// isEndOfRequestListener reports a method whose first parameter is one of endOfRequestEvents: only
// the kernel dispatches these events, so the method is a kernel.response, kernel.finish_request or
// kernel.terminate listener, whether it is registered by a subscriber, a tag or an attribute.
func (v *PHPVisitor) isEndOfRequestListener(method *sitter.Node) bool {
	params := method.ChildByFieldName("parameters")
	if params == nil {
		return false
	}
	if params.NamedChildCount() == 0 || v.namespaceCount() > 1 {
		// With several namespaces in the file, the imports resolveFQCN reads may be another
		// namespace's
		return false
	}
	param := params.NamedChild(0)
	if param.Kind() != "simple_parameter" || param.ChildByFieldName("default_value") != nil {
		// The event is the first parameter: a promoted or variadic one is not an event, and
		// one with a default (ResponseEvent $event = null) lets the method be called without it
		return false
	}
	typeNode := param.ChildByFieldName("type")
	if typeNode == nil || typeNode.Kind() != "named_type" {
		// No type, a union (ResponseEvent|Foo) or a nullable type: the method may be called
		// with something else
		return false
	}
	return endOfRequestEvents[v.resolveFQCN(v.getContent(typeNode))]
}

// isEndOfRequestClear reports a property emptied by an end-of-request listener (#110 corpus triage):
// `$this->nonce = null` in onKernelResponse(ResponseEvent $event) is what drops the request's data
// before the next one, as nelmio's ContentSecurityPolicyListener and scheb's
// TwoFactorProviderPreparationListener do. Only null, [] and ” count: false or 0 can switch a
// feature off for the next requests, and any other value can carry data. The writes that store the
// request's data elsewhere in the class stay reported.
func (v *PHPVisitor) isEndOfRequestClear(n, left, right *sitter.Node) bool {
	if !v.inEndOfRequestListener || n.Kind() != "assignment_expression" {
		return false
	}
	if !v.isThisProperty(left) && !v.isOwnStaticProperty(left) {
		return false
	}
	return v.isClearedValue(right)
}

// isClearedValue reports null, [] (or array()) and ”: the values that hold nothing.
func (v *PHPVisitor) isClearedValue(n *sitter.Node) bool {
	if !v.isEmptyValue(n) {
		return false
	}
	switch n.Kind() {
	case "boolean", "integer", "float":
		return false
	}
	return true
}

// namespaceCount counts the namespace declarations of the file.
func (v *PHPVisitor) namespaceCount() int {
	count := 0
	for _, line := range v.lines {
		if strings.HasPrefix(strings.TrimSpace(line), "namespace ") {
			count++
		}
	}
	return count
}

// leaveListenerForCallback clears the listener flag in a closure or an arrow function: a callback
// built in a listener may run later, in another request. walk restores the flag after the node.
func (v *PHPVisitor) leaveListenerForCallback(nodeType string) {
	if nodeType == "anonymous_function" || nodeType == "arrow_function" {
		v.inEndOfRequestListener = false
	}
}
