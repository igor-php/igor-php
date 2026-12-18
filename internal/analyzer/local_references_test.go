package analyzer

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sitter "github.com/tree-sitter/go-tree-sitter"
	php "github.com/tree-sitter/tree-sitter-php/bindings/go"
)

// A reference between two locals ties them together: the summary follows both as one local while
// each only holds what the method built, and counts every change made through either once one of
// them may hold shared state.
func TestMethodState_ReferencesBetweenLocals(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "test", "fixtures", "local_references.php"))
	if err != nil {
		t.Fatalf("failed to read fixture: %v", err)
	}
	cases := []struct {
		method  string
		mutates bool
		why     string
	}{
		{"addStages", false, "the reference is to an array the method built"},
		{"addPlainStages", false, "the same write without a reference"},
		{"addMarker", true, "a store in a property of a bound local is not understood: the property may be a reference to shared state"},
		{"addCounted", true, "a bound local handed to a function is not followed, even to count()"},
		{"addNoted", false, "a comment between the = and the & does not hide the reference"},
		{"addTally", false, "the reference is to a local holding null, filled as an array"},

		{"addDetour", true, "a branch may have put the current waypoints in the local before the reference"},
		{"addLateDetour", true, "a branch may put the current waypoints in the local after the reference"},
		{"addLoopedDetour", true, "the loop puts the current waypoints in the local for its next turn"},
		{"addThroughAlias", true, "the current waypoints are assigned through the reference"},
		{"addEachStop", true, "the loop binds the local to the current waypoints"},
		{"addToGiven", true, "the reference is to a parameter"},
		{"addToRebound", true, "the local is bound to a parameter after holding an array the method built"},
		{"addOnEachTurn", true, "the local is bound to a parameter at the end of its loop"},
		{"addToMarkerOf", true, "the parameter is assigned through the reference"},
		{"addToFirstList", true, "the current waypoints are assigned to an entry through the reference"},
		{"addToQueue", true, "the current waypoints are stored through one name and changed through the other"},
		{"addToCrate", true, "the parameter is stored through one name and changed through the other"},
		{"addSurveyed", true, "the helper given the parameter is only replaced by a collection when the branch bound the two names"},
		{"addBranches", true, "a reference to an entry is not followed: the entry is not the array"},
		{"addToStage", true, "the parameter put in the entry is changed through the reference to that entry"},
		{"addToCopy", true, "a copy of the array shares the entry the reference is bound to"},
		{"addToEachSlot", true, "the loop binds each entry of the bound local by reference and replaces it"},
		{"addByName", true, "the bound local is replaced through a variable named at runtime"},
		{"addFromFile", true, "the included file runs with the locals of the method"},
		{"addWithProbe", true, "the bound local is replaced in the arguments of an anonymous class"},
		{"addExtracted", true, "extract() may replace the bound local with what it is given"},
		{"addEvaluated", true, "the evaluated code runs with the locals of the method"},
		{"addThroughVars", true, "get_defined_vars() gives an array that shares the bound local"},
		{"addLoaded", true, "the method the bound local is handed to may take it by reference and replace it"},
		{"addReloaded", true, "the static method the bound local is handed to may take it by reference and replace it"},
		{"addRestocked", true, "the function the bound local is handed to may take it by reference and replace it"},
		{"addSwapped", true, "the method the bound local is spread into may take its entries by reference and replace them"},
		{"addPinned", true, "shared state is stored in a property of the bound local, and changed through the other name"},
		{"addStocked", true, "shared state is stored in an entry of the bound local, and written through the other name"},
		{"addDeepStocked", true, "shared state is stored two entries deep in the bound local"},
		{"addGivenPin", true, "a parameter is stored in a property of the bound local, and changed through the other name"},
		{"addGivenStock", true, "a parameter is stored in an entry of the bound local, and written through the other name"},
		{"addMerged", true, "+= merges an array that holds shared state into the bound local"},
		{"addDefaulted", true, "??= assigns shared state to the bound local"},
		{"addToSession", true, "the local is bound to a superglobal"},
		{"addThroughCopy", true, "another local holds the same object as the bound one, and shared state is stored through it"},
		{"addThroughEach", true, "the loop hands out the objects of the bound local, and shared state is stored in them"},
		{"addKept", true, "a method called on the bound local keeps the shared state it is handed"},
		{"addOnShelf", true, "the write goes below a property of the bound local, which holds what its constructor took"},
		{"addToPost", true, "a subscript on a bound object is a call to its offsetGet(), which hands out a shared marker"},
		{"addPost", true, "a store in a subscript of a bound object is a call to its offsetSet()"},
		{"addNestedPost", true, "the entry the second subscript indexes holds an object"},
		{"addCratedPost", true, "the array the bound local is built as holds an object, which the second subscript indexes"},
		{"addFromPost", true, "the entry the second subscript reads holds an object: a call to its offsetGet()"},
		{"addTurnCount", true, "count() of an object an entry of the bound local holds is a call to its count()"},
		{"addTurnReading", true, "a property read on an object an entry of the bound local holds may be a call to its __get()"},
		{"addTurnText", true, "a compound assignment to an entry that holds an object may be a call to its __toString()"},
		{"addCratedLog", true, "the array the bound local is built as holds shared state, written through the other name"},
		{"addNotes", false, "a compound assignment gives the entry a string the method wrote"},
		{"addStampedNote", true, "a compound assignment that makes a string of what the method was given may call its __toString()"},
		{"addBareStages", true, "in a namespace, count() may be a function another file declares there"},
		{"addBareSized", true, "a bound local handed to sizeof(), which may be a function of the namespace that takes it by reference"},
		{"addCallable", true, `\count(...) is a closure, not what count() returns`},
		{"addOffset", true, "a new object written to an offset of a string is a call to its __toString()"},
		{"addGateLabel", true, "a new object returned as a string is a call to its __toString()"},
		{"addQuoted", true, "a string that holds a variable may call the __toString() of what it was given"},
		{"addKeyed", true, "so does the key of an array"},
		{"addMeasured", true, "strlen() of a new object is a call to its __toString()"},
		{"addCountedGate", true, "count() of what the method was given, when it is not declared an array, may be a call to its count()"},
		{"addCountedEntry", true, "an entry of the array the method was given may be an object"},
		{"addRecounted", true, "the parameter declared an array was given a turnstile before it is counted"},
		{"addRegated", true, "the parameter declared an array was handed to a method that may take it by reference"},
		{"addGateSlot", true, "a key that holds a variable may call the __toString() of what the method was given"},
		{"addNamedStage", false, "a variable as a key runs no code: PHP refuses an object there"},
		{"addScores", false, "numbers and a boolean are values the method wrote"},
		{"addFirstScore", false, "an entry of the bound local is returned: it holds what the method wrote"},
		{"addJoinedGate", true, "sprintf() is handed the bound local with a turnstile, and calls its __toString()"},
		{"addSpreadGates", true, "sprintf() is handed the entries of the array the method was given, which may be objects"},
		{"addOwnPost", true, "the local is bound to $this: a store in one of its entries is a call to offsetSet()"},
		{"addSlotMarker", true, "a store in a property of an entry of a bound local is not understood"},
		{"addMarkers", true, "a new object is not a value the scan understands, even when the method only stores it"},
		{"addMileage", true, "the property the store reaches is a reference the constructor took to shared state"},
		{"addEntryMileage", true, "the same store, on an object two entries deep in the bound local"},
		{"addMoreMileage", true, "a compound assignment to a property of a bound local is a store too"},
		{"addLeg", true, "a store in an entry of a property of a bound local"},
		{"addWithoutMileage", true, "unset() of a property of a bound local is not understood"},
		{"addThroughLegs", true, "a reference to a property of a bound local, then a write through it"},
		{"addAdvanced", true, "a method called on an entry of a bound local runs code the scan does not read"},
		{"addPassed", true, "a method called on the bound local runs code the scan does not read"},
	}

	states := walkForState(string(content)).states

	for _, c := range cases {
		state, read := states[c.method]
		if !read {
			t.Errorf("%s: no summary", c.method)
			continue
		}
		changes := state.Mutates || len(state.MutatedParams) > 0
		if changes != c.mutates {
			t.Errorf("%s: changes = %v (Mutates=%v, MutatedParams=%v), want %v (%s)", c.method, changes, state.Mutates, state.MutatedParams, c.mutates, c.why)
		}
	}
}

// A bound local handed to a method is followed as cautiously as before: igor does not read whether
// the method takes it by reference.
func TestMethodState_BoundLocalHandedToAMethodStaysShared(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "test", "fixtures", "local_references.php"))
	if err != nil {
		t.Fatalf("failed to read fixture: %v", err)
	}

	calls := walkForState(string(content)).states["addPaintedMarker"].DepCalls

	if len(calls) != 1 || calls[0].Method != "setColour" {
		t.Fatalf("expected the call to setColour(), got %+v", calls)
	}
	if shared := calls[0].Args.Shared; len(shared) != 1 || shared[0] != 0 {
		t.Errorf("setColour() is handed a bound local: shared arguments at %v, want [0]", shared)
	}
}

// Only a function of PHP is known to return a scalar: one the application defines or imports
// under the same name, or names with its namespace, may return shared state.
func TestMethodState_BoundLocalHoldsWhatAShadowedFunctionReturns(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "test", "fixtures", "local_references_shadowed.php"))
	if err != nil {
		t.Fatalf("failed to read fixture: %v", err)
	}
	cases := []struct {
		method  string
		mutates bool
		why     string
	}{
		{"addDefinedHere", true, "count() is a function the file defines in its namespace"},
		{"addImportedAs", true, "sizeof() is the alias of a function the file imports"},
		{"addImportedInGroup", true, "strlen() is a function the file imports in a group"},
		{"addQualified", true, "the call names a function with its namespace"},
		{"addCounted", false, `\count() is the function of PHP`},
		{"addLabelled", false, "sprintf() is the function of PHP: the file imports it with use function"},
	}

	states := walkForState(string(content)).states

	for _, c := range cases {
		state, read := states[c.method]
		if !read {
			t.Errorf("%s: no summary", c.method)
			continue
		}
		if state.Mutates != c.mutates {
			t.Errorf("%s: Mutates = %v, want %v (%s)", c.method, state.Mutates, c.mutates, c.why)
		}
	}
}

// A function the file imports is the one the calls that follow the import reach, whatever name it
// gives it: extract() and get_defined_vars() still reach the locals by name, count() still gives
// a number.
func TestMethodState_BoundLocalInAMethodThatCallsAnImportedFunction(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "test", "fixtures", "local_references_aliased.php"))
	if err != nil {
		t.Fatalf("failed to read fixture: %v", err)
	}
	cases := []struct {
		method  string
		mutates bool
		why     string
	}{
		{"addLoadedLocals", true, "loadLocals() is the extract() of PHP: use function extract as loadLocals"},
		{"addUnpackedLocals", true, `unpackLocals() is the extract() of PHP: use function \extract as unpackLocals`},
		{"addSpreadLocals", true, "spreadLocals() is the extract() of PHP, the second import of a list"},
		{"addImportedLocals", true, "extract() is the extract() of PHP: use function extract"},
		{"addMeasuredLocals", true, "strlen() is the extract() of PHP the file imports under that name"},
		{"addFromAllLocals", true, "allLocals() is the get_defined_vars() of PHP: its array shares the bound local"},
		{"addTallied", false, "tally() is the count() of PHP: use function count as tally"},
		{"addEarlyCensus", true, "census() is called ahead of the import that makes it the count() of PHP: it is a function of the namespace"},
		{"addEarlyCount", true, "count() is called ahead of use function count: it may be a function of the namespace"},
	}

	states := walkForState(string(content)).states

	for _, c := range cases {
		state, read := states[c.method]
		if !read {
			t.Errorf("%s: no summary", c.method)
			continue
		}
		if state.Mutates != c.mutates {
			t.Errorf("%s: Mutates = %v, want %v (%s)", c.method, state.Mutates, c.mutates, c.why)
		}
	}
}

// An unqualified name is the function of PHP only where no namespace can hold another one: in a
// file without a namespace, or in the block of the global one. An import only applies to the
// block or to the namespace that makes it.
func TestMethodState_BoundLocalHoldsWhatAFunctionOutsideANamespaceReturns(t *testing.T) {
	cases := []struct {
		fixture string
		method  string
		mutates bool
		why     string
	}{
		{"local_references_global.php", "addRootStages", false, "count() in a file with no namespace is the function of PHP"},
		{"local_references_global.php", "addRootRestocked", true, "sizeof() is the alias of a function the file imports"},
		{"local_references_global.php", "addRootRelative", true, `namespace\extract() in a file with no namespace is the extract() of PHP`},
		{"local_references_blocks.php", "addPlainBlockStages", false, "count() in the block of the global namespace is the function of PHP"},
		{"local_references_blocks.php", "addSized", true, "sizeof() is a function another block of the namespace declares"},
		{"local_references_blocks.php", "addTrimmed", true, "trim() is a function the method declares in its namespace"},
		{"local_references_blocks.php", "addBlockImported", false, "count() is the function of PHP: its block imports it"},
		{"local_references_blocks.php", "addBlockCounted", true, "the import of another block of the namespace does not apply"},
		{"local_references_namespaces.php", "addFirstStages", false, "count() is the function of PHP: its namespace imports it"},
		{"local_references_namespaces.php", "addSecondStages", true, "the import of the namespace above does not apply"},
		{"local_references_namespaces.php", "addThirdStages", false, "count() is the function of PHP: its namespace imports it, as the first one of the file does"},
	}

	for _, c := range cases {
		content, err := os.ReadFile(filepath.Join("..", "..", "test", "fixtures", c.fixture))
		if err != nil {
			t.Fatalf("failed to read fixture: %v", err)
		}
		state, read := walkForState(string(content)).states[c.method]
		if !read {
			t.Errorf("%s: no summary", c.method)
			continue
		}
		if state.Mutates != c.mutates {
			t.Errorf("%s: Mutates = %v, want %v (%s)", c.method, state.Mutates, c.mutates, c.why)
		}
	}
}

// A parameter the constructor promotes to a property is a parameter like any other, taken by
// reference or not: a local bound to it is followed with caution. So is every reference of a
// constructor that promotes one: the properties it replaces when it runs again are not read.
func TestMethodState_BoundLocalTiedToAPromotedParameter(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "test", "fixtures", "local_references_promoted.php"))
	if err != nil {
		t.Fatalf("failed to read fixture: %v", err)
	}
	cases := []struct {
		class   string
		mutates bool
		why     string
	}{
		{`App\Trails\Promoted\SharedLogbook`, true, "the reference is to a promoted parameter taken by reference: the property and the variable of the caller"},
		{`App\Trails\Promoted\OwnLogbook`, true, "the reference is to a promoted parameter taken by value: a parameter all the same"},
		{`App\Trails\Promoted\StampedLogbook`, true, "the reference is between two locals, in a constructor that promotes a parameter taken by value"},
		{`App\Trails\Promoted\MirroredLogbook`, true, "the reference is between two locals, in a constructor that promotes a parameter taken by reference"},
	}
	engine := &constructorStates{states: map[string]MethodState{}}
	p := sitter.NewParser()
	_ = p.SetLanguage(sitter.NewLanguage(php.LanguagePHP()))
	tree := p.Parse(content, nil)
	defer tree.Close()

	NewVisitor(content, engine).Walk(tree.RootNode())

	for _, c := range cases {
		state, read := engine.states[c.class]
		if !read {
			t.Errorf("%s: no summary of the constructor", c.class)
			continue
		}
		changes := state.Mutates || len(state.MutatedParams) > 0
		if changes != c.mutates {
			t.Errorf("%s::__construct: changes = %v (Mutates=%v, MutatedParams=%v), want %v (%s)", c.class, changes, state.Mutates, state.MutatedParams, c.mutates, c.why)
		}
	}
}

// constructorStates keeps the summary of the constructor of each class, by class.
type constructorStates struct {
	stateEngine
	states map[string]MethodState
}

func (e *constructorStates) RecordMethodState(class string, method string, state MethodState) {
	if method == "__construct" {
		e.states[class] = state
	}
}

// The scan of a method costs the same in a large file as in a small one: the namespaces of the
// file and the functions it imports are read once, not again for each method that binds by
// reference. The cost is counted in allocations, one for each node the syntax tree hands out.
func TestMethodState_ReferenceScanReadsTheFileOnce(t *testing.T) {
	cases := []struct {
		name string
		file func(classes int) string
	}{
		{"many classes", func(classes int) string {
			var file strings.Builder
			file.WriteString("<?php\n\nnamespace App\\Trails\\Many;\n\n")
			for i := 0; i < classes; i++ {
				fmt.Fprintf(&file, "class Trail%d { public function addStage(): void { $trail = 1; $leg = &$trail; } }\n", i)
			}
			return file.String()
		}},
		{"many classes and as many imports", func(classes int) string {
			var file strings.Builder
			file.WriteString("<?php\n\nnamespace App\\Trails\\Many;\n\n")
			for i := 0; i < classes; i++ {
				fmt.Fprintf(&file, "use function App\\Trails\\Kit\\stage%d as leg%d;\n", i, i)
			}
			for i := 0; i < classes; i++ {
				fmt.Fprintf(&file, "class Trail%d { public function addStage(): void { $trail = 1; $leg = &$trail; } }\n", i)
			}
			return file.String()
		}},
		{"many classes in a namespace block that imports as much", func(classes int) string {
			var file strings.Builder
			file.WriteString("<?php\n\nnamespace App\\Trails\\Many {\n")
			for i := 0; i < classes; i++ {
				fmt.Fprintf(&file, "use function App\\Trails\\Kit\\stage%d as leg%d;\n", i, i)
			}
			for i := 0; i < classes; i++ {
				fmt.Fprintf(&file, "class Trail%d { public function addStage(): void { $trail = 1; $leg = &$trail; } }\n", i)
			}
			file.WriteString("}\n")
			return file.String()
		}},
	}
	const small, large = 250, 2000
	perClass := func(file string, classes int) float64 {
		return testing.AllocsPerRun(1, func() { walkForState(file) }) / float64(classes)
	}

	for _, c := range cases {
		inSmallFile := perClass(c.file(small), small)
		inLargeFile := perClass(c.file(large), large)

		if inLargeFile > 1.5*inSmallFile {
			t.Errorf("%s: %.0f allocations for each class of a file of %d, %.0f in a file of %d: the cost of a method grows with the file", c.name, inLargeFile, large, inSmallFile, small)
		}
	}
}

// A long chain of references is one group, and reading it links each name straight to the name
// the group goes by: the next read does not walk the chain again.
func TestReferenceScan_GroupShortensALongChain(t *testing.T) {
	const links = 50000
	scan := &referenceScan{tied: map[string]string{}}
	for i := 0; i < links; i++ {
		scan.tie(fmt.Sprintf("$a%d", i), fmt.Sprintf("$a%d", i+1))
	}

	group := scan.group("$a0")

	if want := fmt.Sprintf("$a%d", links); group != want {
		t.Errorf("group of $a0 = %s, want %s", group, want)
	}
	for _, name := range []string{"$a0", "$a1", fmt.Sprintf("$a%d", links/2)} {
		if next := scan.tied[name]; next != group {
			t.Errorf("%s is still linked to %s, want %s", name, next, group)
		}
	}
}
