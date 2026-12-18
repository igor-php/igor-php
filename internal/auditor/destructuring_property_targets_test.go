package auditor

import (
	"testing"

	"github.com/igor-php/igor-php/internal/config"
)

// harbourMasterCases are the calls of HarbourMaster in destructuring_property_targets.php.
var harbourMasterCases = []dependencyCallCase{
	// Written by plain assignments: what the destructurings below must match
	{"firstMoored", callError, "", "setFirstMoored() writes properties of a boat a plain assignment took out of the property"},
	{"flagshipNamedOneByOne", callError, "", "setNamesOneByOne() writes properties of the boat the master holds"},

	// A property of a boat the harbor holds, written by a destructuring
	{"frontMoored", callError, "", "setFrontMoored() writes two properties of the boat"},
	{"secondMoored", callError, "", "setSecondMoored() writes one with list()"},
	{"plannedMoored", callError, "", "setPlannedMoored() writes one with a keyed form"},
	{"nestedMoored", callError, "", "setNestedMoored() writes one in a nested destructuring"},
	{"firstCrewed", callError, "", "setFirstCrewed() writes an entry of a property of the boat"},
	{"takenOutMoored", callError, "", "setTakenOutMoored() writes one through a local another destructuring filled"},
	{"eachMoored", callError, "", "setEachMoored() writes one through the variable of a foreach"},
	{"fleetMoored", callError, "", "setFleetMoored() writes one of a boat a static property holds"},

	// A property of the boat passed, written by a destructuring: the caller's when it passed its own
	{"flagshipNamed", callError, "", "setNames() writes properties of the boat the master holds"},
	{"newcomerNamed", callDropped, "", "setNames() writes properties of a boat built for the call"},

	// Nothing shared is changed
	{"freshMoored", callDropped, "", "setFreshMoored() writes properties of a boat it built"},
	{"options", callDropped, "", "setOptions() writes an entry of its own copy of the options"},
}

func TestResolveDependencyMutations_DestructuringPropertyTargets(t *testing.T) {
	aud := NewAuditor(config.Config{})
	results := auditFixture(t, aud, "destructuring_property_targets.php")
	before := callFindings(results[0].Findings, "HarbourMaster")

	aud.ResolveDependencyMutations(results)

	for _, c := range harbourMasterCases {
		if before[c.method].Severity != "ERROR" {
			t.Errorf("%s: expected the name-based finding before the method is read", c.method)
		}
	}
	assertDependencyCalls(t, results[0].Findings, "HarbourMaster", harbourMasterCases)
}
