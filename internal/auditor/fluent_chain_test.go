package auditor

import (
	"testing"

	"github.com/igor-php/igor-php/internal/config"
	"github.com/igor-php/igor-php/pkg/symbol"
)

// RouterListener restores the request context in one fluent chain of eight setters: one
// statement, one finding. Another statement, or another dependency, keeps its own.
func TestDropStatelessDependencyCalls_OneFindingPerFluentChain(t *testing.T) {
	mutation := func(line int, dep string) symbol.Finding {
		return symbol.Finding{
			Rule: symbol.RuleSingletonMutation, Line: line, ContextClass: `App\RouterListener`, ContextMethod: "onKernelFinishRequest",
			Message: "Mutation detected on an injected dependency ($this->" + dep + "). Risk of State Leak in a worker.",
		}
	}
	results := []symbol.AuditStatus{{Findings: []symbol.Finding{
		mutation(102, "context"), mutation(102, "context"), mutation(102, "context"),
		mutation(102, "router"),
		mutation(110, "context"),
		{Rule: symbol.RuleStateMutation, Line: 102, ContextClass: `App\RouterListener`, ContextMethod: "onKernelFinishRequest"},
	}}}
	NewAuditor(config.Config{}).DropStatelessDependencyCalls(results)

	if got := len(results[0].Findings); got != 4 {
		t.Errorf("want the chain reported once (4 findings in all), got %d: %+v", got, results[0].Findings)
	}
}
