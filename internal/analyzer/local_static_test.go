package analyzer

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/igor-php/igor-php/pkg/symbol"
	sitter "github.com/tree-sitter/go-tree-sitter"
	php "github.com/tree-sitter/tree-sitter-php/bindings/go"
)

// IsStatelessClass stands for the auditor: in these tests only the classes named Parser declare no
// property.
func (m *mockEngine) IsStatelessClass(className string) bool {
	return className == "Parser" || strings.HasSuffix(className, `\Parser`)
}

func TestPHPVisitor_LocalStaticLazyInitFixture(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "test", "fixtures", "local_static_lazy_init.php"))
	if err != nil {
		t.Fatalf("failed to read fixture: %v", err)
	}

	p := sitter.NewParser()
	_ = p.SetLanguage(sitter.NewLanguage(php.LanguagePHP()))
	tree := p.Parse(content, nil)
	defer tree.Close()

	v := NewVisitor(content, &mockEngine{})
	v.Walk(tree.RootNode())

	reported := make(map[int]symbol.Finding)
	for _, f := range v.Findings() {
		if f.Rule != symbol.RuleLocalStaticVariable {
			t.Errorf("unexpected non-LocalStaticVariable finding on line %d: %+v", f.Line, f)
			continue
		}
		reported[f.Line] = f
	}

	lines := strings.Split(string(content), "\n")
	for i, line := range lines {
		switch {
		case strings.Contains(line, "// not reported"):
			if f, ok := reported[i+1]; ok {
				t.Errorf("line %d must not be reported (%s): %s", i+1, f.Message, strings.TrimSpace(line))
			}
		case strings.Contains(line, "// reported"):
			f, ok := reported[i+1]
			if !ok {
				t.Errorf("line %d must be reported: %s", i+1, strings.TrimSpace(line))
				continue
			}
			if f.Severity != "ERROR" {
				t.Errorf("line %d: expected ERROR severity, got %q", i+1, f.Severity)
			}
		}
	}
}

func TestPHPVisitor_LocalStaticLazyInitCases(t *testing.T) {
	cases := []struct {
		name string
		code string
		want int
	}{
		{
			name: "rize uri-template early return pattern",
			code: `<?php
class UriTemplate {
    protected function createNodeParser() {
        static $parser;
        if ($parser) {
            return $parser;
        }
        return $parser = new Parser();
    }
}`,
			want: 0,
		},
		{
			name: "null coalesce assignment",
			code: `<?php
class UriTemplate {
    protected function createNodeParser() {
        static $parser = null;
        return $parser ??= new Parser();
    }
}`,
			want: 0,
		},
		{
			name: "strict null check guard",
			code: `<?php
class UriTemplate {
    protected function createNodeParser() {
        static $parser = null;
        if ($parser === null) {
            $parser = new Parser();
        }
        return $parser;
    }
}`,
			want: 0,
		},
		{
			name: "free function stateless lazy init",
			code: `<?php
function default_parser(): Parser {
    static $parser = null;
    return $parser ??= new Parser();
}`,
			want: 0,
		},
		{
			name: "arrow function reading lazy static parser",
			code: `<?php
class Mapper {
    public function parseAll(array $uris): array {
        static $parser = null;
        $parser ??= new Parser();
        return array_map(fn (string $u) => $parser->parse($u), $uris);
    }
}`,
			want: 0,
		},
		{
			name: "parameter passed to constructor stays reported",
			code: `<?php
class UriTemplate {
    public function parse($requestInput) {
        static $parser = null;
        $parser ??= new Parser($requestInput);
        return $parser;
    }
}`,
			want: 1,
		},
		{
			name: "keyed array cache stays reported",
			code: `<?php
class Memo {
    public function get(string $key, string $val): string {
        static $cache = [];
        $cache[$key] = $val;
        return $cache[$key];
    }
}`,
			want: 1,
		},
		{
			name: "counter increment stays reported",
			code: `<?php
class Counter {
    public function next(): int {
        static $counter = 0;
        $counter++;
        return $counter;
    }
}`,
			want: 1,
		},
		{
			name: "mutator call after lazy init stays reported",
			code: `<?php
class Collector {
    public function collect($item): Bag {
        static $bag = null;
        $bag ??= new Bag();
        $bag->add($item);
        return $bag;
    }
}`,
			want: 1,
		},
		{
			name: "mutator call through local alias stays reported",
			code: `<?php
class Collector {
    public function collect($item): Bag {
        static $bag = null;
        $bag ??= new Bag();
        $alias = $bag;
        $alias->add($item);
        return $bag;
    }
}`,
			want: 1,
		},
		{
			name: "return by reference stays reported",
			code: `<?php
class Lookup {
    public function &table(): array {
        static $map = ['a' => 1];
        return $map;
    }
}`,
			want: 1,
		},
		{
			name: "mixed multi-variable declaration exempts only the stateless one",
			code: `<?php
class MixedStatics {
    public function run(): Parser {
        static $parser = null, $count = 0;
        $count++;
        return $parser ??= new Parser();
    }
}`,
			want: 1,
		},
	}

	p := sitter.NewParser()
	defer p.Close()
	_ = p.SetLanguage(sitter.NewLanguage(php.LanguagePHP()))

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			content := []byte(tc.code)
			tree := p.Parse(content, nil)
			defer tree.Close()

			v := NewVisitor(content, &mockEngine{})
			v.Walk(tree.RootNode())

			got := 0
			for _, f := range v.Findings() {
				if f.Rule == symbol.RuleLocalStaticVariable {
					got++
				}
			}
			if got != tc.want {
				t.Errorf("got %d LocalStaticVariable findings, want %d (all findings: %+v)", got, tc.want, v.Findings())
			}
		})
	}
}

func TestPHPVisitor_LocalStaticScanIsBounded(t *testing.T) {
	findings := func(aliases, writes int) int {
		var code strings.Builder
		code.WriteString("<?php\nfunction parser() {\n    static $parser = null;\n")
		code.WriteString(strings.Repeat("    $parser ??= new Parser();\n", writes))
		for i := range aliases {
			fmt.Fprintf(&code, "    $alias%d = $parser;\n", i)
		}
		code.WriteString("    return null;\n}\n")
		p := sitter.NewParser()
		_ = p.SetLanguage(sitter.NewLanguage(php.LanguagePHP()))
		tree := p.Parse([]byte(code.String()), nil)
		defer tree.Close()
		v := NewVisitor([]byte(code.String()), &mockEngine{})
		v.Walk(tree.RootNode())
		return len(v.Findings())
	}
	if got := findings(2, 1); got != 0 {
		t.Errorf("a few aliases must stay exempt, got %d findings", got)
	}
	if got := findings(maxStaticVarAliases, 1); got != 1 {
		t.Errorf("too many aliases must be reported, got %d findings", got)
	}
	if got := findings(0, 2); got != 1 {
		t.Errorf("a second write must be reported, got %d findings", got)
	}
}

func TestPHPVisitor_LocalStaticsPerFunctionAreBounded(t *testing.T) {
	var code strings.Builder
	code.WriteString("<?php\n")
	for _, name := range []string{"first", "second"} {
		fmt.Fprintf(&code, "function %s() {\n", name)
		for i := range maxStaticsPerFunction + 1 {
			fmt.Fprintf(&code, "    static $parser%d = null; $parser%d ??= new Parser();\n", i, i)
		}
		code.WriteString("}\n")
	}
	p := sitter.NewParser()
	_ = p.SetLanguage(sitter.NewLanguage(php.LanguagePHP()))
	tree := p.Parse([]byte(code.String()), nil)
	defer tree.Close()
	v := NewVisitor([]byte(code.String()), &mockEngine{})
	v.Walk(tree.RootNode())
	if got := len(v.Findings()); got != 2 {
		t.Errorf("expected the last static of each function to be reported, got %d findings", got)
	}
}

func TestSourceMarks_LocalStaticLazyInitIsMarkedExempt(t *testing.T) {
	code := `<?php
namespace App;
class UriTemplate {
    protected function createNodeParser(): Parser {
        static $parser; // mark:exempt
        if ($parser) {
            return $parser;
        }
        return $parser = new Parser();
    }
    public function countCalls(): int {
        static $calls = 0; // mark:reported
        return ++$calls;
    }
}`
	engine := walkForState(code)

	if want := []SourceMark{SourceExempt}; !reflect.DeepEqual(changeMarks(engine, `App\UriTemplate`, "createNodeParser"), want) {
		t.Errorf("createNodeParser() marks = %v, want %v", changeMarks(engine, `App\UriTemplate`, "createNodeParser"), want)
	}
	if want := []SourceMark{SourceReported}; !reflect.DeepEqual(changeMarks(engine, `App\UriTemplate`, "countCalls"), want) {
		t.Errorf("countCalls() marks = %v, want %v", changeMarks(engine, `App\UriTemplate`, "countCalls"), want)
	}
}
