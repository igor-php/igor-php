package auditor

import (
	"testing"

	"github.com/igor-php/igor-php/internal/config"
	"github.com/igor-php/igor-php/pkg/symbol"
)

var (
	_ FrameworkBridge = (*SymfonyBridge)(nil)
	_ FrameworkBridge = (*LaravelBridge)(nil)
)

func TestFrameworkBridges(t *testing.T) {
	symfony := NewSymfonyBridge("/app", "bin/console", config.Config{})
	laravel := NewLaravelBridge("/app")
	container := &symbol.SymfonyContainer{}
	symfony.Container, laravel.Container = container, container
	symfony.ClassToFile[`App\Cart`] = "/app/src/Cart.php"
	laravel.ClassToFile[`App\Cart`] = "/app/src/Cart.php"

	for want, bridge := range map[string]FrameworkBridge{FrameworkSymfony: symfony, FrameworkLaravel: laravel} {
		if got := bridge.FrameworkName(); got != want {
			t.Errorf("FrameworkName() = %q, want %q", got, want)
		}
		if got := bridge.ProjectRoot(); got != "/app" {
			t.Errorf("%s: ProjectRoot() = %q, want /app", want, got)
		}
		if bridge.ServiceContainer() != container {
			t.Errorf("%s: ServiceContainer() is not the loaded container", want)
		}
		if got := bridge.ClassFiles()[`App\Cart`]; got != "/app/src/Cart.php" {
			t.Errorf("%s: ClassFiles() gives %q for App\\Cart", want, got)
		}
	}
}

// A nil *SymfonyBridge or *LaravelBridge returned as a FrameworkBridge would not be equal to nil:
// a plain project would pass for a framework one.
func TestDetect_PlainProjectHasNoBridge(t *testing.T) {
	root := t.TempDir()
	symfony, err := DetectSymfony(root, config.DefaultConfig())
	if symfony != nil || err != nil {
		t.Errorf("DetectSymfony = %v, %v, want nil, nil", symfony, err)
	}
	laravel, err := DetectLaravel(root, config.DefaultConfig())
	if laravel != nil || err != nil {
		t.Errorf("DetectLaravel = %v, %v, want nil, nil", laravel, err)
	}

	aud := NewAuditor(config.Config{})
	aud.UseFramework(symfony)
	if aud.Container() != nil {
		t.Error("no framework, so no service container")
	}
	aud.UseFramework(NewLaravelBridge(root))
	if aud.Container() != nil {
		t.Error("the services of the bridge are not loaded yet")
	}
}
