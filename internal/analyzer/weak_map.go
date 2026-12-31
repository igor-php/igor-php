package analyzer

import (
	"regexp"
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

// requestBoundTypes are the classes whose instances end with the request: PHP drops the entry of a
// \WeakMap with its key. Any other key may live as long as the worker (a service, a Doctrine metadata,
// an enum case), and its entry with it: \WeakMap alone proves nothing.
var requestBoundTypes = map[string]bool{
	`symfony\component\httpfoundation\request`:          true,
	`symfony\component\httpfoundation\response`:         true,
	`symfony\component\httpfoundation\jsonresponse`:     true,
	`symfony\component\httpfoundation\redirectresponse`: true,
	`symfony\component\httpfoundation\streamedresponse`: true,
	`illuminate\http\request`:                           true,
	`illuminate\http\response`:                          true,
	`illuminate\http\jsonresponse`:                      true,
	`illuminate\http\redirectresponse`:                  true,
	`psr\http\message\serverrequestinterface`:           true,
	// What a request builds for itself: a form, a mounted component. Services build them, none keeps them
	`symfony\component\form\forminterface`:      true,
	`symfony\component\form\form`:               true,
	`symfony\ux\twigcomponent\mountedcomponent`: true,
	// The nodes of a template end with its compilation
	`twig\node\node`:       true,
	`twig\node\modulenode`: true,
	`twig\node\bodynode`:   true,
}

// weakMapKeyType reads the class of the keys a docblock declares: @var \WeakMap<FormInterface, bool>.
var weakMapKeyType = regexp.MustCompile(`@(?:phpstan-|psalm-)?var\s+\\?WeakMap<\s*([^,<>]+?)\s*,`)

// maxKeyLookups bounds the locals followed to find the class of a key: two getters may read each other.
const maxKeyLookups = 5

const kernelEventNamespace = `symfony\component\httpkernel\event\`

// isWeakMapWrite reports a write that a \WeakMap property forgets with the request: an entry whose key
// is of one of the requestBoundTypes or a kernel event, or the map replaced by an empty one.
func (v *PHPVisitor) isWeakMapWrite(n, left, right *sitter.Node) bool {
	if v.inResetMethod() {
		return false // reset() owes the property a reset: see handleMutation
	}
	if v.isThisProperty(left) || v.isOwnStaticProperty(left) {
		return n.Kind() == "assignment_expression" && v.isWeakMapProperty(left) && v.isNewWeakMap(right)
	}
	key := v.requestBoundKey(left)
	return key != nil && !v.holdsKey(right, key)
}

// requestBoundKey returns the key of an entry of a \WeakMap property ($this->contexts[$request], or
// $this->contexts[$request]['host']) when its class ends with the request, nil otherwise.
func (v *PHPVisitor) requestBoundKey(entry *sitter.Node) *sitter.Node {
	for entry != nil && entry.Kind() == "subscript_expression" {
		base := entry.NamedChild(0)
		if base == nil || base.Kind() == "subscript_expression" {
			entry = base
			continue
		}
		if entry.NamedChildCount() != 2 || !v.isWeakMapProperty(base) {
			return nil
		}
		key := entry.NamedChild(1)
		class := v.keyClass(key, 0)
		if class == "" {
			class = v.documentedKeyClass(base)
		}
		class = strings.ToLower(strings.TrimPrefix(class, `\`))
		if strings.ContainsAny(class, "|&") {
			return nil // RequestEvent|EntityManagerInterface may be either
		}
		if requestBoundTypes[class] || strings.HasPrefix(class, kernelEventNamespace) {
			return key
		}
		return nil
	}
	return nil
}

// documentedKeyClass returns the class that the docblock of a \WeakMap property gives its keys, or ""
// without one: the code often reads such a key from a getter igor does not know ($request->attributes).
func (v *PHPVisitor) documentedKeyClass(property *sitter.Node) string {
	name := property.ChildByFieldName("name")
	class := property.Parent()
	for class != nil && class.Kind() != "declaration_list" {
		class = class.Parent()
	}
	if class == nil || name == nil {
		return ""
	}
	want := strings.TrimPrefix(v.getContent(name), "$")
	for i := uint(0); i < class.NamedChildCount(); i++ {
		member := class.NamedChild(i)
		if member.Kind() != "property_declaration" {
			continue
		}
		for j := uint(0); j < member.NamedChildCount(); j++ {
			declared := member.NamedChild(j).ChildByFieldName("name")
			if member.NamedChild(j).Kind() != "property_element" || declared == nil || strings.TrimPrefix(v.getContent(declared), "$") != want {
				continue
			}
			if doc := member.PrevSibling(); doc != nil && doc.Kind() == "comment" {
				if m := weakMapKeyType.FindStringSubmatch(v.getContent(doc)); m != nil {
					return v.typeClass(m[1])
				}
			}
			return ""
		}
	}
	return ""
}

// keyClass returns the class of a key, or "" when it is not known for sure: a parameter by its
// declared type, a local by the only value it is given, a getter by its return type. depth counts the
// locals already followed.
func (v *PHPVisitor) keyClass(n *sitter.Node, depth int) string {
	if depth > maxKeyLookups {
		return ""
	}
	switch n.Kind() {
	case "variable_name":
		name := v.getContent(n)
		fn := enclosingFunction(n)
		if fn == nil || name == "$this" {
			return ""
		}
		writes, param := v.stopsOf(fn).writes, v.parameterNamed(fn, name)
		switch {
		case v.weakMapScopeOf(fn).references[name]:
			return "" // $alias = &$request may replace it
		case param != nil && len(writes[name]) == 0:
			if t := param.ChildByFieldName("type"); t != nil && param.Kind() != "variadic_parameter" {
				return v.typeClass(v.getContent(t))
			}
		case param == nil && len(writes[name]) == 1:
			return v.assignedClass(fn, name, depth+1)
		}
		return ""
	case "member_call_expression", "nullsafe_member_call_expression":
		obj, method := n.ChildByFieldName("object"), n.ChildByFieldName("name")
		if v.engine == nil || obj == nil || method == nil || method.Kind() != "name" {
			return ""
		}
		class := v.resolveReceiverType(obj)
		if obj.Kind() == "variable_name" {
			class = v.keyClass(obj, depth)
		}
		if class == "" {
			return ""
		}
		return v.engine.GetMethodReturnType(class, v.getContent(method))
	}
	return ""
}

// assignedClass returns the class of the value a function gives a local: $request = $event->getRequest().
func (v *PHPVisitor) assignedClass(fn *sitter.Node, local string, depth int) string {
	class := ""
	walkSameScope(fn.ChildByFieldName("body"), func(n *sitter.Node) {
		left, right := n.ChildByFieldName("left"), n.ChildByFieldName("right")
		if n.Kind() == "assignment_expression" && left != nil && right != nil && left.Kind() == "variable_name" &&
			v.getContent(left) == local && right.Kind() == "member_call_expression" && v.baseVariable(right) != local {
			class = v.keyClass(right, depth)
		}
	})
	return class
}

// parameterNamed returns the parameter of a function with that name, nil if it has none.
func (v *PHPVisitor) parameterNamed(fn *sitter.Node, name string) *sitter.Node {
	params := fn.ChildByFieldName("parameters")
	for i := uint(0); params != nil && i < params.NamedChildCount(); i++ {
		if n := params.NamedChild(i).ChildByFieldName("name"); n != nil && v.getContent(n) == name {
			return params.NamedChild(i)
		}
	}
	return nil
}

func enclosingFunction(n *sitter.Node) *sitter.Node {
	for p := n.Parent(); p != nil; p = p.Parent() {
		switch p.Kind() {
		case "method_declaration", "function_definition", "anonymous_function", "arrow_function":
			return p
		}
	}
	return nil
}

func (v *PHPVisitor) isWeakMapProperty(n *sitter.Node) bool {
	if !v.isThisProperty(n) && !v.isOwnStaticProperty(n) {
		return false
	}
	name := n.ChildByFieldName("name")
	if name == nil {
		return false
	}
	return strings.EqualFold(v.propertyClass(strings.TrimPrefix(v.getContent(name), "$")), "WeakMap")
}

func (v *PHPVisitor) isNewWeakMap(n *sitter.Node) bool {
	return n != nil && n.Kind() == "object_creation_expression" && n.NamedChild(0) != nil &&
		strings.EqualFold(strings.TrimPrefix(v.resolveFQCN(v.getContent(n.NamedChild(0))), `\`), "WeakMap")
}

// weakMapScope is what the entries of a function are judged with, read once per function.
type weakMapScope struct {
	fn uint
	// references are the variables bound by reference: something else may replace what they hold
	references map[string]bool
	// holders are, for each key, the variables that may refer to it
	holders map[string]map[string]bool
}

func (v *PHPVisitor) weakMapScopeOf(fn *sitter.Node) *weakMapScope {
	if v.weakMapScope != nil && v.weakMapScope.fn == fn.StartByte() {
		return v.weakMapScope
	}
	scope := &weakMapScope{fn: fn.StartByte(), references: map[string]bool{}, holders: map[string]map[string]bool{}}
	var walk func(n *sitter.Node)
	walk = func(n *sitter.Node) {
		switch n.Kind() {
		case "arrow_function", "function_definition", "class_declaration", "anonymous_class":
			return // their variables are their own
		case "anonymous_function":
			if captured := useClause(n); captured != nil {
				walk(captured)
			}
			return
		case "reference_assignment_expression":
			scope.references[v.baseVariable(n.ChildByFieldName("left"))] = true
			scope.references[v.baseVariable(n.ChildByFieldName("right"))] = true
		case "by_ref":
			scope.references[v.baseVariable(n)] = true
		case "global_declaration":
			for i := uint(0); i < n.NamedChildCount(); i++ {
				scope.references[v.getContent(n.NamedChild(i))] = true
			}
		}
		for i := uint(0); i < n.NamedChildCount(); i++ {
			walk(n.NamedChild(i))
		}
	}
	if body := fn.ChildByFieldName("body"); body != nil {
		walk(body)
	}
	v.weakMapScope = scope
	return scope
}

// holdsKey reports a value that may refer to the key of its entry: before PHP 8.3, the garbage
// collector never frees such an entry. Reading the map with that key is not a reference to it.
func (v *PHPVisitor) holdsKey(value, key *sitter.Node) bool {
	fn := enclosingFunction(key)
	if fn == nil {
		return true
	}
	return v.refersTo(value, v.keyHolders(fn, key), v.stopsOf(fn).writes)
}

// refersTo reports whether an expression reads one of the holders, or a variable the function never
// wrote (a closure's captured one).
func (v *PHPVisitor) refersTo(n *sitter.Node, holders map[string]bool, writes map[string][]uint) bool {
	if n != nil && (n.Kind() == "anonymous_function" || n.Kind() == "arrow_function") {
		return v.captures(n, holders, writes)
	}
	if n == nil || v.requestBoundKey(n) != nil {
		return false // $this->failures[$request]
	}
	if v.isScalarExpression(n) {
		return false
	}
	if n.Kind() == "variable_name" {
		name := v.getContent(n)
		if known, listed := holders[name]; listed {
			return known
		}
		return name != "$this" && len(writes[name]) == 0
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if v.refersTo(n.NamedChild(i), holders, writes) {
			return true
		}
	}
	return false
}

// captures reports whether a closure keeps one of the holders: what its use() lists, or any variable an
// arrow function reads, whatever it returns.
func (v *PHPVisitor) captures(fn *sitter.Node, holders map[string]bool, writes map[string][]uint) bool {
	body := fn.ChildByFieldName("body")
	if fn.Kind() == "anonymous_function" {
		if body = useClause(fn); body == nil {
			return false
		}
	}
	kept := false
	var walk func(n *sitter.Node)
	walk = func(n *sitter.Node) {
		if n.Kind() == "variable_name" && v.parameterNamed(fn, v.getContent(n)) == nil {
			kept = kept || v.refersTo(n, holders, writes)
		}
		for i := uint(0); i < n.NamedChildCount(); i++ {
			walk(n.NamedChild(i))
		}
	}
	if body != nil {
		walk(body)
	}
	return kept
}

func useClause(fn *sitter.Node) *sitter.Node {
	for i := uint(0); i < fn.NamedChildCount(); i++ {
		if c := fn.NamedChild(i); c.Kind() == "anonymous_function_use_clause" {
			return c
		}
	}
	return nil
}

// isScalarExpression reports an expression that is never an object, whatever its operands hold:
// $check('public') || $check('private'), 'id-'.$request->getId(), (string) $uri.
func (v *PHPVisitor) isScalarExpression(n *sitter.Node) bool {
	switch n.Kind() {
	case "binary_expression":
		op := n.ChildByFieldName("operator")
		return op != nil && v.getContent(op) != "??" && v.getContent(op) != "+" // two arrays may be added
	case "unary_op_expression":
		return true
	case "cast_expression":
		kind := n.ChildByFieldName("type")
		if kind == nil {
			return false
		}
		switch strings.ToLower(v.getContent(kind)) {
		case "string", "int", "integer", "bool", "boolean", "float", "double":
			return true
		}
	}
	return false
}

// keyHolders returns the variables of a function that may refer to a key: the one it is read from, the
// parameters that may be or hold any object, and what is built from them or receives them
// ($context = new Context($request), $context->setRequest($request)). A scalar parameter is false.
func (v *PHPVisitor) keyHolders(fn, key *sitter.Node) map[string]bool {
	scope, base := v.weakMapScopeOf(fn), v.baseVariable(key)
	if known, ok := scope.holders[base]; ok {
		return known
	}
	holders := map[string]bool{}
	params := fn.ChildByFieldName("parameters")
	for i := uint(0); params != nil && i < params.NamedChildCount(); i++ {
		if name := v.parameterVarName(params.NamedChild(i)); name != "" {
			holders[name] = !v.isScalarParameter(params.NamedChild(i))
		}
	}
	holders[base] = true
	scope.holders[base] = holders

	growth := holderGrowth{v: v, base: base, holders: holders, writes: v.stopsOf(fn).writes, grown: true}
	for growth.grown {
		growth.grown = false
		walkSameScope(fn.ChildByFieldName("body"), growth.read)
	}
	return holders
}

// holderGrowth adds to the holders of a key the variables that a function builds from them.
type holderGrowth struct {
	v       *PHPVisitor
	base    string
	holders map[string]bool
	writes  map[string][]uint
	grown   bool
}

func (g *holderGrowth) hold(n *sitter.Node) {
	if name := g.v.baseVariable(n); name != "" && name != "$this" && !g.holders[name] {
		g.holders[name], g.grown = true, true
	}
}

func (g *holderGrowth) read(n *sitter.Node) {
	switch n.Kind() {
	case "assignment_expression", "augmented_assignment_expression", "reference_assignment_expression":
		left, right := n.ChildByFieldName("left"), n.ChildByFieldName("right")
		if left == nil || right == nil {
			return
		}
		if g.v.refersTo(right, g.holders, g.writes) {
			for _, target := range flattenTargets(left) {
				g.hold(target)
			}
		}
		if left.Kind() == "variable_name" && g.v.getContent(left) == g.base {
			g.hold(right) // $request = $event->getRequest(): the event refers to it
		}
	case "foreach_statement":
		if g.v.refersTo(n.NamedChild(0), g.holders, g.writes) {
			for _, target := range foreachTargets(n) {
				g.hold(target)
			}
		}
	case "member_call_expression", "nullsafe_member_call_expression", "scoped_call_expression", "function_call_expression":
		args := n.ChildByFieldName("arguments")
		if args == nil || !g.v.refersTo(args, g.holders, g.writes) {
			return
		}
		if object := n.ChildByFieldName("object"); object != nil {
			g.hold(object)
		}
		for i := uint(0); i < args.NamedChildCount(); i++ {
			if value := lastNamedChild(args.NamedChild(i)); value != nil && value.Kind() == "variable_name" {
				g.hold(value)
			}
		}
	}
}

// isScalarParameter reports a parameter whose type holds no object: string, ?int, bool|float.
func (v *PHPVisitor) isScalarParameter(param *sitter.Node) bool {
	t := param.ChildByFieldName("type")
	if t == nil {
		return false
	}
	for _, part := range strings.Split(strings.TrimPrefix(strings.ToLower(v.getContent(t)), "?"), "|") {
		switch strings.TrimSpace(part) {
		case "string", "int", "float", "bool", "true", "false", "null":
		default:
			return false
		}
	}
	return true
}

// baseVariable returns the variable an expression starts from: $event for $event->getRequest().
func (v *PHPVisitor) baseVariable(n *sitter.Node) string {
	for n != nil && n.Kind() != "variable_name" {
		n = n.NamedChild(0)
	}
	if n == nil {
		return ""
	}
	return v.getContent(n)
}
