package auditor

import (
	"testing"

	"github.com/igor-php/igor-php/internal/config"
	"github.com/igor-php/igor-php/pkg/symbol"
)

// With ignore_vendors, igor does not report on the classes of vendor/, but it still reads the
// method a service calls there. Reading one can only clear the call: a change made in a class the
// report leaves out keeps the warning.
func TestResolveDependencyMutations_ReadsTheClassesTheAuditLeavesOut(t *testing.T) {
	consumer := func(class, contract, call string) string {
		return `<?php
namespace App;
class ` + class + ` {
    public function __construct(private ` + contract + ` $dep) {}
    public function run(object $o): void { $this->dep->` + call + `; }
}`
	}
	files := map[string]string{
		"vendor_Store.php": `<?php
namespace Vendor;
interface Store { public function add(object $o): void; }`,
		"vendor_StoreTrait.php": `<?php
namespace Vendor;
trait StoreTrait {
    public function add(object $o): void { $this->getEntityManager()->persist($o); $this->getEntityManager()->flush(); }
    public function addFiltered(object $o): void { $this->getEntityManager()->getFilters()->enable('x'); }
    public function addKept(object $o): void { $this->kept[] = $o; }
    #[\IgorPhp\IgorBundle\Attribute\WorkerSafe]
    public function addVouched(object $o): void { $this->kept[] = $o; }
    public function addThrough(object $o): void { $this->registry->register($o); }
}`,
		"vendor_BaseStore.php": `<?php
namespace Vendor;
class BaseStore extends \Doctrine\ORM\EntityRepository implements Store {
    use StoreTrait;
    private array $kept = [];
    private Registry $registry;
}`,
		"app_LocalTrait.php": `<?php
namespace App;
trait LocalTrait {
    public function addFromLocalTrait(object $o): void { $this->getEntityManager()->persist($o); $this->getEntityManager()->flush(); }
}`,
		"app_AppStore.php": `<?php
namespace App;
class AppStore extends \Vendor\BaseStore {
    use LocalTrait;
    public function addParent(object $o): void { parent::add($o); }
    public function addParentKept(object $o): void { parent::addKept($o); }
}`,
		"app_Adds.php":       consumer("Adds", `\Vendor\Store`, "add($o)"),
		"app_Inherits.php":   consumer("Inherits", `\Vendor\BaseStore`, "add($o)"),
		"app_LocalCalls.php": consumer("LocalCalls", `AppStore`, "addFromLocalTrait($o)"),
		"app_Parent.php":     consumer("ParentCalls", `AppStore`, "addParent($o)"),
		"app_ParentKept.php": consumer("ParentKept", `AppStore`, "addParentKept($o)"),
		"app_Keeps.php":      consumer("Keeps", `\Vendor\BaseStore`, "addKept($o)"),
		"app_Filtered.php":   consumer("Filtered", `\Vendor\BaseStore`, "addFiltered($o)"),
		"app_Vouched.php":    consumer("Vouched", `\Vendor\BaseStore`, "addVouched($o)"),
		"app_Through.php":    consumer("Through", `\Vendor\BaseStore`, "addThrough($o)"),
		"app_Undefined.php":  consumer("Undefined", `\Vendor\BaseStore`, "addMissing($o)"),
		"app_Unbound.php":    consumer("Unbound", `\Vendor\Unknown`, "add($o)"),
	}
	paths := writeFiles(t, t.TempDir(), files)
	service := func(id string) []any { return []any{map[string]any{"type": "service", "id": id}} }
	defs := map[string]symbol.SymfonyService{
		"vendor.store": {Class: `Vendor\BaseStore`, Shared: true},
		"app.store":    {Class: `App\AppStore`, Shared: true},
	}
	for class, dep := range map[string]string{
		"Adds": "vendor.store", "Inherits": "app.store", "LocalCalls": "app.store",
		"ParentCalls": "app.store", "ParentKept": "app.store", "Keeps": "vendor.store",
		"Vouched": "vendor.store", "Filtered": "vendor.store", "Through": "vendor.store",
		"Undefined": "vendor.store", "Unbound": "missing",
	} {
		defs[`App\`+class] = symbol.SymfonyService{Class: `App\` + class, Shared: true, Arguments: service(dep)}
	}
	aud := NewAuditor(config.Config{SafeNamespaces: []string{`Doctrine\`}, IgnoreVendors: true})
	aud.Bridge = &bridgeBase{
		Container: &symbol.SymfonyContainer{Definitions: defs},
		ClassToFile: map[string]string{
			`Vendor\Store`: paths["vendor_Store.php"], `Vendor\StoreTrait`: paths["vendor_StoreTrait.php"],
			`Vendor\BaseStore`: paths["vendor_BaseStore.php"], `App\AppStore`: paths["app_AppStore.php"],
			`App\LocalTrait`: paths["app_LocalTrait.php"],
		},
	}
	var results []symbol.AuditStatus
	for name := range files {
		if name[:4] != "app_" {
			continue
		}
		findings, err := aud.Audit(paths[name], nil)
		if err != nil {
			t.Fatal(err)
		}
		results = append(results, symbol.AuditStatus{ServiceID: name, FilePath: paths[name], Findings: findings})
	}

	aud.ResolveDependencyMutations(results)

	got := map[string]string{}
	for _, r := range results {
		got[r.ServiceID] = callDropped
		for _, f := range r.Findings {
			got[r.ServiceID] = f.Severity
		}
	}
	for _, c := range []struct{ file, want, why string }{
		{"app_Adds.php", callDropped, "the trait of the injected class only writes to the database"},
		{"app_Inherits.php", callDropped, "the audited class inherits the method from vendor/"},
		{"app_LocalCalls.php", callDropped, "the audited trait reaches Doctrine through the vendor parent"},
		{"app_Parent.php", callDropped, "the audited override delegates to a database-only vendor parent"},
		{"app_ParentKept.php", callError, "the audited override delegates to an unreported vendor mutation"},
		{"app_Vouched.php", callDropped, "the method is marked #[WorkerSafe]"},
		{"app_Keeps.php", callWarning, "the object is kept, in a class nothing reports on"},
		{"app_Filtered.php", callWarning, "the filter stays enabled on the shared entity manager"},
		{"app_Through.php", callWarning, "the method registers the object in a class igor did not follow"},
		{"app_Undefined.php", callWarning, "the method is not found"},
		{"app_Unbound.php", callWarning, "the container does not say which class is injected"},
	} {
		if got[c.file] != c.want {
			t.Errorf("%s: got %s, want %s (%s)", c.file, got[c.file], c.want, c.why)
		}
	}
	if aud.AuditedClasses[`Vendor\BaseStore`] {
		t.Error("a class igor only read must not count as audited")
	}
}
