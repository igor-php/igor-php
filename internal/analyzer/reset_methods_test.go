package analyzer

import (
	"os"
	"slices"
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
}
