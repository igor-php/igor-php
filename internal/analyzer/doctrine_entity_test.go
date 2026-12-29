package analyzer

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/igor-php/igor-php/pkg/symbol"
	sitter "github.com/tree-sitter/go-tree-sitter"
	php "github.com/tree-sitter/tree-sitter-php/bindings/go"
)

func parseAndVisitWithEngine(t *testing.T, content []byte, engine Engine, nonShared NonSharedServiceMap) []symbol.Finding {
	t.Helper()
	p := sitter.NewParser()
	defer p.Close()
	if err := p.SetLanguage(sitter.NewLanguage(php.LanguagePHP())); err != nil {
		t.Fatal(err)
	}
	tree := p.Parse(content, nil)
	defer tree.Close()

	v := NewVisitor(content, engine)
	v.SetNonSharedServices(nonShared)
	v.Walk(tree.RootNode())
	return v.Findings()
}

func TestDoctrineEntityState_Fixture(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "test", "fixtures", "doctrine_entity_state.php"))
	if err != nil {
		t.Fatal(err)
	}

	findings := parseAndVisitWithEngine(t, content, &mockEngine{}, nil)

	var got []string
	for _, f := range findings {
		got = append(got, f.Rule+" | "+f.Severity+" | "+f.ContextClass+" | "+f.Message)
	}
	sort.Strings(got)

	want := []string{
		`DoctrineEntityState | ERROR | App\Service\LazyOrganizationContext | Property 'defaultOrg' of LazyOrganizationContext keeps a Doctrine entity (App\Entity\Organization) across requests, which becomes detached after EntityManager::clear().`,
		`DoctrineEntityState | ERROR | App\Service\LegacyAccountContext | Property 'defaultAccount' of LegacyAccountContext keeps a Doctrine entity (App\Entity\LegacyAccount) across requests, which becomes detached after EntityManager::clear().`,
		`DoctrineEntityState | ERROR | App\Service\OrganizationDirectory | Property 'bySlug' of OrganizationDirectory keeps a Doctrine entity (App\Entity\Organization) across requests, which becomes detached after EntityManager::clear().`,
		`DoctrineEntityState | ERROR | App\Service\OrganizationDirectory | Property 'collection' of OrganizationDirectory keeps a Doctrine entity (App\Entity\FullyQualifiedEntity) across requests, which becomes detached after EntityManager::clear().`,
		`DoctrineEntityState | ERROR | App\Service\OrganizationDirectory | Property 'directList' of OrganizationDirectory keeps a Doctrine entity (App\Entity\DirectImportedEntity) across requests, which becomes detached after EntityManager::clear().`,
		`DoctrineEntityState | ERROR | App\Service\OrganizationDirectory | Property 'shortEntity' of OrganizationDirectory keeps a Doctrine entity (App\Entity\ShortAnnotatedEntity) across requests, which becomes detached after EntityManager::clear().`,
		`DoctrineEntityState | ERROR | App\Service\PromotedOrganizationService | Property 'org' of PromotedOrganizationService keeps a Doctrine entity (App\Entity\Organization) across requests, which becomes detached after EntityManager::clear().`,
	}
	sort.Strings(want)

	if !reflect.DeepEqual(got, want) {
		t.Errorf("unexpected findings:\ngot  %q\nwant %q", got, want)
	}
}

func TestDoctrineEntityState_CrossFileAndEdgeCases(t *testing.T) {
	engine := &mockEngine{
		doctrineEntities: map[string]bool{
			`App\Entity\Organization`: true,
		},
	}

	t.Run("cross-file entity resolved through Engine.IsDoctrineEntity", func(t *testing.T) {
		code := []byte(`<?php
namespace App\Service;

use App\Entity\Organization;

final readonly class TenantResolver
{
    /**
     * @param array<string, Organization> $preloaded
     */
    public function __construct(
        private Organization $primary,
        private array $preloaded = [],
    ) {}
}`)
		findings := parseAndVisitWithEngine(t, code, engine, nil)
		if len(findings) != 2 {
			t.Fatalf("expected 2 findings, got %d: %+v", len(findings), findings)
		}
		for _, f := range findings {
			if f.Rule != symbol.RuleDoctrineEntityState || f.Severity != "ERROR" {
				t.Errorf("unexpected finding: %+v", f)
			}
		}
	})

	t.Run("non-shared transient service is skipped", func(t *testing.T) {
		code := []byte(`<?php
namespace App\Service;

use App\Entity\Organization;

class PerRequestHandler
{
    public function __construct(private readonly Organization $org) {}
}`)
		findings := parseAndVisitWithEngine(t, code, engine, NonSharedServiceMap{`App\Service\PerRequestHandler`: true})
		if len(findings) != 0 {
			t.Fatalf("expected 0 findings on transient service, got %+v", findings)
		}
	})

	t.Run("non-Doctrine #[Entity] without Doctrine import is not flagged", func(t *testing.T) {
		code := []byte(`<?php
namespace App\Domain;

#[Entity]
class CustomDomainModel {}

class DomainService
{
    public function __construct(private readonly CustomDomainModel $model) {}
}`)
		findings := parseAndVisitWithEngine(t, code, &mockEngine{}, nil)
		if len(findings) != 0 {
			t.Fatalf("expected 0 findings for non-Doctrine #[Entity], got %+v", findings)
		}
	})

	t.Run("Doctrine Mapping namespace import enables #[Entity]", func(t *testing.T) {
		code := []byte(`<?php
namespace App\Entity;

use Doctrine\ORM\Mapping;

#[Entity]
class MappedOrder {}

class OrderHolder
{
    private ?MappedOrder $current = null;
}`)
		findings := parseAndVisitWithEngine(t, code, &mockEngine{}, nil)
		if len(findings) != 1 || findings[0].Rule != symbol.RuleDoctrineEntityState {
			t.Fatalf("expected 1 DoctrineEntityState finding, got %+v", findings)
		}
	})
}
