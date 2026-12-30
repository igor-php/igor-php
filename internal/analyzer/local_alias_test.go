package analyzer

import (
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// $item = $item->withX() keeps the local linked to the parameter it came from. The link was recorded
// again at each line, which doubled it: a method with some thirty of them, as in API Platform's
// ParameterResourceMetadataCollectionFactory, took all the memory.
func TestMethodState_ReassignedLocalKeepsOneLinkToTheParameter(t *testing.T) {
	code := greenhouse(`foreach ($given as $item) { ` +
		strings.Repeat(`$item = $item->withLabel('fern'); `, 24) + `$item->watered = true; }`)

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	engine := walkForState(code)
	runtime.ReadMemStats(&after)

	if got := engine.states["tend"].MutatedParams; !reflect.DeepEqual(got, []int{0}) {
		t.Errorf("changed parameters = %v, want [0]", got)
	}
	if used := (after.TotalAlloc - before.TotalAlloc) >> 20; used > 32 {
		t.Errorf("following 24 assignments allocated %d MB", used)
	}
}
