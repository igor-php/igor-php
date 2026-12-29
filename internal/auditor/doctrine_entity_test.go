package auditor

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/igor-php/igor-php/internal/config"
	"github.com/igor-php/igor-php/pkg/symbol"
)

func TestAuditor_DoctrineEntityState_AcrossFiles(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, code string) string {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(code), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}

	orgFile := write("src/Entity/Organization.php", `<?php
namespace App\Entity;

use Doctrine\ORM\Mapping as ORM;

#[ORM\Entity]
class Organization
{
    private ?int $id = null;
}
`)
	legacyFile := write("src/Entity/LegacyTenant.php", `<?php
namespace App\Entity;

/**
 * @ORM\Entity
 */
class LegacyTenant
{
    private ?int $id = null;
}
`)
	dtoFile := write("src/Dto/OrgView.php", `<?php
namespace App\Dto;

final readonly class OrgView
{
    public function __construct(public int $id) {}
}
`)
	serviceFile := write("src/Service/OrganizationManager.php", `<?php
namespace App\Service;

use App\Dto\OrgView;
use App\Entity\LegacyTenant;
use App\Entity\Organization;
use Doctrine\ORM\EntityManagerInterface;
use Igor\WorkerSafe;

class OrganizationManager
{
    private ?Organization $defaultOrg = null;

    /** @var array<string, LegacyTenant> */
    private array $tenants = [];

    private ?int $defaultOrgId = null;

    private ?OrgView $cachedView = null;

    #[WorkerSafe]
    private ?Organization $safeOrg = null;

    public function __construct(
        private readonly EntityManagerInterface $em,
        private readonly Organization $pinnedOrg,
    ) {}

    public function getDefaultOrg(): ?Organization
    {
        return $this->defaultOrg ??= $this->em->find(Organization::class, 1);
    }
}
`)
	resettableFile := write("src/Service/ResettableOrganizationManager.php", `<?php
namespace App\Service;

use App\Entity\Organization;
use Doctrine\ORM\EntityManagerInterface;
use Symfony\Contracts\Service\ResetInterface;

class ResettableOrganizationManager implements ResetInterface
{
    private ?Organization $defaultOrg = null;

    public function __construct(private readonly EntityManagerInterface $em) {}

    public function getDefaultOrg(): ?Organization
    {
        return $this->defaultOrg ??= $this->em->find(Organization::class, 1);
    }

    public function reset(): void
    {
        $this->defaultOrg = null;
    }
}
`)
	// Composer PSR-4 autoload map, mirroring a real Symfony project where Entities are excluded from DI
	write("vendor/composer/autoload_psr4.php", "<?php\n$vendorDir = dirname(__DIR__);\n$baseDir = dirname($vendorDir);\nreturn array(\n    'App\\\\' => array($baseDir . '/src'),\n);\n")

	t.Run("directory scan indexes entity declarations", func(t *testing.T) {
		aud := NewAuditor(config.DefaultConfig())
		aud.IndexClassFiles([]string{orgFile, legacyFile, dtoFile, serviceFile, resettableFile})

		if !aud.IsDoctrineEntity(`App\Entity\Organization`) {
			t.Fatal("expected App\\Entity\\Organization to be detected as a Doctrine entity")
		}
		if !aud.IsDoctrineEntity(`App\Entity\LegacyTenant`) {
			t.Fatal("expected App\\Entity\\LegacyTenant to be detected as a Doctrine entity")
		}
		if aud.IsDoctrineEntity(`App\Dto\OrgView`) {
			t.Fatal("expected App\\Dto\\OrgView not to be detected as a Doctrine entity")
		}

		findings, err := aud.Audit(serviceFile, nil)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, f := range findings {
			got = append(got, f.Rule+" | "+f.Message)
		}
		sort.Strings(got)

		want := []string{
			`DoctrineEntityState | Property 'defaultOrg' of OrganizationManager keeps a Doctrine entity (App\Entity\Organization) across requests, which becomes detached after EntityManager::clear().`,
			`DoctrineEntityState | Property 'pinnedOrg' of OrganizationManager keeps a Doctrine entity (App\Entity\Organization) across requests, which becomes detached after EntityManager::clear().`,
			`DoctrineEntityState | Property 'tenants' of OrganizationManager keeps a Doctrine entity (App\Entity\LegacyTenant) across requests, which becomes detached after EntityManager::clear().`,
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got  %q\nwant %q", got, want)
		}

		resetFindings, err := aud.Audit(resettableFile, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(resetFindings) != 0 {
			t.Errorf("expected 0 findings on resettable service, got %+v", resetFindings)
		}
	})

	t.Run("Symfony container resolves excluded entities via Composer PSR-4", func(t *testing.T) {
		aud := NewAuditor(config.DefaultConfig())
		aud.Symfony = &SymfonyBridge{
			Root:      dir,
			Framework: FrameworkSymfony,
			Container: &symbol.SymfonyContainer{
				Definitions: map[string]symbol.SymfonyService{
					`App\Service\OrganizationManager`:           {Class: `App\Service\OrganizationManager`, Shared: true},
					`App\Service\ResettableOrganizationManager`: {Class: `App\Service\ResettableOrganizationManager`, Shared: true, Resettable: true},
				},
			},
			ClassToFile: map[string]string{
				`App\Service\OrganizationManager`:           serviceFile,
				`App\Service\ResettableOrganizationManager`: resettableFile,
			},
		}

		findings, err := aud.Audit(serviceFile, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(findings) != 3 {
			t.Fatalf("expected 3 DoctrineEntityState findings via Composer PSR-4 lookup, got %d: %+v", len(findings), findings)
		}
		for _, f := range findings {
			if f.Rule != symbol.RuleDoctrineEntityState {
				t.Errorf("expected DoctrineEntityState, got %+v", f)
			}
		}

		resetFindings, err := aud.Audit(resettableFile, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(resetFindings) != 0 {
			t.Errorf("expected 0 findings on resettable service in Symfony container, got %+v", resetFindings)
		}
	})
}
