package analyzer

import (
	"maps"
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

// Laravel code mostly reaches a service without injecting it: through a facade (View::share()), a
// helper (view()->share(), cache('key')) or the container (app('view')->share()). This file finds
// the class behind such a call for the call graph only. The rules never see these types: a call
// followed here can promote a finding, never add or remove one.

// laravelHelper is a global function that returns a service of the container, or calls it.
type laravelHelper struct {
	// service is the id of the service in the container.
	service string
	// method is what the helper calls on it when it is given an argument: cache('key') is
	// cache()->get('key'). Empty when the helper only returns the service.
	method string
	// arrayMethod is what it calls instead when that argument is an array: cache(['key' => 1], 60).
	arrayMethod string
	// param is the name of the first parameter, for named arguments (view(view: 'home')).
	param string
	// always is set when the helper calls method even without argument.
	always bool
	// counted is set when any argument makes the helper call method, not only the first one:
	// response(status: 404).
	counted bool
}

// laravelHelpers are the helpers of Illuminate/Foundation/helpers.php backed by a service. app()
// and resolve() are read apart: their argument names the service.
var laravelHelpers = map[string]laravelHelper{
	"__":           {service: "translator", method: "get", param: "key"},
	"action":       {service: "url", method: "action", param: "name", always: true},
	"asset":        {service: "url", method: "asset", param: "path", always: true},
	"auth":         {service: "auth", method: "guard", param: "guard"},
	"cache":        {service: "cache", method: "get", arrayMethod: "put", param: "key"},
	"config":       {service: "config", method: "get", arrayMethod: "set", param: "key"},
	"cookie":       {service: "cookie", method: "make", param: "name"},
	"decrypt":      {service: "encrypter", method: "decrypt", param: "value", always: true},
	"encrypt":      {service: "encrypter", method: "encrypt", param: "value", always: true},
	"event":        {service: "events", method: "dispatch", always: true},
	"logger":       {service: "log", method: "debug", param: "message"},
	"redirect":     {service: "redirect", method: "to", param: "to"},
	"request":      {service: "request", method: "input", arrayMethod: "only", param: "key"},
	"response":     {service: `Illuminate\Contracts\Routing\ResponseFactory`, method: "make", param: "content", counted: true},
	"route":        {service: "url", method: "route", param: "name", always: true},
	"secure_url":   {service: "url", method: "secure", param: "path", always: true},
	"session":      {service: "session", method: "get", arrayMethod: "put", param: "key"},
	"to_route":     {service: "redirect", method: "route", param: "route", always: true},
	"trans":        {service: "translator", method: "get", param: "key"},
	"trans_choice": {service: "translator", method: "choice", param: "key", always: true},
	"url":          {service: "url", method: "to", param: "path"},
	"validator":    {service: `Illuminate\Contracts\Validation\Factory`, method: "make", param: "data", counted: true},
	"view":         {service: "view", method: "make", param: "view", counted: true},
}

// laravelContainerTypes are the types whose make() and get() return the service their argument names.
var laravelContainerTypes = map[string]bool{
	`Illuminate\Contracts\Container\Container`:    true,
	`Illuminate\Contracts\Foundation\Application`: true,
	`Illuminate\Container\Container`:              true,
	`Illuminate\Foundation\Application`:           true,
	`Psr\Container\ContainerInterface`:            true,
}

// followsContainerCalls tells whether the project is a Laravel one, where app() and view() are
// the framework's helpers.
func (v *PHPVisitor) followsContainerCalls() bool {
	return v.engine != nil && v.framework == FrameworkLaravel
}

// recordContainerCall records in the call graph what a facade or a helper calls on its service.
func (v *PHPVisitor) recordContainerCall(n *sitter.Node) {
	if !v.followsContainerCalls() {
		return
	}
	var class, method string
	switch n.Kind() {
	case "scoped_call_expression":
		class, method = v.facadeCall(n)
	case "function_call_expression":
		class, method = v.helperCall(n)
	}
	if class != "" && method != "" {
		v.engine.RecordMethodCall(v.currentClass(), v.curMethod, class, method)
	}
}

// currentClass is the full name of the class being read.
func (v *PHPVisitor) currentClass() string {
	if v.namespace != "" {
		return v.namespace + "\\" + v.curClass
	}
	return v.curClass
}

// facadeCall returns the class behind a facade and the method called on it: View::share() gives
// Illuminate\View\Factory and share. Both are empty for the static method of any other class, and
// for a callable (View::share(...)), which calls nothing.
func (v *PHPVisitor) facadeCall(n *sitter.Node) (class, method string) {
	scope, name := n.ChildByFieldName("scope"), n.ChildByFieldName("name")
	if hasVariadicPlaceholder(n) || scope == nil || name == nil || name.Kind() != "name" || (scope.Kind() != "name" && scope.Kind() != "qualified_name") {
		return "", ""
	}
	service := v.engine.FacadeService(v.resolveFQCN(v.getContent(scope)))
	if service == "" {
		return "", ""
	}
	return v.serviceType(service), v.getContent(name)
}

// helperOf returns the laravelHelpers entry a function call names, with the lowercased name of
// the function. The name is empty when the call is to another function: one of the current
// namespace, or a callable (view(...)).
func (v *PHPVisitor) helperOf(n *sitter.Node) (string, laravelHelper) {
	fn := n.ChildByFieldName("function")
	if fn == nil || (fn.Kind() != "name" && fn.Kind() != "qualified_name") || hasVariadicPlaceholder(n) {
		return "", laravelHelper{}
	}
	raw := v.getContent(fn)
	name := strings.ToLower(strings.TrimPrefix(raw, "\\"))
	if raw[0] != '\\' && v.getShadowedFunctions(n.StartByte())[name] {
		return "", laravelHelper{}
	}
	helper, known := laravelHelpers[name]
	if !known && name != "app" && name != "resolve" {
		return "", laravelHelper{}
	}
	return name, helper
}

// helperCall returns the class of the service a helper calls and the method it calls on it:
// view('page') gives Illuminate\View\Factory and make. Both are empty when it only returns the
// service, as view() does.
func (v *PHPVisitor) helperCall(n *sitter.Node) (class, method string) {
	name, helper := v.helperOf(n)
	arg := v.firstArgument(n, helper.param)
	if name == "" || helper.service == "" {
		return "", ""
	}
	if arg == nil && !helper.always && !(helper.counted && hasArgument(n)) {
		return "", ""
	}
	method = helper.method
	if arg != nil && arg.Kind() == "array_creation_expression" && helper.arrayMethod != "" {
		method = helper.arrayMethod
	}
	return v.serviceType(helper.service), method
}

// containerType returns the class of an expression, looking behind the facades, the helpers and
// the container when its own type is unknown, or "".
func (v *PHPVisitor) containerType(n *sitter.Node) string {
	if n == nil || !v.followsContainerCalls() {
		return v.resolveReceiverType(n)
	}
	// Before the declared type: the container's get() returns mixed, its argument names the class
	if class := v.madeService(n); class != "" {
		return class
	}
	if class := v.containerVars[v.getContent(n)]; class != "" && n.Kind() == "variable_name" {
		return class
	}
	if class := v.resolveReceiverType(n); class != "" {
		return class
	}
	switch n.Kind() {
	case "parenthesized_expression":
		return v.containerType(n.NamedChild(0))
	case "function_call_expression":
		return v.helperType(n)
	case "scoped_call_expression":
		class, method := v.facadeCall(n)
		return v.returnedType(class, method)
	case "member_call_expression", "nullsafe_member_call_expression":
		if name := n.ChildByFieldName("name"); name != nil && name.Kind() == "name" {
			return v.returnedType(v.containerType(n.ChildByFieldName("object")), v.getContent(name))
		}
	}
	return ""
}

// helperType returns the class of what a helper returns: app('view') and view() give
// Illuminate\View\Factory, auth('api') what AuthManager::guard() declares.
func (v *PHPVisitor) helperType(n *sitter.Node) string {
	name, helper := v.helperOf(n)
	switch name {
	case "":
		return ""
	case "app":
		if v.firstArgument(n, "abstract") == nil {
			return `Illuminate\Contracts\Foundation\Application`
		}
		return v.serviceArgument(n, "abstract")
	case "resolve":
		return v.serviceArgument(n, "name")
	}
	if class, method := v.helperCall(n); method != "" {
		return v.returnedType(class, method)
	}
	return v.serviceType(helper.service)
}

// madeService returns the class of the service a call asks the container for: app()->make('view'),
// $container->get(Factory::class) or App::make('view'). It is empty for any other expression.
func (v *PHPVisitor) madeService(n *sitter.Node) string {
	name := n.ChildByFieldName("name")
	if name == nil {
		return ""
	}
	param := "abstract"
	switch v.getContent(name) {
	case "make", "makeWith":
	case "get":
		param = "id"
	default:
		return ""
	}
	var class string
	switch n.Kind() {
	case "member_call_expression", "nullsafe_member_call_expression":
		class = v.containerType(n.ChildByFieldName("object"))
	case "scoped_call_expression":
		class, _ = v.facadeCall(n)
	}
	if class == "" || (!laravelContainerTypes[class] && class != v.engine.ServiceClass("app")) {
		return ""
	}
	return v.serviceArgument(n, param)
}

// returnedType returns the class a method declares to return.
func (v *PHPVisitor) returnedType(class, method string) string {
	if class == "" || method == "" {
		return ""
	}
	return v.engine.GetMethodReturnType(class, method)
}

// serviceArgument returns the class of the service the first argument of a call names: 'view' or
// Factory::class. It is empty when the argument is not a constant.
func (v *PHPVisitor) serviceArgument(call *sitter.Node, param string) string {
	arg := v.firstArgument(call, param)
	if arg == nil {
		return ""
	}
	switch arg.Kind() {
	case "string", "encapsed_string":
		return v.serviceType(strings.ReplaceAll(strings.Trim(v.getContent(arg), `'"`), `\\`, `\`))
	case "class_constant_access_expression":
		class, isClass := strings.CutSuffix(v.getContent(arg), "::class")
		if !isClass || strings.HasPrefix(class, "$") {
			return ""
		}
		switch strings.ToLower(class) {
		case "self", "static":
			return v.serviceType(v.currentClass())
		case "parent":
			return ""
		}
		return v.serviceType(v.resolveFQCN(class))
	}
	return ""
}

// serviceType returns the class of a service, or the id itself when it is a class name the map
// does not bind: the container builds it.
func (v *PHPVisitor) serviceType(id string) string {
	if class := v.engine.ServiceClass(id); class != "" {
		return class
	}
	if strings.Contains(id, "\\") {
		return strings.TrimPrefix(id, "\\")
	}
	return ""
}

// firstArgument returns the value a call gives to its first parameter, or nil when that parameter
// is omitted. Named arguments may come in any order: app(parameters: [], abstract: 'view').
func (v *PHPVisitor) firstArgument(call *sitter.Node, param string) *sitter.Node {
	args := call.ChildByFieldName("arguments")
	seen := 0 // Not i: a comment is a named child too
	for i := uint(0); args != nil && i < args.NamedChildCount(); i++ {
		arg := args.NamedChild(i)
		if arg.Kind() != "argument" || arg.NamedChildCount() == 0 {
			continue
		}
		seen++
		value, name := arg.NamedChild(arg.NamedChildCount()-1), arg.ChildByFieldName("name")
		if name == nil {
			if seen == 1 && value.Kind() != "variadic_unpacking" {
				return value
			}
			continue
		}
		if param != "" && v.getContent(name) == param {
			return value
		}
	}
	return nil
}

// hasArgument tells whether a call passes at least one argument.
func hasArgument(call *sitter.Node) bool {
	args := call.ChildByFieldName("arguments")
	for i := uint(0); args != nil && i < args.NamedChildCount(); i++ {
		if args.NamedChild(i).Kind() == "argument" {
			return true
		}
	}
	return false
}

// deferContainerVar reads the service an assignment puts in a local variable ($view = app('view'))
// before the statement is walked, since its right side still reads the old value. The returned
// function records it. The type is kept apart from localVarTypes, which the rules read.
func (v *PHPVisitor) deferContainerVar(assignment *sitter.Node) func() {
	left, right := assignment.ChildByFieldName("left"), assignment.ChildByFieldName("right")
	if !v.followsContainerCalls() || left == nil || right == nil {
		return func() {}
	}
	if left.Kind() == "list_literal" || left.Kind() == "array_creation_expression" {
		return func() { v.forgetContainerVars(left) }
	}
	if left.Kind() != "variable_name" {
		return func() {}
	}
	local, class := v.getContent(left), v.containerType(right)
	return func() {
		if class != "" {
			v.containerVars[local] = class
		} else if assignment.Kind() == "assignment_expression" {
			delete(v.containerVars, local)
		}
	}
}

// forgetRebound drops the service of the local variables a statement other than an assignment
// gives another value: the targets of a foreach, $v = &$other and unset($v).
func (v *PHPVisitor) forgetRebound(n *sitter.Node, nodeType string) {
	switch nodeType {
	case "as":
		// Walked after the iterated expression, which still reads the old value, and before the body
		loop := n.Parent()
		if loop == nil || loop.Kind() != "foreach_statement" {
			return
		}
		for _, target := range foreachTargets(loop) {
			v.forgetContainerVars(target)
		}
	case "reference_assignment_expression":
		v.forgetContainerVars(n.ChildByFieldName("left"))
	case "unset_statement":
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if variable := n.NamedChild(i); variable.Kind() == "variable_name" {
				v.forgetContainerVars(variable)
			}
		}
	}
}

// forgetContainerVars drops the service of every local variable rebound by an assignment target,
// leaving untouched variables whose properties or array entries are written ([$v->theme] = ['dark']).
func (v *PHPVisitor) forgetContainerVars(target *sitter.Node) {
	if target == nil || len(v.containerVars) == 0 {
		return
	}
	switch target.Kind() {
	case "variable_name":
		delete(v.containerVars, v.getContent(target))
	case "by_ref":
		v.forgetContainerVars(lastNamedChild(target))
	case "list_literal":
		for _, elem := range destructuringTargets(target) {
			v.forgetContainerVars(elem)
		}
	case "array_creation_expression":
		for i := uint(0); i < target.NamedChildCount(); i++ {
			v.forgetContainerVars(target.NamedChild(i))
		}
	case "array_element_initializer":
		v.forgetContainerVars(lastNamedChild(target))
	}
}

// containerVarsIn returns the services the local variables of a function hold when it starts: none
// for a method, those of the enclosing scope for a closure, without the ones its parameters hide.
func (v *PHPVisitor) containerVarsIn(fn *sitter.Node) map[string]string {
	if fn.Kind() == "method_declaration" || fn.Kind() == "function_definition" {
		return make(map[string]string)
	}
	vars := maps.Clone(v.containerVars)
	params := fn.ChildByFieldName("parameters")
	for i := uint(0); params != nil && i < params.NamedChildCount(); i++ {
		if name := params.NamedChild(i).ChildByFieldName("name"); name != nil {
			delete(vars, v.getContent(name))
		}
	}
	return vars
}
