package analyzer

import (
	"math"
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

// Narrow exemptions for writes that cannot carry state from one request to the next (#105).

// resetMethodNames are the methods whose empty-value writes are the reset itself. Exact names only:
// prefixes such as resetRequestFormats() can memoize.
var resetMethodNames = map[string]bool{"clear": true, "close": true, "__destruct": true}

// requestScopedWords mark a lazy initializer that could capture the first request's data.
var requestScopedWords = []string{"request", "session", "token"}

// isLazyInit reports `$this->x ??= new Foo(...)` built only from constants and injected services:
// every request would build the same object, so the first one winning is harmless. An argument read
// from a method parameter, a local variable, the request, the session or a token keeps it reported.
func (v *PHPVisitor) isLazyInit(n, left, right *sitter.Node) bool {
	if n.Kind() != "augmented_assignment_expression" || !hasChildKind(n, "??=") {
		return false
	}
	if !v.isThisProperty(left) || right.Kind() != "object_creation_expression" {
		return false
	}

	lower := strings.ToLower(v.getContent(right))
	for _, word := range requestScopedWords {
		if strings.Contains(lower, word) {
			return false
		}
	}

	// A call (even on an injected service, e.g. $this->identity->getUser()) may return per-request data
	return !v.hasVariableOtherThanThis(right) && !hasCall(right)
}

// isResetMethodWrite reports an empty value (null, [], 0, false, ”) written to a property in
// clear(), close() or __destruct(): that write is what frees the state. reset() itself is already
// tracked by the reset check, as is any method a kernel.reset tag names.
func (v *PHPVisitor) isResetMethodWrite(n, left, right *sitter.Node) bool {
	if n.Kind() != "assignment_expression" || !v.inUntrackedResetMethod() {
		return false
	}
	if !v.isThisProperty(left) && !v.isOwnStaticProperty(left) {
		return false
	}
	return v.isEmptyValue(right)
}

// inUntrackedResetMethod reports a clear(), close() or __destruct() the reset check does not track.
func (v *PHPVisitor) inUntrackedResetMethod() bool {
	return resetMethodNames[strings.ToLower(v.curMethod)] && !v.inResetMethod()
}

// isExemptWrite reports an assignment that cannot carry state from one request to the next (#105).
func (v *PHPVisitor) isExemptWrite(n, left, right *sitter.Node) bool {
	if left == nil || right == nil {
		return false
	}
	return v.isLazyInit(n, left, right) || v.isResetMethodWrite(n, left, right) || v.isResetMethodDestructuring(n, left, right) ||
		v.isEndOfRequestClear(n, left, right)
}

// isResetMethodDestructuring is isResetMethodWrite for a destructuring: [$this->a, [$this->b]] =
// [null, [[]]] in clear(), close() or __destruct() empties each property it writes. Every target
// must be a property (or a local) given an empty value: [$this->items[]] = [null] appends.
func (v *PHPVisitor) isResetMethodDestructuring(n, left, right *sitter.Node) bool {
	if n.Kind() != "assignment_expression" || left.Kind() != "list_literal" {
		return false
	}
	return v.inUntrackedResetMethod() && v.emptiesTargets(left, right)
}

// emptiesTargets reports a destructuring target given an empty value: a property of $this or a
// static of the class given an empty value (or nothing), a local given anything, or a nested
// destructuring whose own targets all get one. Keyed forms are not matched.
func (v *PHPVisitor) emptiesTargets(target, value *sitter.Node) bool {
	switch {
	case target == nil:
		// A skipped element: [, $this->a]
		return true
	case target.Kind() == "variable_name":
		// A local is not state. A global target is reported on its own (reportGlobalTargets), so it
		// does not take away the exemption of the properties emptied next to it
		return true
	case target.Kind() == "list_literal":
		return v.emptiesList(target, value)
	case v.isThisProperty(target) || v.isOwnStaticProperty(target):
		return value == nil || v.isEmptyValue(value)
	}
	// $this->items[] or $this->map['key'] adds an entry, by_ref keeps a reference
	return false
}

// emptiesList matches the elements of a destructuring with those of the array literal it is given,
// by position.
func (v *PHPVisitor) emptiesList(list, value *sitter.Node) bool {
	targets, keyed := listSlots(list)
	if keyed {
		return false
	}
	var values []*sitter.Node
	if value != nil {
		if value.Kind() != "array_creation_expression" {
			return false
		}
		for i := uint(0); i < value.NamedChildCount(); i++ {
			element := value.NamedChild(i)
			if element.NamedChildCount() != 1 {
				// 'key' => value, ...$spread
				return false
			}
			values = append(values, element.NamedChild(0))
		}
	}
	for i, target := range targets {
		var assigned *sitter.Node
		if i < len(values) {
			assigned = values[i]
		}
		if !v.emptiesTargets(target, assigned) {
			return false
		}
	}
	return true
}

// listSlots lists the elements of a destructuring by position, nil for a skipped one, and reports
// a keyed form.
func listSlots(list *sitter.Node) (slots []*sitter.Node, keyed bool) {
	var current *sitter.Node
	open := false
	for i := uint(0); i < list.ChildCount(); i++ {
		c := list.Child(i)
		switch {
		case c.Kind() == "=>":
			keyed = true
		case c.Kind() == "[" || c.Kind() == "(":
			open = true
		case c.Kind() == "," || c.Kind() == "]" || c.Kind() == ")":
			if open && (c.Kind() == "," || current != nil) {
				slots = append(slots, current)
			}
			current = nil
		case c.IsNamed():
			current = c
		}
	}
	return slots, keyed
}

// destructuringTargets lists the variables a destructuring writes, in order. A keyed form
// (['id' => $this->id]) puts each key before its target: the keys are read, not written.
func destructuringTargets(list *sitter.Node) []*sitter.Node {
	var out []*sitter.Node
	for i := uint(0); i < list.ChildCount(); i++ {
		c := list.Child(i)
		if !c.IsNamed() {
			continue
		}
		if next := list.Child(i + 1); next != nil && next.Kind() == "=>" {
			continue
		}
		out = append(out, c)
	}
	return out
}

// referenceTargets lists what a destructuring binds by reference ([&$first, [&$second]] = ...),
// through the destructurings it nests.
func referenceTargets(list *sitter.Node) []*sitter.Node {
	var out []*sitter.Node
	for _, target := range destructuringTargets(list) {
		switch target.Kind() {
		case "list_literal":
			out = append(out, referenceTargets(target)...)
		case "by_ref":
			if bound := lastNamedChild(target); bound != nil {
				out = append(out, bound)
			}
		}
	}
	return out
}

// foreachTargets lists what a foreach writes on each iteration: its value, and its key when it
// has one. They may be a property ($this->current), a destructuring or a reference.
func foreachTargets(foreach *sitter.Node) []*sitter.Node {
	var out []*sitter.Node
	for i := uint(1); i < foreach.NamedChildCount(); i++ {
		c := foreach.NamedChild(i)
		if c.Kind() == "compound_statement" || c.Kind() == "colon_block" || strings.HasSuffix(c.Kind(), "_statement") {
			break
		}
		if c.Kind() == "pair" {
			for j := uint(0); j < c.NamedChildCount(); j++ {
				out = append(out, c.NamedChild(j))
			}
			continue
		}
		out = append(out, c)
	}
	return out
}

// byRefParam names the parameter a function changes by reference: its position, or -1 when every
// argument is passed by reference, and its name for named arguments.
type byRefParam struct {
	index int
	name  string
}

// envByRefFunctions change the array (or variable) passed to them by reference. Only the argument
// in that position is a write: preg_match('/x/', $_ENV['APP_ENV']) only reads the environment.
var envByRefFunctions = map[string]byRefParam{
	"array_pop": {0, "array"}, "array_push": {0, "array"}, "array_shift": {0, "array"}, "array_unshift": {0, "array"},
	"array_splice": {0, "array"}, "array_walk": {0, "array"}, "array_walk_recursive": {0, "array"},
	"sort": {0, "array"}, "rsort": {0, "array"}, "usort": {0, "array"}, "uasort": {0, "array"}, "uksort": {0, "array"},
	"ksort": {0, "array"}, "krsort": {0, "array"}, "asort": {0, "array"}, "arsort": {0, "array"},
	"natsort": {0, "array"}, "natcasesort": {0, "array"}, "shuffle": {0, "array"}, "extract": {0, "array"},
	"array_multisort": {-1, ""}, "settype": {0, "var"}, "parse_str": {1, "result"},
	"preg_match": {2, "matches"}, "preg_match_all": {2, "matches"}, "str_replace": {3, "count"},
	"str_ireplace": {3, "count"},
}

// isEnvRead reports a read of $_ENV: it holds the process environment, not request data. Writes
// ($_ENV[...] = ..., unset($_ENV[...])), references (=& $_ENV, foreach by reference) and by-reference
// arguments (array_pop($_ENV)) still poison every later request and stay reported.
func (v *PHPVisitor) isEnvRead(n *sitter.Node) bool {
	if v.getContent(n) != "$_ENV" {
		return false
	}

	// Climb to the outermost $_ENV[...][...] access
	target := n
	for parent := target.Parent(); parent != nil && parent.Kind() == "subscript_expression" && sameNode(parent.Child(0), target); parent = target.Parent() {
		target = parent
	}

	parent := target.Parent()
	if parent == nil {
		return true
	}
	switch parent.Kind() {
	case "assignment_expression", "augmented_assignment_expression":
		left := parent.ChildByFieldName("left")
		if left != nil && left.Kind() == "list_literal" && len(referenceTargets(left)) > 0 {
			// ['TENANT' => &$tenant] = $_ENV aliases an entry, as $tenant = &$_ENV['TENANT'] does
			return false
		}
		return !sameNode(left, target)
	case "reference_assignment_expression", "update_expression", "unset_statement", "by_ref":
		// $env = &$_ENV aliases it: writes through $env change the process environment
		return false
	case "foreach_statement":
		return !foreachByRef(parent, v.getContent)
	case "argument":
		return !v.isByRefCallArgument(parent)
	}
	return true
}

// foreachByRef reports foreach ($_ENV as &$value) or foreach ($_ENV as $k => &$value).
func foreachByRef(n *sitter.Node, content func(*sitter.Node) string) bool {
	for i := uint(0); i < n.ChildCount(); i++ {
		child := n.Child(i)
		if child.Kind() == "by_ref" || (child.Kind() == "pair" && strings.Contains(content(child), "&")) {
			return true
		}
	}
	return false
}

// isByRefCallArgument reports an argument passed in the by-reference position of a PHP function
// known to change it. A function of another namespace that shares its name is not that function.
func (v *PHPVisitor) isByRefCallArgument(argument *sitter.Node) bool {
	args := argument.Parent()
	if args == nil {
		return false
	}
	call := args.Parent()
	if call == nil || call.Kind() != "function_call_expression" {
		return false
	}
	param, found := envByRefFunctions[v.builtinName(call)]
	if !found {
		return false
	}
	if param.index < 0 {
		return true
	}
	if argName := argument.ChildByFieldName("name"); argName != nil {
		return strings.EqualFold(v.getContent(argName), param.name)
	}
	position := 0
	for i := uint(0); i < args.NamedChildCount(); i++ {
		arg := args.NamedChild(i)
		if sameNode(arg, argument) {
			return position == param.index
		}
		if arg.Kind() == "argument" {
			position++
		}
	}
	return false
}

func (v *PHPVisitor) isThisProperty(n *sitter.Node) bool {
	if n == nil || n.Kind() != "member_access_expression" {
		return false
	}
	obj := n.ChildByFieldName("object")
	return obj != nil && v.getContent(obj) == "$this"
}

func (v *PHPVisitor) isOwnStaticProperty(n *sitter.Node) bool {
	if n == nil || n.Kind() != "scoped_property_access_expression" {
		return false
	}
	scope := n.ChildByFieldName("scope")
	if scope == nil {
		return false
	}
	switch strings.ToLower(v.getContent(scope)) {
	case "self", "static":
		return true
	}
	return false
}

func (v *PHPVisitor) isEmptyValue(n *sitter.Node) bool {
	value := strings.TrimSpace(v.getContent(n))
	// Strings are compared as written: ' ' is not empty
	if value == "''" || value == `""` {
		return true
	}
	if strings.ContainsAny(value, `'"`) {
		return false
	}
	switch strings.ToLower(strings.Join(strings.Fields(value), "")) {
	case "null", "[]", "array()", "0", "false":
		return true
	}
	return false
}

// hasCall reports whether an expression calls a function or a method.
func hasCall(n *sitter.Node) bool {
	switch n.Kind() {
	case "function_call_expression", "member_call_expression", "nullsafe_member_call_expression", "scoped_call_expression":
		return true
	}
	for i := uint(0); i < n.ChildCount(); i++ {
		if hasCall(n.Child(i)) {
			return true
		}
	}
	return false
}

func (v *PHPVisitor) hasVariableOtherThanThis(n *sitter.Node) bool {
	if n.Kind() == "variable_name" && v.getContent(n) != "$this" {
		return true
	}
	for i := uint(0); i < n.ChildCount(); i++ {
		if v.hasVariableOtherThanThis(n.Child(i)) {
			return true
		}
	}
	return false
}

func hasChildKind(n *sitter.Node, kind string) bool {
	for i := uint(0); i < n.ChildCount(); i++ {
		if n.Child(i).Kind() == kind {
			return true
		}
	}
	return false
}

func sameNode(a, b *sitter.Node) bool {
	return a != nil && b != nil && a.StartByte() == b.StartByte() && a.EndByte() == b.EndByte()
}

// isStatelessLocalStatic reports a local `static $var` in a function or method that cannot carry
// per-request state across requests: either a read-only constant lookup table, or a variable
// initialized once with a stateless value (a constant, or an object of a class that declares no
// property) and never mutated, aliased by reference, or unset afterwards.
func (v *PHPVisitor) isStatelessLocalStatic(decl *sitter.Node) bool {
	scope := enclosingFunctionForStatic(decl)
	if scope == nil || hasChildKind(scope, "reference_modifier") {
		return false
	}
	body := scope.ChildByFieldName("body")
	nameNode := decl.ChildByFieldName("name")
	if body == nil || nameNode == nil || nameNode.Kind() != "variable_name" {
		return false
	}
	varName := v.getContent(nameNode)
	if v.isParameterOf(scope, varName) || v.tooManyStatics(body) {
		return false
	}

	initVal := decl.ChildByFieldName("value")
	nullInit := initVal == nil || isNullLiteral(v, initVal)
	constInit := !nullInit && v.isNonEmptyStaticConstant(initVal)
	if !nullInit && !constInit {
		return false
	}

	scan := v.scanLocalStaticUses(body, decl, varName)
	if !scan.ok {
		return false
	}
	if nullInit {
		return scan.lazyWrites == 1 && v.sameInEveryCall(body, scan, varName)
	}
	return scan.lazyWrites == 0 && scan.reads > 0
}

// maxStaticsPerFunction bounds the static variables followed in a function: each one reads it again.
// Past it, they are reported.
const maxStaticsPerFunction = 32

// staticsOf counts the static variables read so far in the function whose body starts at an offset.
type staticsOf struct {
	body  uint
	count int
}

func (v *PHPVisitor) tooManyStatics(body *sitter.Node) bool {
	if v.statics.body != body.StartByte() {
		v.statics = staticsOf{body: body.StartByte()}
	}
	v.statics.count++
	return v.statics.count > maxStaticsPerFunction
}

type staticVarScan struct {
	ok         bool
	lazyWrites int
	reads      int
	// write is the assignment that builds the value, firstRead where the variable is first read
	write     *sitter.Node
	firstRead uint
}

// sameInEveryCall reports a function that does the same thing in the first call, which builds the
// value, as in the next ones: nothing reads the variable before the statement that builds it, and a
// branch that returns on the way skips nothing but the same return.
func (v *PHPVisitor) sameInEveryCall(body *sitter.Node, scan staticVarScan, varName string) bool {
	stmt := scan.write
	for stmt.Parent() != nil && !sameNode(stmt.Parent(), body) {
		stmt = stmt.Parent()
	}
	start := stmt.StartByte()
	guard := prevStatement(stmt)
	guarded := stmt.Kind() != "if_statement" && guard != nil && guard.Kind() == "if_statement" &&
		v.isInitializedGuard(guard.ChildByFieldName("condition"), varName)
	if guarded {
		start = guard.StartByte()
	}
	if scan.firstRead < start {
		return false
	}
	after := nextStatement(stmt)
	if after == nil || (!guarded && stmt.Kind() != "if_statement") {
		return true
	}
	branches := stmt
	if guarded {
		branches = guard
	}
	same, last := true, compactCode(v.getContent(after))
	walkSameScope(branches, func(n *sitter.Node) {
		if same && n.Kind() == "return_statement" {
			same = compactCode(v.getContent(n)) == last
		}
	})
	return same
}

func enclosingFunctionForStatic(n *sitter.Node) *sitter.Node {
	for p := n.Parent(); p != nil; p = p.Parent() {
		switch p.Kind() {
		case "method_declaration", "function_definition":
			return p
		case "anonymous_function", "arrow_function", "class_declaration", "anonymous_class":
			return nil
		}
	}
	return nil
}

func (v *PHPVisitor) isParameterOf(fn *sitter.Node, varName string) bool {
	params := fn.ChildByFieldName("parameters")
	if params == nil {
		return false
	}
	for i := uint(0); i < params.NamedChildCount(); i++ {
		if name := params.NamedChild(i).ChildByFieldName("name"); name != nil && v.getContent(name) == varName {
			return true
		}
	}
	return false
}

func wrapParensUp(n *sitter.Node) *sitter.Node {
	for n != nil && n.Parent() != nil && n.Parent().Kind() == "parenthesized_expression" {
		n = n.Parent()
	}
	return n
}

func isNullLiteral(v *PHPVisitor, n *sitter.Node) bool {
	n = unwrapParens(n)
	return n != nil && (n.Kind() == "null" || strings.EqualFold(strings.TrimSpace(v.getContent(n)), "null"))
}

func isVarNode(v *PHPVisitor, n *sitter.Node, varName string) bool {
	n = unwrapParens(n)
	return n != nil && n.Kind() == "variable_name" && v.getContent(n) == varName
}

func (v *PHPVisitor) isNonEmptyStaticConstant(n *sitter.Node) bool {
	n = unwrapParens(n)
	if n == nil || (n.Kind() == "array_creation_expression" && n.NamedChildCount() == 0) {
		return false
	}
	return v.isStaticConstantExpr(n)
}

func (v *PHPVisitor) isStaticConstantExpr(n *sitter.Node) bool {
	n = unwrapParens(n)
	if n == nil {
		return false
	}
	switch n.Kind() {
	case "integer", "float", "string", "boolean", "null", "nowdoc":
		return true
	case "encapsed_string":
		return isLiteral(n)
	case "name", "qualified_name":
		c := strings.ToLower(strings.TrimPrefix(v.getContent(n), `\`))
		return c != "exit" && c != "die"
	case "class_constant_access_expression":
		return isStaticClassConstant(n)
	case "unary_op_expression":
		return v.isConstantUnaryOp(n)
	case "binary_expression":
		return v.isStaticConstantExpr(n.ChildByFieldName("left")) && v.isStaticConstantExpr(n.ChildByFieldName("right"))
	case "array_creation_expression":
		return v.isStaticConstantArray(n)
	}
	return false
}

func isStaticClassConstant(n *sitter.Node) bool {
	if n.NamedChildCount() != 2 {
		return false
	}
	scope, cst := n.NamedChild(0), n.NamedChild(1)
	switch scope.Kind() {
	case "name", "qualified_name", "relative_scope":
		return cst.Kind() == "name"
	}
	return false
}

func (v *PHPVisitor) isConstantUnaryOp(n *sitter.Node) bool {
	if !hasChildKind(n, "-") && !hasChildKind(n, "+") && !hasChildKind(n, "~") && !hasChildKind(n, "!") {
		return false
	}
	return v.isStaticConstantExpr(lastNamedChild(n))
}

func (v *PHPVisitor) isStaticConstantArray(n *sitter.Node) bool {
	for i := uint(0); i < n.NamedChildCount(); i++ {
		elem := n.NamedChild(i)
		if elem.Kind() == "variadic_unpacking" || elem.Kind() == "by_ref" {
			return false
		}
		for j := uint(0); j < elem.NamedChildCount(); j++ {
			c := elem.NamedChild(j)
			if c.Kind() == "variadic_unpacking" || c.Kind() == "by_ref" || !v.isStaticConstantExpr(c) {
				return false
			}
		}
	}
	return true
}

// isStatelessLazyValue reports an object, an array or a closure worth building once. A plain value written by the
// first call is a flag ($done ??= true): it changes what the next requests run.
func (v *PHPVisitor) isStatelessLazyValue(n *sitter.Node) bool {
	n = unwrapParens(n)
	if v.isStatelessClosure(n) {
		return true
	}
	if n == nil || (n.Kind() != "object_creation_expression" && n.Kind() != "array_creation_expression") {
		return false
	}
	return v.isStatelessStaticValue(n)
}

func (v *PHPVisitor) isStatelessStaticValue(n *sitter.Node) bool {
	n = unwrapParens(n)
	if n == nil {
		return false
	}
	switch n.Kind() {
	case "object_creation_expression":
		return v.isStatelessObjectCreation(n)
	case "array_creation_expression":
		return v.isStatelessStaticArray(n)
	}
	return v.isStaticConstantExpr(n)
}

func (v *PHPVisitor) isStatelessStaticArray(n *sitter.Node) bool {
	if n.NamedChildCount() == 0 {
		return false
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		elem := n.NamedChild(i)
		if elem.Kind() == "variadic_unpacking" || elem.Kind() == "by_ref" {
			return false
		}
		for j := uint(0); j < elem.NamedChildCount(); j++ {
			c := elem.NamedChild(j)
			if c.Kind() == "variadic_unpacking" || c.Kind() == "by_ref" || !v.isStatelessStaticValue(c) {
				return false
			}
		}
	}
	return true
}

func (v *PHPVisitor) isStatelessObjectCreation(n *sitter.Node) bool {
	hasClassName := false
	for i := uint(0); i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		switch c.Kind() {
		case "name", "qualified_name":
			// A method name does not tell whether an object changes, nor its arguments whether its
			// constructor reads the clock or the current user: only a class without any property
			// is known to keep nothing
			if !v.isStatelessClass(v.resolveFQCN(v.getContent(c))) {
				return false
			}
			hasClassName = true
		case "arguments":
			if !v.areStatelessCreationArgs(c) {
				return false
			}
		default:
			return false
		}
	}
	return hasClassName
}

// statelessClassReader is implemented by engines that can read the declaration of a class.
type statelessClassReader interface {
	// IsStatelessClass reports whether className and everything it inherits declare no property.
	IsStatelessClass(className string) bool
}

func (v *PHPVisitor) isStatelessClass(className string) bool {
	reader, ok := v.engine.(statelessClassReader)
	return ok && reader.IsStatelessClass(className)
}

// readOnlyArgumentFunctions are the PHP functions a static variable can be passed to: they take it
// by value. Any other function or method may declare the parameter by reference, which nothing
// shows at the call.
var readOnlyArgumentFunctions = map[string]bool{
	"array_chunk": true, "array_column": true, "array_combine": true, "array_diff": true,
	"array_diff_key": true, "array_fill_keys": true, "array_filter": true, "array_flip": true,
	"array_intersect": true, "array_intersect_key": true, "array_is_list": true,
	"array_key_exists": true, "array_key_first": true, "array_key_last": true, "array_keys": true,
	"array_map": true, "array_merge": true, "array_replace": true, "array_reverse": true,
	"array_search": true, "array_slice": true, "array_sum": true, "array_unique": true,
	"array_values": true, "count": true, "empty": true, "explode": true, "get_class": true,
	"htmlspecialchars": true, "implode": true, "in_array": true, "is_array": true, "is_int": true,
	"is_null": true, "is_object": true, "is_string": true, "isset": true, "iterator_to_array": true,
	"join": true, "json_encode": true, "max": true, "min": true, "preg_match": true,
	"preg_match_all": true, "preg_quote": true, "preg_replace": true, "preg_split": true,
	"range": true, "round": true, "serialize": true, "sizeof": true, "sprintf": true,
	"str_contains": true, "str_ends_with": true, "str_replace": true, "str_starts_with": true,
	"strlen": true, "strpos": true, "strtolower": true, "strtoupper": true, "strtr": true,
	"substr": true, "trim": true, "var_export": true, "vsprintf": true,
}

// isReadOnlyArgument reports whether argument is passed to a PHP function that takes it by value.
func (v *PHPVisitor) isReadOnlyArgument(argument *sitter.Node) bool {
	args := argument.Parent()
	if args == nil || args.Parent() == nil || args.Parent().Kind() != "function_call_expression" {
		return false
	}
	return readOnlyArgumentFunctions[v.builtinName(args.Parent())] && !v.isByRefCallArgument(argument)
}

func (v *PHPVisitor) areStatelessCreationArgs(args *sitter.Node) bool {
	for i := uint(0); i < args.NamedChildCount(); i++ {
		arg := args.NamedChild(i)
		if arg.Kind() != "argument" {
			return false
		}
		val := lastNamedChild(arg)
		if val == nil || val.Kind() == "variadic_unpacking" || val.Kind() == "by_ref" || !v.isStatelessStaticValue(val) {
			return false
		}
	}
	return true
}

// maxStaticVarAliases bounds the copies of a static variable followed in a function: each closure and
// arrow function reads them again. Past it, the variable is reported.
const maxStaticVarAliases = 32

func (v *PHPVisitor) scanLocalStaticUses(body, decl *sitter.Node, varName string) staticVarScan {
	tracked := v.collectStaticVarAliases(body, varName)
	scan := staticVarScan{ok: len(tracked) <= maxStaticVarAliases, firstRead: math.MaxUint}

	var walk func(n *sitter.Node, active map[string]bool, inClosure bool)
	walk = func(n *sitter.Node, active map[string]bool, inClosure bool) {
		if n == nil || !scan.ok {
			return
		}
		switch n.Kind() {
		case "class_declaration", "function_definition", "method_declaration", "declaration_list":
			return
		case "dynamic_variable_name", "include_expression", "include_once_expression",
			"require_expression", "require_once_expression":
			// Code igor does not see here can write the variable
			scan.ok = false
			return
		case "function_call_expression":
			if fn := v.builtinName(n); localReaders[fn] || fn == "parse_str" {
				scan.ok = false
				return
			}
		case "anonymous_function":
			captured, ok := v.capturedTrackedVars(n, active)
			if !ok {
				scan.ok = false
				return
			}
			if len(captured) > 0 {
				scan.reads += len(captured)
				scan.firstRead = min(scan.firstRead, n.StartByte())
				walk(n.ChildByFieldName("body"), captured, true)
			}
			return
		case "arrow_function":
			unshadowed := v.unshadowedTrackedVars(n, active)
			if len(unshadowed) > 0 {
				walk(n.ChildByFieldName("body"), unshadowed, true)
			}
			return
		case "variable_name":
			if active[v.getContent(n)] {
				v.classifyStaticVarNode(n, body, decl, varName, active, inClosure, &scan)
			}
			return
		}
		for i := uint(0); i < n.ChildCount(); i++ {
			walk(n.Child(i), active, inClosure)
		}
	}

	walk(body, tracked, false)
	return scan
}

func (v *PHPVisitor) collectStaticVarAliases(body *sitter.Node, varName string) map[string]bool {
	copies := make(map[string][]string)
	walkSameScope(body, func(n *sitter.Node) {
		if n.Kind() != "assignment_expression" {
			return
		}
		left := n.ChildByFieldName("left")
		right := unwrapParens(n.ChildByFieldName("right"))
		if left == nil || right == nil || left.Kind() != "variable_name" || right.Kind() != "variable_name" {
			return
		}
		source := v.getContent(right)
		copies[source] = append(copies[source], v.getContent(left))
	})

	tracked := map[string]bool{varName: true}
	pending := []string{varName}
	for len(pending) > 0 {
		source := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		for _, name := range copies[source] {
			if !tracked[name] {
				tracked[name] = true
				pending = append(pending, name)
			}
		}
	}
	return tracked
}

func (v *PHPVisitor) capturedTrackedVars(closure *sitter.Node, active map[string]bool) (map[string]bool, bool) {
	captured := make(map[string]bool)
	for i := uint(0); i < closure.NamedChildCount(); i++ {
		clause := closure.NamedChild(i)
		if clause.Kind() != "anonymous_function_use_clause" {
			continue
		}
		for j := uint(0); j < clause.NamedChildCount(); j++ {
			item := clause.NamedChild(j)
			switch item.Kind() {
			case "by_ref":
				if name := lastNamedChild(item); name != nil && active[v.getContent(name)] {
					return nil, false
				}
			case "variable_name":
				if name := v.getContent(item); active[name] {
					captured[name] = true
				}
			}
		}
	}
	return captured, true
}

func (v *PHPVisitor) unshadowedTrackedVars(arrow *sitter.Node, active map[string]bool) map[string]bool {
	out := make(map[string]bool, len(active))
	for k := range active {
		out[k] = true
	}
	if params := arrow.ChildByFieldName("parameters"); params != nil {
		for i := uint(0); i < params.NamedChildCount(); i++ {
			if name := params.NamedChild(i).ChildByFieldName("name"); name != nil {
				delete(out, v.getContent(name))
			}
		}
	}
	return out
}

func (v *PHPVisitor) classifyStaticVarNode(curr, body, decl *sitter.Node, varName string, active map[string]bool, inClosure bool, scan *staticVarScan) {
	name := v.getContent(curr)
	p := curr.Parent()
	switch {
	case p != nil && p.Kind() == "static_variable_declaration" && sameNode(p.ChildByFieldName("name"), curr):
		if inClosure || name != varName || !sameNode(p, decl) {
			scan.ok = false
		}
	case p != nil && (p.Kind() == "assignment_expression" || p.Kind() == "augmented_assignment_expression") && sameNode(p.ChildByFieldName("left"), curr):
		if inClosure {
			scan.ok = false
			return
		}
		if name != varName {
			right := unwrapParens(p.ChildByFieldName("right"))
			if p.Kind() != "assignment_expression" || right == nil || right.Kind() != "variable_name" || !active[v.getContent(right)] {
				scan.ok = false
			}
			return
		}
		rhs, ok := v.lazyStaticWriteValue(p, varName, body)
		if !ok || !v.isStatelessLazyValue(rhs) {
			scan.ok = false
			return
		}
		// Only a single write is exempt: stop at the second one, each reads the function again
		scan.ok = scan.lazyWrites == 0
		scan.lazyWrites++
		scan.write = p
	default:
		if !v.isReadOnlyStaticUse(curr) {
			scan.ok = false
			return
		}
		scan.reads++
		scan.firstRead = min(scan.firstRead, curr.StartByte())
	}
}

func (v *PHPVisitor) isReadOnlyStaticUse(curr *sitter.Node) bool {
	if isCalled(curr) {
		return true
	}
	chain := curr
	for chain.Parent() != nil {
		parent := chain.Parent()
		switch parent.Kind() {
		case "parenthesized_expression":
			chain = parent
			continue
		case "subscript_expression":
			if sameNode(parent.Child(0), chain) {
				if parent.NamedChildCount() < 2 {
					return false
				}
				chain = parent
				continue
			}
		case "member_access_expression", "nullsafe_member_access_expression":
			if sameNode(parent.ChildByFieldName("object"), chain) {
				chain = parent
				continue
			}
		case "member_call_expression", "nullsafe_member_call_expression":
			if sameNode(parent.ChildByFieldName("object"), chain) {
				ok, done := v.checkStaticMemberCall(parent)
				if !ok {
					return false
				}
				if done {
					return true
				}
				chain = parent
				continue
			}
		}
		break
	}
	return v.isSafeStaticChainParent(chain)
}

func (v *PHPVisitor) checkStaticMemberCall(call *sitter.Node) (ok, done bool) {
	methodNode := call.ChildByFieldName("name")
	if methodNode == nil || methodNode.Kind() != "name" {
		return false, false
	}
	method := v.getContent(methodNode)
	if IsMutatorName(method) {
		return false, false
	}
	return true, isTaintBreakerMethod(method)
}

func (v *PHPVisitor) isSafeStaticChainParent(chain *sitter.Node) bool {
	top := chain.Parent()
	if top == nil {
		return true
	}
	switch top.Kind() {
	case "by_ref", "reference_assignment_expression", "update_expression", "unset_statement", "global_declaration":
		return false
	case "assignment_expression", "augmented_assignment_expression":
		left := top.ChildByFieldName("left")
		if sameNode(left, chain) {
			return false
		}
		if left != nil && left.Kind() == "list_literal" && len(referenceTargets(left)) > 0 && sameNode(top.ChildByFieldName("right"), chain) {
			return false
		}
	case "foreach_statement":
		for _, target := range foreachTargets(top) {
			if sameNode(target, chain) {
				return false
			}
		}
		if top.NamedChildCount() > 0 && sameNode(top.NamedChild(0), chain) && foreachByRef(top, v.getContent) {
			return false
		}
	case "argument":
		if chain.Kind() != "member_call_expression" && chain.Kind() != "nullsafe_member_call_expression" && !v.isReadOnlyArgument(top) {
			return false
		}
	}
	return !inDestructuringTarget(chain)
}

func inDestructuringTarget(n *sitter.Node) bool {
	cur := n
	for cur != nil && cur.Parent() != nil {
		p := cur.Parent()
		switch p.Kind() {
		case "list_literal":
			for _, t := range destructuringTargets(p) {
				if sameNode(t, cur) {
					return true
				}
			}
			return false
		case "pair":
			if p.Parent() != nil && p.Parent().Kind() == "foreach_statement" {
				return true
			}
			if p.NamedChildCount() == 2 && sameNode(p.NamedChild(0), cur) {
				return false
			}
			cur = p
		case "array_element_initializer", "array_creation_expression":
			cur = p
		case "assignment_expression", "augmented_assignment_expression":
			return cur != n && sameNode(p.ChildByFieldName("left"), cur)
		case "foreach_statement":
			for _, t := range foreachTargets(p) {
				if sameNode(t, cur) {
					return true
				}
			}
			return false
		default:
			return false
		}
	}
	return false
}

func (v *PHPVisitor) lazyStaticWriteValue(assign *sitter.Node, varName string, fnBody *sitter.Node) (*sitter.Node, bool) {
	if assign.Kind() == "augmented_assignment_expression" {
		if !hasChildKind(assign, "??=") || !v.inTopLevelOrUninitializedIf(assign, varName, fnBody) {
			return nil, false
		}
		return assign.ChildByFieldName("right"), true
	}
	if assign.Kind() != "assignment_expression" {
		return nil, false
	}

	right := unwrapParens(assign.ChildByFieldName("right"))
	if right != nil && right.Kind() == "binary_expression" {
		op := v.getContent(right.ChildByFieldName("operator"))
		if (op == "??" || op == "?:") && isVarNode(v, right.ChildByFieldName("left"), varName) && v.inTopLevelOrUninitializedIf(assign, varName, fnBody) {
			return right.ChildByFieldName("right"), true
		}
	}

	wrapped := wrapParensUp(assign)
	if bin := wrapped.Parent(); bin != nil && bin.Kind() == "binary_expression" {
		op := v.getContent(bin.ChildByFieldName("operator"))
		if (op == "??" || op == "?:") && sameNode(bin.ChildByFieldName("right"), wrapped) && isVarNode(v, bin.ChildByFieldName("left"), varName) && v.inTopLevelOrUninitializedIf(bin, varName, fnBody) {
			return assign.ChildByFieldName("right"), true
		}
	}

	if v.isGuardedLazyAssign(assign, varName, fnBody) {
		return assign.ChildByFieldName("right"), true
	}
	return nil, false
}

func (v *PHPVisitor) enclosingLazyStatement(expr *sitter.Node) *sitter.Node {
	cur := expr
	for cur != nil && cur.Parent() != nil {
		p := cur.Parent()
		switch p.Kind() {
		case "parenthesized_expression":
			cur = p
		case "subscript_expression":
			if !sameNode(p.Child(0), cur) || p.NamedChildCount() < 2 {
				return nil
			}
			cur = p
		case "member_access_expression", "nullsafe_member_access_expression":
			if !sameNode(p.ChildByFieldName("object"), cur) {
				return nil
			}
			cur = p
		case "member_call_expression", "nullsafe_member_call_expression":
			if !sameNode(p.ChildByFieldName("object"), cur) {
				return nil
			}
			ok, _ := v.checkStaticMemberCall(p)
			if !ok {
				return nil
			}
			cur = p
		case "expression_statement", "return_statement":
			return p
		default:
			return nil
		}
	}
	return nil
}

func (v *PHPVisitor) inTopLevelOrUninitializedIf(expr *sitter.Node, varName string, fnBody *sitter.Node) bool {
	stmt := v.enclosingLazyStatement(expr)
	if stmt == nil {
		return false
	}
	return sameNode(stmt.Parent(), fnBody) || v.isOnlyInitInGuardBranch(stmt, varName, fnBody)
}

func (v *PHPVisitor) isGuardedLazyAssign(assign *sitter.Node, varName string, fnBody *sitter.Node) bool {
	stmt := v.enclosingLazyStatement(assign)
	if stmt == nil {
		return false
	}
	if v.isOnlyInitInGuardBranch(stmt, varName, fnBody) {
		return true
	}
	return sameNode(stmt.Parent(), fnBody) && v.hasEarlyReturnStaticGuard(stmt, varName)
}

func nonCommentChildren(n *sitter.Node) []*sitter.Node {
	if n == nil {
		return nil
	}
	var out []*sitter.Node
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if c := n.NamedChild(i); c.Kind() != "comment" {
			out = append(out, c)
		}
	}
	return out
}

func isReturnWithVarStmt(v *PHPVisitor, stmt *sitter.Node, varName string) bool {
	if stmt == nil || stmt.Kind() != "return_statement" || stmt.NamedChildCount() == 0 {
		return false
	}
	return v.mentionsLocal(lastNamedChild(stmt), map[string]bool{varName: true})
}

func ifReturnsVar(v *PHPVisitor, branch *sitter.Node, varName string) bool {
	if branch == nil {
		return false
	}
	switch branch.Kind() {
	case "return_statement":
		return isReturnWithVarStmt(v, branch, varName)
	case "else_clause":
		return ifReturnsVar(v, branch.ChildByFieldName("body"), varName)
	case "compound_statement":
		stmts := nonCommentChildren(branch)
		return len(stmts) == 1 && isReturnWithVarStmt(v, stmts[0], varName)
	}
	return false
}

func (v *PHPVisitor) isOnlyInitInGuardBranch(stmt *sitter.Node, varName string, fnBody *sitter.Node) bool {
	holder := stmt.Parent()
	if holder == nil {
		return false
	}
	if holder.Kind() != "compound_statement" {
		return v.isGuardBranch(holder, stmt, varName, fnBody)
	}
	if !isInitOnlyBlock(v, holder, stmt, varName) {
		return false
	}
	return v.isGuardBranch(holder.Parent(), holder, varName, fnBody)
}

func isInitOnlyBlock(v *PHPVisitor, block, stmt *sitter.Node, varName string) bool {
	stmts := nonCommentChildren(block)
	switch len(stmts) {
	case 1:
		return sameNode(stmts[0], stmt)
	case 2:
		return sameNode(stmts[0], stmt) && isReturnWithVarStmt(v, stmts[1], varName)
	}
	return false
}

func (v *PHPVisitor) isGuardBranch(parent, branch *sitter.Node, varName string, fnBody *sitter.Node) bool {
	if parent == nil {
		return false
	}
	switch parent.Kind() {
	case "if_statement":
		return sameNode(parent.Parent(), fnBody) && sameNode(parent.ChildByFieldName("body"), branch) &&
			v.validUninitializedIf(parent, varName)
	case "else_clause":
		return v.validInitializedElse(parent, fnBody, varName)
	}
	return false
}

func (v *PHPVisitor) validInitializedElse(elseClause, fnBody *sitter.Node, varName string) bool {
	ifStmt := elseClause.Parent()
	if ifStmt == nil || ifStmt.Kind() != "if_statement" || !sameNode(ifStmt.Parent(), fnBody) {
		return false
	}
	if hasChildKind(ifStmt, "else_if_clause") || !ifReturnsVar(v, ifStmt.ChildByFieldName("body"), varName) {
		return false
	}
	return v.isInitializedGuard(ifStmt.ChildByFieldName("condition"), varName)
}

func (v *PHPVisitor) validUninitializedIf(ifStmt *sitter.Node, varName string) bool {
	if hasChildKind(ifStmt, "else_if_clause") || !v.isUninitializedGuard(ifStmt.ChildByFieldName("condition"), varName) {
		return false
	}
	alt := ifStmt.ChildByFieldName("alternative")
	return alt == nil || ifReturnsVar(v, alt, varName)
}

// hasEarlyReturnStaticGuard reports an assignment between an early return of the variable and the end
// of the function. Nothing runs in between: the guard would skip it in the next requests.
func (v *PHPVisitor) hasEarlyReturnStaticGuard(assignStmt *sitter.Node, varName string) bool {
	guard := prevStatement(assignStmt)
	return guard != nil && guard.Kind() == "if_statement" && !hasChildKind(guard, "else_clause") && !hasChildKind(guard, "else_if_clause") &&
		v.isInitializedGuard(guard.ChildByFieldName("condition"), varName) && ifReturnsVar(v, guard.ChildByFieldName("body"), varName)
}

func prevStatement(stmt *sitter.Node) *sitter.Node {
	prev := stmt.PrevNamedSibling()
	for prev != nil && prev.Kind() == "comment" {
		prev = prev.PrevNamedSibling()
	}
	return prev
}

func nextStatement(stmt *sitter.Node) *sitter.Node {
	next := stmt.NextNamedSibling()
	for next != nil && next.Kind() == "comment" {
		next = next.NextNamedSibling()
	}
	return next
}

func (v *PHPVisitor) isBuiltinVarCheck(n *sitter.Node, varName, fnName string) bool {
	n = unwrapParens(n)
	if n == nil || n.Kind() != "function_call_expression" {
		return false
	}
	fn := n.ChildByFieldName("function")
	if fn == nil || !strings.EqualFold(strings.TrimPrefix(v.getContent(fn), `\`), fnName) {
		return false
	}
	args := n.ChildByFieldName("arguments")
	if args == nil || args.NamedChildCount() != 1 {
		return false
	}
	arg := args.NamedChild(0)
	return arg.Kind() == "argument" && arg.ChildByFieldName("name") == nil && isVarNode(v, lastNamedChild(arg), varName)
}

func (v *PHPVisitor) isNullComparison(n *sitter.Node, varName string, wantEqual bool) bool {
	n = unwrapParens(n)
	if n == nil || n.Kind() != "binary_expression" {
		return false
	}
	op := n.ChildByFieldName("operator")
	if op == nil {
		return false
	}
	opText := v.getContent(op)
	eq := opText == "===" || opText == "=="
	neq := opText == "!==" || opText == "!="
	if (wantEqual && !eq) || (!wantEqual && !neq) {
		return false
	}
	left, right := n.ChildByFieldName("left"), n.ChildByFieldName("right")
	return (isVarNode(v, left, varName) && isNullLiteral(v, right)) || (isNullLiteral(v, left) && isVarNode(v, right, varName))
}

func (v *PHPVisitor) isUninitializedGuard(cond *sitter.Node, varName string) bool {
	cond = unwrapParens(cond)
	if cond == nil {
		return false
	}
	if cond.Kind() == "unary_op_expression" && hasChildKind(cond, "!") {
		operand := unwrapParens(lastNamedChild(cond))
		return isVarNode(v, operand, varName) || v.isBuiltinVarCheck(operand, varName, "isset")
	}
	return v.isNullComparison(cond, varName, true) || v.isBuiltinVarCheck(cond, varName, "is_null") || v.isBuiltinVarCheck(cond, varName, "empty")
}

func (v *PHPVisitor) isInitializedGuard(cond *sitter.Node, varName string) bool {
	cond = unwrapParens(cond)
	if cond == nil {
		return false
	}
	if isVarNode(v, cond, varName) || v.isBuiltinVarCheck(cond, varName, "isset") || v.isNullComparison(cond, varName, false) {
		return true
	}
	if cond.Kind() == "unary_op_expression" && hasChildKind(cond, "!") {
		operand := unwrapParens(lastNamedChild(cond))
		return v.isBuiltinVarCheck(operand, varName, "is_null") || v.isBuiltinVarCheck(operand, varName, "empty")
	}
	return false
}
