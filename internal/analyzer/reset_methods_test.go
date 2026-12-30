package analyzer

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/igor-php/igor-php/pkg/symbol"
)

func TestResetMethods_NamedByTheKernelResetTag(t *testing.T) {
	content, err := os.ReadFile("../../test/fixtures/kernel_reset_tag_method.php")
	if err != nil {
		t.Fatal(err)
	}
	engine := &mockEngine{
		definedServices: map[string]bool{`App\Reset\NotTagged`: true},
		resetMethods: map[string][][]string{
			`App\Reset\TalentFactory`:   {{"onClear"}},
			`App\Reset\LineBuffer`:      {{"clear"}},
			`App\Reset\TwoTags`:         {{"clearA", "clearB"}},
			`App\Reset\Delegates`:       {{"onClear"}},
			`App\Reset\ReturnsReset`:    {{"onClear"}},
			`App\Reset\TwoServices`:     {{"clearA"}, {"clearB"}},
			`App\Reset\LeavesEarly`:     {{"onClear"}},
			`App\Reset\CatchesItsThrow`: {{"onClear"}},
			`App\Reset\CatchesAnother`:  {{"onClear"}},
			`App\Reset\Forgets`:         {{"onClear"}},
			`App\Reset\WrongMethod`:     {{"onClear"}},
			`App\Reset\MaybeDelegates`:  {{"onClear"}},
		},
	}

	var unreset, mutations []string
	for _, f := range parseAndVisitWithEngine(t, content, engine, nil) {
		switch f.Rule {
		case symbol.RuleIncompleteReset:
			unreset = append(unreset, f.Message)
		case symbol.RuleStateMutation:
			mutations = append(mutations, f.Message)
		default:
			t.Errorf("unexpected finding: %s", f.Message)
		}
	}
	wantUnreset := []string{
		"Property 'names' of Forgets is mutated but not reset in onClear().",
		"Property 'items' of WrongMethod is mutated but not reset in onClear().",
		"Property 'items' of MaybeDelegates is mutated but not reset in onClear().",
		"Property 'items' of LeavesEarly is mutated but not reset in onClear().",
		"Property 'items' of CatchesAnother is mutated but not reset in onClear().",
		"Property 'a' of TwoServices is mutated but not reset in clearB().",
	}
	if !slices.Equal(unreset, wantUnreset) {
		t.Errorf("IncompleteReset = %q, want %q", unreset, wantUnreset)
	}
	wantMutations := []string{
		"Mutation of state 'items' in NotTagged::onClear()",
		"Mutation of state 'items' in NotTagged::add()",
	}
	if !slices.Equal(mutations, wantMutations) {
		t.Errorf("StateMutation = %q, want %q", mutations, wantMutations)
	}
}

// A stale dependency emptied by the tagged method is per-request state, as with reset().
func TestResetMethods_ClearStaleDependency(t *testing.T) {
	code := []byte(`<?php
namespace App;
use Symfony\Component\HttpFoundation\Request;
final class Holder {
    private ?Request $request = null;
    public function onClear(): void { $this->request = null; }
    public function on(Request $r): void { $this->request = $r; }
}`)
	engine := &mockEngine{resetMethods: map[string][][]string{`App\Holder`: {{"onClear"}}}}
	if findings := parseAndVisitWithEngine(t, code, engine, nil); len(findings) != 0 {
		t.Errorf("expected no finding, got %+v", findings)
	}

	unsetCode := []byte(`<?php
namespace App;
use Symfony\Component\HttpFoundation\Request;
final class UnsetHolder {
    private Request $request;
    public function onClear(): void { unset($this->request); }
    public function on(Request $r): void { $this->request = $r; }
}`)
	unsetEngine := &mockEngine{resetMethods: map[string][][]string{`App\UnsetHolder`: {{"onClear"}}}}
	if findings := parseAndVisitWithEngine(t, unsetCode, unsetEngine, nil); len(findings) != 0 {
		t.Errorf("expected no finding when non-nullable property is unset, got %+v", findings)
	}
}

// The calls on a dependency are judged against the tagged method too (#186).
func TestResetMethods_DependencyCalls(t *testing.T) {
	code := []byte(`<?php
namespace App;
final class Facade {
    private ?Order $order = null;
    private Manager $manager;
    public function onClear(): void { $this->order = null; }
    public function handle(Order $order): void {
        $this->order = $order;
        $this->manager->setStatus($this->order);
    }
}`)
	engine := &mockEngine{resetMethods: map[string][][]string{`App\Facade`: {{"onClear"}}}}
	findings := parseAndVisitWithEngine(t, code, engine, nil)
	if len(findings) != 1 {
		t.Fatalf("expected one finding, got %+v", findings)
	}
	f := findings[0]
	if f.Property != "manager" || f.ResetMethod != "onClear" || !strings.Contains(f.Message, "not reset in onClear()") {
		t.Errorf("unexpected finding: %+v", f)
	}
	if f.Callee == nil || len(f.Callee.SharedArgs) != 0 {
		t.Errorf("onClear() clears the order: it is not shared, got %+v", f.Callee)
	}
}

// A tag may name a method the class does not have (on-invalid="ignore"): Symfony then skips the
// service, and its state stays reported.
func TestResetMethods_MissingMethodResetsNothing(t *testing.T) {
	code := []byte(`<?php
namespace App;
final class Breaker {
    private array $failures = [];
    public function fail(string $service): void { $this->failures[] = $service; }
}`)
	engine := &mockEngine{resetMethods: map[string][][]string{`App\Breaker`: {{"reset"}}}}
	findings := parseAndVisitWithEngine(t, code, engine, nil)
	if len(findings) != 1 || findings[0].Rule != symbol.RuleIncompleteReset {
		t.Errorf("expected one IncompleteReset finding, got %+v", findings)
	}
}
