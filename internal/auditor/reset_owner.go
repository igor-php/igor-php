package auditor

import (
	"slices"
	"strings"

	"github.com/igor-php/igor-php/pkg/symbol"
	sitter "github.com/tree-sitter/go-tree-sitter"
	php "github.com/tree-sitter/tree-sitter-php/bindings/go"
)

// resetByOwner returns, by service id, the methods that another service calls on it when the container
// resets that one: ComponentRenderer::reset(), tagged kernel.reset, calls $this->componentStack->reset().
// Only one level is followed, and only for Symfony, whose map holds the arguments of each service.
func (a *Auditor) resetByOwner() map[string][]string {
	a.resetOwnersOnce.Do(func() {
		if a.Container() == nil || a.Bridge.FrameworkName() != FrameworkSymfony {
			return
		}
		a.ownerResets = make(map[string][]string)
		calls := make(map[string]map[string][]string) // several services may share a class
		for _, def := range a.Container().Definitions {
			if !def.IsResettable() || !def.Shared || def.IsExcluded() || len(serviceArguments(def)) == 0 {
				continue
			}
			class := normalizeClassName(def.Class)
			if a.IsSafeNamespace(class) {
				continue // the framework resets its own services, and its map is large
			}
			tagged := def.ResetMethods()
			if len(tagged) == 0 {
				tagged = []string{"reset"}
			}
			key := class + "::" + strings.Join(tagged, ",")
			if _, read := calls[key]; !read {
				calls[key] = a.dependencyCallsIn(class, tagged)
			}
			for prop, methods := range calls[key] {
				if id := a.injectedAs(def, class, prop); id != "" {
					a.ownerResets[id] = append(a.ownerResets[id], methods...)
				}
			}
		}
		for id, methods := range a.ownerResets {
			slices.Sort(methods)
			a.ownerResets[id] = slices.Compact(methods)
		}
	})
	return a.ownerResets
}

// isReset reports whether the container resets a service, by its own tag or through its owner.
func (a *Auditor) isReset(id string, def symbol.SymfonyService) bool {
	return def.IsResettable() || len(a.resetByOwner()[id]) > 0
}

// injectedAs returns the id of the shared service that a definition receives as the property prop of
// its class, or "" when no argument has that type, or several do.
func (a *Auditor) injectedAs(owner symbol.SymfonyService, class, prop string) string {
	declared := normalizeClassName(strings.TrimPrefix(a.GetPropertyType(class, prop), "?"))
	if declared == "" || strings.ContainsAny(declared, "|&") {
		return ""
	}
	found := ""
	for _, arg := range serviceArguments(owner) {
		id, def, ok := a.definitionOf(arg)
		if !ok || !def.Shared || id == found {
			continue
		}
		switch a.isA(def.Class, declared, map[string]bool{}) {
		case triMaybe:
			return ""
		case triYes:
			if found != "" {
				return ""
			}
			found = id
		}
	}
	return found
}

// definitionOf follows the aliases of a service id to its definition.
func (a *Auditor) definitionOf(id string) (string, symbol.SymfonyService, bool) {
	for range 10 {
		if def, ok := a.Container().Definitions[id]; ok {
			return id, def, true
		}
		if id = resolveAliasTarget(a.Container().Aliases[id]); id == "" {
			break
		}
	}
	return "", symbol.SymfonyService{}, false
}

// dependencyCallsIn returns, by property, the methods that the given methods of a class always call on
// it without argument. A property the class replaces after its constructor may hold another object.
func (a *Auditor) dependencyCallsIn(class string, methods []string) map[string][]string {
	path := a.classFile(class)
	if path == "" {
		return nil
	}
	content, err := a.getFileContent(path)
	if err != nil {
		return nil
	}
	p := sitter.NewParser()
	defer p.Close()
	_ = p.SetLanguage(sitter.NewLanguage(php.LanguagePHP()))
	tree := p.Parse(content, nil)
	if tree == nil {
		return nil
	}
	defer tree.Close()

	text := func(n *sitter.Node) string {
		if n == nil {
			return ""
		}
		return string(content[n.StartByte():n.EndByte()])
	}
	short := class[strings.LastIndex(class, `\`)+1:]
	var bodies []*sitter.Node
	walkNodes(tree.RootNode(), func(n *sitter.Node) {
		if n.Kind() == "class_declaration" && strings.EqualFold(text(n.ChildByFieldName("name")), short) {
			bodies = append(bodies, n.ChildByFieldName("body"))
		}
	})
	if len(bodies) != 1 || bodies[0] == nil {
		return nil // two versions of the class: which one runs is unknown
	}

	calls, replaced := map[string][]string{}, map[string]bool{}
	for i := uint(0); i < bodies[0].NamedChildCount(); i++ {
		member := bodies[0].NamedChild(i)
		block, name := member.ChildByFieldName("body"), text(member.ChildByFieldName("name"))
		if member.Kind() != "method_declaration" || block == nil {
			continue
		}
		if slices.ContainsFunc(methods, func(m string) bool { return strings.EqualFold(m, name) }) {
			readOwnerCalls(block, text, calls)
		}
		if !strings.EqualFold(name, "__construct") {
			walkNodes(block, func(n *sitter.Node) {
				if left := n.ChildByFieldName("left"); left != nil && strings.HasSuffix(n.Kind(), "assignment_expression") {
					replaced[ownProperty(left, text)] = true
				}
			})
		}
	}
	for prop := range replaced {
		delete(calls, prop)
	}
	return calls
}

// readOwnerCalls records the $this->prop->method() statements of a block, up to the first one that may
// leave it.
func readOwnerCalls(block *sitter.Node, text func(*sitter.Node) string, calls map[string][]string) {
	for i := uint(0); i < block.NamedChildCount(); i++ {
		stmt := block.NamedChild(i)
		leaves := false
		walkNodes(stmt, func(n *sitter.Node) {
			switch n.Kind() {
			case "return_statement", "exit_statement", "throw_expression", "throw_statement":
				leaves = true
			}
		})
		if leaves {
			return
		}
		call := stmt.NamedChild(0)
		if stmt.Kind() != "expression_statement" || call == nil || call.Kind() != "member_call_expression" {
			continue
		}
		args, name := call.ChildByFieldName("arguments"), call.ChildByFieldName("name")
		if prop := ownProperty(call.ChildByFieldName("object"), text); prop != "" && name != nil && name.Kind() == "name" &&
			args != nil && args.NamedChildCount() == 0 {
			calls[prop] = append(calls[prop], text(name))
		}
	}
}

// ownProperty returns the name of the property $this->name reads, or "".
func ownProperty(n *sitter.Node, text func(*sitter.Node) string) string {
	if n == nil || n.Kind() != "member_access_expression" || text(n.ChildByFieldName("object")) != "$this" {
		return ""
	}
	if name := n.ChildByFieldName("name"); name != nil && name.Kind() == "name" {
		return text(name)
	}
	return ""
}

func walkNodes(n *sitter.Node, visit func(*sitter.Node)) {
	visit(n)
	for i := uint(0); i < n.NamedChildCount(); i++ {
		walkNodes(n.NamedChild(i), visit)
	}
}
