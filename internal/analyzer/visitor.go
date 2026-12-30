package analyzer

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/igor-php/igor-php/pkg/symbol"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

// passes numbers the visitors: byte offsets of two readings of a file, or of two files, do not
// compare.
var passes atomic.Uint64

// Engine defines the required interface for the auditor to interact with the visitor.
type Engine interface {
	RecordClassAudited(name string)
	IsExplicitlyNonShared(className string) bool
	IsSafeNamespace(className string) bool
	IsResettable(className string) bool
	// ResetMethods returns, for each resettable service of a class, the methods the container calls
	// to reset it (none when it does not name them).
	ResetMethods(className string) [][]string
	HasServiceDefinition(className string) bool
	MissingResetTag(className string) bool
	GetMethodReturnType(className, methodName string) string
	// GetPropertyType returns the declared type of a property a class inherits from a parent class
	// or a trait, or "" when it is unknown.
	GetPropertyType(className, propertyName string) string
	IsSharedService(className string) bool
	IsDoctrineEntity(className string) bool
	RecordMethodCall(callerClass, callerMethod, calleeClass, calleeMethod string)
	// FacadeService returns the id of the service behind a Laravel facade, or "" for another class.
	FacadeService(className string) string
	// ServiceClass returns the class the Laravel container gives for an id, or "" when it is unknown.
	ServiceClass(id string) string
	RecordClassParent(className, parentClassName string)
	RecordMethodDeclared(className, methodName string)
}

type mutationInfo struct {
	method     string   // the method of the reported write
	methods    []string // every method that mutates the property, for reachability
	line       int
	code       string
	snippet    string
	astDetails string
}

// PHPVisitor analyzes a single PHP file using tree-sitter.
type PHPVisitor struct {
	content            []byte
	lines              []string
	findings           []symbol.Finding
	curClass           string
	namespace          string
	curMethod          string
	isReset            bool
	resetMethods       [][]string // the methods that reset each service of the current class (see resetMethodsOf)
	isReadonlyClass    bool
	isWorkerSafeClass  bool
	isWorkerSafeMethod bool
	readonlyProps      map[string]bool
	workerSafeProps    map[string]bool
	propertyTypes      map[string]string
	localVarTypes      map[string]string
	// containerVars are the services local variables were given by the Laravel container (see containerType)
	containerVars  map[string]string
	declaredProps  map[string]bool
	finallyCleaned map[string]bool
	// saveRestore is what the current method saves and puts back in a finally block
	saveRestore saveRestore
	// methodStops are the offsets of the last method read by stopsOf
	methodStops *methodStops
	// firstExits is where each block read so far may first be left (see exitsBefore)
	firstExits map[blockKey]uint
	// methodGuards indexes the cache guards of the method last looked at
	methodGuards *methodGuards
	// statics counts the static variables of the function last looked at
	statics staticsOf
	// inEndOfRequestListener is set in a kernel.response, kernel.finish_request or kernel.terminate listener
	inEndOfRequestListener bool
	// resetClassCalls are the calls on the dependencies of the current resettable class, and
	// resetClassArgs what their arguments pass (see reset_class_calls.go)
	resetClassCalls []resetClassCall
	resetClassArgs  []calleeArgs
	// doctrineEntityProps are the properties of the class that hold a Doctrine entity, by the name
	// the state rule gives them, and doctrineEntityOrder the order they are declared in
	doctrineEntityProps   map[string]*entityProp
	doctrineEntityOrder   []string
	localDoctrineEntities map[string]string
	classImports          map[uint]map[string]string
	// endOfRequestCleared maps the properties an end-of-request listener of the class empties to that listener
	endOfRequestCleared map[string]string
	mutated             map[string]mutationInfo
	// source holds what the rules made of the state changes of the file: a method calling into
	// the class does not report again what is settled here
	source SourceMarks
	// pass identifies this reading of the file among those the engine records
	pass uint64
	// finallyTakes are the array_pop(), array_shift() and unset() of an entry in a finally block, by
	// the byte offset of the property they shorten: true when it takes back an addition of the method
	finallyTakes map[int]bool
	// takenBack are the additions a finally block takes back, by byte offset: each pairs with one cleanup
	takenBack map[int]bool
	// tempDirVars are the locals of the method holding a path under sys_get_temp_dir(), and
	// fixedTempVars those holding the same path on every request
	tempDirVars, fixedTempVars map[string]bool
	// filesystemVars are the locals holding a Symfony Filesystem
	filesystemVars map[string]bool
	// settledProps are the properties, as Class::prop, whose writes the class answers for in
	// every method; unsets are the unset() of whole properties, which no rule reports
	settledProps map[string]bool
	unsets       []unsetNote
	resetted     map[string]bool
	// resetBy lists the reset methods that write each property
	resetBy         map[string][]string
	constructorOnly map[string]bool // private methods called by the constructor alone, in lower case
	// inConstructorHelper is set in one of them, its callbacks left aside: they may run later
	inConstructorHelper bool
	engine              Engine
	dependencies        []string
	nonSharedServices   NonSharedServiceMap
	localSharedVars     map[string]bool
	globalVars          map[string]bool // variables bound to the global scope by `global $x;` in the current function
	// localWrapperVars are locals holding a new object built around shared state (clone, new,
	// collect()): the local itself is fresh, the objects reached through it may not be.
	localWrapperVars map[string]bool
	namespaceScopes  []namespaceScope
	// namespaces are the namespaces of the file and the functions it imports, read when a method
	// first needs them
	namespaces *namespaceIndex
	// importScopes are the classes each namespace of the file imports, read when a class first uses a trait
	importScopes []importScope
	framework    string
}

type namespaceScope struct {
	startByte uint
	endByte   uint
	shadowed  map[string]bool
}

// NewVisitor creates a new instance of the PHPVisitor.
func NewVisitor(content []byte, engine Engine) *PHPVisitor {
	return &PHPVisitor{
		content:          content,
		lines:            strings.Split(string(content), "\n"),
		mutated:          make(map[string]mutationInfo),
		resetted:         make(map[string]bool),
		resetBy:          make(map[string][]string),
		readonlyProps:    make(map[string]bool),
		workerSafeProps:  make(map[string]bool),
		propertyTypes:    make(map[string]string),
		localVarTypes:    make(map[string]string),
		containerVars:    make(map[string]string),
		declaredProps:    make(map[string]bool),
		finallyCleaned:   make(map[string]bool),
		source:           SourceMarks{Writes: make(map[int]SourceMark), Calls: make(map[SourceCall]SourceMark)},
		pass:             passes.Add(1),
		settledProps:     make(map[string]bool),
		finallyTakes:     make(map[int]bool),
		takenBack:        make(map[int]bool),
		localSharedVars:  make(map[string]bool),
		localWrapperVars: make(map[string]bool),
		engine:           engine,
	}
}

func (v *PHPVisitor) SetDependencies(deps []string) {
	v.dependencies = deps
}

// SetNonSharedServices supplies the generic container-dump lookup of transient
// (shared: false) classes. Mutations inside such classes are skipped, mirroring
// the Symfony bridge's IsExplicitlyNonShared() signal for non-Symfony frameworks.
func (v *PHPVisitor) SetNonSharedServices(m NonSharedServiceMap) {
	v.nonSharedServices = m
}

func (v *PHPVisitor) Walk(n *sitter.Node) {
	v.collectNamespaceScopes(n)
	v.collectFileDoctrineEntities(n)
	v.walk(n)
}

func (v *PHPVisitor) Findings() []symbol.Finding {
	return v.findings
}

func (v *PHPVisitor) walk(n *sitter.Node) {
	if n == nil {
		return
	}
	nodeType := n.Kind()

	oldClass, oldMethod, oldIsRes, oldIsReadonly, oldReadonlyProps, oldDeclaredProps, oldIsWorkerSafeClass, oldIsWorkerSafeMethod, oldFinallyCleaned := v.curClass, v.curMethod, v.isReset, v.isReadonlyClass, v.readonlyProps, v.declaredProps, v.isWorkerSafeClass, v.isWorkerSafeMethod, v.finallyCleaned
	oldSaveRestore, oldEndOfRequest, oldCleared, oldLocalVarTypes := v.saveRestore, v.inEndOfRequestListener, v.endOfRequestCleared, v.localVarTypes
	oldDoctrineEntityProps, oldDoctrineEntityOrder := v.doctrineEntityProps, v.doctrineEntityOrder
	oldResetMethods, oldResetBy, oldConstructorOnly := v.resetMethods, v.resetBy, v.constructorOnly
	oldConstructorHelper := v.inConstructorHelper
	v.leaveListenerForCallback(nodeType)
	oldMutated, oldResetted, oldResetClassCalls, oldResetClassArgs := v.mutated, v.resetted, v.resetClassCalls, v.resetClassArgs
	leaveGlobalScope := v.enterGlobalScope(n)
	applyLocalType := func() {}
	v.forgetRebound(n, nodeType)

	switch nodeType {
	case "namespace_definition":
		v.handleNamespace(n)
	case "class_declaration", "trait_declaration", "anonymous_class", "interface_declaration":
		v.handleTypeDeclaration(n)
	case "method_declaration", "function_definition":
		v.handleMethodOrFunction(n, nodeType)
	case "assignment_expression", "augmented_assignment_expression":
		applyContainerVar := v.deferContainerVar(n)
		applyTypes := v.deferLocalType(n, func() { v.handleAssignment(n) })
		applyLocalType = func() { applyTypes(); applyContainerVar() }
		v.bindDestructuredGlobals(n)
	case "update_expression", "foreach_statement":
		v.handleMutation(n)
	case "unset_statement":
		v.handleUnset(n)
	case "exit_statement":
		// Not "exit" too: it is the anonymous keyword token inside exit_statement
		v.addExitFinding(n)
	case "name":
		v.handleBareExit(n)
	case "function_call_expression":
		v.recordContainerCall(n)
		v.handleFunctionCall(n)
	case "scoped_call_expression":
		v.recordContainerCall(n)
		v.handleGlobalStateNode(n, nodeType)
	case "member_call_expression":
		v.handleMethodCall(n)
	case "nullsafe_member_call_expression":
		// $this->router?->getContext(): only recorded in the call graph, for reachability. The
		// mutation rules keep to plain calls, as they did
		v.recordMethodCall(n)
	case "variable_name":
		v.handleVariable(n)
	case "static_variable_declaration":
		v.handleStaticVariableDeclaration(n)
	default:
		v.handleGlobalStateNode(n, nodeType)
	}

	for i := uint(0); i < n.ChildCount(); i++ {
		v.walk(n.Child(i))
	}

	switch nodeType {
	case "class_declaration", "trait_declaration", "anonymous_class":
		v.reportUnwrittenEntityProps()
		v.recordSourceMarks(n)
		if v.isReset {
			v.performResetCheck(n)
		}
		v.curClass, v.isReset, v.isReadonlyClass, v.readonlyProps, v.declaredProps, v.isWorkerSafeClass = oldClass, oldIsRes, oldIsReadonly, oldReadonlyProps, oldDeclaredProps, oldIsWorkerSafeClass
		v.resetMethods, v.resetBy, v.constructorOnly = oldResetMethods, oldResetBy, oldConstructorOnly
		v.endOfRequestCleared, v.doctrineEntityProps, v.doctrineEntityOrder = oldCleared, oldDoctrineEntityProps, oldDoctrineEntityOrder
		v.mutated, v.resetted, v.resetClassCalls, v.resetClassArgs = oldMutated, oldResetted, oldResetClassCalls, oldResetClassArgs
	case "method_declaration", "function_definition":
		v.curMethod, v.isWorkerSafeMethod, v.finallyCleaned = oldMethod, oldIsWorkerSafeMethod, oldFinallyCleaned
		v.saveRestore, v.localVarTypes = oldSaveRestore, oldLocalVarTypes
	}
	v.inEndOfRequestListener, v.inConstructorHelper = oldEndOfRequest, oldConstructorHelper
	leaveGlobalScope()
	applyLocalType()
}

func (v *PHPVisitor) handleStaticVariableDeclaration(n *sitter.Node) {
	// A closure returned to the caller gets its own static variables each time it is created
	switch {
	case inReturnedClosure(n):
	case v.isStatelessLocalStatic(n):
		v.markSource(n, SourceExempt)
	default:
		v.addFinding(n, symbol.RuleLocalStaticVariable, "Usage of local static variable is dangerous in Worker mode.", "Static variables persist across requests.", "ERROR")
	}
}

func (v *PHPVisitor) handleTypeDeclaration(n *sitter.Node) {
	if n.Kind() == "interface_declaration" {
		v.recordInterface(n)
		return
	}
	v.handleClass(n)
}

// enterGlobalScope gives each function its own set of `global` variables: `global $x;` binds $x in
// that function only, and an arrow function captures the enclosing variables by value. A closure
// keeps the ones it captures by reference (use (&$x)). Its local variables have their own types.
// The returned function restores the enclosing set and types.
func (v *PHPVisitor) enterGlobalScope(n *sitter.Node) func() {
	switch n.Kind() {
	case "anonymous_function", "arrow_function", "function_definition", "method_declaration":
	default:
		return func() {}
	}
	enclosing, enclosingTypes, enclosingVars := v.globalVars, v.localVarTypes, v.containerVars
	v.containerVars = v.containerVarsIn(n)
	v.globalVars = v.globalsCapturedByReference(n, enclosing)
	v.localVarTypes = v.localTypesIn(n)
	return func() {
		for _, name := range v.capturedByReference(n) {
			// The closure may have run or not: the variable has one type or the other
			if v.localVarTypes[name] != enclosingTypes[name] {
				delete(enclosingTypes, name)
			}
			if v.containerVars[name] != enclosingVars[name] {
				delete(enclosingVars, name)
			}
		}
		v.globalVars, v.localVarTypes, v.containerVars = enclosing, enclosingTypes, enclosingVars
	}
}

// localTypesIn copies the types of the local variables for a closure: what it assigns stays its
// own, and its parameters hide the variables of the same name.
func (v *PHPVisitor) localTypesIn(fn *sitter.Node) map[string]string {
	types := maps.Clone(v.localVarTypes)
	params := fn.ChildByFieldName("parameters")
	for i := uint(0); params != nil && i < params.NamedChildCount(); i++ {
		if name := params.NamedChild(i).ChildByFieldName("name"); name != nil {
			delete(types, v.getContent(name))
		}
	}
	return types
}

// deferLocalType runs handle, which records the type an assignment gives to a local variable, and
// puts the previous type back: the right side still reads the old value. The returned function
// applies the new type.
func (v *PHPVisitor) deferLocalType(assignment *sitter.Node, handle func()) func() {
	left := assignment.ChildByFieldName("left")
	if left == nil || left.Kind() != "variable_name" {
		handle()
		return func() {}
	}
	local := v.getContent(left)
	set := func(typeName string, known bool) {
		if known {
			v.localVarTypes[local] = typeName
		} else {
			delete(v.localVarTypes, local)
		}
	}
	before, hadType := v.localVarTypes[local]
	handle()
	after, hasType := v.localVarTypes[local]
	set(before, hadType)
	return func() { set(after, hasType) }
}

// globalsCapturedByReference lists the enclosing global variables in the use (&$x) of a closure.
func (v *PHPVisitor) globalsCapturedByReference(fn *sitter.Node, enclosing map[string]bool) map[string]bool {
	captured := make(map[string]bool)
	for _, name := range v.capturedByReference(fn) {
		if enclosing[name] {
			captured[name] = true
		}
	}
	return captured
}

// capturedByReference lists the variables in the use (&$x) of a closure.
func (v *PHPVisitor) capturedByReference(fn *sitter.Node) []string {
	var captured []string
	for i := uint(0); i < fn.NamedChildCount(); i++ {
		clause := fn.NamedChild(i)
		if clause.Kind() != "anonymous_function_use_clause" {
			continue
		}
		for j := uint(0); j < clause.NamedChildCount(); j++ {
			c := clause.NamedChild(j)
			if c.Kind() != "by_ref" {
				continue
			}
			if name := lastNamedChild(c); name != nil {
				captured = append(captured, v.getContent(name))
			}
		}
	}
	return captured
}

// handleGlobalStateNode handles the nodes that touch the process-wide scope: `global` declarations
// and static calls such as Locale::setDefault().
func (v *PHPVisitor) handleGlobalStateNode(n *sitter.Node, nodeType string) {
	switch nodeType {
	case "global_declaration":
		v.recordGlobalDeclaration(n)
	case "scoped_call_expression":
		v.handleStaticCall(n)
	case "reference_assignment_expression":
		v.handleGlobalReference(n)
	case "anonymous_function", "arrow_function":
		v.checkTempFileLeaks(n)
	}
}

// handleGlobalReference handles =& on the global scope. $GLOBALS['x'] = &$y writes the global entry.
// $x = &$y writes nothing: it makes $x another name of $y, so $x is bound to the global scope
// when $y is, and no longer is otherwise.
func (v *PHPVisitor) handleGlobalReference(n *sitter.Node) {
	left := n.ChildByFieldName("left")
	base := globalWriteBase(left)
	if base == nil {
		return
	}
	if left.Kind() != "variable_name" {
		if v.isGlobalVariable(base) {
			v.handleGlobalVariableWrite(base)
		}
		return
	}
	name := v.getContent(left)
	if source := globalWriteBase(n.ChildByFieldName("right")); source != nil && v.isGlobalVariable(source) {
		if v.globalVars == nil {
			v.globalVars = make(map[string]bool)
		}
		v.globalVars[name] = true
		return
	}
	if statement := n.Parent(); statement != nil && runsOnEveryPath(statement) {
		delete(v.globalVars, name)
	}
}

// bindDestructuredGlobals binds to the global scope the locals a destructuring makes another name
// of an entry of a global variable ([&$first] = $GLOBALS['hosts']), as =& does, and unbinds them
// when a destructuring on every path makes them another name of something else. It runs once the
// destructuring is handled: the binding writes nothing, what is written through the local does.
func (v *PHPVisitor) bindDestructuredGlobals(n *sitter.Node) {
	left := n.ChildByFieldName("left")
	if left == nil || left.Kind() != "list_literal" {
		return
	}
	source := globalWriteBase(n.ChildByFieldName("right"))
	global := source != nil && v.isGlobalVariable(source)
	if !global {
		if statement := n.Parent(); statement == nil || !runsOnEveryPath(statement) {
			return
		}
	}
	for _, target := range referenceTargets(left) {
		if target.Kind() != "variable_name" {
			continue
		}
		if !global {
			delete(v.globalVars, v.getContent(target))
			continue
		}
		if v.globalVars == nil {
			v.globalVars = make(map[string]bool)
		}
		v.globalVars[v.getContent(target)] = true
	}
}

// runsAtBoot reports code outside any function, or in a closure called right there: it runs once,
// when the file is loaded. A file-level closure given to a router or to
// frankenphp_handle_request() runs on requests.
func (v *PHPVisitor) runsAtBoot(n *sitter.Node) bool {
	if v.curMethod != "" {
		return false
	}
	for p := n.Parent(); p != nil; p = p.Parent() {
		if (p.Kind() == "anonymous_function" || p.Kind() == "arrow_function") && !v.runsOnTheSpot(p) {
			return false
		}
	}
	return true
}

func (v *PHPVisitor) recordMethodDeclaration(nodeType string) {
	if nodeType != "method_declaration" || v.curClass == "" || v.curMethod == "" || v.engine == nil {
		return
	}

	fullName := v.curClass
	if v.namespace != "" {
		fullName = v.namespace + "\\" + v.curClass
	}
	v.engine.RecordMethodDeclared(fullName, v.curMethod)
}

func (v *PHPVisitor) handleMethodOrFunction(n *sitter.Node, nodeType string) {
	if nameNode := n.ChildByFieldName("name"); nameNode != nil {
		v.curMethod = v.getContent(nameNode)
	}
	v.isWorkerSafeMethod = v.hasAttribute(n, "WorkerSafe")
	v.inEndOfRequestListener = nodeType == "method_declaration" && v.isEndOfRequestListener(n)
	v.inConstructorHelper = nodeType == "method_declaration" && v.constructorOnly[strings.ToLower(v.curMethod)]
	v.finallyCleaned = make(map[string]bool)
	v.localSharedVars = make(map[string]bool)
	v.localVarTypes = make(map[string]string)
	v.globalVars = make(map[string]bool)
	v.localWrapperVars = make(map[string]bool)
	v.preScanFinallyCleanups(n)
	v.saveRestore = v.scanSaveRestore(n)
	v.checkTempFileLeaks(n)
	v.recordMethodDeclaration(nodeType)
	if nodeType == "method_declaration" {
		v.checkUnsafeRestores(n)
		if v.engine != nil {
			v.recordMethodState(n)
		}
	}

	if nodeType == "method_declaration" && strings.ToLower(v.curMethod) == "__destruct" {
		fullName := v.curClass
		if v.namespace != "" {
			fullName = v.namespace + "\\" + v.curClass
		}
		isTransient := false
		if v.nonSharedServices[strings.TrimPrefix(fullName, "\\")] {
			isTransient = true
		} else if v.engine != nil && (v.engine.IsExplicitlyNonShared(fullName) || v.engine.IsSafeNamespace(fullName)) {
			isTransient = true
		}
		if !isTransient {
			v.addFinding(n, symbol.RuleMagicMethodDestruct, "Usage of __destruct() magic method is dangerous in Worker mode.", "Destructors on shared services are not invoked at the end of each request in Worker mode.", "ERROR")
		}
	}
}

func (v *PHPVisitor) handleNamespace(n *sitter.Node) {
	if nameNode := n.ChildByFieldName("name"); nameNode != nil {
		v.namespace = v.getContent(nameNode)
	}
}

func (v *PHPVisitor) handleClass(n *sitter.Node) {
	if nameNode := n.ChildByFieldName("name"); nameNode != nil {
		v.curClass = v.getContent(nameNode)
	} else {
		v.curClass = "AnonymousClass"
	}

	fullName := v.curClass
	if v.namespace != "" {
		fullName = v.namespace + "\\" + v.curClass
	}

	if v.engine != nil {
		v.engine.RecordClassAudited(fullName)
	}

	if n.Kind() == "class_declaration" {
		v.recordClassParent(n, fullName)
	}

	classText := strings.ToLower(string(v.content[n.StartByte():n.EndByte()]))
	headerEnd := strings.Index(classText, "{")
	if headerEnd == -1 {
		headerEnd = len(classText)
	}
	classHeader := classText[:headerEnd]

	// The service map says what the container resets between requests: implementing
	// ResetInterface only counts for classes it does not describe (parents, no bundle)
	if v.engine != nil && v.engine.HasServiceDefinition(fullName) {
		v.isReset = v.engine.IsResettable(fullName)
	} else {
		v.isReset = strings.Contains(classHeader, "resetinterface") || strings.Contains(classHeader, "resettableinterface")
		if !v.isReset && v.engine != nil {
			v.isReset = v.engine.IsResettable(fullName)
		}
	}
	v.resetMethods = v.resetMethodsOf(n, fullName)
	v.isReadonlyClass = strings.Contains(classHeader, "readonly")
	v.constructorOnly = v.scanConstructorOnlyMethods(n)

	v.mutated = make(map[string]mutationInfo)
	v.resetClassCalls, v.resetClassArgs = nil, nil
	v.resetted, v.resetBy = make(map[string]bool), make(map[string][]string)
	v.readonlyProps = make(map[string]bool)
	v.workerSafeProps = make(map[string]bool)
	v.propertyTypes = make(map[string]string)
	v.declaredProps = make(map[string]bool)
	v.doctrineEntityProps, v.doctrineEntityOrder = make(map[string]*entityProp), nil
	v.isWorkerSafeClass = v.hasAttribute(n, "WorkerSafe")

	v.scanReadonlyProps(n)
	v.scanPropertyTypes(n)
	if v.engine != nil && (n.Kind() == "class_declaration" || n.Kind() == "trait_declaration") {
		v.recordClassShape(n, fullName)
	}
	// Not traits: whether their properties persist depends on the classes using them,
	// which can be controllers or other per-request services
	if n.Kind() == "class_declaration" {
		v.checkStaleDependencies(n, fullName)
		v.checkDoctrineEntityState(n, fullName)
		v.checkMissingResetTag(n, fullName)
		v.checkDoctrineFlushState(n)
		v.scanEndOfRequestClears(n)
	} else {
		v.endOfRequestCleared = nil
	}
}

// recordClassParent extracts the single `extends` target from a class_declaration's
// base_clause child (if any) and reports it to the engine, resolving the name
// through the same use-import/namespace logic as property type-hints.
func (v *PHPVisitor) recordClassParent(n *sitter.Node, fullName string) {
	if v.engine == nil {
		return
	}
	for i := uint(0); i < n.ChildCount(); i++ {
		child := n.Child(i)
		if child.Kind() != "base_clause" {
			continue
		}
		if nameNode := child.NamedChild(0); nameNode != nil {
			v.engine.RecordClassParent(fullName, v.resolveFQCN(v.getContent(nameNode)))
		}
		return
	}
}

func (v *PHPVisitor) getClassBody(classNode *sitter.Node) *sitter.Node {
	if classNode == nil {
		return nil
	}
	body := classNode.ChildByFieldName("body")
	if body == nil {
		for i := 0; i < int(classNode.ChildCount()); i++ {
			child := classNode.Child(uint(i))
			if child.Kind() == "declaration_list" {
				return child
			}
		}
	}
	return body
}

func (v *PHPVisitor) scanReadonlyProps(classNode *sitter.Node) {
	body := v.getClassBody(classNode)
	if body == nil {
		return
	}

	for i := uint(0); i < body.ChildCount(); i++ {
		member := body.Child(i)
		// 1. Regular property declarations
		if member.Kind() == "property_declaration" {
			v.scanPropertyNode(member)
		}
		// 2. Constructor promotion
		if member.Kind() == "method_declaration" {
			nameNode := member.ChildByFieldName("name")
			if nameNode != nil && strings.ToLower(v.getContent(nameNode)) == "__construct" {
				params := member.ChildByFieldName("parameters")
				if params == nil {
					for i := 0; i < int(member.ChildCount()); i++ {
						child := member.Child(uint(i))
						if child.Kind() == "formal_parameters" {
							params = child
							break
						}
					}
				}
				if params != nil {
					for j := uint(0); j < params.ChildCount(); j++ {
						param := params.Child(j)
						if param.Kind() == "parameter_declaration" || param.Kind() == "property_promotion_parameter" || param.Kind() == "simple_parameter" {
							v.scanPropertyNode(param)
						}
					}
				}
			}
		}
	}
}

func (v *PHPVisitor) scanPropertyNode(n *sitter.Node) {
	isReadonly := false
	// Check for readonly modifier
	for j := uint(0); j < n.ChildCount(); j++ {
		child := n.Child(j)
		if (child.Kind() == "modifier" || child.Kind() == "readonly_modifier") && strings.Contains(v.getContent(child), "readonly") {
			isReadonly = true
			break
		}
	}

	isWorkerSafe := v.hasAttribute(n, "WorkerSafe")

	if isReadonly || isWorkerSafe {
		// For property_declaration, properties are in property_element
		// For parameter_declaration/property_promotion_parameter, look for variable_name child
		if n.Kind() == "property_declaration" {
			for j := uint(0); j < n.ChildCount(); j++ {
				child := n.Child(j)
				if child.Kind() == "property_element" {
					nameNode := child.ChildByFieldName("name")
					if nameNode != nil {
						propName := strings.TrimPrefix(v.getContent(nameNode), "$")
						if isReadonly {
							v.readonlyProps[propName] = true
						}
						if isWorkerSafe {
							v.workerSafeProps[propName] = true
						}
						v.declaredProps[propName] = true
					}
				}
			}
		} else {
			// Find the variable_name child
			for j := uint(0); j < n.ChildCount(); j++ {
				child := n.Child(j)
				if child.Kind() == "variable_name" {
					propName := strings.TrimPrefix(v.getContent(child), "$")
					if isReadonly {
						v.readonlyProps[propName] = true
					}
					if isWorkerSafe {
						v.workerSafeProps[propName] = true
					}
					v.declaredProps[propName] = true
					break
				}
			}
		}
	}
}

func (v *PHPVisitor) handleUnset(n *sitter.Node) {
	// unset($x) drops the local reference that `global $x;` created: later writes are local. Only
	// an unset run on every path does: one under a condition or in a loop may not have run
	for i := uint(0); i < n.NamedChildCount() && runsOnEveryPath(n); i++ {
		if c := n.NamedChild(i); c.Kind() == "variable_name" {
			delete(v.globalVars, v.getContent(c))
		}
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		// unset($this->items[$key]) takes an entry out of the property: a write like another
		if target := n.NamedChild(i); target.Kind() == "subscript_expression" {
			v.handlePropertyWrite(target, n)
		}
	}
	if !v.inResetMethod() {
		v.noteUnset(n)
		return
	}

	for i := uint(0); i < n.ChildCount(); i++ {
		child := n.Child(i)
		if child.Kind() == "member_access_expression" {
			obj := child.ChildByFieldName("object")
			if obj != nil && strings.Contains(v.getContent(obj), "$this") {
				nameNode := child.ChildByFieldName("name")
				if nameNode != nil {
					prop := v.getContent(nameNode)
					v.noteReset(prop)
				}
			}
		}
	}
}

type dangerousFuncRule struct {
	msg       string
	hint      string
	needsArgs bool
}

// processStateStaticCalls are the static methods that change the PHP process, keyed by lowercased
// "class::method" (the class without its leading backslash).
var processStateStaticCalls = map[string]dangerousFuncRule{
	"locale::setdefault": {
		msg:  "Method 'Locale::setDefault' modifies the global PHP process state.",
		hint: "The default ICU locale persists across requests in Worker mode: pass the locale explicitly (NumberFormatter, IntlDateFormatter, Collator) instead.",
	},
	"carbon\\carbon::settestnow": {
		msg:  "Method 'Carbon::setTestNow' modifies the global Carbon test clock.",
		hint: "Mocked test time persists across requests in Worker mode. Reset it with Carbon::setTestNow() in a finally block or inject ClockInterface instead.",
	},
	"carbon\\carbonimmutable::settestnow": {
		msg:  "Method 'CarbonImmutable::setTestNow' modifies the global Carbon test clock.",
		hint: "Mocked test time persists across requests in Worker mode. Reset it with CarbonImmutable::setTestNow() in a finally block or inject ClockInterface instead.",
	},
	"carbon\\carbon::setlocale": {
		msg:       "Method 'Carbon::setLocale' modifies the global Carbon locale.",
		hint:      "Global Carbon locale changes persist across requests in Worker mode. Pass the locale per instance (->locale($locale)) instead.",
		needsArgs: true,
	},
	"carbon\\carbonimmutable::setlocale": {
		msg:       "Method 'CarbonImmutable::setLocale' modifies the global Carbon locale.",
		hint:      "Global Carbon locale changes persist across requests in Worker mode. Pass the locale per instance (->locale($locale)) instead.",
		needsArgs: true,
	},
	"illuminate\\support\\carbon::settestnow": {
		msg:  "Method 'Carbon::setTestNow' modifies the global Carbon test clock.",
		hint: "Mocked test time persists across requests in Worker mode. Reset it with Carbon::setTestNow() in a finally block or inject ClockInterface instead.",
	},
	"illuminate\\support\\carbon::setlocale": {
		msg:       "Method 'Carbon::setLocale' modifies the global Carbon locale.",
		hint:      "Global Carbon locale changes persist across requests in Worker mode. Pass the locale per instance (->locale($locale)) instead.",
		needsArgs: true,
	},
	"illuminate\\support\\facades\\date::settestnow": {
		msg:  "Method 'Date::setTestNow' modifies the global Carbon test clock.",
		hint: "Mocked test time persists across requests in Worker mode. Reset it with Date::setTestNow() in a finally block or inject ClockInterface instead.",
	},
	"illuminate\\support\\facades\\date::setlocale": {
		msg:       "Method 'Date::setLocale' modifies the global Carbon locale.",
		hint:      "Global Carbon locale changes persist across requests in Worker mode. Pass the locale per instance (->locale($locale)) instead.",
		needsArgs: true,
	},
	"symfony\\component\\clock\\clock::set": {
		msg:       "Method 'Clock::set' modifies the global clock.",
		hint:      "Replacing the global Clock instance persists across requests in Worker mode. Inject ClockInterface instead of mutating the global clock.",
		needsArgs: true,
	},
}

var dangerousFunctions = map[string]dangerousFuncRule{
	"locale_set_default": {
		msg:  "Function 'locale_set_default' modifies the global PHP process state.",
		hint: "The default ICU locale persists across requests in Worker mode: pass the locale explicitly (NumberFormatter, IntlDateFormatter, Collator) instead.",
	},
	"date_default_timezone_set": {
		msg:  "Function 'date_default_timezone_set' modifies the global PHP process state.",
		hint: "This change will persist across requests in Worker mode and might affect other users.",
	},
	"ini_set": {
		msg:  "Function 'ini_set' modifies the global PHP process state.",
		hint: "This change will persist across requests in Worker mode and might affect other users.",
	},
	"setlocale": {
		msg:  "Function 'setlocale' modifies the global PHP process state.",
		hint: "This change will persist across requests in Worker mode and might affect other users.",
	},
	"error_reporting": {
		msg:  "Function 'error_reporting' modifies the global PHP process state.",
		hint: "This change will persist across requests in Worker mode and might affect other users.",
	},
	"putenv": {
		msg:  "Function 'putenv' modifies the global PHP process state.",
		hint: "This change will persist across requests in Worker mode and might affect other users.",
	},
	"chdir": {
		msg:  "Function 'chdir' modifies the global PHP process working directory.",
		hint: "Changing working directory persists across requests in Worker mode. Use absolute paths instead of chdir().",
	},
	"umask": {
		msg:       "Function 'umask' modifies the global PHP process file creation mask.",
		hint:      "File creation mask changes persist across requests in Worker mode. Explicitly set file permissions with chmod() instead.",
		needsArgs: true,
	},
	"mb_internal_encoding": {
		msg:       "Function 'mb_internal_encoding' modifies the global PHP process multibyte encoding.",
		hint:      "Encoding changes persist across requests in Worker mode. Pass explicit encoding parameters to mb_* functions instead.",
		needsArgs: true,
	},
	"mb_regex_encoding": {
		msg:       "Function 'mb_regex_encoding' modifies the global PHP process multibyte regex encoding.",
		hint:      "Encoding changes persist across requests in Worker mode. Pass explicit encoding parameters to mb_ereg_* functions instead.",
		needsArgs: true,
	},
	"bcscale": {
		msg:       "Function 'bcscale' modifies the global BCMath default precision.",
		hint:      "Default precision changes persist across requests in Worker mode. Pass explicit scale parameters to bc* functions instead.",
		needsArgs: true,
	},
	"set_error_handler": {
		msg:  "Function 'set_error_handler' modifies global process error handlers.",
		hint: "Custom error handlers persist across requests in Worker mode and bypass framework error handling. Rely on Symfony error listeners instead.",
	},
	"set_exception_handler": {
		msg:  "Function 'set_exception_handler' modifies global process exception handlers.",
		hint: "Custom exception handlers persist across requests in Worker mode and bypass framework error handling. Rely on Symfony exception listeners instead.",
	},
	"register_shutdown_function": {
		msg:  "Function 'register_shutdown_function' registers a process-level shutdown handler.",
		hint: "Shutdown functions are deferred until worker process termination or accumulate across requests in Worker mode. Use Symfony kernel terminate events instead.",
	},
	"gc_disable": {
		msg:  "Function 'gc_disable' modifies the global PHP garbage collector.",
		hint: "Disabling the cyclic garbage collector will cause memory to accumulate indefinitely in Worker mode. Keep GC enabled or run gc_collect_cycles() explicitly.",
	},
	"header": {
		msg:  "Function 'header' directly mutates SAPI HTTP output headers.",
		hint: "Direct header output bypasses Symfony Response lifecycle and leaks into SAPI stream in Worker mode. Use Symfony Response object headers instead.",
	},
	"header_remove": {
		msg:  "Function 'header_remove' directly mutates SAPI HTTP output headers.",
		hint: "Direct header removal bypasses Symfony Response lifecycle and mutates SAPI headers in Worker mode. Manage headers on the Symfony Response object instead.",
	},
	"http_response_code": {
		msg:       "Function 'http_response_code' directly mutates SAPI HTTP response status.",
		hint:      "Direct response code changes bypass Symfony Response lifecycle and persist across requests in Worker mode. Use Symfony Response object status code instead.",
		needsArgs: true,
	},
	"setcookie": {
		msg:       "Function 'setcookie' directly mutates SAPI HTTP output cookies.",
		hint:      "Direct cookie output bypasses Symfony Response lifecycle and leaks into SAPI headers in Worker mode. Attach cookies to the Symfony Response ($response->headers->setCookie(...)) instead.",
		needsArgs: true,
	},
	"setrawcookie": {
		msg:       "Function 'setrawcookie' directly mutates SAPI HTTP output cookies.",
		hint:      "Direct cookie output bypasses Symfony Response lifecycle and leaks into SAPI headers in Worker mode. Attach cookies to the Symfony Response ($response->headers->setCookie(...)) instead.",
		needsArgs: true,
	},
	"stream_wrapper_register": {
		msg:       "Function 'stream_wrapper_register' registers a process-wide PHP stream wrapper.",
		hint:      "Custom stream wrappers persist across requests in Worker mode and fail on duplicate registration. Register stream wrappers once at boot instead.",
		needsArgs: true,
	},
	"stream_wrapper_unregister": {
		msg:       "Function 'stream_wrapper_unregister' unregisters a process-wide PHP stream wrapper.",
		hint:      "Unregistering a stream wrapper affects every subsequent request in Worker mode. Keep stream wrappers stable after boot.",
		needsArgs: true,
	},
	"stream_context_set_default": {
		msg:       "Function 'stream_context_set_default' modifies the process-wide default stream context.",
		hint:      "Default stream context options persist across requests in Worker mode. Pass a per-call stream_context_create() context or use an HTTP client instead.",
		needsArgs: true,
	},
	"libxml_use_internal_errors": {
		msg:       "Function 'libxml_use_internal_errors' modifies the global libxml error buffer.",
		hint:      "Enabling internal libxml errors persists across requests and accumulates errors in memory in Worker mode. Save the previous state and call libxml_clear_errors() and libxml_use_internal_errors($prev) in a finally block.",
		needsArgs: true,
	},
	"ob_start": {
		msg:  "Function 'ob_start' opens an output buffer on the worker process.",
		hint: "An unclosed output buffer leaks onto subsequent requests on the same worker if an exception is thrown. Always close the buffer (ob_end_clean(), ob_get_clean(), ob_end_flush(), or ob_get_flush()) inside a finally block.",
	},
	"session_start": {
		msg:  "Function 'session_start' directly manipulates native PHP session state.",
		hint: "Native session functions bypass Symfony Session management and leak session locks or data across requests in Worker mode. Inject Symfony's Request::getSession() instead.",
	},
	"session_destroy": {
		msg:  "Function 'session_destroy' directly manipulates native PHP session state.",
		hint: "Native session functions bypass Symfony Session management and leak session locks or data across requests in Worker mode. Inject Symfony's Request::getSession() instead.",
	},
	"session_id": {
		msg:       "Function 'session_id' directly manipulates native PHP session state.",
		hint:      "Native session functions bypass Symfony Session management and leak session locks or data across requests in Worker mode. Inject Symfony's Request::getSession() instead.",
		needsArgs: true,
	},
}

func (v *PHPVisitor) addExitFinding(n *sitter.Node) {
	v.addFinding(n, symbol.RuleExecutionTerminator, "Usage of exit/die is forbidden in Worker mode.", v.hint("exit", "Use Symfony response or exceptions instead."), "ERROR")
}

// bareExitParents are the expression contexts where tree-sitter-php parses a bare `die;`
// (or `exit;` inside an expression, e.g. `fopen($f) or exit;`) as a plain name.
var bareExitParents = map[string]bool{
	"expression_statement":     true,
	"binary_expression":        true,
	"conditional_expression":   true,
	"assignment_expression":    true,
	"parenthesized_expression": true,
	"return_statement":         true,
	"argument":                 true,
	"arrow_function":           true,
}

// handleBareExit reports a bare `die`/`exit` used as an expression, which tree-sitter-php parses as a name.
func (v *PHPVisitor) handleBareExit(n *sitter.Node) {
	parent := n.Parent()
	if parent == nil || !bareExitParents[parent.Kind()] {
		return
	}
	switch strings.ToLower(v.getContent(n)) {
	case "die", "exit":
		v.addExitFinding(n)
	}
}

func (v *PHPVisitor) handleFunctionCall(n *sitter.Node) {
	// sort($this->items), preg_match($pattern, $subject, $this->matches): the argument is written
	for _, written := range v.byRefStateArguments(n) {
		v.handlePropertyWrite(written, n)
	}

	nameNode := n.ChildByFieldName("function")
	if nameNode == nil {
		nameNode = n.ChildByFieldName("name")
	}

	if nameNode == nil {
		return
	}

	rawName := v.getContent(nameNode)
	isFullyQualified := strings.HasPrefix(rawName, "\\")
	name := strings.ToLower(rawName)
	name = strings.TrimPrefix(name, "\\")

	// tree-sitter-php parses die(...) (and exit(...) as a PHP 8.4 function) as a call
	if name == "die" || name == "exit" {
		v.addExitFinding(n)
		return
	}

	rule, exists := v.processStateRule(n, name, isFullyQualified)
	if !exists {
		return
	}
	if v.savesOrRestores(n) {
		v.markSource(n, SourceExempt)
		return
	}

	v.addFinding(n, symbol.RuleProcessStateMutation, rule.msg, v.hint(name, rule.hint), "WARNING")
}

// processStateRule returns the rule of a call to a function that changes the PHP process
// (ini_set(), date_default_timezone_set()). name is the lowercased function name without its
// leading backslash. An unqualified call shadowed by a function of the current namespace, or a
// getter call such as mb_internal_encoding() with no argument, does not match.
func (v *PHPVisitor) processStateRule(n *sitter.Node, name string, isFullyQualified bool) (dangerousFuncRule, bool) {
	rule, exists := dangerousFunctions[name]
	if !exists {
		return rule, false
	}

	// Unqualified call shadowed by use function or local function definition in the current namespace scope
	shadowed := v.getShadowedFunctions(n.StartByte())
	if !isFullyQualified && shadowed != nil && shadowed[name] {
		return rule, false
	}

	// ini_set(...) only creates a callable
	if hasVariadicPlaceholder(n) || (rule.needsArgs && countArguments(n) == 0) {
		return rule, false
	}
	return rule, true
}

func (v *PHPVisitor) getShadowedFunctions(pos uint) map[string]bool {
	for _, sc := range v.namespaceScopes {
		if pos >= sc.startByte && pos < sc.endByte {
			return sc.shadowed
		}
	}
	return nil
}

func (v *PHPVisitor) collectNamespaceScopes(root *sitter.Node) {
	if root == nil {
		return
	}

	totalLen := uint(len(v.content))

	var nsNodes []*sitter.Node
	for i := uint(0); i < root.ChildCount(); i++ {
		child := root.Child(i)
		if child.Kind() == "namespace_definition" {
			nsNodes = append(nsNodes, child)
		}
	}

	if len(nsNodes) == 0 {
		scope := namespaceScope{
			startByte: 0,
			endByte:   totalLen,
			shadowed:  make(map[string]bool),
		}
		v.scanScopeShadows(root, scope.shadowed)
		v.namespaceScopes = []namespaceScope{scope}
		return
	}

	isBracketed := false
	for _, ns := range nsNodes {
		for i := uint(0); i < ns.ChildCount(); i++ {
			if ns.Child(i).Kind() == "compound_statement" {
				isBracketed = true
				break
			}
		}
		if isBracketed {
			break
		}
	}

	if isBracketed {
		for _, ns := range nsNodes {
			scope := namespaceScope{
				startByte: ns.StartByte(),
				endByte:   ns.EndByte(),
				shadowed:  make(map[string]bool),
			}
			v.scanScopeShadows(ns, scope.shadowed)
			v.namespaceScopes = append(v.namespaceScopes, scope)
		}
		return
	}

	for i, ns := range nsNodes {
		start := ns.StartByte()
		if i == 0 {
			start = 0
		}
		end := totalLen
		if i+1 < len(nsNodes) {
			end = nsNodes[i+1].StartByte()
		}

		scope := namespaceScope{
			startByte: start,
			endByte:   end,
			shadowed:  make(map[string]bool),
		}
		for j := uint(0); j < root.ChildCount(); j++ {
			child := root.Child(j)
			if child.StartByte() >= start && child.StartByte() < end {
				v.scanScopeShadows(child, scope.shadowed)
			}
		}
		v.namespaceScopes = append(v.namespaceScopes, scope)
	}
}

func (v *PHPVisitor) scanScopeShadows(n *sitter.Node, shadowed map[string]bool) {
	if n == nil {
		return
	}

	var scan func(curr *sitter.Node, inClass bool)
	scan = func(curr *sitter.Node, inClass bool) {
		if curr == nil {
			return
		}
		kind := curr.Kind()
		switch kind {
		case "class_declaration", "trait_declaration", "interface_declaration", "enum_declaration", "anonymous_class":
			inClass = true
		case "function_definition":
			if !inClass {
				nameNode := curr.ChildByFieldName("name")
				if nameNode != nil {
					shadowed[strings.ToLower(v.getContent(nameNode))] = true
				}
			}
		case "namespace_use_declaration":
			v.extractFunctionUse(curr, shadowed)
		}

		for i := uint(0); i < curr.ChildCount(); i++ {
			scan(curr.Child(i), inClass)
		}
	}

	scan(n, false)
}

func (v *PHPVisitor) extractFunctionUse(n *sitter.Node, shadowed map[string]bool) {
	isDeclFunction := false
	for i := uint(0); i < n.ChildCount(); i++ {
		if n.Child(i).Kind() == "function" {
			isDeclFunction = true
			break
		}
	}

	processClause := func(clause *sitter.Node) {
		isClauseFunction := isDeclFunction
		for i := uint(0); i < clause.ChildCount(); i++ {
			if clause.Child(i).Kind() == "function" {
				isClauseFunction = true
				break
			}
		}
		if !isClauseFunction {
			return
		}

		aliasNode := clause.ChildByFieldName("alias")
		if aliasNode != nil {
			shadowed[strings.ToLower(v.getContent(aliasNode))] = true
			return
		}
		for i := uint(0); i < clause.ChildCount(); i++ {
			if clause.Child(i).Kind() == "as" {
				for j := i + 1; j < clause.ChildCount(); j++ {
					if clause.Child(j).Kind() == "name" {
						shadowed[strings.ToLower(v.getContent(clause.Child(j)))] = true
						return
					}
				}
			}
		}

		for i := uint(0); i < clause.ChildCount(); i++ {
			child := clause.Child(i)
			// use function array_map; imports the global function itself: nothing is shadowed.
			// In a group (use function App\Helper\{umask}), the name is under the group prefix.
			if child.Kind() == "name" {
				if clause.Parent() != nil && clause.Parent().Kind() == "namespace_use_group" {
					shadowed[strings.ToLower(v.getContent(child))] = true
				}
				return
			}
			if child.Kind() == "qualified_name" {
				parts := strings.Split(strings.TrimPrefix(v.getContent(child), "\\"), "\\")
				if len(parts) > 1 {
					shadowed[strings.ToLower(parts[len(parts)-1])] = true
				}
				return
			}
		}
	}

	var findClauses func(curr *sitter.Node)
	findClauses = func(curr *sitter.Node) {
		if curr.Kind() == "namespace_use_clause" {
			processClause(curr)
			return
		}
		for i := uint(0); i < curr.ChildCount(); i++ {
			findClauses(curr.Child(i))
		}
	}
	findClauses(n)
}

func countArguments(n *sitter.Node) int {
	argsNode := n.ChildByFieldName("arguments")
	if argsNode == nil {
		return 0
	}
	count := 0
	for i := uint(0); i < argsNode.ChildCount(); i++ {
		if argsNode.Child(i).Kind() == "argument" {
			count++
		}
	}
	return count
}

func (v *PHPVisitor) handleVariable(n *sitter.Node) {
	name := v.getContent(n)
	if isSuperglobal(name) && !v.isEnvRead(n) && !v.savesOrRestores(n) {
		v.addFinding(n, symbol.RuleSuperglobalsUsage, fmt.Sprintf("Usage of PHP Superglobal %s is discouraged in Worker mode.", name), v.hint("superglobal", "Use the Symfony Request object ($request->query, $request->request, etc.) instead."), "WARNING")
	}
}

func isSuperglobal(name string) bool {
	switch name {
	case "$_GET", "$_POST", "$_SESSION", "$_SERVER", "$_FILES", "$_COOKIE", "$_REQUEST", "$_ENV":
		return true
	}
	return false
}

func (v *PHPVisitor) handleMutation(n *sitter.Node) {
	if n == nil || rebindsALocal(n) {
		return
	}
	// The global scope outlives the object: a readonly class or a constructor writing it still
	// changes the worker's state, so this check comes before the instance-state exclusions
	if base := globalWriteBase(n); base != nil && v.isGlobalVariable(base) {
		v.handleGlobalVariableWrite(base)
		return
	}
	if v.skipsMutations() {
		if v.inConstructorHelper {
			v.markSource(n, SourceExempt)
		}
		return
	}
	if targets := writeTargets(n); targets != nil {
		// A destructuring, a reference or a foreach writes each of its targets
		for _, target := range targets {
			v.handleMutation(target)
		}
		v.handlePropertyWrite(v.iteratedByReference(n), n)
		return
	}

	fullName := v.curClass
	if v.namespace != "" {
		fullName = v.namespace + "\\" + v.curClass
	}

	switch n.Kind() {
	case "member_access_expression":
		// A transient (shared: false) service's instance state never outlives a request. Its
		// static properties belong to the class and do, so static writes are still checked.
		if !v.isTransientClass(fullName) {
			v.handleMemberAccess(n)
		}
	case "subscript_expression":
		if n.ChildCount() > 0 {
			v.handleMutation(n.Child(0))
		}
	case "scoped_property_access_expression":
		v.handleScopedAccess(n)
	case "update_expression":
		for i := uint(0); i < n.ChildCount(); i++ {
			c := n.Child(i)
			if c.Kind() != "++" && c.Kind() != "--" {
				v.handleMutation(c)
			}
		}
	}
}

// handlePropertyWrite reports a property written without being assigned, on the property itself:
// that is where the summary of the method locates the change. statement is the call, the unset()
// or the foreach that writes it.
func (v *PHPVisitor) handlePropertyWrite(target, statement *sitter.Node) {
	for target != nil && target.Kind() == "subscript_expression" {
		target = target.Child(0)
	}
	if target == nil || (target.Kind() != "member_access_expression" && target.Kind() != "scoped_property_access_expression") {
		return
	}
	switch {
	case v.inResetMethod():
		// Sorting a property or dropping one entry empties nothing: reset() still owes it a reset
		v.markSource(target, SourceExempt)
	case v.isIgnoredLine(statement):
		// The property may sit lines below the @igor-ignore that covers its statement
		v.markSource(target, SourceAccepted)
	default:
		v.handleMutation(target)
	}
}

// iteratedByReference returns what a foreach iterates when it binds a variable by reference
// (foreach ($this->lines as &$line)): the loop writes it in place. Nil for any other node.
func (v *PHPVisitor) iteratedByReference(n *sitter.Node) *sitter.Node {
	if n.Kind() != "foreach_statement" || n.ChildCount() <= 2 || !v.collectVariables(n, map[string]bool{}) {
		return nil
	}
	return n.Child(2)
}

// reportGlobalTargets reports the global variables written by an exempt destructuring
// ([$this->items, $tenant] = [[], $value] in clear()): the exemption covers the emptied
// properties, not the global scope.
func (v *PHPVisitor) reportGlobalTargets(left *sitter.Node) {
	if left == nil || left.Kind() != "list_literal" {
		return
	}
	for _, target := range destructuringTargets(left) {
		if target.Kind() == "list_literal" {
			v.reportGlobalTargets(target)
			continue
		}
		if base := globalWriteBase(target); base != nil && v.isGlobalVariable(base) {
			v.handleGlobalVariableWrite(base)
		}
	}
}

// globalWriteBase returns the variable a write target starts from ($x, $x['a']['b']), or nil.
func globalWriteBase(n *sitter.Node) *sitter.Node {
	for n != nil && n.Kind() == "subscript_expression" {
		n = n.Child(0)
	}
	if n != nil && n.Kind() == "variable_name" {
		return n
	}
	return nil
}

// isGlobalVariable reports $GLOBALS and the variables bound by `global $x;` in the current function.
func (v *PHPVisitor) isGlobalVariable(n *sitter.Node) bool {
	name := v.getContent(n)
	return name == "$GLOBALS" || v.globalVars[name]
}

// recordGlobalDeclaration remembers the variables that `global $a, $b;` binds to the global scope:
// a later write to them in the same function changes the worker's global state.
func (v *PHPVisitor) recordGlobalDeclaration(n *sitter.Node) {
	if v.globalVars == nil {
		v.globalVars = make(map[string]bool)
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if c := n.NamedChild(i); c.Kind() == "variable_name" {
			v.globalVars[v.getContent(c)] = true
		}
	}
}

// handleGlobalVariableWrite reports a write to the global scope, through $GLOBALS['x'] or a variable
// declared `global`: the worker script keeps its global variables from one request to the next.
func (v *PHPVisitor) handleGlobalVariableWrite(n *sitter.Node) {
	name := v.getContent(n)
	// reset() is the cleanup
	if v.inResetMethod() || v.runsAtBoot(n) {
		return
	}
	target := name
	if name == "$GLOBALS" {
		// $GLOBALS['tenant'] = ...: name the entry written
		if p := n.Parent(); p != nil && p.Kind() == "subscript_expression" && p.ChildCount() > 2 {
			target = v.getContent(p)
		}
	}
	where := v.curMethod + "()"
	if v.curMethod == "" {
		where = "a closure"
	} else if v.curClass != "" {
		where = v.curClass + "::" + where
	}
	msg := fmt.Sprintf("Mutation of global variable '%s' in %s", target, where)
	v.addFinding(n, symbol.RuleStateMutation, msg, "Global variables persist across requests in Worker mode.", "ERROR")
}

// handleStaticCall reports static calls that change the PHP process, such as Locale::setDefault() or Carbon::setTestNow().
func (v *PHPVisitor) handleStaticCall(n *sitter.Node) {
	key, rule, exists := v.processStateStaticRule(n)
	if !exists {
		return
	}
	if v.savesOrRestores(n) {
		v.markSource(n, SourceExempt)
		return
	}
	v.addFinding(n, symbol.RuleProcessStateMutation, rule.msg, v.hint(key, rule.hint), "WARNING")
}

// processStateStaticRule returns the rule of a static call that mutates global PHP process state.
func (v *PHPVisitor) processStateStaticRule(n *sitter.Node) (string, dangerousFuncRule, bool) {
	scope := n.ChildByFieldName("scope")
	nameNode := n.ChildByFieldName("name")
	if scope == nil || nameNode == nil || (scope.Kind() != "name" && scope.Kind() != "qualified_name") {
		return "", dangerousFuncRule{}, false
	}
	class := strings.TrimPrefix(strings.ToLower(v.resolveFQCN(v.getContent(scope))), "\\")
	method := strings.ToLower(v.getContent(nameNode))
	key := class + "::" + method
	rule, exists := processStateStaticCalls[key]
	// Locale::setDefault(...) only creates a callable
	if !exists || hasVariadicPlaceholder(n) || (rule.needsArgs && countArguments(n) == 0) {
		return "", dangerousFuncRule{}, false
	}
	return key, rule, true
}

// skipsMutations reports code whose writes are not reported: a readonly class, a constructor
// (it sets the initial state), code outside a method, or a class of a safe namespace.
func (v *PHPVisitor) skipsMutations() bool {
	if v.isReadonlyClass || v.curMethod == "__construct" || v.inConstructorHelper || (v.curMethod == "" && v.curClass != "AnonymousClass" && v.curClass != "") {
		return true
	}
	fullName := v.curClass
	if v.namespace != "" {
		fullName = v.namespace + "\\" + v.curClass
	}
	return v.engine != nil && v.engine.IsSafeNamespace(fullName)
}

// rebindsALocal reports a local a destructuring binds by reference ([&$first] = $rows): it makes
// the name point elsewhere and writes nothing through what the name pointed to before.
func rebindsALocal(n *sitter.Node) bool {
	if n.Kind() != "by_ref" || n.Parent() == nil || n.Parent().Kind() != "list_literal" {
		return false
	}
	target := lastNamedChild(n)
	return target != nil && target.Kind() == "variable_name"
}

// writeTargets lists what a write node writes when it writes several things at once, or nil:
// the targets of a destructuring ([$this->a, $this->b] = ..., list(), keyed forms), of a reference
// ([&$this->a] = ...) and of a foreach (foreach ($rows as $this->current)).
func writeTargets(n *sitter.Node) []*sitter.Node {
	switch n.Kind() {
	case "list_literal":
		return destructuringTargets(n)
	case "foreach_statement":
		return foreachTargets(n)
	case "by_ref":
		if target := lastNamedChild(n); target != nil {
			return []*sitter.Node{target}
		}
		return []*sitter.Node{}
	}
	return nil
}

// isTransientClass reports whether the container dump registers the class as a non-shared service.
func (v *PHPVisitor) isTransientClass(fullName string) bool {
	return v.nonSharedServices[strings.TrimPrefix(fullName, "\\")] ||
		(v.engine != nil && v.engine.IsExplicitlyNonShared(fullName))
}

func (v *PHPVisitor) handleMemberAccess(n *sitter.Node) {
	obj := n.ChildByFieldName("object")
	if obj == nil {
		return
	}

	objContent := v.getContent(obj)
	switch {
	case strings.Contains(objContent, "$this"):
		nameNode := n.ChildByFieldName("name")
		if nameNode != nil {
			v.logMutation(n, v.getContent(nameNode), false)
		}
	case obj.Kind() == "member_access_expression" || obj.Kind() == "subscript_expression":
		v.handleMutation(obj)
	}
}

// handleAssignment handles variable assignments and tracks variables holding references to shared dependencies/services.
func (v *PHPVisitor) handleAssignment(n *sitter.Node) {
	if n == nil {
		return
	}

	left := n.ChildByFieldName("left")
	right := n.ChildByFieldName("right")

	// Writes that cannot carry state from one request to the next (#105)
	if v.isExemptWrite(n, left, right) {
		v.markExempt(n, left)
		v.reportGlobalTargets(left)
		return
	}

	// Standard mutation detection on left side
	if left != nil {
		if v.inConstructorHelper {
			v.markExempt(n, left)
		}
		before := len(v.findings)
		v.handleMutation(left)
		v.tagKeyedCacheWrite(n, left, before)
	}

	// Dynamic local shared variable tracking
	if left != nil && right != nil {
		leftContent := v.getContent(left)
		rightContent := v.getContent(right)

		// If the left side is a simple variable (e.g. $entityManager)
		if strings.HasPrefix(leftContent, "$") && !strings.Contains(leftContent, "->") && !strings.Contains(leftContent, "[") {
			leftLower := strings.ToLower(leftContent)
			rightLower := strings.ToLower(rightContent)

			v.trackLocalType(leftContent, right, n.Kind() == "assignment_expression")

			if v.isTransientOrEphemeral(leftContent, leftLower, rightLower, rightContent, right) {
				return
			}

			if v.isRightSideShared(right) {
				v.localSharedVars[leftContent] = true
			} else if v.mayWrapSharedState(right, v.isRightSideShared) {
				v.localWrapperVars[leftContent] = true
			}
		}
	}
}

// trackLocalType records the type an assignment gives to a local variable. After a plain one,
// whatever the variable held before is gone, even when the new type is unknown.
func (v *PHPVisitor) trackLocalType(local string, right *sitter.Node, plain bool) {
	typeName := ""
	switch right.Kind() {
	case "member_access_expression":
		if propName, ok := v.isPropertyFetchOnThis(right); ok {
			typeName, _ = v.propertyType(propName)
		}
	case "variable_name":
		typeName = v.localVarTypes[v.getContent(right)]
	case "scoped_call_expression":
		if retType := v.staticCallReturnType(right); retType != "" {
			typeName = "\\" + retType
		}
	case "member_call_expression", "nullsafe_member_call_expression":
		// isTransientOrEphemeral resolves the type of the call, which may need the one the variable
		// has now: $rows = $rows->sort() mostly keeps it
		if v.startsFrom(right, local) {
			return
		}
	}
	if plain {
		delete(v.localVarTypes, local)
	}
	if typeName != "" {
		v.localVarTypes[local] = typeName
	}
}

// startsFrom reports a chain of method calls made on a local variable: $rows->sort()->map().
func (v *PHPVisitor) startsFrom(call *sitter.Node, local string) bool {
	for call != nil && (call.Kind() == "member_call_expression" || call.Kind() == "nullsafe_member_call_expression") {
		call = call.ChildByFieldName("object")
	}
	return call != nil && v.getContent(call) == local
}

func isQueryBuilderOrExpression(leftLower, rightLower string) bool {
	return strings.Contains(rightLower, "querybuilder") ||
		strings.Contains(rightLower, "->expr(") ||
		strings.Contains(rightLower, "->orx(") ||
		strings.Contains(rightLower, "->andx(") ||
		strings.Contains(leftLower, "querybuilder") ||
		strings.Contains(leftLower, "expr")
}

func (v *PHPVisitor) isTransientOrEphemeral(leftContent, leftLower, rightLower, rightContent string, right *sitter.Node) bool {
	// Heuristic 1: Instantiations using the 'new' keyword are always fresh/transient objects, never shared
	if right.Kind() == "new_expression" || strings.HasPrefix(strings.TrimSpace(rightContent), "new ") {
		return true
	}

	// Heuristic 2: Ephemeral database QueryBuilders and Expressions are query-scoped, never shared across requests
	if isQueryBuilderOrExpression(leftLower, rightLower) {
		return true
	}

	// Heuristic 3: Check if it's a method call with semantic return-type tracking
	kind := right.Kind()
	if kind == "member_call_expression" || kind == "nullsafe_member_call_expression" {
		obj := right.ChildByFieldName("object")
		nameNode := right.ChildByFieldName("name")
		if obj != nil && nameNode != nil && v.engine != nil {
			receiverClass := v.resolveReceiverType(obj)
			methodName := v.getContent(nameNode)
			if receiverClass != "" && methodName != "" {
				retType := v.engine.GetMethodReturnType(receiverClass, methodName)
				if retType != "" {
					// Save type in local variable tracking: a return type is already fully qualified
					v.localVarTypes[leftContent] = "\\" + retType

					// If the return type is not a shared service (and not a persistent sub-object of a
					// framework singleton), it is transient!
					if !isPersistentFrameworkStateType(retType) && !v.engine.IsSharedService(retType) {
						return true
					}
				}
			}
		}
		if _, known := v.localVarTypes[leftContent]; !known {
			if inferred := v.inferFrameworkGetterType(right); inferred != "" {
				v.localVarTypes[leftContent] = "\\" + inferred
			}
		}
	}

	// Heuristic 4: Known factory, builder and safe transient infrastructure methods (fallback/legacy)
	return strings.Contains(rightLower, "->find") ||
		strings.Contains(rightLower, "->create") ||
		strings.Contains(rightLower, "->build") ||
		strings.Contains(rightLower, "->getitem")
}

func (v *PHPVisitor) resolveReceiverType(n *sitter.Node) string {
	if n == nil {
		return ""
	}
	kind := n.Kind()

	// Case 1: property fetch on $this, e.g. $this->tracer
	if propName, ok := v.isPropertyFetchOnThis(n); ok {
		if typeName, exists := v.propertyType(propName); exists {
			return v.typeClass(typeName)
		}
	}

	// Case 2: variable, e.g. $tracer or $this
	if kind == "variable" || kind == "variable_name" {
		content := v.getContent(n)
		if content == "$this" {
			fullName := v.curClass
			if v.namespace != "" {
				fullName = v.namespace + "\\" + v.curClass
			}
			return fullName
		}
		if typeName, exists := v.localVarTypes[content]; exists {
			return v.typeClass(typeName)
		}
	}

	// Case 3: member_call_expression / nullsafe_member_call_expression
	if kind == "member_call_expression" || kind == "nullsafe_member_call_expression" {
		obj := n.ChildByFieldName("object")
		nameNode := n.ChildByFieldName("name")
		if obj != nil && nameNode != nil {
			receiverClass := v.resolveReceiverType(obj)
			methodName := v.getContent(nameNode)
			if receiverClass != "" && methodName != "" && v.engine != nil {
				return v.engine.GetMethodReturnType(receiverClass, methodName)
			}
		}
	}

	// Case 4: static call, e.g. Rows::fromList()
	if kind == "scoped_call_expression" {
		return v.staticCallReturnType(n)
	}

	return ""
}

// staticCallReturnType returns the declared return type of Foo::method(), self::method() or
// static::method(), or "" when it is unknown.
func (v *PHPVisitor) staticCallReturnType(call *sitter.Node) string {
	scope, name := call.ChildByFieldName("scope"), call.ChildByFieldName("name")
	if v.engine == nil || scope == nil || name == nil || name.Kind() != "name" {
		return ""
	}
	class := v.getContent(scope)
	switch strings.ToLower(class) {
	case "self", "static":
		class = v.curClass
		if v.namespace != "" {
			class = v.namespace + "\\" + v.curClass
		}
	case "parent":
		return ""
	default:
		if scope.Kind() != "name" && scope.Kind() != "qualified_name" {
			// $class::method()
			return ""
		}
		class = v.resolveFQCN(class)
	}
	return v.engine.GetMethodReturnType(class, v.getContent(name))
}

// chosenValues gives the values a ternary or a binary expression may evaluate to, and whether n is
// one of them. The condition of a ternary only counts when it is also its value ($a ?: $b), and an
// operator other than ?? and + (which joins arrays) gives a scalar, whatever its operands hold.
func (v *PHPVisitor) chosenValues(n *sitter.Node) (values []*sitter.Node, chooses bool) {
	switch n.Kind() {
	case "conditional_expression":
		first := n.ChildByFieldName("body")
		if first == nil {
			first = n.ChildByFieldName("condition")
		}
		return []*sitter.Node{first, n.ChildByFieldName("alternative")}, true
	case "binary_expression":
		if op := n.ChildByFieldName("operator"); op != nil && (op.Kind() == "??" || op.Kind() == "+") {
			return []*sitter.Node{n.ChildByFieldName("left"), n.ChildByFieldName("right")}, true
		}
		return nil, true
	}
	return nil, false
}

// mayWrapSharedState reports an assigned value that is, or may be, a new value built around shared
// state (see wrapsSharedState).
func (v *PHPVisitor) mayWrapSharedState(right *sitter.Node, shared func(*sitter.Node) bool) bool {
	if right == nil {
		return false
	}
	if values, chooses := v.chosenValues(right); chooses {
		return slices.ContainsFunc(values, func(value *sitter.Node) bool { return v.mayWrapSharedState(value, shared) })
	}
	if right.Kind() == "parenthesized_expression" {
		return v.mayWrapSharedState(lastNamedChild(right), shared)
	}
	return v.wrapsSharedState(right, shared)
}

// isRightSideShared reports whether an assigned value is the shared service's own state: $this,
// an object reached from it or from a static property, a self::/static:: call, or a local variable
// already tracked as shared, a call given any of these (current($this->queues) may return one of
// them), or an array holding one. A value built by new, clone or a known builder is a fresh
// value, even when $this appears in its arguments (collect([$this->a, $this->b])): it is
// tracked as a wrapper instead.
func (v *PHPVisitor) isRightSideShared(right *sitter.Node) bool {
	if right == nil {
		return false
	}
	if values, chooses := v.chosenValues(right); chooses {
		return slices.ContainsFunc(values, v.isRightSideShared)
	}
	switch right.Kind() {
	case "parenthesized_expression", "array_creation_expression", "array_element_initializer", "pair":
		// [$this->queue] is a new array, but the queue in it is still shared
		for i := uint(0); i < right.ChildCount(); i++ {
			if v.isRightSideShared(right.Child(i)) {
				return true
			}
		}
		return false
	}
	if v.derivesFromOwnState(right) {
		return true
	}
	// Helper::get($this->requestStack) may hand back what it was given: a static call taking
	// shared state stays shared, unlike a function call (collect(), array_map()) or new
	if right.Kind() == "scoped_call_expression" && v.passesSharedState(right) {
		return true
	}
	if v.returnsArgument(right, v.isRightSideShared) {
		return true
	}
	root := rootVariable(v, right)
	return root != "" && v.localSharedVars[root]
}

func (v *PHPVisitor) handleScopedAccess(n *sitter.Node) {
	scope := n.ChildByFieldName("scope")
	nameNode := n.ChildByFieldName("name")
	if scope == nil || nameNode == nil {
		return
	}
	prop := v.getContent(nameNode)

	switch s := v.getContent(scope); strings.ToLower(s) {
	case "self", "static":
		v.logMutation(n, prop, true)
	case "parent":
		// parent::$x is the current class's static unless the class redeclares it
		if v.declaredProps[strings.TrimPrefix(prop, "$")] {
			v.logForeignStaticMutation(n, "parent", prop, false)
			return
		}
		v.logMutation(n, prop, true)
	default:
		// ClassName::$x: static state persists across requests whichever class writes it
		target := s
		k := scope.Kind()
		dynamic := k != "name" && k != "qualified_name"
		if !dynamic {
			target = v.resolveFQCN(s)
		} // else a dynamic scope ($class::$x): keep the expression as written
		current := v.curClass
		if v.namespace != "" {
			current = v.namespace + "\\" + v.curClass
		}
		// PHP class names are case-insensitive
		if v.curClass != "" && strings.EqualFold(target, current) {
			v.logMutation(n, prop, true)
			return
		}
		v.logForeignStaticMutation(n, target, prop, dynamic)
	}
}

// logForeignStaticMutation tracks a write to another class's static property. Like a write to
// the class's own statics, it counts as a reset inside reset() and must be reset in resettable classes.
func (v *PHPVisitor) logForeignStaticMutation(n *sitter.Node, target, prop string, dynamic bool) {
	key := "static::" + target + "::" + prop
	if v.inResetMethod() {
		// A cleanup counts even on an excluded line; $class::$x may target another class
		if !dynamic {
			v.noteReset(key)
		}
		v.markSource(n, SourceExempt)
		return
	}
	// Explicit exclusions apply before the write is tracked for the reset check
	if v.isWorkerSafeClass || v.isWorkerSafeMethod || v.isIgnoredLine(n) {
		v.markSource(n, SourceExempt)
		return
	}
	switch {
	case v.isReset && !dynamic:
		v.markSource(n, SourceExempt)
		v.recordMutation(key, mutationInfo{
			method:     v.curMethod,
			line:       int(n.StartPosition().Row) + 1,
			code:       v.lines[n.StartPosition().Row],
			snippet:    v.getContent(n),
			astDetails: n.ToSexp(),
		})
	default:
		msg := fmt.Sprintf("Mutation of static state '%s::%s' in %s::%s()", target, prop, v.curClass, v.curMethod)
		if v.curClass == "" {
			msg = fmt.Sprintf("Mutation of static state '%s::%s'", target, prop)
		}
		v.addFinding(n, symbol.RuleStateMutation, msg, "Static properties persist across requests in Worker mode, whichever class writes them.", "ERROR")
	}
}

func (v *PHPVisitor) logMutation(n *sitter.Node, prop string, static bool) {
	key := prop
	if static {
		key = "static::" + prop
	}

	// Skip if property is readonly, WorkerSafe, or cleaned up in a finally block
	skipped := v.skipsWrite(n, prop, static)
	v.noteEntityWrite(key, prop, skipped)
	if skipped {
		return
	}

	switch {
	case v.inResetMethod():
		v.noteReset(key)
		v.markSource(n, SourceExempt)
		if v.isReset {
			v.settleProperty(n, prop, static)
		}
	case v.isReset:
		// Explicit exclusions apply before the write is tracked for the reset check
		if v.isWorkerSafeClass || v.isWorkerSafeMethod || v.isIgnoredLine(n) {
			v.markSource(n, SourceAccepted)
			return
		}
		// The reset check answers for the properties the class declares, and for static ones
		if static || v.declaredProps[prop] {
			v.markSource(n, SourceExempt)
			v.settleProperty(n, prop, static)
		}
		v.recordMutation(key, mutationInfo{
			method:     v.curMethod,
			line:       int(n.StartPosition().Row) + 1,
			code:       v.lines[n.StartPosition().Row],
			snippet:    v.getContent(n),
			astDetails: n.ToSexp(),
		})
	case v.endOfRequestCleared[key] != "" && (v.curClass != "" || static):
		// Emptied at the end of every HTTP request: it only outlives one outside HTTP
		listener := v.endOfRequestCleared[key]
		msg := fmt.Sprintf("Mutation of state '%s' in %s::%s(), emptied at the end of each request by %s(): it persists only in a worker that dispatches no kernel.response (Messenger, console).", key, v.curClass, v.curMethod, listener)
		rule, hint := v.stateRule(key, fmt.Sprintf("If this code also runs outside HTTP requests, reset the property there too (ResetInterface tagged kernel.reset), not only in %s().", listener))
		if v.addFinding(n, rule, msg, hint, "WARNING") == SourceReported {
			v.settleProperty(n, prop, static)
		}
	case v.curClass != "" || static:
		msg := fmt.Sprintf("Mutation of state '%s' in %s::%s()", key, v.curClass, v.curMethod)
		rule, hint := v.stateRule(key, "State mutations persist across requests in Worker mode.")
		if v.addFinding(n, rule, msg, hint, "ERROR") == SourceReported {
			v.settleProperty(n, prop, static)
		}
	}
}

// skipsWrite reports a write to a property the state rule leaves alone, and marks it when that
// is on purpose.
func (v *PHPVisitor) skipsWrite(n *sitter.Node, prop string, static bool) bool {
	takesBack, cleanup := v.finallyTakes[int(n.StartByte())]
	switch {
	case v.workerSafeProps[prop]:
		v.markSource(n, SourceExempt)
		v.settleProperty(n, prop, static)
	case takesBack:
		// Takes back what the method added, which says nothing of the other methods
		v.markSource(n, SourceExempt)
	case static || cleanup:
		return false
	case v.readonlyProps[prop]:
		// Never assigned twice, but the object it holds may take entries ($this->items[] = $x):
		// the rule says nothing of that write, so it is not marked
	case v.finallyCleaned[prop]:
		// Put back by the method making the write, which says nothing of the other methods
		v.markSource(n, SourceExempt)
	default:
		return false
	}
	return true
}

// recordMutation keeps the last write of a property for the report, and every method that
// mutates it: the finding is reachable as soon as one of them is called.
func (v *PHPVisitor) recordMutation(prop string, info mutationInfo) {
	methods := v.mutated[prop].methods
	if info.method != "" && !slices.Contains(methods, info.method) {
		methods = append(methods, info.method)
	}
	info.methods = methods
	v.mutated[prop] = info
}

func (v *PHPVisitor) performResetCheck(class *sitter.Node) {
	fullName := v.curClass
	if v.namespace != "" {
		fullName = v.namespace + "\\" + v.curClass
	}

	v.dropResetArguments(v.scanResetMethodClears(v.getClassBody(class)))

	for prop, info := range v.mutated {
		if v.workerSafeProps[prop] {
			continue
		}
		// A static write always targets real static state, even one inherited or from a trait,
		// so only instance properties must be declared in this class to be checked
		if !strings.HasPrefix(prop, "static::") && !v.declaredProps[prop] {
			continue
		}
		if !v.resetted[prop] {
			v.findings = append(v.findings, v.notResetFinding(fullName, prop, info))
		}
	}
	v.reportResetClassCalls(fullName)
}

func (v *PHPVisitor) notResetFinding(fullName, prop string, info mutationInfo) symbol.Finding {
	resetMethod := v.resetMethodFor(prop)
	return symbol.Finding{
		Rule:          symbol.RuleIncompleteReset,
		Message:       fmt.Sprintf("Property '%s' of %s is mutated but not reset in %s().", prop, v.curClass, resetMethod),
		Severity:      "WARNING",
		Line:          info.line,
		Code:          info.code,
		Snippet:       info.snippet,
		ASTDetails:    info.astDetails,
		Dependencies:  v.dependencies,
		Remediation:   fmt.Sprintf("Add '$this->%s = ...' in the %s() method.", prop, resetMethod),
		ContextClass:  fullName,
		ContextMethod: info.method,
		AlsoMethods:   otherMethods(info.methods, info.method),
		Category:      symbol.CategoryNotReset,
		Property:      prop,
		ResetMethod:   resetMethod,
	}
}

func otherMethods(methods []string, method string) []string {
	var others []string
	for _, m := range methods {
		if m != method {
			others = append(others, m)
		}
	}
	return others
}

// isIgnoredLine reports whether the node's line or the line above it carries @igor-ignore.
func (v *PHPVisitor) isIgnoredLine(n *sitter.Node) bool {
	row := int(n.StartPosition().Row)
	if strings.Contains(v.lines[row], "@igor-ignore") {
		return true
	}
	return row > 0 && strings.Contains(v.lines[row-1], "@igor-ignore")
}

// addFinding reports a finding of the given rule (a symbol.Rule* identifier) on the node. It
// tells what became of it: reported, silenced by the developer, or nothing for a class of a safe
// namespace.
func (v *PHPVisitor) addFinding(n *sitter.Node, rule, msg, hint, severity string) SourceMark {
	if v.isWorkerSafeClass || v.isWorkerSafeMethod {
		v.markSourceOf(rule, n, SourceAccepted)
		return SourceAccepted
	}

	fullName := v.curClass
	if v.namespace != "" {
		fullName = v.namespace + "\\" + v.curClass
	}
	if v.engine != nil && v.engine.IsSafeNamespace(fullName) {
		return 0
	}

	if v.isIgnoredLine(n) {
		v.markSourceOf(rule, n, SourceAccepted)
		return SourceAccepted
	}
	v.markSourceOf(rule, n, SourceReported)

	row := int(n.StartPosition().Row)
	v.findings = append(v.findings, symbol.Finding{
		Rule:          rule,
		Message:       msg,
		Line:          row + 1,
		Code:          v.lines[row],
		Snippet:       v.getContent(n),
		ASTDetails:    n.ToSexp(),
		Dependencies:  v.dependencies,
		Remediation:   hint,
		Severity:      severity,
		ContextClass:  fullName,
		ContextMethod: v.curMethod,
	})
	return SourceReported
}

func (v *PHPVisitor) getContent(n *sitter.Node) string {
	if n == nil {
		return ""
	}
	return string(v.content[n.StartByte():n.EndByte()])
}

// hasAttribute checks if the given node has an attribute ending with the target name (e.g. "WorkerSafe").
func (v *PHPVisitor) hasAttribute(n *sitter.Node, target string) bool {
	if n == nil {
		return false
	}
	attributesNode := n.ChildByFieldName("attributes")
	if attributesNode == nil {
		for i := 0; i < int(n.ChildCount()); i++ {
			c := n.Child(uint(i))
			if c.Kind() == "attribute_list" || c.Kind() == "attributes" {
				attributesNode = c
				break
			}
		}
	}
	if attributesNode == nil {
		return false
	}

	for i := uint(0); i < attributesNode.ChildCount(); i++ {
		group := attributesNode.Child(i)
		if group.Kind() == "attribute_group" {
			for j := uint(0); j < group.ChildCount(); j++ {
				attr := group.Child(j)
				if attr.Kind() == "attribute" {
					for k := uint(0); k < attr.ChildCount(); k++ {
						nameNode := attr.Child(k)
						if nameNode.Kind() == "name" || nameNode.Kind() == "qualified_name" || nameNode.Kind() == "fully_qualified_name" {
							nameContent := v.getContent(nameNode)
							if nameContent == target || strings.HasSuffix(nameContent, "\\"+target) {
								return true
							}
						}
					}
				}
			}
		}
	}
	return false
}

// recordMethodCall records a method call in the call graph when the class of its receiver is known.
func (v *PHPVisitor) recordMethodCall(n *sitter.Node) {
	obj, nameNode := n.ChildByFieldName("object"), n.ChildByFieldName("name")
	if v.engine == nil || obj == nil || nameNode == nil {
		return
	}
	if receiverClass := v.containerType(obj); receiverClass != "" {
		v.engine.RecordMethodCall(v.currentClass(), v.curMethod, receiverClass, v.getContent(nameNode))
	}
}

// handleMethodCall intercepts and analyzes method calls (e.g., $this->dispatcher->addListener() or $this->googleTagManager->addPush()).
func (v *PHPVisitor) handleMethodCall(n *sitter.Node) {
	if n == nil {
		return
	}

	fullName := v.curClass
	if v.namespace != "" {
		fullName = v.namespace + "\\" + v.curClass
	}

	// 1. Retrieve the calling receiver object and the method name
	obj := n.ChildByFieldName("object")
	if obj == nil {
		return
	}

	nameNode := n.ChildByFieldName("name")
	if nameNode == nil {
		return
	}
	methodName := v.getContent(nameNode)

	v.recordMethodCall(n)

	// If the service is explicitly transient (non-shared), mutations are accepted
	if v.nonSharedServices[strings.TrimPrefix(fullName, "\\")] {
		return
	}
	if v.engine != nil && (v.engine.IsExplicitlyNonShared(fullName) || v.engine.IsSafeNamespace(fullName)) {
		return
	}

	// 2. Check if the object/chain starts with a property of the current class ($this->propertyName)
	propName, isProp := v.resolveRootProperty(obj)
	if !isProp {
		if rootCall, ok := v.rootCallOnThis(obj); ok && v.isPersistentFrameworkMutation(obj, v.resolveCallReceiverFQCN(obj, ""), methodName) {
			v.detectSingletonMutation(n, rootCall+"()", methodName, false)
		}
		return
	}

	_, isDirectProp := v.isPropertyFetchOnThis(obj)

	// Run Rule 1: DetectSingletonMutationRule
	v.detectSingletonMutation(n, propName, methodName, isDirectProp)

	// Run Rule 2: DetectClosureStateLeakRule
	v.detectClosureStateLeak(n)
}

// dependencyMutationMessage names the changed object: a local holding shared state, or an
// injected dependency.
func (v *PHPVisitor) dependencyMutationMessage(propName string) string {
	if v.isTrackedLocal("$"+propName, true) {
		return fmt.Sprintf("Mutation detected on a local reference to a shared service ($%s). Risk of State Leak in a worker.", propName)
	}
	return fmt.Sprintf("Mutation detected on an injected dependency ($this->%s). Risk of State Leak in a worker.", propName)
}

// detectSingletonMutation flags runtime mutations on injected dependencies unless they are resettable.
func (v *PHPVisitor) detectSingletonMutation(n *sitter.Node, propName, methodName string, isDirectProp bool) {
	if !hasMutationPrefix(methodName) {
		return
	}
	if v.restoresDependencyCall(n) {
		v.markSourceCall(n, methodName, SourceExempt)
		return
	}

	// A resettable class may also replace the dependency in its reset() method: the reset check
	// answers for it. A readonly property cannot be replaced: the call is judged as in any class.
	checkedOnReset := v.isReset && !v.isReadonlyDependency(propName)
	if v.isReset && !v.judgesResetClassCall(n, propName, methodName, isDirectProp) {
		return
	}

	// Otherwise, check if the injected type is safe or implements ResetInterface in the Symfony container.
	// Persistent mutations on shared framework singletons (Doctrine FilterCollection/EventManager/Configuration,
	// Twig\Environment, EventDispatcher, RequestContext) must still be flagged even under safe_namespaces.
	obj := n.ChildByFieldName("object")
	var rootFQCN string
	if typeName, hasType := v.mutatedReceiverType(n, propName); hasType {
		rootFQCN = v.typeClass(typeName)
	}
	receiverFQCN := v.resolveCallReceiverFQCN(obj, rootFQCN)
	if isImmutableDate(receiverFQCN) {
		// $this->start->setTimezone($zone) gives back another date
		v.markSourceCall(n, methodName, SourceExempt)
		return
	}
	knownFrameworkLeak := v.isPersistentFrameworkMutation(obj, receiverFQCN, methodName)
	isResettable := !knownFrameworkLeak && v.isSafeOrResettableDependencyCall(obj, rootFQCN, methodName)

	if isResettable {
		v.markSourceCall(n, methodName, SourceExempt)
	}
	if !isResettable && checkedOnReset {
		v.markSourceCall(n, methodName, SourceExempt)
		v.recordResetClassCall(n, propName, methodName, !knownFrameworkLeak)
		return
	}
	if !isResettable {
		msg := v.dependencyMutationMessage(propName)
		before := len(v.findings)
		mark := v.addFinding(n, symbol.RuleSingletonMutation, msg, v.hint("dependency_mutation", "Avoid modifying injected dependencies at runtime, or use a ResetInterface."), "ERROR")
		v.markSourceCall(n, methodName, mark)
		// The method name is only a guess: let the auditor drop the finding once it has read that method
		if len(v.findings) > before && isDirectProp && !v.localSharedVars["$"+propName] && !knownFrameworkLeak {
			v.findings[before].Callee = v.dependencyCallee(n, propName, methodName)
		}
	}
}

func (v *PHPVisitor) isSafeOrResettableDependencyCall(obj *sitter.Node, rootFQCN, methodName string) bool {
	if v.engine == nil || rootFQCN == "" {
		return false
	}
	if isDoctrineManager(rootFQCN) {
		if !v.engine.IsSafeNamespace(rootFQCN) && !v.engine.IsResettable(rootFQCN) {
			return false
		}
		if obj != nil && v.isDirectReference(obj) {
			return isUnitOfWorkLifecycleMethod(methodName)
		}
		// Chained non-persistent calls on an EntityManager (e.g. $this->em->getCache()->clear()) are
		// only treated as safe when Doctrine\ itself is in safe_namespaces.
		return v.engine.IsSafeNamespace(rootFQCN)
	}
	return v.engine.IsSafeNamespace(rootFQCN) || v.engine.IsResettable(rootFQCN)
}

// detectClosureStateLeak flags anonymous functions capturing local scope via use() passed as arguments to singleton dependencies.
// Whether the called method keeps the closure or only calls it is not known here: the finding
// names the call, and the auditor drops it once it has read that method. A closure given to a
// constructor in those arguments (new ArrayModifier(..., $closure)) names the constructor first.
func (v *PHPVisitor) detectClosureStateLeak(n *sitter.Node) {
	argsNode := n.ChildByFieldName("arguments")
	if argsNode == nil {
		return
	}

	ref := symbol.ClosureArgRef{Class: v.resolveReceiverType(n.ChildByFieldName("object"))}
	if nameNode := n.ChildByFieldName("name"); nameNode != nil && nameNode.Kind() == "name" {
		ref.Method = v.getContent(nameNode)
	}
	v.findClosuresInArguments(argsNode, ref)
}

// findClosuresInArguments reports the capturing closures of a call's arguments, each with the
// position of the argument holding it.
func (v *PHPVisitor) findClosuresInArguments(argsNode *sitter.Node, ref symbol.ClosureArgRef) {
	ref.Positional = true
	for i := uint(0); i < argsNode.NamedChildCount(); i++ {
		arg := argsNode.NamedChild(i)
		value := lastNamedChild(arg)
		if arg.ChildByFieldName("name") != nil || arg.Kind() == "variadic_unpacking" || (value != nil && value.Kind() == "variadic_unpacking") {
			// A named or spread argument: this position and the next ones cannot be trusted
			ref.Positional = false
		}
		ref.Pos = int(i)
		v.findClosures(arg, ref)
	}
}

func (v *PHPVisitor) findClosures(node *sitter.Node, ref symbol.ClosureArgRef) {
	if node == nil {
		return
	}
	switch node.Kind() {
	case "anonymous_function":
		// A closure with a "use" capture clause (use ($var))
		if hasUseClause(node) {
			msg := "Potential Memory Leak: Injection of a closure capturing local state into a shared service."
			before := len(v.findings)
			v.addFinding(node, symbol.RuleClosureStateLeak, msg, "Avoid injecting closures that capture local state via use() into shared services.", "ERROR")
			if len(v.findings) > before {
				arg := ref
				v.findings[before].ClosureArg = &arg
			}
		}
		// The closures in its body are passed to other calls, which are checked on their own
		return
	case "object_creation_expression":
		// new ArrayModifier($source, ['rates' => $closure]): the constructor receives the closure,
		// and the call receives the object
		if class, args := v.constructedClass(node); class != "" && args != nil {
			outer := ref
			v.findClosuresInArguments(args, symbol.ClosureArgRef{Class: class, Method: "__construct", Outer: &outer})
			return
		}
	}
	// Recursive walk of argument node children (e.g., in a nested array)
	for i := uint(0); i < node.ChildCount(); i++ {
		v.findClosures(node.Child(i), ref)
	}
}

// constructedClass returns the class a new expression builds and its arguments, or "" for an
// anonymous class, new $class() and new self/static/parent.
func (v *PHPVisitor) constructedClass(n *sitter.Node) (string, *sitter.Node) {
	var class string
	var args *sitter.Node
	for i := uint(0); i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		switch c.Kind() {
		case "name", "qualified_name":
			switch strings.ToLower(v.getContent(c)) {
			case "self", "static", "parent":
				return "", nil
			}
			class = v.resolveFQCN(v.getContent(c))
		case "arguments":
			args = c
		}
	}
	return class, args
}

func isDoctrineManager(className string) bool {
	normalized := strings.ReplaceAll(className, "/", "\\")
	normalized = strings.TrimPrefix(normalized, "\\")
	lower := strings.ToLower(normalized)
	return strings.Contains(lower, "doctrine\\orm\\entitymanager") ||
		strings.Contains(lower, "doctrine\\persistence\\objectmanager") ||
		strings.Contains(lower, "doctrine\\odm\\mongodb\\documentmanager")
}

func isUnitOfWorkLifecycleMethod(methodName string) bool {
	switch methodName {
	case "persist", "remove", "flush", "clear", "refresh", "detach", "merge":
		return true
	}
	return false
}

func (v *PHPVisitor) isDirectReference(n *sitter.Node) bool {
	if n == nil {
		return false
	}
	if _, ok := v.isPropertyFetchOnThis(n); ok {
		return true
	}
	kind := n.Kind()
	if kind == "variable" || kind == "variable_name" {
		content := v.getContent(n)
		if strings.HasPrefix(content, "$") && v.localSharedVars[content] {
			return true
		}
	}
	return false
}

// isPropertyFetchOnThis checks if a node is a property of the current class via $this (e.g., $this->propertyName)
func (v *PHPVisitor) isPropertyFetchOnThis(n *sitter.Node) (string, bool) {
	if n == nil {
		return "", false
	}
	if n.Kind() != "member_access_expression" {
		return "", false
	}
	obj := n.ChildByFieldName("object")
	if obj == nil {
		return "", false
	}
	objContent := v.getContent(obj)
	// Check if the access is made on the $this object
	if !strings.Contains(objContent, "$this") {
		return "", false
	}
	nameNode := n.ChildByFieldName("name")
	if nameNode == nil {
		return "", false
	}
	return v.getContent(nameNode), true
}

// resolveRootProperty traverses down a chain of member calls, member accesses, and subscripts
// to find if the root is a property fetch on $this (or a tracked local shared variable).
// mutatedReceiverType returns the declared type of the property or local a mutation call is made on.
func (v *PHPVisitor) mutatedReceiverType(n *sitter.Node, propName string) (string, bool) {
	if t, ok := v.propertyTypes[propName]; ok {
		return t, true
	}
	if t, ok := v.localVarTypes["$"+propName]; ok {
		return t, true
	}
	if v.rootedInThis(n.ChildByFieldName("object")) {
		// $this->context of a ConstraintValidator: declared in the parent class. Not a local
		// $context, which holds whatever it was assigned
		return v.propertyType(propName)
	}
	return "", false
}

// rootedInThis reports whether a receiver chain starts at $this ($this->a->b()), not at a local.
func (v *PHPVisitor) rootedInThis(n *sitter.Node) bool {
	for n != nil {
		switch n.Kind() {
		case "member_call_expression", "nullsafe_member_call_expression", "member_access_expression", "nullsafe_member_access_expression":
			n = n.ChildByFieldName("object")
		case "subscript_expression", "parenthesized_expression":
			n = n.NamedChild(0)
		default:
			return v.getContent(n) == "$this"
		}
	}
	return false
}

func (v *PHPVisitor) resolveRootProperty(n *sitter.Node) (string, bool) {
	curr := n
	for curr != nil {
		kind := curr.Kind()
		switch kind {
		case "member_call_expression", "nullsafe_member_call_expression":
			if v.isChainBrokenByMemberCall(curr) {
				return "", false
			}
			curr = curr.ChildByFieldName("object")
		case "member_access_expression", "nullsafe_member_access_expression":
			obj := curr.ChildByFieldName("object")
			if obj != nil {
				// If the object's kind is NOT member_access_expression or member_call_expression,
				// and it contains $this, then curr is the root property access on $this.
				objKind := obj.Kind()
				if objKind != "member_access_expression" && objKind != "nullsafe_member_access_expression" &&
					objKind != "member_call_expression" && objKind != "nullsafe_member_call_expression" {
					objContent := v.getContent(obj)
					if strings.Contains(objContent, "$this") {
						nameNode := curr.ChildByFieldName("name")
						if nameNode != nil {
							return v.getContent(nameNode), true
						}
						return "", false
					}
				}
			}
			curr = obj
		case "subscript_expression":
			if curr.ChildCount() > 0 {
				curr = curr.Child(0)
			} else {
				curr = nil
			}
		default:
			// If we reached a variable node, check if it's a tracked local shared variable, or a
			// wrapper reached through ($copy->queue->push(), not $copy->push())
			content := v.getContent(curr)
			if v.isTrackedLocal(content, curr != n) {
				return strings.TrimPrefix(content, "$"), true
			}
			curr = nil
		}
	}
	// Fallback check on final node
	if curr != nil {
		content := v.getContent(curr)
		if strings.HasPrefix(content, "$") && v.localSharedVars[content] {
			return strings.TrimPrefix(content, "$"), true
		}
	}
	return "", false
}

// isTrackedLocal reports a local variable holding shared state, or a wrapper of it ($copy = clone
// $this->holder) when the change goes through it (reached) rather than to it.
func (v *PHPVisitor) isTrackedLocal(content string, reached bool) bool {
	if !strings.HasPrefix(content, "$") {
		return false
	}
	return v.localSharedVars[content] || (reached && v.localWrapperVars[content])
}

// isChainBrokenByMemberCall checks if a member call expression breaks the taint chain.
func (v *PHPVisitor) isChainBrokenByMemberCall(curr *sitter.Node) bool {
	nameNode := curr.ChildByFieldName("name")
	if nameNode == nil {
		return false
	}
	methodName := v.getContent(nameNode)
	obj := curr.ChildByFieldName("object")

	// Try semantic return-type tracking first
	if obj != nil && v.engine != nil {
		receiverClass := v.resolveReceiverType(obj)
		if receiverClass != "" {
			retType := v.engine.GetMethodReturnType(receiverClass, methodName)
			if retType != "" {
				// If the return type is NOT a shared service (and not a persistent sub-object of a
				// framework singleton), it breaks the taint chain!
				if !isPersistentFrameworkStateType(retType) && !v.engine.IsSharedService(retType) {
					return true
				}
			}
		}
	}

	// Fallback to method-name based taint breakers
	return isTaintBreakerMethod(methodName)
}

// isTaintBreakerMethod checks if the method is a factory, builder, or query-scoped method that breaks the taint chain
func isTaintBreakerMethod(methodName string) bool {
	m := strings.ToLower(methodName)
	return strings.HasPrefix(m, "find") ||
		strings.HasPrefix(m, "create") ||
		strings.HasPrefix(m, "build") ||
		m == "getitem" ||
		m == "getitems" ||
		m == "expr"
}

// hasMutationPrefix checks if the method name starts with a standard mutation prefix
func hasMutationPrefix(methodName string) bool {
	prefixes := []string{"add", "set", "push", "register", "append", "disable", "enable", "clear", "remove"}
	for _, prefix := range prefixes {
		if hasBoundedPrefix(methodName, prefix) {
			return true
		}
	}
	return false
}

// hasUseClause checks if an anonymous function has a "use (...)" capture clause
func hasUseClause(node *sitter.Node) bool {
	for i := uint(0); i < node.ChildCount(); i++ {
		if node.Child(i).Kind() == "anonymous_function_use_clause" {
			return true
		}
	}
	return false
}

// scanPropertyTypes recursively extracts type-hints of class properties and promoted constructor parameters.
func (v *PHPVisitor) scanPropertyTypes(classNode *sitter.Node) {
	body := v.getClassBody(classNode)
	if body == nil {
		return
	}

	for i := uint(0); i < body.ChildCount(); i++ {
		member := body.Child(i)
		if member.Kind() == "property_declaration" {
			v.handlePropertyDeclaration(member)
		}
		if member.Kind() == "method_declaration" {
			v.handleConstructorDeclaration(member)
		}
	}
}

func (v *PHPVisitor) handlePropertyDeclaration(member *sitter.Node) {
	typeNode := member.ChildByFieldName("type")
	var typeStr string
	if typeNode != nil {
		typeStr = v.getContent(typeNode)
	}
	for j := uint(0); j < member.ChildCount(); j++ {
		child := member.Child(j)
		if child.Kind() == "property_element" {
			nameNode := child.ChildByFieldName("name")
			if nameNode != nil {
				propName := strings.TrimPrefix(v.getContent(nameNode), "$")
				if typeStr != "" {
					v.propertyTypes[propName] = typeStr
				}
				v.declaredProps[propName] = true
			}
		}
	}
}

func (v *PHPVisitor) handleConstructorDeclaration(member *sitter.Node) {
	nameNode := member.ChildByFieldName("name")
	if nameNode == nil || strings.ToLower(v.getContent(nameNode)) != "__construct" {
		return
	}
	params := member.ChildByFieldName("parameters")
	if params == nil {
		for i := 0; i < int(member.ChildCount()); i++ {
			child := member.Child(uint(i))
			if child.Kind() == "formal_parameters" {
				params = child
				break
			}
		}
	}
	if params == nil {
		return
	}
	for j := uint(0); j < params.ChildCount(); j++ {
		param := params.Child(j)
		if param.Kind() == "parameter_declaration" || param.Kind() == "property_promotion_parameter" || param.Kind() == "simple_parameter" {
			typeNode := param.ChildByFieldName("type")
			var typeStr string
			if typeNode != nil {
				typeStr = v.getContent(typeNode)
			}
			for k := uint(0); k < param.ChildCount(); k++ {
				child := param.Child(k)
				if child.Kind() == "variable_name" {
					propName := strings.TrimPrefix(v.getContent(child), "$")
					if typeStr != "" {
						v.propertyTypes[propName] = typeStr
					}
					if param.Kind() == "property_promotion_parameter" {
						v.declaredProps[propName] = true
					}
					break
				}
			}
		}
	}
}

// resolveFQCN resolves the Fully Qualified Class Name (FQCN) of a type-hint by scanning the "use" imports of the file.
func (v *PHPVisitor) resolveFQCN(typeName string) string {
	if strings.HasPrefix(typeName, "\\") {
		return strings.TrimPrefix(typeName, "\\")
	}

	// 1. Search among the "use" imports of the current file
	if fqcn, ok := v.lookupImport(typeName); ok {
		return fqcn
	}

	// 1b. Qualified name (Alias\Foo): an import can only match its first segment
	if first, rest, ok := strings.Cut(typeName, "\\"); ok {
		if fqcn, ok := v.lookupImport(first); ok {
			return fqcn + "\\" + rest
		}
	}

	// 2. Fallback to the current namespace
	if v.namespace != "" {
		return v.namespace + "\\" + typeName
	}
	return typeName
}

// lookupGroupedImport resolves a name through the members of a grouped import.
func lookupGroupedImport(prefix, group, typeName string) (string, bool) {
	for _, member := range strings.Split(group, ",") {
		member = strings.TrimSpace(member)
		name, alias, aliased := strings.Cut(member, " as ")
		name = strings.TrimSpace(name)
		if !aliased {
			alias = name[strings.LastIndex(name, "\\")+1:]
		}
		if name != "" && strings.TrimSpace(alias) == typeName {
			return prefix + name, true
		}
	}
	return "", false
}

// lookupImport resolves a class name or alias through the "use" imports of the current file.
func (v *PHPVisitor) lookupImport(typeName string) (string, bool) {
	for _, line := range v.lines {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "use ") && strings.HasSuffix(line, ";") {
			importPart := strings.TrimSuffix(strings.TrimPrefix(line, "use "), ";")
			importPart = strings.TrimSpace(importPart)
			// Function and constant imports never name a class
			if strings.HasPrefix(importPart, "function ") || strings.HasPrefix(importPart, "const ") {
				continue
			}
			// Grouped import on one line: use Vendor\Package\{Foo, Bar as Baz};
			if prefix, group, ok := strings.Cut(importPart, "{"); ok {
				if fqcn, found := lookupGroupedImport(strings.TrimSpace(prefix), strings.TrimSuffix(strings.TrimSpace(group), "}"), typeName); found {
					return fqcn, true
				}
				continue
			}
			if strings.Contains(importPart, " as ") {
				parts := strings.Split(importPart, " as ")
				if len(parts) == 2 {
					fqcn := strings.TrimSpace(parts[0])
					alias := strings.TrimSpace(parts[1])
					if alias == typeName {
						return fqcn, true
					}
				}
			} else {
				parts := strings.Split(importPart, "\\")
				lastPart := parts[len(parts)-1]
				if lastPart == typeName {
					return importPart, true
				}
			}
		}
	}
	return "", false
}

// getFinallyCleanedProperties scans a finally_clause AST node to extract properties of $this that are cleaned up.
func (v *PHPVisitor) getFinallyCleanedProperties(finallyNode *sitter.Node) map[string]bool {
	cleanups := make(map[string]bool)
	if finallyNode == nil {
		return cleanups
	}

	var walkFinally func(*sitter.Node)
	walkFinally = func(node *sitter.Node) {
		if node == nil {
			return
		}

		switch node.Kind() {
		case "function_call_expression":
			v.checkFinallyFunctionCall(node, cleanups)
		case "assignment_expression":
			v.checkFinallyAssignment(node, cleanups)
		case "unset_statement":
			v.checkFinallyUnset(node, cleanups)
		case "update_expression":
			// $this->depth-- (or $this->depth[$key]--): undoes the method's increment, see preScanFinallyCleanups
			if strings.HasSuffix(v.getContent(node), "--") || strings.HasPrefix(v.getContent(node), "--") {
				if prop, ok := v.thisPropertyOf(node.NamedChild(0)); ok {
					cleanups["--"+prop] = true
				}
			}
		}

		for i := uint(0); i < node.ChildCount(); i++ {
			walkFinally(node.Child(i))
		}
	}

	walkFinally(finallyNode)
	return cleanups
}

// checkFinallyFunctionCall detects cleanup function calls like array_pop($this->propertyName) or array_shift($this->propertyName).
func (v *PHPVisitor) checkFinallyFunctionCall(node *sitter.Node, cleanups map[string]bool) {
	fnNameNode := node.ChildByFieldName("function")
	if fnNameNode == nil {
		fnNameNode = node.ChildByFieldName("name")
	}
	if fnNameNode == nil {
		return
	}
	fnName := strings.ToLower(v.getContent(fnNameNode))
	if fnName != "array_pop" && fnName != "array_shift" {
		return
	}
	argsNode := node.ChildByFieldName("arguments")
	if argsNode == nil {
		return
	}
	for i := uint(0); i < argsNode.ChildCount(); i++ {
		arg := argsNode.Child(i)
		if arg.Kind() == "argument" && arg.NamedChildCount() > 0 {
			expr := arg.NamedChild(0)
			if expr != nil && expr.Kind() == "member_access_expression" {
				prop, isProp := v.isPropertyFetchOnThis(expr)
				if isProp {
					cleanups[prop] = true
				}
			}
		}
	}
}

// checkFinallyAssignment detects cleanup assignments like $this->propertyName = null or $this->propertyName = [].
func (v *PHPVisitor) checkFinallyAssignment(node *sitter.Node, cleanups map[string]bool) {
	left := node.ChildByFieldName("left")
	if left != nil && left.Kind() == "member_access_expression" {
		prop, isProp := v.isPropertyFetchOnThis(left)
		if isProp {
			cleanups[prop] = true
		}
	}
}

// checkFinallyUnset detects cleanup unset statements like unset($this->propertyName).
func (v *PHPVisitor) checkFinallyUnset(node *sitter.Node, cleanups map[string]bool) {
	for i := uint(0); i < node.ChildCount(); i++ {
		child := node.Child(i)
		if child.Kind() == "member_access_expression" {
			prop, isProp := v.isPropertyFetchOnThis(child)
			if isProp {
				cleanups[prop] = true
			}
		}
	}
}

// preScanFinallyCleanups recursively scans a method or function body to extract properties cleaned up in finally blocks.
func (v *PHPVisitor) preScanFinallyCleanups(n *sitter.Node) {
	body := n.ChildByFieldName("body")
	if body == nil {
		return
	}
	var preScanFinally func(*sitter.Node)
	preScanFinally = func(node *sitter.Node) {
		if node == nil {
			return
		}
		if node.Kind() == "try_statement" {
			for i := uint(0); i < node.ChildCount(); i++ {
				child := node.Child(i)
				if child.Kind() == "finally_clause" {
					cleanups := v.getFinallyCleanedProperties(child)
					for prop := range cleanups {
						if counter, ok := strings.CutPrefix(prop, "--"); ok {
							// A counter decremented in a finally is only balanced if the method increments it
							if v.balancedCounter(n, counter) {
								v.finallyCleaned[counter] = true
							}
							continue
						}
						v.finallyCleaned[prop] = true
					}
					v.markFinallyTakes(n, child)
				}
			}
		}
		for i := uint(0); i < node.ChildCount(); i++ {
			preScanFinally(node.Child(i))
		}
	}
	preScanFinally(body)
}

// markFinallyTakes sorts what a finally block takes off a property of the object or of its class.
// A cleanup that pairs with an addition of the method takes it back, and the rules leave it
// alone. Any other may shorten the property for good, and is reported as the write it is.
func (v *PHPVisitor) markFinallyTakes(method, finally *sitter.Node) {
	additions := v.additionsIn(method)
	walkSameScope(finally, func(node *sitter.Node) {
		for _, taken := range v.takenIn(node) {
			at := int(taken.node.StartByte())
			if v.finallyTakes[at] {
				// A finally block nested in another one is sorted once for each
				continue
			}
			v.finallyTakes[at] = v.takesBack(method, finally, additions, taken)
			if v.finallyTakes[at] {
				v.markSource(taken.node, SourceExempt)
			}
		}
	})
}

// takesBack pairs a cleanup with the nearest addition it undoes: the same end or entry of the
// same target, sure to have run, and paired with no other cleanup.
func (v *PHPVisitor) takesBack(method, finally *sitter.Node, additions []stateTake, taken stateTake) bool {
	for i := len(additions) - 1; i >= 0; i-- {
		added := additions[i]
		at := int(added.node.StartByte())
		if added.kind != taken.kind || added.target != taken.target || v.takenBack[at] || added.node.EndByte() > finally.StartByte() {
			continue
		}
		if v.sureToRunBefore(method, added.node, taken.node) {
			v.takenBack[at] = true
			return true
		}
	}
	return false
}

// sureToRunBefore reports an addition that has run whenever the cleanup taken runs. It stands
// before the try in a block that holds both, under no loop, closure, catch or other try, and
// under no condition the cleanup does not share. Or it opens the try block the cleanup closes.
func (v *PHPVisitor) sureToRunBefore(method, added, taken *sitter.Node) bool {
	shared := added.Parent()
	for shared != nil && (shared.StartByte() > taken.StartByte() || shared.EndByte() < taken.EndByte()) {
		if shared.Kind() == "try_statement" {
			return false
		}
		shared = shared.Parent()
	}
	if shared == nil {
		return false
	}
	switch shared.Kind() {
	case "try_statement":
		return opensTry(added, shared)
	case "compound_statement":
		addedGuards, ok := guardsOf(added, shared)
		if !ok {
			return false
		}
		takenGuards, ok := guardsOf(taken, shared)
		return ok && len(addedGuards) <= len(takenGuards) &&
			v.sameCounterPath(method, addedGuards, takenGuards[:len(addedGuards)], added.EndByte(), taken.StartByte())
	}
	return false
}

// opensTry reports an addition that is the first statement of a try block and holds nothing
// that may throw before it has run: try { $this->stack[] = $item; ... }.
func opensTry(added, try *sitter.Node) bool {
	body := try.ChildByFieldName("body")
	if body == nil {
		return false
	}
	var first *sitter.Node
	for i := uint(0); i < body.NamedChildCount() && first == nil; i++ {
		if statement := body.NamedChild(i); statement.Kind() != "comment" {
			first = statement
		}
	}
	if first == nil || first.Kind() != "expression_statement" || !sameNode(first.NamedChild(0), added) {
		return false
	}
	throws := false
	walkSameScope(added, func(n *sitter.Node) {
		throws = throws || (throwingKinds[n.Kind()] && !sameNode(n, added))
	})
	return !throws
}

// stateTake is an addition to a property, or the cleanup that takes it back: the end or the
// entry it works on, and the property with the keys leading to it.
type stateTake struct {
	node   *sitter.Node
	kind   string
	target string
}

// A cleanup pairs with the addition it undoes: array_pop() with an append or array_push(),
// array_shift() with array_unshift(), unset($this->x[$k]) with $this->x[$k] = ...
const (
	takeLast  = "last"
	takeFirst = "first"
	takeEntry = "entry"
)

// stateTakes lists the targets of an addition or of a cleanup that are properties of the object
// or of its class, located at node, or at the target itself when there is none.
func (v *PHPVisitor) stateTakes(kind string, node *sitter.Node, targets ...*sitter.Node) []stateTake {
	var takes []stateTake
	for _, target := range targets {
		prop, ok := v.ownProperty(target)
		if !ok {
			continue
		}
		keys := ""
		for n := target; n != nil && n.Kind() == "subscript_expression"; n = n.Child(0) {
			key := ""
			if n.NamedChildCount() > 1 {
				key = compactCode(v.getContent(n.NamedChild(1)))
			}
			keys = "[" + key + "]" + keys
		}
		if node == nil {
			takes = append(takes, stateTake{node: target, kind: kind, target: prop + keys})
			continue
		}
		takes = append(takes, stateTake{node: node, kind: kind, target: prop + keys})
	}
	return takes
}

// takenIn lists what a statement shortens: the array an array_pop() or array_shift() takes by
// reference, the entries an unset() removes.
func (v *PHPVisitor) takenIn(n *sitter.Node) []stateTake {
	switch n.Kind() {
	case "function_call_expression":
		switch v.builtinName(n) {
		case "array_pop":
			return v.stateTakes(takeLast, nil, v.byRefStateArguments(n)...)
		case "array_shift":
			return v.stateTakes(takeFirst, nil, v.byRefStateArguments(n)...)
		}
	case "unset_statement":
		var entries []*sitter.Node
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if target := n.NamedChild(i); target.Kind() == "subscript_expression" {
				entries = append(entries, target)
			}
		}
		return v.stateTakes(takeEntry, nil, entries...)
	}
	return nil
}

// additionsIn lists, in source order, what a method adds to its properties and a finally block
// can take back, in its closures too: an append or array_push(), array_unshift(), an entry set.
func (v *PHPVisitor) additionsIn(method *sitter.Node) []stateTake {
	var additions []stateTake
	var walk func(*sitter.Node)
	walk = func(n *sitter.Node) {
		if n == nil {
			return
		}
		switch n.Kind() {
		case "anonymous_class", "class_declaration", "function_definition":
			return
		case "assignment_expression":
			if left := n.ChildByFieldName("left"); left != nil && left.Kind() == "subscript_expression" {
				if left.NamedChildCount() > 1 {
					additions = append(additions, v.stateTakes(takeEntry, n, left)...)
				} else {
					additions = append(additions, v.stateTakes(takeLast, n, left.Child(0))...)
				}
			}
		case "function_call_expression":
			switch v.builtinName(n) {
			case "array_push":
				additions = append(additions, v.stateTakes(takeLast, n, v.byRefStateArguments(n)...)...)
			case "array_unshift":
				additions = append(additions, v.stateTakes(takeFirst, n, v.byRefStateArguments(n)...)...)
			}
		}
		for i := uint(0); i < n.ChildCount(); i++ {
			walk(n.Child(i))
		}
	}
	walk(method.ChildByFieldName("body"))
	return additions
}

// ownProperty names the property of $this, or the static property of its class, that n reads or
// writes through any subscripts: items for $this->items[$key], static::$stack for self::$stack.
func (v *PHPVisitor) ownProperty(n *sitter.Node) (string, bool) {
	for n != nil && n.Kind() == "subscript_expression" {
		n = n.Child(0)
	}
	if n == nil || n.Kind() != "scoped_property_access_expression" {
		return v.isPropertyFetchOnThis(n)
	}
	if scope := strings.ToLower(v.getContent(n.ChildByFieldName("scope"))); scope != "self" && scope != "static" {
		return "", false
	}
	return "static::" + v.getContent(n.ChildByFieldName("name")), true
}

// thisPropertyOf returns the property of $this that n reads or writes, through any subscripts:
// $this->depth and $this->depth[$fiber] both give depth.
func (v *PHPVisitor) thisPropertyOf(n *sitter.Node) (string, bool) {
	for n != nil && n.Kind() == "subscript_expression" {
		n = n.Child(0)
	}
	if n == nil {
		return "", false
	}
	return v.isPropertyFetchOnThis(n)
}

// balancedCounter tells whether every write to a property of $this in a method is a counter
// that the method increments and puts back in its finally blocks: the same target ($this->depth
// or $this->depth[$fiber]) incremented by one as many times outside the finally blocks as it is
// decremented by one inside them, with no other write.
//
//	++$this->depth; / $this->depth += 1; / $this->depth[$f] = ($this->depth[$f] ?? 0) + 1;
//	try { ... } finally { $this->depth--; }
func (v *PHPVisitor) balancedCounter(method *sitter.Node, prop string) bool {
	target, other := "", false
	var increments, decrements []*sitter.Node
	write := func(n, left *sitter.Node, delta int) {
		t := v.getContent(left)
		inFinally := enclosingFinally(n, method) != nil
		switch {
		case target != "" && t != target:
			other = true
		case delta == 1 && !inFinally:
			increments = append(increments, n)
		case delta == -1 && inFinally:
			decrements = append(decrements, n)
		default:
			other = true
		}
		target = t
	}
	walkSameScope(method.ChildByFieldName("body"), func(n *sitter.Node) {
		switch n.Kind() {
		case "update_expression":
			left := n.NamedChild(0)
			if p, ok := v.thisPropertyOf(left); ok && p == prop {
				delta := -1
				if strings.Contains(v.getContent(n), "++") {
					delta = 1
				}
				write(n, left, delta)
			}
		case "augmented_assignment_expression", "assignment_expression":
			left := n.ChildByFieldName("left")
			if p, ok := v.thisPropertyOf(left); ok && p == prop {
				write(n, left, v.counterStep(n, left))
			}
		}
	})
	return !other && len(increments) > 0 && len(increments) == len(decrements) && v.pairedOnSamePaths(method, increments, decrements)
}

// pairedOnSamePaths tells whether each increment has its own decrement that runs on the same
// paths, in the finally block of a try that starts after the increment: if ($enabled) { ++$x; }
// is not undone by an unconditional $x-- (it would decrement when nothing was incremented).
func (v *PHPVisitor) pairedOnSamePaths(method *sitter.Node, increments, decrements []*sitter.Node) bool {
	used := make([]bool, len(decrements))
	for _, inc := range increments {
		incGuards, ok := guardsOf(inc, method)
		if !ok {
			return false
		}
		paired := false
		for i, dec := range decrements {
			fin := enclosingFinally(dec, method)
			if used[i] || fin == nil || fin.Parent() == nil || inc.EndByte() > fin.Parent().StartByte() ||
				exitsBetween(method, inc.EndByte(), fin.Parent().StartByte()) || exitsBetween(fin, fin.StartByte(), dec.StartByte()) {
				continue
			}
			if decGuards, ok := guardsOf(dec, method); ok && v.sameCounterPath(method, incGuards, decGuards, inc.EndByte(), dec.StartByte()) {
				used[i], paired = true, true
				break
			}
		}
		if !paired {
			return false
		}
	}
	return true
}

// counterStep returns +1 or -1 for an assignment that adds or removes one to its own target
// ($x += 1, $x -= 1, $x = $x + 1, $x = ($x ?? 0) + 1), and 0 for any other assignment.
func (v *PHPVisitor) counterStep(n, left *sitter.Node) int {
	compact := func(s string) string { return strings.Join(strings.Fields(s), "") }
	target, right := compact(v.getContent(left)), compact(v.getContent(n.ChildByFieldName("right")))
	if n.Kind() == "augmented_assignment_expression" {
		op := n.ChildByFieldName("operator")
		if op == nil || right != "1" {
			return 0
		}
		switch v.getContent(op) {
		case "+=":
			return 1
		case "-=":
			return -1
		}
		return 0
	}
	switch right {
	case target + "+1", "(" + target + "??0)+1":
		return 1
	case target + "-1":
		return -1
	}
	return 0
}

// runsOnEveryPath reports a statement written directly in the body of its function, not under a
// condition, a loop, a switch or a try.
func runsOnEveryPath(n *sitter.Node) bool {
	body := n.Parent()
	if body == nil || body.Kind() != "compound_statement" {
		return false
	}
	fn := body.Parent()
	return fn != nil && (fn.Kind() == "method_declaration" || fn.Kind() == "function_definition" || fn.Kind() == "anonymous_function")
}
