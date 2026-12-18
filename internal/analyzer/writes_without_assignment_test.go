package analyzer

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/igor-php/igor-php/pkg/symbol"
	sitter "github.com/tree-sitter/go-tree-sitter"
	php "github.com/tree-sitter/tree-sitter-php/bindings/go"
)

// stateFindings runs the visitor on code and returns its state mutation findings.
func stateFindings(t *testing.T, code string) []symbol.Finding {
	t.Helper()
	return ruleFindings(t, code, symbol.RuleStateMutation)
}

func ruleFindings(t *testing.T, code, rule string) []symbol.Finding {
	t.Helper()
	content := []byte(code)
	p := sitter.NewParser()
	_ = p.SetLanguage(sitter.NewLanguage(php.LanguagePHP()))
	tree := p.Parse(content, nil)
	defer tree.Close()
	v := NewVisitor(content, &mockEngine{})
	v.Walk(tree.RootNode())
	var out []symbol.Finding
	for _, f := range v.Findings() {
		if f.Rule == rule {
			out = append(out, f)
		}
	}
	return out
}

// A property handed to a built-in that takes a reference, iterated by reference, or losing an
// entry, is written as surely as one assigned.
func TestStateMutation_WritesWithoutAssignment(t *testing.T) {
	items := "Mutation of state 'items' in Loader::load()"
	c := "Mutation of state 'c' in Loader::load()"
	static := "Mutation of state 'static::$s' in Loader::load()"
	cases := []struct {
		name, body string
		want       []string
	}{
		{"sorted in place", `sort($this->items);`, []string{items}},
		{"pushed", `array_push($this->items, $key);`, []string{items}},
		{"popped", `array_pop($this->items);`, []string{items}},
		{"filled by preg_match()", `preg_match('/x/', $key, $this->items);`, []string{items}},
		{"filled through a named argument", `parse_str($key, result: $this->items);`, []string{items}},
		{"an entry sorted", `sort($this->items[$key]);`, []string{items}},
		{"a static property sorted", `sort(self::$s);`, []string{static}},
		{"read by a built-in", `preg_match($this->a, $key); in_array($key, $this->items); count($this->items);`, []string{}},
		{"a copy sorted", `$copy = $this->items; sort($copy);`, []string{}},
		{"walked by reference", `array_walk($this->items, function (&$item) { $item = trim($item); });`, []string{items}},
		{"walked by a callback igor cannot read", `array_walk($this->items, $key);`, []string{items}},
		{"walked by value", `array_walk($this->items, function ($item) use ($key) { echo $item, $key; });`, []string{}},
		{"walked by value by an arrow function", `array_walk($this->items, fn ($item) => strlen($item));`, []string{}},
		{"walked by value by a named callback", `array_walk(callback: function ($item) { echo $item; }, array: $this->items);`, []string{}},
		{"walked by an unread callback, a closure as its argument", `array_walk($this->items, $key, fn () => null);`, []string{items}},
		{"walked by a first-class callable", `array_walk($this->items, trim(...));`, []string{items}},
		{"walked by unpacked arguments", `array_walk($this->items, ...$data);`, []string{items}},
		{"extracted into references", `extract($this->items, EXTR_REFS);`, []string{items}},
		{"extracted into references among other flags", `extract($this->items, EXTR_PREFIX_ALL | EXTR_REFS, 'p');`, []string{items}},
		{"extracted with flags held in a variable", `$flags = EXTR_REFS; extract($this->items, $flags);`, []string{items}},
		{"extracted with flags named and held in a variable", `extract(flags: $key, array: $this->items);`, []string{items}},
		{"extracted with unpacked arguments", `extract($this->items, ...$data);`, []string{items}},
		{"extracted into copies", `extract($this->items);`, []string{}},
		{"extracted into copies with other flags", `extract($this->items, EXTR_SKIP | \EXTR_PREFIX_ALL, 'p');`, []string{}},

		{"iterated by reference", `foreach ($this->items as &$item) { $item = trim($item); }`, []string{items}},
		{"iterated by reference with a key", `foreach ($this->items as $k => &$item) { $item = trim($item); }`, []string{items}},
		{"a static property iterated by reference", `foreach (self::$s as &$item) { $item = trim($item); }`, []string{static}},
		{"iterated by value", `foreach ($this->items as $item) { echo $item; }`, []string{}},
		{"a parameter iterated by reference", `foreach ($data as &$row) { $row = trim($row); }`, []string{}},

		{"an entry removed", `unset($this->items[$key]);`, []string{items}},
		{"a nested entry removed", `unset($this->items[$key]['at']);`, []string{items}},
		{"two entries removed", `unset($this->c[$key], $this->items[$key]);`, []string{c, items}},
		{"an entry of a static property removed", `unset(self::$s[$key]);`, []string{static}},
		{"an entry of a parameter removed", `unset($data[$key]);`, []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := stateMessages(t, loader(tc.body))

			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// The finding sits on the property itself, not on the call or the statement around it: that is
// where the summary of the method locates the change.
func TestStateMutation_WritesWithoutAssignmentAreReportedOnTheProperty(t *testing.T) {
	cases := []struct {
		name, body string
		line       int
	}{
		{"by-reference argument", "array_push(\n            $this->items,\n            $key\n        );", 8},
		{"loop by reference", "foreach (\n            $this->items as &$item\n        ) { $item = trim($item); }", 8},
		{"entry removed", "unset(\n            $this->items[$key]\n        );", 8},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			findings := stateFindings(t, loader(tc.body))

			if len(findings) != 1 {
				t.Fatalf("got %d findings, want 1: %+v", len(findings), findings)
			}
			if findings[0].Line != tc.line || findings[0].Snippet != "$this->items" {
				t.Errorf("reported at line %d on %q, want line %d on \"$this->items\"", findings[0].Line, findings[0].Snippet, tc.line)
			}
		})
	}
}

func shelf(header, members string) string {
	return `<?php
namespace App;
use Igor\WorkerSafe;
use Symfony\Contracts\Service\ResetInterface;
` + header + ` {
    private array $items = [];
    ` + members + `
}`
}

const threeWrites = `sort($this->items); foreach ($this->items as &$item) { $item = trim($item); } unset($this->items[$key]);`

// The three forms go through the same exemptions as an assignment.
func TestStateMutation_WritesWithoutAssignmentKeepTheExemptions(t *testing.T) {
	cases := []struct {
		name, code string
		want       []string
	}{
		{"in the constructor", shelf(`class Shelf`, `public function __construct(string $key) { `+threeWrites+` }`), []string{}},
		{"in reset()", shelf(`class Shelf implements ResetInterface`, `public function reset(): void { $key = 0; `+threeWrites+` }`), []string{}},
		{"in a class that resets the property", shelf(`class Shelf implements ResetInterface`,
			`public function fill(string $key): void { `+threeWrites+` }
    public function reset(): void { $this->items = []; }`), []string{}},
		{"in a class that forgets to reset the property", shelf(`class Shelf implements ResetInterface`,
			`public function fill(string $key): void { `+threeWrites+` }
    public function reset(): void { }`), []string{"Property 'items' of Shelf is mutated but not reset in reset()."}},
		{"in a reset() that empties nothing", shelf(`class Shelf implements ResetInterface`,
			`public function fill(string $key): void { $this->items[] = $key; }
    public function reset(): void { $key = 0; `+threeWrites+` }`), []string{"Property 'items' of Shelf is mutated but not reset in reset()."}},
		{"in a #[WorkerSafe] method", shelf(`class Shelf`, `#[WorkerSafe]
    public function fill(string $key): void { `+threeWrites+` }`), []string{}},
		{"in a #[WorkerSafe] class", shelf(`#[WorkerSafe]
class Shelf`, `public function fill(string $key): void { `+threeWrites+` }`), []string{}},
		{"on a #[WorkerSafe] property", shelf(`class Shelf`, `#[WorkerSafe]
    private array $seen = [];
    public function fill(string $key): void { sort($this->seen); foreach ($this->seen as &$item) { $item = trim($item); } unset($this->seen[$key]); }`), []string{}},
		{"on lines marked @igor-ignore", shelf(`class Shelf`, `public function fill(string $key): void {
        // @igor-ignore
        sort($this->items);
        // @igor-ignore
        foreach ($this->items as &$item) { $item = trim($item); }
        // @igor-ignore
        unset($this->items[$key]);
    }`), []string{}},
		{"under @igor-ignore, spread over several lines", shelf(`class Shelf`, `public function fill(string $key): void {
        // @igor-ignore
        preg_match(
            '/x/',
            $key,
            $this->items
        );
        // @igor-ignore
        unset(
            $this->items[$key],
            $this->items[$key . 'x']
        );
        // @igor-ignore
        foreach (
            $this->items as &$item
        ) { $item = trim($item); }
    }`), []string{}},
		{"in a readonly class", shelf(`final readonly class Shelf`, `public function fill(string $key): void { `+threeWrites+` }`), []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := stateMessages(t, tc.code)

			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// A pop or an entry removed in a finally block takes back what the method added, whichever way it
// added it. On a property the method never writes it takes nothing back: it shortens the property
// for good.
func TestStateMutation_FinallyCleanupOnlyCoversWhatTheMethodAdded(t *testing.T) {
	items := "Mutation of state 'items' in Loader::load()"
	static := "Mutation of state 'static::$s' in Loader::load()"
	cases := []struct {
		name, body string
		want       []string
	}{
		{"appended then popped", `$this->items[] = $key; try { return $key; } finally { array_pop($this->items); }`, []string{}},
		{"pushed then popped", `array_push($this->items, $key); try { return $key; } finally { array_pop($this->items); }`, []string{}},
		{"unshifted then shifted", `array_unshift($this->items, $key); try { return $key; } finally { array_shift($this->items); }`, []string{}},
		{"popped only", `try { return $key; } finally { array_pop($this->items); }`, []string{items}},
		{"sorted then popped", `sort($this->items); try { return $key; } finally { array_pop($this->items); }`, []string{items}},
		{"popped then put back whole", `$saved = $this->items; try { return $key; } finally { array_pop($this->items); $this->items = $saved; }`, []string{items}},
		{"appended then popped in a closure", `return function () use ($key) { $this->items[] = $key; try { return $key; } finally { array_pop($this->items); } };`, []string{}},
		{"appended in a closure then popped", `$add = function () use ($key) { $this->items[] = $key; }; try { return $add(); } finally { array_pop($this->items); }`, []string{items}},

		{"pushed in the try then popped", `try { $this->items[] = $key; return $key; } finally { array_pop($this->items); }`, []string{}},
		{"pushed by array_push() in the try then popped", `try { /* scope */ array_push($this->items, $key); return $key; } finally { array_pop($this->items); }`, []string{}},
		{"pushed in the try after a call then popped", `try { $key(); $this->items[] = $key; } finally { array_pop($this->items); }`, []string{items}},
		{"pushed in the try what a call returns then popped", `try { $this->items[] = trim($key); return $key; } finally { array_pop($this->items); }`, []string{items}},
		{"appended once then popped twice", `$this->items[] = $key; try { return $key; } finally { array_pop($this->items); array_pop($this->items); }`, []string{items}},
		{"appended once then popped by two try blocks", `$this->items[] = $key; try { echo $key; } finally { array_pop($this->items); } try { return $key; } finally { array_pop($this->items); }`, []string{items}},
		{"appended twice then popped twice", `$this->items[] = $key; $this->items[] = $data; try { return $key; } finally { array_pop($this->items); array_pop($this->items); }`, []string{}},
		{"replaced then popped", `$this->items = [$key]; try { return $key; } finally { array_pop($this->items); }`, []string{items}},
		{"pushed then shifted", `array_push($this->items, $key); try { return $key; } finally { array_shift($this->items); }`, []string{items}},
		{"unshifted then popped", `array_unshift($this->items, $key); try { return $key; } finally { array_pop($this->items); }`, []string{items}},
		{"appended then removed under a key", `$this->items[] = $key; try { return $key; } finally { unset($this->items[$key]); }`, []string{items, items}},
		{"pushed and popped under the same condition", `if ($key) { $this->items[] = $key; } try { return $key; } finally { if ($key) { array_pop($this->items); } }`, []string{}},
		{"pushed then popped under a condition", `$this->items[] = $key; try { return $key; } finally { if ($key) { array_pop($this->items); } }`, []string{}},
		{"pushed and popped in each turn of a loop", `foreach ($data as $row) { $this->items[] = $row; try { echo $row; } finally { array_pop($this->items); } }`, []string{}},
		{"pushed under a condition then popped", `if ($key) { array_push($this->items, $key); } try { return $key; } finally { array_pop($this->items); }`, []string{items}},
		{"pushed under a condition in the try then popped", `try { if ($key) { $this->items[] = $key; } return $key; } finally { array_pop($this->items); }`, []string{items}},
		{"pushed under a condition rewritten before the pop", `if ($key) { $this->items[] = $key; } $key = true; try { return $key; } finally { if ($key) { array_pop($this->items); } }`, []string{items}},
		{"pushed in a loop then popped once", `foreach ($data as $row) { $this->items[] = $row; } try { return $key; } finally { array_pop($this->items); }`, []string{items}},
		{"pushed once then popped in each turn of a loop", `$this->items[] = $key; foreach ($data as $row) { try { echo $row; } finally { array_pop($this->items); } }`, []string{items}},
		{"pushed in the other branch", `if ($key) { $this->items[] = $key; } else { try { return $key; } finally { array_pop($this->items); } }`, []string{items}},
		{"pushed in another try then popped", `try { $this->items[] = $key; } catch (\Exception $e) { } try { return $key; } finally { array_pop($this->items); }`, []string{items}},
		{"pushed in a catch then popped", `try { echo $key; } catch (\Exception $e) { $this->items[] = $key; } finally { array_pop($this->items); }`, []string{items}},
		{"pushed after the try", `try { echo $key; } finally { array_pop($this->items); } $this->items[] = $key;`, []string{items}},
		{"a static property appended then popped", `self::$s[] = $key; try { return $key; } finally { array_pop(static::$s); }`, []string{static}},
		{"a static property popped only", `try { return $key; } finally { array_pop(self::$s); }`, []string{static}},

		{"appended under a key then popped", `$this->items[$key][] = $key; try { return $key; } finally { array_pop($this->items[$key]); }`, []string{items}},
		{"set under a key then removed", `$this->items[$key] = true; try { return $key; } finally { unset($this->items[$key]); }`, []string{items}},
		{"counted under a key then removed", `$this->items[$key]++; try { return $key; } finally { unset($this->items[$key]); }`, []string{items, items}},
		{"set under a key then another key removed", `$this->items[$key] = true; try { return $key; } finally { unset($this->items[$data]); }`, []string{items, items}},
		{"set under a key then popped", `$this->items[$key] = [$key]; try { return $key; } finally { array_pop($this->items); }`, []string{items}},
		{"appended under a key then the property popped", `$this->items[$key][] = $key; try { return $key; } finally { array_pop($this->items); }`, []string{items}},
		{"popped under a key only", `try { return $key; } finally { array_pop($this->items[$key]); }`, []string{items}},
		{"removed under a key only", `try { return $key; } finally { unset($this->items[$key]); }`, []string{items}},
		{"set under a key then removed in a closure", `return function () use ($key) { $this->items[$key] = true; try { return $key; } finally { unset($this->items[$key]); } };`, []string{items}},
		{"set under a key, removed by a closure built in finally", `$this->items[$key] = true; try { return $key; } finally { $undo = function () use ($key) { unset($this->items[$key]); }; }`, []string{items, items}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := stateMessages(t, loader(tc.body))

			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// Each of these writes is marked where the summary locates the change, so a method calling into
// the class does not report it a second time.
func TestSourceMarks_WritesWithoutAssignmentAreMarkedWhereTheyChange(t *testing.T) {
	code := `<?php
namespace App;
class Shelf {
    private array $items = [];
    private array $stack = [];
    private static array $cache = [];
    public function sorted(): void { sort($this->items); }
    public function pushed(string $item): void { array_push($this->items, $item); }
    public function matched(string $item): void { preg_match('/x/', $item, $this->items); }
    public function looped(): void { foreach ($this->items as &$item) { $item = trim($item); } }
    public function removed(string $key): void { unset($this->items[$key]); }
    public function removedStatic(string $key): void { unset(self::$cache[$key]); }
    public function poppedOnly(callable $work): mixed { try { return $work(); } finally { array_pop($this->stack); } }
    public function scoped(string $scope, callable $work): mixed {
        array_push($this->stack, $scope);
        try { return $work(); } finally { array_pop($this->stack); }
    }
    public function keyed(string $key, callable $work): mixed {
        $this->items[$key] = true;
        try { return $work(); } finally { unset($this->items[$key]); }
    }
    public function nested(string $key, callable $work): mixed {
        $this->items[$key][] = $work;
        try { return $work(); } finally { array_pop($this->items[$key]); }
    }
    public function removedOnly(string $key, callable $work): mixed { try { return $work(); } finally { unset($this->items[$key]); } }
    public function guarded(bool $on, string $scope, callable $work): mixed {
        if ($on) { array_push($this->stack, $scope); }
        try { return $work(); } finally { array_pop($this->stack); }
    }
    public function twice(string $scope, callable $work): mixed {
        $this->stack[] = $scope;
        try { return $work(); } finally { array_pop($this->stack); array_pop($this->stack); }
    }
    public function late(string $scope, callable $work): void {
        try { $work(); $this->stack[] = $scope; } finally { array_pop($this->stack); }
    }
    public function walkedBy(callable $callback): void { array_walk($this->items, $callback, fn () => null); }
    public function extracted(int $flags): void { extract($this->items, $flags); }
    public function cached(string $key, callable $work): mixed {
        self::$cache[] = $key;
        try { return $work(); } finally { array_pop(self::$cache); }
    }
    public function quiet(string $item): void {
        // @igor-ignore
        preg_match(
            '/x/', $item,
            $this->items
        );
    }
    public function walked(callable $notify): void { array_walk($this->items, function ($item) use ($notify) { $notify($item); }); }
    public function reset(): void { sort($this->items); }
}`
	want := map[string][]SourceMark{
		"sorted": {SourceReported}, "pushed": {SourceReported}, "matched": {SourceReported}, "looped": {SourceReported},
		"removed": {SourceReported}, "removedStatic": {SourceReported}, "poppedOnly": {SourceReported},
		"scoped": {SourceExempt, SourceExempt},
		"keyed":  {SourceReported, SourceExempt}, "nested": {SourceReported, SourceExempt}, "removedOnly": {SourceReported},
		"cached": {SourceReported, SourceExempt}, "quiet": {SourceAccepted}, "walked": nil, "reset": {SourceExempt},
		"guarded": {SourceExempt, SourceReported}, "walkedBy": {SourceReported}, "extracted": {SourceReported},
		"twice": {SourceExempt, SourceExempt, SourceReported}, "late": {SourceExempt, SourceReported},
	}

	engine := walkForState(code)
	got := map[string][]SourceMark{}
	for method := range want {
		got[method] = changeMarks(engine, `App\Shelf`, method)
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("marks of the changes:\n got %v\nwant %v", got, want)
	}
}

// A closure array_walk() calls with each value is a foreach by value: what it writes through its
// parameter changes the objects the property holds.
func TestMethodState_ArrayWalkByValueCountsLikeForeach(t *testing.T) {
	code := `<?php
namespace App;
class Shelf {
    private array $items = [];
    public function looped(): void { foreach ($this->items as $item) { $item->active = false; } }
    public function loopedCall(): void { foreach ($this->items as $item) { $item->setActive(false); } }
    public function loopedRead(): void { foreach ($this->items as $item) { echo $item->active; } }
    public function walked(): void { array_walk($this->items, function ($item) { $item->active = false; }); }
    public function walkedCall(): void { array_walk($this->items, function ($item) { $item->setActive(false); }); }
    public function walkedArrow(): void { array_walk($this->items, fn ($item) => $item->setActive(false)); }
    public function walkedNamed(): void { array_walk(callback: function ($item) { $item->active = false; }, array: $this->items); }
    public function walkedRead(): void { array_walk($this->items, function ($item) { echo $item->active; }); }
    public function walkedRows(array $rows): void { array_walk($rows, function ($item) { $item->active = false; }); }
    public function walkedReadBesideALocal(): void {
        $item = new \stdClass();
        $item->active = true;
        array_walk($this->items, function ($item) { echo $item->active; });
        $item->active = false;
    }
    public function walkedBesideALocal(): void {
        $item = new \stdClass();
        $item->active = true;
        array_walk($this->items, function ($item) { $item->active = false; });
        $item->active = false;
    }
    public function walkedAfterALoop(): void {
        foreach ($this->items as $item) { echo $item->active; }
        array_walk($this->items, function ($item) { echo $item->active; });
        $item->active = false;
    }
    public function walkedByAnotherFunction(): void { Helper\array_walk($this->items, function ($item) { $item->active = false; }); }
}`
	want := map[string]int{
		"looped": 1, "loopedCall": 1, "loopedRead": 0,
		"walked": 1, "walkedCall": 1, "walkedArrow": 1, "walkedNamed": 1, "walkedRead": 0, "walkedRows": 0,
		"walkedReadBesideALocal": 0, "walkedBesideALocal": 1, "walkedAfterALoop": 1, "walkedByAnotherFunction": 0,
	}

	engine := walkForState(code)
	got := map[string]int{}
	for method := range want {
		got[method] = len(engine.states[method].Changes)
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("changes by method:\n got %v\nwant %v", got, want)
	}
}

// namespacedCalls are calls that pass a property where PHP's function of that name takes a
// reference: under builtIn, the call names PHP's function.
var namespacedCalls = []struct {
	name, uses, body string
	builtIn          bool
}{
	{"an unqualified name", ``, `sort($this->items);`, true},
	{"a rooted name", ``, `\sort($this->items);`, true},
	{"PHP's function, imported", `use function sort;`, `sort($this->items);`, true},
	{"a rooted name beside an import", `use function App\Helper\sort;`, `\sort($this->items);`, true},
	{"a qualified name", ``, `Helper\sort($this->items);`, false},
	{"a rooted qualified name", ``, `\App\Helper\sort($this->items);`, false},
	{"a name relative to the namespace", ``, `namespace\sort($this->items);`, false},
	{"an imported function", `use function App\Helper\sort;`, `sort($this->items);`, false},
	{"an imported function under an alias", `use function App\Helper\tidy as sort;`, `sort($this->items);`, false},
	{"a function imported in a group", `use function App\Helper\{sort, tidy};`, `sort($this->items);`, false},
	{"a function the file defines", `function sort(array $items): array { return $items; }`, `sort($this->items);`, false},
	{"a qualified array_pop() in finally", ``, `try { echo 1; } finally { Helper\array_pop($this->items); }`, false},
	{"a qualified extract()", ``, `Helper\extract($this->items, EXTR_REFS);`, false},
}

func namespacedCall(uses, body string) string {
	return `<?php
namespace App;
` + uses + `
final class Loader {
    private array $items = [];
    public function load(): void { ` + body + ` }
}`
}

// A function of another namespace is not the built-in it shares a name with: igor does not know
// that it takes its argument by reference.
func TestStateMutation_NamespacedFunctionIsNotTheBuiltIn(t *testing.T) {
	for _, tc := range namespacedCalls {
		t.Run(tc.name, func(t *testing.T) {
			want := []string{}
			if tc.builtIn {
				want = []string{"Mutation of state 'items' in Loader::load()"}
			}

			got := stateMessages(t, namespacedCall(tc.uses, tc.body))

			if !reflect.DeepEqual(got, want) {
				t.Errorf("got %v, want %v", got, want)
			}
		})
	}
}

// The summary agrees with the rule: a call it does not report is no change of the method either.
func TestMethodState_NamespacedFunctionIsNotTheBuiltIn(t *testing.T) {
	for _, tc := range namespacedCalls {
		t.Run(tc.name, func(t *testing.T) {
			want := 0
			if tc.builtIn {
				want = 1
			}

			engine := walkForState(namespacedCall(tc.uses, tc.body))
			got := len(engine.states["load"].Changes)

			if got != want {
				t.Errorf("got %d changes, want %d", got, want)
			}
		})
	}
}

// A superglobal handed to a function of another namespace is read, as far as igor knows.
func TestSuperglobal_NamespacedFunctionIsNotTheBuiltIn(t *testing.T) {
	cases := map[string]int{`array_pop($_ENV);`: 1, `\array_pop($_ENV);`: 1, `Helper\array_pop($_ENV);`: 0}
	for body, want := range cases {
		t.Run(body, func(t *testing.T) {
			code := namespacedCall(``, body)

			got := len(ruleFindings(t, code, symbol.RuleSuperglobalsUsage))

			if got != want {
				t.Errorf("got %d findings, want %d", got, want)
			}
		})
	}
}

// annotationMismatches compares the lines of a fixture annotated "// reported" or
// "// not reported" with the lines the findings sit on.
func annotationMismatches(content string, findings []symbol.Finding) (annotated int, missed, unexpected []string) {
	reported := map[int]bool{}
	for _, f := range findings {
		reported[f.Line] = true
	}
	for i, line := range strings.Split(content, "\n") {
		switch {
		case strings.Contains(line, "// not reported"):
			annotated++
			if reported[i+1] {
				unexpected = append(unexpected, strings.TrimSpace(line))
			}
		case strings.Contains(line, "// reported"):
			annotated++
			if !reported[i+1] {
				missed = append(missed, strings.TrimSpace(line))
			}
		}
	}
	return annotated, missed, unexpected
}

// Each line of the fixture says whether the state mutation rule must report it.
func TestStateMutation_WritesWithoutAssignmentFixture(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "test", "fixtures", "writes_without_assignment.php"))
	if err != nil {
		t.Fatalf("failed to read fixture: %v", err)
	}

	findings := stateFindings(t, string(content))
	annotated, missed, unexpected := annotationMismatches(string(content), findings)

	if annotated == 0 {
		t.Fatal("the fixture annotates no line")
	}
	if len(missed) != 0 || len(unexpected) != 0 {
		t.Errorf("lines not reported: %q\nlines reported by mistake: %q", missed, unexpected)
	}
}
