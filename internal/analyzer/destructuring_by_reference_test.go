package analyzer

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/igor-php/igor-php/pkg/symbol"
)

func seatingPlan(body string) string {
	return `<?php
namespace App;
final class Plan {
    private array $rows = [];
    private $label;
    private $queue;
    private static array $aisles = [];
    public function seat(array $names): void { ` + body + ` }
}`
}

// A destructuring that binds a local by reference is a reference assignment under another
// spelling: [&$first] = $this->rows is $first = &$this->rows[0]. The summary counts the binding as
// a change, and follows the bound local, exactly as it does for =&.
func TestMethodState_DestructuringByReferenceBindsLikeAReferenceAssignment(t *testing.T) {
	cases := []struct {
		name, body string
		want       int
	}{
		{"a reference assignment, the model", `$first = &$this->rows[0]; $first = 'changed';`, 1},
		{"short form", `[&$first] = $this->rows; $first = 'changed';`, 1},
		{"keyed, then an entry written", `['north' => &$cell] = $this->rows; $cell[] = 'changed';`, 2},
		{"list()", `list(&$first) = $this->rows; $first = 'changed';`, 1},
		{"nested", `[[&$cell]] = $this->rows; $cell = 'changed';`, 1},
		{"after a skipped element", `[, &$second] = $this->rows; $second = 'changed';`, 1},
		{"an entry of the property", `[&$seat] = $this->rows['north']; $seat = 'changed';`, 1},
		{"beside a property written by the same destructuring", `[&$first, $this->label] = $this->rows;`, 2},
		{"an entry of a local", `[&$names['front']] = $this->rows;`, 1},

		{"static property, short form", `[&$first] = self::$aisles; $first = 'changed';`, 1},
		{"static property, keyed, then an entry written", `['left' => &$side] = static::$aisles; $side[] = 'changed';`, 2},
		{"static property, list()", `list(&$first) = self::$aisles; $first = 'changed';`, 1},
		{"static property, nested", `[[&$side]] = self::$aisles; $side = 'changed';`, 1},

		{"written in a loop before it is bound", `foreach ($names as $name) { $slot[] = $name; [&$slot] = $this->rows; }`, 2},
		{"a reference to an entry of a local, then given shared state, the model", `$slot = &$names[0]; $slot = $this->queue; $names[0]->push('late');`, 1},
		{"a local bound to a local, then given shared state", `[&$slot] = $names; $slot = $this->queue; $names[0]->push('late');`, 1},

		// A copy is not a reference, and binding a local to a local changes nothing by itself
		{"by value", `[$first] = $this->rows; $first = 'changed';`, 0},
		{"by value, keyed", `['north' => $cell] = $this->rows; $cell = 'changed';`, 0},
		{"by value, nested", `[[$cell]] = $this->rows; $cell = 'changed';`, 0},
		{"a local bound to a local", `[&$first] = $names; $first = 'changed';`, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code := seatingPlan(c.body)

			engine := walkForState(code)
			got := len(engine.states["seat"].Changes)

			if got != c.want {
				t.Errorf("got %d changes, want %d", got, c.want)
			}
		})
	}
}

// No rule reports the binding where it is made: its change carries no mark, so the call that
// reaches it keeps its finding, as for =&.
func TestSourceMarks_DestructuringByReferenceCarriesNoMark(t *testing.T) {
	cases := map[string]string{
		"a reference assignment, the model": `$first = &$this->rows[0]; $first = 'changed';`,
		"short form":                        `[&$first] = $this->rows; $first = 'changed';`,
		"static property":                   `[&$first] = self::$aisles; $first = 'changed';`,
	}
	want := []SourceMark{0}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			code := seatingPlan(body)

			engine := walkForState(code)
			got := changeMarks(engine, `App\Plan`, "seat")

			if !reflect.DeepEqual(got, want) {
				t.Errorf("marks of its changes = %v, want %v", got, want)
			}
		})
	}
}

// The property a destructuring writes keeps its own mark when the same destructuring also binds
// a local by reference: the finding on the property does not answer for the binding.
func TestSourceMarks_DestructuringByReferenceBesideAReportedProperty(t *testing.T) {
	code := seatingPlan(`[&$first, $this->label] = $this->rows;`)
	want := []SourceMark{0, SourceReported}

	engine := walkForState(code)
	got := changeMarks(engine, `App\Plan`, "seat")

	if !reflect.DeepEqual(got, want) {
		t.Errorf("marks of its changes = %v, want %v", got, want)
	}
}

// A destructuring that binds a property, a static property or an entry of a superglobal by
// reference writes that target, which its own rule reports: the binding adds no change of its
// own, whatever it is bound to.
func TestSourceMarks_DestructuringByReferenceOfStateIsReportedOnItsTarget(t *testing.T) {
	cases := map[string]string{
		"a property bound to a property":          `[&$this->label] = $this->rows;`,
		"a static property bound to a property":   `[&self::$aisles] = $this->rows;`,
		"a superglobal entry bound to a property": `[&$_SESSION['seat']] = $this->rows;`,
		"a property bound to a global variable":   `[&$this->label] = $GLOBALS['hosts'];`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			code := seatingPlan(body)

			engine := walkForState(code)
			got := changeMarks(engine, `App\Plan`, "seat")

			if len(got) == 0 {
				t.Fatal("no change recorded")
			}
			for _, mark := range got {
				if mark != SourceReported {
					t.Fatalf("marks of its changes = %v, want reported ones only", got)
				}
			}
		})
	}
}

// ['TENANT' => &$tenant] = $_ENV aliases an entry of the process environment, as
// $tenant = &$_ENV['TENANT'] does: it is not a read.
func TestSuperglobal_DestructuringByReferenceIsNotARead(t *testing.T) {
	cases := []struct {
		name, body string
		want       int
	}{
		{"a reference assignment, the model", `$tenant = &$_ENV['TENANT']; $tenant = 'acme';`, 1},
		{"keyed", `['TENANT' => &$tenant] = $_ENV; $tenant = 'acme';`, 1},
		{"an entry, short form", `[&$first] = $_ENV['HOSTS']; $first = 'acme';`, 1},
		{"list()", `list('TENANT' => &$tenant) = $_ENV; $tenant = 'acme';`, 1},
		{"nested", `['HOSTS' => [&$first]] = $_ENV; $first = 'acme';`, 1},

		{"by value, keyed", `['TENANT' => $tenant] = $_ENV; $tenant = 'acme';`, 0},
		{"by value, an entry", `[$first] = $_ENV['HOSTS']; $first = 'acme';`, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code := seatingPlan(c.body)

			got := len(ruleFindings(t, code, symbol.RuleSuperglobalsUsage))

			if got != c.want {
				t.Errorf("got %d findings, want %d", got, c.want)
			}
		})
	}
}

// A local bound by a destructuring to an entry of a global variable is another name of it, as one
// bound by =&: what is written through it is written to the global scope.
func TestStateMutation_DestructuringByReferenceBindsGlobals(t *testing.T) {
	cases := []struct {
		name, body string
		want       []string
	}{
		{"a reference assignment, the model", `$first = &$GLOBALS['rules'][0]; $first = 'quiet';`, []string{"Mutation of global variable '$first' in Plan::seat()"}},
		{"an entry of $GLOBALS", `[&$first] = $GLOBALS['rules']; $first = 'quiet';`, []string{"Mutation of global variable '$first' in Plan::seat()"}},
		{"a declared global, keyed", `global $rules; ['door' => &$rule] = $rules; $rule[] = 'quiet';`, []string{"Mutation of global variable '$rule' in Plan::seat()"}},
		{"nested", `[[&$deep]] = $GLOBALS['rules']; $deep = 'quiet';`, []string{"Mutation of global variable '$deep' in Plan::seat()"}},

		{"by value", `[$first] = $GLOBALS['rules']; $first = 'quiet';`, []string{}},
		{"a local destructured by reference", `[&$first] = $names; $first = 'quiet';`, []string{}},

		// Bound again to a local, the name leaves the global scope, as with =&
		{"rebound to a local, the model", `$first = &$GLOBALS['rules'][0]; $local = [0]; $first = &$local[0]; $first = 'quiet';`, []string{}},
		{"rebound to a local", `[&$first] = $GLOBALS['rules']; $local = [0]; [&$first] = $local; $first = 'quiet';`, []string{}},
		{"a declared global rebound to a local", `global $rules; [&$rules] = $names; $rules[] = 'quiet';`, []string{}},
		{"rebound in a branch only", `[&$first] = $GLOBALS['rules']; if ($names) { [&$first] = $names; } $first = 'quiet';`, []string{"Mutation of global variable '$first' in Plan::seat()"}},
		{"an entry of the global bound to a local", `[&$first] = $GLOBALS['rules']; $local = [0]; [&$first[0]] = $local;`, []string{"Mutation of global variable '$first' in Plan::seat()"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code := seatingPlan(c.body)

			got := stateMessages(t, code)

			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

// Each line of the fixture says whether a rule must report it where it is written.
func TestDestructuringByReference_Fixture(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "test", "fixtures", "destructuring_by_reference.php"))
	if err != nil {
		t.Fatalf("failed to read fixture: %v", err)
	}
	findings := append(stateFindings(t, string(content)), ruleFindings(t, string(content), symbol.RuleSuperglobalsUsage)...)

	annotated, missed, unexpected := annotationMismatches(string(content), findings)

	if annotated == 0 {
		t.Fatal("the fixture annotates no line")
	}
	if len(missed) != 0 || len(unexpected) != 0 {
		t.Errorf("lines not reported: %q\nlines reported by mistake: %q", missed, unexpected)
	}
}
