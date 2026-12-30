package auditor

import (
	"testing"

	"github.com/igor-php/igor-php/internal/config"
	"github.com/igor-php/igor-php/pkg/symbol"
)

// resolveSource audits a file, resolves its calls, and gives the severity of the dependency
// mutation finding of each method of App\Caller.
func resolveSource(t *testing.T, code string) (calls map[string]string, findings []symbol.Finding) {
	t.Helper()
	path := writeFiles(t, t.TempDir(), map[string]string{"Caller.php": code})["Caller.php"]
	aud := NewAuditor(config.Config{SafeNamespaces: []string{`Doctrine\`}})
	audited, err := aud.Audit(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	results := []symbol.AuditStatus{{FilePath: path, Findings: audited}}
	aud.ResolveDependencyMutations(results)
	calls = map[string]string{}
	for method, f := range callFindings(results[0].Findings, `\Caller`) {
		calls[method] = f.Severity
	}
	return calls, results[0].Findings
}

// The summary of a method follows the value a ternary gives, like the rule does: a caller is not
// blamed for what the condition reads.
func TestResolveDependencyMutations_FollowsTheValueNotTheCondition(t *testing.T) {
	got, findings := resolveSource(t, `<?php
namespace App;
class Helper {
    private ?Flag $flag = null;
    private Holder $holder;
    public function addFresh(): void { $e = $this->flag ? new A() : new B(); $e->setUser(1); }
    public function addCompared(): void { $e = $this->flag === null; $e->setUser(1); }
    public function addShared(bool $o): void { $e = $o ? new A() : $this->holder->leaf(); $e->setUser(1); }
    public function addDefault(): void { $e = $this->holder->leaf() ?? new A(); $e->setUser(1); }
    public function addParamCondition(Item $p): void { $e = $p->isReady() ? new A() : new B(); $e->setUser(1); }
    public function addParamBranch(Item $p, bool $o): void { $e = $o ? new A() : $p; $e->setUser(1); }
}
class Caller {
    private Item $item;
    public function __construct(private Helper $helper) {}
    public function fresh(): void { $this->helper->addFresh(); }
    public function compared(): void { $this->helper->addCompared(); }
    public function shared(): void { $this->helper->addShared(true); }
    public function default(): void { $this->helper->addDefault(); }
    public function paramCondition(): void { $this->helper->addParamCondition($this->item); }
    public function paramBranch(): void { $this->helper->addParamBranch($this->item, true); }
}`)
	for method, want := range map[string]string{"fresh": "", "compared": "", "shared": "", "default": "", "paramCondition": "", "paramBranch": callError} {
		if got[method] != want {
			t.Errorf("%s: got %q, want %q", method, got[method], want)
		}
	}
	for source, want := range map[string]bool{"Helper::addFresh": false, "Helper::addCompared": false, "Helper::addShared": true, "Helper::addDefault": true} {
		if reportedAt(findings, source) != want {
			t.Errorf("%s: reported = %v, want %v", source, !want, want)
		}
	}
}

// $this->getEntityManager() in a trait is Doctrine's only when the class using the trait inherits
// it from Doctrine: a getter the application declares may give anything.
func TestResolveDependencyMutations_ChecksWhoseEntityManagerATraitUses(t *testing.T) {
	got, _ := resolveSource(t, `<?php
namespace App;
trait Stores {
    public function remove(object $o): void { $this->getEntityManager()->remove($o); }
    public function removeLocal(object $o): void { $em = $this->getEntityManager(); $em->remove($o); }
    public function resetNothing(int $id): void { $em = $this->getEntityManager(); $em->find(Item::class, $id); }
}
class Repository extends \Doctrine\ORM\EntityRepository { use Stores; }
class Registry {
    use Stores;
    private Kept $kept;
    private function getEntityManager() { return $this->kept; }
}
class Orphan { use Stores; }
class Caller {
    public function __construct(private Repository $repository, private Registry $registry, private Orphan $orphan) {}
    public function doctrine(object $o): void { $this->repository->remove($o); }
    public function doctrineLocal(object $o): void { $this->repository->removeLocal($o); }
    public function custom(object $o): void { $this->registry->remove($o); }
    public function customLocal(object $o): void { $this->registry->removeLocal($o); }
    public function customReadOnly(): void { $this->registry->resetNothing(1); }
    public function unknown(object $o): void { $this->orphan->remove($o); }
}`)
	for method, want := range map[string]string{"doctrine": "", "doctrineLocal": "", "custom": callError, "customLocal": callError, "customReadOnly": "", "unknown": callError} {
		if got[method] != want {
			t.Errorf("%s: got %q, want %q", method, got[method], want)
		}
	}
}
