package auditor

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/igor-php/igor-php/internal/config"
	"github.com/igor-php/igor-php/pkg/symbol"
)

// A service without the kernel.reset tag is reset all the same when a tagged one resets it.
func TestResetThroughOwner(t *testing.T) {
	const stack = "final class Stack { private array $items = []; private array $kept = [];\n" +
		"public function push(object $o): void { $this->items[] = $o; }\n%s\n" +
		"public function reset(): void { $this->items = []; } }"
	tests := []struct {
		name, owner, extra string
		args               []any
		tagged             bool
		want               []string
	}{
		{name: "plain call", owner: "$this->stack->reset();", tagged: true},
		{name: "after its own properties", owner: "$this->cache = []; $this->stack->reset();", tagged: true},
		{name: "owner not reset", owner: "$this->stack->reset();", want: []string{symbol.RuleMissingResetTag, symbol.RuleStateMutation}},
		{name: "under a condition", owner: "if ($this->cache) { $this->stack->reset(); }", tagged: true, want: []string{symbol.RuleMissingResetTag, symbol.RuleStateMutation}},
		{name: "after a return", owner: "if ($this->cache) { return; } $this->stack->reset();", tagged: true, want: []string{symbol.RuleMissingResetTag, symbol.RuleStateMutation}},
		{name: "another method", owner: "$this->stack->push($this);", tagged: true, want: []string{symbol.RuleMissingResetTag, symbol.RuleStateMutation}},
		{name: "two services of the type", owner: "$this->stack->reset();", tagged: true, args: []any{"@stack", "@other_stack"}, want: []string{symbol.RuleMissingResetTag, symbol.RuleStateMutation}},
		{name: "through an alias", owner: "$this->stack->reset();", tagged: true, args: []any{"@stack_alias"}},
		{name: "a property reset() forgets", owner: "$this->stack->reset();", tagged: true, extra: "public function keep(object $o): void { $this->kept[] = $o; }", want: []string{symbol.RuleIncompleteReset}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			ownerFile, stackFile := filepath.Join(dir, "Renderer.php"), filepath.Join(dir, "Stack.php")
			if tt.args == nil {
				tt.args = []any{map[string]any{"type": "service", "id": "stack"}}
			}
			aud := NewAuditor(config.Config{})
			aud.UseFramework(&bridgeBase{
				Framework:   FrameworkSymfony,
				ClassToFile: map[string]string{`App\Renderer`: ownerFile, `App\Stack`: stackFile},
				Container: &symbol.SymfonyContainer{
					Definitions: map[string]symbol.SymfonyService{
						"renderer":    {Class: `App\Renderer`, Shared: true, Resettable: tt.tagged, Arguments: tt.args},
						"stack":       {Class: `App\Stack`, Shared: true},
						"other_stack": {Class: `App\Stack`, Shared: true},
					},
					Aliases: map[string]any{"stack_alias": "stack"},
				},
			})
			aud.SetFileOverride(ownerFile, []byte("<?php\nnamespace App;\nfinal class Renderer { private array $cache = [];\n"+
				"public function __construct(private Stack $stack) {}\npublic function reset(): void { "+tt.owner+" } }"))
			aud.SetFileOverride(stackFile, []byte("<?php\nnamespace App;\n"+fmt.Sprintf(stack, tt.extra)))

			findings, err := aud.Audit(stackFile, nil)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, f := range findings {
				got = append(got, f.Rule)
			}
			if fmt.Sprint(got) != fmt.Sprint(tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}
