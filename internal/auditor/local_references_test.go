package auditor

import (
	"testing"

	"github.com/igor-php/igor-php/internal/config"
)

// A dependency method that binds one local to another by reference keeps nothing while both only
// hold what it built: the call loses its finding. A reference tied to a parameter the caller
// shares, or to a local that may hold shared state, keeps it.
func TestResolveDependencyMutations_ReferencesBetweenLocals(t *testing.T) {
	aud := NewAuditor(config.Config{})
	results := auditFixture(t, aud, "local_references.php")
	cases := []dependencyCallCase{
		{"stages", callDropped, "", "addStages() appends to an array it built, through a reference to it"},
		{"plainStages", callDropped, "", "addPlainStages() appends to an array it built"},
		{"marker", callError, "", "addMarker() stores in a property of its bound marker, which may be a reference to shared state"},
		{"paintedMarker", callDropped, "", "addPaintedMarker() hands the painter a marker it built: the painter only changes that marker"},
		{"counted", callError, "", "addCounted() hands its bound local to count(): igor does not follow a bound local into a function"},
		{"noted", callDropped, "", "addNoted() appends to an array it built, through a reference written after a comment"},
		{"tally", callDropped, "", "addTally() fills a local holding null, through a reference to it"},

		{"detour", callError, "", "addDetour() binds a local a branch may have replaced with the current waypoints"},
		{"lateDetour", callError, "", "addLateDetour() binds a local a branch may replace with the current waypoints afterwards"},
		{"loopedDetour", callError, "", "addLoopedDetour() binds a local its loop replaces with the current waypoints"},
		{"throughAlias", callError, "", "addThroughAlias() puts the current waypoints in its local through the reference"},
		{"eachStop", callError, "", "addEachStop() loops over the current waypoints with the local it bound"},
		{"toGiven", callError, "", "addToGiven() writes to the waypoints it is given through a reference"},
		{"toRebound", callError, "", "addToRebound() binds its local to the log it is given, then appends to it"},
		{"onEachTurn", callError, "", "addOnEachTurn() binds its local to the waypoints it is given at the end of its loop"},
		{"toMarkerOf", callError, "", "addToMarkerOf() puts the marker it is given in its local through the reference"},
		{"toFirstList", callError, "", "addToFirstList() puts the current waypoints in an entry of its list through the reference"},
		{"toQueue", callError, "", "addToQueue() stores the current waypoints through one name and changes them through the other"},
		{"toCrate", callError, "", "addToCrate() stores the waypoints it is given through one name and changes them through the other"},
		{"surveyed", callError, "", "addSurveyed() hands the waypoints it is given to a helper that a branch may have replaced with a collection"},
		{"branches", callError, "", "addBranches() walks down an array it built through references to its entries, which igor does not follow"},
		{"toStage", callError, "", "addToStage() changes the waypoints it put in an entry through a reference to that entry"},
		{"toCopy", callError, "", "addToCopy() replaces an entry through a copy of its array, which shares the entry a reference is bound to"},
		{"toEachSlot", callError, "", "addToEachSlot() replaces each entry of its bound local in a loop by reference"},
		{"byName", callError, "", "addByName() replaces its bound local through a variable named at runtime"},
		{"fromFile", callError, "", "addFromFile() includes a file, which runs with its locals"},
		{"withProbe", callError, "", "addWithProbe() replaces its bound local in the arguments of an anonymous class"},
		{"extracted", callError, "", "addExtracted() lets extract() replace its bound local"},
		{"evaluated", callError, "", "addEvaluated() evaluates code, which runs with its locals"},
		{"throughVars", callError, "", "addThroughVars() replaces its bound local through get_defined_vars(), which shares it"},
		{"loaded", callError, "", "addLoaded() hands its bound local to a method that replaces it by reference"},
		{"reloaded", callError, "", "addReloaded() hands its bound local to a static method that replaces it by reference"},
		{"restocked", callError, "", "addRestocked() hands its bound local to a function that replaces it by reference"},
		{"swapped", callError, "", "addSwapped() spreads its bound local into a method that replaces its entries by reference"},
		{"pinned", callError, "", "addPinned() stores the current waypoints in a property of its bound local, then changes them"},
		{"stocked", callError, "", "addStocked() stores the log of the trail in an entry of its bound local, then appends to it"},
		{"deepStocked", callError, "", "addDeepStocked() stores the log of the trail two entries deep in its bound local, then appends to it"},
		{"givenPin", callError, "", "addGivenPin() stores the waypoints it is given in a property of its bound local, then changes them"},
		{"givenStock", callError, "", "addGivenStock() stores the log it is given in an entry of its bound local, then appends to it"},
		{"merged", callError, "", "addMerged() merges the log of the trail into its bound local with +=, then appends to it"},
		{"defaulted", callError, "", "addDefaulted() assigns the log of the trail to its bound local with ??=, then appends to it"},
		{"toSession", callError, "", "addToSession() writes to the session through a local bound to it"},
		{"throughCopy", callError, "", "addThroughCopy() stores the current waypoints through another local holding the same object"},
		{"throughEach", callError, "", "addThroughEach() stores the current waypoints in the objects a loop takes from its bound local"},
		{"kept", callError, "", "addKept() hands the current waypoints to a method of its bound local, then changes them"},
		{"onShelf", callError, "", "addOnShelf() writes below a property of its bound local: the marker its constructor took"},
		{"toPost", callError, "", "addToPost() labels the marker its bound signposts hand out for a slot"},
		{"post", callError, "", "addPost() stores in a slot of its bound signposts, which keep it in shared state"},
		{"nestedPost", callError, "", "addNestedPost() stores in a slot of the signposts an entry of its bound local holds"},
		{"cratedPost", callError, "", "addCratedPost() stores in a slot of the signposts its bound local is built with"},
		{"fromPost", callError, "", "addFromPost() reads a slot of the signposts an entry of its bound local holds, which files a marker in shared state"},
		{"turnCount", callError, "", "addTurnCount() counts the turnstile an entry of its bound local holds, which adds to the mileage of the depot"},
		{"turnReading", callError, "", "addTurnReading() reads a property of that turnstile, which adds to the mileage of the depot"},
		{"turnText", callError, "", "addTurnText() appends to the turnstile an entry of its bound local holds, which adds to the mileage of the depot"},
		{"cratedLog", callError, "", "addCratedLog() builds its bound local with the log of the trail, then appends to it"},
		{"notes", callDropped, "", "addNotes() appends a string it wrote to a string in an entry of its bound array"},
		{"stampedNote", callError, "", "addStampedNote() appends the turnstile it is given to a string, which adds to the mileage of the depot"},
		{"bareStages", callError, "", "addBareStages() stores what count() returns, which may be a function of its namespace"},
		{"bareSized", callError, "", "addBareSized() hands its bound local to sizeof(), which may be a function of its namespace"},
		{"callable", callError, "", `addCallable() binds a local that holds the closure \count(...) gives`},
		{"offset", callError, "", "addOffset() writes a turnstile to an offset of its bound string, which adds to the mileage of the depot"},
		{"gateLabel", callError, "", "addGateLabel() returns the turnstile an entry of its bound local holds as a string"},
		{"quoted", callError, "", "addQuoted() stores a string that holds the turnstile it is given"},
		{"keyed", callError, "", "addKeyed() stores an array whose key holds the turnstile it is given"},
		{"measured", callError, "", "addMeasured() stores the length of a turnstile it built"},
		{"countedGate", callError, "", "addCountedGate() stores the count of the turnstile it is given"},
		{"countedEntry", callError, "", "addCountedEntry() stores the count of an entry of the array it is given, which may be a turnstile"},
		{"recounted", callError, "", "addRecounted() stores the count of a parameter it replaced with the turnstile it is given"},
		{"regated", callError, "", "addRegated() stores the count of a parameter it handed to the loader, which replaces it with a turnstile"},
		{"gateSlot", callError, "", "addGateSlot() stores under a key that holds the turnstile it is given"},
		{"namedStage", callDropped, "", "addNamedStage() stores a string under the name it is given, in its bound array"},
		{"scores", callDropped, "", "addScores() stores numbers and a boolean in its bound array"},
		{"firstScore", callDropped, "", "addFirstScore() returns an entry of its bound array"},
		{"joinedGate", callError, "", "addJoinedGate() hands sprintf() its bound local with the turnstile it is given"},
		{"spreadGates", callError, "", "addSpreadGates() hands sprintf() the entries of the array it is given"},
		{"ownPost", callError, "", "addOwnPost() stores in an entry of a local bound to $this"},
		{"slotMarker", callError, "", "addSlotMarker() stores in a property of the marker an entry of its bound local holds"},
		{"markers", callError, "", "addMarkers() stores a marker it built in an entry of its bound array: a new object is not a value igor follows there"},
		{"mileage", callError, "", "addMileage() stores in a property of its bound odometer: a reference to the mileage of the depot"},
		{"entryMileage", callError, "", "addEntryMileage() stores in the same property of an odometer two entries deep in its bound local"},
		{"moreMileage", callError, "", "addMoreMileage() adds to that property of its bound odometer"},
		{"leg", callError, "", "addLeg() stores in an entry of a property of its bound odometer: a reference to the legs of the depot"},
		{"withoutMileage", callError, "", "addWithoutMileage() unsets a property of its bound odometer"},
		{"throughLegs", callError, "", "addThroughLegs() writes through a reference to a property of its bound odometer"},
		{"advanced", callError, "", "addAdvanced() calls a method of the odometer an entry of its bound local holds, which writes the mileage of the depot"},
		{"passed", callError, "", "addPassed() calls a method of the waypoints its bound local holds"},
	}
	before := callFindings(results[0].Findings, "TrailController")
	for _, c := range cases {
		if before[c.method].Severity != "ERROR" {
			t.Fatalf("%s: expected the name-based finding before the method is read", c.method)
		}
	}

	aud.ResolveDependencyMutations(results)

	assertDependencyCalls(t, results[0].Findings, "TrailController", cases)
}

// A bound local that holds what a function of the application returns keeps the finding, even when
// the function goes by the name of one PHP has: only the function of PHP is known to return a scalar.
func TestResolveDependencyMutations_BoundLocalHoldsWhatAShadowedFunctionReturns(t *testing.T) {
	aud := NewAuditor(config.Config{})
	results := auditFixture(t, aud, "local_references_shadowed.php")
	cases := []dependencyCallCase{
		{"definedHere", callError, "", "addDefinedHere() binds what a count() the file defines returns"},
		{"importedAs", callError, "", "addImportedAs() binds what a function imported as sizeof() returns"},
		{"importedInGroup", callError, "", "addImportedInGroup() binds what a strlen() imported in a group returns"},
		{"qualified", callError, "", "addQualified() binds what a count() named with its namespace returns"},
		{"counted", callDropped, "", `addCounted() only stores what \count(), the function of PHP, returns`},
		{"labelled", callDropped, "", "addLabelled() only stores what sprintf() returns, which the file imports from PHP"},
	}

	aud.ResolveDependencyMutations(results)

	assertDependencyCalls(t, results[0].Findings, "CairnController", cases)
}

// A method that calls extract() or get_defined_vars() under the name the file imports it with
// keeps the finding: the function still reaches the bound locals by name. count() imported under
// another name still only gives a number, in the code that follows the import.
func TestResolveDependencyMutations_BoundLocalInAMethodThatCallsAnImportedFunction(t *testing.T) {
	aud := NewAuditor(config.Config{})
	results := auditFixture(t, aud, "local_references_aliased.php")
	cases := []dependencyCallCase{
		{"loadedLocals", callError, "", "addLoadedLocals() calls extract(), imported as loadLocals()"},
		{"unpackedLocals", callError, "", `addUnpackedLocals() calls extract(), imported as unpackLocals() with a leading \`},
		{"spreadLocals", callError, "", "addSpreadLocals() calls extract(), the second import of a list"},
		{"importedLocals", callError, "", "addImportedLocals() calls extract(), which the file imports from PHP"},
		{"measuredLocals", callError, "", "addMeasuredLocals() calls extract(), imported as strlen()"},
		{"fromAllLocals", callError, "", "addFromAllLocals() calls get_defined_vars(), imported as allLocals()"},
		{"tallied", callDropped, "", "addTallied() only stores what count() returns, imported as tally()"},
	}

	early := []dependencyCallCase{
		{"earlyCensus", callError, "", "addEarlyCensus() binds what census() returns, ahead of the import that makes it count()"},
		{"earlyCount", callError, "", "addEarlyCount() binds what count() returns, ahead of the import of the count() of PHP"},
	}

	aud.ResolveDependencyMutations(results)

	assertDependencyCalls(t, results[0].Findings, "LogController", cases)
	assertDependencyCalls(t, results[0].Findings, "EarlyController", early)
}

// A constructor that promotes a parameter keeps the finding of the caller that runs it again
// through a setter, whatever the reference it makes: to the parameter, taken by reference or by
// value, or between two of its locals.
func TestResolveDependencyMutations_BoundLocalTiedToAPromotedParameter(t *testing.T) {
	aud := NewAuditor(config.Config{})
	results := auditFixture(t, aud, "local_references_promoted.php")
	cases := []dependencyCallCase{
		{"sharedEntries", callError, "", "setEntries() runs a constructor that appends to the parameter it promotes by reference, through a local bound to it"},
		{"ownEntries", callError, "", "setEntries() runs a constructor that binds a local to the parameter it promotes by value"},
		{"stampedEntries", callError, "", "setEntries() runs a constructor again, which replaces the property it promotes: igor does not read that write"},
		{"mirroredEntries", callError, "", "setEntries() runs a constructor again, which ties the property it promotes to the variable it is given"},
	}

	aud.ResolveDependencyMutations(results)

	assertDependencyCalls(t, results[0].Findings, "LogbookController", cases)
}

// In a file with no namespace, or in the block of the global one, an unqualified count() is the
// function of PHP. In a namespace it may be a function declared elsewhere, which keeps the finding,
// unless the block or the namespace itself imports it from PHP.
func TestResolveDependencyMutations_BoundLocalHoldsWhatAFunctionOutsideANamespaceReturns(t *testing.T) {
	cases := []struct {
		fixture    string
		controller string
		calls      []dependencyCallCase
	}{
		{"local_references_global.php", "RootController", []dependencyCallCase{
			{"rootStages", callDropped, "", "addRootStages() only stores what count() returns, in a file with no namespace"},
			{"rootRestocked", callError, "", "addRootRestocked() binds what a function imported as sizeof() returns"},
			{"rootRelative", callError, "", `addRootRelative() calls namespace\extract(), the extract() of PHP in a file with no namespace`},
		}},
		{"local_references_blocks.php", "PlainController", []dependencyCallCase{
			{"plainBlockStages", callDropped, "", "addPlainBlockStages() only stores what count() returns, in the block of the global namespace"},
		}},
		{"local_references_blocks.php", "BlockController", []dependencyCallCase{
			{"sized", callError, "", "addSized() binds what a sizeof() another block of its namespace declares returns"},
			{"trimmed", callError, "", "addTrimmed() binds what a trim() it declares in its namespace returns"},
			{"blockCounted", callError, "", "addBlockCounted() binds what count() returns, which only another block of the namespace imports"},
		}},
		{"local_references_blocks.php", "ImportingController", []dependencyCallCase{
			{"blockImported", callDropped, "", "addBlockImported() only stores what count() returns, which its block imports from PHP"},
		}},
		{"local_references_namespaces.php", "FirstController", []dependencyCallCase{
			{"firstStages", callDropped, "", "addFirstStages() only stores what count() returns, which its namespace imports from PHP"},
		}},
		{"local_references_namespaces.php", "SecondController", []dependencyCallCase{
			{"secondStages", callError, "", "addSecondStages() binds what count() returns, which only the namespace above imports"},
		}},
		{"local_references_namespaces.php", "ThirdController", []dependencyCallCase{
			{"thirdStages", callDropped, "", "addThirdStages() only stores what count() returns, which its namespace imports from PHP as the first one does"},
		}},
	}

	for _, c := range cases {
		aud := NewAuditor(config.Config{})
		results := auditFixture(t, aud, c.fixture)

		aud.ResolveDependencyMutations(results)

		assertDependencyCalls(t, results[0].Findings, c.controller, c.calls)
	}
}
