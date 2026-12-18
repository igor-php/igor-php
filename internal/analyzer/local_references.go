package analyzer

import (
	"sort"
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

// referenceScan reads a whole method body for the locals its reference assignments tie together.
// A local is trusted only where the scan understands what happens to it: any other use of its
// name makes it foreign.
type referenceScan struct {
	v *PHPVisitor
	// arrays are the parameters the method declares as arrays, takes by value, and only hands to a
	// function of PHP that gives back a scalar: nothing in the body can have replaced the array.
	arrays map[string]bool
	// tied links each local to another one it is bound to ($leg = &$trail), up to the name the
	// group goes by.
	tied map[string]string
	// names are the tied locals, in the order the body binds them.
	names []string
	// understood are the uses of a variable the scan understands, by where they start: a bind
	// between two locals, a value built in the method assigned to the local or stored in one of its
	// entries, a return.
	understood map[uint]bool
	// foreign are the variables used in any other way: they may hold, or have handed out,
	// something the method did not build.
	foreign map[string]bool
	// unread is set when the body may reach a local under a name the scan cannot read.
	unread bool
	// imports are the functions imported among the statements the method sits in, by the name they
	// are given. An import only applies to the code that follows it, in its own namespace: those
	// that start in [from, until).
	imports     map[string][]importedFunction
	from, until uint
	// namespaced is set for a method in a namespace, where a name the file does not import may be a
	// function declared there, in this file or in another, ahead of the one of PHP.
	namespaced bool
}

// localReferences gives the locals of a method that reference assignments tie together and that
// only ever hold scalars and arrays the method built. The whole body is read, not what precedes
// the binding: a name used in a way the scan does not understand, in a branch or a loop, before or
// after, leaves its group out.
func (s *stateSummarizer) localReferences(body *sitter.Node) map[string]bool {
	if body == nil || !mayBindByReference(s.v.content[body.StartByte():body.EndByte()]) || promotesParameter(body.Parent()) {
		return nil
	}
	scan := &referenceScan{
		v: s.v, arrays: map[string]bool{}, tied: map[string]string{}, understood: map[uint]bool{},
		foreign: map[string]bool{}, until: body.StartByte(),
	}
	scan.imports, scan.from, scan.namespaced = s.v.namespaceOf(body)
	for name := range s.arrayParams {
		scan.arrays[name] = true
	}
	if len(scan.arrays) > 0 {
		scan.keepUntouchedArrays(body)
	}
	scan.read(body)
	if scan.unread {
		return nil
	}

	groups := map[string][]string{}
	for _, name := range scan.names {
		groups[scan.group(name)] = append(groups[scan.group(name)], name)
	}
	var refs map[string]bool
	for _, names := range groups {
		local := true
		for _, name := range names {
			_, param := s.params[name]
			if param || superglobals[name] || scan.foreign[name] {
				local = false
			}
		}
		if !local {
			continue
		}
		if refs == nil {
			refs = map[string]bool{}
		}
		for _, name := range names {
			refs[name] = true
		}
	}
	return refs
}

// promotesParameter reports a constructor that promotes a parameter to a property (private array
// $names). Run again, it replaces that property, and ties it to what the caller holds when the
// parameter is taken by reference: a write the summary does not count.
func promotesParameter(method *sitter.Node) bool {
	list := method.ChildByFieldName("parameters")
	if list == nil {
		return false
	}
	for i := uint(0); i < list.NamedChildCount(); i++ {
		if list.NamedChild(i).Kind() == "property_promotion_parameter" {
			return true
		}
	}
	return false
}

// mayBindByReference reports source that may hold a reference assignment: an & that is not half
// of an &&.
func mayBindByReference(source []byte) bool {
	for i, c := range source {
		if c == '&' && (i == 0 || source[i-1] != '&') && (i+1 == len(source) || source[i+1] != '&') {
			return true
		}
	}
	return false
}

// group gives the name the group of a tied local goes by, and links each name on the way straight
// to it.
func (r *referenceScan) group(name string) string {
	group := name
	for r.tied[group] != group {
		group = r.tied[group]
	}
	for name != group {
		name, r.tied[name] = r.tied[name], group
	}
	return group
}

func (r *referenceScan) tie(left, right string) {
	for _, name := range []string{left, right} {
		if _, known := r.tied[name]; !known {
			r.tied[name] = name
			r.names = append(r.names, name)
		}
	}
	r.tied[r.group(left)] = r.group(right)
}

// localReaders are the functions of PHP that reach the locals of the method under a name the scan
// cannot read: get_defined_vars() gives an array that shares the locals bound by reference. A call
// is matched on the last part of the name of the function it reaches.
var localReaders = map[string]bool{"eval": true, "extract": true, "get_defined_vars": true}

// scalarFunctions are functions of PHP that take each argument by value, only give back a scalar,
// and run no other code on a scalar or on an array, whatever the array holds.
var scalarFunctions = map[string]bool{
	"count": true, "sizeof": true, "strlen": true, "trim": true, "strtolower": true, "sprintf": true,
	"is_array": true, "array_key_exists": true,
}

func (r *referenceScan) read(n *sitter.Node) {
	switch n.Kind() {
	case "variable_name":
		if !r.understood[n.StartByte()] {
			r.foreign[r.v.getContent(n)] = true
		}
		return
	case "dynamic_variable_name", "include_expression", "include_once_expression",
		"require_expression", "require_once_expression":
		r.unread = true
	case "reference_assignment_expression":
		r.bind(n.ChildByFieldName("left"), n.ChildByFieldName("right"))
	case "assignment_expression", "augmented_assignment_expression":
		if r.builtHere(n.ChildByFieldName("right")) {
			r.understand(r.entryOf(n.ChildByFieldName("left")))
		}
	case "return_statement":
		r.understand(r.entryOf(lastNamedChild(n)))
	case "function_call_expression":
		name, _ := r.calledFunction(n)
		if localReaders[name[strings.LastIndex(name, `\`)+1:]] {
			r.unread = true
		}
	}
	for i := uint(0); i < n.ChildCount(); i++ {
		r.read(n.Child(i))
	}
}

// understand takes a use of a local for one the scan understands.
func (r *referenceScan) understand(variable *sitter.Node) {
	if variable != nil {
		r.understood[variable.StartByte()] = true
	}
}

// bind ties two locals for $left = &$right. A reference to an entry ($leg = &$trail[0]) is not
// understood: the entry is not the array, and a copy of the array shares it. Neither is any other
// reference ($this->legs = &$trail, $leg = &$stage->legs).
func (r *referenceScan) bind(left, right *sitter.Node) {
	if left == nil || right == nil || left.Kind() != "variable_name" || right.Kind() != "variable_name" {
		return
	}
	r.understand(left)
	r.understand(right)
	r.tie(r.v.getContent(left), r.v.getContent(right))
}

// entryOf gives the local a chain of subscripts starts from: $trail for $trail['north'][0]. Each
// key is a value built in the method or a variable, which PHP refuses as a key when it holds an
// object. A property in the chain ($pin->label, $trail[0]->label) is not understood, read or
// written.
func (r *referenceScan) entryOf(n *sitter.Node) *sitter.Node {
	for n != nil && n.Kind() == "subscript_expression" && n.NamedChildCount() > 0 {
		if key := n.NamedChild(1); key != nil && key.Kind() != "variable_name" && !r.builtHere(key) {
			return nil
		}
		n = n.NamedChild(0)
	}
	if n == nil || n.Kind() != "variable_name" {
		return nil
	}
	return n
}

// builtHere reports a value the method builds itself, with no code but that of PHP: a scalar, an
// array of such values, or what a function of PHP that only gives back a scalar returns. A new
// object is not one: PHP calls its methods when it is counted, made a string or given a
// subscript.
func (r *referenceScan) builtHere(n *sitter.Node) bool {
	if n == nil {
		return false
	}
	switch n.Kind() {
	case "integer", "float", "string", "boolean", "null":
		return true
	case "encapsed_string":
		// "gate $gate" makes a string of $gate, which may be a call to its __toString()
		return !strings.Contains(r.v.getContent(n), "$")
	case "function_call_expression":
		return r.scalarCall(n)
	case "array_creation_expression":
		for i := uint(0); i < n.NamedChildCount(); i++ {
			element := n.NamedChild(i)
			for j := uint(0); j < element.NamedChildCount(); j++ {
				if !r.builtHere(element.NamedChild(j)) {
					return false
				}
			}
		}
		return true
	}
	return false
}

// keepUntouchedArrays drops from arrays each parameter the body uses in any other way than as an
// argument of one of scalarFunctions: an assignment, or a call that takes it by reference, may
// have put an object in it.
func (r *referenceScan) keepUntouchedArrays(n *sitter.Node) {
	if n.Kind() == "variable_name" {
		argument := n.Parent()
		if argument == nil || argument.Kind() != "argument" || argument.Parent() == nil ||
			!r.callsScalarFunction(argument.Parent().Parent()) {
			delete(r.arrays, r.v.getContent(n))
		}
		return
	}
	for i := uint(0); i < n.ChildCount(); i++ {
		r.keepUntouchedArrays(n.Child(i))
	}
}

// callsScalarFunction reports a call that can only reach one of scalarFunctions.
func (r *referenceScan) callsScalarFunction(call *sitter.Node) bool {
	if call == nil {
		return false
	}
	name, certain := r.calledFunction(call)
	return certain && scalarFunctions[name]
}

// scalarCall reports a call that can only reach one of scalarFunctions and hands it nothing that
// runs code: each argument is a value built in the method, or an array the method was given.
// \count(...) hands it no value: it gives a closure.
func (r *referenceScan) scalarCall(call *sitter.Node) bool {
	args := call.ChildByFieldName("arguments")
	if args == nil || !r.callsScalarFunction(call) {
		return false
	}
	for i := uint(0); i < args.NamedChildCount(); i++ {
		value := lastNamedChild(args.NamedChild(i))
		given := value != nil && value.Kind() == "variable_name" && r.arrays[r.v.getContent(value)]
		if !given && !r.builtHere(value) {
			return false
		}
	}
	return true
}

// calledFunction gives the lowercased name of the function a call reaches, without a leading \:
// the one the file imports under the name the call is written with when there is one (extract for
// loadLocals() after use function extract as loadLocals). certain is false when another function
// may be reached: a name the file does not import, in a namespace.
func (r *referenceScan) calledFunction(call *sitter.Node) (name string, certain bool) {
	fn := call.ChildByFieldName("function")
	if fn == nil {
		return "", false
	}
	raw := strings.ToLower(r.v.getContent(fn))
	name = strings.TrimPrefix(raw, `\`)
	if raw != name {
		return name, true
	}
	if imported, found := r.imported(name); found {
		return imported, true
	}
	return name, !r.namespaced
}

// imported gives the function the file imports under name where the method starts: the last
// import of that name among those that apply.
func (r *referenceScan) imported(name string) (string, bool) {
	imports := r.imports[name]
	next := sort.Search(len(imports), func(i int) bool { return imports[i].at >= r.until })
	if next == 0 || imports[next-1].at < r.from {
		return "", false
	}
	return imports[next-1].name, true
}

// importedFunction is a function a use function declaration imports, and where the declaration
// starts.
type importedFunction struct {
	at   uint
	name string
}

// namespaceIndex holds what the scan needs from the statements of a file, read once for all its
// methods.
type namespaceIndex struct {
	// starts are where the namespace declarations among the statements of the file start, in order.
	starts []uint
	// imports are the functions imported among the statements of the file.
	imports map[string][]importedFunction
	// blocks are the functions imported among the statements of each namespace block, by where
	// the block starts.
	blocks map[uint]map[string][]importedFunction
}

// namespaceOf gives the functions imported among the statements of the namespace n sits in, by the
// lowercased name they are given and in the order of the statements, where those statements
// start, and whether that namespace has a name: the body of a namespace block, or the file from
// the last namespace declaration ahead of n.
func (v *PHPVisitor) namespaceOf(n *sitter.Node) (imports map[string][]importedFunction, from uint, named bool) {
	if v.namespaces == nil {
		v.namespaces = &namespaceIndex{blocks: map[uint]map[string][]importedFunction{}}
	}
	index := v.namespaces
	root := n
	for p := n.Parent(); p != nil; p = p.Parent() {
		if body := p.ChildByFieldName("body"); body != nil && p.Kind() == "namespace_definition" {
			block, read := index.blocks[body.StartByte()]
			if !read {
				block, _ = v.readImports(body)
				index.blocks[body.StartByte()] = block
			}
			return block, 0, p.ChildByFieldName("name") != nil
		}
		root = p
	}
	if index.imports == nil {
		index.imports, index.starts = v.readImports(root)
	}
	if next := sort.Search(len(index.starts), func(i int) bool { return index.starts[i] > n.StartByte() }); next > 0 {
		from, named = index.starts[next-1], true
	}
	return index.imports, from, named
}

// readImports reads the statements a node holds: the functions they import, and where the
// namespace declarations among them start.
func (v *PHPVisitor) readImports(statements *sitter.Node) (imports map[string][]importedFunction, starts []uint) {
	imports = map[string][]importedFunction{}
	for i := uint(0); i < statements.ChildCount(); i++ {
		switch c := statements.Child(i); c.Kind() {
		case "namespace_definition":
			starts = append(starts, c.StartByte())
		case "namespace_use_declaration":
			declared := map[string]string{}
			v.readFunctionImport(c, declared)
			for name, function := range declared {
				imports[name] = append(imports[name], importedFunction{at: c.StartByte(), name: function})
			}
		}
	}
	return imports, starts
}
