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
