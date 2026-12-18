package auditor

import (
	"testing"

	"github.com/igor-php/igor-php/internal/config"
)

// usherCases are the calls of UsherController in destructuring_by_reference.php.
var usherCases = []dependencyCallCase{
	// Bound by a reference assignment: what the destructurings below must match
	{"frontRow", callError, "", "setFrontRow() binds a local to a row with =&"},

	// A property bound by a destructuring by reference
	{"firstRow", callError, "", "setFirstRow() binds a local to the first row"},
	{"section", callError, "", "addToSection() binds a local to a section by its key, and appends to it"},
	{"secondRow", callError, "", "setSecondRow() binds a local to the second row with list()"},
	{"cornerSeat", callError, "", "setCornerSeat() binds a local to a seat of a nested destructuring"},

	// A static property bound the same way
	{"firstAisle", callError, "", "setFirstAisle() binds a local to the first aisle"},
	{"gate", callError, "", "addToGate() binds a local to a gate by its key, and appends to it"},
	{"secondAisle", callError, "", "setSecondAisle() binds a local to the second aisle with list()"},
	{"aisleSide", callError, "", "setAisleSide() binds a local to a side of a nested destructuring"},

	// A global variable: the binding keeps the call, the write through the local is reported
	{"houseRule", callError, "SeatingPlan::setHouseRule", "setHouseRule() binds a local to an entry of a global variable"},

	// The process environment: the binding is reported on the superglobal, in the class
	{"venue", callDropped, "SeatingPlan::setVenue", "setVenue() binds a local to an entry of $_ENV and only assigns that local"},

	// A destructuring by value only writes copies
	{"copiedRow", callDropped, "", "setCopiedRow() writes a copy of the first row"},
	{"copiedVenue", callDropped, "", "setCopiedVenue() writes a copy of an entry of $_ENV"},
	{"copiedHouseRule", callDropped, "", "setCopiedHouseRule() writes a copy of an entry of a global variable"},
}

func TestResolveDependencyMutations_DestructuringByReference(t *testing.T) {
	aud := NewAuditor(config.Config{})
	results := auditFixture(t, aud, "destructuring_by_reference.php")
	before := callFindings(results[0].Findings, "UsherController")

	aud.ResolveDependencyMutations(results)

	for _, c := range usherCases {
		if before[c.method].Severity != "ERROR" {
			t.Errorf("%s: expected the name-based finding before the method is read", c.method)
		}
	}
	assertDependencyCalls(t, results[0].Findings, "UsherController", usherCases)
}
