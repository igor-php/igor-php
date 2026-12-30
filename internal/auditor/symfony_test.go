package auditor

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/igor-php/igor-php/internal/config"
	"github.com/igor-php/igor-php/pkg/symbol"
)

func TestNewSymfonyBridge(t *testing.T) {
	cfg := config.Config{}
	sb := NewSymfonyBridge("/path/to/root", "bin/console", cfg)
	if sb.Root != "/path/to/root" {
		t.Errorf("Expected Root to be /path/to/root, got %s", sb.Root)
	}
	if sb.ConsolePath != "bin/console" {
		t.Errorf("Expected ConsolePath to be bin/console, got %s", sb.ConsolePath)
	}
	if sb.ClassToFile == nil {
		t.Error("Expected ClassToFile to be initialized")
	}
}

func TestSymfonyBridge_IsSharedService(t *testing.T) {
	// Case 1: Container is nil
	sb := &bridgeBase{Container: nil}
	if !sb.IsSharedService("AnyClass") {
		t.Error("Expected IsSharedService to return true when Container is nil")
	}

	// Case 2: Container has definitions
	container := &symbol.SymfonyContainer{
		Definitions: map[string]symbol.SymfonyService{
			"app.shared": {
				Class:  "App\\Shared",
				Shared: true,
			},
			"app.non_shared": {
				Class:  "\\App\\NonShared", // with leading backslash
				Shared: false,
			},
			"app.excluded": {
				Class:  "App\\Excluded",
				Shared: true,
				Tags: []any{
					map[string]any{"name": "container.excluded"},
				},
			},
			"app.both_excluded": {
				Class:  "App\\Both",
				Shared: true,
				Tags: []any{
					map[string]any{"name": "container.excluded"},
				},
			},
			"app.both_active": {
				Class:  "App\\Both",
				Shared: true,
			},
			"app.conflict_transient": {
				Class:  "App\\Conflict",
				Shared: false,
			},
			"app.conflict_shared": {
				Class:  "App\\Conflict",
				Shared: true,
			},
		},
	}
	sb.Container = container

	tests := []struct {
		className string
		expected  bool
	}{
		{"App\\Shared", true},
		{"\\App\\Shared", true},
		{"App\\NonShared", false},
		{"\\App\\NonShared", false},
		{"App\\Excluded", false}, // tagged container.excluded, should not be shared
		{"App\\Both", true},      // has an active shared definition despite having an excluded one
		{"App\\Conflict", true},  // has conflicting shared definitions, should resolve to shared (true)
		{"App\\Unknown", false},  // not found, returns false
	}

	for _, tt := range tests {
		t.Run(tt.className, func(t *testing.T) {
			if got := sb.IsSharedService(tt.className); got != tt.expected {
				t.Errorf("IsSharedService(%q) = %v, expected %v", tt.className, got, tt.expected)
			}
		})
	}
}

func TestSymfonyBridge_IsExcludedService(t *testing.T) {
	// Case 1: Container is nil
	sb := &bridgeBase{Container: nil}
	if sb.IsExcludedService("AnyClass") {
		t.Error("Expected IsExcludedService to return false when Container is nil")
	}

	// Case 2: Container has definitions
	container := &symbol.SymfonyContainer{
		Definitions: map[string]symbol.SymfonyService{
			"app.shared": {
				Class:  "App\\Shared",
				Shared: true,
			},
			"app.excluded": {
				Class:  "App\\Excluded",
				Shared: true,
				Tags: []any{
					map[string]any{"name": "container.excluded"},
				},
			},
			"app.both_excluded": {
				Class:  "App\\Both",
				Shared: true,
				Tags: []any{
					map[string]any{"name": "container.excluded"},
				},
			},
			"app.both_active": {
				Class:  "App\\Both",
				Shared: true,
			},
		},
	}
	sb.Container = container

	if sb.IsExcludedService("App\\Shared") {
		t.Error("Expected App\\Shared NOT to be excluded")
	}
	if !sb.IsExcludedService("App\\Excluded") {
		t.Error("Expected App\\Excluded to be excluded")
	}
	if sb.IsExcludedService("App\\Both") {
		t.Error("Expected App\\Both NOT to be excluded because it has an active definition")
	}
	if sb.IsExcludedService("App\\Unknown") {
		t.Error("Expected App\\Unknown NOT to be excluded")
	}
}

func TestDetectSymfony_NoConsole(t *testing.T) {
	// Create a temp directory that does NOT contain a console
	tempDir, err := os.MkdirTemp("", "igor_test_detect_symfony_")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	// Case 1: Default console path does not exist -> returns nil, nil
	cfg := config.Config{ConsolePath: "bin/console"}
	sb, err := DetectSymfony(tempDir, cfg)
	if err != nil {
		t.Errorf("Expected no error when console not found at default path, got: %v", err)
	}
	if sb != nil {
		t.Errorf("Expected nil bridge when console not found at default path, got: %v", sb)
	}

	// Case 2: Custom console path does not exist -> returns error
	cfgCustom := config.Config{ConsolePath: "custom/console"}
	_, err = DetectSymfony(tempDir, cfgCustom)
	if err == nil {
		t.Error("Expected error when custom console path is missing, got nil")
	} else if !strings.Contains(err.Error(), "symfony console not found") {
		t.Errorf("Expected console not found error, got: %v", err)
	}
}

func TestSymfonyBridge_tryLoadFromAgent(t *testing.T) {
	// Create a temp directory
	tempDir, err := os.MkdirTemp("", "igor_test_agent_")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	// Prepare an agent file under var/cache/dev/igor_service_map.json
	cacheDir := filepath.Join(tempDir, "var", "cache", "dev")
	if err := os.MkdirAll(cacheDir, 0755); err != nil {
		t.Fatalf("failed to create cache dir: %v", err)
	}

	container := symbol.SymfonyContainer{
		Definitions: map[string]symbol.SymfonyService{
			"app.my_service": {
				Class:  "DateTime", // Use a built-in class so reflection succeeds easily!
				Shared: true,
			},
		},
	}
	data, err := json.Marshal(container)
	if err != nil {
		t.Fatalf("failed to marshal container: %v", err)
	}

	mapPath := filepath.Join(cacheDir, "igor_service_map.json")
	if err := os.WriteFile(mapPath, data, 0644); err != nil {
		t.Fatalf("failed to write map file: %v", err)
	}

	cfg := config.Config{Env: "dev"}
	sb := NewSymfonyBridge(tempDir, "bin/console", cfg)

	// Case 1: Config has NoAgent = true
	sb.Config.NoAgent = true
	loaded, err := sb.tryLoadFromAgent("dev")
	if err != nil {
		t.Errorf("unexpected error with NoAgent: %v", err)
	}
	if loaded {
		t.Error("expected loaded to be false with NoAgent")
	}

	// Case 2: Load succeeds with NoAgent = false
	sb.Config.NoAgent = false
	loaded, err = sb.tryLoadFromAgent("dev")
	if err != nil {
		t.Errorf("unexpected error during tryLoadFromAgent: %v", err)
	}
	if !loaded {
		t.Error("expected loaded to be true when map exists")
	}
	if sb.Container == nil {
		t.Error("expected Container to be populated")
	}

	// Case 3: Load fails when agent map does not exist for a different env
	sbMissing := NewSymfonyBridge(tempDir, "bin/console", cfg)
	_, err = sbMissing.tryLoadFromAgent("prod")
	if err == nil {
		t.Error("expected error when agent map doesn't exist, got nil")
	} else if !strings.Contains(err.Error(), "igor agent map not found") {
		t.Errorf("expected agent map not found error, got: %v", err)
	}
}

func TestSymfonyBridge_LoadContainer_Fallback(t *testing.T) {
	// Create a temp directory
	tempDir, err := os.MkdirTemp("", "igor_test_fallback_")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	// Create bin directory and console script
	binDir := filepath.Join(tempDir, "bin")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		t.Fatalf("failed to create bin dir: %v", err)
	}

	// We'll write a mock PHP bin/console script
	consoleScript := `<?php
// mock console
if (in_array('debug:container', $argv)) {
    echo json_encode([
        'definitions' => [
            'app.my_service' => [
                'class' => 'DateTime',
                'shared' => true,
            ]
        ],
        'aliases' => (object)[]
    ]);
    exit(0);
}
echo "Unknown command\n";
exit(1);
`
	consolePath := filepath.Join(binDir, "console")
	if err := os.WriteFile(consolePath, []byte(consoleScript), 0755); err != nil {
		t.Fatalf("failed to write mock console: %v", err)
	}

	cfg := config.Config{
		ConsolePath: "bin/console",
		NoAgent:     true, // bypass agent check
		Env:         "dev",
	}

	sb := NewSymfonyBridge(tempDir, "bin/console", cfg)

	// Running LoadContainer should execute the mock PHP console, get the JSON container,
	// and run reflection mapping successfully (since DateTime is a standard PHP class).
	err = sb.LoadContainer("dev")
	if err != nil {
		t.Fatalf("LoadContainer failed: %v", err)
	}

	if sb.Container == nil {
		t.Fatal("expected Container to be loaded")
	}
	if !sb.IsSharedService("DateTime") {
		t.Error("expected DateTime service to be shared")
	}
}

func TestDetectSymfony_Success(t *testing.T) {
	// Create a temp directory
	tempDir, err := os.MkdirTemp("", "igor_test_detect_success_")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	// Create bin directory and console script
	binDir := filepath.Join(tempDir, "bin")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		t.Fatalf("failed to create bin dir: %v", err)
	}

	consoleScript := `<?php
if (in_array('debug:container', $argv)) {
    echo json_encode([
        'definitions' => [
            'App\Service\MyService' => [
                'class' => 'DateTime',
                'shared' => true,
            ]
        ],
        'aliases' => (object)[]
    ]);
    exit(0);
}
`
	consolePath := filepath.Join(binDir, "console")
	if err := os.WriteFile(consolePath, []byte(consoleScript), 0755); err != nil {
		t.Fatalf("failed to write mock console: %v", err)
	}

	cfg := config.Config{
		ConsolePath: "bin/console",
		NoAgent:     true,
		Env:         "dev",
	}

	sb, err := DetectSymfony(tempDir, cfg)
	if err != nil {
		t.Fatalf("DetectSymfony failed: %v", err)
	}
	if sb == nil {
		t.Fatal("expected SymfonyBridge, got nil")
	}
	if sb.ServiceContainer() == nil {
		t.Error("expected Container to be populated")
	}
}

func TestSymfonyBridge_LoadContainer_MalformedJSON(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "igor_test_malformed_")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	binDir := filepath.Join(tempDir, "bin")
	_ = os.MkdirAll(binDir, 0755)

	consoleScript := `<?php
echo "invalid { json";
exit(0);
`
	_ = os.WriteFile(filepath.Join(binDir, "console"), []byte(consoleScript), 0755)

	cfg := config.Config{
		ConsolePath: "bin/console",
		NoAgent:     true,
		Env:         "dev",
	}

	sb := NewSymfonyBridge(tempDir, "bin/console", cfg)
	err = sb.LoadContainer("dev")
	if err == nil {
		t.Error("expected error for malformed json, got nil")
	}
}

func TestSymfonyBridge_LoadContainer_CmdError(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "igor_test_cmderror_")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	binDir := filepath.Join(tempDir, "bin")
	_ = os.MkdirAll(binDir, 0755)

	consoleScript := `<?php
exit(1);
`
	_ = os.WriteFile(filepath.Join(binDir, "console"), []byte(consoleScript), 0755)

	cfg := config.Config{
		ConsolePath: "bin/console",
		NoAgent:     true,
		Env:         "dev",
	}

	sb := NewSymfonyBridge(tempDir, "bin/console", cfg)
	err = sb.LoadContainer("dev")
	if err == nil {
		t.Error("expected error when console fails, got nil")
	}
}

func TestSymfonyBridge_tryLoadFromAgent_MalformedJSON(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "igor_test_agent_malformed_")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	cacheDir := filepath.Join(tempDir, "var", "cache", "dev")
	_ = os.MkdirAll(cacheDir, 0755)
	_ = os.WriteFile(filepath.Join(cacheDir, "igor_service_map.json"), []byte("invalid json"), 0644)

	cfg := config.Config{Env: "dev"}
	sb := NewSymfonyBridge(tempDir, "bin/console", cfg)

	loaded, err := sb.tryLoadFromAgent("dev")
	if err != nil {
		t.Errorf("expected no error when agent map is malformed (should be ignored), got: %v", err)
	}
	if loaded {
		t.Error("expected loaded to be false when agent map is malformed")
	}
}

func TestAuditor_MissingResetTag(t *testing.T) {
	resetTag := []any{map[string]any{"name": "kernel.reset"}}
	newAuditor := func(framework string, defs map[string]symbol.SymfonyService) *Auditor {
		a := NewAuditor(config.Config{})
		a.Bridge = &bridgeBase{Framework: framework, Container: &symbol.SymfonyContainer{Definitions: defs}}
		return a
	}
	defs := map[string]symbol.SymfonyService{
		"logger":                {Class: `App\Logger`, Shared: true},
		"app.tagged":            {Class: `App\Tagged`, Shared: true, Tags: resetTag},
		"app.mapped":            {Class: `App\Mapped`, Shared: true, Resettable: true},
		"app.prototype":         {Class: `App\Prototype`, Shared: false},
		"app.excluded":          {Class: `App\Excluded`, Shared: true, Tags: []any{map[string]any{"name": "container.excluded"}}},
		"app.twice.a":           {Class: `App\Twice`, Shared: true},
		"app.twice.b":           {Class: `App\Twice`, Shared: true, Resettable: true},
		"app.decorated":         {Class: `App\Decorator`, Shared: true, Resettable: true},
		"app.decorated.inner":   {Class: `App\Decorated`, Shared: true},
		"app.outer":             {Class: `App\Outer`, Shared: true, Resettable: true},
		"app.outer.inner.inner": {Class: `App\DeepDecorated`, Shared: true},
		"app.plain.inner":       {Class: `App\PlainDecorated`, Shared: true},
		"app.plain":             {Class: `App\PlainDecorator`, Shared: true},
		// decoration_inner_name renamed the decorated service: only the decorator tag names it
		"app.original":  {Class: `App\RenamedDecorated`, Shared: true},
		"app.collector": {Class: `App\CollectorDecorator`, Shared: true, Resettable: true, Decorates: "app.original"},
	}
	a := newAuditor(FrameworkSymfony, defs)
	tests := map[string]bool{
		`App\Logger`:           true,
		`\App\Logger`:          true,
		`App\Tagged`:           false,
		`App\Mapped`:           false,
		`App\Prototype`:        false,
		`App\Excluded`:         false,
		`App\Twice`:            false, // one of its services is reset
		`App\Decorated`:        false, // its decorator took over the kernel.reset tag
		`App\DeepDecorated`:    false,
		`App\PlainDecorated`:   true,
		`App\RenamedDecorated`: false,
		`App\Unknown`:          false,
	}
	for class, want := range tests {
		if got := a.MissingResetTag(class); got != want {
			t.Errorf("MissingResetTag(%q) = %v, want %v", class, got, want)
		}
	}

	if newAuditor(FrameworkLaravel, defs).MissingResetTag(`App\Logger`) {
		t.Error("MissingResetTag must not apply to Laravel, where kernel.reset does not exist")
	}
	if NewAuditor(config.Config{}).MissingResetTag(`App\Logger`) {
		t.Error("MissingResetTag must be false without a service map")
	}
}

// A service map written by an older bundle still holds the ".errored." placeholders Symfony
// registers for unresolved references (a controller argument typed with an entity). The
// reflection helper must not put their class in the class map: the collection step would audit
// it as an inherited shared class.
func TestSymfonyBridge_LegacyMapErroredPlaceholders(t *testing.T) {
	if _, err := exec.LookPath("php"); err != nil {
		t.Skip("skipping: `php` not found in PATH")
	}
	root := t.TempDir()
	write := func(rel, code string) string {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(code), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	entity := write("src/Entity/Company.php", "<?php\nnamespace App\\Entity;\nclass Company { private string $name = ''; public function setName(string $n): void { $this->name = $n; } }\n")
	base := write("src/Service/BaseMailer.php", "<?php\nnamespace App\\Service;\nabstract class BaseMailer {}\n")
	mailer := write("src/Service/Mailer.php", "<?php\nnamespace App\\Service;\nclass Mailer extends BaseMailer {}\n")
	write("vendor/autoload.php", `<?php
spl_autoload_register(function (string $class): void {
    $file = __DIR__ . '/../src/' . str_replace(['App\\', '\\'], ['', '/'], $class) . '.php';
    if (is_file($file)) {
        require $file;
    }
});
`)
	write("var/cache/dev/igor_service_map.json", `{
    "definitions": {
        "App\\Service\\Mailer": {"class": "App\\Service\\Mailer", "public": true, "shared": true, "arguments": [], "tags": []},
        ".errored..service_locator.X5hqUYe.App\\Entity\\Company": {"class": "App\\Entity\\Company", "public": false, "shared": true, "arguments": [], "tags": []}
    },
    "aliases": {}
}`)

	sb := NewSymfonyBridge(root, "bin/console", config.Config{Env: "dev"})
	loaded, err := sb.tryLoadFromAgent("dev")
	if err != nil || !loaded {
		t.Fatalf("expected the legacy map to load, got loaded=%v err=%v", loaded, err)
	}
	located := func(class string) string {
		path := sb.ClassToFile[class]
		if path == "" {
			return ""
		}
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			return path
		}
		return resolved
	}
	sameFile := func(a, b string) bool {
		resolved, err := filepath.EvalSymlinks(b)
		if err != nil {
			resolved = b
		}
		return a == resolved
	}
	if !sameFile(located(`App\Service\Mailer`), mailer) {
		t.Errorf("a real service must stay in the class map, got %q", sb.ClassToFile[`App\Service\Mailer`])
	}
	if !sameFile(located(`App\Service\BaseMailer`), base) {
		t.Errorf("the parent of a real service must stay in the class map, got %q", sb.ClassToFile[`App\Service\BaseMailer`])
	}
	if path, found := sb.ClassToFile[`App\Entity\Company`]; found {
		t.Errorf("the class of an .errored. placeholder must not be in the class map, got %q (%s)", path, entity)
	}
	// Nor anywhere else: a binary newer than the bundle would take the entity for a shared
	// service (#149)
	for id := range sb.Container.Definitions {
		if strings.HasPrefix(id, ".errored.") {
			t.Errorf("an .errored. placeholder must be dropped when the map is loaded: %s", id)
		}
	}
	if sb.IsSharedService(`App\Entity\Company`) {
		t.Error("the class of an .errored. placeholder is not a shared service")
	}
	if !sb.IsSharedService(`App\Service\Mailer`) {
		t.Error("a real service stays shared")
	}
}

func TestAuditor_ResetMethods(t *testing.T) {
	tag := func(methods ...string) []any {
		var tags []any
		for _, m := range methods {
			tags = append(tags, map[string]any{"name": "kernel.reset", "parameters": map[string]any{"method": m}})
		}
		return tags
	}
	a := NewAuditor(config.Config{})
	if got := a.ResetMethods(`App\Tagged`); got != nil {
		t.Errorf("ResetMethods without a container = %v, want nil", got)
	}
	a.Bridge = &bridgeBase{Framework: FrameworkSymfony, Container: &symbol.SymfonyContainer{Definitions: map[string]symbol.SymfonyService{
		"app.tagged":  {Class: `App\Tagged`, Shared: true, Resettable: true, Tags: tag("onClear")},
		"app.twice.a": {Class: `App\Twice`, Shared: true, Resettable: true, Tags: tag("reset", "clear")},
		"app.twice.b": {Class: `App\Twice`, Shared: true, Resettable: true, Tags: tag("clear")},
		"app.same.a":  {Class: `App\Same`, Shared: true, Resettable: true, Tags: tag("clear")},
		"app.same.b":  {Class: `App\Same`, Shared: true, Resettable: true, Tags: tag("clear")},
		// on-invalid="ignore": Symfony writes the method with a leading ?
		"app.optional": {Class: `App\Optional`, Shared: true, Resettable: true, Tags: tag("?reset")},
		"app.mixed":    {Class: `App\Mixed`, Shared: true, Resettable: true, Tags: tag("?resetGlobals", "reset")},
		// A map written before the method was exported
		"app.old": {Class: `App\Old`, Shared: true, Resettable: true, Tags: []any{map[string]any{"name": "kernel.reset"}}},
	}}}
	for class, want := range map[string]string{
		`App\Tagged`:   "[[onClear]]",
		`\App\Tagged`:  "[[onClear]]",
		`App\Twice`:    "[[clear] [clear reset]]",
		`App\Same`:     "[[clear]]",
		`App\Optional`: "[[reset]]",
		`App\Mixed`:    "[[reset resetGlobals]]",
		`App\Old`:      "[[]]",
		`App\Unknown`:  "[]",
	} {
		if got := fmt.Sprint(a.ResetMethods(class)); got != want {
			t.Errorf("ResetMethods(%q) = %s, want %s", class, got, want)
		}
	}
}
