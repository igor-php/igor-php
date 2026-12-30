package analyzer

import (
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/igor-php/igor-php/pkg/symbol"
	sitter "github.com/tree-sitter/go-tree-sitter"
	php "github.com/tree-sitter/tree-sitter-php/bindings/go"
)

// findingsByMarker audits code and returns, for each line holding a "// <marker>" comment, the
// rules reported on it.
func findingsByMarker(t *testing.T, code string) map[string][]string {
	t.Helper()
	content := []byte(code)
	p := sitter.NewParser()
	_ = p.SetLanguage(sitter.NewLanguage(php.LanguagePHP()))
	tree := p.Parse(content, nil)
	defer tree.Close()
	v := NewVisitor(content, &mockEngine{})
	v.Walk(tree.RootNode())

	lines := strings.Split(code, "\n")
	got := make(map[string][]string)
	for _, f := range v.Findings() {
		line := lines[f.Line-1]
		marker := "(unmarked line " + strings.TrimSpace(line) + ")"
		if i := strings.Index(line, "// "); i >= 0 {
			marker = strings.TrimSpace(line[i+3:])
		}
		got[marker] = append(got[marker], f.Rule)
	}
	for _, rules := range got {
		sort.Strings(rules)
	}
	return got
}

// The balanced save/restore idioms of #110 (Monolog's log depth, Console's SHELL_VERBOSITY,
// RunCommandMessageHandler's catchExceptions): what the method puts back in a finally block
// before returning is not reported, the same writes without the restore still are.
func TestSaveRestore(t *testing.T) {
	got := findingsByMarker(t, `<?php
namespace App;

class Logger
{
    private int $depth = 0;
    private \WeakMap $fiberDepth;
    private int $hits = 0;
    private int $pending = 0;

    public function log(string $message): void
    {
        if (null !== ($fiber = \Fiber::getCurrent())) {
            $this->fiberDepth[$fiber] = ($this->fiberDepth[$fiber] ?? 0) + 1;
        } else {
            ++$this->depth;
        }
        try {
            $this->write($message);
        } finally {
            if (isset($fiber)) {
                $this->fiberDepth[$fiber]--;
            } else {
                $this->depth--;
            }
        }
    }

    public function count(): void
    {
        $this->hits++; // hits not restored
        try {
            $this->write('x');
        } finally {
            $this->write('done');
        }
    }

    public function drain(): void
    {
        try {
            $this->write('x');
        } finally {
            $this->pending--; // pending decremented without increment
        }
    }

    private function write(string $message): void
    {
    }
}

class Runner
{
    public function __construct(private Application $app)
    {
    }

    public function run(): void
    {
        $prev = [$_SERVER['SHELL_VERBOSITY'] ?? null, getenv('SHELL_VERBOSITY')];
        $original = $this->app->areExceptionsCaught();
        $this->app->setCatchExceptions(false);
        $this->app->setAutoExit(false); // autoExit not restored
        $id = $this->app->nextId();
        $this->app->addPending($id); // pending added
        try {
            $this->app->doRun();
        } finally {
            if (null === $_SERVER['SHELL_VERBOSITY'] = $prev[0]) {
                unset($_SERVER['SHELL_VERBOSITY']);
            }
            unset($_SERVER['APP_ENV']); // unset of a superglobal not restored
            putenv('SHELL_VERBOSITY='.$prev[1]);
            $_SERVER['APP_DEBUG'] = '0'; // not a saved value
            $this->app->setCatchExceptions($original);
            $this->app->removePending($id); // pending removed, not a restore
        }
    }
}
`)

	want := map[string][]string{
		"hits not restored":                     {"StateMutation"},
		"pending decremented without increment": {"StateMutation"},
		"pending added":                         {"DetectSingletonMutation"},
		"pending removed, not a restore":        {"DetectSingletonMutation"},
		"autoExit not restored":                 {"DetectSingletonMutation"},
		"not a saved value":                     {"SuperglobalsUsage"},
		"unset of a superglobal not restored":   {"SuperglobalsUsage"},
	}
	for marker, rules := range want {
		if strings.Join(got[marker], ",") != strings.Join(rules, ",") {
			t.Errorf("%s: got %v, want %v", marker, got[marker], rules)
		}
	}
	for marker, rules := range got {
		if _, expected := want[marker]; !expected {
			t.Errorf("unexpected findings %v on %s", rules, marker)
		}
	}
}

// A restore only covers what it puts back: the same counter entry as many times as it was
// incremented, the superglobal entry or environment variable the value was read from, the setting
// the getter read, and the setter calls made before the finally block.
func TestSaveRestoreMismatches(t *testing.T) {
	got := findingsByMarker(t, `<?php
namespace App;

class Counters
{
    private array $depth = [];
    private int $level = 0;
    private int $calls = 0;

    public function otherKey(string $key): void
    {
        $this->depth[$key]++; // depth key incremented
        try {
            $this->work();
        } finally {
            $this->depth['fixed']--; // another depth key decremented
        }
    }

    public function decrementedTwice(): void
    {
        $this->level -= 1; // level decremented
        try {
            $this->work();
        } finally {
            $this->level--; // level decremented again
        }
    }

    public function incrementedTwice(): void
    {
        ++$this->calls; // calls incremented
        ++$this->calls; // calls incremented again
        try {
            $this->work();
        } finally {
            $this->calls--; // calls decremented once
        }
    }

    public function incrementedSometimes(bool $enabled): void
    {
        if ($enabled) {
            ++$this->calls; // calls incremented only when enabled
        }
        try {
            $this->work();
        } finally {
            $this->calls--; // calls always decremented
        }
    }

    public function oppositePaths(bool $enabled): void
    {
        if ($enabled) {
            ++$this->level; // level incremented when enabled
        }
        try {
            $this->work();
        } finally {
            if (!$enabled) {
                --$this->level; // level decremented when disabled
            }
        }
    }

    public function decrementedSometimes(bool $enabled): void
    {
        ++$this->depth['x']; // depth incremented always
        if ($enabled) {
            try {
                $this->work();
            } finally {
                $this->depth['x']--; // depth decremented only when enabled
            }
        }
    }

    public function conditionChanged(bool $enabled): void
    {
        if ($enabled) {
            ++$this->calls; // calls incremented before the condition changes
        }
        $enabled = false;
        if ($enabled) {
            try {
                $this->work();
            } finally {
                --$this->calls; // calls decremented after the condition changed
            }
        }
    }

    public function sameOuterIf(bool $enabled): void
    {
        if ($enabled) {
            ++$this->calls;
            try {
                $this->work();
            } finally {
                $this->calls--;
            }
        }
    }

    private function work(): void
    {
    }
}

class Settings
{
    public function __construct(private Config $config, private Translator $translator)
    {
    }

    public function otherSetting(): void
    {
        $old = $this->config->get('timezone');
        $this->config->set('locale', 'fr'); // locale changed
        try {
            $this->work();
        } finally {
            $this->config->set('locale', $old); // locale set to the timezone
        }
    }

    public function setAfterRestore(): void
    {
        $old = $this->translator->getLocale();
        $this->translator->setLocale('de');
        try {
            $this->work();
        } finally {
            $this->translator->setLocale($old);
        }
        $this->translator->setLocale('fr'); // locale set for good
    }

    public function otherEntries(): void
    {
        $old = $_SERVER['SOURCE']; // SOURCE read
        $env = getenv('SOURCE');
        $tz = getenv('APP_TZ');
        try {
            $this->work();
        } finally {
            $_SERVER['TARGET'] = $old; // TARGET written
            putenv('TARGET='.$env); // TARGET put
            putenv('APP_TZ='.$tz);
            date_default_timezone_set($tz); // timezone changed
        }
    }

    public function overwrittenAfterRestore(): void
    {
        $old = $_ENV['X'];
        try {
            $this->work();
        } finally {
            $_ENV['X'] = $old;
            $_ENV['X'] = 'new'; // X overwritten after its restore
        }
    }

    public function overwrittenSave(): void
    {
        $old = $this->translator->getLocale();
        $this->translator->setLocale('de'); // locale changed, saved value overwritten
        $old = 'fr';
        try {
            $this->work();
        } finally {
            $this->translator->setLocale($old); // locale left to fr
        }
    }

    public function restoredSometimes(bool $restore): void
    {
        $old = $this->translator->getLocale();
        $this->translator->setLocale('fr'); // locale changed, restored only sometimes
        try {
            $this->work();
        } finally {
            if ($restore) {
                $this->translator->setLocale($old); // locale restored only sometimes
            }
        }
    }

    public function restoredForOneValue(): void
    {
        $old = $this->translator->getLocale();
        $this->translator->setLocale('fr'); // locale changed, restored for en only
        try {
            $this->work();
        } finally {
            if ($old === 'en') {
                $this->translator->setLocale($old); // locale restored for en only
            }
        }
    }

    public function skippedRestore(bool $skip): void
    {
        $old = $this->translator->getLocale();
        $this->translator->setLocale('fr'); // locale changed, restore skippable
        try {
            $this->work();
        } finally {
            if ($skip) {
                return;
            }
            $this->translator->setLocale($old); // locale restore skippable
        }
    }

    public function returnBeforeTry(bool $skip): void
    {
        $old = $this->translator->getLocale();
        $this->translator->setLocale('fr'); // locale changed, return before try
        if ($skip) {
            return;
        }
        try {
            $this->work();
        } finally {
            $this->translator->setLocale($old);
        }
    }

    public function changedValue(): void
    {
        $old = getenv('X');
        $server = $_SERVER['X']; // X read, a changed value written back
        try {
            $this->work();
        } finally {
            putenv('X='.$old.'-changed'); // X put with a changed value
            $_SERVER['X'] = $server.'-changed'; // X written with a changed value
        }
    }

    public function consoleIdiom(): void
    {
        $empty = new \stdClass();
        $prev = [$_ENV['SHELL_VERBOSITY'] ?? $empty, $_SERVER['SHELL_VERBOSITY'] ?? $empty, getenv('SHELL_VERBOSITY')];
        try {
            $this->work();
        } finally {
            if ($empty === $_ENV['SHELL_VERBOSITY'] = $prev[0]) {
                unset($_ENV['SHELL_VERBOSITY']);
            }
            if ($empty === $_SERVER['SHELL_VERBOSITY'] = $prev[1]) {
                unset($_SERVER['SHELL_VERBOSITY']);
            }
            if (\function_exists('putenv')) {
                @putenv('SHELL_VERBOSITY'.(false === ($prev[2] ?? false) ? '' : '='.$prev[2]));
            }
        }
    }

    public function savedTwice(): void
    {
        $old = $this->translator->getLocale();
        $this->translator->setLocale('de');
        try {
            $this->work();
        } finally {
            $this->translator->setLocale($old);
        }
        $old = $this->translator->getLocale();
        $this->translator->setLocale('it');
        try {
            $this->work();
        } finally {
            $this->translator->setLocale($old);
        }
    }

    private function work(): void
    {
    }
}
`)

	want := map[string][]string{
		"depth key incremented":                          {"StateMutation"},
		"another depth key decremented":                  {"StateMutation"},
		"level decremented":                              {"StateMutation"},
		"level decremented again":                        {"StateMutation"},
		"calls incremented":                              {"StateMutation"},
		"calls incremented again":                        {"StateMutation"},
		"calls decremented once":                         {"StateMutation"},
		"locale changed":                                 {"DetectSingletonMutation"},
		"locale set to the timezone":                     {"DetectSingletonMutation"},
		"locale set for good":                            {"DetectSingletonMutation"},
		"SOURCE read":                                    {"SuperglobalsUsage"},
		"TARGET written":                                 {"SuperglobalsUsage"},
		"TARGET put":                                     {"ProcessStateMutation"},
		"timezone changed":                               {"ProcessStateMutation"},
		"X overwritten after its restore":                {"SuperglobalsUsage"},
		"locale changed, saved value overwritten":        {"DetectSingletonMutation"},
		"locale left to fr":                              {"DetectSingletonMutation"},
		"calls incremented only when enabled":            {"StateMutation"},
		"calls always decremented":                       {"StateMutation"},
		"calls incremented before the condition changes": {"StateMutation"},
		"calls decremented after the condition changed":  {"StateMutation"},
		"level incremented when enabled":                 {"StateMutation"},
		"level decremented when disabled":                {"StateMutation"},
		"depth incremented always":                       {"StateMutation"},
		"depth decremented only when enabled":            {"StateMutation"},
		"locale changed, restored for en only":           {"DetectSingletonMutation"},
		"locale restored for en only":                    {"DetectSingletonMutation"},
		"locale changed, restore skippable":              {"DetectSingletonMutation"},
		"locale restore skippable":                       {"DetectSingletonMutation"},
		"locale changed, return before try":              {"DetectSingletonMutation"},
		"locale changed, restored only sometimes":        {"DetectSingletonMutation"},
		"locale restored only sometimes":                 {"DetectSingletonMutation"},
		"X read, a changed value written back":           {"SuperglobalsUsage"},
		"X put with a changed value":                     {"ProcessStateMutation"},
		"X written with a changed value":                 {"SuperglobalsUsage"},
	}
	for marker, rules := range want {
		if strings.Join(got[marker], ",") != strings.Join(rules, ",") {
			t.Errorf("%s: got %v, want %v", marker, got[marker], rules)
		}
	}
	for marker, rules := range got {
		if _, expected := want[marker]; !expected {
			t.Errorf("unexpected findings %v on %s", rules, marker)
		}
	}
}

func TestSaveRestoreProcessState(t *testing.T) {
	got := findingsByMarker(t, `<?php
namespace App;

use Carbon\Carbon;
use Carbon\CarbonImmutable;
use Illuminate\Support\Carbon as LaravelCarbon;

class BalancedProcessState
{
    public function libxmlSaveAndRestore(string $xml): void
    {
        $prev = libxml_use_internal_errors(true);
        try {
            $this->parse($xml);
        } finally {
            libxml_clear_errors();
            libxml_use_internal_errors($prev);
        }
    }

    public function libxmlGetterThenRestore(string $xml): void
    {
        $prev = libxml_use_internal_errors();
        libxml_use_internal_errors(true);
        try {
            $this->parse($xml);
        } finally {
            \libxml_use_internal_errors($prev);
        }
    }

    public function libxmlSaveInsideTryFirstStmt(string $xml): void
    {
        try {
            $prev = libxml_use_internal_errors(true);
            $this->parse($xml);
        } finally {
            libxml_use_internal_errors($prev);
        }
    }

    public function obEndClean(): string
    {
        ob_start();
        try {
            echo 'ok';
            return (string) ob_get_contents();
        } finally {
            ob_end_clean();
        }
    }

    public function obGetCleanInFinally(): string
    {
        $out = '';
        ob_start();
        try {
            echo 'ok';
        } finally {
            $out = ob_get_clean();
        }
        return $out;
    }

    public function obEndFlush(): void
    {
        try {
            ob_start();
            echo 'ok';
        } finally {
            ob_end_flush();
        }
    }

    public function obGetFlush(): string
    {
        $out = '';
        ob_start();
        try {
            echo 'ok';
        } finally {
            $out = ob_get_flush();
        }
        return $out;
    }

    public function obLevelLoop(): string
    {
        $level = ob_get_level();
        ob_start();
        try {
            echo 'ok';
            return (string) ob_get_clean();
        } finally {
            while (ob_get_level() > $level) {
                ob_end_clean();
            }
        }
    }

    public function carbonTestNowZeroArg(): void
    {
        Carbon::setTestNow('2025-01-01 00:00:00');
        try {
            $this->parse('x');
        } finally {
            Carbon::setTestNow();
        }
    }

    public function carbonTestNowNullArg(): void
    {
        LaravelCarbon::setTestNow('2025-01-01 00:00:00');
        try {
            $this->parse('x');
        } finally {
            LaravelCarbon::setTestNow(null);
        }
    }

    public function carbonImmutableInsideTry(): void
    {
        try {
            CarbonImmutable::setTestNow('2025-01-01 00:00:00');
            $this->parse('x');
        } finally {
            CarbonImmutable::setTestNow();
        }
    }

    public function carbonSavedPrevious(): void
    {
        $prev = Carbon::getTestNow();
        Carbon::setTestNow('2025-01-01 00:00:00');
        try {
            $this->parse('x');
        } finally {
            Carbon::setTestNow($prev);
        }
    }

    private function parse(string $xml): void
    {
    }
}

class UnbalancedProcessState
{
    public function obWithoutFinally(): string
    {
        ob_start(); // ob_start without finally
        $this->work();
        return (string) ob_get_clean();
    }

    public function obCleanDoesNotClose(): void
    {
        ob_start(); // ob_start with ob_clean only
        try {
            echo 'x';
        } finally {
            ob_clean();
        }
    }

    public function obTwoStartsOneClose(): void
    {
        ob_start(); // unpaired outer ob_start
        ob_start();
        try {
            echo 'x';
        } finally {
            ob_end_clean();
        }
    }

    public function obConditionalClose(bool $clean): void
    {
        ob_start(); // ob_start conditionally closed
        try {
            echo 'x';
        } finally {
            if ($clean) {
                ob_end_clean();
            }
        }
    }

    public function obAfterRiskyCallInTry(): void
    {
        try {
            $this->work();
            ob_start(); // ob_start after risky call in try
        } finally {
            ob_end_clean();
        }
    }

    public function libxmlHardcodedFalse(): void
    {
        libxml_use_internal_errors(true); // libxml set without saving prev
        try {
            $this->work();
        } finally {
            libxml_use_internal_errors(false); // libxml hardcoded false in finally
        }
    }

    public function libxmlOverwrittenPrev(): void
    {
        $prev = libxml_use_internal_errors(true); // libxml saved then overwritten
        $prev = false;
        try {
            $this->work();
        } finally {
            libxml_use_internal_errors($prev); // libxml restored from overwritten local
        }
    }

    public function libxmlReturnBeforeTry(bool $skip): void
    {
        $prev = libxml_use_internal_errors(true); // libxml return before try
        if ($skip) {
            return;
        }
        try {
            $this->work();
        } finally {
            libxml_use_internal_errors($prev); // libxml restore after skipped try
        }
    }

    public function carbonWithoutFinally(): void
    {
        Carbon::setTestNow('2025-01-01'); // carbon set without finally
        $this->work();
        Carbon::setTestNow(); // carbon reset without finally
    }

    public function carbonCleanupWithoutSet(): void
    {
        try {
            $this->work();
        } finally {
            Carbon::setTestNow(); // carbon reset in finally without set
        }
    }

    public function carbonWrongClassCleanup(): void
    {
        Carbon::setTestNow('2025-01-01'); // carbon mutable set
        try {
            $this->work();
        } finally {
            CarbonImmutable::setTestNow(); // carbon immutable reset
        }
    }

    public function carbonNonNullInFinally(): void
    {
        Carbon::setTestNow('2025-01-01'); // carbon set before non-null finally
        try {
            $this->work();
        } finally {
            Carbon::setTestNow('2026-01-01'); // carbon non-null in finally
        }
    }

    private function work(): void
    {
    }
}
`)

	want := map[string][]string{
		"ob_start without finally":               {"ProcessStateMutation"},
		"ob_start with ob_clean only":            {"ProcessStateMutation"},
		"unpaired outer ob_start":                {"ProcessStateMutation"},
		"ob_start conditionally closed":          {"ProcessStateMutation"},
		"ob_start after risky call in try":       {"ProcessStateMutation"},
		"libxml set without saving prev":         {"ProcessStateMutation"},
		"libxml hardcoded false in finally":      {"ProcessStateMutation"},
		"libxml saved then overwritten":          {"ProcessStateMutation"},
		"libxml restored from overwritten local": {"ProcessStateMutation"},
		"libxml return before try":               {"ProcessStateMutation"},
		"libxml restore after skipped try":       {"ProcessStateMutation"},
		"carbon set without finally":             {"ProcessStateMutation"},
		"carbon reset without finally":           {"ProcessStateMutation"},
		"carbon reset in finally without set":    {"ProcessStateMutation"},
		"carbon mutable set":                     {"ProcessStateMutation"},
		"carbon immutable reset":                 {"ProcessStateMutation"},
		"carbon set before non-null finally":     {"ProcessStateMutation"},
		"carbon non-null in finally":             {"ProcessStateMutation"},
	}
	for marker, rules := range want {
		if strings.Join(got[marker], ",") != strings.Join(rules, ",") {
			t.Errorf("%s: got %v, want %v", marker, got[marker], rules)
		}
	}
	for marker, rules := range got {
		if _, expected := want[marker]; !expected {
			t.Errorf("unexpected findings %v on %s", rules, marker)
		}
	}
}

func TestSaveRestoreProcessStateSourceMarks(t *testing.T) {
	code := `<?php
namespace App;

use Carbon\Carbon;

class BalancedWorkerHelper {
    public function setXmlAndBuffer(): string {
        $prev = libxml_use_internal_errors(true); // mark:exempt
        Carbon::setTestNow('2025-01-01'); // mark:exempt
        ob_start(); // mark:exempt
        try {
            echo 'ok';
            return (string) ob_get_contents();
        } finally {
            ob_end_clean();
            Carbon::setTestNow(); // mark:exempt
            libxml_use_internal_errors($prev); // mark:exempt
        }
    }
}`
	want := annotatedMarks(t, code)
	engine := walkForState(code)
	if got := marksByLine(code, engine.marks[`App\BalancedWorkerHelper`]); got.Lines == nil || len(got.Lines) != len(want.Lines) {
		t.Fatalf("marks of BalancedWorkerHelper:\n got %+v\nwant %+v", got, want)
	} else {
		for line, level := range want.Lines {
			if got.Lines[line] != level {
				t.Errorf("line %d: got mark %v, want %v", line, got.Lines[line], level)
			}
		}
	}
}

// A change is balanced when nothing can skip its restore: neither an exit nor a call that may throw.
func TestSaveRestoreProcessStateFixture(t *testing.T) {
	for _, name := range []string{"process_state_balanced.php", "process_state_handlers.php"} {
		content, err := os.ReadFile("../../test/fixtures/" + name)
		if err != nil {
			t.Fatal(err)
		}
		reported := processStateLines(t, content)
		for i, line := range strings.Split(string(content), "\n") {
			if want := strings.Contains(line, "// reported"); reported[i+1] != want {
				t.Errorf("%s:%d: reported %v, want %v: %s", name, i+1, reported[i+1], want, strings.TrimSpace(line))
			}
		}
	}
}

// Matching calls with finally blocks reads the method again for each pair: past a bound, nothing is
// exempted, and a generated method stays quick to read.
func TestSaveRestoreProcessStateIsBounded(t *testing.T) {
	const calls = 400
	var code strings.Builder
	code.WriteString("<?php\nclass Generated {\npublic function run(): void {\n")
	for i := 0; i < calls; i++ {
		code.WriteString("ob_start();\ntry { $this->render(); } finally { ob_end_clean(); }\n")
	}
	code.WriteString("}\n}\n")
	if got := len(processStateLines(t, []byte(code.String()))); got != calls {
		t.Errorf("%d buffers reported, want %d", got, calls)
	}

	handlers := strings.NewReplacer("ob_start()", "set_error_handler($h)", "ob_end_clean()", "restore_error_handler()").Replace(code.String())
	if got := len(processStateLines(t, []byte(handlers))); got != calls {
		t.Errorf("%d error handlers reported, want %d", got, calls)
	}
}

func processStateLines(t *testing.T, content []byte) map[int]bool {
	t.Helper()
	p := sitter.NewParser()
	defer p.Close()
	if err := p.SetLanguage(sitter.NewLanguage(php.LanguagePHP())); err != nil {
		t.Fatal(err)
	}
	tree := p.Parse(content, nil)
	defer tree.Close()
	v := NewVisitor(content, nil)
	v.Walk(tree.RootNode())
	lines := map[int]bool{}
	for _, f := range v.Findings() {
		if f.Rule == symbol.RuleProcessStateMutation {
			lines[f.Line] = true
		}
	}
	return lines
}

// A cleanup loop is read once, however many calls that close a buffer it holds.
func TestCleanupLoopWithManyClosesIsBounded(t *testing.T) {
	const calls = 4000
	loop := func(body string) string {
		return "<?php\nclass Generated {\npublic function run($c): void {\n$level = ob_get_level();\nob_start();\n" +
			"try { $this->render(); } finally { while (ob_get_level() > $level) {\n" + body + "} }\n}\n}\n"
	}
	for name, c := range map[string]struct {
		body string
		want int
	}{
		"guarded":        {strings.Repeat("if ($c) { ob_end_clean(); }\n", calls), 1},
		"after a call":   {"$this->log();\n" + strings.Repeat("ob_end_clean();\n", calls), 1},
		"closes at once": {strings.Repeat("ob_end_clean();\n", calls), 0},
	} {
		start := time.Now()
		if got := len(processStateLines(t, []byte(loop(c.body)))); got != c.want {
			t.Errorf("%s: %d buffers reported, want %d", name, got, c.want)
		}
		if took := time.Since(start); took > 20*time.Second {
			t.Errorf("%s: read in %s", name, took)
		}
	}
}
