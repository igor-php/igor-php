package analyzer

import (
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

// twigMutatorMethods are the Twig\Environment methods that mutate shared worker state at runtime.
var twigMutatorMethods = map[string]bool{
	"addglobal":        true,
	"addextension":     true,
	"addfilter":        true,
	"addfunction":      true,
	"addtest":          true,
	"addtokenparser":   true,
	"addnodevisitor":   true,
	"addruntimeloader": true,
	"settimezone":      true,
}

// eventDispatcherMutatorMethods are the Symfony EventDispatcher methods that register or remove
// runtime listeners/subscribers on the shared dispatcher singleton.
var eventDispatcherMutatorMethods = map[string]bool{
	"addlistener":      true,
	"addsubscriber":    true,
	"removelistener":   true,
	"removesubscriber": true,
}

func normalizeFQCN(className string) string {
	s := strings.ReplaceAll(className, "/", "\\")
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "\\")
	return strings.ToLower(s)
}

// hasBoundedPrefix checks whether methodName starts with prefix at a camelCase or underscore boundary.
func hasBoundedPrefix(methodName, prefix string) bool {
	if !strings.HasPrefix(methodName, prefix) {
		return false
	}
	if len(methodName) == len(prefix) {
		return true
	}
	nextChar := methodName[len(prefix)]
	return (nextChar >= 'A' && nextChar <= 'Z') || nextChar == '_'
}

func isSymfonyEventDispatcher(lowerFQCN string) bool {
	if !strings.HasPrefix(lowerFQCN, "symfony\\component\\eventdispatcher\\") &&
		!strings.HasPrefix(lowerFQCN, "symfony\\contracts\\eventdispatcher\\") {
		return false
	}
	short := lowerFQCN
	if idx := strings.LastIndex(short, "\\"); idx >= 0 {
		short = short[idx+1:]
	}
	return strings.Contains(short, "eventdispatcher")
}

func isDoctrineFilterCollection(lowerFQCN string) bool {
	return lowerFQCN == "doctrine\\orm\\query\\filtercollection" ||
		lowerFQCN == "doctrine\\odm\\mongodb\\query\\filtercollection"
}

func isDoctrineFilterObject(lowerFQCN string) bool {
	return strings.HasPrefix(lowerFQCN, "doctrine\\orm\\query\\filter\\") ||
		strings.HasPrefix(lowerFQCN, "doctrine\\odm\\mongodb\\query\\filter\\")
}

func isDoctrineEventManagerOrConfig(lowerFQCN string) bool {
	switch lowerFQCN {
	case "doctrine\\common\\eventmanager",
		"doctrine\\orm\\configuration",
		"doctrine\\dbal\\configuration",
		"doctrine\\odm\\mongodb\\configuration":
		return true
	}
	return false
}

// isPersistentFrameworkStateType reports framework types whose runtime mutations persist across
// worker requests even when their namespace belongs to safe_namespaces and even when they have no
// standalone container service definition (such as Doctrine's FilterCollection or SQLFilter).
func isPersistentFrameworkStateType(className string) bool {
	lower := normalizeFQCN(className)
	if lower == "" {
		return false
	}
	return isDoctrineFilterCollection(lower) ||
		isDoctrineFilterObject(lower) ||
		isDoctrineEventManagerOrConfig(lower) ||
		lower == "twig\\environment" ||
		isSymfonyEventDispatcher(lower) ||
		lower == "symfony\\component\\routing\\requestcontext"
}

// IsPersistentFrameworkMutationCall reports whether calling methodName on an instance of className
// mutates persistent worker-wide state of a framework singleton, even when className belongs to a
// configured safe namespace.
func IsPersistentFrameworkMutationCall(className, methodName string) bool {
	lower := normalizeFQCN(className)
	if lower == "" || methodName == "" {
		return false
	}
	switch {
	case isDoctrineFilterCollection(lower):
		return hasMutationPrefix(methodName)
	case isDoctrineFilterObject(lower):
		return hasBoundedPrefix(methodName, "set")
	case isDoctrineEventManagerOrConfig(lower):
		return hasBoundedPrefix(methodName, "add") ||
			hasBoundedPrefix(methodName, "remove") ||
			hasBoundedPrefix(methodName, "set")
	case lower == "twig\\environment":
		return twigMutatorMethods[strings.ToLower(methodName)]
	case isSymfonyEventDispatcher(lower):
		return eventDispatcherMutatorMethods[strings.ToLower(methodName)]
	case lower == "symfony\\component\\routing\\requestcontext":
		return hasBoundedPrefix(methodName, "set")
	case isDoctrineManager(className):
		return hasMutationPrefix(methodName) && !isUnitOfWorkLifecycleMethod(methodName)
	}
	return false
}

// IsPersistentFrameworkDepCall reports a direct dependency call in a method summary that mutates
// persistent framework singleton state despite safe_namespaces.
func IsPersistentFrameworkDepCall(className, methodName string) bool {
	return IsPersistentFrameworkMutationCall(className, methodName)
}

func isDoctrineNamespace(className string) bool {
	lower := normalizeFQCN(className)
	return strings.HasPrefix(lower, "doctrine\\") || strings.HasPrefix(lower, "symfony\\bridge\\doctrine\\")
}

func isSymfonyRoutingNamespace(className string) bool {
	return strings.HasPrefix(normalizeFQCN(className), "symfony\\component\\routing\\")
}

// inferFrameworkGetterType resolves well-known Doctrine and Symfony singleton sub-object getters
// (getFilters, getEventManager, getConfiguration, getManager, getContext) when vendor files are
// unavailable or excluded from type resolution.
func (v *PHPVisitor) inferFrameworkGetterType(n *sitter.Node) string {
	if n == nil || (n.Kind() != "member_call_expression" && n.Kind() != "nullsafe_member_call_expression") {
		return ""
	}
	obj := n.ChildByFieldName("object")
	nameNode := n.ChildByFieldName("name")
	if obj == nil || nameNode == nil || nameNode.Kind() != "name" {
		return ""
	}
	if resolved := v.resolveReceiverType(n); resolved != "" {
		return resolved
	}
	method := v.getContent(nameNode)
	if isThisVariable(v, obj) {
		return inferSelfFrameworkGetterType(method)
	}
	holderType := v.resolveReceiverType(obj)
	if holderType == "" {
		holderType = v.inferFrameworkGetterType(obj)
	}
	return inferChainedFrameworkGetterType(holderType, method)
}

func inferSelfFrameworkGetterType(method string) string {
	switch method {
	case "getEntityManager":
		return `Doctrine\ORM\EntityManagerInterface`
	case "getManagerRegistry", "getDoctrine":
		return `Doctrine\Persistence\ManagerRegistry`
	}
	return ""
}

var doctrineHolderGetters = map[string]string{
	"getFilters":         `Doctrine\ORM\Query\FilterCollection`,
	"getEventManager":    `Doctrine\Common\EventManager`,
	"getConfiguration":   `Doctrine\ORM\Configuration`,
	"getManager":         `Doctrine\ORM\EntityManagerInterface`,
	"getManagerForClass": `Doctrine\ORM\EntityManagerInterface`,
	"getEntityManager":   `Doctrine\ORM\EntityManagerInterface`,
}

func inferChainedFrameworkGetterType(holderType, method string) string {
	if ret, ok := doctrineHolderGetters[method]; ok {
		// getConfiguration() or getFilters() also exist on classes that have nothing to do with
		// Doctrine: only getEntityManager() says enough on an unknown object
		if isDoctrineNamespace(holderType) || (holderType == "" && method == "getEntityManager") {
			return ret
		}
		return ""
	}
	switch method {
	case "enable", "getFilter":
		if isDoctrineFilterCollection(normalizeFQCN(holderType)) {
			return `Doctrine\ORM\Query\Filter\SQLFilter`
		}
	case "getContext":
		if isSymfonyRoutingNamespace(holderType) {
			return `Symfony\Component\Routing\RequestContext`
		}
	}
	return ""
}

// resolveCallReceiverFQCN returns the FQCN of the immediate receiver obj of a method call, falling
// back to rootFQCN for direct references and to structural framework getter inference.
func (v *PHPVisitor) resolveCallReceiverFQCN(obj *sitter.Node, rootFQCN string) string {
	if obj == nil {
		return rootFQCN
	}
	if v.isDirectReference(obj) && rootFQCN != "" {
		return rootFQCN
	}
	if resolved := v.resolveReceiverType(obj); resolved != "" {
		return resolved
	}
	return v.inferFrameworkGetterType(obj)
}

func (v *PHPVisitor) isDirectManagerReceiver(obj *sitter.Node) bool {
	if v.isDirectReference(obj) {
		return true
	}
	if obj == nil || (obj.Kind() != "member_call_expression" && obj.Kind() != "nullsafe_member_call_expression") {
		return false
	}
	nameNode := obj.ChildByFieldName("name")
	if nameNode == nil {
		return false
	}
	switch v.getContent(nameNode) {
	case "getManager", "getManagerForClass", "getEntityManager":
		return true
	}
	return false
}

// isPersistentFrameworkMutation reports whether calling methodName on obj mutates persistent state
// of a framework singleton even when the root or receiver belongs to safe_namespaces.
func (v *PHPVisitor) isPersistentFrameworkMutation(obj *sitter.Node, receiverFQCN, methodName string) bool {
	if isDoctrineManager(receiverFQCN) {
		if v.isDirectManagerReceiver(obj) && isUnitOfWorkLifecycleMethod(methodName) {
			return false
		}
		return hasMutationPrefix(methodName)
	}
	return IsPersistentFrameworkMutationCall(receiverFQCN, methodName)
}

// rootCallOnThis returns the name of the root $this->method() call at the base of a call chain when
// the chain starts with a method call on $this rather than a property access (e.g. $this->getEntityManager()->getFilters()).
func (v *PHPVisitor) rootCallOnThis(n *sitter.Node) (string, bool) {
	curr := n
	for curr != nil {
		switch curr.Kind() {
		case "member_call_expression", "nullsafe_member_call_expression":
			if v.isChainBrokenByMemberCall(curr) {
				return "", false
			}
			obj := curr.ChildByFieldName("object")
			if isThisVariable(v, obj) {
				nameNode := curr.ChildByFieldName("name")
				if nameNode != nil && nameNode.Kind() == "name" {
					return v.getContent(nameNode), true
				}
				return "", false
			}
			curr = obj
		case "member_access_expression", "nullsafe_member_access_expression":
			curr = curr.ChildByFieldName("object")
		default:
			return "", false
		}
	}
	return "", false
}
