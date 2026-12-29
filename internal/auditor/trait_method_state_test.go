package auditor

import (
	"strings"
	"testing"

	"github.com/igor-php/igor-php/internal/config"
	"github.com/igor-php/igor-php/pkg/symbol"
)

func auditTempFiles(t *testing.T, aud *Auditor, files map[string]string, order []string) []symbol.AuditStatus {
	t.Helper()
	paths := writeFiles(t, t.TempDir(), files)
	var results []symbol.AuditStatus
	for _, name := range order {
		findings, err := aud.Audit(paths[name], nil)
		if err != nil {
			t.Fatalf("audit %s: %v", name, err)
		}
		results = append(results, symbol.AuditStatus{FilePath: paths[name], Findings: findings})
	}
	return results
}

func flattenFindings(results []symbol.AuditStatus) []symbol.Finding {
	var all []symbol.Finding
	for _, r := range results {
		all = append(all, r.Findings...)
	}
	return all
}

// End-to-end resolution of trait methods, parent methods behind traits, conflict rules, aliases,
// self::/parent::/$this calls inside traits, and unaudited vendor trait fallbacks.
func TestResolveDependencyMutations_TraitsEndToEnd(t *testing.T) {
	files := map[string]string{
		"Helpers.php": `<?php
namespace App\Support;

trait HarmlessHelperTrait
{
    public function formatKey(string $key): string
    {
        return strtolower(trim($key));
    }
}

trait StatelessWriterTrait
{
    public function setRecord(int $id, string $payload): void
    {
        $key = $this->formatRecordKey($id);
        $this->storage->saveRow($key, $payload);
    }

    private function formatRecordKey(int $id): string
    {
        return 'record_' . $id;
    }
}

trait ComposedStatelessTrait
{
    use StatelessWriterTrait;
}
`,
		"StatefulTraits.php": `<?php
namespace App\Support;

trait ReportedBufferTrait
{
    private array $buffer = [];

    public function addBuffered(string $entry): void
    {
        $this->buffer[] = $entry;
    }
}

trait UnreportedBufferTrait
{
    private array $buffer = [];

    public function setBuffered(string $entry): void
    {
        $self = $this;
        $self->buffer[] = $entry;
    }
}

trait DelegatingTrait
{
    public function setViaThis(string $value): void
    {
        $this->applyValue($value);
    }

    public function setViaSelf(string $value): void
    {
        self::storeSelf($value);
    }

    public function setViaParent(string $value): void
    {
        parent::storeParent($value);
    }
}
`,
		"Services.php": `<?php
namespace App\Service;

use App\Support\{
    ComposedStatelessTrait,
    DelegatingTrait,
    HarmlessHelperTrait as Helper,
    ReportedBufferTrait,
    StatelessWriterTrait,
    UnreportedBufferTrait
};

class DatabaseStorage
{
    public function saveRow(string $key, string $payload): void
    {
    }
}

class StatelessParent
{
    public function setParentRecord(string $value): void
    {
    }
}

class ChildWithHarmlessTrait extends StatelessParent
{
    use Helper;
}

class DirectTraitWriter
{
    use ComposedStatelessTrait;

    public function __construct(private DatabaseStorage $storage)
    {
    }
}

class ReportedTraitBuffer
{
    use ReportedBufferTrait;
}

class UnreportedTraitBuffer
{
    use UnreportedBufferTrait;
}

class AdaptedTraitWriter
{
    use StatelessWriterTrait, UnreportedBufferTrait {
        StatelessWriterTrait::setRecord as setCleanRecord;
        UnreportedBufferTrait::setBuffered as protected;
    }

    public function __construct(private DatabaseStorage $storage)
    {
    }
}

trait QuietSlotTrait
{
    public function setSlot(string $slot): void
    {
    }
}

trait LeakySlotTrait
{
    private array $slots = [];

    public function setSlot(string $slot): void
    {
        $self = $this;
        $self->slots[] = $slot;
    }
}

class ConflictResolvedWriter
{
    use QuietSlotTrait, LeakySlotTrait {
        QuietSlotTrait::setSlot insteadof LeakySlotTrait;
        LeakySlotTrait::setSlot as setLeakySlot;
    }
}

class BaseStore
{
    protected array $parentItems = [];

    protected function storeParent(string $value): void
    {
        $self = $this;
        $self->parentItems[] = $value;
    }
}

class TraitDelegator extends BaseStore
{
    use DelegatingTrait;

    private array $selfItems = [];

    public function applyValue(string $value): void
    {
    }

    private function storeSelf(string $value): void
    {
        $self = $this;
        $self->selfItems[] = $value;
    }
}

class LeakyChildDelegator extends TraitDelegator
{
    private array $childItems = [];

    public function applyValue(string $value): void
    {
        $self = $this;
        $self->childItems[] = $value;
    }

    private function storeSelf(string $value): void
    {
    }
}

class VendorTraitService
{
    use \Vendor\Package\UnauditedTrait;
}

class BaseBadge
{
    public function setBadge(string $badge): void
    {
    }
}

class VendorTraitSubBadge extends BaseBadge
{
    use \Vendor\Package\UnauditedTrait;
}
`,
		"Controller.php": `<?php
namespace App\Controller;

use App\Service\AdaptedTraitWriter;
use App\Service\BaseBadge;
use App\Service\ChildWithHarmlessTrait;
use App\Service\ConflictResolvedWriter;
use App\Service\DirectTraitWriter;
use App\Service\LeakyChildDelegator;
use App\Service\ReportedTraitBuffer;
use App\Service\TraitDelegator;
use App\Service\UnreportedTraitBuffer;
use App\Service\VendorTraitService;

final class TraitController
{
    public function __construct(
        private ChildWithHarmlessTrait $parentBehindTrait,
        private DirectTraitWriter $directWriter,
        private ReportedTraitBuffer $reportedBuffer,
        private UnreportedTraitBuffer $unreportedBuffer,
        private AdaptedTraitWriter $adaptedWriter,
        private ConflictResolvedWriter $conflictWriter,
        private TraitDelegator $delegator,
        private LeakyChildDelegator $leakyChild,
        private VendorTraitService $vendorService,
        private BaseBadge $badge,
    ) {
    }

    public function callParentBehindHarmlessTrait(): void
    {
        $this->parentBehindTrait->setParentRecord('ok');
    }

    public function callStatelessTraitMethod(): void
    {
        $this->directWriter->setRecord(42, 'payload');
    }

    public function callReportedStatefulTraitMethod(): void
    {
        $this->reportedBuffer->addBuffered('item');
    }

    public function callUnreportedStatefulTraitMethod(): void
    {
        $this->unreportedBuffer->setBuffered('item');
    }

    public function callAliasedStatelessTraitMethod(): void
    {
        $this->adaptedWriter->setCleanRecord(7, 'clean');
    }

    public function callInsteadofStatelessWinner(): void
    {
        $this->conflictWriter->setSlot('a');
    }

    public function callAliasedConflictLoser(): void
    {
        $this->conflictWriter->setLeakySlot('a');
    }

    public function callThisOverriddenInSubclass(): void
    {
        $this->delegator->setViaThis('v');
    }

    public function callSelfBoundToTraitOwner(): void
    {
        $this->leakyChild->setViaSelf('v');
    }

    public function callParentInsideTrait(): void
    {
        $this->delegator->setViaParent('v');
    }

    public function callUnauditedVendorTrait(): void
    {
        $this->vendorService->setAnything('v');
    }

    public function callOverriddenByVendorTraitSubclass(): void
    {
        $this->badge->setBadge('gold');
    }
}
`,
	}

	aud := NewAuditor(config.Config{})
	order := []string{"Helpers.php", "StatefulTraits.php", "Services.php", "Controller.php"}
	results := auditTempFiles(t, aud, files, order)

	if !aud.ResolveDependencyMutations(results) {
		t.Fatal("expected ResolveDependencyMutations to settle or downgrade findings")
	}

	all := flattenFindings(results)
	assertDependencyCalls(t, all, "TraitController", []dependencyCallCase{
		{"callParentBehindHarmlessTrait", callDropped, "", "HarmlessHelperTrait is audited and does not declare setParentRecord(); StatelessParent::setParentRecord() is stateless"},
		{"callStatelessTraitMethod", callDropped, "", "StatelessWriterTrait::setRecord() only formats a key and calls a stateless storage helper on the host class"},
		{"callReportedStatefulTraitMethod", callDropped, "ReportedBufferTrait::addBuffered", "ReportedBufferTrait::addBuffered() already carries its own state mutation finding"},
		{"callUnreportedStatefulTraitMethod", callError, "", "UnreportedBufferTrait::setBuffered() mutates $this->buffer via an alias without a source finding"},
		{"callAliasedStatelessTraitMethod", callDropped, "", "setCleanRecord() aliases StatelessWriterTrait::setRecord()"},
		{"callInsteadofStatelessWinner", callDropped, "", "insteadof selects QuietSlotTrait::setSlot() over LeakySlotTrait::setSlot()"},
		{"callAliasedConflictLoser", callError, "", "setLeakySlot() aliases LeakySlotTrait::setSlot(), which mutates $this->slots"},
		{"callThisOverriddenInSubclass", callError, "", "$this->applyValue() inside DelegatingTrait resolves on LeakyChildDelegator too"},
		{"callSelfBoundToTraitOwner", callError, "", "self::storeSelf() inside DelegatingTrait resolves on TraitDelegator, not LeakyChildDelegator"},
		{"callParentInsideTrait", callError, "", "parent::storeParent() inside DelegatingTrait resolves on BaseStore"},
		{"callUnauditedVendorTrait", callWarning, "", "UnauditedTrait is not audited: fallback to WARNING"},
		{"callOverriddenByVendorTraitSubclass", callWarning, "", "VendorTraitSubBadge uses an unaudited trait that may override setBadge()"},
	})
}

// Pure stateless parent method and stateless trait method yield 0 total findings across the audit.
func TestResolveDependencyMutations_StatelessTraitsZeroFindings(t *testing.T) {
	files := map[string]string{
		"Traits.php": `<?php
namespace App\Traits;

trait HarmlessHelperTrait
{
    public function helper(): string
    {
        return 'ok';
    }
}

trait StatelessWriterTrait
{
    public function setRecord(string $record): void
    {
    }
}
`,
		"Services.php": `<?php
namespace App\Services;

use App\Traits\HarmlessHelperTrait;
use App\Traits\StatelessWriterTrait;

class BaseWriter
{
    public function setParentValue(string $value): void
    {
    }
}

class ChildWriter extends BaseWriter
{
    use HarmlessHelperTrait;
}

class TraitBackedWriter
{
    use StatelessWriterTrait;
}

final class CleanController
{
    public function __construct(
        private ChildWriter $childWriter,
        private TraitBackedWriter $traitWriter,
    ) {
    }

    public function handle(): void
    {
        $this->childWriter->setParentValue('a');
        $this->traitWriter->setRecord('b');
    }
}
`,
	}

	aud := NewAuditor(config.Config{})
	results := auditTempFiles(t, aud, files, []string{"Traits.php", "Services.php"})
	aud.ResolveDependencyMutations(results)

	if got := flattenFindings(results); len(got) != 0 {
		t.Fatalf("expected 0 findings after resolving stateless trait and parent methods, got %+v", got)
	}
}

// A subclass using a harmless audited trait no longer blocks ResolveClosureLeaks on the parent class.
func TestResolveClosureLeaks_SubclassWithHarmlessTraitDoesNotBlock(t *testing.T) {
	files := map[string]string{
		"Bus.php": `<?php
namespace App\Bus;

trait HarmlessTagTrait
{
    public function tag(): string
    {
        return 'bus';
    }
}

class SyncBus
{
    public function run(callable $work): mixed
    {
        return $work();
    }
}

class TaggedSyncBus extends SyncBus
{
    use HarmlessTagTrait;
}

final class BusConsumer
{
    public function __construct(private SyncBus $bus)
    {
    }

    public function dispatch(string $payload): void
    {
        $this->bus->run(function () use ($payload) {
            return $payload;
        });
    }
}
`,
	}

	aud := NewAuditor(config.Config{})
	results := auditTempFiles(t, aud, files, []string{"Bus.php"})
	if !aud.ResolveClosureLeaks(results) {
		t.Fatal("expected ResolveClosureLeaks to drop the closure finding")
	}
	if got := closureLeaks(flattenFindings(results)); len(got) != 0 {
		t.Fatalf("expected 0 closure leak findings, got %+v", got)
	}
}

// A trait method reads the private property of the class using the trait, even on an object of a
// subclass that declares a property of the same name.
func TestResolveDependencyMutations_TraitReadsThePrivatePropertyOfItsClass(t *testing.T) {
	files := map[string]string{"Private.php": `<?php
namespace App;
trait Advances {
    public function setStep(): void { $this->dep->advance(); }
}
class Moving {
    private int $n = 0;
    public function advance(): void {
        $this->n++;
        $n = &$this->n;
    }
}
class Quiet { public function advance(): int { return 1; } }

class MovingBase { use Advances; public function __construct(private Moving $dep) {} }
class QuietChild extends MovingBase { public function __construct(private Quiet $dep) {} }

class QuietBase { use Advances; public function __construct(private Quiet $dep) {} }
class MovingChild extends QuietBase { public function __construct(private Moving $dep) {} }

class OpenBase { use Advances; public function __construct(protected Moving $dep) {} }
class OpenChild extends OpenBase { }

class Caller {
    public function __construct(private QuietChild $quietChild, private MovingChild $movingChild, private OpenChild $openChild) {}
    public function viaPrivateParent(): void { $this->quietChild->setStep(); }
    public function viaQuietParent(): void { $this->movingChild->setStep(); }
    public function viaProtected(): void { $this->openChild->setStep(); }
}
`}
	aud := NewAuditor(config.Config{})
	results := auditTempFiles(t, aud, files, []string{"Private.php"})
	aud.ResolveDependencyMutations(results)

	calls := callFindings(flattenFindings(results), "Caller")
	for method, want := range map[string]string{"viaPrivateParent": "ERROR", "viaQuietParent": "", "viaProtected": "ERROR"} {
		if got := calls[method].Severity; got != want {
			t.Errorf("%s: severity %q, want %q", method, got, want)
		}
	}
}

// Every way of importing a trait leads to the same class.
func TestResolveDependencyMutations_TraitImports(t *testing.T) {
	for name, use := range map[string]string{
		"plain":         `use App\Support\Writer;|Writer`,
		"alias":         `use App\Support\Writer as Alias;|Alias`,
		"upper case AS": `use App\Support\Writer AS Alias;|Alias`,
		"other case":    `use App\Support\Writer;|writer`,
		"comment":       `use App\Support\Writer /* the writer */;|Writer`,
		"several":       `use App\Other, App\Support\Writer;|Writer`,
		"group":         `use App\{Other, Support\Writer as Alias};|Alias`,
		"mixed group":   `use App\{function other, Support\Writer};|Writer`,
		"namespace":     `use App\Support;|Support\Writer`,
		"qualified":     `|\App\Support\Writer`,
		"function":      `use App\Support\Writer; use function Vendor\Writer;|Writer`,
		"functions":     `use App\Support\Writer; use function Vendor\noop, Vendor\Writer;|Writer`,
	} {
		t.Run(name, func(t *testing.T) {
			imports, trait, _ := strings.Cut(use, "|")
			aud := NewAuditor(config.Config{})
			results := auditTempFiles(t, aud, map[string]string{
				"Writer.php": "<?php\nnamespace App\\Support;\ntrait Writer { public function setValue(string $v): string { return trim($v); } }\n",
				"Caller.php": "<?php\nnamespace Elsewhere;\nuse Vendor\\Writer;\nclass Before {}\n\nnamespace App\\Service;\n" + imports +
					"\nclass Dep { use " + trait + "; }\nclass Caller { public function __construct(private Dep $dep) {}\n public function run(): void { $this->dep->setValue('a'); } }\n",
			}, []string{"Writer.php", "Caller.php"})
			aud.ResolveDependencyMutations(results)
			if found := flattenFindings(results); len(found) != 0 {
				t.Errorf("unexpected findings: %+v", found)
			}
		})
	}
}

// An import applies to the classes declared after it.
func TestResolveDependencyMutations_LaterImportsLeaveEarlierClassesAlone(t *testing.T) {
	aud := NewAuditor(config.Config{})
	results := auditTempFiles(t, aud, map[string]string{"Later.php": `<?php
namespace Other;
trait Writer { public function setValue(): int { return 1; } }

namespace App;
trait Writer {
    private int $n = 0;
    public function setValue(): void { $n = &$this->n; $n++; }
}
class Dep { use Writer; }
class Caller {
    public function __construct(private Dep $dep) {}
    public function run(): void { $this->dep->setValue(); }
}
use Other\Writer;
`}, []string{"Later.php"})
	aud.ResolveDependencyMutations(results)
	if got := callFindings(flattenFindings(results), "Caller")["run"].Severity; got != "ERROR" {
		t.Errorf("severity %q, want ERROR: Dep uses App\\Writer", got)
	}
}
