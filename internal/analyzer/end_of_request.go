package analyzer

import (
	"regexp"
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

// scanEndOfRequestClears records the properties an end-of-request listener of the class empties on
// every path it takes for a main request: `$this->nonce = null` written at the top level of
// onKernelResponse(), after at most a `if (!$event->isMainRequest()) { return; }` guard and early
// returns that empty the same properties first. The writes that fill them elsewhere in the class
// last for one request in HTTP, but not in a Messenger or console worker, which never dispatches
// these events: logMutation still reports them, as warnings that say so.
func (v *PHPVisitor) scanEndOfRequestClears(classNode *sitter.Node) {
	v.endOfRequestCleared = make(map[string]string)
	body := v.getClassBody(classNode)
	if body == nil {
		return
	}
	for i := uint(0); i < body.NamedChildCount(); i++ {
		method := body.NamedChild(i)
		if method.Kind() != "method_declaration" || !v.isEndOfRequestListener(method) {
			continue
		}
		name := method.ChildByFieldName("name")
		block := method.ChildByFieldName("body")
		if name == nil || block == nil {
			continue
		}
		for prop := range v.clearedOnEveryPath(block) {
			if _, seen := v.endOfRequestCleared[prop]; !seen {
				v.endOfRequestCleared[prop] = v.getContent(name)
			}
		}
	}
}

// clearedOnEveryPath returns the properties a block empties at its top level on every path out of
// it. An `if` that returns adds a path: only the properties its own top-level statements empty
// before the return survive it, except for the main-request guard, which concerns sub-requests.
// Any other exit (a return or throw nested deeper, a loop, a try) ends the scan with what was
// cleared on every path so far.
func (v *PHPVisitor) clearedOnEveryPath(block *sitter.Node) map[string]bool {
	cleared := make(map[string]bool)
	var exits []map[string]bool
	finish := func() map[string]bool {
		for _, exit := range exits {
			for prop := range cleared {
				if !exit[prop] {
					delete(cleared, prop)
				}
			}
		}
		return cleared
	}
	for i := uint(0); i < block.NamedChildCount(); i++ {
		stmt := block.NamedChild(i)
		if props, ok := v.clearStatements(stmt); ok {
			for _, prop := range props {
				cleared[prop] = true
			}
			continue
		}
		if v.followResetCall(stmt, cleared) {
			continue
		}
		// A later write, even conditional or in a return, may fill it again
		v.forgetRefilled(stmt, cleared)
		v.forgetFilledByCalls(stmt, cleared)
		switch {
		case stmt.Kind() == "return_statement":
			return finish()
		case !hasExit(stmt):
			continue
		case stmt.Kind() == "if_statement" && v.resetDelegation.class == nil && v.isMainRequestGuard(stmt):
			continue
		case stmt.Kind() == "if_statement":
			exit, ok := v.earlyReturnClears(stmt)
			if !ok {
				return finish()
			}
			// That path also went through what was emptied before the if
			for prop := range cleared {
				exit[prop] = true
			}
			exits = append(exits, exit)
		default:
			return finish()
		}
	}
	return finish()
}

// clearStatements reports `$this->prop = null;` (or [] or ”, or self::/static::$prop) or
// `unset($this->prop);` as a statement, with each property's key as logMutation names it.
func (v *PHPVisitor) clearStatements(stmt *sitter.Node) ([]string, bool) {
	if stmt.Kind() == "unset_statement" {
		var props []string
		for i := uint(0); i < stmt.NamedChildCount(); i++ {
			target := stmt.NamedChild(i)
			if prop, ok := v.ownPropertyName(target); ok {
				props = append(props, prop)
				continue
			}
			if target.Kind() != "variable_name" {
				return nil, false
			}
		}
		return props, len(props) > 0
	}
	if stmt.Kind() != "expression_statement" || stmt.NamedChildCount() != 1 {
		return nil, false
	}
	assignment := stmt.NamedChild(0)
	if assignment.Kind() != "assignment_expression" {
		return nil, false
	}
	left, right := assignment.ChildByFieldName("left"), assignment.ChildByFieldName("right")
	if left == nil || right == nil || (!v.isClearedValue(right) && !v.isResetValue(right)) {
		return nil, false
	}
	switch {
	case v.isThisProperty(left):
		if prop, ok := v.ownPropertyName(left); ok {
			return []string{prop}, true
		}
	case v.isOwnStaticProperty(left):
		if name := left.ChildByFieldName("name"); name != nil {
			// logMutation's key keeps the $: static::$cache
			return []string{"static::" + v.getContent(name)}, true
		}
	}
	return nil, false
}

// ownPropertyName returns prop for a direct `$this->prop` access (excluding chained `$this->a->prop`
// and dynamic `$this->$prop`).
func (v *PHPVisitor) ownPropertyName(n *sitter.Node) (string, bool) {
	if !v.isThisProperty(n) {
		return "", false
	}
	name := n.ChildByFieldName("name")
	if name == nil || name.Kind() != "name" {
		return "", false
	}
	return v.getContent(name), true
}

// earlyReturnClears reads `if (...) { $this->a = null; return; }` with no else: the properties the
// path through it empties before it returns.
func (v *PHPVisitor) earlyReturnClears(stmt *sitter.Node) (map[string]bool, bool) {
	if stmt.ChildByFieldName("alternative") != nil {
		return nil, false
	}
	body := stmt.ChildByFieldName("body")
	if body == nil || body.Kind() != "compound_statement" || body.NamedChildCount() == 0 {
		return nil, false
	}
	last := body.NamedChild(body.NamedChildCount() - 1)
	if last.Kind() != "return_statement" {
		return nil, false
	}
	cleared := make(map[string]bool)
	for i := uint(0); i+1 < body.NamedChildCount(); i++ {
		stmt := body.NamedChild(i)
		if props, ok := v.clearStatements(stmt); ok {
			for _, prop := range props {
				cleared[prop] = true
			}
			continue
		}
		v.forgetRefilled(stmt, cleared)
		if hasExit(stmt) {
			return nil, false
		}
	}
	return cleared, true
}

// mainRequestGuard matches the condition of a guard that leaves sub-requests out.
var mainRequestGuard = regexp.MustCompile(`^\(!\$\w+->is(Main|Master)Request\(\)\)$`)

// isMainRequestGuard reports `if (!$event->isMainRequest()) { return; }` (or isMasterRequest()):
// a sub-request leaves the state to the main request's listener.
func (v *PHPVisitor) isMainRequestGuard(stmt *sitter.Node) bool {
	if stmt.ChildByFieldName("alternative") != nil {
		return false
	}
	condition := strings.Join(strings.Fields(v.getContent(stmt.ChildByFieldName("condition"))), "")
	if !mainRequestGuard.MatchString(condition) {
		return false
	}
	body := stmt.ChildByFieldName("body")
	if body == nil {
		return false
	}
	if body.Kind() == "compound_statement" {
		return body.NamedChildCount() == 1 && body.NamedChild(0).Kind() == "return_statement"
	}
	return body.Kind() == "return_statement"
}

// hasExit reports a return or a throw in a statement, outside the closures it defines.
func hasExit(n *sitter.Node) bool {
	switch n.Kind() {
	case "return_statement", "throw_expression", "throw_statement", "exit_statement":
		return true
	case "anonymous_function", "arrow_function":
		return false
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if hasExit(n.NamedChild(i)) {
			return true
		}
	}
	return false
}

// forgetRefilled removes from cleared the properties a statement writes anywhere in it (outside the
// closures it defines): an assignment, a compound assignment, ++/--, an append or a reference.
func (v *PHPVisitor) forgetRefilled(n *sitter.Node, cleared map[string]bool) {
	switch n.Kind() {
	case "anonymous_function", "arrow_function":
		return
	}
	v.forgetWrite(n, cleared)
	for i := uint(0); i < n.NamedChildCount(); i++ {
		v.forgetRefilled(n.NamedChild(i), cleared)
	}
}

// forgetWrite removes the properties that a node writes itself, its children left aside, or that it
// gives a reference to. unset() fills nothing.
func (v *PHPVisitor) forgetWrite(n *sitter.Node, cleared map[string]bool) {
	if n.Kind() == "unset_statement" {
		return
	}
	for _, target := range v.writtenTargets(n) {
		v.forgetTarget(target, cleared)
	}
	if n.Kind() == "reference_assignment_expression" {
		v.forgetTarget(n.ChildByFieldName("right"), cleared)
	}
}

// forgetTarget removes the property a write target reaches ($this->a, $this->a[$k], self::$b[...]).
func (v *PHPVisitor) forgetTarget(target *sitter.Node, cleared map[string]bool) {
	for target != nil && target.Kind() == "subscript_expression" {
		target = target.NamedChild(0)
	}
	if target == nil {
		return
	}
	if target.Kind() == "list_literal" {
		for _, t := range destructuringTargets(target) {
			v.forgetTarget(t, cleared)
		}
		return
	}
	if name := target.ChildByFieldName("name"); name != nil {
		switch {
		case v.isThisProperty(target):
			delete(cleared, v.getContent(name))
		case v.isOwnStaticProperty(target):
			delete(cleared, "static::"+v.getContent(name))
		}
	}
}
