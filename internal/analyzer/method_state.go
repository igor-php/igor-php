package analyzer

import (
	"slices"
	"sort"
	"strings"

	"github.com/igor-php/igor-php/pkg/symbol"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

// MethodCallRef names a method called on another object, by the class its
// receiver is typed with. Class is empty when that type is unknown.
type MethodCallRef struct {
	Class string
	// Property names the property of $this the call is made on, so a trait method can resolve a
	// property declared by the class using it.
	Property string
	Method   string
	// Mutator is true when the method name suggests a change: it decides for a class that was not audited.
	Mutator bool
	// Self is true for a self:: call.
	Self bool
	// Args says what the call passes: a callee that changes its arguments changes the object's
	// own state when it is given some ($this->index).
	Args CallArgs
	// Start is the byte offset the call starts at, in the file declaring the calling method.
	Start int
}

// CallArgs describes the arguments of a call by position.
type CallArgs struct {
	// Shared lists the positions of arguments holding the caller's own state.
	Shared []int
	// Params gives, for each position, the indexes of the caller's parameters the argument holds:
	// passed as is, reached from there ($holder->index) or wrapped in an array ([$item]).
	Params [][]int
	// Unknown is true when positions cannot be trusted (named or spread arguments).
	Unknown bool
}

// MethodState summarizes whether a method body can change the state of its own
// object or global state. It lets the auditor tell a setter of a stateless service
// (one that only writes to the database) from a real runtime mutation.
type MethodState struct {
	// Mutates is true when the body writes a property of $this, a static property,
	// a global or a static variable, or does something the summary cannot follow.
	Mutates bool
	// Changes locates what makes Mutates true: the byte offset each written target starts at, or
	// each call the summary cannot follow. The auditor checks each against what the rules made of
	// that very write in the class itself.
	Changes []int
	// Pass identifies the reading of the file the offsets come from: they only compare with the
	// marks of the same one.
	Pass uint64
	// MutatesArgs is true when the body changes an object passed as an argument (a mutating call
	// or a property write on a parameter). It matters when the caller passes its own shared state;
	// a parameter handed on to a method the auditor reads is followed through CallArgs.
	MutatesArgs bool
	// MutatedParams are the indexes of the parameters the body changes.
	MutatedParams []int
	// VariadicFrom is the index of a variadic parameter, or -1: it receives every later argument.
	VariadicFrom int
	// WorkerSafe is true for a method marked #[WorkerSafe], or whose class is: its author vouches
	// for what it does to its object, not for what it does to the arguments.
	WorkerSafe bool
	// InheritsManager is true for a method of a trait that takes $this->getEntityManager(), which
	// the trait does not declare, for the one of a Doctrine repository: the auditor checks it on
	// the class using the trait.
	InheritsManager bool
	// SelfCalls are the methods called on $this, self:: or static:: (Class is empty; Self marks
	// self::, which resolves from the class declaring the method, not from the instance).
	SelfCalls []MethodCallRef
	// ParentCalls are the methods called through parent:: (Class is empty).
	ParentCalls []MethodCallRef
	// DepCalls are the methods called on a property of $this.
	DepCalls []MethodCallRef
}

// SourceMark is what the rules made of a state change, in the class making it.
type SourceMark uint8

const (
	// SourceExempt marks a change the rules saw and left unreported for what the code does: a
	// reset, a lazy initialization, a balanced restore, a resettable dependency.
	SourceExempt SourceMark = iota + 1
	// SourceAccepted marks a finding the developer silenced: #[WorkerSafe] or @igor-ignore.
	SourceAccepted
	// SourceReported marks a change that carries a finding.
	SourceReported
)

// SourceCall is a call on a dependency: the byte offset it starts at and the method, in lower case.
type SourceCall struct {
	Start  int
	Method string
}

// SourceMarks is what the rules made of the state changes of a class, where they happen.
type SourceMarks struct {
	// Pass identifies the reading of the file the offsets come from.
	Pass uint64
	// Writes holds the changes the rules reported or left alone on purpose, by the byte offset
	// the written target, or the call, starts at: a mark answers for that change alone.
	Writes map[int]SourceMark
	// Calls holds the calls on a dependency the injected dependency rule settled.
	Calls map[SourceCall]SourceMark
}

// TraitMethod names a method of a trait, or of any trait the class uses when Trait is "".
type TraitMethod struct {
	Trait, Method string
}

// ClassShape is what the auditor needs to know about a class or trait to resolve a call on it.
type ClassShape struct {
	Abstract bool
	Trait    bool
	// Interfaces are the interfaces the class implements, as it declares them
	Interfaces []string
	// Traits are the traits the class or trait uses, resolved against its namespace and imports
	Traits []string
	// Insteadof gives the trait a method is taken from when traits conflict (B::current insteadof A)
	Insteadof map[string]string
	// Aliases are the methods renamed from a trait (A::current as oldCurrent)
	Aliases map[string]TraitMethod
	// Properties are the single-class types of the properties the class or trait declares, by name
	Properties map[string]string
	// PrivateProperties are those only the methods of the class itself read: a subclass can declare
	// another property of the same name
	PrivateProperties map[string]bool
}

// stateRecorder is implemented by engines that collect method state summaries.
type stateRecorder interface {
	RecordClassShape(className string, shape ClassShape)
	RecordInterface(name string, extends []string)
	RecordMethodState(className, methodName string, state MethodState)
	RecordSourceMarks(className string, marks SourceMarks)
}

// recordClassShape reports the shape of a class_declaration or trait_declaration to the engine.
func (v *PHPVisitor) recordClassShape(n *sitter.Node, fullName string) {
	rec, ok := v.engine.(stateRecorder)
	if !ok || (n.Kind() != "class_declaration" && n.Kind() != "trait_declaration") {
		return
	}
	shape := ClassShape{Trait: n.Kind() == "trait_declaration"}
	if !shape.Trait {
		for i := uint(0); i < n.ChildCount(); i++ {
			switch c := n.Child(i); c.Kind() {
			case "abstract_modifier":
				shape.Abstract = true
			case "class_interface_clause":
				shape.Interfaces = v.clauseNames(c)
			}
		}
	}
	for prop := range v.declaredProps {
		if shape.Properties == nil {
			shape.Properties = make(map[string]string, len(v.declaredProps))
		}
		shape.Properties[prop] = v.typeClass(v.propertyTypes[prop])
	}
	if body := v.getClassBody(n); body != nil {
		for i := uint(0); i < body.ChildCount(); i++ {
			switch c := body.Child(i); c.Kind() {
			case "use_declaration":
				v.readShapeTraitUse(c, v.importsInScopeOf(n), &shape)
			case "property_declaration":
				v.readPrivateProperties(c, &shape)
			case "method_declaration":
				if name := c.ChildByFieldName("name"); name == nil || !strings.EqualFold(v.getContent(name), "__construct") {
					continue
				}
				if params := c.ChildByFieldName("parameters"); params != nil {
					for j := uint(0); j < params.NamedChildCount(); j++ {
						if param := params.NamedChild(j); param.Kind() == "property_promotion_parameter" {
							v.readPrivateProperties(param, &shape)
						}
					}
				}
			}
		}
	}
	rec.RecordClassShape(fullName, shape)
}

// readPrivateProperties records the names a private property declaration or promoted parameter declares.
func (v *PHPVisitor) readPrivateProperties(member *sitter.Node, shape *ClassShape) {
	private := false
	var names []string
	for i := uint(0); i < member.NamedChildCount(); i++ {
		c := member.NamedChild(i)
		switch c.Kind() {
		case "visibility_modifier":
			private = private || strings.EqualFold(v.getContent(c), "private")
		case "variable_name":
			names = append(names, v.getContent(c))
		case "property_element":
			if name := c.ChildByFieldName("name"); name != nil {
				names = append(names, v.getContent(name))
			}
		}
	}
	if !private {
		return
	}
	if shape.PrivateProperties == nil {
		shape.PrivateProperties = map[string]bool{}
	}
	for _, name := range names {
		shape.PrivateProperties[strings.TrimPrefix(name, "$")] = true
	}
}

// readShapeTraitUse reads the traits of a use declaration in a class or trait body, along with its
// insteadof conflict resolutions and method aliases.
func (v *PHPVisitor) readShapeTraitUse(use *sitter.Node, imports importsBefore, shape *ClassShape) {
	traitName := func(x *sitter.Node) string { return resolveImportedName(v.getContent(x), imports, v.namespace) }
	for j := uint(0); j < use.NamedChildCount(); j++ {
		child := use.NamedChild(j)
		switch child.Kind() {
		case "name", "qualified_name":
			shape.Traits = append(shape.Traits, traitName(child))
		case "use_list":
			v.readShapeTraitRules(child, traitName, shape)
		}
	}
}

func (v *PHPVisitor) readShapeTraitRules(list *sitter.Node, traitName func(*sitter.Node) string, shape *ClassShape) {
	for k := uint(0); k < list.NamedChildCount(); k++ {
		rule := list.NamedChild(k)
		first, last := rule.NamedChild(0), rule.NamedChild(rule.NamedChildCount()-1)
		if first == nil || last == nil {
			continue
		}
		var source TraitMethod
		if first.Kind() == "class_constant_access_expression" && first.NamedChildCount() == 2 {
			source = TraitMethod{Trait: traitName(first.NamedChild(0)), Method: strings.ToLower(v.getContent(first.NamedChild(1)))}
		} else {
			source.Method = strings.ToLower(v.getContent(first))
		}
		switch {
		case rule.Kind() == "use_instead_of_clause" && source.Trait != "":
			if shape.Insteadof == nil {
				shape.Insteadof = map[string]string{}
			}
			shape.Insteadof[source.Method] = source.Trait
		case rule.Kind() == "use_as_clause" && last.Kind() == "name" && last != first:
			// "as protected" alone changes the visibility, not the name
			if shape.Aliases == nil {
				shape.Aliases = map[string]TraitMethod{}
			}
			shape.Aliases[strings.ToLower(v.getContent(last))] = source
		}
	}
}

// importScope is a part of the file, from start to the next scope, and the classes it imports by
// lowercased alias. Class names are case-insensitive in PHP.
type importScope struct {
	start   uint
	imports map[string][]classImport
}

// classImport is a class imported at an offset of the file: it applies to what comes after.
type classImport struct {
	at    uint
	class string
}

// importsBefore are the imports of a scope that a class declared at an offset sees.
type importsBefore struct {
	scope importScope
	at    uint
}

func (i importsBefore) find(alias string) (string, bool) {
	imported := i.scope.imports[strings.ToLower(alias)]
	after := sort.Search(len(imported), func(n int) bool { return imported[n].at >= i.at })
	if after == 0 {
		return "", false
	}
	return imported[after-1].class, true
}

// importsInScopeOf returns the classes imported in the namespace of decl. The imports of the file are
// read once, however many classes it declares.
func (v *PHPVisitor) importsInScopeOf(decl *sitter.Node) importsBefore {
	if v.importScopes == nil {
		root := decl
		for root.Parent() != nil {
			root = root.Parent()
		}
		v.importScopes = []importScope{{imports: map[string][]classImport{}}}
		v.readImportScopes(root)
	}
	after := sort.Search(len(v.importScopes), func(i int) bool { return v.importScopes[i].start > decl.StartByte() })
	return importsBefore{scope: v.importScopes[after-1], at: decl.StartByte()}
}

func (v *PHPVisitor) readImportScopes(container *sitter.Node) {
	for i := uint(0); i < container.ChildCount(); i++ {
		switch c := container.Child(i); c.Kind() {
		case "namespace_definition":
			v.importScopes = append(v.importScopes, importScope{start: c.StartByte(), imports: map[string][]classImport{}})
			if body := c.ChildByFieldName("body"); body != nil {
				v.readImportScopes(body)
			}
		case "namespace_use_declaration":
			v.readTraitImports(c, "", v.importScopes[len(v.importScopes)-1].imports)
		}
	}
}

// readTraitImports reads the classes of a use declaration, or of the group of one, whose names follow
// prefix. Functions and constants are left aside: the keyword is on the first clause of a plain list
// (use function a, b;), and on each clause of a group.
func (v *PHPVisitor) readTraitImports(n *sitter.Node, prefix string, imports map[string][]classImport) {
	for i := uint(0); i < n.ChildCount(); i++ {
		switch c := n.Child(i); c.Kind() {
		case "function", "const":
			return
		case "namespace_name":
			prefix = strings.TrimPrefix(v.getContent(c), `\`) + `\`
		case "namespace_use_group":
			v.readTraitImports(c, prefix, imports)
		case "namespace_use_clause":
			if !v.readImportClause(c, prefix, imports) && n.Kind() == "namespace_use_declaration" {
				return
			}
		}
	}
}

// readImportClause records the class a clause imports. It returns false for a function or a constant.
func (v *PHPVisitor) readImportClause(clause *sitter.Node, prefix string, imports map[string][]classImport) bool {
	var nameNode *sitter.Node
	for i := uint(0); i < clause.ChildCount(); i++ {
		switch c := clause.Child(i); c.Kind() {
		case "function", "const":
			return false
		case "name", "qualified_name":
			if nameNode == nil {
				nameNode = c
			}
		}
	}
	if nameNode == nil {
		return true
	}
	class := prefix + strings.TrimPrefix(v.getContent(nameNode), `\`)
	alias := class[strings.LastIndex(class, `\`)+1:]
	if aliasNode := clause.ChildByFieldName("alias"); aliasNode != nil {
		alias = v.getContent(aliasNode)
	}
	alias = strings.ToLower(alias)
	imports[alias] = append(imports[alias], classImport{at: clause.StartByte(), class: class})
	return true
}

func resolveImportedName(raw string, imports importsBefore, namespace string) string {
	if strings.HasPrefix(raw, `\`) {
		return strings.TrimPrefix(raw, `\`)
	}
	first, rest, qualified := strings.Cut(raw, `\`)
	if imported, ok := imports.find(first); ok {
		if qualified {
			return imported + `\` + rest
		}
		return imported
	}
	if namespace != "" {
		return namespace + `\` + raw
	}
	return raw
}

// recordInterface reports an interface_declaration and the interfaces it extends to the engine.
func (v *PHPVisitor) recordInterface(n *sitter.Node) {
	rec, ok := v.engine.(stateRecorder)
	nameNode := n.ChildByFieldName("name")
	if !ok || nameNode == nil {
		return
	}
	fullName := v.getContent(nameNode)
	if v.namespace != "" {
		fullName = v.namespace + "\\" + fullName
	}
	var extends []string
	for i := uint(0); i < n.ChildCount(); i++ {
		if c := n.Child(i); c.Kind() == "base_clause" {
			extends = v.clauseNames(c)
		}
	}
	rec.RecordInterface(fullName, extends)
}

// recordMethodState summarizes a method of a class_declaration or trait_declaration and reports it
// to the engine. Methods without a body (abstract) and methods of interfaces and enums are not
// recorded, so a call that resolves to them stays unresolved.
func (v *PHPVisitor) recordMethodState(n *sitter.Node) {
	rec, ok := v.engine.(stateRecorder)
	if !ok || v.curClass == "" || v.curMethod == "" {
		return
	}
	list := n.Parent()
	if list == nil || list.Parent() == nil {
		return
	}
	switch list.Parent().Kind() {
	case "class_declaration", "trait_declaration":
	default:
		return
	}
	body := n.ChildByFieldName("body")
	if body == nil {
		return
	}
	fullName := v.curClass
	if v.namespace != "" {
		fullName = v.namespace + "\\" + v.curClass
	}
	state := v.summarizeMethodState(n)
	state.WorkerSafe = v.isWorkerSafeClass || v.isWorkerSafeMethod
	rec.RecordMethodState(fullName, v.curMethod, state)
}

// stateSummarizer walks one method body to build its MethodState.
type stateSummarizer struct {
	v  *PHPVisitor
	st MethodState
	// tainted are local variables holding an object reached from $this (or a static property):
	// calling a mutating method on them mutates the service's state.
	tainted map[string]bool
	// params are the method's parameter names, with their index.
	params map[string]int
	// self are local variables holding $this itself ($self = $this): calls on them are self calls.
	self map[string]bool
	// aliases are local variables holding a parameter, or a collection it was stored in
	// ($items->push($index)), with the indexes of those parameters.
	aliases map[string][]int
	// wrappers are local variables holding a new object built around the object's own state
	// (clone $this->holder, collect([$this->queue])): a change to them is not, a change to what
	// they hold is.
	wrappers map[string]bool
	// sources are local variables holding a property of $this ($cursor = $this->cursor), with
	// every property assigned to them: calls on them are followed as calls on each.
	sources map[string][]string
	// opaque are local variables also assigned something other than a property of $this: a
	// mutator call on them is judged as on any local.
	opaque map[string]bool
	// body is the method body: an assignment directly in it always runs.
	body *sitter.Node
	// arrayParams are the parameters passed by value as arrays: a write to their entries changes
	// a copy, not what the caller passed.
	arrayParams map[string]bool
	// refs are the locals that reference assignments tie together and that only ever hold what the
	// method built: a write through one of them changes nothing the method was given.
	refs map[string]bool
	// containers are local variables created as a collection (collect(), new \ArrayObject(), []):
	// storing an object in them does not change it.
	containers map[string]bool
	// safeLocals are local variables only ever assigned an object of a safe namespace
	// ($session = $this->requestStack->getSession()): false once they may hold anything else.
	safeLocals map[string]bool
	// safeClasses are the classes of those objects, "" once two assignments disagree
	safeClasses map[string]string
	// safeDoctrine notes locals that may hold a Doctrine manager: only UnitOfWork calls stay safe on them
	safeDoctrine map[string]bool
	// traitManager notes locals that may hold an inherited $this->getEntityManager() of a trait
	traitManager map[string]bool
	// walked are the closures array_walk() calls with the entries of a property, by byte offset,
	// with the parameter that receives each entry by value.
	walked map[int]string
}

// summarizeMethodState walks a method declaration. It errs on the side of Mutates: anything
// it cannot follow (dynamic calls, references, objects reached from $this through a local
// variable) counts as a mutation.
func (v *PHPVisitor) summarizeMethodState(method *sitter.Node) MethodState {
	s := &stateSummarizer{
		v: v, tainted: map[string]bool{}, params: map[string]int{}, self: map[string]bool{},
		aliases: map[string][]int{}, containers: map[string]bool{}, wrappers: map[string]bool{},
		sources: map[string][]string{}, opaque: map[string]bool{}, arrayParams: map[string]bool{},
		safeLocals: map[string]bool{}, safeClasses: map[string]string{}, safeDoctrine: map[string]bool{}, traitManager: map[string]bool{}, walked: map[int]string{},
	}
	s.st.VariadicFrom = -1
	s.st.Pass = v.pass
	if list := method.ChildByFieldName("parameters"); list != nil {
		index := 0
		for i := uint(0); i < list.NamedChildCount(); i++ {
			param := list.NamedChild(i)
			name := param.ChildByFieldName("name")
			if name == nil {
				continue
			}
			s.params[v.getContent(name)] = index
			if isByValueArray(v, param) {
				s.arrayParams[v.getContent(name)] = true
			}
			if param.Kind() == "variadic_parameter" {
				s.st.VariadicFrom = index
			}
			index++
		}
	}
	s.body = method.ChildByFieldName("body")
	s.refs = s.localReferences(s.body)
	s.walk(s.body)
	return s.st
}

// change records that the method changes the object's own state or global state at n, or does
// something there the summary cannot follow. The walk goes on: the auditor needs every change
// and every call.
func (s *stateSummarizer) change(n *sitter.Node) {
	s.st.Mutates = true
	s.st.Changes = append(s.st.Changes, int(n.StartByte()))
}

// changeTargets records the change a writing node makes at each target it writes of the object's
// own state, where the rules mark a write. A node that is the change itself (a static variable,
// a loop by reference over a property) is recorded as such.
func (s *stateSummarizer) changeTargets(n *sitter.Node) {
	var targets []*sitter.Node
	switch n.Kind() {
	case "assignment_expression", "augmented_assignment_expression":
		s.ownTargets(n.ChildByFieldName("left"), &targets)
	case "update_expression":
		s.ownTargets(n.ChildByFieldName("argument"), &targets)
	case "unset_statement", "by_ref":
		for i := uint(0); i < n.NamedChildCount(); i++ {
			s.ownTargets(n.NamedChild(i), &targets)
		}
	case "foreach_statement":
		for _, target := range foreachTargets(n) {
			s.ownTargets(target, &targets)
		}
		if len(targets) == 0 && n.ChildCount() > 2 {
			// foreach ($_ENV as &$value): the loop writes what it iterates over
			targets = append(targets, n.Child(2))
		}
	case "function_call_expression":
		// array_pop($_ENV), preg_match($pattern, $subject, $this->matches): the argument is written
		targets = s.v.byRefStateArguments(n)
	}
	if len(targets) == 0 {
		targets = []*sitter.Node{n}
	}
	for _, target := range targets {
		s.change(target)
	}
}

// ownTargets collects the targets of a write that are the object's own state, through a
// destructuring or a reference.
func (s *stateSummarizer) ownTargets(target *sitter.Node, out *[]*sitter.Node) {
	if target == nil {
		return
	}
	switch target.Kind() {
	case "list_literal":
		for _, element := range destructuringTargets(target) {
			s.ownTargets(element, out)
		}
		return
	case "by_ref":
		// [&$boat->moored] = $row binds, as =& does: it writes only a target of the object's own state
		if bound := lastNamedChild(target); bound != nil && s.v.writesOwnState(bound) {
			*out = append(*out, bound)
		}
		return
	case "array_creation_expression", "array_element_initializer", "pair":
		for i := uint(0); i < target.NamedChildCount(); i++ {
			s.ownTargets(target.NamedChild(i), out)
		}
		return
	}
	if s.writesState(target) {
		*out = append(*out, target)
	}
}

func (s *stateSummarizer) walk(n *sitter.Node) {
	if n == nil {
		return
	}
	if entry, ok := s.walked[int(n.StartByte())]; ok && (n.Kind() == "anonymous_function" || n.Kind() == "arrow_function") {
		// The parameter only exists in the closure: a local of the same name is another variable
		delete(s.walked, int(n.StartByte()))
		tainted, safe, container := s.tainted[entry], s.safeLocals[entry], s.containers[entry]
		s.tainted[entry], s.safeLocals[entry], s.containers[entry] = true, false, false
		s.walk(n)
		s.tainted[entry], s.safeLocals[entry], s.containers[entry] = tainted, safe, container
		return
	}
	if loopKinds[n.Kind()] {
		s.enterLoop(n)
	}
	switch n.Kind() {
	case "class_declaration", "anonymous_class":
		// A nested class has its own $this
		return
	case "member_call_expression", "nullsafe_member_call_expression":
		s.memberCall(n)
	case "scoped_call_expression":
		s.scopedCall(n)
	case "assignment_expression", "augmented_assignment_expression":
		s.assignmentInOrder(n)
		return
	default:
		if s.writes(n) {
			s.changeTargets(n)
		}
	}
	for i := uint(0); i < n.ChildCount(); i++ {
		s.walk(n.Child(i))
	}
}

// assignmentInOrder reads the right side of an assignment before recording what the variable now
// holds, as PHP evaluates it: in $cursor = $cursor->advance(), the call is on the old $cursor.
func (s *stateSummarizer) assignmentInOrder(n *sitter.Node) {
	right := n.ChildByFieldName("right")
	s.walk(right)
	if s.writes(n) {
		s.changeTargets(n)
	}
	for i := uint(0); i < n.ChildCount(); i++ {
		c := n.Child(i)
		if right != nil && c.StartByte() == right.StartByte() && c.EndByte() == right.EndByte() {
			continue
		}
		s.walk(c)
	}
}

// writes reports a node that changes the object's own state or global state.
func (s *stateSummarizer) writes(n *sitter.Node) bool {
	v := s.v
	switch n.Kind() {
	case "static_variable_declaration", "global_declaration":
		return true
	case "assignment_expression", "augmented_assignment_expression":
		return s.assignment(n)
	case "reference_assignment_expression":
		s.bindByReference(n)
		// $x = &$this->prop, or $this->prop = &$x
		return v.derivesFromOwnState(n.ChildByFieldName("left")) || v.derivesFromOwnState(n.ChildByFieldName("right"))
	case "update_expression":
		return s.writesTarget(n.ChildByFieldName("argument"))
	case "unset_statement":
		for i := uint(0); i < n.ChildCount(); i++ {
			if s.writesTarget(n.Child(i)) {
				return true
			}
		}
	case "foreach_statement":
		return s.foreach(n)
	case "by_ref":
		// [&$this->prop], fn(&$x) bound to a property
		return n.ChildCount() > 0 && v.derivesFromOwnState(n.Child(n.ChildCount()-1))
	case "function_call_expression":
		s.bindWalked(n)
		return v.callWritesOwnState(n)
	}
	return false
}

// writesTarget reports a write target ($x->count++, unset($x->items[0])) that is the object's own
// state, and records it as a change to the parameter it is rooted at.
func (s *stateSummarizer) writesTarget(target *sitter.Node) bool {
	if s.writesState(target) {
		return true
	}
	if _, local := s.fillsLocal(target); local {
		return false
	}
	if target != nil && target.Kind() != "variable_name" && !s.copiesParam(target) {
		s.mutateParam(rootVariable(s.v, target))
	}
	return false
}

// fillsLocal reports a write to an entry of a collection the method built itself
// ($entries = ['first' => $index]; $entries['count'] = 1), and names that local: what the
// collection holds is unchanged.
func (s *stateSummarizer) fillsLocal(target *sitter.Node) (string, bool) {
	if target == nil || target.Kind() != "subscript_expression" || target.ChildCount() == 0 {
		return "", false
	}
	root := target.Child(0)
	if root.Kind() != "variable_name" {
		return "", false
	}
	name := s.v.getContent(root)
	_, param := s.params[name]
	return name, !param && s.containers[name]
}

// unconditional reports an assignment that is a statement of the method body itself, outside any
// branch or loop, so it always replaces the variable's value.
func (s *stateSummarizer) unconditional(assignment *sitter.Node) bool {
	stmt := assignment.Parent()
	if stmt == nil || stmt.Kind() != "expression_statement" || s.body == nil {
		return false
	}
	parent := stmt.Parent()
	return parent != nil && parent.StartByte() == s.body.StartByte() && parent.EndByte() == s.body.EndByte()
}

// copiesParam reports a write to an entry of an array parameter passed by value
// (unset($options['tmp'])): it changes the method's own copy.
func (s *stateSummarizer) copiesParam(target *sitter.Node) bool {
	n := target
	for n != nil && n.Kind() == "subscript_expression" && n.ChildCount() > 0 {
		n = n.Child(0)
	}
	return n != target && n != nil && n.Kind() == "variable_name" && s.arrayParams[s.v.getContent(n)]
}

// isByValueArray reports a parameter typed array (or ?array) and not taken by reference.
func isByValueArray(v *PHPVisitor, param *sitter.Node) bool {
	if param.ChildByFieldName("reference_modifier") != nil {
		return false
	}
	t := param.ChildByFieldName("type")
	if t == nil {
		return false
	}
	return strings.EqualFold(strings.TrimPrefix(v.getContent(t), "?"), "array")
}

func appendUnique(list []string, value string) []string {
	for _, x := range list {
		if x == value {
			return list
		}
	}
	return append(list, value)
}

// foreach tracks the loop variables: foreach ($this->items as $item) $item->setX() mutates
// objects the service holds, foreach ($this->items as &$item) writes the property itself, and
// foreach ($items as $item) over a parameter links $item to it.
func (s *stateSummarizer) foreach(n *sitter.Node) bool {
	if n.ChildCount() <= 2 {
		return false
	}
	// foreach ($rows as $this->current): the loop writes a property
	for _, target := range foreachTargets(n) {
		if s.writesState(target) {
			return true
		}
	}
	source := n.Child(2)
	bound := map[string]bool{}
	byRef := s.v.collectVariables(n, bound)
	indexes := s.paramIndexes(source)
	for name := range bound {
		s.alias(name, indexes)
		s.safeLocals[name], s.containers[name] = false, false
	}
	if !s.holdsOwnState(source) {
		// foreach ($_ENV as &$value): the loop writes the superglobal through its variable
		return byRef && s.v.writesOwnState(source)
	}
	for name := range bound {
		s.tainted[name] = true
	}
	return byRef
}

// bindWalked tracks the value array_walk() hands to a closure that takes it by value, as foreach
// does for its variable: array_walk($this->items, fn ($item) => $item->setX()) mutates objects
// the service holds. The walk binds the parameter when it enters the closure.
func (s *stateSummarizer) bindWalked(call *sitter.Node) {
	args := call.ChildByFieldName("arguments")
	if name := s.v.builtinName(call); args == nil || (name != "array_walk" && name != "array_walk_recursive") || !s.v.leavesItsArrayAlone(call, args) {
		return
	}
	array, _ := s.v.callArgument(args, 0, "array")
	callback, _ := s.v.callArgument(args, 1, "callback")
	if array == nil || callback == nil || !s.holdsOwnState(array) {
		return
	}
	if params := callback.ChildByFieldName("parameters"); params != nil && params.NamedChildCount() > 0 {
		if name := params.NamedChild(0).ChildByFieldName("name"); name != nil {
			s.walked[int(callback.StartByte())] = s.v.getContent(name)
		}
	}
}

func (s *stateSummarizer) assignment(n *sitter.Node) bool {
	left := n.ChildByFieldName("left")
	if left == nil {
		return false
	}
	if s.bindDestructured(n) {
		// [&$first] = $this->rows writes no target: the binding is the change, as for =&
		s.change(n)
	}
	if s.writesState(left) {
		if left.Kind() == "list_literal" {
			// [$this->berth, $visitor->berth] = ...: the other targets are written too
			s.hold(n, left, n.ChildByFieldName("right"))
		}
		return true
	}
	s.hold(n, left, n.ChildByFieldName("right"))
	return false
}

// hold records what the target left of the assignment n holds once it is given right.
func (s *stateSummarizer) hold(n, left, right *sitter.Node) {
	v := s.v
	switch left.Kind() {
	case "variable_name":
		name := v.getContent(left)
		if right != nil && right.Kind() == "variable_name" && (v.getContent(right) == "$this" || s.self[v.getContent(right)]) {
			s.self[name] = true
		}
		if s.holdsOwnState(right) {
			s.tainted[name] = true
		}
		s.wrappers[name] = v.mayWrapSharedState(right, s.holdsOwnState)
		s.holdSafeObject(n, name, right)
		if s.unconditional(n) {
			// $cursor = $this->quiet at the top of the body replaces whatever $cursor held
			s.sources[name], s.opaque[name] = nil, false
		}
		if prop, ok := v.isPropertyFetchOnThis(right); ok && isThisVariable(v, right.ChildByFieldName("object")) {
			// Branches may assign several properties: keep them all
			s.sources[name] = appendUnique(s.sources[name], prop)
		} else {
			s.opaque[name] = true
		}
		// A local reassigned to anything else ($items = $this->queue) is no longer a fresh collection
		s.containers[name] = s.keptThrough(n, s.containers, name, s.isContainerCreation(right))
		// $local = $index: a change through $local is a change to the parameter
		s.alias(name, s.paramIndexes(right))
	case "list_literal":
		s.holdDestructured(n, left, right)
	default:
		s.holdEntry(left, s.paramIndexes(right))
	}
}

// holdEntry records a write to a property or an entry ($visitor->name, $entries['first']) that is
// not the object's own state: a change to the parameter it is rooted at, or to the collection the
// method built, which now holds the given parameters.
func (s *stateSummarizer) holdEntry(target *sitter.Node, params []int) {
	if s.writesState(target) {
		return
	}
	if name, local := s.fillsLocal(target); local {
		// $entries['first'] = $index: a change through $entries is a change to the parameter
		s.alias(name, params)
	} else if !s.copiesParam(target) {
		s.mutateParam(rootVariable(s.v, target))
	}
}

// holdDestructured records what the locals a destructuring fills by value hold. Given an array
// literal, each one holds its own element ([$lead, $spare] = [$this->lead, new Planter()]). Given
// anything else, each one may hold whatever that value holds: [$item] = $this->items copies the
// handle of an object, not the object, as foreach does for its variable.
func (s *stateSummarizer) holdDestructured(n, list, right *sitter.Node) {
	if slots, values, ok := s.pairedByPosition(list, right); ok {
		for i, target := range slots {
			var value *sitter.Node
			if i < len(values) {
				value = values[i]
			}
			switch {
			case target == nil:
			case target.Kind() != "variable_name" && target.Kind() != "list_literal" && target.Kind() != "by_ref":
				s.holdEntry(target, s.paramIndexes(value))
			case value != nil && target.Kind() != "by_ref":
				s.hold(n, target, value)
			case target.Kind() == "list_literal":
				// A missing element is null: [$a, [$visitor->moored]] = [1] still writes each target
				s.holdEach(target, false, nil)
			default:
				s.distrust(target)
			}
		}
		return
	}
	// [$session, $palette] = $pair: either local now holds whatever the pair held
	s.holdEach(list, s.holdsOwnState(right), s.paramIndexes(right))
}

// pairedByPosition matches the elements of a destructuring with those of the array literal it is
// given, by position. It gives up on a keyed form, on a spread or a reference in the literal, and
// on a literal that reads a variable the destructuring fills ([$a, $b] = [$b, $a]): PHP builds
// the whole literal before it fills the first one.
func (s *stateSummarizer) pairedByPosition(list, value *sitter.Node) (slots, values []*sitter.Node, ok bool) {
	if value == nil || value.Kind() != "array_creation_expression" {
		return nil, nil, false
	}
	slots, keyed := listSlots(list)
	if keyed {
		return nil, nil, false
	}
	for i := uint(0); i < value.NamedChildCount(); i++ {
		element := value.NamedChild(i)
		if element.NamedChildCount() != 1 {
			return nil, nil, false
		}
		switch element.NamedChild(0).Kind() {
		case "variadic_unpacking", "by_ref":
			return nil, nil, false
		}
		values = append(values, element.NamedChild(0))
	}
	filled, read := map[string]bool{}, map[string]bool{}
	variableNames(s.v, list, filled)
	variableNames(s.v, value, read)
	for name := range filled {
		if read[name] {
			return nil, nil, false
		}
	}
	return slots, values, true
}

// variableNames collects the names of the variables under n.
func variableNames(v *PHPVisitor, n *sitter.Node, into map[string]bool) {
	if n.Kind() == "variable_name" {
		into[v.getContent(n)] = true
		return
	}
	for i := uint(0); i < n.ChildCount(); i++ {
		variableNames(v, n.Child(i), into)
	}
}

// holdEach follows each local a destructuring fills by value, through the destructurings it
// nests, and records each property or entry it writes. shared says the destructured value holds
// the object's own state, params which parameters it holds.
func (s *stateSummarizer) holdEach(list *sitter.Node, shared bool, params []int) {
	for _, target := range destructuringTargets(list) {
		switch target.Kind() {
		case "list_literal":
			s.holdEach(target, shared, params)
		case "variable_name":
			name := s.v.getContent(target)
			s.distrust(target)
			s.alias(name, params)
			s.tainted[name] = s.tainted[name] || shared
			s.opaque[name] = true
		case "by_ref":
			s.distrust(target)
		default:
			s.holdEntry(target, params)
		}
	}
}

// holdSafeObject notes whether the local name is still only ever assigned an object of a safe
// namespace once it is assigned right, and the class of that object while each assignment gives
// the same one.
func (s *stateSummarizer) holdSafeObject(assignment *sitter.Node, name string, right *sitter.Node) {
	class, safe, inherited := "", false, false
	if right != nil {
		class, safe, inherited = s.safeObject(right)
	}
	if held, assigned := s.safeClasses[name]; assigned && held != class && !s.unconditional(assignment) {
		class = ""
	}
	if s.unconditional(assignment) {
		s.safeDoctrine[name] = isDoctrineManager(class)
		s.traitManager[name] = inherited
	} else {
		s.safeDoctrine[name] = s.safeDoctrine[name] || isDoctrineManager(class)
		s.traitManager[name] = s.traitManager[name] || inherited
	}
	s.safeLocals[name] = s.keptThrough(assignment, s.safeLocals, name, safe)
	s.safeClasses[name] = class
}

// keptThrough gives what an assignment makes of a fact about a local, now being what the assigned
// value says of it. An assignment in a branch may not run: it can keep the fact the local already
// had, not give it one ($entries = $target; if ($full) { $entries = new \ArrayObject(); }).
func (s *stateSummarizer) keptThrough(assignment *sitter.Node, facts map[string]bool, name string, now bool) bool {
	if held, assigned := facts[name]; assigned && !s.unconditional(assignment) {
		return now && held
	}
	return now
}

// distrust stops taking the variables n assigns for an object of a safe namespace or for a
// collection the method built. A property or an entry it writes ([$parts[$i]] = ...) leaves the
// variable it is reached from holding the same value, unless it binds it by reference.
func (s *stateSummarizer) distrust(n *sitter.Node) {
	switch n.Kind() {
	case "variable_name":
		name := s.v.getContent(n)
		s.safeLocals[name], s.containers[name] = false, false
		return
	case "member_access_expression", "nullsafe_member_access_expression", "subscript_expression", "scoped_property_access_expression":
		return
	case "by_ref":
		if name := rootVariable(s.v, lastNamedChild(n)); name != "" {
			s.safeLocals[name], s.containers[name] = false, false
		}
		return
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		s.distrust(n.NamedChild(i))
	}
}

// bindByReference stops following the two variables a reference assignment ties together
// ($target = &$palette): a write through one name reaches what the other holds. Neither is taken
// for an object of a safe namespace or for a collection the method built any more, and a change
// made through either counts. Locals that only ever hold what the method built are left alone.
func (s *stateSummarizer) bindByReference(n *sitter.Node) {
	for _, side := range []string{"left", "right"} {
		name := rootVariable(s.v, n.ChildByFieldName(side))
		if name == "" || name == "$this" || s.refs[name] {
			continue
		}
		s.safeLocals[name], s.containers[name] = false, false
		s.tainted[name], s.opaque[name] = true, true
	}
}

// bindDestructured is bindByReference for a destructuring that binds locals by reference:
// [&$first] = $rows makes $first another name of $rows[0], as $first = &$rows[0] does. It
// reports one that binds a local to the object's own state. A property bound the same way
// ([&$this->first] = $this->rows) is a write of that property, recorded as such.
func (s *stateSummarizer) bindDestructured(n *sitter.Node) bool {
	left, right := n.ChildByFieldName("left"), n.ChildByFieldName("right")
	if left == nil || left.Kind() != "list_literal" {
		return false
	}
	bound := referenceTargets(left)
	if len(bound) == 0 {
		return false
	}
	local := false
	for _, target := range bound {
		local = local || !s.v.writesOwnState(target)
	}
	for _, side := range append(bound, right) {
		name := rootVariable(s.v, side)
		if name == "" || name == "$this" {
			continue
		}
		s.safeLocals[name], s.containers[name] = false, false
		s.tainted[name], s.opaque[name] = true, true
	}
	return local && s.v.derivesFromOwnState(right)
}

// loopKinds are the statements whose body may run again after it reassigned a local.
var loopKinds = map[string]bool{
	"foreach_statement": true, "for_statement": true, "while_statement": true, "do_statement": true,
}

// enterLoop looks ahead at what a loop assigns to its locals: from its second turn, the top of
// the body sees what the end of the body assigned. A local the loop may give anything but an
// object of a safe namespace, or anything but a new collection, is not taken for one in the loop.
func (s *stateSummarizer) enterLoop(loop *sitter.Node) {
	var scan func(n *sitter.Node)
	scan = func(n *sitter.Node) {
		switch n.Kind() {
		case "class_declaration", "anonymous_class":
			return
		case "assignment_expression":
			left, right := n.ChildByFieldName("left"), n.ChildByFieldName("right")
			switch {
			case left == nil:
			case left.Kind() == "list_literal":
				s.distrust(left)
				s.bindDestructured(n)
			case left.Kind() == "variable_name":
				name := s.v.getContent(left)
				class, safe, inherited := "", false, false
				if right != nil {
					class, safe, inherited = s.safeObject(right)
				}
				if !safe {
					s.safeLocals[name] = false
				}
				if held, assigned := s.safeClasses[name]; assigned && held != class {
					s.safeClasses[name] = ""
				}
				s.safeDoctrine[name] = s.safeDoctrine[name] || isDoctrineManager(class)
				s.traitManager[name] = s.traitManager[name] || inherited
				if !s.isContainerCreation(right) {
					s.containers[name] = false
				}
				s.alias(name, s.paramIndexes(right))
			}
		case "augmented_assignment_expression":
			if left := n.ChildByFieldName("left"); left != nil && left.Kind() == "variable_name" {
				s.distrust(left)
			}
		case "reference_assignment_expression":
			s.bindByReference(n)
		}
		for i := uint(0); i < n.ChildCount(); i++ {
			scan(n.Child(i))
		}
	}
	scan(loop)
}

// mutateParam records a change to the parameter named name, or to those a local holds.
func (s *stateSummarizer) mutateParam(name string) {
	if index, ok := s.params[name]; ok {
		s.mutateParamIndex(index)
	}
	for _, index := range s.aliases[name] {
		s.mutateParamIndex(index)
	}
}

// paramIndexes gives the parameters a value holds: a parameter or an object reached from one, or
// a local holding some.
func (s *stateSummarizer) paramIndexes(n *sitter.Node) []int {
	if n == nil {
		return nil
	}
	if values, chooses := s.v.chosenValues(n); chooses {
		var out []int
		for _, value := range values {
			out = append(out, s.paramIndexes(value)...)
		}
		return out
	}
	switch n.Kind() {
	case "variadic_unpacking":
		return s.paramIndexes(lastNamedChild(n))
	case "array_creation_expression", "array_element_initializer", "pair", "parenthesized_expression":
		var out []int
		for i := uint(0); i < n.NamedChildCount(); i++ {
			out = append(out, s.paramIndexes(n.NamedChild(i))...)
		}
		return out
	}
	root := s.paramRoot(n)
	if root == "" {
		return nil
	}
	out := append([]int(nil), s.aliases[root]...)
	if index, ok := s.params[root]; ok {
		out = append(out, index)
	}
	return out
}

// alias records that the local name holds the given parameters, each of them once: $x = $x->withY() would
// otherwise double the list at each assignment.
func (s *stateSummarizer) alias(name string, indexes []int) {
	for _, index := range indexes {
		if _, ok := s.params[name]; ok {
			return
		}
		if !slices.Contains(s.aliases[name], index) {
			s.aliases[name] = append(s.aliases[name], index)
		}
	}
}

// containerClasses are the classes whose instances only store what they are given.
var containerClasses = map[string]bool{
	"arrayobject": true, "splobjectstorage": true, "splqueue": true, "splstack": true,
	"spldoublylinkedlist": true, "splfixedarray": true, "arraycollection": true, "collection": true,
}

// isContainerCreation reports a value that is a new collection: collect(...), an array literal,
// or a new \ArrayObject, \SplObjectStorage or collection class. So is null, which a write to an
// entry turns into a new array.
func (s *stateSummarizer) isContainerCreation(n *sitter.Node) bool {
	if n == nil {
		return false
	}
	switch n.Kind() {
	case "array_creation_expression", "null":
		return true
	case "function_call_expression":
		fn := n.ChildByFieldName("function")
		return fn != nil && strings.EqualFold(strings.TrimPrefix(s.v.getContent(fn), "\\"), "collect")
	case "object_creation_expression":
		for i := uint(0); i < n.NamedChildCount(); i++ {
			c := n.NamedChild(i)
			if c.Kind() != "name" && c.Kind() != "qualified_name" {
				continue
			}
			class := strings.ToLower(s.v.getContent(c))
			if j := strings.LastIndex(class, "\\"); j >= 0 {
				class = class[j+1:]
			}
			return containerClasses[class] || strings.HasSuffix(class, "collection")
		}
	}
	return false
}

// mutateParamIndex records a change to the parameter at index.
func (s *stateSummarizer) mutateParamIndex(index int) {
	s.st.MutatesArgs = true
	for _, i := range s.st.MutatedParams {
		if i == index {
			return
		}
	}
	s.st.MutatedParams = append(s.st.MutatedParams, index)
}

// writesState reports a write target that is the object's own state, directly or through a
// local variable holding it ($self = $this; $self->value = 1).
func (s *stateSummarizer) writesState(target *sitter.Node) bool {
	if s.v.writesOwnState(target) {
		return true
	}
	if target == nil || target.Kind() == "variable_name" {
		return false
	}
	if target.Kind() == "list_literal" {
		var targets []*sitter.Node
		s.ownTargets(target, &targets)
		return len(targets) > 0
	}
	root := rootVariable(s.v, target)
	return root != "" && (s.tainted[root] || s.self[root])
}

// holdsOwnState reports a value that is, or holds, the object's own state: $this->items, a
// local already holding it, or an array of these ([$this->queue]).
func (s *stateSummarizer) holdsOwnState(n *sitter.Node) bool {
	if n == nil {
		return false
	}
	if values, chooses := s.v.chosenValues(n); chooses {
		return slices.ContainsFunc(values, s.holdsOwnState)
	}
	switch n.Kind() {
	case "array_creation_expression", "array_element_initializer", "pair", "parenthesized_expression":
		for i := uint(0); i < n.ChildCount(); i++ {
			if s.holdsOwnState(n.Child(i)) {
				return true
			}
		}
		return false
	}
	if s.returnsScalar(n) {
		// $this->source->nextSerial(): a string is no object the method could change
		return false
	}
	if s.v.derivesFromOwnState(n) || s.v.returnsArgument(n, s.holdsOwnState) {
		return true
	}
	root := rootVariable(s.v, n)
	// A wrapper is fresh, but what is reached through it ($copy->queue) may be shared
	return root != "" && (s.tainted[root] || s.self[root] || (s.wrappers[root] && n.Kind() != "variable_name"))
}

// returnsScalar reports a method call whose declared return type only names scalars, null or void.
func (s *stateSummarizer) returnsScalar(n *sitter.Node) bool {
	if s.v.engine == nil || (n.Kind() != "member_call_expression" && n.Kind() != "nullsafe_member_call_expression") {
		return false
	}
	declared := strings.TrimPrefix(s.v.resolveReceiverType(n), "?")
	if declared == "" {
		return false
	}
	for _, t := range strings.Split(declared, "|") {
		if !scalarTypes[strings.ToLower(strings.TrimSpace(t))] {
			return false
		}
	}
	return true
}

// scalarTypes are the return types that hold no object: an array may hold some.
var scalarTypes = map[string]bool{
	"string": true, "int": true, "float": true, "bool": true, "true": true, "false": true,
	"null": true, "void": true, "never": true,
}

// callArgs describes the arguments of a call: which hold the object's own state, and which
// pass one of the method's parameters.
func (s *stateSummarizer) callArgs(call *sitter.Node) CallArgs {
	var out CallArgs
	args := call.ChildByFieldName("arguments")
	if args == nil {
		return out
	}
	for i := uint(0); i < args.NamedChildCount(); i++ {
		arg := args.NamedChild(i)
		value := lastNamedChild(arg)
		if arg.ChildByFieldName("name") != nil || arg.Kind() == "variadic_unpacking" || (value != nil && value.Kind() == "variadic_unpacking") {
			out.Unknown = true
		}
		pos := int(i)
		if s.holdsOwnState(value) {
			out.Shared = append(out.Shared, pos)
		}
		// A parameter, or an object reached from one ($holder->index): a change made there by
		// the callee is a change to what the caller was given
		out.Params = append(out.Params, s.paramIndexes(value))
	}
	return out
}

// paramRoot returns the variable at the root of an argument, like rootVariable, or "" when the
// chain goes through a call that returns a fresh object ($factory->createIndex()).
func (s *stateSummarizer) paramRoot(n *sitter.Node) string {
	for x := n; x != nil; x = x.ChildByFieldName("object") {
		switch x.Kind() {
		case "member_call_expression", "nullsafe_member_call_expression":
			if name := x.ChildByFieldName("name"); name != nil && isTaintBreakerMethod(s.v.getContent(name)) {
				return ""
			}
		case "member_access_expression", "nullsafe_member_access_expression":
		default:
			return rootVariable(s.v, n)
		}
	}
	return rootVariable(s.v, n)
}

// isSelf reports $this or a local variable holding it.
func (s *stateSummarizer) isSelf(n *sitter.Node) bool {
	return isThisVariable(s.v, n) || (n != nil && n.Kind() == "variable_name" && s.self[s.v.getContent(n)])
}

func (s *stateSummarizer) memberCall(n *sitter.Node) {
	v, st := s.v, &s.st
	obj := n.ChildByFieldName("object")
	nameNode := n.ChildByFieldName("name")
	if obj == nil || nameNode == nil {
		return
	}
	if nameNode.Kind() != "name" {
		// $this->{$method}(), $this->options->{$method}(): any method, setters included
		if s.isSelf(obj) || s.holdsOwnState(obj) {
			s.change(n)
		}
		return
	}
	method := v.getContent(nameNode)
	start := int(n.StartByte())
	if s.isSelf(obj) {
		st.SelfCalls = append(st.SelfCalls, MethodCallRef{Method: method, Args: s.callArgs(n), Start: start})
		return
	}
	if s.onImmutableDate(obj) {
		// $this->now()->add($interval): the call gives back another object
		return
	}
	mutator := isMutatorName(method)
	args := s.callArgs(n)
	props, opaque := s.receiverProperties(obj)
	// Every call on a property is followed when its class is audited; otherwise only the
	// method name tells whether it changes the object ($this->queue->insert())
	for _, propName := range props {
		st.DepCalls = append(st.DepCalls, MethodCallRef{
			Class:    v.propertyClass(propName),
			Property: propName,
			Method:   method,
			Mutator:  mutator,
			Args:     args,
			Start:    start,
		})
	}
	if mutator && (len(props) == 0 || opaque) {
		if len(props) == 0 && s.onSafeNamespace(obj, method) {
			// $this->getEntityManager()->persist($entity): an object of a safe namespace, which
			// the injected dependency rule does not report either
			return
		}
		s.localCall(n, obj, method, args)
	}
}

// onImmutableDate reports a receiver typed as an immutable date: none of its methods changes it.
func (s *stateSummarizer) onImmutableDate(obj *sitter.Node) bool {
	return isImmutableDate(s.v.resolveReceiverType(obj))
}

// isImmutableDate reports DateTimeImmutable and the DatePoint of Symfony. Not CarbonImmutable: its
// setTestNow() and setLocale() are static, and can be called on an instance.
func isImmutableDate(class string) bool {
	switch strings.ToLower(strings.TrimPrefix(class, "\\")) {
	case "datetimeimmutable", `symfony\component\clock\datepoint`:
		return true
	}
	return false
}

// onSafeNamespace reports a receiver whose class, resolved through the return types of the calls
// leading to it ($this->getEntityManager()->getConnection()), belongs to a safe namespace and does
// not mutate persistent state of a shared framework singleton.
func (s *stateSummarizer) onSafeNamespace(obj *sitter.Node, method string) bool {
	class, safe, inherited := s.safeObject(obj)
	if !safe {
		return false
	}
	switch {
	case class == "":
		safe = !s.safeDoctrine[s.v.getContent(obj)]
	case isDoctrineManager(class):
		safe = isUnitOfWorkLifecycleMethod(method)
	default:
		safe = !IsPersistentFrameworkMutationCall(class, method)
	}
	if safe && inherited {
		s.st.InheritsManager = true
	}
	return safe
}

// safeObject tells whether obj is an object of a safe namespace, names its class when a single one
// is known, and reports whether that rests on a trait's $this->getEntityManager(). Persistent
// framework state holders (FilterCollection, RequestContext, Twig\Environment, EventDispatcher,
// Doctrine Configuration/EventManager) are excluded so their mutators propagate through helper methods.
func (s *stateSummarizer) safeObject(obj *sitter.Node) (class string, safe, inherited bool) {
	v := s.v
	if v.engine == nil {
		return "", false, false
	}
	switch obj.Kind() {
	case "variable_name":
		name := v.getContent(obj)
		if _, param := s.params[name]; param || !s.safeLocals[name] {
			return "", false, false
		}
		return s.safeClasses[name], true, s.traitManager[name]
	case "member_access_expression", "nullsafe_member_access_expression":
		if holder, prop, ok := v.memberTarget(obj); ok && !isThisVariable(v, holder) {
			// $request->attributes, $this->requestStack->getCurrentRequest()?->cookies: the
			// declared type of the property says what the object of a safe namespace holds there
			holderClass, _, inherited := s.safeObject(holder)
			class = s.heldClass(holderClass, prop)
			safe = class != "" && v.engine.IsSafeNamespace(class) && !isPersistentFrameworkStateType(class)
			return class, safe, safe && inherited
		}
	case "member_call_expression", "nullsafe_member_call_expression":
		if holder, method, ok := v.memberTarget(obj); ok {
			if holderClass, _, inherited := s.safeObject(holder); holderClass != "" {
				class, safe = s.safeClass(v.engine.GetMethodReturnType(holderClass, method))
				return class, safe, safe && inherited
			}
		}
	}
	if inferred := v.inferFrameworkGetterType(obj); inferred != "" && isPersistentFrameworkStateType(inferred) {
		return "", false, false
	}
	class = v.resolveReceiverType(obj)
	if class == "" && v.isTraitEntityManager(obj) {
		class, safe = s.safeClass(`Doctrine\ORM\EntityManagerInterface`)
		return class, safe, safe
	}
	class, safe = s.safeClass(class)
	return class, safe, false
}

// isTraitEntityManager reports $this->getEntityManager() in a trait that does not declare it: the
// repository using the trait should inherit it from Doctrine (see MethodState.InheritsManager).
func (v *PHPVisitor) isTraitEntityManager(obj *sitter.Node) bool {
	holder, method, ok := v.memberTarget(obj)
	if !ok || !strings.HasSuffix(obj.Kind(), "member_call_expression") || !isThisVariable(v, holder) || !strings.EqualFold(method, "getEntityManager") {
		return false
	}
	for n := obj.Parent(); n != nil; n = n.Parent() {
		switch n.Kind() {
		case "trait_declaration":
			return true
		case "class_declaration", "anonymous_class", "enum_declaration":
			return false
		}
	}
	return false
}

// safeClass checks whether class names a single class in a safe namespace (excluding unions and
// intersections, which may hold a class outside the safe namespace), other than one that keeps state
// between requests.
func (s *stateSummarizer) safeClass(class string) (string, bool) {
	if class == "" || strings.ContainsAny(class, "|&()") || !s.v.engine.IsSafeNamespace(class) || isPersistentFrameworkStateType(class) {
		return "", false
	}
	return class, true
}

// memberTarget returns the receiver and static member name of a property access or method call.
func (v *PHPVisitor) memberTarget(obj *sitter.Node) (*sitter.Node, string, bool) {
	holder, name := obj.ChildByFieldName("object"), obj.ChildByFieldName("name")
	if holder == nil || name == nil || name.Kind() != "name" {
		return nil, "", false
	}
	return holder, v.getContent(name), true
}

// untypedRequestBags are the bags a Symfony request declares without a type before Symfony 7, with
// the class each one holds.
var untypedRequestBags = map[string]string{
	"attributes": "ParameterBag", "request": "InputBag", "query": "InputBag", "cookies": "InputBag",
	"server": "ServerBag", "files": "FileBag", "headers": "HeaderBag",
}

// heldClass gives the class the property prop of an object of class holds, when its declared type
// names a single one. A property without a type holds anything.
func (s *stateSummarizer) heldClass(class, prop string) string {
	if class == "" {
		return ""
	}
	if t := s.v.engine.GetPropertyType(class, prop); t != "" {
		return s.v.typeClass("\\" + strings.TrimPrefix(t, "\\"))
	}
	if strings.EqualFold(strings.TrimPrefix(class, "\\"), `Symfony\Component\HttpFoundation\Request`) && untypedRequestBags[prop] != "" {
		return `Symfony\Component\HttpFoundation\` + untypedRequestBags[prop]
	}
	return ""
}

// receiverProperties gives the properties of $this a call receiver may be: $this->cursor, or a
// local assigned one or more of them ($cursor = $this->cursor). opaque is true when the local
// may also hold something else.
func (s *stateSummarizer) receiverProperties(obj *sitter.Node) ([]string, bool) {
	v := s.v
	if prop, ok := v.isPropertyFetchOnThis(obj); ok && isThisVariable(v, obj.ChildByFieldName("object")) {
		return []string{prop}, false
	}
	if obj.Kind() != "variable_name" {
		return nil, false
	}
	name := v.getContent(obj)
	return s.sources[name], s.opaque[name]
}

// localCall handles a mutator-named call on a receiver the summary does not follow: a
// parameter, a local variable or a longer chain.
func (s *stateSummarizer) localCall(call, obj *sitter.Node, method string, args CallArgs) {
	v := s.v
	root := rootVariable(v, obj)
	_, onParam := s.params[root]
	onParam = onParam || len(s.aliases[root]) > 0
	if s.containers[root] && obj.Kind() == "variable_name" && storageMethods[strings.ToLower(method)] {
		// $items = collect([]); $items->push($index): storing an object does not change it, but
		// the collection now holds what it was given, and a change through it counts
		if len(args.Shared) > 0 {
			s.tainted[root] = true
		}
		s.storeArgs(call, root)
		return
	}
	s.mutateParam(root)
	// A mutating call on an object reached from $this through a longer chain or a local
	// variable, or a local given the object's own state ($helper->rename($this->index)): the
	// summary cannot tell whose state it changes. A helper's result (session()->forget($this->key))
	// is left to its name: it is not an object of the method
	if s.holdsOwnState(obj) || (root != "" && len(args.Shared) > 0) {
		s.change(call)
		return
	}
	// A local receiver the auditor does not follow ($helper = new Helper()) may change what it is
	// given: count the parameters passed to it as changed. On a parameter ($playlist->addSongs($user))
	// the change is the receiver's, counted above
	if onParam {
		return
	}
	for _, params := range args.Params {
		for _, param := range params {
			s.mutateParamIndex(param)
		}
	}
}

// storeArgs links a collection to the parameters stored in it.
func (s *stateSummarizer) storeArgs(call *sitter.Node, root string) {
	args := call.ChildByFieldName("arguments")
	if args == nil {
		return
	}
	for i := uint(0); i < args.NamedChildCount(); i++ {
		s.alias(root, s.paramIndexes(lastNamedChild(args.NamedChild(i))))
	}
}

// storageMethods put their arguments into the receiver without changing them.
var storageMethods = map[string]bool{
	"push": true, "add": true, "append": true, "prepend": true, "put": true, "insert": true,
	"attach": true, "offsetset": true, "enqueue": true, "unshift": true, "merge": true,
	"concat": true, "set": true,
}

// mutatorPrefixes extend the injected dependency rule's prefixes with the verbs of collections,
// queues, caches and stores: a call the summary cannot read is judged by its name.
var mutatorPrefixes = []string{
	"insert", "put", "attach", "detach", "offsetSet", "offsetUnset", "enqueue", "dequeue",
	"prepend", "unshift", "shift", "pop", "pull", "forget", "flush", "reset", "store", "save",
	"write", "increment", "decrement", "replace", "fill", "delete", "purge", "merge", "splice",
	"transform", "init", "initialize", "configure", "mark", "unset", "toggle", "swap", "extract",
	"sort", "update", "change", "apply", "assign", "bind", "load", "inject", "use", "with",
	"override", "rename", "remember", "cache",
}

// IsMutatorName reports a method name that suggests the call changes its object: the auditor
// relies on it for a method it cannot read.
func IsMutatorName(method string) bool {
	return isMutatorName(method)
}

// isMutatorName reports a method name that suggests the call changes its object.
func isMutatorName(method string) bool {
	if hasMutationPrefix(method) {
		return true
	}
	lower := strings.ToLower(method)
	for _, prefix := range mutatorPrefixes {
		p := strings.ToLower(prefix)
		if !strings.HasPrefix(lower, p) {
			continue
		}
		if len(method) == len(p) {
			return true
		}
		if next := method[len(p)]; (next >= 'A' && next <= 'Z') || next == '_' {
			return true
		}
	}
	return false
}

func (s *stateSummarizer) scopedCall(n *sitter.Node) {
	v, st := s.v, &s.st
	scope := n.ChildByFieldName("scope")
	nameNode := n.ChildByFieldName("name")
	if scope == nil || nameNode == nil {
		return
	}
	if nameNode.Kind() != "name" {
		s.change(n)
		return
	}
	call := MethodCallRef{Method: v.getContent(nameNode), Args: s.callArgs(n), Start: int(n.StartByte())}
	switch strings.ToLower(v.getContent(scope)) {
	case "self":
		call.Self = true
		st.SelfCalls = append(st.SelfCalls, call)
	case "static":
		st.SelfCalls = append(st.SelfCalls, call)
	case "parent":
		st.ParentCalls = append(st.ParentCalls, call)
	default:
		// Foo::register(...), Registry::flush(): a static registry the summary does not read
		if isMutatorName(call.Method) {
			s.change(n)
		}
	}
}

// propertyClass returns the FQCN of a property's declared type, or "" when it is not a
// single class type.
func (v *PHPVisitor) propertyClass(propName string) string {
	t, ok := v.propertyType(propName)
	if !ok {
		return ""
	}
	return v.typeClass(t)
}

// propertyType returns the declared type of a property of $this: declared in the class, or inherited
// from a parent class or a trait (ConstraintValidator's $context, DenormalizerAwareTrait's
// $denormalizer). An inherited type is fully qualified.
func (v *PHPVisitor) propertyType(propName string) (string, bool) {
	if t, ok := v.propertyTypes[propName]; ok {
		return t, true
	}
	if v.engine == nil || v.curClass == "" {
		return "", false
	}
	fullName := v.curClass
	if v.namespace != "" {
		fullName = v.namespace + "\\" + v.curClass
	}
	if t := v.engine.GetPropertyType(fullName, propName); t != "" {
		return "\\" + t, true
	}
	return "", false
}

// typeClass returns the FQCN a declared type names (?HubInterface included), or "" when it is not
// a single class type: a union, an intersection, a scalar or self.
func (v *PHPVisitor) typeClass(t string) string {
	t = strings.TrimPrefix(strings.TrimSpace(t), "?")
	if t == "" || strings.ContainsAny(t, "|&()") {
		return ""
	}
	switch strings.ToLower(strings.TrimPrefix(t, "\\")) {
	case "self", "static", "mixed", "object", "array", "iterable", "callable", "string", "int", "float", "bool", "null", "void", "never", "false", "true":
		return ""
	}
	return v.resolveFQCN(t)
}

// writesOwnState reports whether an assignment target (or unset/increment argument) is a
// property of $this, a static property, a superglobal, or contains one in a list destructuring.
func (v *PHPVisitor) writesOwnState(n *sitter.Node) bool {
	if n == nil {
		return false
	}
	switch n.Kind() {
	case "list_literal":
		// The keys of ['id' => $this->id] are read: only the targets are written
		for _, target := range destructuringTargets(n) {
			if v.writesOwnState(target) {
				return true
			}
		}
		return false
	case "array_creation_expression", "array_element_initializer", "pair", "by_ref":
		for i := uint(0); i < n.ChildCount(); i++ {
			if v.writesOwnState(n.Child(i)) {
				return true
			}
		}
		return false
	}
	if superglobals[rootVariable(v, n)] {
		// $_SESSION['user'] = $user, $_ENV['TENANT'] = $tenant: process-wide state
		return true
	}
	return v.derivesFromOwnState(n)
}

// superglobals are written as global state; reading them is left to the superglobal rule.
var superglobals = map[string]bool{
	"$GLOBALS": true, "$_SERVER": true, "$_GET": true, "$_POST": true, "$_FILES": true,
	"$_COOKIE": true, "$_SESSION": true, "$_REQUEST": true, "$_ENV": true,
}

// callWritesOwnState reports a function call that changes state of the object or of the process:
// a function igor reports as changing the process (ini_set(), date_default_timezone_set()), a
// by-reference builtin given one of its properties (array_push($this->items, ...)), or $this
// handed to a function (call_user_func([$this, 'set']), tap($this, ...)).
func (v *PHPVisitor) callWritesOwnState(n *sitter.Node) bool {
	fn := n.ChildByFieldName("function")
	if fn != nil && (fn.Kind() == "name" || fn.Kind() == "qualified_name") {
		raw := v.getContent(fn)
		// Matched as the process state rule matches it: shadowing and getter calls included
		if _, ok := v.processStateRule(n, strings.ToLower(strings.TrimPrefix(raw, "\\")), strings.HasPrefix(raw, "\\")); ok {
			return true
		}
	}
	args := n.ChildByFieldName("arguments")
	if args == nil {
		return false
	}
	if len(v.byRefStateArguments(n)) > 0 {
		return true
	}
	for i := uint(0); i < args.ChildCount(); i++ {
		if arg := args.Child(i); arg.Kind() == "argument" && v.passesThis(arg) {
			return true
		}
	}
	return false
}

// byRefStateArguments lists the arguments of a call that are state of the object or of the
// process, passed where the function takes a reference.
func (v *PHPVisitor) byRefStateArguments(n *sitter.Node) []*sitter.Node {
	args := n.ChildByFieldName("arguments")
	if args == nil || v.leavesItsArrayAlone(n, args) {
		return nil
	}
	var written []*sitter.Node
	for i := uint(0); i < args.ChildCount(); i++ {
		arg := args.Child(i)
		if arg.Kind() != "argument" {
			continue
		}
		if value := lastNamedChild(arg); v.isByRefCallArgument(arg) && v.writesOwnState(value) {
			written = append(written, value)
		}
	}
	return written
}

// leavesItsArrayAlone reports a call to a function that takes its array by reference and does not
// change it here: extract() whose flags are EXTR_* constants without EXTR_REFS, array_walk() whose
// callback is a closure that takes each value by value. Flags or a callback igor cannot read (a
// variable, a call, unpacked arguments) may change it.
func (v *PHPVisitor) leavesItsArrayAlone(call, args *sitter.Node) bool {
	switch v.builtinName(call) {
	case "extract":
		flags, known := v.callArgument(args, 1, "flags")
		return known && (flags == nil || v.extractsCopies(flags))
	case "array_walk", "array_walk_recursive":
		callback, known := v.callArgument(args, 1, "callback")
		if !known || callback == nil || (callback.Kind() != "anonymous_function" && callback.Kind() != "arrow_function") {
			return false
		}
		params := callback.ChildByFieldName("parameters")
		return params == nil || params.NamedChildCount() == 0 || params.NamedChild(0).ChildByFieldName("reference_modifier") == nil
	}
	return false
}

// callArgument returns the value a call passes for a parameter, by position or by name, and nil
// when it passes none. It fails when it cannot tell: unpacked arguments (...$args) may hold any
// parameter.
func (v *PHPVisitor) callArgument(args *sitter.Node, index int, name string) (*sitter.Node, bool) {
	var found *sitter.Node
	position := 0
	for i := uint(0); i < args.NamedChildCount(); i++ {
		arg := args.NamedChild(i)
		value := lastNamedChild(arg)
		if arg.Kind() != "argument" || value == nil || value.Kind() == "variadic_unpacking" {
			return nil, false
		}
		if argName := arg.ChildByFieldName("name"); argName != nil {
			if v.getContent(argName) == name {
				found = value
			}
			continue
		}
		if position == index {
			found = value
		}
		position++
	}
	return found, true
}

// extractsCopies reports extract() flags made of EXTR_* constants alone, EXTR_REFS not among them.
func (v *PHPVisitor) extractsCopies(flags *sitter.Node) bool {
	switch flags.Kind() {
	case "parenthesized_expression":
		return flags.NamedChildCount() == 1 && v.extractsCopies(flags.NamedChild(0))
	case "binary_expression":
		left, op, right := flags.ChildByFieldName("left"), flags.ChildByFieldName("operator"), flags.ChildByFieldName("right")
		return left != nil && op != nil && right != nil && op.Kind() == "|" && v.extractsCopies(left) && v.extractsCopies(right)
	case "name", "qualified_name":
		constant := strings.TrimPrefix(v.getContent(flags), `\`)
		return strings.HasPrefix(constant, "EXTR_") && constant != "EXTR_REFS"
	}
	return false
}

// passesThis reports an argument that is $this, or an array holding $this.
func (v *PHPVisitor) passesThis(n *sitter.Node) bool {
	switch n.Kind() {
	case "variable_name":
		return v.getContent(n) == "$this"
	case "argument", "array_creation_expression", "array_element_initializer":
		for i := uint(0); i < n.ChildCount(); i++ {
			if v.passesThis(n.Child(i)) {
				return true
			}
		}
	}
	return false
}

func lastNamedChild(n *sitter.Node) *sitter.Node {
	if n.NamedChildCount() == 0 {
		return nil
	}
	return n.NamedChild(n.NamedChildCount() - 1)
}

// derivesFromOwnState reports whether an expression's value is $this, a static property or
// an object or value reached from them (through properties, subscripts and method calls).
func (v *PHPVisitor) derivesFromOwnState(n *sitter.Node) bool {
	for n != nil {
		switch n.Kind() {
		case "member_access_expression", "nullsafe_member_access_expression":
			n = n.ChildByFieldName("object")
		case "member_call_expression", "nullsafe_member_call_expression":
			// find*(), create*(), build*() return a fresh object, as the injected dependency rule assumes
			if name := n.ChildByFieldName("name"); name != nil && isTaintBreakerMethod(v.getContent(name)) {
				return false
			}
			n = n.ChildByFieldName("object")
		case "subscript_expression", "parenthesized_expression":
			if n.ChildCount() == 0 {
				return false
			}
			n = n.Child(0)
			if n.Kind() == "(" && n.NextSibling() != nil {
				n = n.NextSibling()
			}
		case "scoped_property_access_expression":
			return true
		case "scoped_call_expression":
			return v.isOwnStaticCall(n)
		case "variable_name":
			c := v.getContent(n)
			return c == "$this" || c == "$GLOBALS"
		case "conditional_expression", "binary_expression":
			values, _ := v.chosenValues(n)
			return slices.ContainsFunc(values, v.derivesFromOwnState)
		default:
			return false
		}
	}
	return false
}

// collectVariables marks every variable bound by a foreach (key, value, list destructuring)
// and reports whether one of them is bound by reference.
func (v *PHPVisitor) collectVariables(foreach *sitter.Node, into map[string]bool) bool {
	byRef := false
	var mark func(*sitter.Node)
	mark = func(x *sitter.Node) {
		switch x.Kind() {
		case "variable_name":
			into[v.getContent(x)] = true
			return
		case "by_ref":
			byRef = true
		}
		for j := uint(0); j < x.ChildCount(); j++ {
			mark(x.Child(j))
		}
	}
	for i := uint(3); i < foreach.ChildCount(); i++ {
		c := foreach.Child(i)
		if c.Kind() == "compound_statement" || c.Kind() == "colon_block" || strings.HasSuffix(c.Kind(), "_statement") {
			break
		}
		mark(c)
	}
	return byRef
}

func isThisVariable(v *PHPVisitor, n *sitter.Node) bool {
	return n != nil && n.Kind() == "variable_name" && v.getContent(n) == "$this"
}

// rootVariable returns the variable at the root of a member/subscript chain.
func rootVariable(v *PHPVisitor, n *sitter.Node) string {
	for n != nil {
		switch n.Kind() {
		case "member_access_expression", "nullsafe_member_access_expression",
			"member_call_expression", "nullsafe_member_call_expression":
			n = n.ChildByFieldName("object")
		case "subscript_expression":
			if n.ChildCount() == 0 {
				return ""
			}
			n = n.Child(0)
		case "variable_name":
			return v.getContent(n)
		default:
			return ""
		}
	}
	return ""
}

// inReturnedClosure reports a node inside a closure that its function returns directly
// (return function () { static $x; ... };). Each call creates a new closure with its own
// static variables, so they do not outlive the closure.
func inReturnedClosure(n *sitter.Node) bool {
	for p := n.Parent(); p != nil; p = p.Parent() {
		switch p.Kind() {
		case "anonymous_function":
			parent := p.Parent()
			return parent != nil && parent.Kind() == "return_statement"
		case "method_declaration", "function_definition", "arrow_function":
			return false
		}
	}
	return false
}

// passesSharedState reports a call whose arguments hold the caller's own state.
func (v *PHPVisitor) passesSharedState(call *sitter.Node) bool {
	positions, unknown := v.sharedArgPositions(call)
	return len(positions) > 0 || unknown
}

// sharedArgPositions lists the positions of a call's arguments that hold the caller's own state,
// and reports named or spread arguments, whose positions cannot be trusted.
func (v *PHPVisitor) sharedArgPositions(call *sitter.Node) ([]int, bool) {
	args := call.ChildByFieldName("arguments")
	if args == nil {
		return nil, false
	}
	var positions []int
	unknown := false
	for i := uint(0); i < args.NamedChildCount(); i++ {
		arg := args.NamedChild(i)
		value := lastNamedChild(arg)
		if value == nil {
			continue
		}
		if !v.isRightSideShared(value) {
			continue
		}
		positions = append(positions, int(i))
		if arg.ChildByFieldName("name") != nil || arg.Kind() == "variadic_unpacking" || value.Kind() == "variadic_unpacking" {
			unknown = true
		}
	}
	return positions, unknown
}

// isOwnStaticCall reports self::getContainer(), static::instance(): the class's own static state,
// unless the method name says it builds a fresh object (self::createKernel()).
func (v *PHPVisitor) isOwnStaticCall(n *sitter.Node) bool {
	scope, name := n.ChildByFieldName("scope"), n.ChildByFieldName("name")
	if scope == nil || name == nil || isTaintBreakerMethod(v.getContent(name)) {
		return false
	}
	switch strings.ToLower(v.getContent(scope)) {
	case "self", "static", "parent":
		return true
	}
	return false
}

// freshBuilders are functions whose result is a new value built from their arguments, or a scalar:
// it may hold the objects it was given, but it is not one of them.
var freshBuilders = map[string]bool{
	"collect": true, "array_map": true, "array_filter": true, "array_merge": true, "array_values": true,
	"array_keys": true, "array_slice": true, "array_combine": true, "array_reverse": true,
	"array_unique": true, "array_column": true, "array_fill_keys": true, "iterator_to_array": true,
	"compact": true, "count": true, "sprintf": true, "implode": true, "json_encode": true,
	"serialize": true, "in_array": true, "array_key_exists": true, "is_array": true, "get_class": true,
	"spl_object_id": true, "spl_object_hash": true, "md5": true, "sha1": true, "strtolower": true,
	"strtoupper": true, "trim": true, "str_replace": true, "array_sum": true, "max": true, "min": true,
}

// builtinName returns the lowercased name of the PHP function a call names: sort for sort() and
// \sort(). It returns "" for a qualified name (Helper\sort()), and for an unqualified one the
// file imports with use function or defines in the namespace: those name another function.
func (v *PHPVisitor) builtinName(call *sitter.Node) string {
	fn := call.ChildByFieldName("function")
	if fn == nil {
		return ""
	}
	raw := v.getContent(fn)
	name := strings.ToLower(strings.TrimPrefix(raw, `\`))
	if strings.Contains(name, `\`) {
		return ""
	}
	if !strings.HasPrefix(raw, `\`) {
		if shadowed := v.getShadowedFunctions(call.StartByte()); shadowed != nil && shadowed[name] {
			return ""
		}
	}
	return name
}

// functionName returns the lowercased name of a called function, without its namespace.
func (v *PHPVisitor) functionName(call *sitter.Node) string {
	fn := call.ChildByFieldName("function")
	if fn == nil || (fn.Kind() != "name" && fn.Kind() != "qualified_name") {
		return ""
	}
	name := strings.ToLower(v.getContent(fn))
	if i := strings.LastIndex(name, "\\"); i >= 0 {
		name = name[i+1:]
	}
	return name
}

// anyArgument reports a call whose arguments hold a value matching shared.
func anyArgument(call *sitter.Node, shared func(*sitter.Node) bool) bool {
	args := call.ChildByFieldName("arguments")
	if args == nil {
		return false
	}
	for i := uint(0); i < args.NamedChildCount(); i++ {
		if shared(lastNamedChild(args.NamedChild(i))) {
			return true
		}
	}
	return false
}

// returnsArgument reports a function call that may hand back an object it was given
// (current($this->queues), reset(), a helper): any function but the known builders.
func (v *PHPVisitor) returnsArgument(n *sitter.Node, shared func(*sitter.Node) bool) bool {
	if n == nil || n.Kind() != "function_call_expression" {
		return false
	}
	name := v.functionName(n)
	return name != "" && !freshBuilders[name] && anyArgument(n, shared)
}

// wrapsSharedState reports a new value built around shared state: clone $this->holder,
// new Wrapper($this->queue), collect([$this->queue]). The value is fresh, the objects it holds
// may not be.
func (v *PHPVisitor) wrapsSharedState(n *sitter.Node, shared func(*sitter.Node) bool) bool {
	if n == nil {
		return false
	}
	switch n.Kind() {
	case "clone_expression":
		return n.NamedChildCount() > 0 && shared(lastNamedChild(n))
	case "object_creation_expression":
		return anyArgument(n, shared)
	case "function_call_expression":
		return freshBuilders[v.functionName(n)] && anyArgument(n, shared)
	}
	return false
}

// stateChangeRules are the rules whose finding reports a change of state where it is made.
var stateChangeRules = map[string]bool{
	symbol.RuleStateMutation: true, symbol.RuleSingletonMutation: true, symbol.RuleProcessStateMutation: true,
	symbol.RuleSuperglobalsUsage: true, symbol.RuleLocalStaticVariable: true, symbol.RuleUnsafeStateRestore: true,
	symbol.RuleDoctrineFlushState: true, symbol.RuleDoctrineEntityState: true,
}

// markSource notes what the rules made of the state change that starts where n does. A reported
// change stays reported, whatever else the rules leave alone there.
func (v *PHPVisitor) markSource(n *sitter.Node, mark SourceMark) {
	if n == nil {
		return
	}
	if at := int(n.StartByte()); v.source.Writes[at] < mark {
		v.source.Writes[at] = mark
	}
}

// markExempt marks a write the rules leave alone on purpose. A destructuring is marked at each
// target it writes, where the summary of the method locates the change.
func (v *PHPVisitor) markExempt(n, left *sitter.Node) {
	if left.Kind() != "list_literal" {
		v.markSource(n, SourceExempt)
		return
	}
	for _, target := range destructuringTargets(left) {
		v.markExempt(target, target)
	}
}

// markSourceOf is markSource for the finding of a rule: only a rule about a change of state counts.
func (v *PHPVisitor) markSourceOf(rule string, n *sitter.Node, mark SourceMark) {
	if stateChangeRules[rule] {
		v.markSource(n, mark)
	}
}

// markSourceCall notes what the injected dependency rule made of the call n to method.
func (v *PHPVisitor) markSourceCall(n *sitter.Node, method string, mark SourceMark) {
	if n == nil || mark == 0 {
		return
	}
	v.markSource(n, mark)
	call := SourceCall{Start: int(n.StartByte()), Method: strings.ToLower(method)}
	if v.source.Calls[call] < mark {
		v.source.Calls[call] = mark
	}
}

// recordSourceMarks hands the engine the marks of a class or trait, once it is walked.
func (v *PHPVisitor) recordSourceMarks(class *sitter.Node) {
	rec, ok := v.engine.(stateRecorder)
	if !ok || (class.Kind() != "class_declaration" && class.Kind() != "trait_declaration") || v.curClass == "" {
		return
	}
	from, to := int(class.StartByte()), int(class.EndByte())
	marks := SourceMarks{Pass: v.pass, Writes: make(map[int]SourceMark), Calls: make(map[SourceCall]SourceMark)}
	for at, mark := range v.source.Writes {
		if at >= from && at < to {
			marks.Writes[at] = mark
		}
	}
	for call, mark := range v.source.Calls {
		if call.Start >= from && call.Start < to {
			marks.Calls[call] = mark
		}
	}
	for _, unset := range v.unsets {
		if unset.class == v.curClass && unset.at >= from && unset.at < to && marks.Writes[unset.at] == 0 && v.settledProps[unset.class+"::"+unset.prop] {
			marks.Writes[unset.at] = SourceExempt
		}
	}
	fullName := v.curClass
	if v.namespace != "" {
		fullName = v.namespace + "\\" + v.curClass
	}
	rec.RecordSourceMarks(fullName, marks)
}

// unsetNote is a property of the object an unset() removes, outside reset().
type unsetNote struct {
	class string
	at    int
	prop  string
}

// noteUnset keeps an unset() of a whole property of the object for recordSourceMarks: no rule
// reports it, as it only takes back what a write put there. One the developer vouches for is
// marked at once. An entry removed (unset($this->items[$key])) is reported as a write instead.
func (v *PHPVisitor) noteUnset(n *sitter.Node) {
	if v.curClass == "" {
		return
	}
	vouched := v.isWorkerSafeClass || v.isWorkerSafeMethod || v.isIgnoredLine(n)
	for i := uint(0); i < n.NamedChildCount(); i++ {
		target := n.NamedChild(i)
		prop, ok := v.isPropertyFetchOnThis(target)
		switch {
		case !ok:
		case vouched:
			v.markSource(target, SourceAccepted)
		default:
			v.unsets = append(v.unsets, unsetNote{class: v.curClass, at: int(target.StartByte()), prop: prop})
		}
	}
}

// settleProperty notes that the class answers for the property n writes, whichever method
// writes it: its writes are reported, or undone between requests. An unset() of the property
// then only takes back what such a write put there. A write the rules leave alone for what its
// method does (a restore in a finally), or one the developer silenced, says nothing of the
// other methods; a property nothing reports (set once in the constructor) keeps its unset()
// unsettled.
func (v *PHPVisitor) settleProperty(n *sitter.Node, prop string, static bool) {
	if static || v.curClass == "" {
		return
	}
	if obj := n.ChildByFieldName("object"); isThisVariable(v, obj) {
		v.settledProps[v.curClass+"::"+prop] = true
	}
}
