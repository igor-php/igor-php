package auditor

import (
	"testing"

	"github.com/igor-php/igor-php/internal/config"
)

// gardenerCases are the calls of GardenerController in destructuring_by_value.php.
var gardenerCases = []dependencyCallCase{
	// Taken out by a plain assignment or a foreach: what the destructurings below must match
	{"firstWatered", callError, "", "setFirstWatered() changes a planter a plain assignment took out of the property"},
	{"firstSoaked", callDropped, "Greenhouse::setFirstSoaked", "setFirstSoaked() calls a setter on that planter, which the class itself is reported for"},
	{"allWatered", callError, "", "setAllWatered() changes each planter of the property in a foreach"},

	// An object a destructuring by value took out of a property
	{"frontWatered", callError, "", "setFrontWatered() writes a property of the first planter"},
	{"frontSoaked", callError, "", "setFrontSoaked() calls a setter on the first planter"},
	{"secondWatered", callError, "", "setSecondWatered() takes the second planter out with list()"},
	{"fernWatered", callError, "", "setFernWatered() takes a planter out by its key"},
	{"benchWatered", callError, "", "setBenchWatered() takes a planter out of a nested destructuring"},
	{"seedlingWatered", callError, "", "setSeedlingWatered() takes a planter out of a static property"},
	{"copyWatered", callError, "", "setCopyWatered() takes a planter out of a local holding the property"},

	// Out of an array literal, each local holds its own element
	{"leadWatered", callError, "", "setLeadWatered() changes the planter the property holds"},
	{"newcomerWatered", callDropped, "", "setNewcomerWatered() changes the planter it built beside the one of the property"},

	// Beside a target that writes a property, the local is still followed
	{"relabeledFrontWatered", callError, "", "setRelabeledFrontWatered() also changes the planter it took out beside $this->labels"},
	{"relabeledSpareWatered", callDropped, "Greenhouse::setRelabeledSpareWatered", "setRelabeledSpareWatered() only changes $this->labels, reported in the class itself"},

	// An object taken out of a parameter is the caller's when the caller handed over its own state
	{"trayWatered", callError, "", "setGivenWatered() changes a planter of the tray the controller holds"},
	{"newcomersWatered", callDropped, "", "setGivenWatered() changes a planter built for the call"},

	// Nothing shared is changed
	{"firstLabel", callDropped, "", "setFirstLabel() gives its local another value"},
	{"spareWatered", callDropped, "", "setSpareWatered() changes a planter the method built"},
	{"frontChecked", callDropped, "", "setFrontChecked() only reads the planter"},
}

func TestResolveDependencyMutations_DestructuringByValue(t *testing.T) {
	aud := NewAuditor(config.Config{})
	results := auditFixture(t, aud, "destructuring_by_value.php")
	before := callFindings(results[0].Findings, "GardenerController")

	aud.ResolveDependencyMutations(results)

	for _, c := range gardenerCases {
		if before[c.method].Severity != "ERROR" {
			t.Errorf("%s: expected the name-based finding before the method is read", c.method)
		}
	}
	assertDependencyCalls(t, results[0].Findings, "GardenerController", gardenerCases)
}
