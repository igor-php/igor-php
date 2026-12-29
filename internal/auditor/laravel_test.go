package auditor

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/igor-php/igor-php/internal/config"
)

// fakeArtisan writes an artisan script that answers `igor:dump` like the Laravel provider does,
// plus an autoloader so the reflection helper can locate the mapped classes.
func fakeArtisan(t *testing.T, root, dumpBody string) {
	t.Helper()
	if _, err := exec.LookPath("php"); err != nil {
		t.Skip("php is not available")
	}
	files := map[string]string{
		"artisan":        "<?php\n" + dumpBody,
		"src/Mailer.php": "<?php\nnamespace App;\nclass Mailer {}\n",
		"src/Uri.php":    "<?php\nnamespace App;\nclass Uri {}\n",
		"vendor/autoload.php": "<?php\nrequire_once __DIR__ . '/../src/Mailer.php';\n" +
			"require_once __DIR__ . '/../src/Uri.php';\n",
	}
	for name, content := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

const laravelServiceMap = `{
	"definitions": {
		"App\\Mailer": {"class": "App\\Mailer", "public": true, "shared": true, "resettable": false, "arguments": [], "tags": []},
		"App\\Uri": {"class": "App\\Uri", "public": true, "shared": false, "resettable": false, "arguments": [], "tags": []}
	},
	"aliases": {"mailer": "App\\Mailer"},
	"entrypoint_files": ["routes/web.php"],
	"warnings": ["Could not warm cache: connection refused"]
}`

func TestDetectLaravel_NotLaravel(t *testing.T) {
	b, err := DetectLaravel(t.TempDir(), config.Config{})
	if err != nil || b != nil {
		t.Fatalf("expected nil, nil without artisan, got %v, %v", b, err)
	}
}

func TestDetectLaravel_LoadsServiceMap(t *testing.T) {
	root := t.TempDir()
	// The map is written where igor asks for it: the app may use a custom bootstrap directory
	fakeArtisan(t, root, `if (($argv[1] ?? '') !== 'igor:dump' || !str_starts_with($argv[2] ?? '', '--path=')) { exit(1); }
$path = substr($argv[2], strlen('--path='));
@mkdir(dirname($path), 0777, true);
file_put_contents($path, <<<'JSON'
`+laravelServiceMap+`
JSON);
`)

	b, err := DetectLaravel(root, config.Config{})
	if err != nil {
		t.Fatalf("DetectLaravel failed: %v", err)
	}
	if b == nil || b.FrameworkName() != FrameworkLaravel {
		t.Fatalf("expected a Laravel bridge, got %+v", b)
	}
	if !b.IsSharedService("App\\Mailer") {
		t.Error("App\\Mailer persists in the worker and must be audited")
	}
	if b.IsSharedService("App\\Uri") {
		t.Error("App\\Uri is built per request and must not be audited as shared")
	}
	if got := b.ServiceContainer().EntrypointFiles; len(got) != 1 || got[0] != "routes/web.php" {
		t.Errorf("expected the closure route files to be loaded, got %v", got)
	}
	if got := b.ServiceContainer().Warnings; len(got) != 1 {
		t.Errorf("expected the exporter warnings to be loaded, got %v", got)
	}
	if got := b.ClassFiles()["App\\Mailer"]; !strings.HasSuffix(filepath.ToSlash(got), "src/Mailer.php") {
		t.Errorf("expected App\\Mailer to be located in src/Mailer.php, got %q", got)
	}

	aud := NewAuditor(config.DefaultConfig())
	aud.UseFramework(b)
	if !aud.IsSafeNamespace("Illuminate\\Http\\Request") || !aud.IsSafeNamespace("Laravel\\Octane\\Octane") {
		t.Error("the Laravel framework namespaces must be safe when Laravel is detected")
	}
	if !aud.IsSafeNamespace("Symfony\\Component\\HttpFoundation\\Request") {
		t.Error("the default safe namespaces must be kept")
	}
}

func TestDetectLaravel_DumpFails(t *testing.T) {
	root := t.TempDir()
	fakeArtisan(t, root, "fwrite(STDERR, 'Command \"igor:dump\" is not defined.');\nexit(1);\n")

	_, err := DetectLaravel(root, config.Config{})
	if err == nil {
		t.Fatal("expected an error when igor:dump fails")
	}
	if !strings.Contains(err.Error(), "IgorServiceProvider") || !strings.Contains(err.Error(), "is not defined") {
		t.Errorf("the error must explain the failure and how to fix it, got: %v", err)
	}
}

// Without Octane, igor:dump refuses to build the map (exit code 3): igor stops with the way to
// install Octane, instead of falling back to a directory scan.
func TestDetectLaravel_OctaneMissing(t *testing.T) {
	root := t.TempDir()
	fakeArtisan(t, root, "fwrite(STDERR, 'Laravel Octane is not installed.');\nexit(3);\n")

	_, err := DetectLaravel(root, config.Config{})
	if !errors.Is(err, ErrOctaneRequired) {
		t.Fatalf("expected ErrOctaneRequired, got %v", err)
	}
	if !strings.Contains(err.Error(), "Laravel Octane is not installed.") {
		t.Errorf("the error must carry the igor:dump output, got: %v", err)
	}

	// Any other failure keeps its own error
	other := t.TempDir()
	fakeArtisan(t, other, "exit(1);\n")
	if _, err := DetectLaravel(other, config.Config{}); errors.Is(err, ErrOctaneRequired) {
		t.Errorf("a failure that is not exit code 3 must not be read as a missing Octane: %v", err)
	}
}

func TestUseFramework_LaravelSafeNamespaces(t *testing.T) {
	t.Run("defaults skip the framework", func(t *testing.T) {
		a := NewAuditor(config.DefaultConfig())
		a.UseFramework(&bridgeBase{Framework: FrameworkLaravel})
		if !a.IsSafeNamespace("Illuminate\\View\\Factory") || !a.IsSafeNamespace("Laravel\\Octane\\Octane") {
			t.Error("expected Illuminate\\ and Laravel\\ to be safe by default")
		}
	})

	t.Run("safe_namespaces from igor.json audits the framework", func(t *testing.T) {
		cfg := config.DefaultConfig()
		cfg.SafeNamespaces = []string{"Psr\\"}
		cfg.UserSafeNamespaces = true
		a := NewAuditor(cfg)
		a.UseFramework(&bridgeBase{Framework: FrameworkLaravel})
		if a.IsSafeNamespace("Illuminate\\View\\Factory") || a.IsSafeNamespace("Laravel\\Octane\\Octane") {
			t.Errorf("expected the user's safe_namespaces to replace the Laravel defaults, got %v", a.Config.SafeNamespaces)
		}
		if !a.IsSafeNamespace("Psr\\Log\\LoggerInterface") {
			t.Error("expected the user's own safe namespace to stay safe")
		}
	})
}

// igor init writes the safe namespaces to igor.json: loading that untouched file must not start
// auditing the Laravel framework.
func TestUseFramework_InitConfigOnLaravelKeepsTheFrameworkSafe(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "composer.json"), []byte(`{"require": {"laravel/framework": "^13.0"}}`), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := config.InitConfig(dir, ""); err != nil {
		t.Fatal(err)
	}
	a := NewAuditor(config.LoadConfig(dir, ""))
	a.UseFramework(&bridgeBase{Framework: FrameworkLaravel})
	if !a.IsSafeNamespace("Illuminate\\View\\Factory") || !a.IsSafeNamespace("Laravel\\Octane\\Octane") {
		t.Errorf("expected Illuminate\\ and Laravel\\ to stay safe after igor init, got %v", a.Config.SafeNamespaces)
	}
}
