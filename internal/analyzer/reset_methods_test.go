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

// reset() often hands the work to a method of the class: what that method empties on every path counts.
func TestResetMethods_DelegateToAMethod(t *testing.T) {
	const head = `<?php
namespace App;
use Symfony\Contracts\Service\ResetInterface;
final class Store implements ResetInterface {
    private array $items = [];
    private ?string $token = null;
    private string $default;
    private string $last = '';
    public function __construct(string $default) { $this->default = $default; }
    public function add(string $item): void { $this->items[] = $item; $this->token = $item; }
    public function remember(string $last): void { $this->last = $last; }
    `
	cases := map[string]struct {
		code string
		want []string // the properties still reported
	}{
		"clears both": {`public function clear(): void { $this->items = []; $this->token = null; }
			public function reset(): void { $this->clear(); $this->last = ''; }`, nil},
		"clears one": {`private function clear(): void { $this->items = []; }
			public function reset(): void { $this->clear(); $this->last = ''; }`, []string{"token"}},
		"empty argument": {`public function setToken(?string $token): void { if ($token) { $this->check($token); } $this->items = []; $this->token = $token; }
			public function reset(): void { $this->setToken(null); $this->last = ''; }`, nil},
		"default argument": {`public function setToken(?string $token = null): void { $this->items = []; $this->token = $token; }
			public function reset(): void { $this->setToken(); $this->last = ''; }`, nil},
		"initial value": {`public function setToken(?string $token): void { $this->items = []; $this->token = $token; }
			public function reset(): void { $this->setToken($this->default); $this->last = ''; }`, nil},
		"another mutable property": {`public function setToken(?string $token): void { $this->items = []; $this->token = $token; }
			public function reset(): void { $this->setToken($this->last); $this->last = ''; }`, []string{"token"}},
		"argument changed by the method": {`public function setToken(?string $token): void { $this->items = []; $token ??= $this->find(); $this->token = $token; }
			public function reset(): void { $this->setToken(null); $this->last = ''; }`, []string{"token"}},
		"argument computed": {`public function setToken(?string $token): void { $this->items = []; $this->token = $token; }
			public function reset(): void { $this->setToken($this->find()); $this->last = ''; }`, []string{"token"}},
		"clears on a condition": {`public function clear(): void { if ($this->default) { $this->items = []; } $this->token = null; }
			public function reset(): void { $this->clear(); $this->last = ''; }`, []string{"items"}},
		"returns before it clears": {`public function clear(): void { if ($this->default) { return; } $this->items = []; $this->token = null; }
			public function reset(): void { $this->clear(); $this->last = ''; }`, []string{"items", "token"}},
		"called on a condition": {`public function clear(): void { $this->items = []; $this->token = null; }
			public function reset(): void { if ($this->default) { $this->clear(); } $this->last = ''; }`, []string{"items", "token"}},
		"called after a return": {`public function clear(): void { $this->items = []; $this->token = null; }
			public function reset(): void { $this->last = ''; if ($this->default) { return; } $this->clear(); }`, []string{"items", "token"}},
		"called on another object": {`public function clear(): void { $this->items = []; $this->token = null; }
			public function reset(): void { $this->other->clear(); $this->last = ''; }`, []string{"items", "token"}},
		"refilled by the next call": {`public function clear(): void { $this->items = []; $this->token = null; }
			private function fill(): void { $this->items[] = 'first'; }
			public function reset(): void { $this->clear(); $this->fill(); $this->last = ''; }`, []string{"items"}},
		"two levels": {`public function clear(): void { $this->empty(); }
			private function empty(): void { $this->items = []; $this->token = null; }
			public function reset(): void { $this->clear(); $this->last = ''; }`, []string{"items", "token"}},
		"back to zero": {`private int $count = 0; private bool $open = false;
			public function open(): void { $this->count++; $this->open = true; }
			public function clear(): void { $this->items = []; $this->token = null; $this->count = 0; $this->open = false; }
			public function reset(): void { $this->clear(); $this->last = ''; }`, nil},
		"refilled on a condition": {`public function clear(): void { $this->items = []; $this->token = null; }
			private function fill(): void { $this->items[] = 'first'; }
			public function reset(): void { $this->clear(); if ($this->default) { $this->fill(); } $this->last = ''; }`, []string{"items"}},
		"refilled through another method": {`public function clear(): void { $this->items = []; $this->token = null; $this->boot(); }
			private function boot(): void { $this->fill(); }
			private function fill(): void { array_push($this->items, 'first'); }
			public function reset(): void { $this->clear(); $this->last = ''; }`, []string{"items"}},
		"emptied again on a condition": {`public function clear(): void { $this->items = []; $this->token = null; }
			public function reset(): void { $this->clear(); if ($this->default) { $this->clear(); } $this->last = ''; }`, nil},
		"entry added to the argument": {`public function setItems(array $items): void { $items[] = $this->find(); $this->items = $items; $this->token = null; }
			public function reset(): void { $this->setItems([]); $this->last = ''; }`, []string{"items"}},
		"argument filled by reference": {`public function setItems(array $items): void { array_push($items, $this->find()); $this->items = $items; $this->token = null; }
			public function reset(): void { $this->setItems([]); $this->last = ''; }`, []string{"items"}},
		"default filled by reference": {`private array $defaults = [];
			public function addDefault(string $item): void { array_push($this->defaults, $item); }
			public function setItems(array $items): void { $this->items = $items; $this->token = null; }
			public function reset(): void { $this->setItems($this->defaults); $this->last = ''; }`, []string{"defaults", "items"}},
		"default changed by a foreach": {`private array $defaults = ['a'];
			public function change(string $item): void { foreach ($this->defaults as &$default) { $default = $item; } }
			public function setItems(array $items): void { $this->items = $items; $this->token = null; }
			public function reset(): void { $this->setItems($this->defaults); $this->last = ''; }`, []string{"defaults", "items"}},
		"main request guard": {`public function clear($event): void { if (!$event->isMainRequest()) { return; } $this->items = []; $this->token = null; }
			public function reset(): void { $this->clear($this->event); $this->last = ''; }`, []string{"items", "token"}},
		"calls itself": {`public function reset(): void { $this->reset(); $this->last = ''; }`, []string{"items", "token"}},
	}
	for name, c := range cases {
		var got []string
		for _, f := range parseAndVisitWithEngine(t, []byte(head+c.code+"\n}"), &mockEngine{}, nil) {
			if f.Rule == symbol.RuleIncompleteReset {
				got = append(got, strings.Split(f.Message, "'")[1])
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: reported %q, want %q", name, got, c.want)
		}
	}
}

// A stale dependency emptied through a method of the class is per-request state too.
func TestResetMethods_DelegateClearsStaleDependency(t *testing.T) {
	code := `<?php
namespace App;
use Symfony\Component\HttpFoundation\Request;
use Symfony\Contracts\Service\ResetInterface;
final class Holder implements ResetInterface {
    private ?Request $request = null;
    public function setRequest(?Request $request): void { %s$this->request = $request; }
    public function reset(): void { $this->setRequest(null); }
}`
	if findings := parseAndVisitWithEngine(t, []byte(strings.Replace(code, "%s", "", 1)), &mockEngine{}, nil); len(findings) != 0 {
		t.Errorf("expected no finding, got %+v", findings)
	}
	kept := strings.Replace(code, "%s", "if ($request) ", 1)
	if findings := parseAndVisitWithEngine(t, []byte(kept), &mockEngine{}, nil); len(findings) == 0 {
		t.Error("setRequest(null) keeps the request: expected a finding")
	}
}

// The calls of one reset method are followed up to a limit, so that a generated file stays fast to read.
func TestResetMethods_DelegationIsBounded(t *testing.T) {
	code := `<?php
namespace App;
use Symfony\Contracts\Service\ResetInterface;
final class Holder implements ResetInterface {
    private array $items = [];
    public function add(string $item): void { $this->items[] = $item; }
    private function noop(): void {}
    private function clear(): void { $this->items = []; }
    public function reset(): void { %s$this->clear(); }
}`
	for calls, want := range map[int]int{maxFollowedResetCalls - 1: 0, maxFollowedResetCalls: 1} {
		src := strings.Replace(code, "%s", strings.Repeat("$this->noop(); ", calls), 1)
		got := 0
		for _, f := range parseAndVisitWithEngine(t, []byte(src), &mockEngine{}, nil) {
			if f.Rule == symbol.RuleIncompleteReset {
				got++
			}
		}
		if got != want {
			t.Errorf("%d calls before clear(): %d findings, want %d", calls, got, want)
		}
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
