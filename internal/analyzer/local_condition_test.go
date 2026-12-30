package analyzer

import (
	"strings"
	"testing"

	"github.com/igor-php/igor-php/pkg/symbol"
)

// A local only holds shared state when the value it is given does: what a condition or a
// comparison reads never ends up in it.
func TestLocalSharedReference_FollowsTheValueNotTheCondition(t *testing.T) {
	for _, c := range []struct {
		name, assign string
		want         bool
	}{
		{"both branches are new objects", `$e = null !== $this->translator ? new A($this->translator->trans('x')) : new B();`, false},
		{"parenthesized branches", `$e = ($this->translator ? (new A()) : (new B()));`, false},
		{"a comparison gives a boolean", `$e = $this->translator === $o;`, false},
		{"a shared branch", `$e = $o ? new A() : $this->translator;`, true},
		{"a shared first branch", `$e = $o ? $this->translator : new A();`, true},
		{"a short ternary gives its condition", `$e = $this->translator ?: new A();`, true},
		{"a null coalescing gives its left side", `$e = $this->translator ?? new A();`, true},
		{"a null coalescing gives its right side", `$e = $o ?? $this->translator;`, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			code := `<?php
namespace App;
class Checker {
    public function __construct(private ?Translator $translator = null) {}
    public function check($o): void {
        ` + c.assign + `
        $e->setUser($o);
    }
}`
			got := false
			for _, f := range ruleFindings(t, code, symbol.RuleSingletonMutation) {
				got = got || strings.Contains(f.Message, "($e)")
			}
			if got != c.want {
				t.Errorf("%s: reported = %v, want %v", c.assign, got, c.want)
			}
		})
	}
}

// A copy of shared state in one branch still leads to it.
func TestLocalSharedReference_KeepsTheWrapperOfABranch(t *testing.T) {
	findings := ruleFindings(t, `<?php
namespace App;
class Checker {
    public function __construct(private Holder $holder) {}
    public function check($o): void {
        $e = $o ? clone $this->holder : new Holder();
        $e->queue->push($o);
    }
}`, symbol.RuleSingletonMutation)
	if len(findings) != 1 || !strings.Contains(findings[0].Message, "($e)") {
		t.Errorf("got %v, want the change made through $e", findings)
	}
}
