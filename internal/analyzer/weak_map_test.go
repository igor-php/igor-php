package analyzer

import (
	"os"
	"strings"
	"testing"

	"github.com/igor-php/igor-php/pkg/symbol"
)

// A \WeakMap drops an entry with its key: only a key that ends with the request makes it safe.
func TestWeakMapFixture(t *testing.T) {
	for _, fixture := range []string{"weak_map.php", "weak_map_documented_keys.php"} {
		t.Run(fixture, func(t *testing.T) { checkWeakMapFixture(t, fixture) })
	}
}

func checkWeakMapFixture(t *testing.T, fixture string) {
	t.Helper()
	content, err := os.ReadFile("../../test/fixtures/" + fixture)
	if err != nil {
		t.Fatal(err)
	}
	engine := &mockEngine{methodReturnTypes: map[string]string{
		`Symfony\Component\HttpKernel\Event\RequestEvent::getRequest`:     `Symfony\Component\HttpFoundation\Request`,
		`Symfony\Component\HttpKernel\Event\RequestEvent::eventOrManager`: `Symfony\Component\HttpKernel\Event\RequestEvent|Doctrine\ORM\EntityManagerInterface`,
	}}
	reported := map[int]bool{}
	for _, f := range parseAndVisitWithEngine(t, content, engine, nil) {
		if f.Rule == symbol.RuleStateMutation {
			reported[f.Line] = true
		}
	}
	for i, line := range strings.Split(string(content), "\n") {
		if want := strings.Contains(line, "// reported"); reported[i+1] != want {
			t.Errorf("line %d: reported %v, want %v: %s", i+1, reported[i+1], want, strings.TrimSpace(line))
		}
	}
}

// In a resettable class, reset() that replaces the map resets it, and a map with other keys stays due.
func TestWeakMapInResettableClass(t *testing.T) {
	code := `<?php
namespace App;
use Symfony\Component\HttpFoundation\Request;
use Symfony\Contracts\Service\ResetInterface;
final class Listener implements ResetInterface {
    private \WeakMap $byRequest;
    private \WeakMap $byObject;
    private \WeakMap $cleared;
    public function on(Request $request, object $key): void {
        $this->byRequest[$request] = true;
        $this->byObject[$key] = true;
        $this->cleared[$key] = true;
    }
    public function reset(): void { $this->cleared = new \WeakMap(); }
}`
	var got []string
	for _, f := range parseAndVisitWithEngine(t, []byte(code), &mockEngine{}, nil) {
		got = append(got, f.Message)
	}
	if want := "Property 'byObject' of Listener is mutated but not reset in reset()."; len(got) != 1 || got[0] != want {
		t.Errorf("got %q, want only %q", got, want)
	}
}
