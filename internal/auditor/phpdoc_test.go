package auditor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/igor-php/igor-php/internal/config"
	"github.com/igor-php/igor-php/pkg/symbol"
)

func TestDoctrineORM2PHPDocTypesAndCascadingDependencyResolution(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"DoctrineORM2.php": `<?php
namespace Doctrine\ORM {
    class Query
    {
        /** @return $this */
        public function setParameter(string $key, mixed $value)
        {
            return $this;
        }

        /** @return mixed */
        public function getResult()
        {
            return [];
        }
    }

    class Cache {}

    interface EntityManagerInterface
    {
        /** @return void */
        public function remove($entity);

        /** @return void */
        public function flush();

        /** @return Query */
        public function createQuery($dql = '');

        /**
         * @template T of object
         * @param class-string<T> $className
         * @return EntityRepository<T>
         */
        public function getRepository($className);

        /** @return Cache|null */
        public function getCache();
    }

    class EntityRepository
    {
        /** @var class-string<T> */
        protected $_entityName;

        /** @var EntityManagerInterface */
        protected $_em;

        /** @return EntityManagerInterface */
        protected function getEntityManager()
        {
            return $this->_em;
        }
    }
}

namespace Doctrine\Bundle\DoctrineBundle\Repository {
    use Doctrine\ORM\EntityRepository;

    class LazyServiceEntityRepository extends EntityRepository {}
    class WrongConditionalParent {}

    if (property_exists(EntityRepository::class, '_entityName')) {
        class ServiceEntityRepository extends LazyServiceEntityRepository {}
    } else {
        class ServiceEntityRepository extends WrongConditionalParent {}
    }
}

namespace Psr\Cache {
    interface CacheItemInterface
    {
        public function set(mixed $value): static;
        public function get(): mixed;
    }

    interface CacheItemPoolInterface
    {
        public function getItem(string $key): CacheItemInterface;
        public function save(CacheItemInterface $item): bool;
    }
}`,
		"ItemRepository.php": `<?php
namespace App\Repository;

use Doctrine\Bundle\DoctrineBundle\Repository\ServiceEntityRepository;

class ItemRepository extends ServiceEntityRepository
{
    public function remove(object $item): void
    {
        $this->_em->remove($item);
        $this->_em->flush();
    }

    public function findActiveValues(string $code): array
    {
        $em = $this->getEntityManager();
        $query = $em->createQuery('SELECT i FROM App\Entity\Item i WHERE i.code = :code');
        $query->setParameter('code', $code);

        return $query->getResult();
    }
}`,
		"ItemCacheService.php": `<?php
namespace App\Service;

use App\Repository\ItemRepository;
use Psr\Cache\CacheItemPoolInterface;

readonly class ItemCacheService
{
    public function __construct(
        private CacheItemPoolInterface $cache,
        private ItemRepository $repository,
    ) {}

    public function set(string $code): array
    {
        $item = $this->cache->getItem($code);
        $item->set($this->repository->findActiveValues($code));
        $this->cache->save($item);

        return $item->get();
    }
}`,
		"ItemController.php": `<?php
namespace App\Controller;

use App\Service\ItemCacheService;

final class ItemController
{
    public function __construct(private readonly ItemCacheService $cacheService) {}

    public function refresh(string $code): void
    {
        $this->cacheService->set($code);
    }
}`,
	}

	paths := map[string]string{}
	for name, code := range files {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(code), 0o644); err != nil {
			t.Fatal(err)
		}
		paths[name] = p
	}

	aud := NewAuditor(config.Config{SafeNamespaces: []string{`Doctrine\`, `Psr\`}})
	aud.Symfony = &SymfonyBridge{
		Container: &symbol.SymfonyContainer{Definitions: map[string]symbol.SymfonyService{
			`App\Repository\ItemRepository`: {Class: `App\Repository\ItemRepository`, Shared: true},
			`App\Service\ItemCacheService`:  {Class: `App\Service\ItemCacheService`, Shared: true},
			`App\Controller\ItemController`: {Class: `App\Controller\ItemController`, Shared: true},
		}},
		ClassToFile: map[string]string{
			`Doctrine\ORM\Query`:                  paths["DoctrineORM2.php"],
			`Doctrine\ORM\Cache`:                  paths["DoctrineORM2.php"],
			`Doctrine\ORM\EntityManagerInterface`: paths["DoctrineORM2.php"],
			`Doctrine\ORM\EntityRepository`:       paths["DoctrineORM2.php"],
			`Doctrine\Bundle\DoctrineBundle\Repository\LazyServiceEntityRepository`: paths["DoctrineORM2.php"],
			`Doctrine\Bundle\DoctrineBundle\Repository\ServiceEntityRepository`:     paths["DoctrineORM2.php"],
			`Psr\Cache\CacheItemInterface`:                                          paths["DoctrineORM2.php"],
			`Psr\Cache\CacheItemPoolInterface`:                                      paths["DoctrineORM2.php"],
			`App\Repository\ItemRepository`:                                         paths["ItemRepository.php"],
			`App\Service\ItemCacheService`:                                          paths["ItemCacheService.php"],
			`App\Controller\ItemController`:                                         paths["ItemController.php"],
		},
	}

	if got := aud.GetPropertyType(`App\Repository\ItemRepository`, "_em"); got != `Doctrine\ORM\EntityManagerInterface` {
		t.Fatalf("ItemRepository::$_em type = %q, want Doctrine\\ORM\\EntityManagerInterface", got)
	}
	if got := aud.GetMethodReturnType(`App\Repository\ItemRepository`, "getEntityManager"); got != `Doctrine\ORM\EntityManagerInterface` {
		t.Fatalf("ItemRepository::getEntityManager() return type = %q, want Doctrine\\ORM\\EntityManagerInterface", got)
	}
	if got := aud.GetMethodReturnType(`Doctrine\ORM\EntityManagerInterface`, "createQuery"); got != `Doctrine\ORM\Query` {
		t.Fatalf("EntityManagerInterface::createQuery() return type = %q, want Doctrine\\ORM\\Query", got)
	}
	if got := aud.GetMethodReturnType(`Doctrine\ORM\EntityManagerInterface`, "getRepository"); got != `Doctrine\ORM\EntityRepository` {
		t.Fatalf("EntityManagerInterface::getRepository() return type = %q, want Doctrine\\ORM\\EntityRepository", got)
	}
	if got := aud.GetMethodReturnType(`Doctrine\ORM\EntityManagerInterface`, "getCache"); got != `Doctrine\ORM\Cache` {
		t.Fatalf("EntityManagerInterface::getCache() return type = %q, want Doctrine\\ORM\\Cache", got)
	}
	if got := aud.GetMethodReturnType(`Doctrine\ORM\Query`, "setParameter"); got != `Doctrine\ORM\Query` {
		t.Fatalf("Query::setParameter() return type = %q, want Doctrine\\ORM\\Query", got)
	}

	var results []symbol.AuditStatus
	for _, key := range []string{"ItemRepository.php", "ItemCacheService.php", "ItemController.php"} {
		findings, err := aud.Audit(paths[key], nil)
		if err != nil {
			t.Fatalf("Audit(%s): %v", key, err)
		}
		results = append(results, symbol.AuditStatus{FilePath: paths[key], Findings: findings})
	}
	aud.ResolveDependencyMutations(results)

	for _, res := range results {
		if len(res.Findings) != 0 {
			t.Errorf("expected 0 findings in %s, got %+v", filepath.Base(res.FilePath), res.Findings)
		}
	}
}

func TestNormalizeDocblockAndVarTagMatching(t *testing.T) {
	for raw, want := range map[string]string{
		"EntityRepository<T>":        "EntityRepository",
		"Cache|null":                 "Cache",
		"null|?Query":                "Query",
		"$this":                      "self",
		"Query[]":                    "array",
		"list<string>":               "array",
		"array<int, array{id: int}>": "array",
		"class-string<T>":            "string",
		"positive-int":               "int",
		"int | string | null":        "int|string",
		"Foo | null":                 "Foo",
		"\\Foo\\Bar":                 "\\Foo\\Bar",
		// Nothing says which object these hold
		"int|Mutable":      "",
		"int | Mutable":    "",
		"Foo|Bar":          "",
		"Foo&Bar":          "",
		"(Foo&Bar)|null":   "",
		"mixed":            "",
		"object":           "",
		"key-of<T>":        "",
		"self::STATUS_*":   "",
		"'draft'|'online'": "",
	} {
		if got := normalizeDocblockType(raw); got != want {
			t.Errorf("normalizeDocblockType(%q) = %q, want %q", raw, got, want)
		}
	}

	docNamedOther := "/** @var LoggerInterface $other */"
	if got := strings.Join(docblockVarTypes(docNamedOther, "em"), ","); got != "" {
		t.Errorf("expected empty type when @var names another variable, got %q", got)
	}
	docNamedTargetFirst := "/** @var $em EntityManagerInterface */"
	if got := strings.Join(docblockVarTypes(docNamedTargetFirst, "em"), ","); got != "EntityManagerInterface" {
		t.Errorf("expected EntityManagerInterface for '@var $em Type', got %q", got)
	}
}

func TestReadDocblockTypeToken(t *testing.T) {
	for payload, want := range map[string][2]string{
		"int | Mutable the current value":  {"int | Mutable", "the current value"},
		"int |Mutable $x":                  {"int |Mutable", "$x"},
		"Foo & Bar":                        {"Foo & Bar", ""},
		"Foo &$ref":                        {"Foo", "&$ref"},
		"array<int, Foo> | Mutable values": {"array<int, Foo> | Mutable", "values"},
		"array{":                           {"", ""},
		"int|":                             {"", ""},
	} {
		if got, rest := readDocblockTypeToken(payload); got != want[0] || rest != want[1] {
			t.Errorf("readDocblockTypeToken(%q) = %q, %q, want %q, %q", payload, got, rest, want[0], want[1])
		}
	}
}

// The type of a PHPDoc is only used when it names one class: a template, an alias or a union says
// nothing about the object the method returns.
func TestDocblockTypesThatStayUnknown(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "Holder.php")
	code := `<?php
namespace App;

/**
 * @template T of object
 * @phpstan-type Row array{id: int}
 * @phpstan-import-type Line from Other as OtherLine
 */
class Holder
{
    /** @var int | Mutable */
    private $spaced;
    /** @var Mutable | null */
    private $nullable;
    /** @var T */
    private $template;

    /** @return int | Mutable */
    public function spaced() { return $this->spaced; }
    /** @return Mutable | null */
    public function nullable() { return $this->nullable; }
    /** @return T */
    public function template() { return $this->template; }
    /** @return Row */
    public function row() {}
    /**
     * @template Q
     * @return Q
     */
    public function own() {}
    /** @return Query */
    public function query() {}
    /** @return OtherLine */
    public function line() {}
    /** @return mixed */
    public function any() {}
    /**
     * @return Mutable
     * @phpstan-return T
     */
    public function precise() {}
    /**
     * @return array{
     *   id: int
     * }|Mutable
     */
    public function multiline() {}
    /** @return Mutable */
    public function native(): int { return 1; }
}

class Child extends Holder
{
    public function nullable() { return $this->current; }
}

/** @phpstan-type Query array{sql: string} */
class Unrelated {}
`
	if err := os.WriteFile(path, []byte(code), 0o644); err != nil {
		t.Fatal(err)
	}
	aud := NewAuditor(config.Config{})
	aud.Symfony = &SymfonyBridge{ClassToFile: map[string]string{`App\Holder`: path, `App\Child`: path}}
	if got := aud.GetMethodReturnType(`App\Child`, "nullable"); got != "" {
		t.Errorf("an override without a type returns %q, the type its parent's PHPDoc gives", got)
	}
	if got := aud.GetMethodReturnType(`App\Child`, "native"); got != "int" {
		t.Errorf("an inherited method returns %q, want int", got)
	}
	for method, want := range map[string]string{
		"spaced": "", "nullable": `App\Mutable`, "template": "", "row": "", "line": "", "any": "",
		"precise": `App\Mutable`, "multiline": "", "native": "int",
		"own": "", "query": `App\Query`,
	} {
		if got := aud.GetMethodReturnType(`App\Holder`, method); got != want {
			t.Errorf("%s() returns %q, want %q", method, got, want)
		}
	}
	for prop, want := range map[string]string{"spaced": "", "nullable": `App\Mutable`, "template": ""} {
		if got := aud.GetPropertyType(`App\Holder`, prop); got != want {
			t.Errorf("$%s is %q, want %q", prop, got, want)
		}
	}
}

// Compatibility code declares a class once per version of a library: the types are those of the
// branch that runs, and unknown when nothing says which one does.
func TestConditionalClassDeclarations(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "Compat.php")
	code := `<?php
namespace App;
class Lib { public $old; public function legacy() {} }
class First { public function current(): int {} }
class Second { public function current(): Mutable {} }

if (property_exists(Lib::class, 'old')) { class PropertyThere extends First {} } else { class PropertyThere extends Second {} }
if (property_exists(Lib::class, 'new')) { class PropertyGone extends First {} } else { class PropertyGone extends Second {} }
if (!method_exists(Lib::class, 'Legacy')) { class Negated extends First {} } else { class Negated extends Second {} }
if (\PHP_VERSION_ID < 80000) { class Unknown extends First {} } else { class Unknown extends Second {} }
if (\PHP_VERSION_ID < 80000) {
    class Members { public function same(): int {} public function other(): int {} }
} else {
    class Members { public function same(): int {} public function other(): Mutable {} public function added(): int {} }
}
if (property_exists(Lib::class, 'new')) { class ElseIf extends First {} } elseif (method_exists(Lib::class, 'legacy')) { class ElseIf extends First {} } else { class ElseIf extends Second {} }
if (property_exists(Lib::class, 'old')) { class FirstOfThree extends First {} } elseif (\PHP_VERSION_ID < 80000) { class FirstOfThree extends Second {} } else { class FirstOfThree extends Second {} }
if (method_exists(Lib::class, $method)) { class Dynamic extends First {} } else { class Dynamic extends Second {} }
if (property_exists(Lib::class, SOME_MEMBER)) { class Constant extends First {} } else { class Constant extends Second {} }
if (method_exists(Lib::class, 'leg' . 'acy')) { class Concat extends First {} } else { class Concat extends Second {} }
trait A { public function current(): int {} }
trait B { public function current(): Mutable {} }
if (\PHP_VERSION_ID < 80000) {
    class TraitChoice { use A, B { A::current insteadof B; } }
} else {
    class TraitChoice { use A, B { B::current insteadof A; } }
}
trait C { public function number(): int {} public function object(): Mutable {} }
if (\PHP_VERSION_ID < 80000) {
    class AliasChoice { use C { number as current; } }
} else {
    class AliasChoice { use C { object as current; } }
}
if (property_exists(Mutual::class, 'x')) { class Mutual extends First {} } else { class Mutual extends Second {} }
`
	if err := os.WriteFile(path, []byte(code), 0o644); err != nil {
		t.Fatal(err)
	}
	aud := NewAuditor(config.Config{})
	files := map[string]string{}
	for _, class := range []string{"Lib", "First", "Second", "PropertyThere", "PropertyGone", "Negated", "Unknown", "Members", "Mutual", "ElseIf", "FirstOfThree", "Dynamic", "Constant", "A", "B", "TraitChoice", "Concat", "C", "AliasChoice"} {
		files[`App\`+class] = path
	}
	aud.Symfony = &SymfonyBridge{ClassToFile: files}
	for _, c := range []struct{ class, method, want string }{
		{"PropertyThere", "current", "int"},
		{"PropertyGone", "current", `App\Mutable`},
		{"Negated", "current", `App\Mutable`},
		{"Unknown", "current", ""},
		{"Members", "same", "int"},
		{"Members", "other", ""},
		{"Members", "added", ""},
		{"Mutual", "current", ""},
		{"ElseIf", "current", ""},
		{"Dynamic", "current", ""},
		{"Constant", "current", ""},
		{"TraitChoice", "current", ""},
		{"Concat", "current", ""},
		{"AliasChoice", "current", ""},
		{"FirstOfThree", "current", "int"},
	} {
		if got := aud.GetMethodReturnType(`App\`+c.class, c.method); got != c.want {
			t.Errorf("%s::%s() returns %q, want %q", c.class, c.method, got, c.want)
		}
	}
	if aud.IsStatelessClass(`App\Unknown`) {
		t.Error("a class whose parent is unknown passes for one without state")
	}
}

// Each condition reads the class it tests: a generated file must not read it thousands of times.
func TestConditionalClassDeclarationsAreBounded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Generated.php")
	branch := "if (property_exists(Big::class, 'x')) { class Generated extends Big {} }\n"
	code := "<?php\nnamespace App;\nclass Big { " + strings.Repeat("public function m(): int {}\n", 2000) + "}\n" + strings.Repeat(branch, 5000)
	if err := os.WriteFile(path, []byte(code), 0o644); err != nil {
		t.Fatal(err)
	}
	aud := NewAuditor(config.Config{})
	aud.Symfony = &SymfonyBridge{ClassToFile: map[string]string{`App\Generated`: path, `App\Big`: path}}
	start := time.Now()
	if got := aud.GetMethodReturnType(`App\Generated`, "m"); got != "" {
		t.Errorf("m() returns %q, want an unknown type", got)
	}
	if aud.IsStatelessClass(`App\Generated`) {
		t.Error("a class with too many declarations passes for one without state")
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("read in %s", took)
	}
}
