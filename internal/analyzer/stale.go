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
	propExtractors := make(map[string]string)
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

	for _, ctor := range constructors {
		nameNode := ctor.ChildByFieldName("name")
		v.curMethod, v.isWorkerSafeMethod = v.getContent(nameNode), v.hasAttribute(ctor, "WorkerSafe")
		v.checkStaleConstructorBody(ctor, fullName, propExtractors, reportedProps)
	}
}

// scanResetMethodClears returns the properties unconditionally cleared to null, [] or ” in reset().
func (v *PHPVisitor) scanResetMethodClears(body *sitter.Node) map[string]bool {
	for i := uint(0); i < body.NamedChildCount(); i++ {
		member := body.NamedChild(i)
		if member.Kind() != "method_declaration" {
			continue
		}
		nameNode := member.ChildByFieldName("name")
		methodBody := member.ChildByFieldName("body")
		if nameNode != nil && methodBody != nil && strings.EqualFold(v.getContent(nameNode), "reset") {
			return v.clearedOnEveryPath(methodBody)
		}
	}
	return nil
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

func (v *PHPVisitor) recordPropertyExtractor(member *sitter.Node, propExtractors map[string]string) {
	typeNode := member.ChildByFieldName("type")
	if typeNode == nil {
		return
	}
	cls := v.staleExtractorClass(v.getContent(typeNode))
	if cls == "" {
		return
	}
	for j := uint(0); j < member.ChildCount(); j++ {
		child := member.Child(j)
		if child.Kind() != "property_element" {
			continue
		}
		if nameNode := child.ChildByFieldName("name"); nameNode != nil {
			propExtractors[strings.TrimPrefix(v.getContent(nameNode), "$")] = cls
		}
	}
}

func (v *PHPVisitor) checkStalePromotions(constructor *sitter.Node, reportedProps map[string]bool, propExtractors map[string]string) {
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
			if cls := v.staleExtractorClass(v.getContent(typeNode)); cls != "" {
				if varName := v.parameterVarName(param); varName != "" {
					propExtractors[strings.TrimPrefix(varName, "$")] = cls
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
	// inElements is true while a loop body is read for one element of its array
	inElements      bool
	v               *PHPVisitor
	fullName        string
	localExtractors map[string]string
	propExtractors  map[string]string
	authLocals      map[string]bool
	extractedLocals map[string]staleExtraction
	reportedProps   map[string]bool
}

func (v *PHPVisitor) checkStaleConstructorBody(constructor *sitter.Node, fullName string, propExtractors map[string]string, reportedProps map[string]bool) {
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
	}
	walkSameScope(body, scan.visitNode)
}

func (v *PHPVisitor) constructorParamExtractors(constructor *sitter.Node) map[string]string {
	extractors := make(map[string]string)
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
		if cls := v.staleExtractorClass(v.getContent(typeNode)); cls != "" {
			extractors[varName] = cls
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

func (s *staleConstructorScan) visitNode(n *sitter.Node) {
	if n.Kind() == "foreach_statement" {
		s.trackForeach(n)
		return
	}
	if n.Kind() != "assignment_expression" && n.Kind() != "augmented_assignment_expression" {
		return
	}
	left := n.ChildByFieldName("left")
	right := n.ChildByFieldName("right")
	if left == nil || right == nil {
		return
	}

	if left.Kind() == "variable_name" && n.Kind() == "assignment_expression" {
		s.trackLocalAssignment(n, s.v.getContent(left), right)
		return
	}

	if n.Kind() == "assignment_expression" {
		if prop, ok := s.v.directThisProperty(left); ok && s.extractorOfProp(prop) == "" {
			if cls := s.directExtractorClass(right); cls != "" {
				s.propExtractors[prop] = cls
			}
		}
	}

	targets := s.v.collectThisPropertyTargets(left)
	if len(targets) == 0 {
		return
	}
	ext, ok := s.extractedFrom(right)
	if !ok {
		return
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
}

// trackForeach follows the locals a foreach writes: they hold a per-request value when the iterated
// one is. They no longer hold what they were assigned before only when the loop surely runs.
func (s *staleConstructorScan) trackForeach(n *sitter.Node) {
	source := n.NamedChild(0)
	ext, stale := s.extractedFrom(source)
	if !stale && (!runsOnEveryPath(n) || !isNonEmptyArrayLiteral(unwrapStaleParens(source))) {
		return
	}
	elements := s.arrayElements(unwrapStaleParens(source))
	for _, local := range s.foreachLocals(n) {
		delete(s.localExtractors, local)
		delete(s.authLocals, local)
		delete(s.extractedLocals, local)
		if stale {
			s.extractedLocals[local] = ext
		}
	}
	targets := foreachTargets(n)
	if stale || len(targets) == 0 || targets[len(targets)-1].Kind() != "variable_name" {
		return
	}
	s.trackElements(s.v.getContent(targets[len(targets)-1]), elements, n.ChildByFieldName("body"))
}

// trackElements follows the value of a loop over an array literal. The body is read with each service
// the array holds, then the value keeps the last element: the rest of the constructor reads that one.
func (s *staleConstructorScan) trackElements(value string, elements []staleElement, body *sitter.Node) {
	seen := map[staleElement]bool{}
	for i, element := range elements {
		delete(s.localExtractors, value)
		delete(s.authLocals, value)
		if element.class != "" {
			s.localExtractors[value] = element.class
		}
		if element.auth {
			s.authLocals[value] = true
		}
		// A loop nested in this one only reads its last element, or the work would multiply
		if i < len(elements)-1 && !s.inElements && !seen[element] && element != (staleElement{}) {
			seen[element] = true
			s.inElements = true
			walkSameScope(body, s.visitNode)
			s.inElements = false
		}
	}
}

// staleElement is what an element of an array gives access to: a service with per-request state, or
// the auth() guard.
type staleElement struct {
	class string
	auth  bool
}

func (s *staleConstructorScan) arrayElements(array *sitter.Node) []staleElement {
	if array == nil || array.Kind() != "array_creation_expression" {
		return nil
	}
	var elements []staleElement
	for i := uint(0); i < array.NamedChildCount(); i++ {
		if array.NamedChild(i).Kind() == "comment" {
			continue
		}
		value := lastNamedChild(array.NamedChild(i))
		elements = append(elements, staleElement{class: s.directExtractorClass(value), auth: s.isLaravelAuthReceiver(unwrapStaleParens(value))})
	}
	return elements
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
	if n == nil || n.Kind() != "array_creation_expression" || n.NamedChildCount() == 0 {
		return false
	}
	first := n.NamedChild(0)
	return first != nil && first.NamedChildCount() > 0 && first.NamedChild(0).Kind() != "variadic_unpacking"
}

func (s *staleConstructorScan) trackLocalAssignment(n *sitter.Node, local string, right *sitter.Node) {
	if cls := s.directExtractorClass(right); cls != "" {
		s.localExtractors[local] = cls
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
	if cls := s.directExtractorClass(obj); cls != "" {
		ext, ok := staleExtractorMethods[cls][method]
		return ext, ok
	}
	return staleExtraction{}, false
}

// matchAuthFacade recognizes Auth::user() and Auth::id(), the facade form of the auth() helper.
func (s *staleConstructorScan) matchAuthFacade(call *sitter.Node) (staleExtraction, bool) {
	scope, name := call.ChildByFieldName("scope"), call.ChildByFieldName("name")
	if scope == nil || name == nil || hasVariadicPlaceholder(call) || (scope.Kind() != "name" && scope.Kind() != "qualified_name") {
		return staleExtraction{}, false
	}
	class := s.v.resolveFQCN(s.v.getContent(scope))
	// Laravel aliases the facade as \Auth
	if !strings.EqualFold(class, "Illuminate\\Support\\Facades\\Auth") && !strings.EqualFold(class, "Auth") {
		return staleExtraction{}, false
	}
	ext, ok := staleLaravelAuthMethods[strings.ToLower(s.v.getContent(name))]
	return ext, ok
}

func (s *staleConstructorScan) isLaravelAuthReceiver(n *sitter.Node) bool {
	if n == nil {
		return false
	}
	if n.Kind() == "variable_name" {
		return s.authLocals[s.v.getContent(n)]
	}
	return s.isLaravelAuthCall(n)
}

func (s *staleConstructorScan) isLaravelAuthCall(n *sitter.Node) bool {
	return n != nil && n.Kind() == "function_call_expression" && !hasVariadicPlaceholder(n) && s.v.builtinName(n) == "auth"
}

func (s *staleConstructorScan) directExtractorClass(n *sitter.Node) string {
	n = unwrapStaleParens(n)
	if n == nil {
		return ""
	}
	if n.Kind() == "variable_name" {
		return s.localExtractors[s.v.getContent(n)]
	}
	if n.Kind() == "member_access_expression" || n.Kind() == "nullsafe_member_access_expression" {
		obj := n.ChildByFieldName("object")
		nameNode := n.ChildByFieldName("name")
		if obj != nil && s.v.getContent(obj) == "$this" && nameNode != nil && nameNode.Kind() == "name" {
			return s.extractorOfProp(s.v.getContent(nameNode))
		}
	}
	return ""
}

func (s *staleConstructorScan) extractorOfProp(prop string) string {
	if cls, ok := s.propExtractors[prop]; ok {
		return cls
	}
	if s.v.engine != nil {
		if t := s.v.engine.GetPropertyType(s.fullName, prop); t != "" {
			if cls := s.v.staleExtractorClass("\\" + strings.TrimPrefix(t, "\\")); cls != "" {
				s.propExtractors[prop] = cls
				return cls
			}
		}
	}
	return ""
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

// staleExtractorClass resolves each class of a type declaration and returns the first one whose
// methods expose per-request state (RequestStack, Security, TokenStorageInterface).
func (v *PHPVisitor) staleExtractorClass(typeStr string) string {
	for _, part := range strings.FieldsFunc(typeStr, func(r rune) bool { return r == '|' || r == '&' || r == '(' || r == ')' }) {
		name := strings.TrimPrefix(strings.TrimSpace(part), "?")
		if name == "" || strings.EqualFold(name, "null") {
			continue
		}
		fqcn := v.resolveFQCN(name)
		for class := range staleExtractorMethods {
			if strings.EqualFold(class, fqcn) {
				return class
			}
		}
	}
	return ""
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
