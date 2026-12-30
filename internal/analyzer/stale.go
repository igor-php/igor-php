package analyzer

import (
	"fmt"
	"strings"

	"github.com/igor-php/igor-php/pkg/symbol"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

// staleDependency describes an object that belongs to one request, or to the application clone of one
// request: a persistent service that keeps it keeps the first request's copy for the whole worker life.
type staleDependency struct {
	what string
	hint string
}

var staleDependencies = map[string]staleDependency{
	"Illuminate\\Http\\Request": {
		what: "the HTTP request",
		hint: "Resolve the current request when you need it, with the request() helper, or pass it to the method that uses it.",
	},
	"Symfony\\Component\\HttpFoundation\\Request": {
		what: "the HTTP request",
		hint: "Inject the RequestStack and read getCurrentRequest() when you need it, or pass the request to the method that uses it.",
	},
	"Symfony\\Component\\HttpFoundation\\Session\\SessionInterface": staleSymfonySession,
	"Symfony\\Component\\HttpFoundation\\Session\\Session":          staleSymfonySession,
	"Symfony\\Component\\Security\\Core\\Authentication\\Token\\TokenInterface": {
		what: "the security token",
		hint: "Inject Security or TokenStorageInterface and read getToken() when you need it, or pass the token to the method that uses it.",
	},
	"Symfony\\Component\\Security\\Core\\User\\UserInterface": {
		what: "the authenticated user",
		hint: "Inject Security and read getUser() when you need it, or pass the user to the method that uses it.",
	},
	"Illuminate\\Contracts\\Session\\Session": staleLaravelSession,
	"Illuminate\\Session\\Store":              staleLaravelSession,
	"Illuminate\\Contracts\\Auth\\Authenticatable": {
		what: "the authenticated user",
		hint: "Resolve the authenticated user when you need it, with auth()->user() or $request->user(), or pass the user to the method that uses it.",
	},
	"Illuminate\\Contracts\\Container\\Container":    staleContainer,
	"Illuminate\\Container\\Container":               staleContainer,
	"Illuminate\\Contracts\\Foundation\\Application": staleContainer,
	"Illuminate\\Foundation\\Application":            staleContainer,
	"Illuminate\\Contracts\\Config\\Repository":      staleConfig,
	"Illuminate\\Config\\Repository":                 staleConfig,
}

var (
	staleContainer = staleDependency{
		what: "the application container",
		hint: "Resolve the container when you need it, with the app() helper, or inject a closure that returns it.",
	}
	staleConfig = staleDependency{
		what: "the configuration repository",
		hint: "Read the configuration when you need it, with the config() helper, or copy the values you need in the constructor.",
	}
)

var (
	staleSymfonySession = staleDependency{
		what: "the HTTP session",
		hint: "Inject the RequestStack and read getSession() when you need it, or pass the session to the method that uses it.",
	}
	staleLaravelSession = staleDependency{
		what: "the HTTP session",
		hint: "Resolve the current session when you need it, with the session() helper or $request->session(), or pass it to the method that uses it.",
	}
)

// staleExtraction describes a per-request value read inside __construct() and stored on $this.
type staleExtraction struct {
	what   string
	source string
	hint   string
}

var (
	staleSecurityMethods = map[string]staleExtraction{
		"getuser": {
			what:   "the authenticated user",
			source: "Security::getUser()",
			hint:   "Keep Security and read getUser() in the method that needs it, or pass the user as a method argument.",
		},
		"gettoken": {
			what:   "the security token",
			source: "Security::getToken()",
			hint:   "Keep Security and read getToken() in the method that needs it, or pass the token as a method argument.",
		},
	}
	staleTokenStorageMethods = map[string]staleExtraction{
		"gettoken": {
			what:   "the security token",
			source: "TokenStorageInterface::getToken()",
			hint:   "Keep TokenStorageInterface and read getToken() in the method that needs it, or pass the token as a method argument.",
		},
	}
	staleExtractorMethods = map[string]map[string]staleExtraction{
		"Symfony\\Component\\HttpFoundation\\RequestStack": {
			"getcurrentrequest": {
				what:   "the HTTP request",
				source: "RequestStack::getCurrentRequest()",
				hint:   "Keep the RequestStack and read getCurrentRequest() in the method that needs it, or pass the value as a method argument.",
			},
			"getmainrequest": {
				what:   "the HTTP request",
				source: "RequestStack::getMainRequest()",
				hint:   "Keep the RequestStack and read getMainRequest() in the method that needs it, or pass the value as a method argument.",
			},
			"getparentrequest": {
				what:   "the HTTP request",
				source: "RequestStack::getParentRequest()",
				hint:   "Keep the RequestStack and read getParentRequest() in the method that needs it, or pass the value as a method argument.",
			},
			"getsession": {
				what:   "the HTTP session",
				source: "RequestStack::getSession()",
				hint:   "Keep the RequestStack and read getSession() in the method that needs it, or pass the value as a method argument.",
			},
		},
		"Symfony\\Bundle\\SecurityBundle\\Security":                                                 staleSecurityMethods,
		"Symfony\\Component\\Security\\Core\\Security":                                              staleSecurityMethods,
		"Symfony\\Component\\Security\\Core\\Authentication\\Token\\Storage\\TokenStorageInterface": staleTokenStorageMethods,
		"Symfony\\Component\\Security\\Core\\Authentication\\Token\\Storage\\TokenStorage":          staleTokenStorageMethods,
	}
	staleLaravelHelpers = map[string]staleExtraction{
		"request": {
			what:   "the HTTP request",
			source: "request()",
			hint:   "Call request() in the method that needs it, or pass the value as a method argument.",
		},
		"session": {
			what:   "the HTTP session",
			source: "session()",
			hint:   "Call session() in the method that needs it, or pass the value as a method argument.",
		},
	}
	staleLaravelAuthMethods = map[string]staleExtraction{
		"user": {
			what:   "the authenticated user",
			source: "auth()->user()",
			hint:   "Call auth()->user() in the method that needs it, or pass the user as a method argument.",
		},
		"id": {
			what:   "the authenticated user",
			source: "auth()->id()",
			hint:   "Call auth()->id() in the method that needs it, or pass the user ID as a method argument.",
		},
	}
)

// checkStaleDependencies flags the properties of a persistent service typed with a per-request object
// (request, session, security token/user, or Octane's cloned container/config), as well as constructor
// assignments that extract per-request state into service properties.
func (v *PHPVisitor) checkStaleDependencies(classNode *sitter.Node, fullName string) {
	if v.isTransientClass(fullName) {
		return
	}
	body := v.getClassBody(classNode)
	if body == nil {
		return
	}

	method, workerSafeMethod := v.curMethod, v.isWorkerSafeMethod
	defer func() { v.curMethod, v.isWorkerSafeMethod = method, workerSafeMethod }()

	reportedProps := make(map[string]bool)
	propExtractors := make(map[string][]string)
	var constructors []*sitter.Node

	for i := uint(0); i < body.ChildCount(); i++ {
		member := body.Child(i)
		if member.Kind() != "method_declaration" {
			continue
		}
		nameNode := member.ChildByFieldName("name")
		if nameNode != nil && strings.EqualFold(v.getContent(nameNode), "__construct") {
			constructors = append(constructors, member)
		}
	}

	var resetCleared map[string]bool
	if v.isReset && !v.isReadonlyClass {
		resetCleared = v.scanResetMethodClears(body)
	}
	ctorAssigned := v.scanConstructorAssignedProps(constructors)

	for i := uint(0); i < body.ChildCount(); i++ {
		member := body.Child(i)
		switch member.Kind() {
		case "property_declaration":
			v.curMethod, v.isWorkerSafeMethod = "", false
			v.recordPropertyExtractor(member, propExtractors)
			v.checkStaleProperty(member, member, "property_element", resetCleared, ctorAssigned, reportedProps)
		case "method_declaration":
			nameNode := member.ChildByFieldName("name")
			if nameNode == nil || !strings.EqualFold(v.getContent(nameNode), "__construct") {
				continue
			}
			v.curMethod, v.isWorkerSafeMethod = v.getContent(nameNode), v.hasAttribute(member, "WorkerSafe")
			v.checkStalePromotions(member, reportedProps, propExtractors)
		}
	}

	helperArgs := map[string]map[int]staleArgument{}
	for _, ctor := range constructors {
		nameNode := ctor.ChildByFieldName("name")
		v.curMethod, v.isWorkerSafeMethod = v.getContent(nameNode), v.hasAttribute(ctor, "WorkerSafe")
		v.checkStaleConstructorBody(ctor, fullName, propExtractors, reportedProps, helperArgs)
	}
	// What the constructor reads through a private method is as old as what it reads itself
	for i := uint(0); i < body.NamedChildCount(); i++ {
		member := body.NamedChild(i)
		name := member.ChildByFieldName("name")
		if member.Kind() == "method_declaration" && name != nil && v.constructorOnly[strings.ToLower(v.getContent(name))] {
			v.curMethod, v.isWorkerSafeMethod = v.getContent(name), v.hasAttribute(member, "WorkerSafe")
			v.checkStaleConstructorBody(member, fullName, propExtractors, reportedProps, helperArgs)
		}
	}
}

// scanResetMethodClears returns the properties unconditionally cleared to null, [], an empty string or unset() in reset(),
// or in the methods the kernel.reset tags name, for every service of the class.
func (v *PHPVisitor) scanResetMethodClears(body *sitter.Node) map[string]bool {
	if body == nil {
		return nil
	}
	clearedBy := make(map[string][]string)
	for i := uint(0); i < body.NamedChildCount(); i++ {
		member := body.NamedChild(i)
		if member.Kind() != "method_declaration" {
			continue
		}
		nameNode := member.ChildByFieldName("name")
		methodBody := member.ChildByFieldName("body")
		if nameNode != nil && methodBody != nil && v.isResetMethod(v.getContent(nameNode)) {
			for prop := range v.clearedOnEveryPath(methodBody) {
				clearedBy[prop] = append(clearedBy[prop], v.getContent(nameNode))
			}
		}
	}
	cleared := make(map[string]bool)
	for prop, methods := range clearedBy {
		cleared[prop] = v.resetsEveryService(methods)
	}
	return cleared
}

// scanConstructorAssignedProps lists the properties of $this written anywhere in __construct()
// (outside nested closures/classes). A property initialized in __construct() is not per-request
// scratch state, even on a ResetInterface service.
func (v *PHPVisitor) scanConstructorAssignedProps(constructors []*sitter.Node) map[string]bool {
	assigned := make(map[string]bool)
	for _, ctor := range constructors {
		body := ctor.ChildByFieldName("body")
		if body == nil {
			continue
		}
		walkSameScope(body, func(n *sitter.Node) {
			var targets []*sitter.Node
			switch n.Kind() {
			case "assignment_expression", "augmented_assignment_expression":
				targets = []*sitter.Node{n.ChildByFieldName("left")}
			case "reference_assignment_expression":
				// Either side: $user = &$this->user lets the local write the property
				targets = []*sitter.Node{n.ChildByFieldName("left"), n.ChildByFieldName("right")}
			case "foreach_statement":
				targets = foreachTargets(n)
			}
			for _, target := range targets {
				for _, prop := range v.collectThisPropertyTargets(target) {
					assigned[prop] = true
				}
			}
		})
	}
	return assigned
}

func (v *PHPVisitor) collectThisPropertyTargets(left *sitter.Node) []string {
	if prop, ok := v.directThisProperty(left); ok {
		return []string{prop}
	}
	if left != nil && left.Kind() == "by_ref" {
		return v.collectThisPropertyTargets(lastNamedChild(left))
	}
	if left == nil || left.Kind() != "list_literal" {
		return nil
	}
	var props []string
	for _, target := range destructuringTargets(left) {
		props = append(props, v.collectThisPropertyTargets(target)...)
	}
	return props
}

func (v *PHPVisitor) recordPropertyExtractor(member *sitter.Node, propExtractors map[string][]string) {
	typeNode := member.ChildByFieldName("type")
	if typeNode == nil {
		return
	}
	classes := v.staleExtractorClasses(v.getContent(typeNode))
	if len(classes) == 0 {
		return
	}
	for j := uint(0); j < member.ChildCount(); j++ {
		child := member.Child(j)
		if child.Kind() != "property_element" {
			continue
		}
		if nameNode := child.ChildByFieldName("name"); nameNode != nil {
			propExtractors[strings.TrimPrefix(v.getContent(nameNode), "$")] = classes
		}
	}
}

func (v *PHPVisitor) checkStalePromotions(constructor *sitter.Node, reportedProps map[string]bool, propExtractors map[string][]string) {
	params := constructor.ChildByFieldName("parameters")
	if params == nil {
		return
	}
	for j := uint(0); j < params.ChildCount(); j++ {
		param := params.Child(j)
		if param.Kind() != "property_promotion_parameter" {
			continue
		}
		v.checkStaleProperty(param, param, "variable_name", nil, nil, reportedProps)
		if typeNode := param.ChildByFieldName("type"); typeNode != nil {
			if classes := v.staleExtractorClasses(v.getContent(typeNode)); len(classes) > 0 {
				if varName := v.parameterVarName(param); varName != "" {
					propExtractors[strings.TrimPrefix(varName, "$")] = classes
				}
			}
		}
	}
}

// checkStaleProperty reports each property declared by n whose type names a stale dependency,
// unless it is non-promoted, non-readonly per-request state cleared in reset() on a resettable service.
func (v *PHPVisitor) checkStaleProperty(n, typed *sitter.Node, nameKind string, resetCleared, ctorAssigned, reportedProps map[string]bool) {
	typeNode := typed.ChildByFieldName("type")
	if typeNode == nil {
		return
	}
	dep, typeName, ok := v.staleType(v.getContent(typeNode))
	if !ok {
		return
	}

	for j := uint(0); j < n.ChildCount(); j++ {
		child := n.Child(j)
		if child.Kind() != nameKind {
			continue
		}
		nameNode := child
		if nameKind == "property_element" {
			if nameNode = child.ChildByFieldName("name"); nameNode == nil {
				continue
			}
		}
		prop := strings.TrimPrefix(v.getContent(nameNode), "$")
		if v.workerSafeProps[prop] {
			continue
		}
		if nameKind == "property_element" && !v.readonlyProps[prop] && resetCleared[prop] && !ctorAssigned[prop] {
			continue
		}
		reportedProps[prop] = true
		msg := fmt.Sprintf("Property '%s' of %s keeps %s (%s) across requests.", prop, v.curClass, dep.what, typeName)
		v.addFinding(n, symbol.RuleStaleDependency, msg, "This service outlives the request: it keeps the object of the first request. "+dep.hint, "ERROR")
	}
}

// staleConstructorScan tracks per-request sources and local variables across a constructor body.
type staleConstructorScan struct {
	helperArgs map[string]map[int]staleArgument // what the constructor passes to its private methods
	v               *PHPVisitor
	fullName        string
	localExtractors map[string][]string
	propExtractors  map[string][]string
	authLocals      map[string]bool
	extractedLocals map[string]staleExtraction
	reportedProps   map[string]bool
}

func (v *PHPVisitor) checkStaleConstructorBody(constructor *sitter.Node, fullName string, propExtractors map[string][]string, reportedProps map[string]bool, helperArgs map[string]map[int]staleArgument) {
	body := constructor.ChildByFieldName("body")
	if body == nil {
		return
	}
	scan := &staleConstructorScan{
		v:               v,
		fullName:        fullName,
		localExtractors: v.constructorParamExtractors(constructor),
		propExtractors:  propExtractors,
		authLocals:      make(map[string]bool),
		extractedLocals: make(map[string]staleExtraction),
		reportedProps:   reportedProps,
		helperArgs:      helperArgs,
	}
	scan.receiveArguments(constructor)
	scan.walkScope(body)
}

func (s *staleConstructorScan) walkScope(n *sitter.Node) {
	if n == nil {
		return
	}
	switch n.Kind() {
	case "anonymous_function", "arrow_function", "function_definition", "class_declaration", "anonymous_class":
		return
	}
	after := s.visitNode(n)
	for i := uint(0); i < n.ChildCount(); i++ {
		s.walkScope(n.Child(i))
	}
	if after != nil {
		after()
	}
}

func (v *PHPVisitor) constructorParamExtractors(constructor *sitter.Node) map[string][]string {
	extractors := make(map[string][]string)
	params := constructor.ChildByFieldName("parameters")
	if params == nil {
		return extractors
	}
	for j := uint(0); j < params.ChildCount(); j++ {
		param := params.Child(j)
		typeNode := param.ChildByFieldName("type")
		varName := v.parameterVarName(param)
		if typeNode == nil || varName == "" {
			continue
		}
		if classes := v.staleExtractorClasses(v.getContent(typeNode)); len(classes) > 0 {
			extractors[varName] = classes
		}
	}
	return extractors
}

func (v *PHPVisitor) parameterVarName(param *sitter.Node) string {
	for k := uint(0); k < param.ChildCount(); k++ {
		if child := param.Child(k); child.Kind() == "variable_name" {
			return v.getContent(child)
		}
	}
	return ""
}

// staleArgument is what the constructor gives a parameter of a private method: a per-request value, or
// a service that reads one.
type staleArgument struct {
	value   staleExtraction
	stale   bool
	classes []string
}

// passArguments records the arguments of a private method that only the constructor calls.
func (s *staleConstructorScan) passArguments(call *sitter.Node) {
	obj, name, args := call.ChildByFieldName("object"), call.ChildByFieldName("name"), call.ChildByFieldName("arguments")
	if obj == nil || name == nil || args == nil || s.v.getContent(obj) != "$this" || !s.v.constructorOnly[strings.ToLower(s.v.getContent(name))] {
		return
	}
	method := strings.ToLower(s.v.getContent(name))
	if s.helperArgs[method] == nil {
		s.helperArgs[method] = map[int]staleArgument{}
	}
	position := 0
	for i := uint(0); i < args.NamedChildCount(); i++ {
		arg := args.NamedChild(i)
		if arg.Kind() != "argument" {
			continue
		}
		known, value := s.helperArgs[method][position], lastNamedChild(arg)
		if ext, ok := s.extractedFrom(value); ok {
			known.value, known.stale = ext, true
		}
		known.classes = appendUniqueStrings(known.classes, s.directExtractorClasses(value)...)
		s.helperArgs[method][position] = known
		position++
	}
}

// receiveArguments gives the parameters of such a method what the constructor passed.
func (s *staleConstructorScan) receiveArguments(method *sitter.Node) {
	name, params := method.ChildByFieldName("name"), method.ChildByFieldName("parameters")
	if name == nil || params == nil {
		return
	}
	passed, position := s.helperArgs[strings.ToLower(s.v.getContent(name))], 0
	for i := uint(0); i < params.NamedChildCount(); i++ {
		local := s.v.parameterVarName(params.NamedChild(i))
		if local == "" {
			continue
		}
		if arg := passed[position]; arg.stale {
			s.extractedLocals[local] = arg.value
		} else if len(arg.classes) > 0 {
			s.localExtractors[local] = appendUniqueStrings(s.localExtractors[local], arg.classes...)
		}
		position++
	}
}

func (s *staleConstructorScan) visitNode(n *sitter.Node) func() {
	if n.Kind() == "member_call_expression" {
		s.passArguments(n)
		return nil
	}
	if n.Kind() == "foreach_statement" {
		return s.trackForeach(n)
	}
	if n.Kind() != "assignment_expression" && n.Kind() != "augmented_assignment_expression" {
		return nil
	}
	left := n.ChildByFieldName("left")
	right := n.ChildByFieldName("right")
	if left == nil || right == nil {
		return nil
	}

	if left.Kind() == "variable_name" && n.Kind() == "assignment_expression" {
		s.trackLocalAssignment(n, s.v.getContent(left), right)
		return nil
	}

	if n.Kind() == "assignment_expression" {
		if prop, ok := s.v.directThisProperty(left); ok && len(s.extractorsOfProp(prop)) == 0 {
			if classes := s.directExtractorClasses(right); len(classes) > 0 {
				s.propExtractors[prop] = classes
			}
		}
	}

	targets := s.v.collectThisPropertyTargets(left)
	if len(targets) == 0 {
		return nil
	}
	ext, ok := s.extractedFrom(right)
	if !ok {
		return nil
	}
	for _, prop := range targets {
		if s.v.workerSafeProps[prop] || s.reportedProps[prop] {
			continue
		}
		msg := fmt.Sprintf("Property '%s' of %s keeps a value from %s (%s) across requests.", prop, s.v.curClass, ext.what, ext.source)
		remediation := "This service outlives the request: a value read in __construct() comes from the first request (or is null at boot). " + ext.hint
		if s.v.addFinding(n, symbol.RuleStaleDependency, msg, remediation, "ERROR") == SourceReported {
			s.reportedProps[prop] = true
		}
	}
	return nil
}

// trackForeach follows the locals a foreach writes: inside the loop body the value may be any
// element of an array literal, and after the loop completes without breaking it holds the last element.
func (s *staleConstructorScan) trackForeach(n *sitter.Node) func() {
	source := n.NamedChild(0)
	ext, stale := s.extractedFrom(source)
	array := unwrapStaleParens(source)
	unconditionalLiteral := runsOnEveryPath(n) && isNonEmptyArrayLiteral(array)
	elements, trailingSpread := s.arrayElements(array)
	if !stale && !unconditionalLiteral && len(elements) == 0 {
		return nil
	}
	if stale || unconditionalLiteral {
		s.resetForeachLocals(n, stale, ext)
	}
	value := s.foreachValueVar(n)
	if stale || value == "" || len(elements) == 0 {
		return nil
	}
	s.applyElementsToLocal(value, elements)
	if unconditionalLiteral && !trailingSpread {
		return s.afterForeachFn(n, value, elements[len(elements)-1])
	}
	return nil
}

func (s *staleConstructorScan) resetForeachLocals(n *sitter.Node, stale bool, ext staleExtraction) {
	for _, local := range s.foreachLocals(n) {
		delete(s.localExtractors, local)
		delete(s.authLocals, local)
		delete(s.extractedLocals, local)
		if stale {
			s.extractedLocals[local] = ext
		}
	}
}

func (s *staleConstructorScan) foreachValueVar(n *sitter.Node) string {
	targets := foreachTargets(n)
	if len(targets) == 0 {
		return ""
	}
	valNode := targets[len(targets)-1]
	if valNode.Kind() == "by_ref" {
		valNode = lastNamedChild(valNode)
	}
	if valNode == nil || valNode.Kind() != "variable_name" {
		return ""
	}
	return s.v.getContent(valNode)
}

func (s *staleConstructorScan) applyElementsToLocal(value string, elements []staleElement) {
	var allClasses []string
	anyAuth := false
	for _, elem := range elements {
		allClasses = appendUniqueStrings(allClasses, elem.classes...)
		anyAuth = anyAuth || elem.auth
	}
	if len(allClasses) > 0 {
		s.localExtractors[value] = appendUniqueStrings(s.localExtractors[value], allClasses...)
	}
	if anyAuth {
		s.authLocals[value] = true
	}
}

func (s *staleConstructorScan) afterForeachFn(n *sitter.Node, value string, last staleElement) func() {
	body := n.ChildByFieldName("body")
	if hasLoopExit(body) {
		return nil
	}
	return func() {
		if bodyAssignsLocal(body, value, s.v) {
			return
		}
		delete(s.localExtractors, value)
		delete(s.authLocals, value)
		if len(last.classes) > 0 {
			s.localExtractors[value] = append([]string(nil), last.classes...)
		}
		if last.auth {
			s.authLocals[value] = true
		}
	}
}

type staleElement struct {
	classes []string
	auth    bool
}

func (s *staleConstructorScan) arrayElements(array *sitter.Node) ([]staleElement, bool) {
	if array == nil || array.Kind() != "array_creation_expression" {
		return nil, false
	}
	var elements []staleElement
	trailingSpread := false
	for i := uint(0); i < array.NamedChildCount(); i++ {
		item := array.NamedChild(i)
		if item.Kind() == "comment" {
			continue
		}
		if item.NamedChildCount() > 0 && item.NamedChild(0).Kind() == "variadic_unpacking" {
			trailingSpread = true
			continue
		}
		trailingSpread = false
		val := lastNamedChild(item)
		elements = append(elements, staleElement{
			classes: s.directExtractorClasses(val),
			auth:    s.isLaravelAuthReceiver(unwrapStaleParens(val)),
		})
	}
	return elements, trailingSpread
}

func hasLoopExit(body *sitter.Node) bool {
	if body == nil {
		return false
	}
	exits := false
	var walk func(*sitter.Node, bool)
	walk = func(n *sitter.Node, nestedLoopOrSwitch bool) {
		if n == nil || exits {
			return
		}
		switch n.Kind() {
		case "anonymous_function", "arrow_function", "function_definition", "class_declaration", "anonymous_class":
			return
		case "foreach_statement", "for_statement", "while_statement", "do_statement", "switch_statement":
			nestedLoopOrSwitch = true
		case "break_statement":
			if !nestedLoopOrSwitch || n.NamedChildCount() > 0 {
				exits = true
				return
			}
		}
		for i := uint(0); i < n.ChildCount(); i++ {
			walk(n.Child(i), nestedLoopOrSwitch)
		}
	}
	walk(body, false)
	return exits
}

func bodyAssignsLocal(body *sitter.Node, local string, v *PHPVisitor) bool {
	if body == nil {
		return false
	}
	assigned := false
	walkSameScope(body, func(n *sitter.Node) {
		if n.Kind() == "assignment_expression" {
			if left := n.ChildByFieldName("left"); left != nil && left.Kind() == "variable_name" && v.getContent(left) == local {
				assigned = true
			}
		}
	})
	return assigned
}

func appendUniqueStrings(dst []string, items ...string) []string {
	for _, item := range items {
		exists := false
		for _, cur := range dst {
			if cur == item {
				exists = true
				break
			}
		}
		if !exists {
			dst = append(dst, item)
		}
	}
	return dst
}

// foreachLocals names the variables a foreach writes, through a destructuring or a reference too.
func (s *staleConstructorScan) foreachLocals(n *sitter.Node) []string {
	var locals []string
	for _, target := range foreachTargets(n) {
		written := []*sitter.Node{target}
		if target.Kind() == "list_literal" {
			written = destructuringTargets(target)
		}
		for _, local := range written {
			if local.Kind() == "by_ref" {
				local = lastNamedChild(local)
			}
			if local != nil && local.Kind() == "variable_name" {
				locals = append(locals, s.v.getContent(local))
			}
		}
	}
	return locals
}

func isNonEmptyArrayLiteral(n *sitter.Node) bool {
	if n == nil || n.Kind() != "array_creation_expression" {
		return false
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		elem := n.NamedChild(i)
		if elem != nil && elem.Kind() != "comment" && elem.NamedChildCount() > 0 && elem.NamedChild(0).Kind() != "variadic_unpacking" {
			return true
		}
	}
	return false
}

func (s *staleConstructorScan) trackLocalAssignment(n *sitter.Node, local string, right *sitter.Node) {
	if classes := s.directExtractorClasses(right); len(classes) > 0 {
		s.localExtractors[local] = append([]string(nil), classes...)
		delete(s.authLocals, local)
		delete(s.extractedLocals, local)
		return
	}
	if s.isLaravelAuthReceiver(unwrapStaleParens(right)) {
		s.authLocals[local] = true
		delete(s.localExtractors, local)
		delete(s.extractedLocals, local)
		return
	}
	if ext, ok := s.extractedFrom(right); ok {
		s.extractedLocals[local] = ext
		delete(s.localExtractors, local)
		delete(s.authLocals, local)
		return
	}
	if stmt := n.Parent(); stmt != nil && runsOnEveryPath(stmt) {
		delete(s.localExtractors, local)
		delete(s.authLocals, local)
		delete(s.extractedLocals, local)
	}
}

func (s *staleConstructorScan) extractedFrom(expr *sitter.Node) (staleExtraction, bool) {
	if expr == nil {
		return staleExtraction{}, false
	}
	switch expr.Kind() {
	case "anonymous_function", "arrow_function", "function_definition", "class_declaration", "anonymous_class", "method_declaration":
		return staleExtraction{}, false
	case "variable_name":
		if ext, ok := s.extractedLocals[s.v.getContent(expr)]; ok {
			return ext, true
		}
	case "function_call_expression":
		if !hasVariadicPlaceholder(expr) {
			if ext, ok := staleLaravelHelpers[s.v.builtinName(expr)]; ok {
				return ext, true
			}
		}
	case "scoped_call_expression":
		if ext, ok := s.matchAuthFacade(expr); ok {
			return ext, true
		}
	case "member_call_expression", "nullsafe_member_call_expression":
		if !hasVariadicPlaceholder(expr) {
			if ext, ok := s.matchMemberExtraction(expr); ok {
				return ext, true
			}
		}
	}
	for i := uint(0); i < expr.ChildCount(); i++ {
		if ext, ok := s.extractedFrom(expr.Child(i)); ok {
			return ext, true
		}
	}
	return staleExtraction{}, false
}

func (s *staleConstructorScan) matchMemberExtraction(call *sitter.Node) (staleExtraction, bool) {
	obj := unwrapStaleParens(call.ChildByFieldName("object"))
	nameNode := call.ChildByFieldName("name")
	if obj == nil || nameNode == nil || nameNode.Kind() != "name" {
		return staleExtraction{}, false
	}
	method := strings.ToLower(s.v.getContent(nameNode))
	if s.isLaravelAuthReceiver(obj) {
		ext, ok := staleLaravelAuthMethods[method]
		return ext, ok
	}
	for _, cls := range s.directExtractorClasses(obj) {
		if ext, ok := staleExtractorMethods[cls][method]; ok {
			return ext, true
		}
	}
	return staleExtraction{}, false
}

// matchAuthFacade recognizes Auth::user() and Auth::id(), the facade form of the auth() helper.
func (s *staleConstructorScan) matchAuthFacade(call *sitter.Node) (staleExtraction, bool) {
	name, ok := s.authFacadeMethod(call)
	if !ok {
		return staleExtraction{}, false
	}
	ext, ok := staleLaravelAuthMethods[name]
	return ext, ok
}

func (s *staleConstructorScan) authFacadeMethod(call *sitter.Node) (string, bool) {
	if call == nil || call.Kind() != "scoped_call_expression" || hasVariadicPlaceholder(call) {
		return "", false
	}
	scope, name := call.ChildByFieldName("scope"), call.ChildByFieldName("name")
	if scope == nil || name == nil || (scope.Kind() != "name" && scope.Kind() != "qualified_name") {
		return "", false
	}
	class := s.v.resolveFQCN(s.v.getContent(scope))
	// Laravel aliases the facade as \Auth
	if !strings.EqualFold(class, "Illuminate\\Support\\Facades\\Auth") && !strings.EqualFold(class, "Auth") {
		return "", false
	}
	return strings.ToLower(s.v.getContent(name)), true
}

func (s *staleConstructorScan) isLaravelAuthReceiver(n *sitter.Node) bool {
	if n == nil {
		return false
	}
	if n.Kind() == "variable_name" {
		return s.authLocals[s.v.getContent(n)]
	}
	if method, ok := s.authFacadeMethod(n); ok && method == "guard" {
		return true
	}
	return s.isLaravelAuthCall(n)
}

func (s *staleConstructorScan) isLaravelAuthCall(n *sitter.Node) bool {
	return n != nil && n.Kind() == "function_call_expression" && !hasVariadicPlaceholder(n) && s.v.builtinName(n) == "auth"
}

func (s *staleConstructorScan) directExtractorClasses(n *sitter.Node) []string {
	n = unwrapStaleParens(n)
	if n == nil {
		return nil
	}
	if n.Kind() == "variable_name" {
		return s.localExtractors[s.v.getContent(n)]
	}
	if n.Kind() == "member_access_expression" || n.Kind() == "nullsafe_member_access_expression" {
		obj := n.ChildByFieldName("object")
		nameNode := n.ChildByFieldName("name")
		if obj != nil && s.v.getContent(obj) == "$this" && nameNode != nil && nameNode.Kind() == "name" {
			return s.extractorsOfProp(s.v.getContent(nameNode))
		}
	}
	return nil
}

func (s *staleConstructorScan) extractorsOfProp(prop string) []string {
	if classes, ok := s.propExtractors[prop]; ok {
		return classes
	}
	if s.v.engine != nil {
		if t := s.v.engine.GetPropertyType(s.fullName, prop); t != "" {
			if classes := s.v.staleExtractorClasses("\\" + strings.TrimPrefix(t, "\\")); len(classes) > 0 {
				s.propExtractors[prop] = classes
				return classes
			}
		}
	}
	return nil
}

func (v *PHPVisitor) directThisProperty(n *sitter.Node) (string, bool) {
	for n != nil && n.Kind() == "subscript_expression" {
		n = n.Child(0)
	}
	if !v.isThisProperty(n) {
		return "", false
	}
	nameNode := n.ChildByFieldName("name")
	if nameNode == nil || nameNode.Kind() != "name" {
		return "", false
	}
	return v.getContent(nameNode), true
}

func unwrapStaleParens(n *sitter.Node) *sitter.Node {
	for n != nil && n.Kind() == "parenthesized_expression" && n.NamedChildCount() == 1 {
		n = n.NamedChild(0)
	}
	return n
}

// staleExtractorClasses resolves each class of a type declaration and returns the ones whose
// methods expose per-request state (RequestStack, Security, TokenStorageInterface).
func (v *PHPVisitor) staleExtractorClasses(typeStr string) []string {
	var classes []string
	for _, part := range strings.FieldsFunc(typeStr, func(r rune) bool { return r == '|' || r == '&' || r == '(' || r == ')' }) {
		name := strings.TrimPrefix(strings.TrimSpace(part), "?")
		if name == "" || strings.EqualFold(name, "null") {
			continue
		}
		fqcn := v.resolveFQCN(name)
		for class := range staleExtractorMethods {
			if strings.EqualFold(class, fqcn) {
				classes = appendUniqueStrings(classes, class)
			}
		}
	}
	return classes
}

// staleType resolves each class of a type declaration (nullable and union types included)
// and returns the first one that is a stale dependency. Without Octane, the container and the
// config are the same for every request: only the request is.
func (v *PHPVisitor) staleType(typeStr string) (staleDependency, string, bool) {
	for _, part := range strings.FieldsFunc(typeStr, func(r rune) bool { return r == '|' || r == '&' || r == '(' || r == ')' }) {
		name := strings.TrimPrefix(strings.TrimSpace(part), "?")
		if name == "" || strings.EqualFold(name, "null") {
			continue
		}
		// Class names are case-insensitive in PHP
		fqcn := v.resolveFQCN(name)
		for class, dep := range staleDependencies {
			if strings.EqualFold(class, fqcn) {
				return dep, class, true
			}
		}
	}
	return staleDependency{}, "", false
}
