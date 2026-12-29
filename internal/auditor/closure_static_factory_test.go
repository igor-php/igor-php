package auditor

import (
	"path/filepath"
	"testing"

	"github.com/igor-php/igor-php/internal/config"
	"github.com/igor-php/igor-php/pkg/symbol"
)

// A local returned by a static factory has the declared return type of that factory (#187).
func TestResolveClosureLeaks_LocalFromAStaticFactory(t *testing.T) {
	aud := NewAuditor(config.Config{})
	// Registry and Untyped are declared below the class using them
	aud.IndexClassFiles([]string{filepath.Join("..", "..", "test", "fixtures", "closure_static_factory.php")})
	results := auditFixture(t, aud, "closure_static_factory.php")

	// The closure nested in the body is passed to array_map(), not to mapPage()
	reported := map[string]int{}
	for _, f := range results[0].Findings {
		if f.Rule == symbol.RuleClosureStateLeak {
			reported[f.ContextMethod]++
		}
	}
	if reported["fromStaticFactory"] != 1 {
		t.Errorf("fromStaticFactory: %d findings before the method is read, want 1", reported["fromStaticFactory"])
	}

	aud.ResolveClosureLeaks(results)
	got := closureLeaks(results[0].Findings)
	for _, c := range []struct{ method, want, why string }{
		{"fromStaticFactory", "", "fromList() returns Rows, whose mapPage() is #[WorkerSafe]"},
		{"fromSelf", "", "self::wrap() returns Rows"},
		{"fromNew", "", "a new object is not shared"},
		{"fromMethodReturnType", "", "createRows() returns Rows"},
		{"kept", "ERROR", "Registry::fromList() returns static, and keepPage() stores the closure"},
		{"reassigned", "WARNING", "Untyped::fromList() declares no type: the previous one is forgotten"},
		{"keptPastClosure", "ERROR", "the $rows of a closure is another variable"},
		{"replacedByReference", "WARNING", "the closure may have replaced $rows"},
		{"keptInAssignment", "ERROR", "the right side reads the previous $rows"},
		{"replacedByProperty", "WARNING", "the property declares no type"},
		{"replacedByCall", "WARNING", "untypedRows() declares no type"},
		{"dynamic", "WARNING", "$class::fromList() names no class"},
	} {
		if got[c.method] != c.want {
			t.Errorf("%s: got %q, want %q (%s)", c.method, got[c.method], c.want, c.why)
		}
	}
}
