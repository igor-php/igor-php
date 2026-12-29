package analyzer

import (
	"fmt"
	"maps"
	"strings"

	"github.com/igor-php/igor-php/pkg/symbol"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

const (
	doctrineMappingNS  = `Doctrine\ORM\Mapping`
	doctrineEntityFQCN = `Doctrine\ORM\Mapping\Entity`
	// maxEntityTypeLength bounds the type expressions read: each nested level reads the rest again
	maxEntityTypeLength = 2048
	doctrineEntityHint  = "Store the entity identifier (ID) and re-fetch or call EntityManager::getReference() per request, or implement ResetInterface (tagged kernel.reset) to clear the property between requests."
)

// IsDoctrineEntityClass reports whether classNode is a class_declaration marked as a Doctrine ORM
// entity via PHP 8 attributes (#[ORM\Entity], #[\Doctrine\ORM\Mapping\Entity], #[Entity]) or
// docblock annotations (@ORM\Entity, @Entity, @\Doctrine\ORM\Mapping\Entity).
func IsDoctrineEntityClass(classNode *sitter.Node, content []byte, namespace string) bool {
	if classNode == nil || classNode.Kind() != "class_declaration" {
		return false
	}
	docs := leadingDocblocks(classNode, content)
	if !hasAnyAttributeList(classNode) && len(docs) == 0 {
		return false
	}
	imports, importsMappingNs := classScopeImports(classNode, content)
	return isDoctrineEntityClassWithScope(classNode, docs, content, namespace, imports, importsMappingNs)
}

func isDoctrineEntityClassWithScope(classNode *sitter.Node, docs []string, content []byte, namespace string, imports map[string]string, importsMappingNs bool) bool {
	return hasDoctrineEntityAttribute(classNode, content, namespace, imports, importsMappingNs) ||
		hasDoctrineEntityDocblock(docs, namespace, imports)
}

func hasAnyAttributeList(n *sitter.Node) bool {
	for i := uint(0); i < n.ChildCount(); i++ {
		k := n.Child(i).Kind()
		if k == "attribute_list" || k == "attributes" {
			return true
		}
		if k == "declaration_list" {
			return false
		}
	}
	return false
}

// collectFileDoctrineEntities indexes every Doctrine entity class and caches the active `use`
// imports per class in a single O(N) pass over the file's top-level statements.
func (v *PHPVisitor) collectFileDoctrineEntities(root *sitter.Node) {
	v.localDoctrineEntities = make(map[string]string)
	v.classImports = make(map[uint]map[string]string)
	if root == nil {
		return
	}

	var walkScope func(container *sitter.Node, namespace string)
	walkScope = func(container *sitter.Node, namespace string) {
		imports := make(map[string]string)
		shared := false
		importsMapping := false

		for i := uint(0); i < container.ChildCount(); i++ {
			c := container.Child(i)
			switch c.Kind() {
			case "namespace_definition":
				ns := ""
				if nameNode := c.ChildByFieldName("name"); nameNode != nil {
					ns = v.getContent(nameNode)
				}
				if body := c.ChildByFieldName("body"); body != nil {
					walkScope(body, ns)
					continue
				}
				namespace = ns
				imports = make(map[string]string)
				shared = false
				importsMapping = false
			case "namespace_use_declaration":
				if shared {
					imports = maps.Clone(imports)
					shared = false
				}
				if readClassUseDeclaration(c, v.content, imports) {
					importsMapping = true
				}
			case "class_declaration":
				if len(imports) > 0 {
					v.classImports[c.StartByte()] = imports
					shared = true
				}
				docs := leadingDocblocks(c, v.content)
				if !hasAnyAttributeList(c) && len(docs) == 0 {
					continue
				}
				if nameNode := c.ChildByFieldName("name"); nameNode != nil {
					fqcn := v.getContent(nameNode)
					if namespace != "" {
						fqcn = namespace + "\\" + fqcn
					}
					if isDoctrineEntityClassWithScope(c, docs, v.content, namespace, imports, importsMapping) {
						v.localDoctrineEntities[strings.ToLower(fqcn)] = fqcn
					}
				}
			}
		}
	}
	walkScope(root, "")
}

// isDoctrineEntity reports whether fqcn names a Doctrine ORM entity class in the current file or
// through the auditor's class declarations.
func (v *PHPVisitor) isDoctrineEntity(fqcn string) (string, bool) {
	norm := strings.TrimPrefix(strings.TrimSpace(fqcn), "\\")
	if norm == "" {
		return "", false
	}
	if canonical, ok := v.localDoctrineEntities[strings.ToLower(norm)]; ok {
		return canonical, true
	}
	if v.engine != nil && v.engine.IsDoctrineEntity(norm) {
		return norm, true
	}
	return "", false
}

// checkDoctrineEntityState finds the properties in which a shared, non-resettable service retains a
// Doctrine ORM entity (directly or inside a @var/@param typed array or collection) across requests.
func (v *PHPVisitor) checkDoctrineEntityState(classNode *sitter.Node, fullName string) {
	if _, selfEntity := v.isDoctrineEntity(fullName); v.isReset || v.isTransientClass(fullName) || selfEntity {
		return
	}
	body := v.getClassBody(classNode)
	if body == nil {
		return
	}

	imports := v.classImports[classNode.StartByte()]
	resolveType := func(name string) string {
		return resolveNameWithImports(name, imports, v.namespace)
	}

	method, workerSafeMethod := v.curMethod, v.isWorkerSafeMethod
	defer func() { v.curMethod, v.isWorkerSafeMethod = method, workerSafeMethod }()

	var constructor *sitter.Node
	for i := uint(0); i < body.ChildCount(); i++ {
		member := body.Child(i)
		switch member.Kind() {
		case "property_declaration":
			v.curMethod, v.isWorkerSafeMethod = "", false
			v.checkDoctrineEntityPropertyDecl(member, resolveType)
		case "method_declaration":
			nameNode := member.ChildByFieldName("name")
			if nameNode == nil || !strings.EqualFold(v.getContent(nameNode), "__construct") {
				continue
			}
			v.curMethod, v.isWorkerSafeMethod = v.getContent(nameNode), v.hasAttribute(member, "WorkerSafe")
			v.checkDoctrineEntityPromotions(member, resolveType)
			constructor = member
		}
	}
	if constructor != nil {
		v.markConstructedEntities(constructor)
	}
}

// inUnconditionalFinally reports a statement of the finally block of a try that always runs.
func inUnconditionalFinally(stmt *sitter.Node) bool {
	if stmt == nil || stmt.Parent() == nil {
		return false
	}
	finally := stmt.Parent().Parent()
	return finally != nil && finally.Kind() == "finally_clause" && runsOnEveryPath(finally.Parent())
}

func (v *PHPVisitor) keptOnReturn(prop string) bool {
	held := v.doctrineEntityProps[prop]
	return held != nil && held.kept
}

// markConstructedEntities marks the entity properties the constructor fills, promoted or assigned,
// and does not clear before it returns.
func (v *PHPVisitor) markConstructedEntities(constructor *sitter.Node) {
	// filled are the properties written since the last return: the earlier ones are marked already
	var filled []*entityProp
	fill := func(prop string, holds bool) {
		if held := v.doctrineEntityProps[prop]; held != nil {
			held.constructed = holds
			if holds {
				filled = append(filled, held)
			}
		}
	}
	if params := constructor.ChildByFieldName("parameters"); params != nil {
		for i := uint(0); i < params.NamedChildCount(); i++ {
			if param := params.NamedChild(i); param.Kind() == "property_promotion_parameter" {
				fill(promotedParamName(param, v.content), true)
			}
		}
	}
	walkSameScope(constructor.ChildByFieldName("body"), func(n *sitter.Node) {
		if n.Kind() == "return_statement" {
			for _, held := range filled {
				held.kept = held.kept || held.constructed
			}
			filled = nil
		}
		if n.Kind() != "assignment_expression" && n.Kind() != "augmented_assignment_expression" {
			return
		}
		if prop, ok := v.thisWriteTarget(n.ChildByFieldName("left")); ok {
			stmt := n.Parent()
			switch {
			case !v.isClearedValue(n.ChildByFieldName("right")):
				fill(prop, true)
			case n.Kind() != "assignment_expression" || n.ChildByFieldName("left").Kind() != "member_access_expression":
				// $this->orgs[0] = null and $this->orgs += [] leave the other entities
			case (runsOnEveryPath(stmt) && !v.keptOnReturn(prop)) || inUnconditionalFinally(stmt):
				fill(prop, false)
			}
		}
	})
}

func (v *PHPVisitor) checkDoctrineEntityPropertyDecl(member *sitter.Node, resolveType func(string) string) {
	isStatic := isStaticPropertyDecl(member, v.content)
	docblocks := leadingDocblocks(member, v.content)
	docIgnored := containsIgorIgnore(docblocks)
	several := declaresSeveralProperties(member)
	if several {
		// A line comment above the declaration covers its properties, whatever their line
		docIgnored = docIgnored || v.isIgnoredLine(member)
	}
	var nativeType string
	if typeNode := member.ChildByFieldName("type"); typeNode != nil {
		nativeType = v.getContent(typeNode)
	}

	for j := uint(0); j < member.ChildCount(); j++ {
		child := member.Child(j)
		if child.Kind() != "property_element" {
			continue
		}
		nameNode := child.ChildByFieldName("name")
		if nameNode == nil {
			continue
		}
		prop := strings.TrimPrefix(v.getContent(nameNode), "$")
		entityClass, ok := v.propertyDoctrineEntityType(prop, nativeType, docblocks, nil, resolveType)
		if !ok {
			continue
		}
		node := member
		if several {
			// Each finding copies its node: the whole declaration would be copied for each property
			node = child
		}
		v.recordDoctrineEntityProp(node, prop, entityClass, isStatic, docIgnored)
	}
}

// declaresSeveralProperties reports a declaration such as private $a, $b;.
func declaresSeveralProperties(member *sitter.Node) bool {
	elements := 0
	for i := uint(0); i < member.NamedChildCount() && elements < 2; i++ {
		if member.NamedChild(i).Kind() == "property_element" {
			elements++
		}
	}
	return elements > 1
}

func (v *PHPVisitor) checkDoctrineEntityPromotions(constructor *sitter.Node, resolveType func(string) string) {
	params := constructor.ChildByFieldName("parameters")
	if params == nil {
		return
	}
	var ctorDocs []string
	ctorDocsLoaded := false

	for j := uint(0); j < params.ChildCount(); j++ {
		param := params.Child(j)
		if param.Kind() != "property_promotion_parameter" {
			continue
		}
		prop := promotedParamName(param, v.content)
		if prop == "" {
			continue
		}
		if !ctorDocsLoaded {
			ctorDocs = leadingDocblocks(constructor, v.content)
			ctorDocsLoaded = true
		}
		paramDocs := leadingDocblocks(param, v.content)
		var nativeType string
		if typeNode := param.ChildByFieldName("type"); typeNode != nil {
			nativeType = v.getContent(typeNode)
		}
		entityClass, ok := v.propertyDoctrineEntityType(prop, nativeType, paramDocs, ctorDocs, resolveType)
		if !ok {
			continue
		}
		v.recordDoctrineEntityProp(param, prop, entityClass, false, containsIgorIgnore(ctorDocs) || containsIgorIgnore(paramDocs))
	}
}

// entityProp is a property that holds a Doctrine entity, and what its declaration was read with.
type entityProp struct {
	node             *sitter.Node
	prop, class      string
	method           string
	workerSafeMethod bool
	ignored          bool
	// written is set once a method other than the constructor writes the property: the finding is on
	// that write, where the state rule already reports it
	written bool
	// borrowed is set when a method writes the property and puts it back in a finally block: only the
	// entity of the constructor, if it stores one, outlives the call
	borrowed, constructed bool
	// kept is set when the constructor may return early with the entity in the property
	kept bool
}

func (v *PHPVisitor) recordDoctrineEntityProp(node *sitter.Node, prop, entityClass string, static, docIgnored bool) {
	if v.workerSafeProps[prop] {
		return
	}
	key := prop
	if static {
		key = "static::" + prop
	}
	v.doctrineEntityProps[key] = &entityProp{node: node, prop: prop, class: entityClass, method: v.curMethod,
		workerSafeMethod: v.isWorkerSafeMethod, ignored: docIgnored}
	v.doctrineEntityOrder = append(v.doctrineEntityOrder, key)
}

// entityPropOf returns the entity property the state rule names key ("org", "static::$org").
func (v *PHPVisitor) entityPropOf(key string) *entityProp {
	return v.doctrineEntityProps[strings.Replace(key, "::$", "::", 1)]
}

// noteEntityWrite records a write to an entity property, or one that the method takes back.
func (v *PHPVisitor) noteEntityWrite(key, prop string, skipped bool) {
	held := v.entityPropOf(key)
	switch {
	case held == nil:
	case v.curMethod == "reset":
		// Nothing calls the reset() of a service that is not resettable, and its write reports nothing
		held.borrowed = true
	case !skipped:
		held.written = true
	case !v.readonlyProps[prop]:
		held.borrowed = true
	}
}

// reportUnwrittenEntityProps reports, at the end of a class, the entities it keeps from its
// construction. The others are reported where a method writes them (see stateRule).
func (v *PHPVisitor) reportUnwrittenEntityProps() {
	method, workerSafeMethod := v.curMethod, v.isWorkerSafeMethod
	defer func() { v.curMethod, v.isWorkerSafeMethod = method, workerSafeMethod }()
	for _, key := range v.doctrineEntityOrder {
		held := v.doctrineEntityProps[key]
		if held.written || held.ignored || (held.borrowed && !held.constructed) {
			continue
		}
		v.curMethod, v.isWorkerSafeMethod = held.method, held.workerSafeMethod
		msg := fmt.Sprintf("Property '%s' of %s keeps a Doctrine entity (%s) across requests, which becomes detached after EntityManager::clear().", held.prop, v.curClass, held.class)
		v.addFinding(held.node, symbol.RuleDoctrineEntityState, msg, doctrineEntityHint, "ERROR")
	}
}

// stateRule returns the rule and the advice of a write to a property. The write of an entity keeps
// the message of the state rule: baselines match on it, so they stay valid.
func (v *PHPVisitor) stateRule(key, hint string) (string, string) {
	if held := v.entityPropOf(key); held != nil {
		return symbol.RuleDoctrineEntityState, fmt.Sprintf("This property keeps a Doctrine entity (%s), detached once EntityManager::clear() runs between requests. %s", held.class, doctrineEntityHint)
	}
	return symbol.RuleStateMutation, hint
}

func (v *PHPVisitor) propertyDoctrineEntityType(prop, nativeType string, propDocs, ctorDocs []string, resolveType func(string) string) (string, bool) {
	lookupEntity := func(typeName string) (string, bool) {
		return v.isDoctrineEntity(resolveType(typeName))
	}
	if nativeType != "" {
		if entity, ok := findDoctrineEntityInType(nativeType, resolveType, lookupEntity); ok {
			return entity, true
		}
		if isPureScalarPHPType(nativeType) {
			return "", false
		}
	}
	for _, expr := range docTagTypeExprs(propDocs, "var", prop, false) {
		if entity, ok := findDoctrineEntityInType(expr, resolveType, lookupEntity); ok {
			return entity, true
		}
	}
	for _, expr := range docTagTypeExprs(ctorDocs, "param", prop, true) {
		if entity, ok := findDoctrineEntityInType(expr, resolveType, lookupEntity); ok {
			return entity, true
		}
	}
	return "", false
}

// findDoctrineEntityInType resolves a PHP or PHPDoc type expression and returns the first Doctrine
// entity class held directly or inside an in-memory array/collection container.
func findDoctrineEntityInType(raw string, resolveType func(string) string, lookupEntity func(string) (string, bool)) (string, bool) {
	t := strings.TrimSpace(raw)
	if t == "" || len(t) > maxEntityTypeLength {
		return "", false
	}
	if strings.HasPrefix(t, "?") {
		return findDoctrineEntityInType(t[1:], resolveType, lookupEntity)
	}
	if parts := splitTopLevelType(t, "|&"); len(parts) > 1 {
		for _, part := range parts {
			if entity, ok := findDoctrineEntityInType(part, resolveType, lookupEntity); ok {
				return entity, true
			}
		}
		return "", false
	}
	if strings.HasSuffix(t, "[]") {
		return findDoctrineEntityInType(strings.TrimSuffix(t, "[]"), resolveType, lookupEntity)
	}
	if hasWrappingParens(t) {
		return findDoctrineEntityInType(t[1:len(t)-1], resolveType, lookupEntity)
	}
	if base, inside, ok := cutBalancedSuffix(t, '{', '}'); ok {
		return findDoctrineEntityInShape(base, inside, resolveType, lookupEntity)
	}
	if base, inside, ok := cutBalancedSuffix(t, '<', '>'); ok {
		if entity, ok := lookupPlainEntity(base, lookupEntity); ok {
			return entity, true
		}
		if !isEntityCollectionContainer(base, resolveType) {
			return "", false
		}
		for _, arg := range splitTopLevelType(inside, ",") {
			if entity, ok := findDoctrineEntityInType(arg, resolveType, lookupEntity); ok {
				return entity, true
			}
		}
		return "", false
	}
	return lookupPlainEntity(t, lookupEntity)
}

func findDoctrineEntityInShape(base, inside string, resolveType func(string) string, lookupEntity func(string) (string, bool)) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(base)) {
	case "array", "non-empty-array", "list", "non-empty-list", "object":
	default:
		return "", false
	}
	for _, entry := range splitTopLevelType(inside, ",") {
		val := entry
		if parts := splitTopLevelType(entry, ":"); len(parts) == 2 {
			val = parts[1]
		}
		if entity, ok := findDoctrineEntityInType(val, resolveType, lookupEntity); ok {
			return entity, true
		}
	}
	return "", false
}

func lookupPlainEntity(typeName string, lookupEntity func(string) (string, bool)) (string, bool) {
	if isBuiltinOrPseudoType(typeName) || !isValidPHPClassName(typeName) {
		return "", false
	}
	return lookupEntity(typeName)
}

func isEntityCollectionContainer(base string, resolveType func(string) string) bool {
	trimmed := strings.TrimPrefix(strings.TrimSpace(base), "\\")
	switch strings.ToLower(trimmed) {
	case "array", "non-empty-array", "associative-array", "list", "non-empty-list", "iterable",
		"traversable", "iterator", "iteratoraggregate", "arrayobject", "splfixedarray", "splobjectstorage",
		"collection", "arraycollection", "readablecollection", "selectable":
		return true
	}
	resolved := strings.ToLower(resolveType(base))
	return strings.HasPrefix(resolved, `doctrine\common\collections\`) ||
		resolved == `illuminate\support\collection` ||
		resolved == `illuminate\support\enumerable`
}

func isBuiltinOrPseudoType(t string) bool {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "int", "integer", "string", "bool", "boolean", "float", "double", "array", "list",
		"iterable", "callable", "object", "mixed", "void", "never", "null", "true", "false",
		"scalar", "numeric", "resource", "class-string", "callable-string", "numeric-string",
		"non-empty-string", "literal-string", "positive-int", "negative-int", "non-negative-int",
		"non-positive-int", "non-zero-int", "self", "static", "parent":
		return true
	}
	return false
}

func isPureScalarPHPType(nativeType string) bool {
	parts := splitTopLevelType(nativeType, "|")
	for _, part := range parts {
		p := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(part), "?"))
		switch p {
		case "int", "string", "bool", "float", "null", "true", "false":
		default:
			return false
		}
	}
	return len(parts) > 0
}

func isValidPHPClassName(s string) bool {
	s = strings.TrimPrefix(s, "\\")
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		isAlpha := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '_' || ch >= 0x80
		isDigit := ch >= '0' && ch <= '9'
		if i == 0 && !isAlpha {
			return false
		}
		if !isAlpha && !isDigit && ch != '\\' {
			return false
		}
	}
	return true
}

func splitTopLevelType(s, seps string) []string {
	var parts []string
	depth, start := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '<', '(', '{', '[':
			depth++
		case '>', ')', '}', ']':
			if depth > 0 {
				depth--
			}
		default:
			if depth == 0 && strings.IndexByte(seps, s[i]) >= 0 {
				parts = append(parts, s[start:i])
				start = i + 1
			}
		}
	}
	return append(parts, s[start:])
}

func hasWrappingParens(s string) bool {
	if len(s) < 2 || s[0] != '(' || s[len(s)-1] != ')' {
		return false
	}
	depth := 0
	for i := 0; i < len(s)-1; i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return false
			}
		}
	}
	return depth == 1
}

func cutBalancedSuffix(s string, openCh, closeCh byte) (base, inside string, ok bool) {
	if len(s) < 3 || s[len(s)-1] != closeCh {
		return "", "", false
	}
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case openCh:
			if depth == 0 {
				base = strings.TrimSpace(s[:i])
				inside = s[i+1 : len(s)-1]
			}
			depth++
		case closeCh:
			depth--
			if depth == 0 && i != len(s)-1 {
				return "", "", false
			}
		}
	}
	return base, inside, depth == 0 && base != ""
}

// docTagTypeExprs extracts the type expressions from @var (or @param) tags in docblocks.
func docTagTypeExprs(docblocks []string, kind, prop string, requireVar bool) []string {
	var out []string
	targetTags := []string{"@" + kind, "@phpstan-" + kind, "@psalm-" + kind}
	for _, doc := range docblocks {
		for _, line := range strings.Split(strings.TrimSuffix(doc, "*/"), "\n") {
			rest, ok := cutDocTagLine(line, targetTags)
			if !ok {
				continue
			}
			if expr, matched := parseDocTagTypeAndVar(rest, prop, requireVar); matched && expr != "" {
				out = append(out, expr)
			}
		}
	}
	return out
}

func cutDocTagLine(line string, tags []string) (string, bool) {
	trimmed := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "/**"))
	trimmed = strings.TrimSpace(strings.TrimLeft(trimmed, "*"))
	for _, tag := range tags {
		if len(trimmed) > len(tag) && strings.EqualFold(trimmed[:len(tag)], tag) {
			next := trimmed[len(tag)]
			if next == ' ' || next == '\t' {
				return strings.TrimSpace(trimmed[len(tag):]), true
			}
		}
	}
	return "", false
}

func parseDocTagTypeAndVar(rest, prop string, requireVar bool) (string, bool) {
	if rest == "" {
		return "", false
	}
	if varName, after, ok := consumeDocVarName(rest); ok {
		if !strings.EqualFold(varName, prop) {
			return "", false
		}
		expr, _ := consumeBalancedTypeToken(after)
		return expr, true
	}
	expr, after := consumeBalancedTypeToken(rest)
	if expr == "" {
		return "", false
	}
	if varName, _, ok := consumeDocVarName(after); ok {
		return expr, strings.EqualFold(varName, prop)
	}
	return expr, !requireVar
}

func consumeDocVarName(s string) (name, rest string, ok bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "...")
	s = strings.TrimPrefix(s, "&")
	if !strings.HasPrefix(s, "$") {
		return "", "", false
	}
	i := 1
	for i < len(s) && ((s[i] >= 'a' && s[i] <= 'z') || (s[i] >= 'A' && s[i] <= 'Z') || (s[i] >= '0' && s[i] <= '9') || s[i] == '_') {
		i++
	}
	if i == 1 {
		return "", "", false
	}
	return s[1:i], strings.TrimSpace(s[i:]), true
}

func consumeBalancedTypeToken(s string) (expr, rest string) {
	s = strings.TrimSpace(s)
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '<', '(', '{', '[':
			depth++
		case '>', ')', '}', ']':
			if depth > 0 {
				depth--
			}
		case ' ', '\t', '\r', '\n':
			if depth == 0 {
				return strings.TrimSpace(s[:i]), strings.TrimSpace(s[i:])
			}
		}
	}
	return strings.TrimSpace(s), ""
}

func hasDoctrineEntityAttribute(classNode *sitter.Node, content []byte, namespace string, imports map[string]string, importsMappingNs bool) bool {
	for i := uint(0); i < classNode.ChildCount(); i++ {
		list := classNode.Child(i)
		if list.Kind() != "attribute_list" && list.Kind() != "attributes" {
			continue
		}
		for j := uint(0); j < list.ChildCount(); j++ {
			group := list.Child(j)
			if group.Kind() != "attribute_group" {
				continue
			}
			for k := uint(0); k < group.ChildCount(); k++ {
				attr := group.Child(k)
				if attr.Kind() == "attribute" && attributeIsDoctrineEntity(attr, content, namespace, imports, importsMappingNs) {
					return true
				}
			}
		}
	}
	return false
}

func attributeIsDoctrineEntity(attr *sitter.Node, content []byte, namespace string, imports map[string]string, importsMappingNs bool) bool {
	for i := uint(0); i < attr.ChildCount(); i++ {
		c := attr.Child(i)
		if c.Kind() != "name" && c.Kind() != "qualified_name" && c.Kind() != "fully_qualified_name" {
			continue
		}
		raw := strings.TrimSpace(string(content[c.StartByte():c.EndByte()]))
		if strings.HasPrefix(raw, "\\") {
			return strings.EqualFold(strings.TrimPrefix(raw, "\\"), doctrineEntityFQCN)
		}
		if strings.EqualFold(resolveNameWithImports(raw, imports, namespace), doctrineEntityFQCN) {
			return true
		}
		if strings.EqualFold(raw, `ORM\Entity`) && imports["orm"] == "" {
			return true
		}
		return strings.EqualFold(raw, "Entity") && imports["entity"] == "" && importsMappingNs
	}
	return false
}

func hasDoctrineEntityDocblock(docs []string, namespace string, imports map[string]string) bool {
	for _, doc := range docs {
		for _, rawTag := range extractDocblockTags(doc) {
			trimmed := strings.TrimPrefix(rawTag, "\\")
			if strings.EqualFold(trimmed, doctrineEntityFQCN) {
				return true
			}
			if strings.EqualFold(trimmed, `ORM\Entity`) && (imports["orm"] == "" || strings.EqualFold(imports["orm"], doctrineMappingNS)) {
				return true
			}
			if strings.EqualFold(trimmed, "Entity") && (imports["entity"] == "" || strings.EqualFold(imports["entity"], doctrineEntityFQCN)) {
				return true
			}
			if !strings.HasPrefix(rawTag, "\\") && strings.EqualFold(resolveNameWithImports(rawTag, imports, namespace), doctrineEntityFQCN) {
				return true
			}
		}
	}
	return false
}

func extractDocblockTags(doc string) []string {
	var tags []string
	for i := 1; i < len(doc); i++ {
		if doc[i] != '@' || !isDocTagPrefix(doc[i-1]) {
			continue
		}
		end := i + 1
		for end < len(doc) && isDocTagIdentChar(doc[end]) {
			end++
		}
		if end == i+1 || (end < len(doc) && (doc[end] == '-' || doc[end] == ':')) {
			continue
		}
		tags = append(tags, doc[i+1:end])
	}
	return tags
}

func isDocTagPrefix(ch byte) bool {
	switch ch {
	case ' ', '\t', '\n', '\r', '*':
		return true
	}
	return false
}

func isDocTagIdentChar(ch byte) bool {
	return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '\\'
}

// leadingDocblocks collects /** ... */ docblock comments immediately preceding n or placed inside
// n before its body/declaration elements (e.g. after PHP 8 attributes).
func leadingDocblocks(n *sitter.Node, content []byte) []string {
	if n == nil {
		return nil
	}
	var docs []string
	for prev := n.PrevSibling(); prev != nil; prev = prev.PrevSibling() {
		if prev.Kind() == "comment" {
			if text := string(content[prev.StartByte():prev.EndByte()]); strings.HasPrefix(text, "/**") {
				docs = append(docs, text)
			}
			continue
		}
		if prev.IsNamed() {
			break
		}
	}
	for i := uint(0); i < n.ChildCount(); i++ {
		c := n.Child(i)
		switch c.Kind() {
		case "comment":
			if text := string(content[c.StartByte():c.EndByte()]); strings.HasPrefix(text, "/**") {
				docs = append(docs, text)
			}
		case "declaration_list", "compound_statement", "property_element", "variable_name":
			return docs
		}
	}
	return docs
}

func containsIgorIgnore(docblocks []string) bool {
	for _, doc := range docblocks {
		if strings.Contains(doc, "@igor-ignore") {
			return true
		}
	}
	return false
}

func isStaticPropertyDecl(member *sitter.Node, content []byte) bool {
	for i := uint(0); i < member.ChildCount(); i++ {
		c := member.Child(i)
		if (c.Kind() == "static_modifier" || c.Kind() == "modifier") && strings.EqualFold(string(content[c.StartByte():c.EndByte()]), "static") {
			return true
		}
	}
	return false
}

func promotedParamName(param *sitter.Node, content []byte) string {
	for i := uint(0); i < param.ChildCount(); i++ {
		if c := param.Child(i); c.Kind() == "variable_name" {
			return strings.TrimPrefix(string(content[c.StartByte():c.EndByte()]), "$")
		}
	}
	return ""
}

// classScopeImports reads the class/namespace `use` imports in effect for decl, keyed by lowercased
// local alias, and reports whether `Doctrine\ORM\Mapping` itself is imported.
func classScopeImports(decl *sitter.Node, content []byte) (map[string]string, bool) {
	imports := make(map[string]string)
	container, start, limit := enclosingNamespaceBlock(decl)
	if container == nil {
		return imports, false
	}
	importsMapping := false
	for i := uint(0); i < container.ChildCount(); i++ {
		c := container.Child(i)
		if c.StartByte() >= limit {
			break
		}
		if c.Kind() == "namespace_use_declaration" && c.StartByte() >= start {
			if readClassUseDeclaration(c, content, imports) {
				importsMapping = true
			}
		}
	}
	return imports, importsMapping
}

func enclosingNamespaceBlock(decl *sitter.Node) (container *sitter.Node, start, limit uint) {
	for p := decl.Parent(); p != nil; p = p.Parent() {
		if p.Kind() == "namespace_definition" {
			if body := p.ChildByFieldName("body"); body != nil {
				return body, 0, decl.StartByte()
			}
		}
		if p.Parent() == nil {
			start = 0
			for i := uint(0); i < p.ChildCount(); i++ {
				c := p.Child(i)
				if c.Kind() == "namespace_definition" && c.StartByte() <= decl.StartByte() {
					start = c.StartByte()
				}
			}
			return p, start, decl.StartByte()
		}
	}
	return nil, 0, 0
}

func readClassUseDeclaration(decl *sitter.Node, content []byte, imports map[string]string) bool {
	prefix := ""
	grouped := false
	var clauses []*sitter.Node
	for i := uint(0); i < decl.ChildCount(); i++ {
		c := decl.Child(i)
		switch c.Kind() {
		case "function", "const":
			return false
		case "namespace_name":
			prefix = string(content[c.StartByte():c.EndByte()]) + "\\"
		case "namespace_use_clause":
			clauses = append(clauses, c)
		case "namespace_use_group":
			grouped = true
			for j := uint(0); j < c.NamedChildCount(); j++ {
				if g := c.NamedChild(j); g.Kind() == "namespace_use_clause" {
					clauses = append(clauses, g)
				}
			}
		}
	}
	importsMapping := false
	isNonClass := false
	for _, clause := range clauses {
		clauseNonClass := isNonClass
		var nameNode *sitter.Node
		for j := uint(0); j < clause.ChildCount(); j++ {
			switch c := clause.Child(j); c.Kind() {
			case "function", "const":
				clauseNonClass = true
			case "name", "qualified_name":
				if nameNode == nil {
					nameNode = c
				}
			}
		}
		if !grouped {
			isNonClass = clauseNonClass
		}
		if clauseNonClass || nameNode == nil {
			continue
		}
		fqn := strings.TrimPrefix(prefix+string(content[nameNode.StartByte():nameNode.EndByte()]), "\\")
		local := fqn[strings.LastIndex(fqn, "\\")+1:]
		if alias := clause.ChildByFieldName("alias"); alias != nil {
			local = string(content[alias.StartByte():alias.EndByte()])
		}
		imports[strings.ToLower(local)] = fqn
		if strings.EqualFold(fqn, doctrineMappingNS) {
			importsMapping = true
		}
	}
	return importsMapping
}

func resolveNameWithImports(typeName string, imports map[string]string, namespace string) string {
	typeName = strings.TrimSpace(typeName)
	if strings.HasPrefix(typeName, "\\") {
		return strings.TrimPrefix(typeName, "\\")
	}
	if fqcn, ok := imports[strings.ToLower(typeName)]; ok {
		return fqcn
	}
	if first, rest, ok := strings.Cut(typeName, "\\"); ok {
		if fqcn, found := imports[strings.ToLower(first)]; found {
			return fqcn + "\\" + rest
		}
	}
	if namespace != "" {
		return namespace + "\\" + typeName
	}
	return typeName
}
