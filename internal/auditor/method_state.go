package auditor

import (
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/igor-php/igor-php/internal/analyzer"
	"github.com/igor-php/igor-php/pkg/symbol"
)

// maxStateNodes bounds the methods followed to decide one call: past it the call counts as a mutation.
const maxStateNodes = 200

// RecordClassShape stores what resolving a call on className needs: whether it is abstract and uses traits.
func (a *Auditor) RecordClassShape(className string, shape analyzer.ClassShape) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.classShapes == nil {
		a.classShapes = make(map[string]analyzer.ClassShape)
	}
	a.classShapes[normalizeClassName(className)] = shape
}

// RecordInterface stores an audited interface and the interfaces it extends.
func (a *Auditor) RecordInterface(name string, extends []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.interfaceParents == nil {
		a.interfaceParents = make(map[string][]string)
	}
	parents := make([]string, len(extends))
	for i, parent := range extends {
		parents[i] = normalizeClassName(parent)
	}
	a.interfaceParents[normalizeClassName(name)] = parents
}

// RecordMethodState stores the state summary of a method declared with a body on className.
func (a *Auditor) RecordMethodState(className, methodName string, state analyzer.MethodState) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.methodStates == nil {
		a.methodStates = make(map[string]map[string]analyzer.MethodState)
	}
	key := normalizeClassName(className)
	if a.methodStates[key] == nil {
		a.methodStates[key] = make(map[string]analyzer.MethodState)
	}
	a.methodStates[key][strings.ToLower(methodName)] = state
}

// unreadDependencyHint replaces the advice of a dependency mutation finding when the called method
// could not be read (a class igor does not audit, an interface or abstract class with no audited
// implementation or with one that could not be read, a trait or magic method): its name is all
// the finding rests on.
const unreadDependencyHint = "Igor could not read %s and goes by its name. If the method keeps nothing in the object (it only writes to a database, a cache or an API), add the finding to the baseline; if it changes the object, avoid the call at runtime or reset that state between requests."

// overriddenDependencyHint replaces it when the method was read but a subclass that may override
// it could not be.
const overriddenDependencyHint = "A subclass igor could not read may override %s and be the class injected here, so igor goes by the name of the method. If no override keeps anything in the object, add the finding to the baseline; if one changes the object, avoid the call at runtime or reset that state between requests."

// callVerdict is what reading the method a dependency mutation finding calls says of the finding.
type callVerdict uint8

const (
	// callSettled: the method changes nothing, or what it changes is dealt with where it happens.
	callSettled callVerdict = iota
	// callUnread: the method could not be read.
	callUnread
	// callOverridden: the method was read, but a subclass that may override it could not be.
	callOverridden
	// callChanges: the method makes a change that nothing reports where it happens.
	callChanges
)

// boundClass is the class behind the type hint of a dependency.
type boundClass struct {
	class string
	// exact is set when the container names the very class of the injected service
	exact bool
}

// RecordSourceMarks stores what the rules made of the state changes of className, where they happen.
func (a *Auditor) RecordSourceMarks(className string, marks analyzer.SourceMarks) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.sourceMarks == nil {
		a.sourceMarks = make(map[string]analyzer.SourceMarks)
	}
	a.sourceMarks[normalizeClassName(className)] = marks
}

// ResolveDependencyMutations reads the method each dependency mutation finding calls, in the
// audited sources: on the class the container injects, or on every audited class of the declared
// type. The finding is removed when the method changes nothing, and when each change it makes is
// dealt with in the class making it: reported there, or left alone on purpose (#[WorkerSafe], a
// reset, a lazy initialization). It becomes a warning when one of those classes cannot be read (a
// class igor does not audit, an interface nothing audited implements, a trait or magic method),
// and stays an error for a change nothing reports where it happens. It reports whether it changed
// anything.
func (a *Auditor) ResolveDependencyMutations(results []symbol.AuditStatus) bool {
	bound := a.bindDependencies(results)
	a.mu.Lock()
	defer a.mu.Unlock()

	sources := a.reportedSources(results)
	changed := false
	for i := range results {
		kept := results[i].Findings[:0]
		// A fluent chain ($this->context->setHost()->setPort()) is one statement: once the calls
		// that change nothing are dropped, its links are reported once, as its worst link
		chains := make(map[string]int)
		for _, f := range results[i].Findings {
			if f.Callee != nil {
				hint := ""
				switch a.readCall(f.Callee, bound[bindingOf(f)], sources) {
				case callSettled:
					changed = true
					continue
				case callUnread:
					hint = unreadDependencyHint
				case callOverridden:
					hint = overriddenDependencyHint
				}
				if hint != "" {
					changed = changed || f.Severity != "WARNING"
					f.Severity = "WARNING"
					f.Remediation = fmt.Sprintf(hint, normalizeClassName(f.Callee.Class)+"::"+f.Callee.Method+"()")
				}
			}
			if f.Rule == symbol.RuleSingletonMutation {
				key := f.ContextClass + "::" + f.ContextMethod + ":" + strconv.Itoa(f.Line) + ":" + f.Message
				if at, linked := chains[key]; linked {
					if kept[at].Severity != "ERROR" && f.Severity == "ERROR" {
						kept[at] = f
					}
					continue
				}
				chains[key] = len(kept)
			}
			kept = append(kept, f)
		}
		results[i].Findings = kept
	}
	return changed
}

// dependencyBinding names a dependency: the type its property declares, in the class holding it.
type dependencyBinding struct {
	typeName, from string
}

func bindingOf(f symbol.Finding) dependencyBinding {
	return dependencyBinding{normalizeClassName(f.Callee.Class), normalizeClassName(f.ContextClass)}
}

// bindDependencies asks the container which class each dependency mutation finding calls into.
// It runs before the findings are resolved: reading the container takes the lock they hold.
func (a *Auditor) bindDependencies(results []symbol.AuditStatus) map[dependencyBinding]boundClass {
	bound := map[dependencyBinding]boundClass{}
	for _, r := range results {
		for _, f := range r.Findings {
			if f.Callee == nil {
				continue
			}
			key := bindingOf(f)
			if _, done := bound[key]; !done {
				class, exact := a.concreteClassFor(key.typeName, key.from)
				bound[key] = boundClass{class: normalizeClassName(class), exact: exact}
			}
		}
	}
	return bound
}

// reportedSources gives the source marks of the classes whose findings the report shows. A file
// whose services only run outside a request has its findings folded away: what is settled there
// would go unseen, so a call into it keeps its own finding.
func (a *Auditor) reportedSources(results []symbol.AuditStatus) map[string]analyzer.SourceMarks {
	folded := map[string]bool{}
	for _, r := range results {
		if r.OutOfRequest != "" {
			folded[filepath.Clean(r.FilePath)] = true
		}
	}
	if len(folded) == 0 {
		return a.sourceMarks
	}
	shown := make(map[string]analyzer.SourceMarks, len(a.sourceMarks))
	for class, marks := range a.sourceMarks {
		path := a.classFiles[strings.ToLower(class)]
		if path == "" || !folded[filepath.Clean(a.Config.NormalizePath(path))] {
			shown[class] = marks
		}
	}
	return shown
}

// stateNode is a method to look up: method resolved on start's parent chain, with $this bound to
// receiver. shared lists the argument positions holding state that persists ("*" for any): a
// change to one of those parameters counts as a mutation.
type stateNode struct {
	receiver, start, method string
	shared                  string
	// name is the method as the call spells it: whether it reads as a mutator (removeElement)
	// depends on its case
	name string
	// argsOnly is set below a call on a dependency the rules settled where it is made: what the
	// called object keeps is that call's business, only the arguments handed down still matter
	argsOnly bool
	// exact is set when the receiver is an object of that very class: its subclasses are read
	// on their own
	exact bool
}

// sharedArgs is the set of argument positions of a call that hold persistent state.
type sharedArgs struct {
	all       bool
	positions map[int]bool
}

func (s sharedArgs) key() string {
	if s.all {
		return "*"
	}
	keys := make([]int, 0, len(s.positions))
	for p := range s.positions {
		keys = append(keys, p)
	}
	sort.Ints(keys)
	parts := make([]string, len(keys))
	for i, p := range keys {
		parts[i] = strconv.Itoa(p)
	}
	return strings.Join(parts, ",")
}

func parseShared(key string) sharedArgs {
	s := sharedArgs{all: key == "*", positions: map[int]bool{}}
	if s.all || key == "" {
		return s
	}
	for _, part := range strings.Split(key, ",") {
		if p, err := strconv.Atoi(part); err == nil {
			s.positions[p] = true
		}
	}
	return s
}

// hits reports whether the method changes a parameter that receives persistent state.
func (s sharedArgs) hits(state analyzer.MethodState) bool {
	if !state.MutatesArgs {
		return false
	}
	if s.all {
		return true
	}
	for _, param := range state.MutatedParams {
		if s.positions[param] {
			return true
		}
		if state.VariadicFrom >= 0 && param == state.VariadicFrom {
			for p := range s.positions {
				if p >= param {
					return true
				}
			}
		}
	}
	return false
}

// none reports that no argument of the call holds persistent state.
func (s sharedArgs) none() bool {
	return !s.all && len(s.positions) == 0
}

// through gives the shared positions of a call made by the method: the arguments holding its own
// state, unless ownSettled says that state is someone else's to report, and those passing on a
// parameter that received persistent state.
func (s sharedArgs) through(args analyzer.CallArgs, ownSettled bool) sharedArgs {
	out := sharedArgs{positions: map[int]bool{}}
	if !ownSettled {
		for _, p := range args.Shared {
			out.positions[p] = true
		}
	}
	for pos, params := range args.Params {
		for _, param := range params {
			if s.all || s.positions[param] {
				out.positions[pos] = true
			}
		}
	}
	if args.Unknown && (s.all || len(s.positions) > 0 || len(out.positions) > 0) {
		out.all = true
	}
	return out
}

// readCall follows what calling the method on an instance of its class can change, through the
// calls on $this, parent:: and on its own dependencies. A change to the object or to global state
// counts unless the class making it deals with it on that line; a change to an argument counts
// when the caller passed its own state there (SharedArgs, or any position with UnknownArgs).
//
// The object is the class the container injects when it names one. Otherwise it may be any audited
// class of the declared type: each one is read, and the worst answer is kept.
func (a *Auditor) readCall(callee *symbol.CallRef, bound boundClass, sources map[string]analyzer.SourceMarks) callVerdict {
	receivers := a.receivers(bound)
	if len(receivers) == 0 {
		return callUnread
	}
	verdict := callSettled
	for _, receiver := range receivers {
		switch a.readOn(receiver, callee, sources) {
		case callChanges:
			return callChanges
		case callUnread:
			if receiver == bound.class || a.classShapes[bound.class].Abstract || a.interfaceNames[bound.class] {
				verdict = callUnread
			} else if verdict == callSettled {
				// The declared class was read: a subclass is what igor cannot answer for
				verdict = callOverridden
			}
		}
	}
	return verdict
}

// receivers lists the audited classes the object behind a dependency may be: the class the
// container names, or the declared class and every audited class extending or implementing it.
// It is empty when none of them can be told: no class the container can name, a class igor does
// not audit, or one that may not be an interface.
func (a *Auditor) receivers(bound boundClass) []string {
	shape, audited := a.classShapes[bound.class]
	concrete := audited && !shape.Abstract
	if bound.exact {
		if concrete {
			return []string{bound.class}
		}
		return nil
	}
	below := a.concreteSubtypes(bound.class)
	switch {
	case concrete:
		return append([]string{bound.class}, below...)
	case audited || a.interfaceNames[bound.class]:
		return below
	}
	return nil
}

// concreteSubtypes lists the audited classes that can be instantiated among those extending or
// implementing class, however far below it.
func (a *Auditor) concreteSubtypes(class string) []string {
	if a.subtypes == nil {
		a.subtypes = make(map[string][]string)
		a.interfaceNames = make(map[string]bool)
		for child, parent := range a.classParents {
			a.subtypes[parent] = append(a.subtypes[parent], child)
		}
		for child, shape := range a.classShapes {
			for _, iface := range shape.Interfaces {
				iface = normalizeClassName(iface)
				a.subtypes[iface] = append(a.subtypes[iface], child)
				a.interfaceNames[iface] = true
			}
		}
		for child, parents := range a.interfaceParents {
			a.interfaceNames[child] = true
			for _, parent := range parents {
				a.subtypes[parent] = append(a.subtypes[parent], child)
				a.interfaceNames[parent] = true
			}
		}
	}
	var found []string
	visited := map[string]bool{class: true}
	stack := append([]string(nil), a.subtypes[class]...)
	for len(stack) > 0 {
		c := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if visited[c] {
			continue
		}
		visited[c] = true
		if shape, audited := a.classShapes[c]; audited && !shape.Abstract {
			found = append(found, c)
		}
		stack = append(stack, a.subtypes[c]...)
	}
	sort.Strings(found)
	return found
}

// readOn reads the call on an object of exactly the class receiver.
func (a *Auditor) readOn(receiver string, callee *symbol.CallRef, sources map[string]analyzer.SourceMarks) callVerdict {
	root := sharedArgs{all: callee.UnknownArgs, positions: map[int]bool{}}
	for _, p := range callee.SharedArgs {
		root.positions[p] = true
	}
	called := stateNode{receiver: receiver, start: receiver, method: strings.ToLower(callee.Method), shared: root.key(), name: callee.Method, exact: true}
	queue := []stateNode{called}
	seen := map[stateNode]bool{called: true}
	push := func(n stateNode) {
		if !seen[n] {
			seen[n] = true
			queue = append(queue, n)
		}
	}

	for len(queue) > 0 {
		if len(seen) > maxStateNodes {
			return callChanges
		}
		node := queue[0]
		queue = queue[1:]
		shared := parseShared(node.shared)
		// Only the called method itself may go unread. Further down, igor read a method that
		// leads where it cannot follow: that is something it found, not a name it goes by
		unread := callChanges
		if node == called {
			unread = callUnread
		}

		if shape, ok := a.classShapes[node.receiver]; !ok || shape.Abstract {
			// An unaudited class, an interface or an abstract class: the instance may be a class
			// whose method does something else
			return unread
		}
		if !node.exact && a.overriddenBelow(node.receiver, node.method) {
			return callChanges
		}
		declaring, state, ok, stoppedAt := a.resolveMethodState(node.start, node.method)
		if !ok && stoppedAt != "" && a.IsSafeNamespace(stoppedAt) && !analyzer.IsMutatorName(node.name) {
			// $this->getEntityManager(), inherited from a Doctrine repository igor does not audit.
			// An inherited add() (class Cart extends ArrayCollection) still counts: its name decides
			continue
		}
		if !ok {
			return unread
		}
		marks := sources[declaring]
		if shared.hits(state) || (!node.argsOnly && !settled(marks, state)) {
			return callChanges
		}
		if !a.pushCalls(node, declaring, state, shared, marks, push) {
			return callChanges
		}
	}
	return callSettled
}

// settled reports whether each change the method makes to its object or to global state is dealt
// with where it is made: reported there, or left alone on purpose. Marks of another reading of
// the file (a class declared twice) settle nothing.
func settled(marks analyzer.SourceMarks, state analyzer.MethodState) bool {
	if !state.Mutates {
		return true
	}
	if len(state.Changes) == 0 || marks.Pass != state.Pass {
		return false
	}
	for _, at := range state.Changes {
		if marks.Writes[at] == 0 {
			return false
		}
	}
	return true
}

// pushCalls queues the calls a method makes. It reports false when one of them cannot be followed
// and its name suggests a change. marks are those of the class declaring the method.
func (a *Auditor) pushCalls(node stateNode, declaring string, state analyzer.MethodState, shared sharedArgs, marks analyzer.SourceMarks, push func(stateNode)) bool {
	for _, c := range state.SelfCalls {
		args := shared.through(c.Args, node.argsOnly)
		if node.argsOnly && args.none() {
			continue
		}
		start := node.receiver
		if c.Self {
			// self::touch() runs the method as seen from the class declaring the caller
			start = declaring
		}
		push(stateNode{node.receiver, start, strings.ToLower(c.Method), args.key(), c.Method, node.argsOnly, node.exact})
	}
	for _, c := range state.ParentCalls {
		args := shared.through(c.Args, node.argsOnly)
		if node.argsOnly && args.none() {
			continue
		}
		parent := a.classParents[declaring]
		if parent == "" {
			return false
		}
		push(stateNode{node.receiver, parent, strings.ToLower(c.Method), args.key(), c.Method, node.argsOnly, node.exact})
	}
	for _, dep := range state.DepCalls {
		c := normalizeClassName(dep.Class)
		if c != "" && a.IsSafeNamespace(c) && !analyzer.IsPersistentFrameworkDepCall(c, dep.Method) {
			// $this->connection->insert(): the injected dependency rule does not report a call on
			// a class of a safe namespace, so it does not count one level down either
			continue
		}
		// A call carrying a finding of the injected dependency rule, reported or silenced, answers
		// for what the called method does: only the state handed down through it still matters.
		// A call the rule leaves alone (a resettable dependency) has no finding to do so: the
		// method is read in full
		var mark analyzer.SourceMark
		if marks.Pass == state.Pass {
			mark = marks.Calls[analyzer.SourceCall{Start: dep.Start, Method: strings.ToLower(dep.Method)}]
		}
		argsOnly := node.argsOnly || mark >= analyzer.SourceAccepted
		args := shared.through(dep.Args, argsOnly)
		if argsOnly && args.none() {
			continue
		}
		if _, audited := a.classShapes[c]; c == "" || !audited {
			// Not readable: trust the method name
			if dep.Mutator {
				return false
			}
			continue
		}
		push(stateNode{c, c, strings.ToLower(dep.Method), args.key(), dep.Method, argsOnly, false})
	}
	return true
}

// overriddenBelow reports whether an audited subclass of class declares method, or uses a trait
// that may.
func (a *Auditor) overriddenBelow(class, method string) bool {
	if a.subclasses == nil {
		a.subclasses = make(map[string][]string)
		for child, parent := range a.classParents {
			a.subclasses[parent] = append(a.subclasses[parent], child)
		}
	}
	visited := map[string]bool{class: true}
	stack := append([]string(nil), a.subclasses[class]...)
	for len(stack) > 0 {
		c := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if visited[c] {
			continue
		}
		visited[c] = true
		if _, ok := a.methodStates[c][method]; ok || a.classShapes[c].UsesTraits {
			return true
		}
		stack = append(stack, a.subclasses[c]...)
	}
	return false
}

// resolveMethodState finds the declaration of method on class or its parents. It gives up on a
// class it has not audited and on a class using traits before the declaration is found, since a
// trait method would take precedence over the parent's. stoppedAt names the class it has not
// audited, when that is why it gave up and no audited class on the way declares __call(): a call
// it does not find may then be one of the application's own magic methods.
func (a *Auditor) resolveMethodState(class, method string) (declaring string, state analyzer.MethodState, ok bool, stoppedAt string) {
	visited := map[string]bool{}
	magic := false
	for class != "" && !visited[class] {
		visited[class] = true
		shape, audited := a.classShapes[class]
		if !audited {
			if magic {
				// An inherited method wins over __call(), but this one may not exist up there
				return "", analyzer.MethodState{}, false, ""
			}
			return "", analyzer.MethodState{}, false, class
		}
		if state, found := a.methodStates[class][method]; found {
			return class, state, true, ""
		}
		if shape.UsesTraits {
			return "", analyzer.MethodState{}, false, ""
		}
		if _, declared := a.methodStates[class]["__call"]; declared {
			magic = true
		}
		class = a.classParents[class]
	}
	return "", analyzer.MethodState{}, false, ""
}
