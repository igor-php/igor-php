package analyzer

import (
	"reflect"
	"strconv"
	"strings"
	"testing"

	sitter "github.com/tree-sitter/go-tree-sitter"
	php "github.com/tree-sitter/tree-sitter-php/bindings/go"
)

// walkForState walks code and returns the engine holding the method summaries and source marks.
func walkForState(code string) *stateEngine {
	content := []byte(code)
	p := sitter.NewParser()
	_ = p.SetLanguage(sitter.NewLanguage(php.LanguagePHP()))
	tree := p.Parse(content, nil)
	defer tree.Close()
	engine := &stateEngine{}
	NewVisitor(content, engine).Walk(tree.RootNode())
	return engine
}

var markLevels = map[string]SourceMark{"exempt": SourceExempt, "accepted": SourceAccepted, "reported": SourceReported}

// lineCall is a call on a dependency, by the line it starts on.
type lineCall struct {
	Line   int
	Method string
}

// lineMarks are the marks of a class by line, as a fixture annotates them.
type lineMarks struct {
	Lines map[int]SourceMark
	Calls map[lineCall]SourceMark
}

// lineOf gives the line, counted from 1, of a byte offset of code.
func lineOf(code string, at int) int {
	return strings.Count(code[:at], "\n") + 1
}

// marksByLine gives the marks of a class by the line each one starts on.
func marksByLine(code string, marks SourceMarks) lineMarks {
	out := lineMarks{Lines: map[int]SourceMark{}, Calls: map[lineCall]SourceMark{}}
	for at, mark := range marks.Writes {
		if line := lineOf(code, at); out.Lines[line] < mark {
			out.Lines[line] = mark
		}
	}
	for call, mark := range marks.Calls {
		out.Calls[lineCall{Line: lineOf(code, call.Start), Method: call.Method}] = mark
	}
	return out
}

// annotatedMarks reads the marks a fixture expects from its comments: `// mark:reported` gives
// the mark of the line, `call:addname` the method whose call carries it.
func annotatedMarks(t *testing.T, code string) lineMarks {
	t.Helper()
	want := lineMarks{Lines: map[int]SourceMark{}, Calls: map[lineCall]SourceMark{}}
	for i, line := range strings.Split(code, "\n") {
		_, note, found := strings.Cut(line, "// mark:")
		if !found {
			continue
		}
		fields := strings.Fields(note)
		level, known := markLevels[fields[0]]
		if !known {
			t.Fatalf("line %d: unknown mark %q", i+1, fields[0])
		}
		want.Lines[i+1] = level
		for _, field := range fields[1:] {
			if method, isCall := strings.CutPrefix(field, "call:"); isCall {
				want.Calls[lineCall{Line: i + 1, Method: method}] = level
			}
		}
	}
	return want
}

// Every change a method makes is kept with where the target it writes starts, so that the
// auditor can tell whether that very write is dealt with.
func TestMethodState_ChangesAreLocatedAtTheirTarget(t *testing.T) {
	code := `<?php
namespace App;
class Ledger {
    private array $entries = [];
    private int $count = 0;
    public function addEntry(string $account, int $amount): void {
        $this->entries[
            $account
        ] = [
            'amount' => $amount,
        ];
        ++$this->count;
        [$this->count, $kept] = [0, $this->entries];
    }
    public function total(): int { return $this->count; }
}`
	written := func(method string) []string {
		var targets []string
		for _, at := range walkForState(code).states[method].Changes {
			rest := code[at:]
			targets = append(targets, strconv.Itoa(lineOf(code, at))+":"+rest[:strings.IndexAny(rest, "[; ,]")])
		}
		return targets
	}

	changes := written("addEntry")

	if want := []string{"7:$this->entries", "12:$this->count", "13:$this->count"}; !reflect.DeepEqual(changes, want) {
		t.Errorf("addEntry(): changes at %v, want %v", changes, want)
	}
	if got := walkForState(code).states["total"]; got.Mutates || len(got.Changes) != 0 {
		t.Errorf("total() only reads: got Mutates=%v, changes at %v", got.Mutates, got.Changes)
	}
}

// changeMarks gives the mark each change of a method carries, in the order the method makes them.
func changeMarks(engine *stateEngine, class, method string) []SourceMark {
	var marks []SourceMark
	for _, at := range engine.states[method].Changes {
		marks = append(marks, engine.marks[class].Writes[at])
	}
	return marks
}

// A destructuring is marked at each property it writes, where the summary locates the change:
// a mark where the statement starts would answer for none of them.
func TestSourceMarks_DestructuringMarksEachTarget(t *testing.T) {
	code := `<?php
namespace App;
class Hamper {
    private array $items = [];
    private array $labels = [];
    public function setPair(array $pair): void {
        [$this->items, $this->labels] = $pair;
    }
    public function clear(): void {
        [$this->items, [$this->labels]] = [[], [[]]];
    }
}`

	engine := walkForState(code)
	written := changeMarks(engine, `App\Hamper`, "setPair")
	emptied := changeMarks(engine, `App\Hamper`, "clear")

	if want := []SourceMark{SourceReported, SourceReported}; !reflect.DeepEqual(written, want) {
		t.Errorf("setPair(): marks %v, want %v", written, want)
	}
	if want := []SourceMark{SourceExempt, SourceExempt}; !reflect.DeepEqual(emptied, want) {
		t.Errorf("clear(): marks %v, want %v", emptied, want)
	}
}

// Whatever form a reported write takes, its mark sits where the summary locates the change.
func TestSourceMarks_EveryWriteFormIsMarkedWhereItChanges(t *testing.T) {
	code := `<?php
namespace App;
class Tally {
    private int $count = 0;
    private array $seen = [];
    private static array $cache = [];
    public function prefix(): void { ++$this->count; }
    public function postfix(): void { $this->count--; }
    public function compound(int $by): void { $this->count += $by; }
    public function entry(string $key): void { $this->seen[$key] = 1; }
    public function nested(string $key): void { $this->seen[$key]['at'] = 1; }
    public function ownStatic(string $key): void { self::$cache[$key] = 1; }
    public function skipping(string $key): void { [, $this->seen[$key]] = [0, 1]; }
    public function keyed(array $row): void { ['count' => $this->count] = $row; }
    public function looping(array $rows): void { foreach ($rows as $this->count) {} }
    public function loopingKeyed(array $rows): void { foreach ($rows as $this->count => $this->seen) {} }
}`
	methods := []string{"prefix", "postfix", "compound", "entry", "nested", "ownStatic", "skipping", "keyed", "looping", "loopingKeyed"}

	engine := walkForState(code)
	unmarked := map[string][]SourceMark{}
	for _, method := range methods {
		marks := changeMarks(engine, `App\Tally`, method)
		for _, mark := range marks {
			if mark != SourceReported {
				unmarked[method] = marks
			}
		}
		if len(marks) == 0 {
			unmarked[method] = marks
		}
	}

	if len(unmarked) != 0 {
		t.Errorf("changes whose mark is not where the write is: %v", unmarked)
	}
}

// A superglobal written by reference is reported on the superglobal: the summary locates the
// change there too, not where the call or the loop starts.
func TestSourceMarks_ByReferenceWritesAreMarkedOnTheSuperglobal(t *testing.T) {
	code := `<?php
namespace App;
class EnvTuner {
    public function pop(): void { array_pop($_ENV); }
    public function trim(): void { foreach ($_ENV as &$value) { $value = trim($value); } }
    public function match(): void { preg_match('/(.+)/', 'x', $_ENV); }
    public function parse(): void { parse_str('a=1', result: $_ENV); }
}`
	want := []SourceMark{SourceReported}

	engine := walkForState(code)
	got := map[string][]SourceMark{}
	for _, method := range []string{"pop", "trim", "match", "parse"} {
		got[method] = changeMarks(engine, `App\EnvTuner`, method)
	}

	for method, marks := range got {
		if !reflect.DeepEqual(marks, want) {
			t.Errorf("%s: marks of its changes = %v, want %v", method, marks, want)
		}
	}
}

// The visitor marks the lines it dealt with: a finding, a finding the developer silenced, or a
// write the rules leave alone on purpose. A line it had nothing to say about carries no mark.
func TestSourceMarks_ByKind(t *testing.T) {
	code := `<?php
namespace App;
use Igor\WorkerSafe;
class Tokenizer {
    private array $tokens = [];
    private ?Lexer $lexer = null;
    #[WorkerSafe]
    private array $seen = [];
    private array $stack = [];
    private array $handlers;
    public function __construct(private Registry $registry, array $handlers) {
        $this->handlers = $handlers;
    }
    public function push(string $token): void {
        $this->tokens[] = $token; // mark:reported
    }
    public function quiet(string $token): void {
        // @igor-ignore
        $this->tokens[] = $token; // mark:accepted
    }
    #[WorkerSafe]
    public function vouched(string $token): void {
        $this->tokens[] = $token; // mark:accepted
    }
    public function lexer(): Lexer {
        return $this->lexer ??= new Lexer(); // mark:exempt
    }
    public function remember(string $token): void {
        $this->seen[] = $token; // mark:exempt
    }
    public function scoped(string $scope, callable $work): mixed {
        $this->stack[] = $scope; // mark:exempt
        try {
            return $work();
        } finally {
            array_pop($this->stack); // mark:exempt
        }
    }
    public function forget(string $token): void {
        unset($this->tokens[$token]); // mark:reported
    }
    public function wipe(): void {
        unset($this->tokens); // mark:exempt
    }
    public function drop(): void {
        unset($this->handlers);
    }
    public function register(string $name): void {
        $this->registry->addName($name); // mark:reported call:addname
    }
    public function read(): array {
        return $this->tokens;
    }
}`
	want := annotatedMarks(t, code)

	engine := walkForState(code)

	if got := marksByLine(code, engine.marks[`App\Tokenizer`]); !reflect.DeepEqual(got, want) {
		t.Errorf("marks of Tokenizer:\n got %+v\nwant %+v", got, want)
	}
}

// A service that resets itself is left alone by the rules: its writes and its calls on a
// dependency are marked as such.
func TestSourceMarks_ResettableService(t *testing.T) {
	code := `<?php
namespace App;
use Symfony\Contracts\Service\ResetInterface;
class LocaleHolder implements ResetInterface {
    private string $locale = 'en';
    public function __construct(private Registry $registry) {
    }
    public function setLocale(string $locale): void {
        $this->locale = $locale; // mark:exempt
        $this->registry->addName($locale); // mark:exempt call:addname
    }
    public function reset(): void {
        $this->locale = 'en'; // mark:exempt
        $this->registry = new Registry(); // mark:exempt
    }
}`
	want := annotatedMarks(t, code)

	engine := walkForState(code)

	if got := marksByLine(code, engine.marks[`App\LocaleHolder`]); !reflect.DeepEqual(got, want) {
		t.Errorf("marks of LocaleHolder:\n got %+v\nwant %+v", got, want)
	}
}

// Marks are those of the class declaring the lines: a class of the same file gets none of them.
func TestSourceMarks_StayInTheirClass(t *testing.T) {
	code := `<?php
namespace App;
class Counter {
    private int $count = 0;
    public function bump(): void {
        $this->count++; // mark:reported
    }
}
class Reader {
    public function __construct(private Counter $counter) {
    }
    public function read(): int {
        return 1;
    }
}`
	want := annotatedMarks(t, code)

	engine := walkForState(code)

	if got := marksByLine(code, engine.marks[`App\Counter`]); !reflect.DeepEqual(got, want) {
		t.Errorf("marks of Counter:\n got %+v\nwant %+v", got, want)
	}
	if got := engine.marks[`App\Reader`]; len(got.Writes) != 0 || len(got.Calls) != 0 {
		t.Errorf("Reader changes nothing: got marks %+v", got)
	}
}

// The unset() of a whole property is settled by the reported writes of that property: not by a
// write to a property of the same name on another object, nor by a write its own method puts
// back. One the developer vouches for is settled where it is.
func TestSourceMarks_UnsetFollowsItsOwnProperty(t *testing.T) {
	code := `<?php
namespace App;
class Drawer {
    private array $items;
    private array $labels;
    public function __construct(private Tray $tray, array $items, array $labels) {
        $this->items = $items;
        $this->labels = $labels;
    }
    public function fill(string $item): void {
        $this->tray->items[] = $item; // mark:reported
    }
    public function take(): void {
        unset($this->items);
    }
    public function quietTake(): void {
        // @igor-ignore
        unset($this->items); // mark:accepted
    }
    public function relabel(string $label, callable $work): mixed {
        $saved = $this->labels;
        $this->labels['tmp'] = $label; // mark:exempt
        try {
            return $work();
        } finally {
            $this->labels = $saved; // mark:exempt
        }
    }
    public function peel(): void {
        unset($this->labels);
    }
}`
	want := annotatedMarks(t, code)

	engine := walkForState(code)

	if got := marksByLine(code, engine.marks[`App\Drawer`]); !reflect.DeepEqual(got, want) {
		t.Errorf("marks of Drawer:\n got %+v\nwant %+v", got, want)
	}
}
