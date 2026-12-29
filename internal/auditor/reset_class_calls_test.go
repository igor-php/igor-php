package auditor

import (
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
		{"keptArgument", "ERROR", "", "setStatus() changes an order the service keeps"},
		{"keptVouched", "ERROR", "", "#[WorkerSafe] vouches for the manager, not for the order the caller keeps"},
		{"vouched", callDropped, "", "setRow() is #[WorkerSafe]"},
		{"unvouched", "ERROR", "", "setUnvouched() binds a property by reference, which nothing reports there"},
		{"unread", "WARNING", "", "no implementation to read"},
		{"vouchedProperty", callDropped, "", "the property is #[WorkerSafe]"},
		{"vouchedCaller", callDropped, "", "the calling method is #[WorkerSafe]"},
	})

	var unreset []symbol.Finding
	for _, f := range results[0].Findings {
		if f.Rule == symbol.RuleIncompleteReset {
			unreset = append(unreset, f)
		}
	}
	if len(unreset) != 1 {
		t.Fatalf("expected one IncompleteReset, on a dependency reset() could replace, got %+v", unreset)
	}
	f := unreset[0]
	if f.Property != "unread" || !strings.HasSuffix(f.ContextClass, "ReplaceableFacade") {
		t.Errorf("unexpected finding on %s::$%s", f.ContextClass, f.Property)
	}
	if f.ContextMethod != "first" || !slices.Equal(f.AlsoMethods, []string{"second"}) {
		t.Errorf("methods = %s, %v; want first, [second]", f.ContextMethod, f.AlsoMethods)
	}
}
