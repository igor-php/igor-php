package auditor

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/igor-php/igor-php/internal/config"
)

func TestIsStatelessClass(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "Classes.php")
	src := `<?php
namespace App;
final class Parser { const MODE = 1; public function parse(string $s): array { return [$s]; } }
class Child extends Parser { use Helpers; }
trait Helpers { public function help(): int { return 1; } }
trait Counting { private int $count = 0; }
class UsesState { use Counting; }
class Base { protected array $items = []; }
class InheritsState extends Base {}
class Promoted { public function __construct(private int $mode) {} }
class StaticState { private static ?self $last = null; }
class Unread extends \Vendor\Unknown {}
class Undeclared { public function __construct() { $this->user = get_current_user(); } }
class UndeclaredAlias { public function __construct() { $self = $this; $self->user = get_current_user(); } }
class UndeclaredThroughAFunction { public function __construct() { fill($this); } }
class OnlyInAComment { /* $this->user = 1; */ public function a(): self { $s = '$this->user'; return $this; } }
class CallsItself { public function a(): int { return $this->b(); } private function b(): int { return 1; } }
abstract class Shape {}
interface Contract {}
`
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	aud := NewAuditor(config.Config{})
	if _, err := aud.Audit(file, nil); err != nil {
		t.Fatal(err)
	}

	for class, want := range map[string]bool{
		`App\Parser`:                     true,
		`\App\Parser`:                    true,
		`App\Child`:                      true,
		`App\UsesState`:                  false,
		`App\InheritsState`:              false,
		`App\Promoted`:                   false,
		`App\StaticState`:                false,
		`App\Undeclared`:                 false,
		`App\UndeclaredAlias`:            false,
		`App\UndeclaredThroughAFunction`: false,
		`App\OnlyInAComment`:             true,
		`App\CallsItself`:                true,
		`App\Unread`:                     false,
		`App\Shape`:                      false,
		`App\Contract`:                   false,
		`DateTime`:                       false,
	} {
		if got := aud.IsStatelessClass(class); got != want {
			t.Errorf("IsStatelessClass(%s) = %v, want %v", class, got, want)
		}
	}
}
