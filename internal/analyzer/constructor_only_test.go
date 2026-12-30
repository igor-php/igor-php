package analyzer

import (
	"os"
	"strings"
	"testing"

	"github.com/igor-php/igor-php/pkg/symbol"
)

func TestConstructorHelpersFixture(t *testing.T) {
	content, err := os.ReadFile("../../test/fixtures/constructor_helpers.php")
	if err != nil {
		t.Fatal(err)
	}
	reported := map[int]bool{}
	for _, f := range parseAndVisitWithEngine(t, content, &mockEngine{}, nil) {
		if f.Rule == symbol.RuleStateMutation {
			reported[f.Line] = true
		}
	}
	for i, line := range strings.Split(string(content), "\n") {
		if strings.Contains(line, "$this->later =") || strings.Contains(line, "$this->callback =") {
			continue
		}
		if want := strings.Contains(line, "// reported"); reported[i+1] != want {
			t.Errorf("line %d: reported %v, want %v: %s", i+1, reported[i+1], want, strings.TrimSpace(line))
		}
	}
}

// A setter of an immutable date gives back another object, one of \DateTime changes the date.
func TestImmutableDateSettersAreNotMutations(t *testing.T) {
	code := func(class string) []byte {
		return []byte(`<?php
namespace App;
final class Period {
    public function __construct(private ` + class + ` $start) {}
    public function utc(\DateTimeZone $zone): object { return $this->start->setTimezone($zone); }
}`)
	}
	for class, want := range map[string]int{
		`\DateTimeImmutable`:                 0,
		`?\DateTimeImmutable`:                0,
		`\Symfony\Component\Clock\DatePoint`: 0,
		`\Carbon\CarbonImmutable`:            1, // setTestNow() is static
		`\DateTime`:                          1,
		`\DateTimeInterface`:                 1,
		`\Carbon\Carbon`:                     1,
		`DateTimeImmutable`:                  1, // App\DateTimeImmutable
	} {
		if got := parseAndVisitWithEngine(t, code(class), &mockEngine{}, nil); len(got) != want {
			t.Errorf("%s: %d findings, want %d: %+v", class, len(got), want, got)
		}
	}
}

// A per-request value is as stale when a private method of the constructor stores it.
func TestConstructorHelpersKeepStaleValues(t *testing.T) {
	const head = `<?php
namespace App;
use Symfony\Component\HttpFoundation\RequestStack;
final class Locale {
    private ?string $locale;
    `
	for name, c := range map[string]struct {
		code string
		want int
	}{
		"read in the method": {`public function __construct(RequestStack $stack) { $this->init($stack); }
			private function init(RequestStack $stack): void { $this->locale = $stack->getCurrentRequest()?->getLocale(); }`, 1},
		"service without a type": {`public function __construct(RequestStack $stack) { $this->init($stack); }
			private function init($stack): void { $this->locale = $stack->getCurrentRequest()?->getLocale(); }`, 1},
		"read in the constructor": {`public function __construct(RequestStack $stack) { $this->init('a', $stack->getCurrentRequest()?->getLocale()); }
			private function init(string $name, ?string $locale): void { $this->locale = $locale; }`, 1},
		"another argument": {`public function __construct(RequestStack $stack, string $name) { $this->init($name, $stack->getCurrentRequest()?->getLocale()); }
			private function init(string $name, ?string $locale): void { $this->locale = $name; }`, 0},
	} {
		got := 0
		for _, f := range parseAndVisitWithEngine(t, []byte(head+c.code+"\n}"), &mockEngine{}, nil) {
			if f.Rule == symbol.RuleStaleDependency {
				got++
			}
		}
		if got != c.want {
			t.Errorf("%s: %d stale values reported, want %d", name, got, c.want)
		}
	}
}
