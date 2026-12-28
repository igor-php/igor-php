package auditor

import (
	"os"
	"path/filepath"
	"testing"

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
			`Doctrine\ORM\Query`:                                               paths["DoctrineORM2.php"],
			`Doctrine\ORM\Cache`:                                               paths["DoctrineORM2.php"],
			`Doctrine\ORM\EntityManagerInterface`:                              paths["DoctrineORM2.php"],
			`Doctrine\ORM\EntityRepository`:                                    paths["DoctrineORM2.php"],
			`Doctrine\Bundle\DoctrineBundle\Repository\LazyServiceEntityRepository`: paths["DoctrineORM2.php"],
			`Doctrine\Bundle\DoctrineBundle\Repository\ServiceEntityRepository`:     paths["DoctrineORM2.php"],
			`Psr\Cache\CacheItemInterface`:                                     paths["DoctrineORM2.php"],
			`Psr\Cache\CacheItemPoolInterface`:                                 paths["DoctrineORM2.php"],
			`App\Repository\ItemRepository`:                                    paths["ItemRepository.php"],
			`App\Service\ItemCacheService`:                                     paths["ItemCacheService.php"],
			`App\Controller\ItemController`:                                    paths["ItemController.php"],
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
	} {
		if got := normalizeDocblockType(raw); got != want {
			t.Errorf("normalizeDocblockType(%q) = %q, want %q", raw, got, want)
		}
	}

	docNamedOther := "/** @var LoggerInterface $other */"
	if got := extractDocblockVarTag(docNamedOther, "em"); got != "" {
		t.Errorf("expected empty type when @var names another variable, got %q", got)
	}
	docNamedTargetFirst := "/** @var $em EntityManagerInterface */"
	if got := extractDocblockVarTag(docNamedTargetFirst, "em"); got != "EntityManagerInterface" {
		t.Errorf("expected EntityManagerInterface for '@var $em Type', got %q", got)
	}
}
