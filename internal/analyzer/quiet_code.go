package analyzer

import (
	"math"
	"slices"
	"strconv"
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

// maxProcessStateCalls bounds the calls matched with the finally blocks of a method, and those
// blocks: each pair reads the method again. Past it, the calls are reported as if nothing restored them.
const maxProcessStateCalls = 32

// quietFunctions neither throw nor run other code of the application: what follows them is reached.
// The values they read are taken as plain ones: count() and echo may call a method of an object.
var quietFunctions = map[string]bool{
	// Output buffers, and what prints into them
	"ob_start": true, "ob_get_level": true, "ob_get_contents": true, "ob_get_length": true, "ob_end_clean": true,
	"ob_get_clean": true, "ob_end_flush": true, "ob_get_flush": true, "ob_clean": true, "ob_flush": true, "flush": true,
	"imagejpeg": true, "imagepng": true, "imagegif": true, "imagewebp": true, "imageavif": true, "imagebmp": true,
	"imagedestroy": true, "readfile": true, "fpassthru": true, "passthru": true, "print_r": true, "var_dump": true,
	"var_export": true, "phpinfo": true, "debug_print_backtrace": true, "highlight_string": true, "highlight_file": true,
	// libxml
	"libxml_use_internal_errors": true, "libxml_clear_errors": true, "libxml_get_errors": true,
	"libxml_get_last_error": true, "simplexml_load_string": true, "simplexml_load_file": true,
	// Settings read or saved next to the change
	"ini_set": true, "ini_get": true, "error_reporting": true, "set_error_handler": true, "error_get_last": true,
	"setlocale": true, "date_default_timezone_set": true, "mb_internal_encoding": true, "putenv": true, "chdir": true,
	"restore_error_handler": true, "restore_exception_handler": true, "fclose": true, "unlink": true,
	"error_clear_last": true, "microtime": true, "hrtime": true, "time": true, "memory_get_usage": true,
	// Plain values
	"count": true, "strlen": true, "trim": true, "htmlspecialchars": true, "implode": true, "is_array": true,
	"is_string": true, "is_int": true, "is_null": true, "in_array": true, "array_key_exists": true, "isset": true,
	"function_exists": true, "file_exists": true, "is_file": true,
}

// methodStops are the offsets of a method, in order, where its code may be left. They are read once:
// each pair of calls of the method asks what lies between them.
type methodStops struct {
	method uint
	// exits leave the method or a loop (see exitsBetween), loud may also throw or run other code
	exits, loud []uint
	// writes are where each write to a local ends
	writes map[string][]uint
}

func (v *PHPVisitor) stopsOf(method *sitter.Node) *methodStops {
	if v.methodStops != nil && v.methodStops.method == method.StartByte() {
		return v.methodStops
	}
	stops := &methodStops{method: method.StartByte(), writes: map[string][]uint{}}
	walkSameScope(method, func(c *sitter.Node) {
		if isExit(c) {
			stops.exits = append(stops.exits, c.StartByte())
		}
		if !v.isQuietNode(c) {
			stops.loud = append(stops.loud, c.StartByte())
		}
	})
	v.recordAssigns(method.ChildByFieldName("body"), stops.writes)
	v.methodStops = stops
	return stops
}

// anyBetween reports whether an ordered list holds an offset from from, included, to to, excluded.
func anyBetween(offsets []uint, from, to uint) bool {
	next, _ := slices.BinarySearch(offsets, from)
	return next < len(offsets) && offsets[next] < to
}

// isQuiet reports whether nothing that starts between two offsets of a method can throw, leave the
// method or run other code: no call but the quiet functions and the clocks the rules pair.
func (v *PHPVisitor) isQuiet(method *sitter.Node, from, to uint) bool {
	return !anyBetween(v.stopsOf(method).loud, from, to)
}

func (v *PHPVisitor) isQuietNode(c *sitter.Node) bool {
	switch c.Kind() {
	case "function_call_expression":
		return quietFunctions[v.builtinName(c)]
	case "scoped_call_expression":
		return v.testNowTarget(c) != "" || v.testNowGetterTarget(c) != ""
	case "binary_expression", "augmented_assignment_expression":
		return !v.mayDivideByZero(c)
	case "member_call_expression", "nullsafe_member_call_expression", "object_creation_expression", "clone_expression",
		"include_expression", "include_once_expression", "require_expression", "require_once_expression", "yield_expression":
		return false
	}
	return !isExit(c)
}

// mayDivideByZero reports a division or a modulo by anything but a number written in the code.
func (v *PHPVisitor) mayDivideByZero(n *sitter.Node) bool {
	op, right := n.ChildByFieldName("operator"), unwrapExpr(n.ChildByFieldName("right"))
	if op == nil || right == nil {
		return false
	}
	number := strings.ReplaceAll(v.getContent(right), "_", "")
	switch v.getContent(op) {
	case "/", "/=":
		if right.Kind() == "float" {
			f, err := strconv.ParseFloat(number, 64)
			return err != nil || f == 0
		}
	case "%", "%=":
		// 10 % 0.5 divides by zero too: the operands are read as integers
		if right.Kind() == "float" {
			f, err := strconv.ParseFloat(number, 64)
			return err != nil || f < 1 || f > math.MaxInt32
		}
	default:
		return false
	}
	i, err := strconv.ParseInt(number, 0, 64)
	return right.Kind() != "integer" || err != nil || i == 0
}

// restoreIsReached reports a restore that its finally block always reaches: it depends on no
// condition, and nothing before it in the block can throw.
func (v *PHPVisitor) restoreIsReached(method, restore, fin *sitter.Node) bool {
	if !v.restoreRunsWhenNeeded(restore, fin, nil, false) {
		return false
	}
	stmt := restore
	for p := stmt.Parent(); p != nil && !sameNode(stmt, fin); stmt, p = p, p.Parent() {
		if p.Kind() != "compound_statement" {
			continue
		}
		if !v.isQuietBefore(stmt, restore) {
			return false
		}
		for prev := stmt.PrevNamedSibling(); prev != nil; prev = prev.PrevNamedSibling() {
			if !v.cannotThrow(method, prev) {
				return false
			}
		}
	}
	return true
}

// cannotThrow reports a statement that is quiet, or a try that catches \Throwable quietly.
func (v *PHPVisitor) cannotThrow(method, stmt *sitter.Node) bool {
	from := stmt.StartByte()
	if stmt.Kind() == "try_statement" && v.catchesAllIn(stmt) {
		from = stmt.ChildByFieldName("body").EndByte()
	}
	return v.isQuiet(method, from, stmt.EndByte())
}

// closedNextTo reports whether the statements that follow a call in its block bring the state back,
// with only quiet code before them: ob_start(); imagejpeg($image); return ob_get_clean();. No
// exception can skip that cleanup, so it needs no finally.
func (v *PHPVisitor) closedNextTo(method, call *sitter.Node, closes func(*sitter.Node) bool) bool {
	stmt := call.Parent()
	for stmt != nil && stmt.Kind() != "expression_statement" {
		switch stmt.Kind() {
		case "assignment_expression", "error_suppression_expression", "parenthesized_expression":
			stmt = stmt.Parent()
		default:
			return false
		}
	}
	if stmt == nil {
		return false
	}
	depth := 1
	for next := stmt.NextNamedSibling(); next != nil; next = next.NextNamedSibling() {
		closing := v.unconditionalCall(next, closes)
		if closing != nil {
			// What the statement runs before the closing call counts, what it does with the result does not
			if !v.isQuiet(method, closing.StartByte(), closing.EndByte()) || !v.isQuiet(method, stmt.EndByte(), next.StartByte()) {
				return false
			}
			if depth--; depth == 0 {
				return true
			}
			continue
		}
		if !v.isQuiet(method, next.StartByte(), next.EndByte()) {
			return false
		}
		if v.opensAnother(next, call) {
			depth++
		}
	}
	return false
}

// opensAnother reports a statement that opens the same state again (a nested ob_start()).
func (v *PHPVisitor) opensAnother(stmt, call *sitter.Node) bool {
	return v.builtinName(call) == "ob_start" && v.unconditionalCall(stmt, func(c *sitter.Node) bool {
		return c.Kind() == "function_call_expression" && v.builtinName(c) == "ob_start"
	}) != nil
}

// unconditionalCall returns the first call of a statement that matches and that the statement
// always runs, whatever its operands are worth.
func (v *PHPVisitor) unconditionalCall(stmt *sitter.Node, matches func(*sitter.Node) bool) *sitter.Node {
	switch stmt.Kind() {
	case "expression_statement", "return_statement", "echo_statement":
	default:
		return nil
	}
	var found *sitter.Node
	walkSameScope(stmt, func(c *sitter.Node) {
		if found == nil && matches(c) && alwaysRuns(c, stmt) && v.isQuietBefore(stmt, c) {
			found = c
		}
	})
	return found
}

// isQuietBefore reports whether the operands evaluated before a call are quiet. The call may be an
// argument of what surrounds it (trim(ob_get_clean())), which then runs after it.
func (v *PHPVisitor) isQuietBefore(stmt, call *sitter.Node) bool {
	quiet := true
	walkSameScope(stmt, func(c *sitter.Node) {
		if c.EndByte() <= call.StartByte() {
			quiet = quiet && v.isQuietNode(c)
		}
	})
	return quiet
}

func alwaysRuns(n, stmt *sitter.Node) bool {
	for p := n.Parent(); p != nil && !sameNode(p, stmt); n, p = p, p.Parent() {
		switch p.Kind() {
		case "conditional_expression":
			if !sameNode(p.ChildByFieldName("condition"), n) {
				return false
			}
		case "match_expression", "nullsafe_member_call_expression":
			return false
		case "binary_expression":
			op := p.ChildByFieldName("operator")
			if op == nil || !sameNode(p.ChildByFieldName("right"), n) {
				continue
			}
			switch strings.ToLower(op.Kind()) {
			case "&&", "||", "and", "or", "??":
				return false
			}
		}
	}
	return true
}
