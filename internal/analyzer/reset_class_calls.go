package analyzer

import (
	"slices"

	"github.com/igor-php/igor-php/pkg/symbol"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

// Calls that may change a dependency, made by a class the container resets (#186).

// resetClassCall is a call on a dependency that reset() could replace: the finding waits for the
// end of the class, once reset() has been read.
type resetClassCall struct {
	prop   string
	info   mutationInfo
	callee *symbol.CallRef
}

// calleeArgs are the properties of $this a call passes, by argument position.
type calleeArgs struct {
	callee *symbol.CallRef
	props  map[int]string
}

// isReadonlyDependency reports a property the class declares and that reset() cannot replace.
func (v *PHPVisitor) isReadonlyDependency(prop string) bool {
	return v.declaredProps[prop] && (v.readonlyProps[prop] || v.isReadonlyClass)
}

// judgesResetClassCall reports whether a call on a dependency of a resettable class is to be
// judged: made directly on a property the class declares, and not vouched for.
func (v *PHPVisitor) judgesResetClassCall(n *sitter.Node, prop, method string, isDirectProp bool) bool {
	switch {
	case !isDirectProp || !v.declaredProps[prop]:
		return false
	case v.workerSafeProps[prop]:
		v.markSourceCall(n, method, SourceExempt)
		return false
	case v.isWorkerSafeClass || v.isWorkerSafeMethod || v.isIgnoredLine(n):
		v.markSourceCall(n, method, SourceAccepted)
		return false
	}
	return true
}

// recordResetClassCall keeps a call for the end of the class. readable tells whether reading the
// called method can clear it.
func (v *PHPVisitor) recordResetClassCall(n *sitter.Node, prop, method string, readable bool) {
	row := n.StartPosition().Row
	call := resetClassCall{prop: prop, info: mutationInfo{
		method:     v.curMethod,
		line:       int(row) + 1,
		code:       v.lines[row],
		snippet:    v.getContent(n),
		astDetails: n.ToSexp(),
	}}
	if readable {
		call.callee = v.dependencyCallee(n, prop, method)
	}
	v.resetClassCalls = append(v.resetClassCalls, call)
}

// dependencyCallee names the method called on a dependency for the auditor to read, or returns nil
// when the class of the dependency is unknown.
func (v *PHPVisitor) dependencyCallee(n *sitter.Node, prop, method string) *symbol.CallRef {
	class := v.propertyClass(prop)
	if class == "" {
		return nil
	}
	shared, unknown := v.sharedArgPositions(n)
	callee := &symbol.CallRef{Class: class, Method: method, SharedArgs: shared, UnknownArgs: unknown}
	if v.isReset && len(shared) > 0 && !unknown {
		args, props := n.ChildByFieldName("arguments"), map[int]string{}
		for _, pos := range shared {
			// Not $this->holder->order, which clearing $this->order leaves as is
			if arg := lastNamedChild(args.NamedChild(uint(pos))); v.isThisProperty(arg) {
				props[pos] = v.getContent(arg.ChildByFieldName("name"))
			}
		}
		v.resetClassArgs = append(v.resetClassArgs, calleeArgs{callee, props})
	}
	return callee
}

// dropResetArguments takes the properties reset() clears on every path out of the shared arguments of
// the calls: what they hold lasts one request, so changing it leaks nothing.
func (v *PHPVisitor) dropResetArguments(cleared map[string]bool) {
	for _, a := range v.resetClassArgs {
		a.callee.SharedArgs = slices.DeleteFunc(a.callee.SharedArgs, func(pos int) bool {
			prop, ok := a.props[pos]
			return ok && cleared[prop]
		})
	}
}

// reportResetClassCalls reports each call on a dependency that reset() does not replace. The
// auditor drops those that change nothing and merges the others into one finding per property, the
// one of its assignments included.
func (v *PHPVisitor) reportResetClassCalls(fullName string) {
	for _, call := range v.resetClassCalls {
		if v.resetted[call.prop] {
			continue
		}
		f := v.notResetFinding(fullName, call.prop, call.info)
		f.Callee = call.callee
		v.findings = append(v.findings, f)
	}
}
