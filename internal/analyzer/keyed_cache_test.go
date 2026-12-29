package analyzer

import (
	"fmt"
	"strings"
	"testing"

	"github.com/igor-php/igor-php/pkg/symbol"
	sitter "github.com/tree-sitter/go-tree-sitter"
	php "github.com/tree-sitter/tree-sitter-php/bindings/go"
)

// assertAnnotatedKeyedCache parses code and checks every line ending with `// cache <prop> <key>`
// or `// mutation` against the visitor's reported StateMutation findings.
func assertAnnotatedKeyedCache(t *testing.T, code string) {
	t.Helper()

	content := []byte(code)
	p := sitter.NewParser()
	defer p.Close()
	if err := p.SetLanguage(sitter.NewLanguage(php.LanguagePHP())); err != nil {
		t.Fatal(err)
	}
	tree := p.Parse(content, nil)
	defer tree.Close()

	v := NewVisitor(content, &mockEngine{})
	v.Walk(tree.RootNode())

	got := make(map[int]symbol.Finding)
	for _, f := range v.Findings() {
		if f.Rule == symbol.RuleStateMutation {
			got[f.Line] = f
		}
	}

	for i, line := range strings.Split(code, "\n") {
		lineNo := i + 1
		idx := strings.Index(line, "// ")
		if idx < 0 {
			continue
		}
		note := strings.TrimSpace(line[idx+3:])
		switch {
		case note == "mutation":
			f, ok := got[lineNo]
			if !ok {
				t.Errorf("line %d: expected plain mutation finding, got none (%s)", lineNo, strings.TrimSpace(line))
				continue
			}
			if f.Category != "" || f.Property != "" || f.CacheKey != "" {
				t.Errorf("line %d: expected plain mutation, got category=%q prop=%q key=%q", lineNo, f.Category, f.Property, f.CacheKey)
			}
		case strings.HasPrefix(note, "cache "):
			rest := strings.TrimPrefix(note, "cache ")
			wantProp, wantKey, ok := strings.Cut(rest, " ")
			if !ok {
				t.Fatalf("line %d: malformed annotation %q", lineNo, note)
			}
			f, found := got[lineNo]
			if !found {
				t.Errorf("line %d: expected cache finding (%s %s), got none", lineNo, wantProp, wantKey)
				continue
			}
			have := fmt.Sprintf("%s %s %s", f.Category, f.Property, f.CacheKey)
			want := fmt.Sprintf("%s %s %s", symbol.CategoryCache, wantProp, wantKey)
			if have != want {
				t.Errorf("line %d: got %q, want %q", lineNo, have, want)
			}
		}
	}
}

func TestKeyedCache_CustomUuidContextHelperPattern(t *testing.T) {
	code := `<?php

namespace App\Serializer;

class CustomUuidContextHelper
{
    /** @var array<string, list<string>> */
    private array $attributesByResourceClass = [];

    public function getResourceLegacyConvertedProperties(string $resourceClass): array
    {
        if (array_key_exists($resourceClass, $this->attributesByResourceClass) === true) {
            return $this->attributesByResourceClass[$resourceClass];
        }

        $this->attributesByResourceClass[$resourceClass] = []; // cache attributesByResourceClass [$resourceClass]

        foreach ($this->reflectProperties($resourceClass) as $name) {
            $this->attributesByResourceClass[$resourceClass][] = $name; // cache attributesByResourceClass [$resourceClass]
        }

        return $this->attributesByResourceClass[$resourceClass];
    }

    /** @return list<string> */
    private function reflectProperties(string $resourceClass): array
    {
        return [$resourceClass];
    }
}
`
	assertAnnotatedKeyedCache(t, code)
}

func TestKeyedCache_IssetAndArrayKeyExistsGuards(t *testing.T) {
	code := `<?php

namespace App\Service;

class MetadataResolver
{
    private array $byClass = [];
    private array $byResource = [];
    private array $negatedIsset = [];
    private array $negatedExists = [];
    private array $strictFalse = [];
    private array $namedArgs = [];
    private array $nested = [];
    private array $ternary = [];
    private array $elseBranch = [];
    private array $normalizerCache = [];
    private static array $staticIsset = [];
    private static array $staticExists = [];

    public function resolveWithIsset(string $class): array
    {
        if (isset($this->byClass[$class])) {
            // Comment inside hit block must not interfere
            return $this->byClass[$class];
        }

        $this->byClass[$class] = []; // cache byClass [$class]
        foreach ($this->inspect($class) as $field => $meta) {
            $this->byClass[$class][] = $field; // cache byClass [$class]
            $this->byClass[$class][$field] = $meta; // cache byClass [$class][$field]
        }

        return $this->byClass[$class];
    }

    public function resolveWithQualifiedArrayKeyExists(string $resource): object
    {
        if (\array_key_exists($resource, $this->byResource)) {
            return $this->byResource[$resource];
        }

        return $this->byResource[$resource] = $this->build($resource); // cache byResource [$resource]
    }

    public function resolveWithNegatedIsset(string $class): array
    {
        if (!isset($this->negatedIsset[$class])) {
            $this->negatedIsset[$class] = []; // cache negatedIsset [$class]
            foreach ($this->inspect($class) as $name) {
                $this->negatedIsset[$class][] = $name; // cache negatedIsset [$class]
            }
        }

        // Comment between populate block and return
        return $this->negatedIsset[$class];
    }

    public function resolveWithNegatedArrayKeyExists(string $class): object
    {
        if (!array_key_exists($class, $this->negatedExists)) {
            $this->negatedExists[$class] = $this->build($class); // cache negatedExists [$class]
        }

        return $this->negatedExists[$class];
    }

    public function resolveWithStrictFalseComparison(string $class): object
    {
        if (false === array_key_exists($class, $this->strictFalse)) {
            $this->strictFalse[$class] = $this->build($class); // cache strictFalse [$class]
        }

        return $this->strictFalse[$class];
    }

    public function resolveWithNamedArguments(string $class): object
    {
        if (array_key_exists(array: $this->namedArgs, key: $class) !== false) {
            return $this->namedArgs[$class];
        }

        $this->namedArgs[$class] = $this->build($class); // cache namedArgs [$class]
        return $this->namedArgs[$class];
    }

    public function resolveTwoDimensional(string $format, string $type): object
    {
        if (isset($this->nested[$format]) && array_key_exists($type, $this->nested[$format])) {
            return $this->nested[$format][$type];
        }

        $this->nested[$format][$type] = $this->build($format . $type); // cache nested [$format][$type]
        return $this->nested[$format][$type];
    }

    public function resolveWithTernary(string $class): object
    {
        return isset($this->ternary[$class]) ? $this->ternary[$class] : ($this->ternary[$class] = $this->build($class)); // cache ternary [$class]
    }

    public function resolveWithElseBranch(string $class): object
    {
        if (isset($this->elseBranch[$class])) {
            return $this->elseBranch[$class];
        } else {
            $this->elseBranch[$class] = $this->build($class); // cache elseBranch [$class]
            return $this->elseBranch[$class];
        }
    }

    public function appendToCacheNamedProperty(string $format, object $item): void
    {
        $this->normalizerCache[$format][] = $item; // cache normalizerCache [$format]
        $this->normalizerCache[] = $item; // mutation
    }

    public function resolveStaticIsset(string $key): array
    {
        if (isset(self::$staticIsset[$key])) {
            return self::$staticIsset[$key];
        }

        self::$staticIsset[$key] = []; // cache staticIsset [$key]
        self::$staticIsset[$key][] = $key; // cache staticIsset [$key]
        return self::$staticIsset[$key];
    }

    public function resolveStaticArrayKeyExists(string $key): object
    {
        if (!array_key_exists($key, static::$staticExists)) {
            static::$staticExists[$key] = $this->build($key); // cache staticExists [$key]
        }

        return static::$staticExists[$key];
    }

    private function inspect(string $class): array
    {
        return [$class => $class];
    }

    private function build(string $key): object
    {
        return (object) ['key' => $key];
    }
}
`
	assertAnnotatedKeyedCache(t, code)
}

func TestKeyedCache_NegativeAccumulatorsAndCounters(t *testing.T) {
	code := `<?php

namespace App\Service;

use function App\Helper\array_key_exists;

class MetricsAndAccumulators
{
    private array $items = [];
    private array $counts = [];
    private array $preIncCounts = [];
    private array $buckets = [];
    private array $pushed = [];
    private array $other = [];
    private array $reassigned = [];
    private array $conditionalGuard = [];
    private array $shadowed = [];
    private array $closureTarget = [];

    public function plainWrites(string $key, object $item): void
    {
        $this->items[] = $item; // mutation
        $this->counts[$key] = 0; // mutation
        $this->buckets[$key][] = $item; // mutation
    }

    public function counterWithIssetInit(string $key): int
    {
        if (!isset($this->counts[$key])) {
            $this->counts[$key] = 0; // mutation
        }
        $this->counts[$key]++; // mutation
        return $this->counts[$key];
    }

    public function counterWithPreIncrementReturn(string $key): int
    {
        if (!isset($this->preIncCounts[$key])) {
            $this->preIncCounts[$key] = 0; // mutation
        }

        return ++$this->preIncCounts[$key]; // mutation
    }

    public function accumulatorWithIssetInit(string $key, object $item): array
    {
        if (!isset($this->buckets[$key])) {
            $this->buckets[$key] = []; // mutation
        }
        $this->buckets[$key][] = $item; // mutation
        return $this->buckets[$key];
    }

    public function accumulatorWithArrayPush(string $key, object $item): array
    {
        if (!isset($this->pushed[$key])) {
            $this->pushed[$key] = []; // mutation
        }
        \array_push($this->pushed[$key], $item); // mutation
        return $this->pushed[$key];
    }

    public function mismatchedPropertyOrKey(string $k1, string $k2, object $val): object
    {
        if (isset($this->items[$k1])) {
            return $this->items[$k1];
        }

        $this->other[$k1] = $val; // mutation
        $this->items[$k2] = $val; // mutation
        return $val;
    }

    public function keyReassignedAfterGuard(string $key, object $val): object
    {
        if (isset($this->reassigned[$key])) {
            return $this->reassigned[$key];
        }

        $key = $key . ':v2';
        $this->reassigned[$key] = $val; // mutation
        return $val;
    }

    public function guardInsideConditionalFlag(bool $useCache, string $key, object $val): object
    {
        if ($useCache) {
            if (isset($this->conditionalGuard[$key])) {
                return $this->conditionalGuard[$key];
            }
        }

        $this->conditionalGuard[$key] = $val; // mutation
        return $val;
    }

    public function shadowedArrayKeyExists(string $key, object $val): object
    {
        if (array_key_exists($key, $this->shadowed)) {
            return $this->shadowed[$key];
        }

        $this->shadowed[$key] = $val; // mutation
        return $val;
    }

    public function writeInsideClosure(string $key): callable
    {
        if (isset($this->closureTarget[$key])) {
            return $this->closureTarget[$key];
        }

        return function () use ($key): void {
            $this->closureTarget[$key] = 1; // mutation
        };
    }
}
`
	assertAnnotatedKeyedCache(t, code)
}

// The guards of a method are indexed once: with a scan of the method per
// write, this one would take minutes.
func TestKeyedCache_ManyGuards(t *testing.T) {
	const guards = 1500
	var code strings.Builder
	code.WriteString("<?php\nclass Generated {\n    private array $items = [];\n    public function run(string $k): mixed {\n")
	for i := 0; i < guards; i++ {
		fmt.Fprintf(&code, "if (isset($this->items[%d][$k])) { return $this->items[%d][$k]; }\n$this->items[%d][$k] = f($k);\n", i, i, i)
		fmt.Fprintf(&code, "if (!isset($this->lazy[%d][$k])) { $this->lazy[%d][$k] = f($k); }\n", i, i)
	}
	code.WriteString("return null;\n}\n}\n")

	content := []byte(code.String())
	p := sitter.NewParser()
	defer p.Close()
	if err := p.SetLanguage(sitter.NewLanguage(php.LanguagePHP())); err != nil {
		t.Fatal(err)
	}
	tree := p.Parse(content, nil)
	defer tree.Close()
	v := NewVisitor(content, &mockEngine{})
	v.Walk(tree.RootNode())

	cached := 0
	for _, f := range v.Findings() {
		if f.Category == symbol.CategoryCache {
			cached++
		}
	}
	if cached != guards {
		t.Errorf("%d cache writes, want %d", cached, guards)
	}
}
