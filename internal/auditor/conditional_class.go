package auditor

import (
	"maps"
	"regexp"
	"slices"
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

// maxClassDecls is how many declarations of a class are read in its file: compatibility code holds
// two or three.
const maxClassDecls = 16

// branchState tells whether the code of a branch runs with the installed versions.
type branchState int

const (
	branchUnknown branchState = iota
	branchActive
	branchInactive
)

// activeDecls keeps the declarations of a class that may be the one PHP loads.
func activeDecls(decls []classDecl, branches []branchState) []classDecl {
	var possible []classDecl
	for i, branch := range branches {
		if branch == branchActive {
			return decls[i : i+1]
		}
		if branch == branchUnknown {
			possible = append(possible, decls[i])
		}
	}
	if len(possible) == 0 {
		return decls
	}
	return possible
}

// branchOf reads the ifs around a class declaration.
func (a *Auditor) branchOf(class *sitter.Node, content []byte, lines []string, namespace string) branchState {
	state := branchActive
	child := class
	for p := class.Parent(); p != nil; child, p = p, p.Parent() {
		switch p.Kind() {
		case "else_if_clause":
			return branchUnknown
		case "if_statement":
			cond := a.existsCheck(p.ChildByFieldName("condition"), content, lines, namespace)
			if cond == branchUnknown {
				return branchUnknown
			}
			isElse := child.Kind() == "else_clause"
			if (cond == branchActive) == isElse {
				state = branchInactive
			} else if isElse && hasElseIf(p) {
				// The elseif before it may run instead
				return branchUnknown
			}
		}
	}
	return state
}

func hasElseIf(statement *sitter.Node) bool {
	for i := uint(0); i < statement.NamedChildCount(); i++ {
		if statement.NamedChild(i).Kind() == "else_if_clause" {
			return true
		}
	}
	return false
}

// memberLiteral matches a member written as a plain string: not $method, SOME_CONSTANT or 'leg'.'acy'.
var memberLiteral = regexp.MustCompile(`^(?:'(\w+)'|"(\w+)")$`)

// existsCheck evaluates property_exists(Foo::class, 'bar') and method_exists(Foo::class, 'bar'), the
// usual tests of the installed version of a library, from the declaration of Foo.
func (a *Auditor) existsCheck(cond *sitter.Node, content []byte, lines []string, namespace string) branchState {
	text := func(n *sitter.Node) string { return string(content[n.StartByte():n.EndByte()]) }
	negated := false
	for cond != nil && cond.NamedChildCount() > 0 {
		if cond.Kind() == "unary_op_expression" && strings.HasPrefix(text(cond), "!") {
			negated = !negated
		} else if cond.Kind() != "parenthesized_expression" {
			break
		}
		cond = cond.NamedChild(0)
	}
	if cond == nil || cond.Kind() != "function_call_expression" {
		return branchUnknown
	}
	function, args := cond.ChildByFieldName("function"), cond.ChildByFieldName("arguments")
	if function == nil || args == nil || args.NamedChildCount() != 2 {
		return branchUnknown
	}
	class, isClass := strings.CutSuffix(text(args.NamedChild(0)), "::class")
	member := memberLiteral.FindStringSubmatch(text(args.NamedChild(1)))
	if !isClass || member == nil {
		// method_exists(Lib::class, $method): the member is not known
		return branchUnknown
	}
	exists := a.declaresMember(resolveDeclaredType(class, lines, namespace, ""), strings.ToLower(strings.TrimPrefix(text(function), `\`)), member[1]+member[2])
	if exists == branchUnknown || !negated {
		return exists
	}
	return branchActive + branchInactive - exists
}

// declaresMember answers for the class alone: a member that a parent or a trait may declare is unknown.
func (a *Auditor) declaresMember(class, function, member string) branchState {
	class = normalizeClassName(class)
	decls := a.checkedClass(class)
	if len(decls) != 1 {
		return branchUnknown
	}
	var exists bool
	switch function {
	case "property_exists":
		_, exists = decls[0].props[member]
	case "method_exists":
		for method := range decls[0].methods {
			exists = exists || strings.EqualFold(method, member)
		}
	default:
		return branchUnknown
	}
	switch {
	case exists:
		return branchActive
	case decls[0].parent != "" || len(decls[0].traits) > 0:
		return branchUnknown
	}
	return branchInactive
}

// checkedClass returns the declarations of a class that a condition tests. Its file is read once,
// however many conditions test it.
func (a *Auditor) checkedClass(class string) []classDecl {
	a.mu.Lock()
	decls, cached := a.checkedDecls[class]
	a.mu.Unlock()
	if cached {
		return decls
	}
	if file := a.classFile(class); class != "" && file != "" {
		// Without conditions: two files that test each other's classes would be read forever
		decls, _ = a.parseClassDecls(class, file, false)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.checkedDecls == nil {
		a.checkedDecls = map[string][]classDecl{}
	}
	a.checkedDecls[class] = decls
	return decls
}

// mergeClassDecls returns what the possible declarations of a class agree on. A type they give
// differently is unknown, and so is what they inherit from different parents.
func mergeClassDecls(decls []classDecl) classDecl {
	merged := decls[0]
	for _, d := range decls[1:] {
		mergeTypes(merged.methods, d.methods)
		mergeTypes(merged.props, d.props)
		if !strings.EqualFold(normalizeClassName(merged.parent), normalizeClassName(d.parent)) || !sameTraits(merged, d) {
			merged.parent, merged.traits, merged.aliases, merged.insteadof = "", nil, nil, nil
			// What the parents declare is unknown: the class cannot pass for one without state
			merged.undeclaredProps = true
		}
		merged.undeclaredProps = merged.undeclaredProps || d.undeclaredProps
		merged.abstract = merged.abstract || d.abstract
		merged.doctrineEntity = merged.doctrineEntity || d.doctrineEntity
		merged.supertypes = append(merged.supertypes, d.supertypes...)
		for method := range d.nonPublic {
			merged.nonPublic[method] = true
		}
		for prop := range d.privateProps {
			if merged.privateProps == nil {
				merged.privateProps = map[string]bool{}
			}
			merged.privateProps[prop] = true
		}
	}
	return merged
}

// sameTraits reports two declarations that take the same methods from the same traits.
func sameTraits(a, b classDecl) bool {
	return slices.Equal(a.traits, b.traits) && maps.Equal(a.aliases, b.aliases) && maps.Equal(a.insteadof, b.insteadof)
}

func mergeTypes(into, from map[string]string) {
	for name, t := range into {
		if other, declared := from[name]; !declared || !strings.EqualFold(t, other) {
			into[name] = ""
		}
	}
	for name := range from {
		if _, declared := into[name]; !declared {
			into[name] = ""
		}
	}
}
