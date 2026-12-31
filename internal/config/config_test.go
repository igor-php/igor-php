package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLoadConfig(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "igor_config_test")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	t.Run("Default config when file missing", func(t *testing.T) {
		cfg := LoadConfig(tmpDir, "")
		if len(cfg.Exclude) != 0 {
			t.Errorf("Expected 0 default excludes, got %d", len(cfg.Exclude))
		}
		if len(cfg.SafeNamespaces) == 0 {
			t.Error("Expected default safe namespaces")
		}
	})

	t.Run("Valid config file", func(t *testing.T) {
		content := `{"exclude": ["custom"], "safe_namespaces": ["My\\"], "ignore_vendors": true}`
		err := os.WriteFile(filepath.Join(tmpDir, "igor.json"), []byte(content), 0644)
		if err != nil {
			t.Fatal(err)
		}
		cfg := LoadConfig(tmpDir, "")
		if cfg.Exclude[0] != "custom" {
			t.Errorf("Expected 'custom' exclude, got %v", cfg.Exclude)
		}
		if cfg.SafeNamespaces[0] != "My\\" {
			t.Errorf("Expected 'My\\' namespace, got %v", cfg.SafeNamespaces)
		}
		if !cfg.IgnoreVendors {
			t.Errorf("Expected IgnoreVendors to be true, got %v", cfg.IgnoreVendors)
		}
	})

	t.Run("Corrupted config file", func(t *testing.T) {
		content := `{ invalid json }`
		err := os.WriteFile(filepath.Join(tmpDir, "igor.json"), []byte(content), 0644)
		if err != nil {
			t.Fatal(err)
		}
		cfg := LoadConfig(tmpDir, "")
		// Should fallback to default values (from struct initialization in LoadConfig)
		if len(cfg.Exclude) != 0 {
			t.Errorf("Expected 0 default excludes on parse error, got %d", len(cfg.Exclude))
		}
	})

	t.Run("Composer dev integration", func(t *testing.T) {
		composerContent := `{"require-dev": {"phpunit/phpunit": "^11.0"}}`
		err := os.WriteFile(filepath.Join(tmpDir, "composer.json"), []byte(composerContent), 0644)
		if err != nil {
			t.Fatal(err)
		}
		cfg := LoadConfig(tmpDir, "")
		if len(cfg.DevPackages) != 1 || cfg.DevPackages[0] != "phpunit/phpunit" {
			t.Errorf("Expected 'phpunit/phpunit' in dev packages, got %v", cfg.DevPackages)
		}
	})

	t.Run("Custom config path", func(t *testing.T) {
		customPath := filepath.Join(tmpDir, "custom.json")
		content := `{"exclude": ["custom-path"]}`
		err := os.WriteFile(customPath, []byte(content), 0644)
		if err != nil {
			t.Fatal(err)
		}
		cfg := LoadConfig(tmpDir, customPath)
		if len(cfg.Exclude) != 1 || cfg.Exclude[0] != "custom-path" {
			t.Errorf("Expected 'custom-path' exclude, got %v", cfg.Exclude)
		}
	})

	t.Run("LLM configuration", func(t *testing.T) {
		content := `{
		        "llm": {
		                "api_url": "https://api.openai.com/v1",
		                "api_key_env": "OPENAI_API_KEY",
		                "model": "gpt-4o"
		        }
		}`
		err := os.WriteFile(filepath.Join(tmpDir, "igor.json"), []byte(content), 0644)
		if err != nil {
			t.Fatal(err)
		}
		cfg := LoadConfig(tmpDir, "")
		if cfg.LLMConfig.APIUrl != "https://api.openai.com/v1" {
			t.Errorf("Expected API URL, got %s", cfg.LLMConfig.APIUrl)
		}
		if cfg.LLMConfig.APIKeyEnv != "OPENAI_API_KEY" {
			t.Errorf("Expected API Key Env, got %s", cfg.LLMConfig.APIKeyEnv)
		}
		if cfg.LLMConfig.Model != "gpt-4o" {
			t.Errorf("Expected Model, got %s", cfg.LLMConfig.Model)
		}
	})
}

func TestLoadConfig_IgnoreExternalBaseline(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "igor_config_ignore_external_test")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	content := `{"ignore_external_baseline": true}`
	err = os.WriteFile(filepath.Join(tmpDir, "igor.json"), []byte(content), 0644)
	if err != nil {
		t.Fatal(err)
	}
	cfg := LoadConfig(tmpDir, "")
	if !cfg.IgnoreExternalBaseline {
		t.Errorf("Expected IgnoreExternalBaseline to be true, got false")
	}
}
func TestInitConfig(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "igor_init_test")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	t.Run("Initialize Generic PHP project", func(t *testing.T) {
		projectDir := filepath.Join(tmpDir, "generic")
		_ = os.MkdirAll(projectDir, 0755)

		detected, err := InitConfig(projectDir, "")
		if err != nil {
			t.Fatalf("InitConfig failed: %v", err)
		}
		if detected != "Generic PHP" {
			t.Errorf("Expected 'Generic PHP', got %s", detected)
		}

		configPath := filepath.Join(projectDir, "igor.json")
		if _, err := os.Stat(configPath); os.IsNotExist(err) {
			t.Fatal("igor.json was not created")
		}
	})

	t.Run("Initialize Symfony project", func(t *testing.T) {
		projectDir := filepath.Join(tmpDir, "symfony")
		_ = os.MkdirAll(projectDir, 0755)

		composerContent := `{"require": {"symfony/framework-bundle": "^7.0"}}`
		_ = os.WriteFile(filepath.Join(projectDir, "composer.json"), []byte(composerContent), 0644)

		detected, err := InitConfig(projectDir, "")
		if err != nil {
			t.Fatalf("InitConfig failed: %v", err)
		}
		if detected != "Symfony" {
			t.Errorf("Expected 'Symfony', got %s", detected)
		}
	})

	t.Run("Fail if config already exists", func(t *testing.T) {
		projectDir := filepath.Join(tmpDir, "exists")
		_ = os.MkdirAll(projectDir, 0755)
		_ = os.WriteFile(filepath.Join(projectDir, "igor.json"), []byte("{}"), 0644)

		_, err := InitConfig(projectDir, "")
		if err == nil {
			t.Fatal("Expected error when config already exists")
		}
	})
}

func TestConfig_IsExcluded(t *testing.T) {
	cfg := Config{
		Exclude: []string{
			"tests/",
			"src/Cache",
			"vendor",
		},
	}

	root := "/app"
	if os.PathSeparator == '\\' {
		root = "C:\\app"
	}

	tests := []struct {
		name     string
		path     string
		expected bool
	}{
		{
			name:     "Exact match directory (excluding trailing slash in rule)",
			path:     filepath.Join(root, "tests"),
			expected: true,
		},
		{
			name:     "File inside excluded directory (with trailing slash in rule)",
			path:     filepath.Join(root, "tests/Unit/MyTest.php"),
			expected: true,
		},
		{
			name:     "Exact match directory (no trailing slash in rule)",
			path:     filepath.Join(root, "src/Cache"),
			expected: true,
		},
		{
			name:     "File inside excluded directory (no trailing slash in rule)",
			path:     filepath.Join(root, "src/Cache/item.tmp"),
			expected: true,
		},
		{
			name:     "Non-excluded file",
			path:     filepath.Join(root, "src/Service/MyService.php"),
			expected: false,
		},
		{
			name:     "Path not under root",
			path:     "/other/path/file.php",
			expected: false,
		},
		{
			name:     "Partial prefix match of folder (should not exclude)",
			path:     filepath.Join(root, "vendor-provider.php"),
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cfg.IsExcluded(tt.path, root); got != tt.expected {
				t.Errorf("IsExcluded(%q, %q) = %v, expected %v", tt.path, root, got, tt.expected)
			}
		})
	}
}

func TestConfig_NormalizePath(t *testing.T) {
	// Case 1: SymlinkMap is nil
	cfg := Config{SymlinkMap: nil}
	if got := cfg.NormalizePath("some/path/file.php"); got != "some/path/file.php" {
		t.Errorf("Expected unchanged path, got: %s", got)
	}

	// Case 2: SymlinkMap has mappings
	realPath := filepath.Clean("/private/var/tmp/symlink-target")
	symlinkedPath := filepath.Clean("vendor/acme/my-bundle")
	cfgWithMap := Config{
		SymlinkMap: map[string]string{
			realPath: symlinkedPath,
			filepath.Join(realPath, "src/Bridge/Google"): filepath.Clean("vendor/acme/my-google-bridge"),
		},
	}

	tests := []struct {
		name     string
		path     string
		expected string
	}{
		{
			name:     "Belongs to symlink package",
			path:     filepath.Join(realPath, "src/Service/MyService.php"),
			expected: filepath.Join(symlinkedPath, "src/Service/MyService.php"),
		},
		{
			name:     "Exact match of root symlink target",
			path:     realPath,
			expected: symlinkedPath,
		},
		{
			name:     "Belongs to a package inside another one",
			path:     filepath.Join(realPath, "src/Bridge/Google/src/Renderer.php"),
			expected: filepath.Clean("vendor/acme/my-google-bridge/src/Renderer.php"),
		},
		{
			name:     "Directory whose name only starts like the package",
			path:     realPath + "-other/src/Service.php",
			expected: realPath + "-other/src/Service.php",
		},
		{
			name:     "Does not belong to symlink package",
			path:     filepath.Clean("/other/unrelated/path.php"),
			expected: filepath.Clean("/other/unrelated/path.php"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cfgWithMap.NormalizePath(tt.path); filepath.ToSlash(got) != filepath.ToSlash(tt.expected) {
				t.Errorf("NormalizePath(%q) = %q, expected %q", tt.path, got, tt.expected)
			}
		})
	}
}

func TestDefaultConfig(t *testing.T) {
	cfg := DefaultConfig()
	foundTwig := false
	foundApiPlatform := false
	for _, ns := range cfg.SafeNamespaces {
		if ns == "Twig\\" {
			foundTwig = true
		}
		if ns == "ApiPlatform\\" {
			foundApiPlatform = true
		}
	}
	if !foundTwig {
		t.Error("Expected 'Twig\\' in default safe namespaces")
	}
	if !foundApiPlatform {
		t.Error("Expected 'ApiPlatform\\' in default safe namespaces")
	}
}

// captureWarnings returns what LoadConfig writes to WarningOutput.
func captureWarnings(t *testing.T) *strings.Builder {
	t.Helper()
	var out strings.Builder
	previous := WarningOutput
	WarningOutput = &out
	t.Cleanup(func() { WarningOutput = previous })
	return &out
}

func TestLoadConfig_WarnsWhenTheFileIsNotApplied(t *testing.T) {
	t.Run("invalid JSON", func(t *testing.T) {
		dir := t.TempDir()
		// What a shell echo leaves of "Nothing\\Safe\\": invalid escapes, so the whole file used to be dropped silently
		if err := os.WriteFile(filepath.Join(dir, "igor.json"), []byte(`{"safe_namespaces": ["Nothing\Safe\"]}`), 0644); err != nil {
			t.Fatal(err)
		}
		out := captureWarnings(t)
		cfg := LoadConfig(dir, "")
		if !strings.Contains(out.String(), filepath.Join(dir, "igor.json")) || !strings.Contains(out.String(), "ignored") {
			t.Errorf("expected a warning naming the file, got %q", out.String())
		}
		if cfg.UserSafeNamespaces {
			t.Error("the defaults apply when the file is invalid")
		}
	})

	t.Run("missing file given with -c", func(t *testing.T) {
		out := captureWarnings(t)
		LoadConfig(t.TempDir(), filepath.Join(t.TempDir(), "custom.json"))
		if !strings.Contains(out.String(), "custom.json") {
			t.Errorf("expected a warning for the missing custom config, got %q", out.String())
		}
	})

	t.Run("no igor.json is not a problem", func(t *testing.T) {
		out := captureWarnings(t)
		LoadConfig(t.TempDir(), "")
		if out.Len() != 0 {
			t.Errorf("expected no warning without igor.json, got %q", out.String())
		}
	})
}

func TestLoadConfig_UserSafeNamespaces(t *testing.T) {
	dir := t.TempDir()
	if cfg := LoadConfig(dir, ""); cfg.UserSafeNamespaces {
		t.Error("the defaults are not user safe namespaces")
	}
	if err := os.WriteFile(filepath.Join(dir, "igor.json"), []byte(`{"safe_namespaces": ["Psr\\"]}`), 0644); err != nil {
		t.Fatal(err)
	}
	if cfg := LoadConfig(dir, ""); !cfg.UserSafeNamespaces {
		t.Error("safe_namespaces from igor.json should be flagged as the user's")
	}
}

func TestLoadConfig_EmptySafeNamespacesAuditsEverything(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "igor.json"), []byte(`{"safe_namespaces": []}`), 0644); err != nil {
		t.Fatal(err)
	}
	cfg := LoadConfig(dir, "")
	if len(cfg.SafeNamespaces) != 0 || !cfg.UserSafeNamespaces {
		t.Errorf("an explicit empty list should replace the defaults, got %v (user: %v)", cfg.SafeNamespaces, cfg.UserSafeNamespaces)
	}
}

func TestInitConfig_LaravelKeepsTheFrameworkSafe(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "composer.json"), []byte(`{"require": {"laravel/framework": "^13.0"}}`), 0644); err != nil {
		t.Fatal(err)
	}
	projectType, err := InitConfig(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if projectType != "Laravel" {
		t.Errorf("expected a Laravel project, got %q", projectType)
	}
	cfg := LoadConfig(dir, "")
	for _, ns := range LaravelSafeNamespaces {
		if !slices.Contains(cfg.SafeNamespaces, ns) {
			t.Errorf("igor init should keep %s safe on a Laravel project, got %v", ns, cfg.SafeNamespaces)
		}
	}
}
