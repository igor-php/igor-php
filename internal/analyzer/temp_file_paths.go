package analyzer

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

// maxTempFilesPerMethod bounds the paths followed in one method: each one reads the method again.
const maxTempFilesPerMethod = 50

// quietFileFunctions do not throw on their own (they return false and raise a warning): an unlink()
// after them is reached.
var quietFileFunctions = map[string]bool{
	"tempnam": true, "sys_get_temp_dir": true, "file_put_contents": true, "file_get_contents": true,
	"file": true, "fopen": true, "fwrite": true, "fputs": true, "fputcsv": true, "fgetcsv": true, "fgets": true,
	"fread": true, "fclose": true, "feof": true, "rewind": true, "fseek": true, "ftell": true, "fflush": true,
	"ftruncate": true, "stream_get_contents": true, "stream_copy_to_stream": true, "readfile": true, "fpassthru": true,
	"copy": true, "rename": true, "unlink": true, "touch": true, "chmod": true, "is_file": true, "is_readable": true,
	"file_exists": true, "filesize": true, "filemtime": true, "clearstatcache": true, "realpath": true,
	"basename": true, "dirname": true, "pathinfo": true, "sha1_file": true, "md5_file": true,
	"mime_content_type": true, "getimagesize": true, "exec": true, "shell_exec": true, "passthru": true, "system": true,
	"escapeshellarg": true, "escapeshellcmd": true, "strlen": true, "trim": true, "rtrim": true, "ltrim": true,
	"substr": true, "implode": true, "explode": true, "count": true, "is_string": true, "uniqid": true, "is_resource": true,
	"imagepng": true, "imagejpeg": true, "imagegif": true, "imagewebp": true, "imagedestroy": true,
	"libxml_get_errors": true, "libxml_clear_errors": true, "error_get_last": true,
}

// tempFileState is what a path through the method knows of a temporary file.
type tempFileState struct {
	reachable bool
	alive     bool // the file may exist
	risky     bool // something that may throw ran since the file was created, outside a try that deletes it
	target    tempFileCandidate
	// responses are the locals holding a response that serves the file: true when it deletes the
	// file once it is sent
	responses map[string]bool
	// lists are the locals holding the path in an array on this path
	lists map[string]bool
	// created is true once the file was created, replaced once its local holds something else
	created, replaced bool
}

// tempFileRun follows a temporary file through the statements of a method.
type tempFileRun struct {
	v *PHPVisitor
	// creations are the start and end of the calls that create a file at this path, in order
	creations [][2]uint
	// lists are the locals holding the path in an array ($paths[] = $path)
	lists map[string]bool
	// private is true when only the class itself receives what the method returns
	private bool
	// catching is the number of enclosing try blocks with a catch, which an exception reaches first
	catching int
	// covered is the number of enclosing try blocks whose finally deletes the file
	covered int
	leaked  bool
	// unlinkedLate is set by an unlink() that an exception skips, guaranteed by a cleanup none skips
	unlinkedLate, guaranteed bool
	jumps                    []*tempFileState
}

// isTempFileCleaned reports whether every way out of the method, once the file exists, deletes it,
// moves it to its destination, or hands it over.
func (v *PHPVisitor) isTempFileCleaned(scope, body *sitter.Node, cand tempFileCandidate, creations []*sitter.Node) bool {
	run := &tempFileRun{v: v, private: v.isNonPublicMethod(scope)}
	for _, creation := range creations {
		run.creations = append(run.creations, [2]uint{creation.StartByte(), creation.EndByte()})
	}
	slices.SortFunc(run.creations, func(a, b [2]uint) int { return cmp.Compare(a[0], b[0]) })
	run.lists = v.listsHolding(body, cand)
	run.exit(run.block(body, tempFileState{reachable: true, target: cand}))
	return !run.leaked && (!run.unlinkedLate || run.guaranteed)
}

// listsHolding returns the locals of the method that receive the path as an entry.
func (v *PHPVisitor) listsHolding(body *sitter.Node, cand tempFileCandidate) map[string]bool {
	lists := map[string]bool{}
	if cand.isList() {
		lists[cand.key] = true
	}
	walkSameScope(body, func(n *sitter.Node) {
		if n.Kind() != "assignment_expression" {
			return
		}
		left := unwrapped(n.ChildByFieldName("left"))
		if left != nil && left.Kind() == "subscript_expression" && left.NamedChild(0).Kind() == "variable_name" &&
			cand.key != "" && v.matchesTempTarget(n.ChildByFieldName("right"), cand) {
			lists[v.getContent(left.NamedChild(0))] = true
		}
	})
	return lists
}

func (v *PHPVisitor) isNonPublicMethod(scope *sitter.Node) bool {
	for i := uint(0); i < scope.NamedChildCount(); i++ {
		if c := scope.NamedChild(i); c.Kind() == "visibility_modifier" {
			return !strings.EqualFold(v.getContent(c), "public")
		}
	}
	return false
}

func (r *tempFileRun) exit(st tempFileState) {
	if st.reachable && st.alive && r.covered == 0 {
		r.leaked = true
	}
}

func mergeTempFile(a, b tempFileState) tempFileState {
	if !a.reachable {
		return b
	}
	if !b.reachable {
		return a
	}
	out := a
	if b.alive && !a.alive {
		out.target = b.target
	}
	out.alive = a.alive || b.alive
	out.risky = a.risky || b.risky
	out.created = a.created || b.created
	out.replaced = a.replaced && b.replaced
	switch {
	case a.alive && b.alive:
		out.lists = map[string]bool{}
		for name := range a.lists {
			if b.lists[name] {
				out.lists[name] = true
			}
		}
	case b.alive:
		out.lists = b.lists
	}
	out.responses = map[string]bool{}
	for name, deletes := range a.responses {
		other, both := b.responses[name]
		out.responses[name] = deletes && (!both || other)
	}
	for name, deletes := range b.responses {
		if _, both := a.responses[name]; !both {
			out.responses[name] = deletes
		}
	}
	return out
}

func (r *tempFileRun) block(n *sitter.Node, st tempFileState) tempFileState {
	if n == nil {
		return st
	}
	switch n.Kind() {
	case "compound_statement", "colon_block":
		for _, stmt := range tempFileChildren(n) {
			if !st.reachable {
				return st
			}
			st = r.statement(stmt, st)
		}
		return st
	}
	return r.statement(n, st)
}

func tempFileChildren(n *sitter.Node) []*sitter.Node {
	var out []*sitter.Node
	cursor := n.Walk()
	defer cursor.Close()
	for _, c := range n.NamedChildren(cursor) {
		if c.Kind() != "comment" {
			out = append(out, &c)
		}
	}
	return out
}

func (r *tempFileRun) statement(n *sitter.Node, st tempFileState) tempFileState {
	switch n.Kind() {
	case "compound_statement", "colon_block":
		return r.block(n, st)
	case "if_statement":
		return r.ifStatement(n, st)
	case "try_statement":
		return r.tryStatement(n, st)
	case "switch_statement":
		return r.switchStatement(n, st)
	case "while_statement", "do_statement", "for_statement", "foreach_statement":
		return r.loop(n, st)
	case "break_statement", "continue_statement":
		if len(r.jumps) > 0 {
			last := r.jumps[len(r.jumps)-1]
			*last = mergeTempFile(*last, st)
		}
		return tempFileState{}
	case "return_statement":
		r.returns(n, st)
		return tempFileState{}
	case "exit_statement":
		return tempFileState{}
	}
	return r.expression(n, st)
}

func (r *tempFileRun) ifStatement(n *sitter.Node, st tempFileState) tempFileState {
	out := tempFileState{}
	hit, miss := r.condition(n.ChildByFieldName("condition"), st)
	out = mergeTempFile(out, r.block(n.ChildByFieldName("body"), hit))
	for _, clause := range tempFileChildren(n) {
		switch clause.Kind() {
		case "else_if_clause":
			hit, miss = r.condition(clause.ChildByFieldName("condition"), miss)
			out = mergeTempFile(out, r.block(clause.ChildByFieldName("body"), hit))
		case "else_clause":
			out = mergeTempFile(out, r.block(clause.ChildByFieldName("body"), miss))
			miss = tempFileState{}
		}
	}
	return mergeTempFile(out, miss)
}

// condition returns the states when a condition holds and when it does not. A check on the path
// ($path !== false, is_file($path)) settles that there is no file on one side.
func (r *tempFileRun) condition(n *sitter.Node, st tempFileState) (tempFileState, tempFileState) {
	n = unwrapped(n)
	if n == nil {
		return st, st
	}
	switch op := n.ChildByFieldName("operator"); {
	case n.Kind() == "unary_op_expression" && hasChildOfKind(n, "!"):
		hit, miss := r.condition(lastNamedChild(n), st)
		return miss, hit
	case n.Kind() == "binary_expression" && op != nil:
		// The right operand only runs when the left one does not settle the condition
		switch strings.ToLower(r.v.getContent(op)) {
		case "&&", "and":
			left, missed := r.condition(n.ChildByFieldName("left"), st)
			hit, miss := r.condition(n.ChildByFieldName("right"), left)
			return hit, mergeTempFile(missed, miss)
		case "||", "or":
			held, left := r.condition(n.ChildByFieldName("left"), st)
			hit, miss := r.condition(n.ChildByFieldName("right"), left)
			return mergeTempFile(held, hit), miss
		}
	}
	st = r.expression(n, st)
	hit, miss := st, st
	switch r.presence(n, st.target) {
	case 1:
		miss.alive = false
	case -1:
		hit.alive = false
	}
	return hit, miss
}

// presence reads a condition on the path: 1 when it only fails without a file, -1 when it only
// holds without one, 0 when it says nothing.
func (r *tempFileRun) presence(n *sitter.Node, target tempFileCandidate) int {
	n = unwrapped(n)
	if n == nil {
		return 0
	}
	if assigned := n; assigned.Kind() == "assignment_expression" {
		n = unwrapped(assigned.ChildByFieldName("left"))
	}
	if n == nil {
		return 0
	}
	if (r.v.matchesTempTarget(n, target) && target.key != "") || (r.isCreation(n) && r.v.builtinName(n) != "file_put_contents") {
		return 1
	}
	switch n.Kind() {
	case "function_call_expression":
		switch r.v.builtinName(n) {
		case "is_file", "file_exists", "is_string", "isset":
			if r.v.callArgsMatchTarget(n, target) {
				return 1
			}
		}
	case "binary_expression":
		return r.binaryPresence(n, target)
	}
	return 0
}

func (r *tempFileRun) binaryPresence(n *sitter.Node, target tempFileCandidate) int {
	left, right := unwrapped(n.ChildByFieldName("left")), unwrapped(n.ChildByFieldName("right"))
	if left == nil || right == nil {
		return 0
	}
	op := r.v.getContent(n.ChildByFieldName("operator"))
	a, b := r.presence(left, target), r.presence(right, target)
	if op == "===" || op == "!==" {
		// file_put_contents() returns 0 for an empty file: only a strict check tells it failed
		if r.isCreation(left) {
			a = 1
		} else if r.isCreation(right) {
			b = 1
		}
	}
	switch op {
	case "===", "==", "!==", "!=":
		found, other := a, right
		if a == 0 {
			found, other = b, left
		}
		if kind := other.Kind(); kind != "null" && (kind != "boolean" || !strings.EqualFold(r.v.getContent(other), "false")) {
			return 0
		}
		if op == "===" || op == "==" {
			return -found
		}
		return found
	}
	return 0
}

func (r *tempFileRun) tryStatement(n *sitter.Node, st tempFileState) tempFileState {
	catches, finally := tryClauses(n)
	body := n.ChildByFieldName("body")

	deletes := r.finallyDeletes(finally, st)
	outermost := r.covered == 0
	if deletes {
		r.covered++
	}
	caughtHere := min(len(catches), 1)
	r.catching += caughtHere
	out := r.block(body, st)
	r.catching -= caughtHere

	// A catch may run whatever the body did: before the cleanup it holds, or after it
	thrown := st
	thrown.alive = st.alive || r.createdIn(body)
	thrown.risky = st.risky
	thrown.lists = r.lists
	caught := false
	for _, c := range catches {
		handled := r.block(c.ChildByFieldName("body"), thrown)
		walkSameScope(c.ChildByFieldName("body"), func(call *sitter.Node) {
			caught = caught || (r.catchesAll(c) && r.deletes(call, thrown))
		})
		out = mergeTempFile(out, handled)
	}
	// An exception before the try skips the cleanup of its catch or finally
	if (caught || deletes) && st.risky && outermost && r.catching == 0 {
		r.leaked = r.leaked || (st.reachable && st.alive)
	}
	if caught {
		out.risky = st.risky
		r.guaranteed = true
	}
	if deletes {
		r.covered--
		r.guaranteed = true
		if out.reachable && out.alive && r.block(finally, out).alive {
			r.exit(out) // the list the finally empties does not hold this file
		}
		out.alive, out.risky = false, false
	}
	return out
}

// tryClauses returns the catch clauses of a try and the body of its finally.
func tryClauses(try *sitter.Node) (catches []*sitter.Node, finally *sitter.Node) {
	for _, c := range tempFileChildren(try) {
		switch c.Kind() {
		case "catch_clause":
			catches = append(catches, c)
		case "finally_clause":
			finally = c.ChildByFieldName("body")
		}
	}
	return catches, finally
}

// finallyDeletes reports whether a finally block deletes the file, given that its lists hold it.
func (r *tempFileRun) finallyDeletes(finally *sitter.Node, st tempFileState) bool {
	if finally == nil {
		return false
	}
	st.reachable, st.alive, st.created, st.risky, st.lists = true, true, true, false, r.lists
	after := r.block(finally, st)
	return after.reachable && !after.alive
}

func (r *tempFileRun) catchesAll(clause *sitter.Node) bool {
	all := false
	if types := clause.ChildByFieldName("type"); types != nil {
		for _, name := range strings.Split(r.v.getContent(types), "|") {
			switch strings.ToLower(strings.TrimPrefix(strings.TrimSpace(name), `\`)) {
			case "throwable", "exception":
				all = true
			}
		}
	}
	return all
}

func (r *tempFileRun) createdIn(n *sitter.Node) bool {
	if n == nil {
		return false
	}
	next, _ := r.creationFrom(n.StartByte())
	return next < len(r.creations) && r.creations[next][1] <= n.EndByte()
}

func (r *tempFileRun) switchStatement(n *sitter.Node, st tempFileState) tempFileState {
	st = r.expression(n.ChildByFieldName("condition"), st)
	broken := &tempFileState{}
	r.jumps = append(r.jumps, broken)
	out, hasDefault := tempFileState{}, false
	for _, c := range tempFileChildren(n.ChildByFieldName("body")) {
		hasDefault = hasDefault || c.Kind() == "default_statement"
		value := c.ChildByFieldName("value")
		out = mergeTempFile(out, st)
		for _, stmt := range tempFileChildren(c) {
			if out.reachable && !sameNode(stmt, value) {
				out = r.statement(stmt, out)
			}
		}
	}
	r.jumps = r.jumps[:len(r.jumps)-1]
	out = mergeTempFile(out, *broken)
	if !hasDefault {
		out = mergeTempFile(out, st)
	}
	return out
}

func (r *tempFileRun) loop(n *sitter.Node, st tempFileState) tempFileState {
	body := n.ChildByFieldName("body")
	if n.Kind() == "foreach_statement" {
		if r.deletesEachPath(n, body, st) {
			return r.deleted(st)
		}
		if body == nil {
			body = lastNamedChild(n)
		}
	}
	for _, c := range tempFileChildren(n) {
		if !sameNode(c, body) && n.Kind() != "do_statement" {
			st = r.expression(c, st)
		}
	}
	jumped := &tempFileState{}
	r.jumps = append(r.jumps, jumped)
	out := mergeTempFile(r.block(body, st), *jumped)
	r.jumps = r.jumps[:len(r.jumps)-1]
	if n.Kind() == "do_statement" {
		out = r.expression(n.ChildByFieldName("condition"), out)
	} else {
		out = mergeTempFile(out, st)
	}
	// The next iteration puts another path in the variable: this file cannot be deleted any more
	if out.alive && !st.alive && r.covered == 0 && r.createdIn(body) && len(r.lists) == 0 {
		r.leaked = true
	}
	return out
}

// deletesEachPath matches foreach ($paths as $path) { unlink($path); } on a list holding the path.
func (r *tempFileRun) deletesEachPath(loop, body *sitter.Node, st tempFileState) bool {
	subject := unwrapped(loop.NamedChild(0))
	if subject == nil || subject.Kind() != "variable_name" || !st.lists[r.v.getContent(subject)] {
		return false
	}
	targets := foreachTargets(loop)
	if len(targets) == 0 {
		return false
	}
	path := targets[len(targets)-1]
	if path.Kind() != "variable_name" {
		return false
	}
	name := r.v.getContent(path)
	inner := &tempFileRun{v: r.v}
	inner.jumps = []*tempFileState{{}}
	after := inner.block(body, tempFileState{reachable: true, alive: true, created: true, target: tempFileCandidate{key: name, varName: name}})
	return !inner.leaked && !after.alive && !inner.jumps[0].alive && (!inner.unlinkedLate || inner.guaranteed)
}

// deleted is the state once the file is deleted by a call.
func (r *tempFileRun) deleted(st tempFileState) tempFileState {
	if st.alive && st.risky && r.covered == 0 {
		r.unlinkedLate = true
	}
	st.alive, st.risky = false, false
	return st
}

// expression applies the calls and assignments of an expression, in the order PHP runs them.
func (r *tempFileRun) expression(n *sitter.Node, st tempFileState) tempFileState {
	n = unwrapped(n)
	if n == nil || !st.reachable {
		return st
	}
	switch n.Kind() {
	case "anonymous_function", "arrow_function", "anonymous_class", "class_declaration", "function_definition", "comment":
		return st
	case "throw_expression":
		if st = r.expression(lastNamedChild(n), st); r.catching == 0 {
			r.exit(st)
		}
		return tempFileState{}
	case "binary_expression":
		switch strings.ToLower(r.v.getContent(n.ChildByFieldName("operator"))) {
		case "&&", "and":
			hit, miss := r.condition(n.ChildByFieldName("left"), st)
			return mergeTempFile(r.expression(n.ChildByFieldName("right"), hit), miss)
		case "||", "or":
			hit, miss := r.condition(n.ChildByFieldName("left"), st)
			return mergeTempFile(r.expression(n.ChildByFieldName("right"), miss), hit)
		case "??":
			st = r.expression(n.ChildByFieldName("left"), st)
			return mergeTempFile(st, r.expression(n.ChildByFieldName("right"), st))
		}
	case "conditional_expression":
		hit, miss := r.condition(n.ChildByFieldName("condition"), st)
		return mergeTempFile(r.expression(n.ChildByFieldName("body"), hit), r.expression(n.ChildByFieldName("alternative"), miss))
	case "match_expression":
		st = r.expression(n.ChildByFieldName("condition"), st)
		out := tempFileState{}
		for _, arm := range tempFileChildren(n.ChildByFieldName("body")) {
			out = mergeTempFile(out, r.expression(arm, st))
		}
		return out
	}
	for _, c := range tempFileChildren(n) {
		st = r.expression(c, st)
	}
	return r.apply(n, st)
}

// apply is the effect of a node once its operands ran.
func (r *tempFileRun) apply(n *sitter.Node, st tempFileState) tempFileState {
	switch n.Kind() {
	case "assignment_expression":
		return r.assign(n, st)
	case "function_call_expression", "member_call_expression", "nullsafe_member_call_expression", "scoped_call_expression", "object_creation_expression":
		if r.isCreation(n) {
			if st.alive && r.covered == 0 && len(r.lists) == 0 && st.target.key != "" {
				r.leaked = true // the path of the previous file is overwritten
			}
			st.alive, st.risky, st.created, st.replaced = true, false, true, false
			st.lists = nil
			return st
		}
		if !st.alive {
			if st.created && !st.replaced && st.target.key != "" && r.writesTo(n, st.target) {
				st.alive, st.risky = true, false
			}
			return st
		}
		if r.deletes(n, st) {
			return r.deleted(st)
		}
		if to, ok := r.renamedTo(n, st.target); ok {
			return r.renamed(to, st)
		}
		r.markResponse(n, &st)
		if !r.isQuiet(n) {
			st.risky = true
		}
	}
	return st
}

func (r *tempFileRun) isCreation(call *sitter.Node) bool {
	at, found := r.creationFrom(call.StartByte())
	return found && r.creations[at][1] == call.EndByte() && strings.HasSuffix(call.Kind(), "call_expression")
}

// creationFrom finds the first creation at or after an offset, and whether it starts there.
func (r *tempFileRun) creationFrom(offset uint) (int, bool) {
	return slices.BinarySearchFunc(r.creations, offset, func(creation [2]uint, at uint) int { return cmp.Compare(creation[0], at) })
}

// writesTo reports a call that creates the file again once it is deleted.
func (r *tempFileRun) writesTo(call *sitter.Node, target tempFileCandidate) bool {
	if call.Kind() != "function_call_expression" {
		return false
	}
	path, ok := r.v.writtenTempPathArg(call, r.v.builtinName(call))
	return ok && path != nil && r.v.matchesTempTarget(unwrapped(path), target)
}

func (r *tempFileRun) isQuiet(call *sitter.Node) bool {
	return call.Kind() == "function_call_expression" && quietFileFunctions[r.v.builtinName(call)]
}

func (r *tempFileRun) assign(n *sitter.Node, st tempFileState) tempFileState {
	left, right := unwrapped(n.ChildByFieldName("left")), unwrapped(n.ChildByFieldName("right"))
	if left == nil || right == nil {
		return st
	}
	if left.Kind() == "subscript_expression" {
		return r.append(left, right, st)
	}
	if left.Kind() != "variable_name" {
		return st
	}
	name := r.v.getContent(left)
	if st.lists[name] && !r.v.mentionsLocal(right, map[string]bool{name: true}) {
		st.lists = maps.Clone(st.lists)
		delete(st.lists, name)
	}
	if name == st.target.varName && !r.createdIn(right) {
		st.replaced = true
	}
	st.responses = maps.Clone(st.responses)
	delete(st.responses, name)
	if deletes, serves := r.serves(right, st); serves {
		if st.responses == nil {
			st.responses = map[string]bool{}
		}
		st.responses[name] = deletes
	}
	if st.alive && name == st.target.varName && !r.createdIn(right) && r.covered == 0 && len(r.lists) == 0 &&
		!r.v.mentionsLocal(right, map[string]bool{name: true}) {
		r.leaked = true // nothing holds the path any more
	}
	return st
}

// append follows the path into a list: $paths[] = $path.
func (r *tempFileRun) append(left, right *sitter.Node, st tempFileState) tempFileState {
	list := r.v.getContent(left.NamedChild(0))
	if r.lists[list] && (r.createdIn(right) || r.v.matchesTempTarget(right, st.target)) {
		lists := map[string]bool{list: true}
		maps.Copy(lists, st.lists)
		st.lists = lists
	}
	return st
}

// markResponse follows $response->deleteFileAfterSend(true) called on its own.
func (r *tempFileRun) markResponse(call *sitter.Node, st *tempFileState) {
	if call.Kind() != "member_call_expression" || isChainedReceiver(call) || inReturnOrAssignRHS(call) {
		return
	}
	root, deletes, changes := r.v.unwrapResponseChain(call)
	if root == nil || root.Kind() != "variable_name" || !changes {
		return
	}
	if _, known := st.responses[r.v.getContent(root)]; known {
		st.responses = maps.Clone(st.responses)
		st.responses[r.v.getContent(root)] = deletes
	}
}

// serves reports whether an expression is a response that sends the file, and deletes it once sent.
func (r *tempFileRun) serves(n *sitter.Node, st tempFileState) (deletes, serves bool) {
	if r.streamsAndDeletes(n, st) {
		return true, true
	}
	root, chained, changes := r.v.unwrapResponseChain(n)
	if r.v.isFileResponseFor(root, st.target) {
		return changes && chained, true
	}
	if root != nil && root.Kind() == "variable_name" {
		if known, ok := st.responses[r.v.getContent(root)]; ok {
			if changes {
				known = chained
			}
			return known, true
		}
	}
	return false, false
}

// streamsAndDeletes matches a streamed response whose callback deletes the file it sends.
func (r *tempFileRun) streamsAndDeletes(n *sitter.Node, st tempFileState) bool {
	if st.target.varName == "" {
		return false
	}
	n = r.v.streamedResponseRoot(n)
	if n == nil {
		return false
	}
	args := callArgumentsNode(n)
	if args == nil {
		return false
	}
	for _, arg := range tempFileChildren(args) {
		callback := unwrapped(lastNamedChild(arg))
		if callback == nil || callback.Kind() != "anonymous_function" || !r.v.closureCapturesVar(callback, st.target.varName) {
			continue
		}
		inner := &tempFileRun{v: r.v}
		inner.exit(inner.block(callback.ChildByFieldName("body"), tempFileState{reachable: true, alive: true, created: true, target: st.target}))
		return !inner.leaked && (!inner.unlinkedLate || inner.guaranteed)
	}
	return false
}

// streamedResponseRoot peels the calls chained on new StreamedResponse(...), response()->stream()
// or response()->streamDownload().
func (v *PHPVisitor) streamedResponseRoot(n *sitter.Node) *sitter.Node {
	for n = unwrapped(n); n != nil; n = unwrapped(n.ChildByFieldName("object")) {
		switch n.Kind() {
		case "object_creation_expression":
			if class, _ := v.constructedClass(n); hasShortClassName(class, "StreamedResponse") {
				return n
			}
			return nil
		case "member_call_expression", "scoped_call_expression":
			name := n.ChildByFieldName("name")
			if name == nil {
				return nil
			}
			streams := strings.EqualFold(v.getContent(name), "stream") || strings.EqualFold(v.getContent(name), "streamDownload")
			if scope := n.ChildByFieldName("scope"); scope != nil {
				if streams && hasShortClassName(v.getContent(scope), "Response") {
					return n
				}
				return nil
			}
			object := unwrapped(n.ChildByFieldName("object"))
			if streams && object != nil && object.Kind() == "function_call_expression" && v.builtinName(object) == "response" {
				return n
			}
		default:
			return nil
		}
	}
	return nil
}

func (r *tempFileRun) returns(n *sitter.Node, st tempFileState) {
	value := lastNamedChild(n)
	if value != nil {
		st = r.expression(value, st)
	}
	if !st.alive {
		return
	}
	if value != nil {
		if deletes, _ := r.serves(value, st); deletes {
			r.guaranteed = true
			return
		}
		if r.private && r.handsOver(value, st) {
			return
		}
	}
	r.exit(st)
}

// handsOver reports whether a returned value carries the path: itself, in an array, or in an object
// built around it.
func (r *tempFileRun) handsOver(n *sitter.Node, st tempFileState) bool {
	n = unwrapped(n)
	if n == nil {
		return false
	}
	if r.v.matchesTempTarget(n, st.target) || (n.Kind() == "variable_name" && st.lists[r.v.getContent(n)]) {
		return true
	}
	switch n.Kind() {
	case "array_creation_expression", "array_element_initializer":
	case "conditional_expression":
		probe := *r // the condition already ran: only what it settles matters
		hit, miss := probe.condition(n.ChildByFieldName("condition"), st)
		body := n.ChildByFieldName("body")
		if body == nil { // $path ?: $other
			body = n.ChildByFieldName("condition")
		}
		return (!hit.alive || r.handsOver(body, hit)) && (!miss.alive || r.handsOver(n.ChildByFieldName("alternative"), miss))
	case "binary_expression":
		switch r.v.getContent(n.ChildByFieldName("operator")) {
		case "??":
			return r.handsOver(n.ChildByFieldName("left"), st)
		case ".":
		default:
			return false // $path !== false only tells the caller that there is a file
		}
	case "object_creation_expression":
		n = callArgumentsNode(n)
	case "argument":
		n = lastNamedChild(n)
		return r.handsOver(n, st)
	case "arguments":
	default:
		return false
	}
	if n == nil {
		return false
	}
	for _, c := range tempFileChildren(n) {
		if r.handsOver(c, st) {
			return true
		}
	}
	return false
}

// deletes reports a call that deletes the file: unlink(), or remove() and delete() on a filesystem.
func (r *tempFileRun) deletes(n *sitter.Node, st tempFileState) bool {
	switch n.Kind() {
	case "function_call_expression":
		if hasVariadicPlaceholder(n) {
			return false
		}
		switch r.v.builtinName(n) {
		case "unlink":
			return r.v.callArgsMatchTarget(n, st.target)
		case "array_map":
			args := callArgumentsNode(n)
			callback, ok := r.v.callArgument(args, 0, "callback")
			list, okList := r.v.callArgument(args, 1, "array")
			return ok && okList && callback != nil && unquote(r.v.getContent(callback)) == "unlink" && r.isList(list, st)
		}
		return false
	case "member_call_expression", "nullsafe_member_call_expression", "scoped_call_expression":
	default:
		return false
	}
	name := n.ChildByFieldName("name")
	if name == nil || hasVariadicPlaceholder(n) {
		return false
	}
	if m := strings.ToLower(r.v.getContent(name)); m != "remove" && m != "delete" {
		return false
	}
	if !r.v.isFilesystemReceiver(n) {
		return false
	}
	return r.v.callArgsMatchTarget(n, st.target) || anyArgument(n, func(arg *sitter.Node) bool { return r.isList(arg, st) })
}

func (r *tempFileRun) isList(n *sitter.Node, st tempFileState) bool {
	n = unwrapped(n)
	return n != nil && n.Kind() == "variable_name" && st.lists[r.v.getContent(n)]
}

// isFilesystemReceiver reports whether a call is made on something that handles files, by its type or
// by its name: remove() and delete() are also what caches and repositories name their methods.
func (v *PHPVisitor) isFilesystemReceiver(call *sitter.Node) bool {
	receiver := call.ChildByFieldName("object")
	if receiver == nil {
		receiver = call.ChildByFieldName("scope")
	}
	receiver = unwrapped(receiver)
	if receiver == nil {
		return false
	}
	described := v.getContent(receiver)
	if prop, ok := v.isPropertyFetchOnThis(receiver); ok {
		described = prop + " " + v.propertyTypes[prop]
	}
	if v.filesystemVars[described] {
		return true
	}
	described = strings.ToLower(described)
	if strings.Contains(described, "cache") || strings.Contains(described, "profile") {
		return false
	}
	for _, word := range []string{"filesystem", "storage", "disk", "file"} {
		if strings.Contains(described, word) {
			return true
		}
	}
	name, _, _ := strings.Cut(strings.TrimPrefix(described, "$"), " ")
	return name == "fs"
}

// renamedTo returns where a rename moves the file.
func (r *tempFileRun) renamedTo(call *sitter.Node, target tempFileCandidate) (*sitter.Node, bool) {
	name := ""
	if call.Kind() == "function_call_expression" {
		name = r.v.builtinName(call)
	} else if n := call.ChildByFieldName("name"); n != nil {
		name = strings.ToLower(r.v.getContent(n))
	}
	args := callArgumentsNode(call)
	if name != "rename" || args == nil || hasVariadicPlaceholder(call) {
		return nil, false
	}
	from, ok := r.v.callArgument(args, 0, "from")
	to, okTo := r.v.callArgument(args, 1, "to")
	if from == nil || to == nil {
		// Filesystem::rename(string $origin, string $target)
		from, ok = r.v.callArgument(args, 0, "origin")
		to, okTo = r.v.callArgument(args, 1, "target")
	}
	if !ok || !okTo || from == nil || to == nil || !r.v.matchesTempTarget(from, target) {
		return nil, false
	}
	return unwrapped(to), true
}

// renamed follows the file to another temporary path, or stops there: a file written next to its
// destination and renamed into place is an atomic write.
func (r *tempFileRun) renamed(to *sitter.Node, st tempFileState) tempFileState {
	if !r.v.isTempPathExpr(to, r.v.tempDirVars) && (st.target.varName == "" || !r.v.mentionsLocal(to, map[string]bool{st.target.varName: true})) {
		r.guaranteed = true
		st.alive, st.risky = false, false
		return st
	}
	if to.Kind() == "variable_name" {
		name := r.v.getContent(to)
		st.target = tempFileCandidate{key: name, varName: name, callNode: st.target.callNode}
	}
	return st
}

func unwrapped(n *sitter.Node) *sitter.Node {
	for n != nil {
		switch n.Kind() {
		case "parenthesized_expression", "error_suppression_expression", "argument":
			n = lastNamedChild(n)
		default:
			return n
		}
	}
	return nil
}
