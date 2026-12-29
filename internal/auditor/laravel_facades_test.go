package auditor

import (
	"path/filepath"
	"testing"

	"github.com/igor-php/igor-php/internal/config"
	"github.com/igor-php/igor-php/pkg/symbol"
)

const laravelFacadeContainer = `{"definitions": {
	"app": {"class": "Illuminate\\Foundation\\Application", "shared": true, "tags": []},
	"board": {"class": "App\\Support\\Board", "shared": true, "tags": []},
	"App\\Support\\BoardContract": {"class": "App\\Support\\Board", "shared": true, "tags": []},
	"view": {"class": "Illuminate\\View\\Factory", "shared": true, "tags": []},
	"cache": {"class": "Illuminate\\Cache\\CacheManager", "shared": true, "tags": []},
	"cache.store": {"class": "Illuminate\\Cache\\Repository", "shared": true, "tags": []},
	"controller.App\\Http\\Controllers\\PageController": {"class": "App\\Http\\Controllers\\PageController", "tags": [
		{"name": "igor.entrypoint", "parameters": {"kind": "controller"}}]},
	"controller.App\\Legacy\\LegacyController": {"class": "App\\Legacy\\LegacyController", "tags": [
		{"name": "igor.entrypoint", "parameters": {"kind": "controller"}}]}
}, "aliases": {"App\\Support\\Board": "board"}, "facades": {
	"App\\Facades\\Board": "board",
	"BoardAlias": "board",
	"Illuminate\\Support\\Facades\\App": "app",
	"Illuminate\\Support\\Facades\\Cache": "cache",
	"Illuminate\\Support\\Facades\\View": "view"
}, "forwards": {"cache": "cache.store"}}`

func auditFacadeFixture(t *testing.T, framework string) map[string][2]string {
	t.Helper()
	bridge := loadEntryPointContainer(t, laravelFacadeContainer)
	bridge.Framework = framework
	// The framework is audited too: its services are what most facades reach
	aud := NewAuditor(config.Config{UserSafeNamespaces: true})
	path := filepath.Join("..", "..", "test", "fixtures", "reachability_facades_laravel.php")
	bridge.ClassToFile[`App\Support\Board`] = path
	aud.UseFramework(bridge)
	findings, err := aud.Audit(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	results := []symbol.AuditStatus{{FilePath: path, Findings: findings}}
	aud.MarkReachability(results)

	got := make(map[string][2]string)
	for _, f := range results[0].Findings {
		got[f.ContextClass+"::"+f.ContextMethod] = [2]string{f.Reachability, f.ReachedFrom}
	}
	return got
}

// A facade, a helper, app() and an interface binding reach the service the container gives.
func TestMarkReachability_LaravelFacadesAndHelpers(t *testing.T) {
	got := auditFacadeFixture(t, FrameworkLaravel)

	facades := [2]string{"HIGH", `App\Http\Controllers\PageController::facades (controller)`}
	helpers := [2]string{"HIGH", `App\Http\Controllers\PageController::helpers (controller)`}
	container := [2]string{"HIGH", `App\Http\Controllers\PageController::container (controller)`}
	want := map[string][2]string{
		`App\Support\Board::viaFacade`:         facades,
		`App\Support\Board::viaGlobalAlias`:    facades,
		`App\Support\Board::viaRealTimeFacade`: facades,
		`Illuminate\View\Factory::share`:       facades,
		`Illuminate\View\Factory::composer`:    helpers,
		`Illuminate\View\Factory::make`:        helpers,
		// The manager declares extend(), and its __call() forwards the others to its default driver
		`Illuminate\Cache\CacheManager::extend`: facades,
		`Illuminate\Cache\CacheManager::store`:  facades,
		`Illuminate\Cache\Repository::extend`:   {"", ""},
		`Illuminate\Cache\Repository::put`:      facades,
		`Illuminate\Cache\Repository::get`:      helpers,
		`Illuminate\Cache\Repository::forget`:   helpers,
		`App\Support\Board::viaAppClass`:        container,
		`App\Support\Board::viaAppId`:           container,
		`App\Support\Board::viaResolve`:         container,
		`App\Support\Board::viaAppMake`:         container,
		`App\Support\Board::viaAppFacade`:       container,
		`App\Support\Board::viaChain`:           container,
		`App\Support\Board::viaInterface`:       container,
		`App\Support\Board::viaLocal`:           container,
		`App\Support\Board::viaClosure`:         container,
		// The variable no longer holds the service, the class is no facade, app() is another function
		`App\Support\Board::viaReassigned`:     {"", ""},
		`App\Support\Board::viaStaticCall`:     {"", ""},
		`App\Support\Board::viaShadowedHelper`: {"", ""},
		// Only the service provider calls them, while the worker boots
		`App\Support\Board::atBoot`:          {"", ""},
		`Illuminate\Cache\Repository::flush`: {"", ""},
	}
	for method, w := range want {
		if g, ok := got[method]; !ok || g != w {
			t.Errorf("%s: got %v (reported: %v), want %v", method, g, ok, w)
		}
	}
}

// app() or a class named View means nothing to a Symfony project.
func TestMarkReachability_FacadesAreLaravelOnly(t *testing.T) {
	for method, g := range auditFacadeFixture(t, FrameworkSymfony) {
		// store() is called by CacheManager::__call() itself, on $this
		if g[0] != "" && method != `Illuminate\Cache\CacheManager::store` {
			t.Errorf("%s: got %v outside Laravel, want no rank", method, g)
		}
	}
}

func TestServiceClass(t *testing.T) {
	aud := NewAuditor(config.Config{})
	aud.UseFramework(loadEntryPointContainer(t, `{"definitions": {
		"billing": {"class": "App\\Billing", "shared": true},
		"\\App\\Contracts\\Mailer": {"class": "App\\Mailer", "shared": false}
	}, "aliases": {"App\\Contracts\\Billing": "billing.alias", "billing.alias": "billing", "loop.a": "loop.b", "loop.b": "loop.a"}}`))
	aud.Symfony.Framework = FrameworkLaravel
	for id, want := range map[string]string{
		"billing":                `App\Billing`,
		`\App\Contracts\Billing`: `App\Billing`,
		`App\Contracts\Mailer`:   `App\Mailer`,
		"loop.a":                 "",
		"missing":                "",
	} {
		if got := aud.ServiceClass(id); got != want {
			t.Errorf("ServiceClass(%q) = %q, want %q", id, got, want)
		}
	}
}
