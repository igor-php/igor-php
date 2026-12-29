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

// mockEngine implements the Engine interface for testing.
type mockEngine struct {
	auditedClasses    []string
	methodReturnTypes map[string]string
	propertyTypes     map[string]string
	recordedCalls     []string
	recordedParents   map[string]string
	declaredMethods   map[string][]string
	definedServices   map[string]bool
	unresetServices   map[string]bool
	doctrineEntities  map[string]bool
	resetMethods      map[string][][]string
	facades           map[string]string
	services          map[string]string
}

func (m *mockEngine) FacadeService(className string) string {
	return m.facades[className]
}

func (m *mockEngine) ServiceClass(id string) string {
	return m.services[id]
}

func (m *mockEngine) RecordMethodCall(callerClass, callerMethod, calleeClass, calleeMethod string) {
	m.recordedCalls = append(m.recordedCalls, callerClass+"::"+callerMethod+" -> "+calleeClass+"::"+calleeMethod)
}

func (m *mockEngine) RecordClassParent(className, parentClassName string) {
	if m.recordedParents == nil {
		m.recordedParents = make(map[string]string)
	}
	m.recordedParents[className] = parentClassName
}

func (m *mockEngine) RecordMethodDeclared(className, methodName string) {
	if m.declaredMethods == nil {
		m.declaredMethods = make(map[string][]string)
	}
	m.declaredMethods[className] = append(m.declaredMethods[className], methodName)
}

func (m *mockEngine) RecordClassAudited(name string) {
	m.auditedClasses = append(m.auditedClasses, name)
}

func (m *mockEngine) IsExplicitlyNonShared(_ string) bool {
	return false
}

func (m *mockEngine) IsSafeNamespace(_ string) bool {
	return false
}

func (m *mockEngine) GetPropertyType(className, propertyName string) string {
	return m.propertyTypes[className+"::"+propertyName]
}

func (m *mockEngine) GetMethodReturnType(className, methodName string) string {
	if m.methodReturnTypes != nil {
		key := className + "::" + methodName
		if ret, exists := m.methodReturnTypes[key]; exists {
			return ret
		}
	}
	return ""
}

func (m *mockEngine) IsSharedService(className string) bool {
	lower := strings.ToLower(className)
	if strings.Contains(lower, "span") || strings.Contains(lower, "dto") {
		return false
	}
	return true
}

func (m *mockEngine) HasServiceDefinition(className string) bool {
	return m.definedServices[className]
}

func (m *mockEngine) MissingResetTag(className string) bool {
	return m.unresetServices[className]
}

func (m *mockEngine) IsDoctrineEntity(className string) bool {
	norm := strings.TrimPrefix(className, "\\")
	for entity, active := range m.doctrineEntities {
		if active && strings.EqualFold(strings.TrimPrefix(entity, "\\"), norm) {
			return true
		}
	}
	return false
}

func (m *mockEngine) IsResettable(className string) bool {
	lower := strings.ToLower(className)
	if strings.Contains(lower, "doctrine\\orm\\entitymanager") ||
		strings.Contains(lower, "doctrine\\persistence\\objectmanager") ||
		strings.Contains(lower, "doctrine\\odm\\mongodb\\documentmanager") {
		return true
	}
	return className == "Xynnn\\GoogleTagManagerBundle\\Service\\GoogleTagManagerInterface" || className == "App\\Service\\ResettableService" || m.resetMethods[className] != nil
}

func (m *mockEngine) ResetMethods(className string) [][]string {
	return m.resetMethods[className]
}

func TestPHPVisitor_Mutation(t *testing.T) {
	code := `<?php
class MyService {
    private $prop;
    public function set($v) {
        $this->prop = $v;
    }
}`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	engine := &mockEngine{}
	v := NewVisitor(content, engine)
	v.Walk(tree.RootNode())

	findings := v.Findings()
	if len(findings) == 0 {
		t.Fatal("Expected at least one finding for state mutation, got 0")
	}

	found := false
	for _, f := range findings {
		if f.Severity == "ERROR" && f.Message != "" {
			found = true
			break
		}
	}

	if !found {
		t.Error("Expected an ERROR finding for state mutation")
	}

	if len(engine.auditedClasses) == 0 || engine.auditedClasses[0] != "MyService" {
		t.Errorf("Expected class 'MyService' to be recorded as audited, got %v", engine.auditedClasses)
	}
}

func TestPHPVisitor_ResetInterface(t *testing.T) {
	code := `<?php
class MyService implements Symfony\Contracts\Service\ResetInterface {
    private $prop;
    public function set($v) {
        $this->prop = $v;
    }
    public function reset() {
        // Not resetting $prop
    }
}`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	engine := &mockEngine{}
	v := NewVisitor(content, engine)
	v.Walk(tree.RootNode())

	findings := v.Findings()
	found := false
	for _, f := range findings {
		if f.Severity == "WARNING" && (f.Message == "Property 'prop' of MyService is mutated but not reset in reset().") {
			found = true
			break
		}
	}

	if !found {
		t.Error("Expected a WARNING finding for missing reset in ResetInterface")
	}
}

func TestPHPVisitor_DetectSingletonMutationRule(t *testing.T) {
	code := `<?php
class MyService {
    private $googleTagManager;
    public function set($v) {
        $this->googleTagManager->addPush([
            'event' => 'userEmailCaptured',
        ]);
    }
}`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	engine := &mockEngine{}
	v := NewVisitor(content, engine)
	v.Walk(tree.RootNode())

	findings := v.Findings()
	found := false
	expectedMsg := "Mutation detected on an injected dependency ($this->googleTagManager). Risk of State Leak in a worker."
	for _, f := range findings {
		if f.Severity == "ERROR" && f.Message == expectedMsg {
			found = true
			break
		}
	}

	if !found {
		t.Errorf("Expected an ERROR finding with message: %q, got: %v", expectedMsg, findings)
	}
}

func TestPHPVisitor_DetectClosureStateLeakRule(t *testing.T) {
	code := `<?php
class MyService {
    private $dispatcher;
    public function createGtmCookie($event) {
        $family = 'test';
        $optin = true;
        $this->dispatcher->addListener('response', function ($event) use ($family, $optin) {
            // leak
        });
    }
}`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	engine := &mockEngine{}
	v := NewVisitor(content, engine)
	v.Walk(tree.RootNode())

	findings := v.Findings()
	found := false
	expectedMsg := "Potential Memory Leak: Injection of a closure capturing local state into a shared service."
	for _, f := range findings {
		if f.Severity == "ERROR" && f.Message == expectedMsg {
			found = true
			break
		}
	}

	if !found {
		t.Errorf("Expected an ERROR finding with message: %q, got: %v", expectedMsg, findings)
	}
}

func TestPHPVisitor_DetectSingletonMutationRule_BypassedIfResettable(t *testing.T) {
	code := `<?php
namespace App\Listener;

use Xynnn\GoogleTagManagerBundle\Service\GoogleTagManagerInterface;

class MyListener {
    private GoogleTagManagerInterface $googleTagManager;
    
    public function set($v) {
        $this->googleTagManager->addPush([
            'event' => 'userEmailCaptured',
        ]);
    }
}`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	engine := &mockEngine{}
	v := NewVisitor(content, engine)
	v.Walk(tree.RootNode())

	findings := v.Findings()
	if len(findings) != 0 {
		t.Errorf("Expected 0 findings because the dependency is resettable, got: %v", findings)
	}
}

func TestPHPVisitor_DetectSingletonMutationRule_BypassedIfClassImplementsResetAndResetsProp(t *testing.T) {
	code := `<?php
class MyService implements Symfony\Contracts\Service\ResetInterface {
    private $orExpression;
    
    public function set($v) {
        $this->orExpression->add($v);
    }
    
    public function reset() {
        $this->orExpression = null;
    }
}`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	engine := &mockEngine{}
	v := NewVisitor(content, engine)
	v.Walk(tree.RootNode())

	findings := v.Findings()
	if len(findings) != 0 {
		t.Errorf("Expected 0 findings because the class implements ResetInterface and resets the property, got: %v", findings)
	}
}

func TestPHPVisitor_DetectSingletonMutationRule_WarnsIfClassImplementsResetButForgetsToResetProp(t *testing.T) {
	code := `<?php
class MyService implements Symfony\Contracts\Service\ResetInterface {
    private $orExpression;
    
    public function set($v) {
        $this->orExpression->add($v);
    }
    
    public function reset() {
        // forgot to reset orExpression
    }
}`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	engine := &mockEngine{}
	v := NewVisitor(content, engine)
	v.Walk(tree.RootNode())

	findings := v.Findings()
	found := false
	expectedMsg := "Property 'orExpression' of MyService is mutated but not reset in reset()."
	for _, f := range findings {
		if f.Severity == "WARNING" && f.Message == expectedMsg {
			found = true
			break
		}
	}

	if !found {
		t.Errorf("Expected a WARNING finding with message %q, got: %v", expectedMsg, findings)
	}
}

func TestPHPVisitor_TryFinallyCleanup(t *testing.T) {
	code := `<?php
class AuthorizationChecker {
    private array $tokenStack = [];
    private array $accessDecisionStack = [];
    private $someProp;
    private $anotherProp;

    public function isGranted($attribute, $subject = null): bool
    {
        $this->accessDecisionStack[] = 'decision';
        $this->someProp = 'someValue';
        $this->anotherProp = 'anotherValue';

        try {
            return true;
        } finally {
            array_pop($this->accessDecisionStack);
            $this->someProp = null;
            unset($this->anotherProp);
        }
    }

    public function isGrantedForUser($user, $attribute): bool
    {
        $this->tokenStack[] = 'token';

        try {
            return $this->isGranted($attribute);
        } finally {
            array_pop($this->tokenStack);
        }
    }
}`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	engine := &mockEngine{}
	v := NewVisitor(content, engine)
	v.Walk(tree.RootNode())

	findings := v.Findings()
	if len(findings) != 0 {
		t.Errorf("Expected 0 findings because the state mutations are perfectly cleaned up in finally blocks, got: %v", findings)
	}
}

func TestPHPVisitor_ClassIsResettableFromSymfony_BypassesDirectMutationAndEnforcesResetCheck(t *testing.T) {
	// ResettableService is defined in mockEngine as IsResettable = true
	code := `<?php
namespace App\Service;

class ResettableService {
    private $cache;
    
    public function mutate($v) {
        $this->cache = $v;
    }
    
    public function reset() {
        // forgot to reset $cache
    }
}`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	engine := &mockEngine{}
	v := NewVisitor(content, engine)
	v.Walk(tree.RootNode())

	findings := v.Findings()
	found := false
	expectedMsg := "Property 'cache' of ResettableService is mutated but not reset in reset()."
	for _, f := range findings {
		if f.Severity == "WARNING" && f.Message == expectedMsg {
			found = true
			break
		}
	}

	if !found {
		t.Errorf("Expected an IncompleteReset WARNING finding for missing reset because the class is marked resettable by Symfony, got: %v", findings)
	}
}

func TestPHPVisitor_ResetInterfaceWithoutKernelResetTag_IsNotResettable(t *testing.T) {
	// A bundle registers the service without autoconfiguration: it implements ResetInterface but
	// is not tagged kernel.reset, so services_resetter never calls reset() (#118)
	code := `<?php
namespace App\Service;

use Symfony\Contracts\Service\ResetInterface;

class BundleCollector implements ResetInterface {
    private $events = [];

    public function collect($e) {
        $this->events[] = $e;
    }

    public function reset(): void {
        $this->events = [];
    }
}`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	run := func(engine *mockEngine) []symbol.Finding {
		v := NewVisitor(content, engine)
		v.Walk(tree.RootNode())
		return v.Findings()
	}

	hasError := func(findings []symbol.Finding) bool {
		for _, f := range findings {
			if f.Severity == "ERROR" && strings.Contains(f.Message, "events") {
				return true
			}
		}
		return false
	}

	// Defined in the service map, not resettable there: the header no longer decides
	defined := run(&mockEngine{definedServices: map[string]bool{"App\\Service\\BundleCollector": true}})
	if !hasError(defined) {
		t.Errorf("Expected an ERROR on the mutation of $events because the container never resets the service, got: %v", defined)
	}

	// Not in the service map (a parent class, no bundle): the ResetInterface header still counts
	undefined := run(&mockEngine{})
	if hasError(undefined) {
		t.Errorf("Expected no ERROR when the class is not in the service map and implements ResetInterface, got: %v", undefined)
	}
}

func TestPHPVisitor_DetectSingletonMutation_NewPrefixes(t *testing.T) {
	methods := []string{"disable", "enable", "clear", "remove"}
	for _, m := range methods {
		code := fmt.Sprintf(`<?php
class MyService {
    private $someInjectedProp;
    public function set($v) {
        $this->someInjectedProp->%s($v);
    }
}`, m)
		content := []byte(code)

		p := sitter.NewParser()
		lang := sitter.NewLanguage(php.LanguagePHP())
		_ = p.SetLanguage(lang)
		tree := p.Parse(content, nil)
		defer tree.Close()

		engine := &mockEngine{}
		v := NewVisitor(content, engine)
		v.Walk(tree.RootNode())

		findings := v.Findings()
		found := false
		expectedMsg := "Mutation detected on an injected dependency ($this->someInjectedProp). Risk of State Leak in a worker."
		for _, f := range findings {
			if f.Severity == "ERROR" && f.Message == expectedMsg {
				found = true
				break
			}
		}

		if !found {
			t.Errorf("Expected an ERROR finding with message: %q for method %s, got: %v", expectedMsg, m, findings)
		}
	}
}

func TestPHPVisitor_DetectSingletonMutation_ChainedCalls(t *testing.T) {
	code := `<?php
class MyService {
    private $injectedRegistry;
    public function update($v) {
        $this->injectedRegistry->getManager()->getFilters()->disable($v);
    }
}`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	engine := &mockEngine{}
	v := NewVisitor(content, engine)
	v.Walk(tree.RootNode())

	findings := v.Findings()
	found := false
	expectedMsg := "Mutation detected on an injected dependency ($this->injectedRegistry). Risk of State Leak in a worker."
	for _, f := range findings {
		if f.Severity == "ERROR" && f.Message == expectedMsg {
			found = true
			break
		}
	}

	if !found {
		t.Errorf("Expected an ERROR finding for chained call with message: %q, got: %v", expectedMsg, findings)
	}
}

func TestPHPVisitor_DetectSingletonMutation_ResetInterfaceException(t *testing.T) {
	code := `<?php
class MyService implements Symfony\Contracts\Service\ResetInterface {
    private $injectedRegistry;
    public function update($v) {
        $this->injectedRegistry->getManager()->getFilters()->disable($v);
    }
    public function reset() {
        // We do not reset the injected service reference itself, but we implement ResetInterface
    }
}`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	engine := &mockEngine{}
	v := NewVisitor(content, engine)
	v.Walk(tree.RootNode())

	findings := v.Findings()
	// Should be 0 findings because class implements ResetInterface
	if len(findings) != 0 {
		t.Errorf("Expected 0 findings because the class implements ResetInterface, got: %v", findings)
	}
}

func TestPHPVisitor_DetectSingletonMutation_LocalSharedVariableTracking(t *testing.T) {
	code := `<?php
class DisableSoftDeleteableFilter {
    protected function filterProperty() {
        $entityManager = $this->getManagerRegistry()->getManagerForClass();
        $entityManager->getFilters()->disable('softdeleteable');
    }
}`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	engine := &mockEngine{}
	v := NewVisitor(content, engine)
	v.Walk(tree.RootNode())

	findings := v.Findings()
	found := false
	expectedMsg := "Mutation detected on a local reference to a shared service ($entityManager). Risk of State Leak in a worker."
	for _, f := range findings {
		if f.Severity == "ERROR" && f.Message == expectedMsg {
			found = true
			break
		}
	}

	if !found {
		t.Errorf("Expected an ERROR finding for local variable tracking with message: %q, got: %v", expectedMsg, findings)
	}
}

func TestPHPVisitor_DetectSingletonMutation_HeuristicsBypass(t *testing.T) {
	code := `<?php
class MyService {
    public function test() {
        // Heuristic 1: new instantiations
        $ticket = new Ticket();
        $ticket->setIsConnectionAllowed(true);

        // Heuristic 2: QueryBuilders and Expressions
        $expr = $this->queryBuilder->expr()->orX();
        $expr->add('some_like_expr');
    }
}`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	engine := &mockEngine{}
	v := NewVisitor(content, engine)
	v.Walk(tree.RootNode())

	findings := v.Findings()
	// Should be 0 findings because all mutations are bypassed by our smart heuristics
	if len(findings) != 0 {
		t.Errorf("Expected 0 findings because of smart heuristics bypass, got: %v", findings)
	}
}

func TestPHPVisitor_DetectSingletonMutation_DoctrineQueryBypass(t *testing.T) {
	code := `<?php
class CustomerParameterRepository {
    public function findCustomersConfigValues($configurationKey, $shortname) {
        $entityManager = $this->getEntityManager();
        $query = $entityManager->createQuery("SELECT c FROM App\\Entity\\Customer c");
        $query->setParameter('customerShortName', $shortname);
        $query->setParameter('configName', $configurationKey);
        
        $nativeQuery = $entityManager->createNativeQuery("SELECT * FROM customer", $rsm);
        $nativeQuery->setParameter('customerShortName', $shortname);
        
        $namedQuery = $entityManager->createNamedQuery("findActive");
        $namedQuery->setParameter('status', 1);

        return $query->getResult();
    }
}`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	engine := &mockEngine{}
	v := NewVisitor(content, engine)
	v.Walk(tree.RootNode())

	findings := v.Findings()
	// Should be 0 findings because $query is created using a factory method and is not a local shared reference.
	if len(findings) != 0 {
		t.Errorf("Expected 0 findings because Doctrine Query is transient, got: %v", findings)
	}
}

func TestPHPVisitor_DetectSingletonMutation_InfrastructureTaintBreakers(t *testing.T) {
	code := `<?php
class ValidationAndCacheService {
	private $context;
	private $cache;
	private $repository;

	public function testValidator() {
		// Chained buildViolation with addViolation
		$this->context->buildViolation("Error message")
			->setParameter("{{ value }}", "test")
			->addViolation();
	}

	public function testCache() {
		// Cache items
		$item = $this->cache->getItem("some_key");
		$item->set("cached_value");
	}

	public function testRepositoryAndEntity() {
		// Repository find and entity mutation
		$entity = $this->repository->findOneBy(["id" => 123]);
		$entity->setValue("new_value");
	}
}`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	engine := &mockEngine{}
	v := NewVisitor(content, engine)
	v.Walk(tree.RootNode())

	findings := v.Findings()
	// Should be 0 findings because the chains are broken by buildViolation, getItem, and findOneBy.
	if len(findings) != 0 {
		t.Errorf("Expected 0 findings because of infrastructure Taint Breakers, got: %v", findings)
	}
}
func TestPHPVisitor_InheritedPropertyReset(t *testing.T) {
	code := `<?php
abstract class AbstractAdapter implements Symfony\Contracts\Service\ResetInterface {
    protected $sale;
    public function reset() {
        unset($this->sale);
    }
}

class ConcreteAdapter implements Symfony\Contracts\Service\ResetInterface {
    public function setSale($s) {
        $this->sale = $s; // Mutation of an inherited property (not locally declared)
    }
}

class ConcreteAdapterWithLocalProps implements Symfony\Contracts\Service\ResetInterface {
    private $localProp; // Locally declared property
    public function setLocalProp($val) {
        $this->localProp = $val; // Mutation of local property
    }
    // Forgets to implement reset() or doesn't reset $localProp
}`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	engine := &mockEngine{}
	v := NewVisitor(content, engine)
	v.Walk(tree.RootNode())

	findings := v.Findings()
	// Should only find the warning for 'localProp' in ConcreteAdapterWithLocalProps,
	// and NOT for 'sale' in ConcreteAdapter or AbstractAdapter (since AbstractAdapter resets it).
	foundLocalPropWarning := false
	foundSaleWarning := false

	for _, f := range findings {
		if f.Message == "Property 'sale' of ConcreteAdapter is mutated but not reset in reset()." {
			foundSaleWarning = true
		}
		if f.Message == "Property 'localProp' of ConcreteAdapterWithLocalProps is mutated but not reset in reset()." {
			foundLocalPropWarning = true
		}
	}

	if foundSaleWarning {
		t.Error("Expected no warning for inherited property 'sale' in ConcreteAdapter")
	}
	if !foundLocalPropWarning {
		t.Error("Expected a warning for local property 'localProp' in ConcreteAdapterWithLocalProps")
	}
}

type mockSafeNamespaceEngine struct {
	mockEngine
	safeNamespace string
}

func (m *mockSafeNamespaceEngine) IsSafeNamespace(className string) bool {
	return className == m.safeNamespace
}

func TestPHPVisitor_IsSafeNamespaceBypass(t *testing.T) {
	code := `<?php
namespace Symfony\Component\HttpClient;

class CachingHttpClient {
    public function doSomething() {
        static $attemptTag = null;
    }
}`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	engine := &mockSafeNamespaceEngine{
		safeNamespace: "Symfony\\Component\\HttpClient\\CachingHttpClient",
	}
	v := NewVisitor(content, engine)
	v.Walk(tree.RootNode())

	findings := v.Findings()
	if len(findings) > 0 {
		t.Errorf("Expected 0 findings inside safe namespace, got %d: %v", len(findings), findings)
	}
}

func TestPHPVisitor_RecordsCallGraphEdgeForSafeNamespaceCaller(t *testing.T) {
	code := `<?php
namespace App;

class SafeCaller {
    private TargetService $target;

    public function run() {
        $this->target->mutate();
    }
}`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	engine := &mockSafeNamespaceEngine{
		safeNamespace: "App\\SafeCaller",
	}
	v := NewVisitor(content, engine)
	v.Walk(tree.RootNode())

	if findings := v.Findings(); len(findings) > 0 {
		t.Errorf("expected 0 findings inside safe namespace caller, got %d: %v", len(findings), findings)
	}

	want := "App\\SafeCaller::run -> App\\TargetService::mutate"
	for _, call := range engine.recordedCalls {
		if call == want {
			return
		}
	}
	t.Errorf("expected recordedCalls to contain %q, got %v", want, engine.recordedCalls)
}

func TestPHPVisitor_StaticMutationAndDependencies(t *testing.T) {
	code := `<?php
class MyStaticService {
    private static $cache;
    public function set($v) {
        self::$cache = $v;
    }
}`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	engine := &mockEngine{}
	v := NewVisitor(content, engine)

	// Test SetDependencies
	deps := []string{"App\\SomeDependency"}
	v.SetDependencies(deps)

	v.Walk(tree.RootNode())

	findings := v.Findings()
	for _, f := range findings {
		t.Logf("Found finding: Message=%q, Severity=%q, Deps=%v", f.Message, f.Severity, f.Dependencies)
	}

	if len(findings) == 0 {
		t.Fatal("Expected at least one finding for static state mutation, got 0")
	}

	found := false
	for _, f := range findings {
		// Use strings.Contains to be resilient to exact message format
		if strings.Contains(f.Message, "cache") {
			found = true
			// Verify dependency was attached
			if len(f.Dependencies) != 1 || f.Dependencies[0] != "App\\SomeDependency" {
				t.Errorf("Expected dependency 'App\\SomeDependency' in finding, got: %v", f.Dependencies)
			}
		}
	}

	if !found {
		t.Error("Expected a static state mutation finding for self::$cache")
	}
}

func TestPHPVisitor_ConstructorPromotionAndAttributes(t *testing.T) {
	code := `<?php
class AdvancedService {
    private string $normalProp;

    public function __construct(
        string $normalParam,
        #[WorkerSafe]
        private readonly string $promotedReadonlyProp,
        private string $promotedProp
    ) {
        $this->normalProp = $normalParam;
    }
}`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	engine := &mockEngine{}
	v := NewVisitor(content, engine)

	var classNode *sitter.Node
	for i := uint(0); i < tree.RootNode().ChildCount(); i++ {
		child := tree.RootNode().Child(i)
		if child.Kind() == "class_declaration" {
			classNode = child
			break
		}
	}

	if classNode != nil {
		v.handleClass(classNode)
	}

	// Verify property types and declarations were extracted correctly
	if tType, ok := v.propertyTypes["promotedReadonlyProp"]; !ok || tType != "string" {
		t.Errorf("Expected promotedReadonlyProp to have type 'string', got: %s", tType)
	}
	if tType, ok := v.propertyTypes["promotedProp"]; !ok || tType != "string" {
		t.Errorf("Expected promotedProp to have type 'string', got: %s", tType)
	}
	if !v.declaredProps["promotedProp"] {
		t.Error("Expected promotedProp to be registered as declared")
	}
	if !v.readonlyProps["promotedReadonlyProp"] {
		t.Error("Expected promotedReadonlyProp to be registered as readonly")
	}
	if !v.workerSafeProps["promotedReadonlyProp"] {
		t.Error("Expected promotedReadonlyProp to be registered as WorkerSafe")
	}
}

func TestPHPVisitor_EdgeCases(t *testing.T) {
	// 1. Test resolveFQCN
	t.Run("resolveFQCN cases", func(t *testing.T) {
		v := &PHPVisitor{
			lines: []string{
				"use App\\Service\\FooService as Foo;",
				"use App\\Service\\BarService;",
			},
			namespace: "App\\Controller",
		}

		// Absolute FQCN
		if res := v.resolveFQCN("\\Some\\Absolute\\Class"); res != "Some\\Absolute\\Class" {
			t.Errorf("Expected Some\\Absolute\\Class, got %s", res)
		}

		// Alias import
		if res := v.resolveFQCN("Foo"); res != "App\\Service\\FooService" {
			t.Errorf("Expected App\\Service\\FooService, got %s", res)
		}

		// Direct import
		if res := v.resolveFQCN("BarService"); res != "App\\Service\\BarService" {
			t.Errorf("Expected App\\Service\\BarService, got %s", res)
		}

		// Fallback to namespace
		if res := v.resolveFQCN("MyController"); res != "App\\Controller\\MyController" {
			t.Errorf("Expected App\\Controller\\MyController, got %s", res)
		}

		// Fallback without namespace
		vNoNS := &PHPVisitor{}
		if res := vNoNS.resolveFQCN("MyClass"); res != "MyClass" {
			t.Errorf("Expected MyClass, got %s", res)
		}
	})

	// 2. Test getClassBody nil check
	t.Run("getClassBody with nil node", func(t *testing.T) {
		v := &PHPVisitor{}
		if res := v.getClassBody(nil); res != nil {
			t.Error("Expected nil body for nil class node")
		}
	})

	// 3. Test isSuperglobal for other variables
	t.Run("isSuperglobal other cases", func(t *testing.T) {
		if isSuperglobal("$this") {
			t.Error("Expected $this to not be a superglobal")
		}
		if !isSuperglobal("$_GET") {
			t.Error("Expected $_GET to be a superglobal")
		}
	})

	// 4. Test handleFunctionCall nil safety
	t.Run("handleFunctionCall nil safety", func(t *testing.T) {
		v := &PHPVisitor{}
		// If n has no children, ChildByFieldName returns nil, which should exit early
		code := `<?php ;`
		content := []byte(code)
		p := sitter.NewParser()
		_ = p.SetLanguage(sitter.NewLanguage(php.LanguagePHP()))
		tree := p.Parse(content, nil)
		defer tree.Close()

		// A non-function-call node passed to handleFunctionCall should just return safely
		v.handleFunctionCall(tree.RootNode())
	})
}

func TestPHPVisitor_DoctrineEntityManager_Lifecycle(t *testing.T) {
	code := `<?php
class DoctrineService {
    private \Doctrine\ORM\EntityManagerInterface $em;

    public function __construct(\Doctrine\ORM\EntityManagerInterface $em) {
        $this->em = $em;
    }

    public function testRemove($product) {
        $this->em->remove($product); // Safe, whitelisted direct call
    }

    public function testClear() {
        $this->em->clear(); // Safe, whitelisted direct call
    }

    public function testSetConfiguration($config) {
        $this->em->setConfiguration($config); // Unsafe: direct call but NOT on UnitOfWork whitelist
    }

    public function testChainedDisable() {
        $this->em->getFilters()->disable('softdeleteable'); // Unsafe: chained mutation call
    }
}`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	engine := &mockEngine{}
	v := NewVisitor(content, engine)
	v.Walk(tree.RootNode())

	findings := v.Findings()

	// We expect exactly 2 findings:
	// 1 for setConfiguration
	// 1 for disable ('softdeleteable') called in a chained way
	if len(findings) != 2 {
		t.Fatalf("Expected exactly 2 findings, got %d: %v", len(findings), findings)
	}

	foundSetConfiguration := false
	foundChainedDisable := false

	for _, f := range findings {
		if strings.Contains(f.Snippet, "setConfiguration") {
			foundSetConfiguration = true
		}
		if strings.Contains(f.Snippet, "disable") {
			foundChainedDisable = true
		}
	}

	if !foundSetConfiguration {
		t.Error("Expected a finding for setConfiguration on EntityManager")
	}
	if !foundChainedDisable {
		t.Error("Expected a finding for chained disable call on EntityManager filters")
	}
}

func TestPHPVisitor_SemanticTypeTracking(t *testing.T) {
	code := `<?php
class SuperService {
    private \App\Tracing\TracerInterface $tracer;
    private \App\Service\SomeSharedService $sharedService;

    public function __construct(\App\Tracing\TracerInterface $tracer, \App\Service\SomeSharedService $sharedService) {
        $this->tracer = $tracer;
        $this->sharedService = $sharedService;
    }

    public function testTransientSpan() {
        $span = $this->tracer->makeSpan();
        $span->setAttribute('key', 'value'); // Safe: Span is transient
    }

    public function testSharedServiceMutation() {
        $service = $this->sharedService->getSelf();
        $service->setSomeValue('abc'); // Unsafe: someSharedService is a shared service!
    }
}`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	engine := &mockEngine{
		methodReturnTypes: map[string]string{
			"App\\Tracing\\TracerInterface::makeSpan":  "OpenTelemetry\\API\\Trace\\Span",
			"App\\Service\\SomeSharedService::getSelf": "App\\Service\\SomeSharedService",
		},
	}
	v := NewVisitor(content, engine)
	v.Walk(tree.RootNode())

	findings := v.Findings()

	// We expect exactly 1 finding: for $service->setSomeValue('abc') since SomeSharedService is shared.
	// We expect 0 findings for $span->setAttribute('key', 'value') since Span is not shared.
	if len(findings) != 1 {
		t.Fatalf("Expected exactly 1 finding, got %d: %v", len(findings), findings)
	}

	if !strings.Contains(findings[0].Snippet, "setSomeValue") {
		t.Errorf("Expected finding to be on setSomeValue, got: %s", findings[0].Snippet)
	}
}

func TestPHPVisitor_ClassInheritance_DirectExtends(t *testing.T) {
	code := `<?php
namespace App\Service;

use Vendor\Lib\BaseService;

class ChildService extends BaseService
{
}`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	engine := &mockEngine{}
	v := NewVisitor(content, engine)
	v.Walk(tree.RootNode())

	got := engine.recordedParents["App\\Service\\ChildService"]
	want := "Vendor\\Lib\\BaseService"
	if got != want {
		t.Errorf("expected ChildService parent %q, got %q (all: %v)", want, got, engine.recordedParents)
	}
}

func TestPHPVisitor_ClassInheritance_MultiLevel(t *testing.T) {
	code := `<?php
namespace App\Service;

class GrandParentService
{
}

class ParentService extends GrandParentService
{
}

class ChildService extends ParentService
{
}`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	engine := &mockEngine{}
	v := NewVisitor(content, engine)
	v.Walk(tree.RootNode())

	if got := engine.recordedParents["App\\Service\\ChildService"]; got != "App\\Service\\ParentService" {
		t.Errorf("expected ChildService parent App\\Service\\ParentService, got %q", got)
	}
	if got := engine.recordedParents["App\\Service\\ParentService"]; got != "App\\Service\\GrandParentService" {
		t.Errorf("expected ParentService parent App\\Service\\GrandParentService, got %q", got)
	}
	if _, exists := engine.recordedParents["App\\Service\\GrandParentService"]; exists {
		t.Errorf("expected GrandParentService to have no recorded parent, got %v", engine.recordedParents)
	}
}

func TestPHPVisitor_ClassInheritance_NotRecordedForTraitsAnonymousOrImplementsOnly(t *testing.T) {
	code := `<?php
namespace App\Service;

trait MyTrait
{
}

interface MyInterface
{
}

class ImplementsOnly implements MyInterface
{
}

class AnonHost
{
    public function make()
    {
        return new class extends \ArrayObject {
        };
    }
}`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	engine := &mockEngine{}
	v := NewVisitor(content, engine)
	v.Walk(tree.RootNode())

	if len(engine.recordedParents) != 0 {
		t.Errorf("expected no recorded parents for trait/anonymous/implements-only classes, got %v", engine.recordedParents)
	}
}

func TestPHPVisitor_MethodDeclared_OnlyClassMethodsNotFreeFunctions(t *testing.T) {
	code := `<?php
namespace App\Service;

class MyService
{
    public function doWork(): void {}
    private function helper(): void {}
}

function freeFunction(): void {}`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	engine := &mockEngine{}
	v := NewVisitor(content, engine)
	v.Walk(tree.RootNode())

	methods := engine.declaredMethods["App\\Service\\MyService"]
	if len(methods) != 2 {
		t.Fatalf("expected 2 declared methods for MyService, got %v", methods)
	}
	found := map[string]bool{}
	for _, m := range methods {
		found[m] = true
	}
	if !found["doWork"] || !found["helper"] {
		t.Errorf("expected doWork and helper declared, got %v", methods)
	}

	for class, methods := range engine.declaredMethods {
		for _, m := range methods {
			if m == "freeFunction" {
				t.Errorf("free function must not be recorded as a declared method (class=%q)", class)
			}
		}
	}
}

func TestPHPVisitor_Issue59_Fixes(t *testing.T) {
	code := `<?php
class DoctrineAndChainedDemo {
    private \Doctrine\ORM\EntityManager $em;
    private \App\Service\MyFactoryClass $factory;

    public function __construct(\Doctrine\ORM\EntityManager $em, \App\Service\MyFactoryClass $factory) {
        $this->em = $em;
        $this->factory = $factory;
    }

    public function testResettableLocalVariable() {
        $manager = $this->em;
        $manager->remove($product); // Safe: $manager has type EntityManager (resettable) and remove is a UnitOfWork lifecycle method
    }

    public function testResettableLocalVariableFromMethod() {
        $manager = $this->getEntityManager();
        $manager->remove($product); // Safe: $manager type resolved from getEntityManager() return type and is resettable
    }

    public function getEntityManager(): \Doctrine\ORM\EntityManager {
        return $this->em;
    }

    public function testChainedCallsOnNonSharedService() {
        // Safe: MyFactoryClass::wrap() returns MyWrapper (which contains "dto" and is not a shared service)
        $this->factory->wrap()->setAttribute('k', 'v'); 
    }

    public function testChainedCallsOnSharedService() {
        // Unsafe: MyFactoryClass::getSharedReceiver() returns AnotherSharedService (shared service!)
        $this->factory->getSharedReceiver()->setAttribute('k', 'v'); 
    }
}`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	engine := &mockEngine{
		methodReturnTypes: map[string]string{
			"DoctrineAndChainedDemo::getEntityManager":        "Doctrine\\ORM\\EntityManager",
			"App\\Service\\MyFactoryClass::wrap":              "App\\ValueObject\\MyWrapperDto",
			"App\\Service\\MyFactoryClass::getSharedReceiver": "App\\Service\\AnotherSharedService",
		},
	}
	v := NewVisitor(content, engine)
	v.Walk(tree.RootNode())

	findings := v.Findings()

	// We expect exactly 1 finding: for the chained call on the shared service.
	// The other three cases (resettable local variable, resettable from method call, and non-shared chained call) should pass!
	if len(findings) != 1 {
		t.Fatalf("Expected exactly 1 finding, got %d: %v", len(findings), findings)
	}

	if !strings.Contains(findings[0].Snippet, "getSharedReceiver()->setAttribute") {
		t.Errorf("Expected finding to be on getSharedReceiver()->setAttribute, got: %s", findings[0].Snippet)
	}
}

func TestPHPVisitor_DestructorDetection(t *testing.T) {
	code := `<?php
class SharedService {
    public function __destruct() {
        // Unsafe: shared service destructors are not invoked in persistent worker mode
    }
}

class TransientService {
    public function __destruct() {
        // Safe: transient/non-shared service destructors are invoked when they go out of scope
    }
}

#[WorkerSafe]
class SafeService {
    public function __destruct() {
        // Safe: marked as WorkerSafe
    }
}

class SafeMethodService {
    #[WorkerSafe]
    public function __destruct() {
        // Safe: marked as WorkerSafe
    }
}
`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	// Engine configuration where TransientService is explicitly non-shared
	engine := &mockEngine{}
	v := NewVisitor(content, engine)

	// Set TransientService as non-shared
	nonShared := make(NonSharedServiceMap)
	nonShared["TransientService"] = true
	v.SetNonSharedServices(nonShared)

	v.Walk(tree.RootNode())

	findings := v.Findings()

	// We expect exactly 1 finding: on SharedService::__destruct()
	if len(findings) != 1 {
		t.Fatalf("Expected exactly 1 finding, got %d: %v", len(findings), findings)
	}

	finding := findings[0]
	if !strings.Contains(finding.Message, "__destruct()") {
		t.Errorf("Expected message to mention __destruct(), got: %s", finding.Message)
	}
	if finding.Severity != "ERROR" {
		t.Errorf("Expected severity to be ERROR, got: %s", finding.Severity)
	}
	if !strings.Contains(finding.Remediation, "Destructors") {
		t.Errorf("Expected remediation to mention Destructors, got: %s", finding.Remediation)
	}
}

func TestPHPVisitor_DependencyInSafeNamespace_BypassesMutation(t *testing.T) {
	code := `<?php
class ServiceWithSafeDependency {
    private \Symfony\Component\HttpClient\CachingHttpClient $client;

    public function __construct(\Symfony\Component\HttpClient\CachingHttpClient $client) {
        $this->client = $client;
    }

    public function testMutate() {
        $this->client->setSomeOption('val'); // Safe because CachingHttpClient is in a safe namespace
    }
}`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	engine := &mockSafeNamespaceEngine{
		safeNamespace: "Symfony\\Component\\HttpClient\\CachingHttpClient",
	}
	v := NewVisitor(content, engine)
	v.Walk(tree.RootNode())

	findings := v.Findings()
	if len(findings) > 0 {
		t.Errorf("Expected 0 findings when dependency is in a safe namespace, got %d: %v", len(findings), findings)
	}
}

func TestPHPVisitor_ProcessStateMutations(t *testing.T) {
	code := `<?php
class ProcessRisks {
    public function dangerousOps() {
        chdir('/tmp');
        \chdir('/var');
        umask(0077);
        mb_internal_encoding('ISO-8859-1');
        mb_regex_encoding('ASCII');
        bcscale(8);
        set_error_handler('my_handler');
        set_exception_handler('my_handler');
        register_shutdown_function('cleanup');
        gc_disable();
        header('X-Worker: 1');
        http_response_code(500);
        session_start();
        session_id('sess123');
        session_destroy();
        date_default_timezone_set('UTC');
        ini_set('memory_limit', '1G');
        setlocale(LC_ALL, 'fr_FR');
        error_reporting(E_ALL);
        putenv('FOO=bar');
    }

    public function ignoredOps() {
        // @igor-ignore
        chdir('/tmp');
        // @igor-ignore
        gc_disable();
    }

    #[\App\Attribute\WorkerSafe]
    public function workerSafeOps() {
        chdir('/tmp');
        gc_disable();
    }

    public function safeGetters() {
        $a = mb_internal_encoding();
        $b = mb_regex_encoding();
        $c = bcscale();
        $d = http_response_code();
        $e = session_id();
        $f = umask();
    }
}`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	v := NewVisitor(content, nil)
	v.Walk(tree.RootNode())

	findings := v.Findings()
	// dangerousOps has 20 calls (all dangerous).
	// ignoredOps has 2 calls ignored via @igor-ignore.
	// workerSafeOps has 2 calls ignored via #[WorkerSafe].
	expectedCount := 20
	if len(findings) != expectedCount {
		t.Fatalf("Expected %d findings, got %d: %+v", expectedCount, len(findings), findings)
	}

	findingMap := make(map[string]symbol.Finding)
	for _, f := range findings {
		if f.Severity != "WARNING" {
			t.Errorf("Expected WARNING severity for process mutation finding '%s', got %s", f.Message, f.Severity)
		}
		if f.Remediation == "" {
			t.Errorf("Expected non-empty remediation for finding '%s'", f.Message)
		}
		findingMap[f.Snippet] = f
	}

	// Specific assertion checks
	chdirFinding, exists := findingMap["chdir('/tmp')"]
	if !exists {
		t.Errorf("Expected finding for chdir('/tmp')")
	} else {
		if !strings.Contains(chdirFinding.Message, "working directory") {
			t.Errorf("Unexpected message for chdir: %s", chdirFinding.Message)
		}
		if !strings.Contains(chdirFinding.Remediation, "absolute paths") {
			t.Errorf("Unexpected remediation for chdir: %s", chdirFinding.Remediation)
		}
	}

	gcFinding, exists := findingMap["gc_disable()"]
	if !exists {
		t.Errorf("Expected finding for gc_disable()")
	} else {
		if !strings.Contains(gcFinding.Message, "garbage collector") {
			t.Errorf("Unexpected message for gc_disable: %s", gcFinding.Message)
		}
		if !strings.Contains(gcFinding.Remediation, "Disabling the cyclic garbage collector") {
			t.Errorf("Unexpected remediation for gc_disable: %s", gcFinding.Remediation)
		}
	}
}

func TestPHPVisitor_ExpandedProcessStateMutations(t *testing.T) {
	code := `<?php
namespace App\Service;

use Carbon\Carbon;
use Carbon\CarbonImmutable;
use Illuminate\Support\Carbon as LaravelCarbon;
use Symfony\Component\Clock\Clock;
use function App\Helper\setcookie as shadowed_setcookie;

class ExpandedProcessRisks {
    public function dangerousStaticCalls(object $mockClock): void {
        Carbon::setTestNow('2025-01-01 00:00:00');
        Carbon::setTestNow();
        CarbonImmutable::setTestNow('2025-01-01 00:00:00');
        Carbon::setLocale('fr');
        CarbonImmutable::setLocale('de');
        LaravelCarbon::setTestNow('2025-01-01 00:00:00');
        LaravelCarbon::setLocale('es');
        Clock::set($mockClock);
        \Symfony\Component\Clock\Clock::set($mockClock);
    }

    public function dangerousFunctionCalls(): string {
        header_remove();
        header_remove('X-Powered-By');
        setcookie('theme', 'dark');
        setrawcookie('token', 'abc');
        stream_wrapper_register('mem', 'App\\Stream\\MemStream');
        stream_wrapper_unregister('mem');
        stream_context_set_default(['http' => ['timeout' => 2]]);
        libxml_use_internal_errors(true);
        ob_start();
        $this->render();
        return ob_get_clean();
    }

    public function safeCalls(): array {
        $internal = libxml_use_internal_errors();
        $now = Carbon::now();
        $testNow = Carbon::getTestNow();
        $locale = Carbon::getLocale();
        $clock = Clock::get();
        shadowed_setcookie('a', 'b');
        Carbon::setLocale();
        CarbonImmutable::setLocale();
        LaravelCarbon::setLocale();
        Clock::set();
        setcookie();
        setrawcookie();
        stream_wrapper_register();
        stream_wrapper_unregister();
        stream_context_set_default();

        return [
            $internal, $now, $testNow, $locale, $clock,
            Carbon::setTestNow(...),
            Clock::set(...),
            header_remove(...),
            setcookie(...),
            libxml_use_internal_errors(...),
            ob_start(...),
        ];
    }
}`
	content := []byte(code)
	p := sitter.NewParser()
	_ = p.SetLanguage(sitter.NewLanguage(php.LanguagePHP()))
	tree := p.Parse(content, nil)
	defer tree.Close()

	v := NewVisitor(content, nil)
	v.Walk(tree.RootNode())

	wantSnippets := []string{
		"Carbon::setTestNow('2025-01-01 00:00:00')",
		"Carbon::setTestNow()",
		"CarbonImmutable::setTestNow('2025-01-01 00:00:00')",
		"Carbon::setLocale('fr')",
		"CarbonImmutable::setLocale('de')",
		"LaravelCarbon::setTestNow('2025-01-01 00:00:00')",
		"LaravelCarbon::setLocale('es')",
		"Clock::set($mockClock)",
		`\Symfony\Component\Clock\Clock::set($mockClock)`,
		"header_remove()",
		"header_remove('X-Powered-By')",
		"setcookie('theme', 'dark')",
		"setrawcookie('token', 'abc')",
		`stream_wrapper_register('mem', 'App\\Stream\\MemStream')`,
		"stream_wrapper_unregister('mem')",
		"stream_context_set_default(['http' => ['timeout' => 2]])",
		"libxml_use_internal_errors(true)",
		"ob_start()",
	}

	findings := v.Findings()
	if len(findings) != len(wantSnippets) {
		t.Fatalf("expected %d findings, got %d: %+v", len(wantSnippets), len(findings), findings)
	}
	for i, want := range wantSnippets {
		got := findings[i]
		if got.Rule != symbol.RuleProcessStateMutation {
			t.Errorf("finding %d (%s): got rule %s, want %s", i, got.Snippet, got.Rule, symbol.RuleProcessStateMutation)
		}
		if got.Severity != "WARNING" {
			t.Errorf("finding %d (%s): got severity %s, want WARNING", i, got.Snippet, got.Severity)
		}
		if got.Snippet != want {
			t.Errorf("finding %d: got snippet %q, want %q", i, got.Snippet, want)
		}
		if got.Remediation == "" {
			t.Errorf("finding %d (%s): empty remediation", i, got.Snippet)
		}
	}
}

func TestPHPVisitor_NamespacedAndShadowedFunctions(t *testing.T) {
	code := `<?php
namespace App\Service;

use function App\Helper\header;
use function App\Helper\custom_chdir as chdir;
use function App\Helper\{umask, custom_sess as session_start};

function gc_disable() {
    // Local user-defined function in same file
}

class CustomHelpersService {
    public function execute() {
        // Shadowed via "use function App\Helper\header" -> NOT a global process mutation
        header('X-App: 1');

        // Explicit fully qualified call \header() -> TARGETS GLOBAL BUILTIN -> MUST WARN!
        \header('X-Global: 1');

        // Shadowed via "use function ... as chdir" -> NOT a global process mutation
        chdir('/tmp');

        // Shadowed via grouped "use function" -> NOT a global process mutation
        umask(0077);
        session_start();

        // Shadowed via top-level function gc_disable() in file -> NOT a global process mutation
        gc_disable();

        // Not shadowed: falls back to PHP global bcscale -> MUST WARN!
        bcscale(5);
    }
}`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	v := NewVisitor(content, nil)
	v.Walk(tree.RootNode())

	findings := v.Findings()
	// Out of all calls, ONLY \header('X-Global: 1') and bcscale(5) should be reported!
	if len(findings) != 2 {
		t.Fatalf("Expected exactly 2 findings (\\header and bcscale), got %d: %+v", len(findings), findings)
	}

	foundGlobalHeader := false
	foundBcscale := false
	for _, f := range findings {
		if strings.Contains(f.Snippet, "\\header") {
			foundGlobalHeader = true
		}
		if strings.Contains(f.Snippet, "bcscale") {
			foundBcscale = true
		}
	}

	if !foundGlobalHeader {
		t.Errorf("Expected finding for explicit global \\header call")
	}
	if !foundBcscale {
		t.Errorf("Expected finding for un-shadowed bcscale call")
	}
}

func TestPHPVisitor_NamespaceScopedShadowing_Bracketed(t *testing.T) {
	code := `<?php
namespace Foo {
    use function App\Helper\header;

    class ServiceA {
        public function test() {
            // Shadowed in Foo: helper function invoked -> NO WARNING
            header('X-App: 1');
        }
    }
}

namespace Bar {
    class ServiceB {
        public function test() {
            // NOT shadowed in Bar: falls back to global \header() -> MUST WARN!
            header('X-Global: 1');
        }
    }
}`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	v := NewVisitor(content, nil)
	v.Walk(tree.RootNode())

	findings := v.Findings()
	if len(findings) != 1 {
		t.Fatalf("Expected exactly 1 finding in Bar namespace, got %d: %+v", len(findings), findings)
	}

	if !strings.Contains(findings[0].Snippet, "X-Global") {
		t.Errorf("Expected finding for ServiceB header call, got: %s", findings[0].Snippet)
	}
}

func TestPHPVisitor_NamespaceScopedShadowing_Unbracketed(t *testing.T) {
	code := `<?php
namespace Foo;

use function App\Helper\chdir;

class ServiceC {
    public function test() {
        // Shadowed in Foo: helper function invoked -> NO WARNING
        chdir('/tmp');
    }
}

namespace Bar;

class ServiceD {
    public function test() {
        // NOT shadowed in Bar: falls back to global \chdir() -> MUST WARN!
        chdir('/var');
    }
}`
	content := []byte(code)

	p := sitter.NewParser()
	lang := sitter.NewLanguage(php.LanguagePHP())
	_ = p.SetLanguage(lang)
	tree := p.Parse(content, nil)
	defer tree.Close()

	v := NewVisitor(content, nil)
	v.Walk(tree.RootNode())

	findings := v.Findings()
	if len(findings) != 1 {
		t.Fatalf("Expected exactly 1 finding in Bar namespace, got %d: %+v", len(findings), findings)
	}

	if !strings.Contains(findings[0].Snippet, "/var") {
		t.Errorf("Expected finding for ServiceD chdir call, got: %s", findings[0].Snippet)
	}
}

func TestPHPVisitor_StaticMutationScopes(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "test", "fixtures", "static_mutation_scopes.php"))
	if err != nil {
		t.Fatalf("failed to read fixture: %v", err)
	}

	p := sitter.NewParser()
	_ = p.SetLanguage(sitter.NewLanguage(php.LanguagePHP()))
	tree := p.Parse(content, nil)
	defer tree.Close()

	v := NewVisitor(content, &mockEngine{})
	v.Walk(tree.RootNode())

	got := make(map[string]int)
	for _, f := range v.Findings() {
		got[f.Severity+" "+f.Message]++
	}

	want := map[string]int{
		"ERROR Mutation of static state 'App\\Cache\\Registry::$data' in Writer::write()":                                      2,
		"ERROR Mutation of static state 'App\\Cache\\Registry::$hits' in Writer::write()":                                      1,
		"ERROR Mutation of static state 'App\\Cache\\Store::$items' in Writer::write()":                                        1,
		"ERROR Mutation of static state 'App\\Shared\\Registry::$items' in Writer::write()":                                    1,
		"ERROR Mutation of state 'static::$cache' in Writer::write()":                                                          1,
		"ERROR Mutation of static state '$class::$data' in DynamicWriter::write()":                                             1,
		"ERROR Mutation of static state '$class::$data' in ResettableDynamicWriter::add()":                                     1,
		"ERROR Mutation of static state 'App\\Helper\\Registry::$items' in FunctionImportWriter::write()":                      1,
		"ERROR Mutation of state 'static::$own' in Writer::write()":                                                            3,
		"WARNING Property 'static::$cache' of ChildWithOwnCache is mutated but not reset in reset().":                          1,
		"WARNING Property 'static::$cache' of InheritedCacheUser is mutated but not reset in reset().":                         1,
		"WARNING Property 'static::App\\Cache\\Registry::$hits' of ForgetfulRegistryUser is mutated but not reset in reset().": 1,
	}
	for msg, n := range want {
		if got[msg] != n {
			t.Errorf("expected %d x %q, got %d", n, msg, got[msg])
		}
	}
	if len(got) != len(want) {
		t.Errorf("unexpected findings: %v", got)
	}
}

func TestPHPVisitor_ExitAndDie(t *testing.T) {
	const exitMsg = "Usage of exit/die is forbidden in Worker mode."

	cases := []struct {
		name string
		body string
		want int
	}{
		{"exit()", "exit();", 1},
		{"bare exit", "exit;", 1},
		{"exit with code", "exit(1);", 1},
		{"uppercase EXIT", "EXIT;", 1},
		{"die()", "die();", 1},
		{"die with message", "die('bye');", 1},
		{"bare die", "die;", 1},
		{"or die", "$f = fopen('x', 'r') or die('no file');", 1},
		{"or bare die", "$f = fopen('x', 'r') or die;", 1},
		{"or bare exit", "$f = fopen('x', 'r') or exit;", 1},
		{"elvis bare die", "$x = $y ?: die;", 1},
		{"return bare die", "return die;", 1},
		{"method named exit", "$this->exit();", 0},
		{"static method named die", "Process::die();", 0},
		{"string mentioning die", "$s = 'die';", 0},
		{"function with a die prefix", "dies();", 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			content := []byte("<?php\nclass ExitDemo {\n    public function run() {\n        " + tc.body + "\n    }\n}")

			p := sitter.NewParser()
			_ = p.SetLanguage(sitter.NewLanguage(php.LanguagePHP()))
			tree := p.Parse(content, nil)
			defer tree.Close()

			v := NewVisitor(content, &mockEngine{})
			v.Walk(tree.RootNode())

			got := 0
			for _, f := range v.Findings() {
				if f.Message == exitMsg {
					got++
					if f.Severity != "ERROR" {
						t.Errorf("expected ERROR severity, got %q", f.Severity)
					}
				}
			}
			if got != tc.want {
				t.Errorf("%s: expected %d exit/die finding(s), got %d", tc.body, tc.want, got)
			}
		})
	}
}

func TestPHPVisitor_StaleDependencies(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "test", "fixtures", "stale_dependencies.php"))
	if err != nil {
		t.Fatalf("failed to read fixture: %v", err)
	}

	p := sitter.NewParser()
	_ = p.SetLanguage(sitter.NewLanguage(php.LanguagePHP()))
	tree := p.Parse(content, nil)
	defer tree.Close()

	v := NewVisitor(content, &mockEngine{})
	v.SetNonSharedServices(NonSharedServiceMap{"App\\Services\\PerRequestService": true})
	v.Walk(tree.RootNode())

	got := make(map[string]int)
	for _, f := range v.Findings() {
		got[fmt.Sprintf("%s %d %s", f.Severity, f.Line, f.Message)]++
	}

	want := map[string]int{
		"ERROR 13 Property 'request' of PromotedRequest keeps the HTTP request (Illuminate\\Http\\Request) across requests.":                            1,
		"ERROR 19 Property 'current' of TypedProperties keeps the HTTP request (Symfony\\Component\\HttpFoundation\\Request) across requests.":          1,
		"ERROR 20 Property 'config' of TypedProperties keeps the configuration repository (Illuminate\\Contracts\\Config\\Repository) across requests.": 1,
		"ERROR 21 Property 'app' of TypedProperties keeps the application container (Illuminate\\Contracts\\Foundation\\Application) across requests.":  1,
		"ERROR 74 Property 'request' of KeepsRequest keeps the HTTP request (Illuminate\\Http\\Request) across requests.":                               1,
	}
	for msg, n := range want {
		if got[msg] != n {
			t.Errorf("expected %d x %q, got %d", n, msg, got[msg])
		}
	}
	if len(got) != len(want) {
		t.Errorf("unexpected findings: %v", got)
	}
}

func TestPHPVisitor_FrameworkAwareHints(t *testing.T) {
	code := `<?php
class Hinted {
    public function __construct(private Logger $logger) {}
    public function run() {
        header('X-Foo: bar');
        header_remove('X-Powered-By');
        setcookie('sid', '123');
        setrawcookie('raw', '123');
        session_start();
        $id = $_GET['id'];
        $this->logger->setLevel(1);
        exit();
    }
}`
	for _, tc := range []struct {
		framework string
		want      map[string]string
	}{
		{"", map[string]string{
			"Function 'header' directly mutates SAPI HTTP output headers.":                                 "Use Symfony Response object headers instead.",
			"Function 'header_remove' directly mutates SAPI HTTP output headers.":                          "Manage headers on the Symfony Response object instead.",
			"Function 'setcookie' directly mutates SAPI HTTP output cookies.":                              "Attach cookies to the Symfony Response",
			"Function 'setrawcookie' directly mutates SAPI HTTP output cookies.":                           "Attach cookies to the Symfony Response",
			"Function 'session_start' directly manipulates native PHP session state.":                      "Inject Symfony's Request::getSession() instead.",
			"Usage of PHP Superglobal $_GET is discouraged in Worker mode.":                                "Use the Symfony Request object",
			"Mutation detected on an injected dependency ($this->logger). Risk of State Leak in a worker.": "or use a ResetInterface.",
			"Usage of exit/die is forbidden in Worker mode.":                                               "Use Symfony response or exceptions instead.",
		}},
		{FrameworkLaravel, map[string]string{
			"Function 'header' directly mutates SAPI HTTP output headers.":                                 "$response->header($name, $value)",
			"Function 'header_remove' directly mutates SAPI HTTP output headers.":                          "$response->headers->remove($name)",
			"Function 'setcookie' directly mutates SAPI HTTP output cookies.":                              "$response->cookie(...)",
			"Function 'setrawcookie' directly mutates SAPI HTTP output cookies.":                           "Cookie::queue()",
			"Function 'session_start' directly manipulates native PHP session state.":                      "Use the session() helper or $request->session() instead.",
			"Usage of PHP Superglobal $_GET is discouraged in Worker mode.":                                "Use the Laravel Request object",
			"Mutation detected on an injected dependency ($this->logger). Risk of State Leak in a worker.": "Octane RequestReceived listener",
			"Usage of exit/die is forbidden in Worker mode.":                                               "abort()",
		}},
	} {
		t.Run("framework="+tc.framework, func(t *testing.T) {
			content := []byte(code)
			p := sitter.NewParser()
			_ = p.SetLanguage(sitter.NewLanguage(php.LanguagePHP()))
			tree := p.Parse(content, nil)
			defer tree.Close()

			v := NewVisitor(content, &mockEngine{})
			v.SetFramework(tc.framework)
			v.Walk(tree.RootNode())

			hints := make(map[string]string)
			for _, f := range v.Findings() {
				hints[f.Message] = f.Remediation
			}
			for msg, want := range tc.want {
				got, ok := hints[msg]
				if !ok {
					t.Errorf("missing finding %q, got %v", msg, hints)
					continue
				}
				if !strings.Contains(got, want) {
					t.Errorf("hint of %q = %q, want it to contain %q", msg, got, want)
				}
				if tc.framework == FrameworkLaravel && strings.Contains(got, "Symfony") {
					t.Errorf("Laravel hint of %q still mentions Symfony: %q", msg, got)
				}
			}
		})
	}
}

func TestPHPVisitor_DoctrineFlushState(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "test", "fixtures", "doctrine_flush_state.php"))
	if err != nil {
		t.Fatalf("failed to read fixture: %v", err)
	}

	p := sitter.NewParser()
	_ = p.SetLanguage(sitter.NewLanguage(php.LanguagePHP()))
	tree := p.Parse(content, nil)
	defer tree.Close()

	engine := &mockEngine{}
	v := NewVisitor(content, engine)
	v.Walk(tree.RootNode())

	reported := make(map[int]symbol.Finding)
	for _, f := range v.Findings() {
		if strings.Contains(f.Message, "postFlush()") {
			reported[f.Line] = f
		}
	}

	lines := strings.Split(string(content), "\n")
	for i, line := range lines {
		switch {
		case strings.Contains(line, "// reported"):
			if _, ok := reported[i+1]; !ok {
				t.Errorf("line %d must be reported: %s", i+1, strings.TrimSpace(line))
			}
		case strings.Contains(line, "// not reported"):
			if f, ok := reported[i+1]; ok {
				t.Errorf("line %d must not be reported (%s): %s", i+1, f.Message, strings.TrimSpace(line))
			}
		}
	}

	f := reported[19]
	wantMsg := "Property 'pending' collected in onFlush() is only cleared in postFlush(), which Doctrine skips when the commit fails: the next flush of the worker processes it."
	if f.Message != wantMsg || f.Severity != "ERROR" || f.ContextMethod != "onFlush" || f.ContextClass != "App\\EventListener\\PublishListener" {
		t.Errorf("unexpected finding on line 17: %+v", f)
	}
	if want := "Implement ResetInterface (tagged kernel.reset) to clear it between requests, or clear it at the start of onFlush()."; f.Remediation != want {
		t.Errorf("remediation = %q, want %q", f.Remediation, want)
	}
}

func TestPHPVisitor_NarrowExemptions(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "test", "fixtures", "narrow_exemptions.php"))
	if err != nil {
		t.Fatalf("failed to read fixture: %v", err)
	}

	p := sitter.NewParser()
	_ = p.SetLanguage(sitter.NewLanguage(php.LanguagePHP()))
	tree := p.Parse(content, nil)
	defer tree.Close()

	v := NewVisitor(content, &mockEngine{})
	v.Walk(tree.RootNode())

	reported := make(map[int]bool)
	for _, f := range v.Findings() {
		reported[f.Line] = true
	}

	// Each line of the fixture says whether it must be reported
	for i, line := range strings.Split(string(content), "\n") {
		switch {
		case strings.Contains(line, "// not reported"):
			if reported[i+1] {
				t.Errorf("line %d must not be reported: %s", i+1, strings.TrimSpace(line))
			}
		case strings.Contains(line, "// reported"):
			if !reported[i+1] {
				t.Errorf("line %d must be reported: %s", i+1, strings.TrimSpace(line))
			}
		}
	}
}

func TestPHPVisitor_KeyedCacheCategory(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "test", "fixtures", "keyed_cache.php"))
	if err != nil {
		t.Fatalf("failed to read fixture: %v", err)
	}
	p := sitter.NewParser()
	_ = p.SetLanguage(sitter.NewLanguage(php.LanguagePHP()))
	tree := p.Parse(content, nil)
	defer tree.Close()

	v := NewVisitor(content, &mockEngine{})
	v.Walk(tree.RootNode())

	got := make(map[int]string)
	for _, f := range v.Findings() {
		got[f.Line] = f.Category + " " + f.Property + " " + f.CacheKey
	}
	lines := strings.Split(string(content), "\n")
	for i, line := range lines {
		idx := strings.Index(line, "// ")
		if idx < 0 || !strings.Contains(line, "$") {
			continue
		}
		want := strings.TrimSpace(line[idx+3:])
		have, ok := got[i+1]
		switch {
		case !ok:
			t.Errorf("line %d: no finding, want %q", i+1, want)
		case want == "mutation" && strings.TrimSpace(have) != "":
			t.Errorf("line %d: tagged %q, want a plain mutation", i+1, have)
		case strings.HasPrefix(want, "cache ") && !(strings.HasPrefix(have, "cache ") && strings.HasSuffix(have, " "+strings.TrimPrefix(want, "cache "))):
			t.Errorf("line %d: got %q, want %q", i+1, have, want)
		}
	}
	if got[16] != "cache cache [$k]" {
		t.Errorf("static cache: got %q", got[16])
	}
}

func TestPHPVisitor_NotResetCategoryNamesTheMutatingMethod(t *testing.T) {
	code := []byte(`<?php
class Env implements Symfony\Contracts\Service\ResetInterface {
    private $globals = [];
    public function addGlobal($k, $v) {
        $this->globals[$k] = $v;
    }
    public function reset() {}
}`)
	p := sitter.NewParser()
	_ = p.SetLanguage(sitter.NewLanguage(php.LanguagePHP()))
	tree := p.Parse(code, nil)
	defer tree.Close()

	v := NewVisitor(code, &mockEngine{})
	v.Walk(tree.RootNode())
	findings := v.Findings()
	if len(findings) != 1 {
		t.Fatalf("expected 1 finding, got %+v", findings)
	}
	f := findings[0]
	if f.Category != symbol.CategoryNotReset || f.Property != "globals" || f.ContextMethod != "addGlobal" {
		t.Errorf("unexpected finding: category %q, property %q, method %q", f.Category, f.Property, f.ContextMethod)
	}
}

func TestPHPVisitor_MissingResetTag(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "test", "fixtures", "missing_reset_tag.php"))
	if err != nil {
		t.Fatalf("failed to read fixture: %v", err)
	}

	p := sitter.NewParser()
	_ = p.SetLanguage(sitter.NewLanguage(php.LanguagePHP()))
	tree := p.Parse(content, nil)
	defer tree.Close()

	unreset := map[string]bool{}
	for _, class := range []string{"BufferingLogger", "SkolemConverter", "ConfiguredRegistry", "CacheFacade", "PrivateCleanup", "SafeCounter", "KeyedStore", "ItemsFactory", "AliasedReset", "FinallyBuffer", "AnonymousCleanup"} {
		unreset["App\\Service\\"+class] = true
	}
	v := NewVisitor(content, &mockEngine{unresetServices: unreset})
	v.Walk(tree.RootNode())

	var got []string
	for _, f := range v.Findings() {
		if strings.Contains(f.Message, "kernel.reset") {
			got = append(got, fmt.Sprintf("%s %d %s | %s", f.Severity, f.Line, f.Message, f.Remediation))
		}
	}
	hint := "Tag the service so services_resetter calls it after each request: ->tag('kernel.reset', ['method' => '%s', 'on_invalid' => 'ignore']). " +
		"on_invalid: ignore keeps the container valid when a decorator replaces the service, since the resetter calls the outermost one."
	want := []string{
		"ERROR 10 BufferingLogger has clear() but its service is never reset between requests (missing kernel.reset tag). | " + fmt.Sprintf(hint, "clear"),
		"ERROR 26 SkolemConverter has reset() but its service is never reset between requests (missing kernel.reset tag). | " + fmt.Sprintf(hint, "reset"),
		"ERROR 167 AliasedReset has reset() but its service is never reset between requests (missing kernel.reset tag). | " + fmt.Sprintf(hint, "reset"),
		"ERROR 203 AnonymousCleanup has clear() but its service is never reset between requests (missing kernel.reset tag). | " + fmt.Sprintf(hint, "clear"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("missing kernel.reset findings:\n got: %q\nwant: %q", got, want)
	}
}

// A grouped import names the Symfony contract too, with or without an alias

func TestPHPVisitor_MissingResetTag_GroupedImport(t *testing.T) {
	for _, header := range []string{
		`use Symfony\Contracts\Service\{ResetInterface};
class Pool implements ResetInterface`,
		`use Symfony\Contracts\Service\{ServiceSubscriberInterface, ResetInterface as Resettable};
class Pool implements Resettable`,
	} {
		content := []byte("<?php\nnamespace App\\Service;\n\n" + header + `
{
    public function __construct(private object $inner)
    {
    }

    public function reset(): void
    {
        $this->inner->reset();
    }
}
`)
		p := sitter.NewParser()
		_ = p.SetLanguage(sitter.NewLanguage(php.LanguagePHP()))
		tree := p.Parse(content, nil)

		v := NewVisitor(content, &mockEngine{unresetServices: map[string]bool{`App\Service\Pool`: true}})
		v.Walk(tree.RootNode())
		tree.Close()
		found := false
		for _, f := range v.Findings() {
			found = found || strings.Contains(f.Message, "kernel.reset")
		}
		if !found {
			t.Errorf("missing kernel.reset finding with %q", header)
		}
	}
}

// Another contract named ResetInterface is not the one services_resetter calls

func TestPHPVisitor_MissingResetTag_OtherResetInterface(t *testing.T) {
	content := []byte(`<?php
namespace App\Service;

use App\Contracts\ResetInterface;

class Rewinder implements ResetInterface
{
    public function __construct(private object $stream)
    {
    }

    public function reset(): void
    {
        $this->stream->rewind();
    }
}
`)
	p := sitter.NewParser()
	_ = p.SetLanguage(sitter.NewLanguage(php.LanguagePHP()))
	tree := p.Parse(content, nil)
	defer tree.Close()

	v := NewVisitor(content, &mockEngine{unresetServices: map[string]bool{`App\Service\Rewinder`: true}})
	v.Walk(tree.RootNode())
	for _, f := range v.Findings() {
		if strings.Contains(f.Message, "kernel.reset") {
			t.Errorf("unexpected finding: %s", f.Message)
		}
	}
}

func TestPHPVisitor_DoctrineFlushState_ShadowedCallbackFunction(t *testing.T) {
	code := `<?php
namespace App\EventListener;

use function Vendor\defer as array_map;

class DeferredListener
{
    private array $pending = [];

    public function onFlush($args): void
    {
        try {
            array_map(fn ($entity) => $this->pending[] = $entity, [$args]);
        } finally {
            $this->pending = [];
        }
    }

    public function postFlush(): void
    {
        $this->pending = [];
    }
}`
	content := []byte(code)
	p := sitter.NewParser()
	_ = p.SetLanguage(sitter.NewLanguage(php.LanguagePHP()))
	tree := p.Parse(content, nil)
	defer tree.Close()

	v := NewVisitor(content, &mockEngine{})
	v.Walk(tree.RootNode())
	for _, f := range v.Findings() {
		if strings.Contains(f.Message, "postFlush()") && f.Line == 13 {
			return
		}
	}
	t.Errorf("an imported array_map() may defer its callback: expected a finding on line 13, got %v", v.Findings())
}

func TestPHPVisitor_DoctrineFlushState_ImportedBuiltinCallback(t *testing.T) {
	code := `<?php
namespace App\EventListener;

use function array_map;
use function \array_filter;

class ImportedBuiltinListener
{
    private array $pending = [];

    public function onFlush($args): void
    {
        try {
            array_map(fn ($entity) => $this->pending[] = $entity, [$args]);
            array_filter([$args], fn ($entity) => $this->pending[] = $entity);
        } finally {
            $this->pending = [];
        }
    }

    public function postFlush(): void
    {
        $this->pending = [];
    }
}`
	content := []byte(code)
	p := sitter.NewParser()
	_ = p.SetLanguage(sitter.NewLanguage(php.LanguagePHP()))
	tree := p.Parse(content, nil)
	defer tree.Close()

	v := NewVisitor(content, &mockEngine{})
	v.Walk(tree.RootNode())
	for _, f := range v.Findings() {
		if strings.Contains(f.Message, "only cleared in postFlush()") {
			t.Errorf("use function array_map; imports the built-in, its callback runs on the spot: unexpected finding %v", f)
		}
	}
}

func TestPHPVisitor_UnsafeStateRestore(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "test", "fixtures", "unsafe_restore.php"))
	if err != nil {
		t.Fatalf("failed to read fixture: %v", err)
	}

	p := sitter.NewParser()
	_ = p.SetLanguage(sitter.NewLanguage(php.LanguagePHP()))
	tree := p.Parse(content, nil)
	defer tree.Close()

	v := NewVisitor(content, &mockEngine{})
	v.Walk(tree.RootNode())

	reported := make(map[int]string)
	for _, f := range v.Findings() {
		if strings.Contains(f.Message, " is restored ") {
			if _, dup := reported[f.Line]; dup {
				t.Errorf("line %d reported twice", f.Line)
			}
			reported[f.Line] = f.Message
		}
	}

	lines := strings.Split(string(content), "\n")
	for i, line := range lines {
		switch {
		case strings.Contains(line, "// reported"):
			if _, ok := reported[i+1]; !ok {
				t.Errorf("line %d must be reported: %s", i+1, strings.TrimSpace(line))
			}
		case strings.Contains(line, "// not reported"):
			if msg, ok := reported[i+1]; ok {
				t.Errorf("line %d must not be reported (%s): %s", i+1, msg, strings.TrimSpace(line))
			}
		}
	}
	for line := range reported {
		if !strings.Contains(lines[line-1], "// reported") {
			t.Errorf("unexpected finding on line %d: %s", line, reported[line])
		}
	}

	want := map[string]bool{
		"Property 'running' is restored in catch (\\Exception): an \\Error leaves it set for the next requests.":                       true,
		"Property 'appendNewline' is restored without finally: an exception thrown after line 32 leaves it set for the next requests.": true,
	}
	for msg := range want {
		found := false
		for _, got := range reported {
			if got == msg {
				found = true
			}
		}
		if !found {
			t.Errorf("missing message %q in %v", msg, reported)
		}
	}
}

func TestPHPVisitor_FreshLocalsAndClosureStatics(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "test", "fixtures", "fresh_locals_and_closure_statics.php"))
	if err != nil {
		t.Fatalf("failed to read fixture: %v", err)
	}

	p := sitter.NewParser()
	_ = p.SetLanguage(sitter.NewLanguage(php.LanguagePHP()))
	tree := p.Parse(content, nil)
	defer tree.Close()

	v := NewVisitor(content, &mockEngine{})
	v.Walk(tree.RootNode())

	reported := make(map[int]bool)
	for _, f := range v.Findings() {
		if strings.Contains(f.Message, "local static variable") || strings.Contains(f.Message, "local reference to a shared service") {
			reported[f.Line] = true
		}
	}

	for i, line := range strings.Split(string(content), "\n") {
		switch {
		case strings.Contains(line, "// not reported"):
			if reported[i+1] {
				t.Errorf("line %d must not be reported: %s", i+1, strings.TrimSpace(line))
			}
		case strings.Contains(line, "// reported"):
			if !reported[i+1] {
				t.Errorf("line %d must be reported: %s", i+1, strings.TrimSpace(line))
			}
		}
	}
}

func TestPHPVisitor_EndOfRequestClear(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "test", "fixtures", "end_of_request_clear.php"))
	if err != nil {
		t.Fatalf("failed to read fixture: %v", err)
	}

	p := sitter.NewParser()
	_ = p.SetLanguage(sitter.NewLanguage(php.LanguagePHP()))
	tree := p.Parse(content, nil)
	defer tree.Close()

	v := NewVisitor(content, &mockEngine{})
	v.Walk(tree.RootNode())

	reported := make(map[int]bool)
	for _, f := range v.Findings() {
		reported[f.Line] = true
	}

	// Each line of the fixture says whether it must be reported
	for i, line := range strings.Split(string(content), "\n") {
		switch {
		case strings.Contains(line, "// not reported"):
			if reported[i+1] {
				t.Errorf("line %d must not be reported: %s", i+1, strings.TrimSpace(line))
			}
		case strings.Contains(line, "// reported"):
			if !reported[i+1] {
				t.Errorf("line %d must be reported: %s", i+1, strings.TrimSpace(line))
			}
		}
	}
}

// With two namespaces in a file, an import of the first one must not make the second one's
// methods end-of-request listeners.
func TestPHPVisitor_EndOfRequestClearIgnoresOtherNamespaces(t *testing.T) {
	content := []byte(`<?php
namespace A {
    use Symfony\Component\HttpKernel\Event\ResponseEvent as Event;
    final class First { private $x; public function on(Event $e): void { $this->x = null; } }
}
namespace B {
    use App\Event as Event;
    final class Second { private $x; public function on(Event $e): void { $this->x = null; } }
}
`)
	p := sitter.NewParser()
	_ = p.SetLanguage(sitter.NewLanguage(php.LanguagePHP()))
	tree := p.Parse(content, nil)
	defer tree.Close()

	v := NewVisitor(content, &mockEngine{})
	v.Walk(tree.RootNode())

	reported := make(map[int]bool)
	for _, f := range v.Findings() {
		reported[f.Line] = true
	}
	if !reported[8] {
		t.Errorf("the write in B\\Second::on() must be reported: its Event is not a kernel event")
	}
}

func TestPHPVisitor_EndOfRequestState(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "test", "fixtures", "end_of_request_state.php"))
	if err != nil {
		t.Fatalf("failed to read fixture: %v", err)
	}

	p := sitter.NewParser()
	_ = p.SetLanguage(sitter.NewLanguage(php.LanguagePHP()))
	tree := p.Parse(content, nil)
	defer tree.Close()

	v := NewVisitor(content, &mockEngine{})
	v.Walk(tree.RootNode())

	severity := make(map[int]string)
	for _, f := range v.Findings() {
		if f.Rule == symbol.RuleStateMutation {
			severity[f.Line] = f.Severity
		}
	}

	// Each marked line says the severity its StateMutation must have
	for i, line := range strings.Split(string(content), "\n") {
		var want string
		switch {
		case strings.Contains(line, "// warning"):
			want = "WARNING"
		case strings.Contains(line, "// error"):
			want = "ERROR"
		default:
			if got, ok := severity[i+1]; ok {
				t.Errorf("line %d: unexpected %s: %s", i+1, got, strings.TrimSpace(line))
			}
			continue
		}
		if got := severity[i+1]; got != want {
			t.Errorf("line %d: got %q, want %s: %s", i+1, got, want, strings.TrimSpace(line))
		}
	}

	named := false
	for _, f := range v.Findings() {
		if f.Line == 23 && f.Rule == symbol.RuleStateMutation {
			named = strings.Contains(f.Message, "emptied at the end of each request by onKernelResponse()")
		}
	}
	if !named {
		t.Errorf("the warning on line 23 ($this->sha = []) must name the listener")
	}
}

func TestPHPVisitor_GlobalStateWrites(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "test", "fixtures", "global_state.php"))
	if err != nil {
		t.Fatal(err)
	}
	p := sitter.NewParser()
	_ = p.SetLanguage(sitter.NewLanguage(php.LanguagePHP()))
	tree := p.Parse(content, nil)
	defer tree.Close()

	v := NewVisitor(content, nil)
	v.Walk(tree.RootNode())

	got := map[int]string{}
	for _, f := range v.Findings() {
		got[f.Line] = f.Rule + ": " + f.Message
	}
	want := map[int]string{
		11:  "StateMutation: Mutation of global variable '$GLOBALS['tenant']' in TenantContext::viaGlobalsArray()",
		12:  "StateMutation: Mutation of global variable '$GLOBALS['config']' in TenantContext::viaGlobalsArray()",
		18:  "StateMutation: Mutation of global variable '$currentTenant' in TenantContext::viaGlobalKeyword()",
		19:  "StateMutation: Mutation of global variable '$requestCount' in TenantContext::viaGlobalKeyword()",
		35:  "StateMutation: Mutation of global variable '$inner' in TenantContext::closureScope()",
		43:  "ProcessStateMutation: Method 'Locale::setDefault' modifies the global PHP process state.",
		44:  "ProcessStateMutation: Method 'Locale::setDefault' modifies the global PHP process state.",
		45:  "ProcessStateMutation: Function 'locale_set_default' modifies the global PHP process state.",
		68:  "StateMutation: Mutation of global variable '$lastTenant' in TenantCache::clear()",
		76:  "StateMutation: Mutation of global variable '$GLOBALS['tenant']' in ReadonlyTenantContext::__construct()",
		85:  "StateMutation: Mutation of global variable '$currentTenant' in ScopeEdgeCases::destructuring()",
		92:  "StateMutation: Mutation of global variable '$outerTenant' in ScopeEdgeCases::nestedFunction()",
		115: "StateMutation: Mutation of global variable '$maybeDetached' in ScopeEdgeCases::conditionalUnsetKeepsTheBinding()",
		122: "StateMutation: Mutation of global variable '$helperTenant' in app_helper()",
		128: "StateMutation: Mutation of global variable '$helperTenant' in app_helper()",
		137: "StateMutation: Mutation of global variable '$byReference' in CallableEdgeCases::referenceCapture()",
		153: "StateMutation: Mutation of global variable '$GLOBALS['tenant']' in ReferenceEdgeCases::entryReference()",
		154: "StateMutation: Mutation of global variable '$bound' in ReferenceEdgeCases::entryReference()",
		172: "StateMutation: Mutation of global variable '$maybeRebound' in ReferenceEdgeCases::conditionalRebinding()",
		178: "StateMutation: Mutation of global variable '$alias' in ReferenceEdgeCases::aliasOfAGlobal()",
		188: "StateMutation: Mutation of global variable '$GLOBALS['tenant']' in a closure",
		193: "StateMutation: Mutation of global variable '$handled' in a closure",
		195: "StateMutation: Mutation of global variable '$GLOBALS['tenant']' in a closure",
		199: "StateMutation: Mutation of global variable '$GLOBALS['tenant']' in a closure",
	}
	for line, msg := range want {
		if got[line] != msg {
			t.Errorf("line %d: want %q, got %q", line, msg, got[line])
		}
	}
	for line, msg := range got {
		if _, ok := want[line]; !ok {
			t.Errorf("unexpected finding on line %d: %s", line, msg)
		}
	}
}
