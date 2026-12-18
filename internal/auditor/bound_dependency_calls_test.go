package auditor

import (
	"path/filepath"
	"testing"

	"github.com/igor-php/igor-php/internal/analyzer"
	"github.com/igor-php/igor-php/internal/config"
	"github.com/igor-php/igor-php/pkg/symbol"
)

// basketFiles declares an interface with two implementations: NullBasket keeps nothing, MemoryBasket
// flushes a static registry, which no rule reports.
func basketFiles(t *testing.T) map[string]string {
	t.Helper()
	consumer := func(class string) string {
		return `<?php
namespace App\Shop;
class ` + class + ` {
    public function __construct(private BasketInterface $basket) {}
    public function order(): void { $this->basket->addItem('book'); }
}`
	}
	return writeFiles(t, t.TempDir(), map[string]string{
		"BasketInterface.php": `<?php
namespace App\Shop;
interface BasketInterface {
    public function addItem(string $item): void;
}`,
		"NullBasket.php": `<?php
namespace App\Shop;
class NullBasket implements BasketInterface {
    public function addItem(string $item): void {}
}`,
		"MemoryBasket.php": `<?php
namespace App\Shop;
class MemoryBasket implements BasketInterface {
    public function addItem(string $item): void { Registry::flush(); }
}`,
		"ByDefault.php": consumer("ByDefault"),
		"Explicit.php":  consumer("Explicit"),
		"Both.php":      consumer("Both"),
		"Unlisted.php":  consumer("Unlisted"),
	})
}

func auditBasketCalls(t *testing.T, aud *Auditor, paths map[string]string) map[string]string {
	t.Helper()
	var results []symbol.AuditStatus
	for _, name := range []string{"NullBasket.php", "MemoryBasket.php", "ByDefault.php", "Explicit.php", "Both.php", "Unlisted.php"} {
		findings, err := aud.Audit(paths[name], nil)
		if err != nil {
			t.Fatal(err)
		}
		results = append(results, symbol.AuditStatus{FilePath: paths[name], Findings: findings})
	}
	aud.ResolveDependencyMutations(results)
	got := map[string]string{}
	for _, r := range results {
		name := filepath.Base(r.FilePath)
		got[name] = callDropped
		for _, f := range r.Findings {
			if f.Rule == symbol.RuleSingletonMutation {
				got[name] = f.Severity
			}
		}
	}
	return got
}

// The container says which implementation of an interface a service is given: that class is read,
// whatever the other implementations do.
func TestResolveDependencyMutations_ReadsTheClassTheContainerInjects(t *testing.T) {
	paths := basketFiles(t)
	service := func(id string) map[string]any { return map[string]any{"type": "service", "id": id} }
	aud := NewAuditor(config.Config{})
	aud.Symfony = &SymfonyBridge{
		Container: &symbol.SymfonyContainer{
			Definitions: map[string]symbol.SymfonyService{
				"basket.null":        {Class: `App\Shop\NullBasket`, Shared: true},
				"basket.memory":      {Class: `App\Shop\MemoryBasket`, Shared: true},
				`App\Shop\ByDefault`: {Class: `App\Shop\ByDefault`, Shared: true, Arguments: []any{service(`App\Shop\BasketInterface`)}},
				`App\Shop\Explicit`:  {Class: `App\Shop\Explicit`, Shared: true, Arguments: []any{service("basket.memory")}},
				`App\Shop\Both`:      {Class: `App\Shop\Both`, Shared: true, Arguments: []any{service("basket.null"), service("basket.memory")}},
				`App\Shop\Unlisted`:  {Class: `App\Shop\Unlisted`, Shared: true},
			},
			Aliases: map[string]interface{}{`App\Shop\BasketInterface`: "basket.null"},
		},
		ClassToFile: map[string]string{
			`App\Shop\BasketInterface`: paths["BasketInterface.php"],
			`App\Shop\NullBasket`:      paths["NullBasket.php"], `App\Shop\MemoryBasket`: paths["MemoryBasket.php"],
			`App\Shop\ByDefault`: paths["ByDefault.php"], `App\Shop\Explicit`: paths["Explicit.php"],
			`App\Shop\Both`: paths["Both.php"], `App\Shop\Unlisted`: paths["Unlisted.php"],
		},
	}

	got := auditBasketCalls(t, aud, paths)

	for _, c := range []struct{ file, want, why string }{
		{"ByDefault.php", callDropped, "the interface is aliased to the null basket, which keeps nothing"},
		{"Unlisted.php", callDropped, "no argument says otherwise: the service the interface is aliased to is used"},
		{"Explicit.php", callError, "the memory basket is injected instead, and flushes a static registry"},
		{"Both.php", callWarning, "two baskets are injected: which one the property holds is not known"},
	} {
		if got[c.file] != c.want {
			t.Errorf("%s: got %s, want %s (%s)", c.file, got[c.file], c.want, c.why)
		}
	}
}

// Without a container, the object may be any implementation igor audited: one of them making a
// change nothing reports keeps the error.
func TestResolveDependencyMutations_ReadsEveryImplementationWithoutAContainer(t *testing.T) {
	paths := basketFiles(t)
	aud := NewAuditor(config.Config{})

	got := auditBasketCalls(t, aud, paths)

	if got["ByDefault.php"] != callError {
		t.Errorf("got %s, want the error the memory basket earns", got["ByDefault.php"])
	}
}

// The class the container names is read as it is: a subclass overriding the method is another
// service. A binding the container cannot establish, or to a class igor does not audit, leaves the
// name of the method to go by.
func TestReadCall_BoundByTheContainer(t *testing.T) {
	classes := map[string]auditedClass{
		`App\Dep`:   {shape: implementing(`App\Contract`), methods: map[string]analyzer.MethodState{"setx": quiet()}},
		`App\Child`: {parent: `App\Dep`, methods: map[string]analyzer.MethodState{"setx": writing(10)}},
	}
	for _, c := range []struct {
		name  string
		bound boundClass
		want  callVerdict
	}{
		{"the very class, whatever its subclass does", boundClass{class: `App\Dep`, exact: true}, callSettled},
		{"the subclass", boundClass{class: `App\Child`, exact: true}, callChanges},
		{"a class igor does not audit", boundClass{class: `Vendor\Dep`, exact: true}, callUnread},
		{"no class the container can name", boundClass{}, callUnread},
	} {
		t.Run(c.name, func(t *testing.T) {
			aud := auditorOf(classes)
			callee := symbol.CallRef{Class: `App\Contract`, Method: "setX"}

			got := aud.readCall(&callee, c.bound, aud.sourceMarks)

			if got != c.want {
				t.Errorf("got verdict %d, want %d", got, c.want)
			}
		})
	}
}
