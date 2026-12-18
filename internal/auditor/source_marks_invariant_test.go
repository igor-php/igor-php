package auditor

import (
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/igor-php/igor-php/internal/config"
)

// unmarkedChanges lists the methods of the fixtures that hold a change carrying no mark, by what
// that write is: no rule reports or exempts it, so a call that reaches it stays an error.
var unmarkedChanges = map[string][]string{
	"a global declaration, whatever the method does with the variable": {
		`global_state.php App\Service\TenantContext::viaGlobalKeyword`,
		`global_state.php App\Service\TenantContext::readsOnly`,
		`global_state.php App\Service\TenantContext::closureScope`,
		`global_state.php App\Service\TenantCache::clear`,
		`global_state.php App\Service\ScopeEdgeCases::destructuring`,
		`global_state.php App\Service\ScopeEdgeCases::nestedFunction`,
		`global_state.php App\Service\ScopeEdgeCases::arrowFunctionCapturesByValue`,
		`global_state.php App\Service\ScopeEdgeCases::unsetDropsTheBinding`,
		`global_state.php App\Service\ScopeEdgeCases::conditionalUnsetKeepsTheBinding`,
		`global_state.php App\Service\CallableEdgeCases::referenceCapture`,
		`global_state.php App\Service\ReferenceEdgeCases::entryReference`,
		`global_state.php App\Service\ReferenceEdgeCases::rebinding`,
		`global_state.php App\Service\ReferenceEdgeCases::conditionalRebinding`,
	},
	"a reference bound to $GLOBALS: the rule reports the writes made through it": {
		`global_state.php App\Service\ReferenceEdgeCases::aliasOfAGlobal`,
		`destructuring_by_reference.php App\Seating\SeatingPlan::setHouseRule`,
	},
	"a property, static or not, bound to a local by =& or by a destructuring by reference": {
		`destructuring_by_reference.php App\Seating\SeatingPlan::setFrontRow`,
		`destructuring_by_reference.php App\Seating\SeatingPlan::setFirstRow`,
		`destructuring_by_reference.php App\Seating\SeatingPlan::addToSection`,
		`destructuring_by_reference.php App\Seating\SeatingPlan::setSecondRow`,
		`destructuring_by_reference.php App\Seating\SeatingPlan::setCornerSeat`,
		`destructuring_by_reference.php App\Seating\SeatingPlan::setFirstAisle`,
		`destructuring_by_reference.php App\Seating\SeatingPlan::addToGate`,
		`destructuring_by_reference.php App\Seating\SeatingPlan::setSecondAisle`,
		`destructuring_by_reference.php App\Seating\SeatingPlan::setAisleSide`,
	},
	"a first-class callable of a function that changes the process: nothing is called": {
		`global_state.php App\Service\CallableEdgeCases::callables`,
	},
	"a global written by reset()": {
		`global_state.php App\Service\TenantContext::reset`,
	},
	"a property unset by reset()": {
		`inheritance_reset_test.php App\Service\AbstractParentAdapter::reset`,
		`unset_test.php UnsetService::reset`,
	},
	"an inherited property written by a class that resets itself": {
		`dependency_mutation_at_source.php App\Parcels\SortingDesk::addSeen`,
		`inheritance_reset_test.php App\Service\ConcreteChildAdapter::setSale`,
		`inheritance_reset_test.php App\Service\ConcreteChildAdapterWithLocalLeak::setSale`,
	},
	"a readonly property assigned": {
		`readonly_test.php App\Service\SafeReadonlyService::doSomething`,
		`readonly_test.php App\Service\MixedService::update`,
		`readonly_test.php App\Service\MixedService::setId`,
	},
	"an entry written in the object a readonly property holds": {
		`dependency_mutation_at_source.php App\Parcels\Pigeonholes::setSlot`,
	},
	"$this handed to a callable or to a function": {
		`closure_retention.php App\Closure\Transactions::wrap`,
		`unsafe_restore.php App\Service\UnsafeRestores::formatBatch`,
	},
	"a property written through a local that holds $this": {
		`stateless_dependency_calls.php App\Stateless\AliasWriter::setValue`,
	},
	"an entry added to a local copy of a property": {
		`closure_retention.php App\Closure\Edges::viaCopy`,
	},
	"a static method of another class called": {
		`dependency_mutation_at_source.php App\Parcels\LocalePicker::setFromHeader`,
		`dependency_mutation_at_source.php App\Parcels\LocalePicker::setCounted`,
		`dependency_mutation_at_source.php App\Parcels\LocalePicker::setLater`,
		`dependency_mutation_at_source.php App\Parcels\MixedWriter::setFlushed`,
		`stateless_dependency_calls.php App\Stateless\CacheWrapper::clearCache`,
	},
	"a method called on what a dependency returns, or on an object taken out of a property": {
		`dependency_mutation_at_source.php App\Parcels\ArchiveClerk::setFiled`,
		`stateless_dependency_calls.php App\Stateless\QueueHolder::setCurrent`,
	},
	"an object a property holds, written through the variable of a foreach or of an array_walk() closure": {
		`writes_without_assignment.php App\Playlists\Library::setAllPlayed`,
		`writes_without_assignment.php App\Playlists\Library::setAllArchived`,
		`destructuring_by_value.php App\Greenhouse\Greenhouse::setAllWatered`,
		`destructuring_property_targets.php App\Harbor\Harbor::setEachMoored`,
	},
	"an object a property holds, changed through a local that an assignment or a destructuring by value filled": {
		`destructuring_by_value.php App\Greenhouse\Greenhouse::setFirstWatered`,
		`destructuring_by_value.php App\Greenhouse\Greenhouse::setFrontWatered`,
		`destructuring_by_value.php App\Greenhouse\Greenhouse::setFrontSoaked`,
		`destructuring_by_value.php App\Greenhouse\Greenhouse::setSecondWatered`,
		`destructuring_by_value.php App\Greenhouse\Greenhouse::setFernWatered`,
		`destructuring_by_value.php App\Greenhouse\Greenhouse::setBenchWatered`,
		`destructuring_by_value.php App\Greenhouse\Greenhouse::setSeedlingWatered`,
		`destructuring_by_value.php App\Greenhouse\Greenhouse::setCopyWatered`,
		`destructuring_by_value.php App\Greenhouse\Greenhouse::setLeadWatered`,
		`destructuring_by_value.php App\Greenhouse\Greenhouse::setRelabeledFrontWatered`,
		`destructuring_property_targets.php App\Harbor\Harbor::setFirstMoored`,
		`destructuring_property_targets.php App\Harbor\Harbor::setFrontMoored`,
		`destructuring_property_targets.php App\Harbor\Harbor::setSecondMoored`,
		`destructuring_property_targets.php App\Harbor\Harbor::setPlannedMoored`,
		`destructuring_property_targets.php App\Harbor\Harbor::setNestedMoored`,
		`destructuring_property_targets.php App\Harbor\Harbor::setFirstCrewed`,
		`destructuring_property_targets.php App\Harbor\Harbor::setTakenOutMoored`,
		`destructuring_property_targets.php App\Harbor\Harbor::setFleetMoored`,
	},
	"a mutator called on the DateTime an own method returns": {
		`stateless_dependency_calls.php App\Stateless\ExpiryClock::setClosingTime`,
	},
	"a method of a dependency called by a dynamic name": {
		`stateless_dependency_calls.php App\Stateless\DynamicOptions::setOption`,
	},
	"a static variable declared in a closure the method returns": {
		`fresh_locals_and_closure_statics.php App\Fresh\Image::resolveOnce`,
	},
}

// unmarkedFixtureChanges audits every fixture and names the methods holding a change that carries
// no mark, in lower case. Constructors are left out: the rules skip their writes.
func unmarkedFixtureChanges(t *testing.T) map[string]bool {
	t.Helper()
	fixtures, err := filepath.Glob("../../test/fixtures/*.php")
	if err != nil || len(fixtures) == 0 {
		t.Fatalf("no fixture found: %v", err)
	}
	unmarked := map[string]bool{}
	for _, fixture := range fixtures {
		aud := NewAuditor(config.Config{})
		auditFixture(t, aud, filepath.Base(fixture))
		for class, methods := range aud.methodStates {
			for method, state := range methods {
				if method == "__construct" {
					continue
				}
				for _, at := range state.Changes {
					if aud.sourceMarks[class].Writes[at] == 0 {
						unmarked[strings.ToLower(filepath.Base(fixture)+" "+class+"::"+method)] = true
					}
				}
			}
		}
	}
	return unmarked
}

// A rule that reports a write elsewhere than where the summary locates the change leaves that
// change without a mark, and the call that reaches it silently stays an error. Every change of
// the fixtures therefore carries a mark, or is listed with what the write is.
func TestSourceMarks_EveryChangeIsMarkedOrListed(t *testing.T) {
	listed := map[string]string{}
	for why, methods := range unmarkedChanges {
		for _, method := range methods {
			listed[strings.ToLower(method)] = why
		}
	}

	unmarked := unmarkedFixtureChanges(t)

	var unlisted, stale []string
	for method := range unmarked {
		if _, ok := listed[method]; !ok {
			unlisted = append(unlisted, method)
		}
	}
	for method, why := range listed {
		if !unmarked[method] {
			stale = append(stale, method+" ("+why+")")
		}
	}
	sort.Strings(unlisted)
	sort.Strings(stale)
	for _, method := range unlisted {
		t.Errorf("%s holds a change with no mark: align the rule and the summary, or list it in unmarkedChanges", method)
	}
	for _, method := range stale {
		t.Errorf("%s is listed in unmarkedChanges, but every change it makes carries a mark", method)
	}
}
