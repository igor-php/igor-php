package auditor

import (
	"testing"

	"github.com/igor-php/igor-php/internal/config"
	"github.com/igor-php/igor-php/pkg/symbol"
)

func TestSafeNamespaces_PersistentFrameworkMutationsAndPropagation(t *testing.T) {
	dir := t.TempDir()
	paths := writeFiles(t, dir, map[string]string{
		"EntityRepository.php": `<?php
namespace Doctrine\ORM;
class EntityRepository {
    public function getEntityManager(): EntityManagerInterface {}
}`,
		"EntityManagerInterface.php": `<?php
namespace Doctrine\ORM;
use Doctrine\Common\EventManager;
use Doctrine\DBAL\Connection;
use Doctrine\ORM\Query\FilterCollection;
interface EntityManagerInterface {
    public function getFilters(): FilterCollection;
    public function getEventManager(): EventManager;
    public function getConfiguration(): Configuration;
    public function getConnection(): Connection;
    public function persist(object $entity): void;
    public function remove(object $entity): void;
    public function flush(): void;
    public function clear(): void;
    public function setConfiguration(Configuration $config): void;
}`,
		"FilterCollection.php": `<?php
namespace Doctrine\ORM\Query;
use Doctrine\ORM\Query\Filter\SQLFilter;
class FilterCollection {
    public function enable(string $name): SQLFilter {}
    public function disable(string $name): SQLFilter {}
    public function getFilter(string $name): SQLFilter {}
    public function isEnabled(string $name): bool { return true; }
}`,
		"SQLFilter.php": `<?php
namespace Doctrine\ORM\Query\Filter;
abstract class SQLFilter {
    public function setParameter(string $name, mixed $value): self { return $this; }
}`,
		"EventManager.php": `<?php
namespace Doctrine\Common;
class EventManager {
    public function addEventListener(string|array $events, object $listener): void {}
    public function removeEventListener(string|array $events, object $listener): void {}
}`,
		"Configuration.php": `<?php
namespace Doctrine\ORM;
class Configuration {
    public function setSQLLogger(?object $logger): void {}
}`,
		"Connection.php": `<?php
namespace Doctrine\DBAL;
class Connection {
    public function insert(string $table, array $data): int { return 1; }
}`,
		"Environment.php": `<?php
namespace Twig;
class Environment {
    public function addGlobal(string $name, mixed $value): void {}
    public function render(string $name, array $context = []): string { return ''; }
}`,
		"EventDispatcherInterface.php": `<?php
namespace Symfony\Component\EventDispatcher;
interface EventDispatcherInterface {
    public function addListener(string $eventName, callable|array $listener, int $priority = 0): void;
    public function dispatch(object $event, ?string $eventName = null): object;
}`,
		"RouterInterface.php": `<?php
namespace Symfony\Component\Routing;
interface RouterInterface {
    public function getContext(): RequestContext;
    public function generate(string $name, array $parameters = []): string;
}`,
		"RequestContext.php": `<?php
namespace Symfony\Component\Routing;
class RequestContext {
    public function setHost(string $host): static { return $this; }
    public function getHost(): string { return 'localhost'; }
}`,
		"TenantRepository.php": `<?php
namespace App\Repository;
use Doctrine\ORM\EntityRepository;
class TenantRepository extends EntityRepository {
    public function addEntity(object $entity): void {
        $em = $this->getEntityManager();
        $em->persist($entity);
        $em->flush();
    }
    public function setRawFilterMode(): void {
        $this->getEntityManager()->getFilters()->disable('softdeleteable');
    }
    public function withTemporaryRawFilter(callable $work): mixed {
        $filters = $this->getEntityManager()->getFilters();
        try {
            $filters->disable('softdeleteable');
            return $work();
        } finally {
            $filters->enable('softdeleteable');
        }
    }
}`,
		"SharedTenantHelper.php": `<?php
namespace App\Service;
use Doctrine\ORM\EntityManagerInterface;
use Twig\Environment;
class SharedTenantHelper {
    public function __construct(private EntityManagerInterface $em, private Environment $twig) {}
    public function disableSoftDelete(): void {
        $this->em->getFilters()->disable('softdeleteable');
    }
    public function setTwigTenant(string $tenant): void {
        $this->twig->addGlobal('tenant', $tenant);
    }
    public function setWithRestoredFilter(): void {
        try {
            $this->em->getFilters()->disable('softdeleteable');
        } finally {
            $this->em->getFilters()->enable('softdeleteable');
        }
    }
}`,
		"TransientTenantHelper.php": `<?php
namespace App\Service;
use Doctrine\ORM\EntityManagerInterface;
use Symfony\Component\EventDispatcher\EventDispatcherInterface;
use Symfony\Component\Routing\RouterInterface;
use Twig\Environment;
class TransientTenantHelper {
    public function __construct(
        private EntityManagerInterface $em,
        private Environment $twig,
        private EventDispatcherInterface $dispatcher,
        private RouterInterface $router,
    ) {}
    public function setFilterOff(): void {
        $this->em->getFilters()->disable('softdeleteable');
    }
    public function setFilterOffThroughLocal(): void {
        $em = $this->em;
        $em->getFilters()->disable('softdeleteable');
    }
    public function setGlobalTenant(string $tenant): void {
        $this->twig->addGlobal('tenant', $tenant);
    }
    public function registerRuntimeListener(callable $cb): void {
        $this->dispatcher->addListener('kernel.response', $cb);
    }
    public function setRouterHost(string $host): void {
        $this->router->getContext()->setHost($host);
    }
    public function setSavedEntity(object $entity): void {
        $this->em->persist($entity);
        $this->em->flush();
    }
}`,
		"TenantController.php": `<?php
namespace App\Controller;
use App\Repository\TenantRepository;
use App\Service\SharedTenantHelper;
use App\Service\TransientTenantHelper;
use Doctrine\ORM\EntityManagerInterface;
use Symfony\Component\EventDispatcher\EventDispatcherInterface;
use Symfony\Component\Routing\RouterInterface;
use Twig\Environment;
class TenantController {
    public function __construct(
        private TenantRepository $repo,
        private SharedTenantHelper $sharedHelper,
        private TransientTenantHelper $transientHelper,
        private EntityManagerInterface $em,
        private Environment $twig,
        private EventDispatcherInterface $dispatcher,
        private RouterInterface $router,
    ) {}
    public function directFilterLeak(): void {
        $this->em->getFilters()->enable('tenant')->setParameter('id', 1);
    }
    public function directTwigLeak(): void {
        $this->twig->addGlobal('k', 'v');
    }
    public function directDispatcherLeak(callable $cb): void {
        $this->dispatcher->addListener('app.event', $cb);
    }
    public function directRouterContextLeak(): void {
        $this->router->getContext()->setHost('evil.example');
    }
    public function directSafeUnitOfWork(object $e): void {
        $this->em->persist($e);
        $this->em->remove($e);
        $this->em->flush();
        $this->em->clear();
        $this->twig->render('base.html.twig');
        $this->dispatcher->dispatch($e);
        $this->router->generate('home');
    }
    public function directRestoredFilter(): void {
        $filters = $this->em->getFilters();
        try {
            $filters->disable('softdeleteable');
        } finally {
            $filters->enable('softdeleteable');
        }
    }
    public function viaRepoSafeAdd(object $e): void {
        $this->repo->addEntity($e);
    }
    public function viaRepoFilterLeak(): void {
        $this->repo->setRawFilterMode();
    }
    public function viaRepoRestoredFilter(): void {
        $this->repo->withTemporaryRawFilter(static fn () => null);
    }
    public function viaSharedHelperFilter(): void {
        $this->sharedHelper->disableSoftDelete();
    }
    public function viaSharedHelperTwig(): void {
        $this->sharedHelper->setTwigTenant('acme');
    }
    public function viaSharedHelperRestored(): void {
        $this->sharedHelper->setWithRestoredFilter();
    }
    public function viaTransientHelperFilter(): void {
        $this->transientHelper->setFilterOff();
    }
    public function viaTransientHelperLocal(): void {
        $this->transientHelper->setFilterOffThroughLocal();
    }
    public function viaTransientHelperTwig(): void {
        $this->transientHelper->setGlobalTenant('acme');
    }
    public function viaTransientHelperDispatcher(callable $cb): void {
        $this->transientHelper->registerRuntimeListener($cb);
    }
    public function viaTransientHelperRouter(): void {
        $this->transientHelper->setRouterHost('evil.example');
    }
    public function viaTransientHelperSafeSave(object $e): void {
        $this->transientHelper->setSavedEntity($e);
    }
}`,
	})

	aud := NewAuditor(config.DefaultConfig())
	aud.Symfony = &SymfonyBridge{
		Framework: FrameworkSymfony,
		Container: &symbol.SymfonyContainer{
			Definitions: map[string]symbol.SymfonyService{
				"doctrine": {Class: `Doctrine\Bundle\DoctrineBundle\Registry`, Shared: true, Resettable: true},
				"doctrine.orm.default_entity_manager": {
					Class:  `Doctrine\ORM\EntityManager`,
					Shared: true,
				},
				"twig":                              {Class: `Twig\Environment`, Shared: true},
				"event_dispatcher":                  {Class: `Symfony\Component\EventDispatcher\EventDispatcher`, Shared: true},
				"router.default":                    {Class: `Symfony\Bundle\FrameworkBundle\Routing\Router`, Shared: true},
				`App\Repository\TenantRepository`:   {Class: `App\Repository\TenantRepository`, Shared: true},
				`App\Service\SharedTenantHelper`:    {Class: `App\Service\SharedTenantHelper`, Shared: true},
				`App\Service\TransientTenantHelper`: {Class: `App\Service\TransientTenantHelper`, Shared: false},
				`App\Controller\TenantController`:   {Class: `App\Controller\TenantController`, Shared: true},
			},
			Aliases: map[string]any{
				`Doctrine\ORM\EntityManagerInterface`:                        "doctrine.orm.default_entity_manager",
				`Symfony\Component\EventDispatcher\EventDispatcherInterface`: "event_dispatcher",
				`Symfony\Component\Routing\RouterInterface`:                  "router.default",
			},
		},
		ClassToFile: map[string]string{
			`Doctrine\ORM\EntityRepository`:                              paths["EntityRepository.php"],
			`Doctrine\ORM\EntityManagerInterface`:                        paths["EntityManagerInterface.php"],
			`Doctrine\ORM\Query\FilterCollection`:                        paths["FilterCollection.php"],
			`Doctrine\ORM\Query\Filter\SQLFilter`:                        paths["SQLFilter.php"],
			`Doctrine\Common\EventManager`:                               paths["EventManager.php"],
			`Doctrine\ORM\Configuration`:                                 paths["Configuration.php"],
			`Doctrine\DBAL\Connection`:                                   paths["Connection.php"],
			`Twig\Environment`:                                           paths["Environment.php"],
			`Symfony\Component\EventDispatcher\EventDispatcherInterface`: paths["EventDispatcherInterface.php"],
			`Symfony\Component\Routing\RouterInterface`:                  paths["RouterInterface.php"],
			`Symfony\Component\Routing\RequestContext`:                   paths["RequestContext.php"],
			`App\Repository\TenantRepository`:                            paths["TenantRepository.php"],
			`App\Service\SharedTenantHelper`:                             paths["SharedTenantHelper.php"],
			`App\Service\TransientTenantHelper`:                          paths["TransientTenantHelper.php"],
			`App\Controller\TenantController`:                            paths["TenantController.php"],
		},
	}

	var results []symbol.AuditStatus
	for _, name := range []string{"TenantController.php", "TenantRepository.php", "SharedTenantHelper.php", "TransientTenantHelper.php"} {
		findings, err := aud.Audit(paths[name], nil)
		if err != nil {
			t.Fatal(err)
		}
		results = append(results, symbol.AuditStatus{FilePath: paths[name], Findings: findings})
	}

	aud.ResolveDependencyMutations(results)

	var findings []symbol.Finding
	for _, r := range results {
		findings = append(findings, r.Findings...)
	}

	assertDependencyCalls(t, findings, "TenantController", []dependencyCallCase{
		// Direct persistent framework singleton mutations stay ERROR
		{"directFilterLeak", callError, "", "enabling and parameterizing a Doctrine filter persists in EntityManager"},
		{"directTwigLeak", callError, "", "Twig\\Environment::addGlobal() mutates shared Twig globals"},
		{"directDispatcherLeak", callError, "", "EventDispatcherInterface::addListener() mutates the shared dispatcher"},
		{"directRouterContextLeak", callError, "", "RouterInterface::getContext()->setHost() mutates shared RequestContext"},

		// Safe UnitOfWork and read/render/dispatch operations produce no findings
		{"directSafeUnitOfWork", callDropped, "", "UnitOfWork and non-mutating framework calls remain safe"},
		{"directRestoredFilter", callDropped, "", "disable('softdeleteable') restored by enable('softdeleteable') in finally"},

		// Repository & shared helper methods: safe ones drop, leaks are reported at their source
		{"viaRepoSafeAdd", callDropped, "", "addEntity() only persists and flushes through EntityManager"},
		{"viaRepoFilterLeak", callDropped, "TenantRepository::setRawFilterMode", "setRawFilterMode() disables a filter on $this->getEntityManager()->getFilters(), reported in TenantRepository"},
		{"viaRepoRestoredFilter", callDropped, "", "withTemporaryRawFilter() restores the filter in finally"},
		{"viaSharedHelperFilter", callDropped, "SharedTenantHelper::disableSoftDelete", "disableSoftDelete() is reported once in SharedTenantHelper"},
		{"viaSharedHelperTwig", callDropped, "SharedTenantHelper::setTwigTenant", "setTwigTenant() is reported once in SharedTenantHelper"},
		{"viaSharedHelperRestored", callDropped, "", "setWithRestoredFilter() restores the filter in finally"},

		// Transient helper methods: not reported on the transient helper itself, so propagated as ERROR on caller!
		{"viaTransientHelperFilter", callError, "", "TransientTenantHelper::setFilterOff() mutates shared FilterCollection"},
		{"viaTransientHelperLocal", callError, "", "a filter reached through a local EntityManager stays off too"},
		{"viaTransientHelperTwig", callError, "", "TransientTenantHelper::setGlobalTenant() mutates shared Twig\\Environment"},
		{"viaTransientHelperDispatcher", callError, "", "TransientTenantHelper::registerRuntimeListener() mutates shared EventDispatcher"},
		{"viaTransientHelperRouter", callError, "", "TransientTenantHelper::setRouterHost() mutates shared RequestContext"},
		{"viaTransientHelperSafeSave", callDropped, "", "TransientTenantHelper::setSavedEntity() only calls persist() and flush()"},
	})
}
