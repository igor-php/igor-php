package auditor

import (
	"testing"

	"github.com/igor-php/igor-php/internal/config"
	"github.com/igor-php/igor-php/pkg/symbol"
)

// The files of an audit are audited in parallel: the return type of a method declared in another
// file is known even when that file is audited last.
func TestIndexClassFiles_TypeLookupsDoNotDependOnAuditOrder(t *testing.T) {
	paths := writeFiles(t, t.TempDir(), map[string]string{
		"Cart.php": `<?php
namespace App\Cart;
use Symfony\Component\HttpFoundation\RequestStack;
final class Cart {
    public function __construct(private RequestStack $requestStack) {}
    public function remember(): void {
        $session = $this->requestStack->getSession();
        $session->set('cart', 1);
    }
}`,
		"RequestStack.php": `<?php
namespace Symfony\Component\HttpFoundation;
use Symfony\Component\HttpFoundation\Session\SessionInterface;
class RequestStack {
    public function getSession(): SessionInterface {}
}`,
	})
	aud := NewAuditor(config.DefaultConfig())
	aud.IndexClassFiles([]string{paths["Cart.php"], paths["RequestStack.php"]})

	findings, err := aud.Audit(paths["Cart.php"], nil)

	if err != nil {
		t.Fatal(err)
	}
	for _, f := range findings {
		if f.Rule == symbol.RuleSingletonMutation {
			t.Errorf("the session is an object of a safe namespace, got %q on line %d", f.Message, f.Line)
		}
	}
}

// A class declared by two audited files is read from the same file whatever the order of the
// paths and of the audits.
func TestIndexClassFiles_ClassDeclaredTwiceIsReadFromTheFirstPath(t *testing.T) {
	paths := writeFiles(t, t.TempDir(), map[string]string{
		"a.php": `<?php
namespace App\Cart;
class Basket {
    public function owner(): Customer {}
}`,
		"b.php": `<?php
namespace App\Cart;
class Basket {
    public function owner(): Visitor {}
}`,
	})
	aud := NewAuditor(config.DefaultConfig())
	aud.IndexClassFiles([]string{paths["b.php"], paths["a.php"]})
	if _, err := aud.Audit(paths["a.php"], nil); err != nil {
		t.Fatal(err)
	}
	if _, err := aud.Audit(paths["b.php"], nil); err != nil {
		t.Fatal(err)
	}

	owner := aud.GetMethodReturnType(`App\Cart\Basket`, "owner")

	if owner != `App\Cart\Customer` {
		t.Errorf(`got %q, want App\Cart\Customer, declared by the first path`, owner)
	}
}
