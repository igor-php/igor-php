package analyzer

import (
	"fmt"
	"strings"

	"github.com/igor-php/igor-php/pkg/symbol"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

const defaultTempFileHint = "Delete temporary files in a finally block (unlink($path) or Filesystem::remove($path)), use BinaryFileResponse::deleteFileAfterSend(true) for downloads, or use tmpfile() / php://temp streams when a file path is not required."

// tempPathBuilders are PHP string/path functions that preserve a sys_get_temp_dir() base path in
// their return value. Reading functions such as file_get_contents() or is_file() are excluded so
// file contents or booleans are never mistaken for temporary file paths.
var tempPathBuilders = map[string]bool{
	"sprintf": true, "vsprintf": true, "rtrim": true, "trim": true, "ltrim": true,
	"str_replace": true, "preg_replace": true, "implode": true, "join": true,
	"realpath": true, "dirname": true,
}

type tempFileCandidate struct {
	key        string       // "$path", "$this->tmp", or "expr:<compact>" when deterministic
	varName    string       // "$path" when held in a local variable
	reportNode *sitter.Node // assignment_expression or function_call_expression
	callNode   *sitter.Node // function_call_expression
	fnName     string       // "tempnam", "file_put_contents", "fopen", "copy", "touch"
}

type respVarState struct {
	wrapsTarget     bool
	deleteAfterSend bool
	assignedEnd     uint
	deletedEnd      uint
}

// checkTempFileLeaks reports temporary files created via tempnam() or written under
// sys_get_temp_dir() in a request-time scope without guaranteed cleanup in finally or
// BinaryFileResponse::deleteFileAfterSend(true).
func (v *PHPVisitor) checkTempFileLeaks(scope *sitter.Node) {
	if strings.EqualFold(v.curMethod, "__construct") || v.isWorkerSafeClass || v.isWorkerSafeMethod || v.hasAttribute(scope, "WorkerSafe") {
		return
	}
	if v.curClass != "" && v.engine != nil {
		fullName := v.curClass
		if v.namespace != "" {
			fullName = v.namespace + "\\" + v.curClass
		}
		if v.engine.IsSafeNamespace(fullName) {
			return
		}
	}
	body := scope.ChildByFieldName("body")
	if body == nil || v.runsAtBoot(body) {
		return
	}

	candidates, renames := v.scanTempFileCreations(scope, body)
	for _, cand := range candidates {
		if v.isTempFileCleaned(body, cand, renames) {
			continue
		}
		v.reportTempFileCandidate(cand)
	}
}

func (v *PHPVisitor) scanTempFileCreations(scope, body *sitter.Node) ([]tempFileCandidate, map[string]string) {
	tempDirVars := make(map[string]bool)
	seenKeys := make(map[string]bool)
	renames := make(map[string]string)
	var candidates []tempFileCandidate

	walkSameScope(body, func(n *sitter.Node) {
		switch n.Kind() {
		case "assignment_expression", "augmented_assignment_expression":
			v.trackTempAssignment(n, tempDirVars)
		case "function_call_expression":
			if hasVariadicPlaceholder(n) {
				return
			}
			fn := v.builtinName(n)
			switch fn {
			case "tempnam":
				v.recordTempnamCandidate(n, scope, tempDirVars, seenKeys, &candidates)
			case "file_put_contents", "fopen", "copy", "touch":
				v.recordTempWriteCandidate(n, fn, tempDirVars, seenKeys, &candidates)
			case "rename":
				v.recordTempRename(n, renames)
			}
		case "member_call_expression", "nullsafe_member_call_expression":
			if nameNode := n.ChildByFieldName("name"); nameNode != nil && strings.EqualFold(v.getContent(nameNode), "rename") {
				v.recordTempRename(n, renames)
			}
		}
	})

	return candidates, renames
}

func (v *PHPVisitor) trackTempAssignment(n *sitter.Node, tempDirVars map[string]bool) {
	left, right := n.ChildByFieldName("left"), n.ChildByFieldName("right")
	if left == nil || right == nil || left.Kind() != "variable_name" {
		return
	}
	varName := v.getContent(left)
	if n.Kind() == "augmented_assignment_expression" {
		if hasChildOfKind(n, ".=") && v.isTempPathExpr(right, tempDirVars) {
			tempDirVars[varName] = true
		}
		return
	}
	if v.isTempPathExpr(right, tempDirVars) {
		tempDirVars[varName] = true
		return
	}
	if stmt := n.Parent(); stmt != nil && runsOnEveryPath(stmt) && !v.containsTempnamCall(right) {
		delete(tempDirVars, varName)
	}
}

func (v *PHPVisitor) recordTempnamCandidate(call, scope *sitter.Node, tempDirVars, seenKeys map[string]bool, candidates *[]tempFileCandidate) {
	if countArguments(call) == 0 {
		return
	}
	assignNode, key, varName := v.enclosingTempTarget(call, scope)
	if varName != "" {
		tempDirVars[varName] = true
	}
	if key != "" {
		if seenKeys[key] {
			return
		}
		seenKeys[key] = true
		*candidates = append(*candidates, tempFileCandidate{
			key: key, varName: varName, reportNode: assignNode, callNode: call, fnName: "tempnam",
		})
		return
	}
	*candidates = append(*candidates, tempFileCandidate{
		reportNode: call, callNode: call, fnName: "tempnam",
	})
}

func (v *PHPVisitor) recordTempWriteCandidate(call *sitter.Node, fn string, tempDirVars, seenKeys map[string]bool, candidates *[]tempFileCandidate) {
	pathArg, ok := v.writtenTempPathArg(call, fn)
	if !ok || pathArg == nil {
		return
	}
	for pathArg != nil && pathArg.Kind() == "parenthesized_expression" && pathArg.NamedChildCount() == 1 {
		pathArg = pathArg.NamedChild(0)
	}
	key, varName := "", ""
	if pathArg.Kind() == "assignment_expression" {
		left, right := pathArg.ChildByFieldName("left"), pathArg.ChildByFieldName("right")
		if left == nil || right == nil || left.Kind() != "variable_name" || !v.isTempPathExpr(right, tempDirVars) {
			return
		}
		varName = v.getContent(left)
		tempDirVars[varName] = true
		key = varName
	} else {
		if !v.isTempPathExpr(pathArg, tempDirVars) {
			return
		}
		switch {
		case pathArg.Kind() == "variable_name":
			varName = v.getContent(pathArg)
			key = varName
		case v.isDeterministicTempExpr(pathArg):
			key = "expr:" + compactCode(v.getContent(pathArg))
		}
	}
	if key != "" {
		if seenKeys[key] {
			return
		}
		seenKeys[key] = true
	}
	*candidates = append(*candidates, tempFileCandidate{
		key: key, varName: varName, reportNode: call, callNode: call, fnName: fn,
	})
}

func (v *PHPVisitor) recordTempRename(call *sitter.Node, renames map[string]string) {
	args := call.ChildByFieldName("arguments")
	if args == nil || hasVariadicPlaceholder(call) {
		return
	}
	from, okFrom := v.callArgument(args, 0, "from")
	to, okTo := v.callArgument(args, 1, "to")
	if !okFrom || !okTo || from == nil || to == nil {
		// Filesystem::rename(string $origin, string $target) uses $origin / $target
		from, okFrom = v.callArgument(args, 0, "origin")
		to, okTo = v.callArgument(args, 1, "target")
	}
	if okFrom && okTo && from != nil && to != nil && from.Kind() == "variable_name" && to.Kind() == "variable_name" {
		renames[v.getContent(from)] = v.getContent(to)
	}
}

// enclosingTempTarget walks up from a tempnam() call through @, parentheses, realpath(), and ?:
// or ?? fallbacks to see whether its result is stored in a local variable or $this property.
func (v *PHPVisitor) enclosingTempTarget(call, scope *sitter.Node) (*sitter.Node, string, string) {
	curr := call
	for p := curr.Parent(); p != nil && !sameNode(p, scope); curr, p = p, p.Parent() {
		if p.Kind() == "assignment_expression" {
			return v.assignmentTempTarget(p, curr)
		}
		nextParent, ok := v.unwrapTempResultParent(curr, p)
		if !ok {
			return nil, "", ""
		}
		p = nextParent
	}
	return nil, "", ""
}

func (v *PHPVisitor) unwrapTempResultParent(curr, p *sitter.Node) (*sitter.Node, bool) {
	switch p.Kind() {
	case "error_suppression_expression", "parenthesized_expression":
		return p, true
	case "argument":
		args := p.Parent()
		if args != nil && args.Parent() != nil && args.Parent().Kind() == "function_call_expression" && v.builtinName(args.Parent()) == "realpath" {
			return args.Parent(), true
		}
	case "conditional_expression":
		if p.ChildByFieldName("body") == nil && sameNode(p.ChildByFieldName("condition"), curr) {
			return p, true
		}
	case "binary_expression":
		op := p.ChildByFieldName("operator")
		if op != nil && (v.getContent(op) == "??" || v.getContent(op) == "?:") && sameNode(p.ChildByFieldName("left"), curr) {
			return p, true
		}
	}
	return nil, false
}

func (v *PHPVisitor) assignmentTempTarget(assign, rhs *sitter.Node) (*sitter.Node, string, string) {
	if !sameNode(assign.ChildByFieldName("right"), rhs) {
		return nil, "", ""
	}
	left := assign.ChildByFieldName("left")
	if left != nil && left.Kind() == "variable_name" {
		name := v.getContent(left)
		return assign, name, name
	}
	if prop, ok := v.isPropertyFetchOnThis(left); ok {
		return assign, "$this->" + prop, ""
	}
	return nil, "", ""
}

func (v *PHPVisitor) writtenTempPathArg(call *sitter.Node, fn string) (*sitter.Node, bool) {
	args := call.ChildByFieldName("arguments")
	if args == nil {
		return nil, false
	}
	switch fn {
	case "file_put_contents", "touch":
		return v.callArgument(args, 0, "filename")
	case "copy":
		return v.callArgument(args, 1, "to")
	case "fopen":
		mode, ok := v.callArgument(args, 1, "mode")
		if !ok || !v.isFopenWriteMode(mode) {
			return nil, false
		}
		return v.callArgument(args, 0, "filename")
	}
	return nil, false
}

// isFopenWriteMode reports fopen() modes that create or truncate/write a file ('w', 'a', 'x', 'c').
// Read modes ('r', 'rb', 'r+') and dynamic mode variables return false to avoid false positives.
func (v *PHPVisitor) isFopenWriteMode(mode *sitter.Node) bool {
	if mode == nil || !isLiteral(mode) {
		return false
	}
	raw := strings.ToLower(strings.TrimSpace(unquote(v.getContent(mode))))
	if raw == "" {
		return false
	}
	switch raw[0] {
	case 'w', 'a', 'x', 'c':
		return true
	}
	return false
}

// isTempPathExpr reports whether an expression builds a path rooted in sys_get_temp_dir() or in a
// local variable already holding such a path.
func (v *PHPVisitor) isTempPathExpr(n *sitter.Node, tempDirVars map[string]bool) bool {
	if n == nil {
		return false
	}
	switch n.Kind() {
	case "parenthesized_expression", "argument", "array_element_initializer", "array_creation_expression":
		return v.anyNamedChildIsTempPath(n, tempDirVars)
	case "variable_name":
		return tempDirVars[v.getContent(n)]
	case "encapsed_string":
		return len(tempDirVars) > 0 && v.mentionsLocal(n, tempDirVars)
	case "binary_expression":
		return v.isBinaryTempPathExpr(n, tempDirVars)
	case "conditional_expression":
		return v.isConditionalTempPathExpr(n, tempDirVars)
	case "function_call_expression":
		return v.isTempPathCall(n, tempDirVars)
	}
	return false
}

func (v *PHPVisitor) anyNamedChildIsTempPath(n *sitter.Node, tempDirVars map[string]bool) bool {
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if v.isTempPathExpr(n.NamedChild(i), tempDirVars) {
			return true
		}
	}
	return false
}

func (v *PHPVisitor) isBinaryTempPathExpr(n *sitter.Node, tempDirVars map[string]bool) bool {
	op := n.ChildByFieldName("operator")
	if op == nil {
		return false
	}
	switch v.getContent(op) {
	case ".", "??", "?:":
		return v.isTempPathExpr(n.ChildByFieldName("left"), tempDirVars) || v.isTempPathExpr(n.ChildByFieldName("right"), tempDirVars)
	}
	return false
}

func (v *PHPVisitor) isConditionalTempPathExpr(n *sitter.Node, tempDirVars map[string]bool) bool {
	if n.ChildByFieldName("body") == nil && v.isTempPathExpr(n.ChildByFieldName("condition"), tempDirVars) {
		return true
	}
	return v.isTempPathExpr(n.ChildByFieldName("body"), tempDirVars) || v.isTempPathExpr(n.ChildByFieldName("alternative"), tempDirVars)
}

func (v *PHPVisitor) isTempPathCall(n *sitter.Node, tempDirVars map[string]bool) bool {
	if hasVariadicPlaceholder(n) {
		return false
	}
	fn := v.builtinName(n)
	if fn == "sys_get_temp_dir" {
		return true
	}
	return tempPathBuilders[fn] && anyArgument(n, func(arg *sitter.Node) bool { return v.isTempPathExpr(arg, tempDirVars) })
}

func (v *PHPVisitor) containsTempnamCall(n *sitter.Node) bool {
	found := false
	walkSameScope(n, func(c *sitter.Node) {
		if c.Kind() == "function_call_expression" && !hasVariadicPlaceholder(c) && v.builtinName(c) == "tempnam" {
			found = true
		}
	})
	return found
}

// isDeterministicTempExpr reports an inline sys_get_temp_dir() path expression that contains no
// non-deterministic call (uniqid(), random_bytes(), time()...) so an identical expression in
// finally refers to the same file.
func (v *PHPVisitor) isDeterministicTempExpr(n *sitter.Node) bool {
	deterministic := true
	walkSameScope(n, func(c *sitter.Node) {
		switch c.Kind() {
		case "function_call_expression":
			if v.builtinName(c) != "sys_get_temp_dir" {
				deterministic = false
			}
		case "member_call_expression", "nullsafe_member_call_expression", "scoped_call_expression", "object_creation_expression":
			deterministic = false
		}
	})
	return deterministic
}

func (v *PHPVisitor) isTempFileCleaned(body *sitter.Node, cand tempFileCandidate, renames map[string]string) bool {
	if v.cleanedInFinally(body, cand) || v.deletedAfterSendBeforeReturn(body, cand) {
		return true
	}
	if cand.varName != "" {
		if target := renames[cand.varName]; target != "" && target != cand.varName {
			renamed := tempFileCandidate{key: target, varName: target, callNode: cand.callNode}
			return v.cleanedInFinally(body, renamed) || v.deletedAfterSendBeforeReturn(body, renamed)
		}
	}
	return false
}

// cleanedInFinally reports whether a finally block in the method (or in a returned
// StreamedResponse callback capturing the path) deletes the temporary file via unlink() or
// Filesystem::remove() / File::delete().
func (v *PHPVisitor) cleanedInFinally(body *sitter.Node, cand tempFileCandidate) bool {
	if cand.key == "" {
		return false
	}
	cleaned := false
	walkSameScope(body, func(n *sitter.Node) {
		if cleaned {
			return
		}
		if n.Kind() == "finally_clause" && cand.callNode.EndByte() <= n.StartByte() && v.finallyDeletesTarget(n, cand) {
			cleaned = true
		}
		if n.Kind() == "return_statement" && n.StartByte() >= cand.callNode.StartByte() && v.streamedClosureCleansInFinally(n, cand) {
			cleaned = true
		}
	})
	return cleaned
}

func (v *PHPVisitor) streamedClosureCleansInFinally(ret *sitter.Node, cand tempFileCandidate) bool {
	if cand.varName == "" {
		return false
	}
	cleaned := false
	var scan func(*sitter.Node)
	scan = func(n *sitter.Node) {
		if n == nil || cleaned {
			return
		}
		if n.Kind() == "anonymous_function" && v.closureCapturesVar(n, cand.varName) {
			if fnBody := n.ChildByFieldName("body"); fnBody != nil {
				walkSameScope(fnBody, func(c *sitter.Node) {
					if c.Kind() == "finally_clause" && v.finallyDeletesTarget(c, cand) {
						cleaned = true
					}
				})
			}
			return
		}
		for i := uint(0); i < n.ChildCount(); i++ {
			scan(n.Child(i))
		}
	}
	scan(ret)
	return cleaned
}

func (v *PHPVisitor) closureCapturesVar(fn *sitter.Node, varName string) bool {
	for i := uint(0); i < fn.NamedChildCount(); i++ {
		clause := fn.NamedChild(i)
		if clause.Kind() != "anonymous_function_use_clause" {
			continue
		}
		if v.mentionsLocal(clause, map[string]bool{varName: true}) {
			return true
		}
	}
	return false
}

func (v *PHPVisitor) finallyDeletesTarget(fin *sitter.Node, cand tempFileCandidate) bool {
	deleted := false
	walkSameScope(fin, func(n *sitter.Node) {
		if deleted {
			return
		}
		switch n.Kind() {
		case "function_call_expression":
			if hasVariadicPlaceholder(n) {
				return
			}
			if v.builtinName(n) == "unlink" && v.callArgsMatchTarget(n, cand) {
				deleted = true
			}
		case "member_call_expression", "nullsafe_member_call_expression":
			if name := n.ChildByFieldName("name"); name != nil {
				m := strings.ToLower(v.getContent(name))
				if (m == "remove" || m == "delete") && !hasVariadicPlaceholder(n) && v.callArgsMatchTarget(n, cand) {
					deleted = true
				}
			}
		case "scoped_call_expression":
			if name := n.ChildByFieldName("name"); name != nil {
				m := strings.ToLower(v.getContent(name))
				if (m == "delete" || m == "remove") && !hasVariadicPlaceholder(n) && v.callArgsMatchTarget(n, cand) {
					deleted = true
				}
			}
		}
	})
	return deleted
}

func (v *PHPVisitor) callArgsMatchTarget(call *sitter.Node, cand tempFileCandidate) bool {
	args := call.ChildByFieldName("arguments")
	if args == nil {
		return false
	}
	for i := uint(0); i < args.NamedChildCount(); i++ {
		val := lastNamedChild(args.NamedChild(i))
		if v.matchesTempTarget(val, cand) {
			return true
		}
		if val != nil && val.Kind() == "array_creation_expression" {
			for j := uint(0); j < val.NamedChildCount(); j++ {
				elem := val.NamedChild(j)
				if v.matchesTempTarget(lastNamedChild(elem), cand) {
					return true
				}
			}
		}
	}
	return false
}

func (v *PHPVisitor) matchesTempTarget(expr *sitter.Node, cand tempFileCandidate) bool {
	for expr != nil && expr.Kind() == "parenthesized_expression" && expr.NamedChildCount() == 1 {
		expr = expr.NamedChild(0)
	}
	if expr == nil {
		return false
	}
	if cand.key == "" {
		return sameNode(expr, cand.callNode)
	}
	if cand.varName != "" {
		return expr.Kind() == "variable_name" && v.getContent(expr) == cand.varName
	}
	if prop, ok := strings.CutPrefix(cand.key, "$this->"); ok {
		p, isProp := v.isPropertyFetchOnThis(expr)
		return isProp && p == prop
	}
	if raw, ok := strings.CutPrefix(cand.key, "expr:"); ok {
		return v.isDeterministicTempExpr(expr) && compactCode(v.getContent(expr)) == raw
	}
	return false
}

// deletedAfterSendBeforeReturn reports whether cand is wrapped in BinaryFileResponse (or
// $this->file() / response()->download()) with ->deleteFileAfterSend(true) called on that
// response before returning.
func (v *PHPVisitor) deletedAfterSendBeforeReturn(body *sitter.Node, cand tempFileCandidate) bool {
	respVars := v.collectResponseVars(body, cand)
	exempt := false
	walkSameScope(body, func(n *sitter.Node) {
		if exempt || n.Kind() != "return_statement" || n.NamedChildCount() == 0 {
			return
		}
		if n.StartByte() < cand.callNode.StartByte() && cand.callNode.EndByte() > n.EndByte() {
			return
		}
		retExpr := lastNamedChild(n)
		root, chainDelete, hasChainDelete := v.unwrapResponseChain(retExpr)
		if v.isFileResponseFor(root, cand) {
			if hasChainDelete && chainDelete {
				exempt = true
			}
			return
		}
		if root != nil && root.Kind() == "variable_name" {
			st, ok := respVars[v.getContent(root)]
			if !ok || !st.wrapsTarget || st.assignedEnd > n.StartByte() {
				return
			}
			finalDelete := st.deleteAfterSend && st.deletedEnd <= n.StartByte()
			if hasChainDelete {
				finalDelete = chainDelete
			}
			if finalDelete {
				exempt = true
			}
		}
	})
	return exempt
}

func (v *PHPVisitor) collectResponseVars(body *sitter.Node, cand tempFileCandidate) map[string]respVarState {
	vars := make(map[string]respVarState)
	walkSameScope(body, func(n *sitter.Node) {
		switch n.Kind() {
		case "assignment_expression":
			left, right := n.ChildByFieldName("left"), n.ChildByFieldName("right")
			if left == nil || right == nil || left.Kind() != "variable_name" {
				return
			}
			varName := v.getContent(left)
			root, chainDelete, hasChainDelete := v.unwrapResponseChain(right)
			switch {
			case v.isFileResponseFor(root, cand):
				st := respVarState{wrapsTarget: true, assignedEnd: n.EndByte()}
				if hasChainDelete {
					st.deleteAfterSend, st.deletedEnd = chainDelete, n.EndByte()
				}
				vars[varName] = st
			case root != nil && root.Kind() == "variable_name" && vars[v.getContent(root)].wrapsTarget:
				st := vars[v.getContent(root)]
				if hasChainDelete {
					st.deleteAfterSend, st.deletedEnd = chainDelete, n.EndByte()
				}
				vars[varName] = st
			}
		case "member_call_expression":
			if isChainedReceiver(n) || inReturnOrAssignRHS(n) {
				return
			}
			root, chainDelete, hasChainDelete := v.unwrapResponseChain(n)
			if root != nil && root.Kind() == "variable_name" && hasChainDelete {
				if st, ok := vars[v.getContent(root)]; ok && st.wrapsTarget {
					st.deleteAfterSend, st.deletedEnd = chainDelete, n.EndByte()
					vars[v.getContent(root)] = st
				}
			}
		}
	})
	return vars
}

func isChainedReceiver(n *sitter.Node) bool {
	p := n.Parent()
	for p != nil && p.Kind() == "parenthesized_expression" {
		n, p = p, p.Parent()
	}
	return p != nil && p.Kind() == "member_call_expression" && sameNode(p.ChildByFieldName("object"), n)
}

func inReturnOrAssignRHS(n *sitter.Node) bool {
	for p := n.Parent(); p != nil; n, p = p, p.Parent() {
		switch p.Kind() {
		case "parenthesized_expression":
			continue
		case "return_statement":
			return true
		case "assignment_expression":
			return sameNode(p.ChildByFieldName("right"), n)
		default:
			return false
		}
	}
	return false
}

// unwrapResponseChain peels fluent method calls down to the response root (new BinaryFileResponse,
// $this->file(), response()->download(), or $response) and reports the effective deleteFileAfterSend
// setting across the chain.
func (v *PHPVisitor) unwrapResponseChain(expr *sitter.Node) (root *sitter.Node, deleteAfterSend, hasDeleteCall bool) {
	var calls []*sitter.Node
	curr := expr
	for curr != nil {
		for curr != nil && curr.Kind() == "parenthesized_expression" && curr.NamedChildCount() == 1 {
			curr = curr.NamedChild(0)
		}
		if curr == nil || v.isFileResponseRoot(curr) || curr.Kind() != "member_call_expression" {
			break
		}
		calls = append(calls, curr)
		curr = curr.ChildByFieldName("object")
	}
	for i := len(calls) - 1; i >= 0; i-- {
		name := calls[i].ChildByFieldName("name")
		if name != nil && strings.EqualFold(v.getContent(name), "deleteFileAfterSend") {
			hasDeleteCall = true
			deleteAfterSend = v.isDeleteAfterSendTrue(calls[i])
		}
	}
	return curr, deleteAfterSend, hasDeleteCall
}

func (v *PHPVisitor) isFileResponseRoot(n *sitter.Node) bool {
	if n == nil {
		return false
	}
	switch n.Kind() {
	case "object_creation_expression":
		class, _ := v.constructedClass(n)
		return hasShortClassName(class, "BinaryFileResponse")
	case "member_call_expression":
		obj, name := n.ChildByFieldName("object"), n.ChildByFieldName("name")
		if obj == nil || name == nil {
			return false
		}
		m := strings.ToLower(v.getContent(name))
		if isThisVariable(v, obj) && m == "file" {
			return true
		}
		return obj.Kind() == "function_call_expression" && v.builtinName(obj) == "response" && (m == "download" || m == "file")
	case "scoped_call_expression":
		scope, name := n.ChildByFieldName("scope"), n.ChildByFieldName("name")
		if scope == nil || name == nil {
			return false
		}
		m := strings.ToLower(v.getContent(name))
		return hasShortClassName(v.getContent(scope), "Response") && (m == "download" || m == "file")
	}
	return false
}

func (v *PHPVisitor) isFileResponseFor(root *sitter.Node, cand tempFileCandidate) bool {
	if !v.isFileResponseRoot(root) {
		return false
	}
	args := callArgumentsNode(root)
	if args == nil {
		return false
	}
	fileArg, ok := v.callArgument(args, 0, "file")
	if !ok || fileArg == nil {
		return false
	}
	for fileArg != nil && fileArg.Kind() == "parenthesized_expression" && fileArg.NamedChildCount() == 1 {
		fileArg = fileArg.NamedChild(0)
	}
	if v.matchesTempTarget(fileArg, cand) {
		return true
	}
	// new BinaryFileResponse(new File($path)) / new BinaryFileResponse(new \SplFileInfo($path))
	if fileArg != nil && fileArg.Kind() == "object_creation_expression" {
		class, innerArgs := v.constructedClass(fileArg)
		if innerArgs != nil && (hasShortClassName(class, "File") || hasShortClassName(class, "SplFileInfo")) {
			innerPath, ok := v.callArgument(innerArgs, 0, "path")
			if !ok || innerPath == nil {
				innerPath, ok = v.callArgument(innerArgs, 0, "filename")
			}
			return ok && v.matchesTempTarget(innerPath, cand)
		}
	}
	return false
}

func callArgumentsNode(n *sitter.Node) *sitter.Node {
	if n == nil {
		return nil
	}
	if args := n.ChildByFieldName("arguments"); args != nil {
		return args
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if c := n.NamedChild(i); c.Kind() == "arguments" {
			return c
		}
	}
	return nil
}

func hasShortClassName(name, want string) bool {
	trimmed := strings.TrimPrefix(name, "\\")
	if idx := strings.LastIndex(trimmed, "\\"); idx >= 0 {
		trimmed = trimmed[idx+1:]
	}
	return strings.EqualFold(trimmed, want)
}

func (v *PHPVisitor) isDeleteAfterSendTrue(call *sitter.Node) bool {
	args := call.ChildByFieldName("arguments")
	if args == nil || hasVariadicPlaceholder(call) {
		return false
	}
	if args.NamedChildCount() == 0 {
		return true
	}
	arg, ok := v.callArgument(args, 0, "shouldDelete")
	return ok && arg != nil && arg.Kind() == "boolean" && strings.EqualFold(v.getContent(arg), "true")
}

func (v *PHPVisitor) reportTempFileCandidate(cand tempFileCandidate) {
	if !sameNode(cand.reportNode, cand.callNode) && v.isIgnoredLine(cand.callNode) {
		return
	}
	if stmt := enclosingStatement(cand.reportNode); stmt != nil && v.isIgnoredLine(stmt) {
		return
	}
	var msg string
	switch {
	case cand.fnName == "tempnam" && cand.varName != "":
		msg = fmt.Sprintf("Temporary file created with 'tempnam' (%s) is not guaranteed to be deleted after the request.", cand.varName)
	case cand.fnName == "tempnam":
		msg = "Temporary file created with 'tempnam' is not guaranteed to be deleted after the request."
	case cand.varName != "":
		msg = fmt.Sprintf("Temporary file written via '%s' (%s) under sys_get_temp_dir() is not guaranteed to be deleted after the request.", cand.fnName, cand.varName)
	default:
		msg = fmt.Sprintf("Temporary file written via '%s' under sys_get_temp_dir() is not guaranteed to be deleted after the request.", cand.fnName)
	}
	v.addFinding(cand.reportNode, symbol.RuleTempFileLeak, msg, v.hint("temp_file_leak", defaultTempFileHint), "WARNING")
}

func enclosingStatement(n *sitter.Node) *sitter.Node {
	for p := n.Parent(); p != nil; p = p.Parent() {
		switch p.Kind() {
		case "expression_statement", "return_statement":
			return p
		case "compound_statement", "method_declaration", "function_definition", "anonymous_function", "arrow_function":
			return nil
		}
	}
	return nil
}
