package analyzer

import (
	"slices"
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

// silentFunctions neither throw nor raise a warning. Once set_error_handler() ran, a warning calls the
// new handler, which may throw: the other quiet functions (fclose(), unlink()) are not quiet anymore.
var silentFunctions = map[string]bool{
	"set_error_handler": true, "restore_error_handler": true, "error_clear_last": true, "error_get_last": true,
	"gc_enabled": true, "gc_enable": true, "gc_disable": true, "microtime": true, "hrtime": true, "time": true,
}

// scanErrorHandlerRestores finds the set_error_handler() calls that a restore_error_handler() of a
// finally block undoes on every path. The handlers are a stack: each call needs its own restore, and a
// restore too many would remove the handler of the framework.
func (v *PHPVisitor) scanErrorHandlerRestores(body *sitter.Node, sr *saveRestore) {
	var sets, restores []*sitter.Node
	walkSameScope(body, func(n *sitter.Node) {
		if v.isErrorHandlerRestore(n) {
			restores = append(restores, n)
		} else if n.Kind() == "function_call_expression" && v.builtinName(n) == "set_error_handler" && !hasVariadicPlaceholder(n) && enclosingFinally(n, sr.method) == nil {
			sets = append(sets, n)
		}
	})
	if len(sets) == 0 || len(sets) > maxProcessStateCalls || len(restores) > maxProcessStateCalls {
		return
	}

	restoredBy := make([]*sitter.Node, len(sets)) // the finally block that restores each handler
	paired := map[uint]bool{}
	walkFinallyRestores(body, v.isErrorHandlerRestore, func(w, fin, tryStmt *sitter.Node) {
		if !v.restoreRunsWhenNeeded(w, fin, nil, false) || !v.isSilent(fin, fin.StartByte(), w.StartByte()) {
			return
		}
		for i := len(sets) - 1; i >= 0; i-- {
			if restoredBy[i] == nil && sets[i].EndByte() <= fin.StartByte() && v.setForTry(sr.method, sets[i], tryStmt) {
				restoredBy[i] = fin
				paired[w.StartByte()] = true
				return
			}
		}
	})
	for i, set := range sets {
		fin := restoredBy[i]
		if fin != nil && !slices.ContainsFunc(restores, func(r *sitter.Node) bool {
			return !paired[r.StartByte()] && r.StartByte() >= set.EndByte() && r.StartByte() < fin.EndByte()
		}) {
			sr.exemptCalls[set.StartByte()] = true
		}
	}
}

func (v *PHPVisitor) isErrorHandlerRestore(n *sitter.Node) bool {
	return n.Kind() == "function_call_expression" && v.builtinName(n) == "restore_error_handler" && !hasVariadicPlaceholder(n)
}

// setForTry reports a handler set right before a try, or by its first statement, with nothing in
// between that could throw or call the handler.
func (v *PHPVisitor) setForTry(method, set, tryStmt *sitter.Node) bool {
	stmt := set
	if p := set.Parent(); p != nil && p.Kind() == "assignment_expression" {
		stmt = p // $previous = set_error_handler(...)
	}
	// In the try, an argument that throws would run the restore before the handler is set
	return (isFirstStatementOfTry(stmt, tryStmt) && v.isSilent(set, set.StartByte()+1, set.EndByte())) ||
		(v.beforeTryOnSamePath(method, set, tryStmt) && v.isSilent(method, set.EndByte(), tryStmt.StartByte()))
}

// isSilent reports whether nothing that starts between two offsets of n can throw or raise a warning.
func (v *PHPVisitor) isSilent(n *sitter.Node, from, to uint) bool {
	silent := true
	walkSameScope(n, func(c *sitter.Node) {
		if silent && c.StartByte() >= from && c.StartByte() < to {
			silent = v.isSilentNode(c)
		}
	})
	return silent
}

func (v *PHPVisitor) isSilentNode(n *sitter.Node) bool {
	switch n.Kind() {
	case "function_call_expression":
		return silentFunctions[v.builtinName(n)] || hasVariadicPlaceholder(n)
	case "member_call_expression", "scoped_call_expression":
		if hasVariadicPlaceholder(n) {
			return true // $this->handleError(...) only creates a callable
		}
	case "member_access_expression":
		return v.isThisProperty(n)
	case "binary_expression":
		// The other operators convert their operands: an array gives a warning or an error
		op := n.ChildByFieldName("operator")
		return op != nil && slices.Contains([]string{"===", "!==", "&&", "||", "and", "or", "??"}, strings.ToLower(v.getContent(op)))
	case "subscript_expression":
		return isDefaultedRead(n)
	case "nullsafe_member_access_expression", "scoped_property_access_expression", "list_literal",
		"foreach_statement", "echo_statement", "print_intrinsic", "cast_expression", "augmented_assignment_expression",
		"update_expression", "match_expression":
		return false
	case "unary_op_expression":
		return strings.HasPrefix(v.getContent(n), "!")
	case "encapsed_string", "heredoc":
		return isLiteral(n)
	}
	return v.isQuietNode(n)
}

// isDefaultedRead reports an array entry read before ??, which raises no warning: $options['key'] ?? null.
func isDefaultedRead(n *sitter.Node) bool {
	p := n.Parent()
	for p != nil && p.Kind() == "subscript_expression" && sameNode(p.NamedChild(0), n) {
		n, p = p, p.Parent()
	}
	if p == nil || p.Kind() != "binary_expression" || !sameNode(p.ChildByFieldName("left"), n) {
		return false
	}
	op := p.ChildByFieldName("operator")
	return op != nil && op.Kind() == "??"
}

// scanIniRestores finds the settings changed by ini_set() that a finally block sets back to the value
// ini_set() returned, or that ini_get() read before.
func (v *PHPVisitor) scanIniRestores(body *sitter.Node, sr *saveRestore) {
	var saves []localCallSave
	var calls []*sitter.Node
	walkSameScope(body, func(n *sitter.Node) {
		switch n.Kind() {
		case "assignment_expression":
			left, right := n.ChildByFieldName("left"), unwrapExpr(n.ChildByFieldName("right"))
			if left == nil || left.Kind() != "variable_name" {
				return
			}
			setting, _ := v.iniSetCall(right)
			if setting == "" {
				setting = v.iniGetCall(right)
			}
			if setting != "" {
				saves = append(saves, localCallSave{local: v.getContent(left), target: setting, assign: n, call: right, end: n.EndByte()})
			}
		case "function_call_expression":
			if setting, _ := v.iniSetCall(n); setting != "" {
				calls = append(calls, n)
			}
		}
	})
	if len(saves) == 0 || len(calls) > maxProcessStateCalls || len(saves) > maxProcessStateCalls {
		return
	}
	isRestore := func(w *sitter.Node) bool { setting, _ := v.iniSetCall(w); return setting != "" }
	walkFinallyRestores(body, isRestore, func(w, fin, tryStmt *sitter.Node) {
		v.checkIniRestore(w, fin, tryStmt, saves, calls, sr)
	})
}

func (v *PHPVisitor) checkIniRestore(w, fin, tryStmt *sitter.Node, saves []localCallSave, calls []*sitter.Node, sr *saveRestore) {
	setting, value := v.iniSetCall(w)
	// Any other cast may change the setting: (bool) '14' gives '1'
	if kind := value.ChildByFieldName("type"); value.Kind() == "cast_expression" && kind != nil && strings.EqualFold(v.getContent(kind), "string") {
		value = unwrapExpr(value.ChildByFieldName("value"))
	}
	if value == nil || value.Kind() != "variable_name" || !v.iniRestoreIsReached(sr.method, w, fin, v.getContent(value)) {
		return
	}
	save, ok := lastCallSaveBefore(saves, v.getContent(value), setting, w.StartByte())
	if !ok || lastWriteBefore(sr.assigns[save.local], w.StartByte()) != save.end {
		return
	}
	// ini_get() changes nothing: what runs between it and the try may throw
	reads := v.iniGetCall(save.call) != "" && v.beforeTryOnSamePath(sr.method, save.assign, tryStmt)
	if !reads && !v.anchoredToTry(sr.method, save.assign, tryStmt) {
		return
	}
	sr.exemptCalls[w.StartByte()] = true
	sr.exemptCalls[save.call.StartByte()] = true
	if check := enclosingIf(w); check != nil && check.StartByte() >= fin.StartByte() && v.iniGetCall(save.call) == "" {
		// if (false !== $previous) restores nothing when the call that saved it failed, even if a later one worked
		return
	}
	v.exemptIniCalls(setting, save.call, fin, tryStmt, calls, sr)
}

// exemptIniCalls accepts the changes of a setting between the call that saved it and its restore.
func (v *PHPVisitor) exemptIniCalls(setting string, saved, fin, tryStmt *sitter.Node, calls []*sitter.Node, sr *saveRestore) {
	for _, c := range calls {
		if target, _ := v.iniSetCall(c); target != setting || c.StartByte() < saved.StartByte() || c.EndByte() > fin.StartByte() || enclosingFinally(c, sr.method) != nil {
			continue
		}
		if inTryBeforeFinally(c, tryStmt, fin) || v.changedBeforeTry(sr.method, c, tryStmt) {
			sr.exemptCalls[c.StartByte()] = true
		}
	}
}

// iniRestoreIsReached is restoreIsReached for a restore that may also be under if (false !== $previous):
// ini_set() returns false when it changed nothing.
func (v *PHPVisitor) iniRestoreIsReached(method, restore, fin *sitter.Node, saved string) bool {
	check := enclosingIf(restore)
	if check == nil || check.StartByte() < fin.StartByte() {
		return v.restoreIsReached(method, restore, fin)
	}
	body := check.ChildByFieldName("body")
	cond := unwrapExpr(check.ChildByFieldName("condition"))
	if body == nil || cond == nil || restore.StartByte() < body.StartByte() || restore.EndByte() > body.EndByte() {
		return false
	}
	left, right, _ := strings.Cut(compactCode(v.getContent(cond)), "!==")
	if (left != saved || !strings.EqualFold(right, "false")) && (right != saved || !strings.EqualFold(left, "false")) {
		return false
	}
	return v.restoreIsReached(method, check, fin) && v.restoreIsReached(method, restore, body)
}

// iniSetCall returns the setting an ini_set() call names and the value it gives it, or "" for any
// other call and for a setting that is not a plain string.
func (v *PHPVisitor) iniSetCall(n *sitter.Node) (string, *sitter.Node) {
	args := v.positionalArgs(n, "ini_set", 2)
	if args == nil {
		return "", nil
	}
	return v.iniSetting(args[0]), args[1]
}

func (v *PHPVisitor) iniGetCall(n *sitter.Node) string {
	args := v.positionalArgs(n, "ini_get", 1)
	if args == nil {
		return ""
	}
	return v.iniSetting(args[0])
}

func (v *PHPVisitor) iniSetting(n *sitter.Node) string {
	if n.Kind() != "string" && (n.Kind() != "encapsed_string" || strings.Contains(v.getContent(n), "$")) {
		return ""
	}
	return unquote(v.getContent(n))
}

// positionalArgs returns the values passed to a call of a PHP function, or nil when n is not that
// call with that many plain arguments.
func (v *PHPVisitor) positionalArgs(n *sitter.Node, function string, count int) []*sitter.Node {
	if n == nil || n.Kind() != "function_call_expression" || v.builtinName(n) != function || countArguments(n) != count {
		return nil
	}
	list := n.ChildByFieldName("arguments")
	var values []*sitter.Node
	for i := uint(0); i < list.NamedChildCount(); i++ {
		arg := list.NamedChild(i)
		if arg.Kind() == "comment" {
			continue
		}
		value := unwrapExpr(lastNamedChild(arg))
		if arg.Kind() != "argument" || arg.ChildByFieldName("name") != nil || value == nil || value.Kind() == "variadic_unpacking" {
			return nil
		}
		values = append(values, value)
	}
	if len(values) != count {
		return nil
	}
	return values
}
