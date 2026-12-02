package analyzer

import (
	"sort"
	"strings"
	"testing"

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
