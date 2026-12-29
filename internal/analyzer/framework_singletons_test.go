package analyzer

import (
	"sort"
	"strings"
	"testing"

	"github.com/igor-php/igor-php/pkg/symbol"
	sitter "github.com/tree-sitter/go-tree-sitter"
	php "github.com/tree-sitter/tree-sitter-php/bindings/go"
)

type defaultSafeNamespacesEngine struct {
	mockEngine
	safePrefixes []string
}

func (e *defaultSafeNamespacesEngine) IsSafeNamespace(className string) bool {
	trimmed := strings.TrimPrefix(className, "\\")
	for _, prefix := range e.safePrefixes {
		if strings.HasPrefix(trimmed, strings.TrimPrefix(prefix, "\\")) {
			return true
		}
	}
	return false
}

func findingsByMarkerWithEngine(t *testing.T, code string, engine Engine) map[string][]string {
	t.Helper()
	content := []byte(code)
	p := sitter.NewParser()
	_ = p.SetLanguage(sitter.NewLanguage(php.LanguagePHP()))
	tree := p.Parse(content, nil)
	defer tree.Close()

	v := NewVisitor(content, engine)
	v.Walk(tree.RootNode())

	lines := strings.Split(code, "\n")
	got := make(map[string][]string)
	for _, f := range v.Findings() {
		line := lines[f.Line-1]
		marker := "(unmarked line " + strings.TrimSpace(line) + ")"
		if i := strings.Index(line, "// "); i >= 0 {
			marker = strings.TrimSpace(line[i+3:])
		}
		got[marker] = append(got[marker], f.Rule+":"+f.Severity)
		if f.Rule == symbol.RuleSingletonMutation && f.Callee != nil {
			t.Errorf("known persistent framework mutation %q must not carry Callee (would downgrade to unread WARNING): %+v", marker, f.Callee)
		}
	}
	for _, rules := range got {
		sort.Strings(rules)
	}
	return got
}

func TestFrameworkSingletons_DetectedUnderDefaultSafeNamespaces(t *testing.T) {
	engine := &defaultSafeNamespacesEngine{
		safePrefixes: []string{
			"Symfony\\",
			"Doctrine\\",
			"Psr\\",
			"IgorPhp\\IgorBundle\\",
			"Twig\\",
			"ApiPlatform\\",
		},
	}

	got := findingsByMarkerWithEngine(t, `<?php
namespace App\Service;

use Doctrine\Common\EventManager;
use Doctrine\DBAL\Configuration as DBALConfiguration;
use Doctrine\DBAL\Connection;
use Doctrine\ORM\Configuration as ORMConfiguration;
use Doctrine\ORM\EntityManagerInterface;
use Doctrine\ORM\Query\FilterCollection;
use Doctrine\Persistence\ManagerRegistry;
use Psr\Cache\CacheItemPoolInterface;
use Symfony\Component\EventDispatcher\EventDispatcher;
use Symfony\Component\EventDispatcher\EventDispatcherInterface;
use Symfony\Component\HttpFoundation\RequestStack;
use Symfony\Component\Routing\Generator\UrlGeneratorInterface;
use Symfony\Component\Routing\RequestContext;
use Symfony\Component\Routing\RouterInterface;
use Symfony\Contracts\Cache\CacheInterface;
use Symfony\Contracts\EventDispatcher\EventDispatcherInterface as ContractsDispatcherInterface;
use Twig\Environment;

class FrameworkSingletonAuditTarget
{
    public function __construct(
        private EntityManagerInterface $em,
        private ManagerRegistry $registry,
        private FilterCollection $filters,
        private EventManager $eventManager,
        private ORMConfiguration $ormConfig,
        private DBALConfiguration $dbalConfig,
        private Connection $connection,
        private Environment $twig,
        private EventDispatcherInterface $dispatcher,
        private EventDispatcher $concreteDispatcher,
        private ContractsDispatcherInterface $contractsDispatcher,
        private RequestContext $requestContext,
        private RouterInterface $router,
        private UrlGeneratorInterface $urlGenerator,
        private CacheInterface $cache,
        private CacheItemPoolInterface $pool,
        private RequestStack $requestStack,
    ) {}

    public function doctrineFilters(): void
    {
        $this->em->getFilters()->disable('softdeleteable'); // em filters disable
        $this->em->getFilters()->enable('tenant'); // em filters enable
        $this->em->getFilters()->enable('tenant')->setParameter('id', 42); // em filters enable setParameter
        $this->em->getFilters()->getFilter('tenant')->setParameter('org', 7); // em getFilter setParameter
        $this->registry->getManager()->getFilters()->disable('softdeleteable'); // registry getManager filters disable
        $this->registry->getManagerForClass('App\\Entity\\User')->getFilters()->disable('softdeleteable'); // registry getManagerForClass filters disable
        $this->filters->disable('softdeleteable'); // injected FilterCollection disable
        $localFilters = $this->em->getFilters();
        $localFilters->enable('archived'); // local FilterCollection enable
    }

    public function doctrineEventManagerAndConfig(object $listener, object $subscriber, object $logger): void
    {
        $this->em->getEventManager()->addEventListener(['postFlush'], $listener); // em eventManager addEventListener
        $this->em->getEventManager()->addEventSubscriber($subscriber); // em eventManager addEventSubscriber
        $this->em->getEventManager()->removeEventListener(['postFlush'], $listener); // em eventManager removeEventListener
        $this->em->getEventManager()->removeEventSubscriber($subscriber); // em eventManager removeEventSubscriber
        $this->eventManager->addEventListener(['onFlush'], $listener); // injected EventManager addEventListener
        $this->em->getConfiguration()->setSQLLogger($logger); // em config setSQLLogger
        $this->em->getConfiguration()->addCustomStringFunction('FOO', 'App\\DQL\\Foo'); // em config addCustomStringFunction
        $this->connection->getConfiguration()->setMiddlewares([]); // dbal conn config setMiddlewares
        $this->ormConfig->setAutoGenerateProxyClasses(true); // injected ORM config set
        $this->dbalConfig->setMiddlewares([]); // injected DBAL config set
        $this->em->setConfiguration($this->ormConfig); // em direct setConfiguration
    }

    public function twigMutations(object $ext, object $filter, object $fn, object $test, object $parser, object $visitor, object $loader): void
    {
        $this->twig->addGlobal('tenant', 'acme'); // twig addGlobal
        $this->twig->addExtension($ext); // twig addExtension
        $this->twig->addFilter($filter); // twig addFilter
        $this->twig->addFunction($fn); // twig addFunction
        $this->twig->addTest($test); // twig addTest
        $this->twig->addTokenParser($parser); // twig addTokenParser
        $this->twig->addNodeVisitor($visitor); // twig addNodeVisitor
        $this->twig->addRuntimeLoader($loader); // twig addRuntimeLoader
        $this->twig->setTimezone('America/New_York'); // twig setTimezone
    }

    public function eventDispatcherMutations(callable $cb, object $sub): void
    {
        $this->dispatcher->addListener('kernel.response', $cb); // dispatcher addListener
        $this->dispatcher->addSubscriber($sub); // dispatcher addSubscriber
        $this->dispatcher->removeListener('kernel.response', $cb); // dispatcher removeListener
        $this->dispatcher->removeSubscriber($sub); // dispatcher removeSubscriber
        $this->concreteDispatcher->addListener('app.ev', $cb); // concrete dispatcher addListener
        $this->contractsDispatcher->addListener('app.ev', $cb); // contracts dispatcher addListener
    }

    public function routingContextMutations(): void
    {
        $this->requestContext->setHost('evil.example'); // requestContext setHost
        $this->requestContext->setParameter('_locale', 'de'); // requestContext setParameter
        $this->router->getContext()->setHost('evil.example'); // router getContext setHost
        $this->urlGenerator->getContext()->setScheme('https'); // urlGenerator getContext setScheme
        $ctx = $this->router->getContext();
        $ctx->setBaseUrl('/tenant'); // local RequestContext setBaseUrl
    }

    public function safeOperationsMustNotReport(object $entity, object $item, object $event): void
    {
        $this->em->persist($entity);
        $this->em->remove($entity);
        $this->em->flush();
        $this->em->clear();
        $this->em->refresh($entity);
        $this->em->detach($entity);
        $this->em->merge($entity);

        $em = $this->em;
        $em->persist($entity);
        $em->remove($entity);
        $em->flush();
        $em->clear();

        $this->registry->getManager()->persist($entity);
        $this->registry->getManager()->remove($entity);
        $this->registry->getManager()->flush();
        $this->registry->getManager()->clear();

        $this->connection->insert('audit_log', ['id' => 1]);
        $this->pool->save($item);
        $this->pool->clear();
        $this->cache->delete('k');
        $this->requestStack->getSession()->set('theme', 'dark');
        $this->requestStack->getCurrentRequest()->attributes->set('tenant', 'acme');
        $this->twig->render('home.html.twig', ['x' => 1]);
        $this->dispatcher->dispatch($event);
        $this->router->generate('home');
        $this->requestContext->getHost();
    }

    public function finallyRestoredMustNotReport(): void
    {
        $filters = $this->em->getFilters();
        try {
            $filters->disable('x');
            $this->safeRead();
        } finally {
            $filters->enable('x');
        }

        $this->em->getFilters()->disable('softdeleteable');
        try {
            $this->safeRead();
        } finally {
            $this->em->getFilters()->enable('softdeleteable');
        }

        try {
            $this->filters->disable('archived');
            $this->safeRead();
        } finally {
            $this->filters->enable('archived');
        }

        $wasEnabled = $this->em->getFilters()->isEnabled('tenant');
        try {
            if (!$wasEnabled) {
                $this->em->getFilters()->enable('tenant')->setParameter('id', 12);
            }
            $this->safeRead();
        } finally {
            if (!$wasEnabled) {
                $this->em->getFilters()->disable('tenant');
            }
        }

        if (!$this->filters->isEnabled('locale')) {
            $this->filters->enable('locale');
            try {
                $this->safeRead();
            } finally {
                $this->filters->disable('locale');
            }
        }

        $context = $this->router->getContext();
        $original = ['host' => $context->getHost(), 'scheme' => $context->getScheme()];
        $context->setHost('tenant.example');
        $context->setScheme('https');
        try {
            if (count($original) > 1 && 'https' === $original['scheme']) {
                echo $original['host'];
            }
        } finally {
            $context->setHost($original['host']);
            $context->setScheme($original['scheme']);
        }

        $oldHost = $this->router->getContext()->getHost();
        $this->router->getContext()->setHost('tenant.example');
        try {
            $this->safeRead();
        } finally {
            $this->router->getContext()->setHost($oldHost);
        }
    }

    public function unbalancedFinallyMustReport(bool $maybe, bool $skip): void
    {
        $filters = $this->em->getFilters();
        try {
            $filters->disable('x'); // mismatched disable x
            $this->safeRead();
        } finally {
            $filters->enable('y'); // mismatched enable y
        }

        try {
            $this->filters->disable('z'); // conditional finally disable
        } finally {
            if ($maybe) {
                $this->filters->enable('z'); // conditional finally enable
            }
        }

        $this->em->getFilters()->disable('w'); // early return before try disable
        if ($skip) {
            return;
        }
        try {
            $this->safeRead();
        } finally {
            $this->em->getFilters()->enable('w'); // early return finally enable
        }
    }

    public function unknownStartingStateMustReport(int $id): void
    {
        try {
            $this->filters->enable('tenant'); // enable of a filter that may be on
            $this->safeRead();
        } finally {
            $this->filters->disable('tenant'); // disable of a filter that was maybe on
        }

        $wasEnabled = $this->filters->isEnabled('other');
        try {
            if (!$wasEnabled) {
                $this->filters->enable('org'); // enable guarded by another filter
            }
        } finally {
            if (!$wasEnabled) {
                $this->filters->disable('org'); // disable guarded by another filter
            }
        }

        if (!$this->filters->isEnabled('late')) {
            $this->filters->enable('late'); // enable tested again in finally
        }
        try {
            $this->safeRead();
        } finally {
            if (!$this->filters->isEnabled('late')) {
                $this->filters->disable('late'); // disable tested again in finally
            }
        }

        try {
            $this->filters->disable('archived');
        } finally {
            $this->filters->enable('archived')->setParameter('id', $id); // parameter set in finally
        }
    }

    public function wrongContextRestoreMustReport(): void
    {
        $context = $this->router->getContext();
        $original = ['host' => $context->getHost(), 'scheme' => $context->getScheme()];
        $context->setHost('tenant.example'); // host never restored
        try {
            $this->safeRead();
        } finally {
            $context->setHost($original['scheme']); // host restored from the scheme
        }

        $saved = ['url' => $context->getBaseUrl()];
        $saved['url'] = '/tenant';
        $context->setBaseUrl('/other'); // base url saved then changed
        try {
            $this->safeRead();
        } finally {
            $context->setBaseUrl($saved['url']); // base url restored from a changed value
        }
    }

    public function changedSavedValuesMustReport(array $options): void
    {
        $context = $this->router->getContext();
        $port = ['http' => $context->getHttpPort()];
        $context->setHttpPort(8080); // port saved then incremented
        try {
            $port['http']++;
        } finally {
            $context->setHttpPort($port['http']); // port restored from an incremented value
        }

        $url = ['base' => $context->getBaseUrl()];
        $context->setBaseUrl('/other'); // url saved then unset
        try {
            unset($url['base']);
        } finally {
            $context->setBaseUrl($url['base']); // url restored after unset
        }

        $host = ['name' => $context->getHost()];
        $context->setHost('other'); // host saved then sorted
        try {
            array_pop($host);
        } finally {
            $context->setHost($host['name']); // host restored after a change by reference
        }

        try {
            $this->filters->disable($options['filter']); // disable of an entry that changes
            $options['filter'] = 'other';
        } finally {
            $this->filters->enable($options['filter']); // enable of an entry that changed
        }
    }

    public function unrelatedGettersMustNotReport(): void
    {
        $this->getSettings()->getConfiguration()->setOption('x', 1);
        $this->getReport()->getFilters()->enable('x');
        $this->getBus()->getEventManager()->addListener('x');
        $this->getEntityManager()->getFilters()->enable('x'); // filter of an undeclared getEntityManager
    }

    private function safeRead(): void {}
}
`, engine)

	want := map[string][]string{
		"port saved then incremented":                 {"DetectSingletonMutation:ERROR"},
		"port restored from an incremented value":     {"DetectSingletonMutation:ERROR"},
		"url saved then unset":                        {"DetectSingletonMutation:ERROR"},
		"url restored after unset":                    {"DetectSingletonMutation:ERROR"},
		"host saved then sorted":                      {"DetectSingletonMutation:ERROR"},
		"host restored after a change by reference":   {"DetectSingletonMutation:ERROR"},
		"disable of an entry that changes":            {"DetectSingletonMutation:ERROR"},
		"enable of an entry that changed":             {"DetectSingletonMutation:ERROR"},
		"em filters disable":                          {"DetectSingletonMutation:ERROR"},
		"em filters enable":                           {"DetectSingletonMutation:ERROR"},
		"em filters enable setParameter":              {"DetectSingletonMutation:ERROR", "DetectSingletonMutation:ERROR"},
		"em getFilter setParameter":                   {"DetectSingletonMutation:ERROR"},
		"registry getManager filters disable":         {"DetectSingletonMutation:ERROR"},
		"registry getManagerForClass filters disable": {"DetectSingletonMutation:ERROR"},
		"injected FilterCollection disable":           {"DetectSingletonMutation:ERROR"},
		"local FilterCollection enable":               {"DetectSingletonMutation:ERROR"},
		"em eventManager addEventListener":            {"DetectSingletonMutation:ERROR"},
		"em eventManager addEventSubscriber":          {"DetectSingletonMutation:ERROR"},
		"em eventManager removeEventListener":         {"DetectSingletonMutation:ERROR"},
		"em eventManager removeEventSubscriber":       {"DetectSingletonMutation:ERROR"},
		"injected EventManager addEventListener":      {"DetectSingletonMutation:ERROR"},
		"em config setSQLLogger":                      {"DetectSingletonMutation:ERROR"},
		"em config addCustomStringFunction":           {"DetectSingletonMutation:ERROR"},
		"dbal conn config setMiddlewares":             {"DetectSingletonMutation:ERROR"},
		"injected ORM config set":                     {"DetectSingletonMutation:ERROR"},
		"injected DBAL config set":                    {"DetectSingletonMutation:ERROR"},
		"em direct setConfiguration":                  {"DetectSingletonMutation:ERROR"},
		"twig addGlobal":                              {"DetectSingletonMutation:ERROR"},
		"twig addExtension":                           {"DetectSingletonMutation:ERROR"},
		"twig addFilter":                              {"DetectSingletonMutation:ERROR"},
		"twig addFunction":                            {"DetectSingletonMutation:ERROR"},
		"twig addTest":                                {"DetectSingletonMutation:ERROR"},
		"twig addTokenParser":                         {"DetectSingletonMutation:ERROR"},
		"twig addNodeVisitor":                         {"DetectSingletonMutation:ERROR"},
		"twig addRuntimeLoader":                       {"DetectSingletonMutation:ERROR"},
		"twig setTimezone":                            {"DetectSingletonMutation:ERROR"},
		"dispatcher addListener":                      {"DetectSingletonMutation:ERROR"},
		"dispatcher addSubscriber":                    {"DetectSingletonMutation:ERROR"},
		"dispatcher removeListener":                   {"DetectSingletonMutation:ERROR"},
		"dispatcher removeSubscriber":                 {"DetectSingletonMutation:ERROR"},
		"concrete dispatcher addListener":             {"DetectSingletonMutation:ERROR"},
		"contracts dispatcher addListener":            {"DetectSingletonMutation:ERROR"},
		"requestContext setHost":                      {"DetectSingletonMutation:ERROR"},
		"requestContext setParameter":                 {"DetectSingletonMutation:ERROR"},
		"router getContext setHost":                   {"DetectSingletonMutation:ERROR"},
		"urlGenerator getContext setScheme":           {"DetectSingletonMutation:ERROR"},
		"local RequestContext setBaseUrl":             {"DetectSingletonMutation:ERROR"},
		"mismatched disable x":                        {"DetectSingletonMutation:ERROR"},
		"mismatched enable y":                         {"DetectSingletonMutation:ERROR"},
		"conditional finally disable":                 {"DetectSingletonMutation:ERROR"},
		"conditional finally enable":                  {"DetectSingletonMutation:ERROR"},
		"early return before try disable":             {"DetectSingletonMutation:ERROR"},
		"early return finally enable":                 {"DetectSingletonMutation:ERROR"},
		"enable of a filter that may be on":           {"DetectSingletonMutation:ERROR"},
		"disable of a filter that was maybe on":       {"DetectSingletonMutation:ERROR"},
		"enable guarded by another filter":            {"DetectSingletonMutation:ERROR"},
		"disable guarded by another filter":           {"DetectSingletonMutation:ERROR"},
		"enable tested again in finally":              {"DetectSingletonMutation:ERROR"},
		"disable tested again in finally":             {"DetectSingletonMutation:ERROR"},
		"parameter set in finally":                    {"DetectSingletonMutation:ERROR"},
		"host never restored":                         {"DetectSingletonMutation:ERROR"},
		"host restored from the scheme":               {"DetectSingletonMutation:ERROR"},
		"base url saved then changed":                 {"DetectSingletonMutation:ERROR"},
		"base url restored from a changed value":      {"DetectSingletonMutation:ERROR"},
		"filter of an undeclared getEntityManager":    {"DetectSingletonMutation:ERROR"},
	}

	for marker, expected := range want {
		if strings.Join(got[marker], ",") != strings.Join(expected, ",") {
			t.Errorf("%s: got %v, want %v", marker, got[marker], expected)
		}
	}
	for marker, actual := range got {
		if _, ok := want[marker]; !ok {
			t.Errorf("unexpected finding %v on %s", actual, marker)
		}
	}
}
