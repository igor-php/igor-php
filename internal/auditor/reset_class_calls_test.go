package auditor

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/igor-php/igor-php/internal/config"
	"github.com/igor-php/igor-php/pkg/symbol"
)

// A class with reset() is judged on its calls to a dependency as any other class (#186).
func TestResolveDependencyMutations_InResettableClass(t *testing.T) {
	aud := NewAuditor(config.Config{})
	results := auditFixture(t, aud, "reset_class_dependency_calls.php")
	aud.ResolveDependencyMutations(results)

	assertDependencyCalls(t, results[0].Findings, "FixedFacade", []dependencyCallCase{
		{"clean", callDropped, "", "setStatus() changes only the order it is given"},
		{"freshArgument", callDropped, "", "reset() clears the order it passes"},
		{"unsetArgument", callDropped, "", "reset() unsets the non-nullable order it passes"},
		{"keptArgument", "ERROR", "", "setStatus() changes an order the service keeps"},
		{"nestedArgument", "ERROR", "", "reset() clears $this->order, not the one of the holder"},
		{"keptVouched", "ERROR", "", "#[WorkerSafe] vouches for the manager, not for the order the caller keeps"},
		{"vouched", callDropped, "", "setRow() is #[WorkerSafe]"},
		{"unvouched", "ERROR", "", "setUnvouched() binds a property by reference, which nothing reports there"},
		{"unread", "WARNING", "", "no implementation to read"},
		{"vouchedProperty", callDropped, "", "the property is #[WorkerSafe]"},
		{"vouchedCaller", callDropped, "", "the calling method is #[WorkerSafe]"},
	})

	assertDependencyCalls(t, results[0].Findings, "ConditionalFacade", []dependencyCallCase{
		{"handle", "ERROR", "", "reset() clears the order only under a condition"},
	})

	var unreset []string
	for _, f := range results[0].Findings {
		if f.Rule == symbol.RuleIncompleteReset {
			class := f.ContextClass[strings.LastIndex(f.ContextClass, "\\")+1:]
			unreset = append(unreset, fmt.Sprintf("%s::$%s in %s, also %v", class, f.Property, f.ContextMethod, f.AlsoMethods))
		}
	}
	slices.Sort(unreset)
	want := []string{
		"AnonymousClass::$inner in handle, also []",
		"AssignedFacade::$assigned in replace, also [handle]",
		"AssignedFacade::$manager in replace, also []", // setStatus() changes only the order it is given
		"NestingFacade::$outer in before, also []",
		"ReplaceableFacade::$unread in first, also [second]",
	}
	if !slices.Equal(unreset, want) {
		t.Errorf("IncompleteReset findings:\n%s\nwant:\n%s", strings.Join(unreset, "\n"), strings.Join(want, "\n"))
	}
}
