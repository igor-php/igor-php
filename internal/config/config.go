package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// DefaultConfig returns the standard linter configuration.
func DefaultConfig() Config {
	return Config{
		Exclude: []string{},
		SafeNamespaces: []string{
			"Symfony\\",
			"Doctrine\\",
			"Psr\\",
			"IgorPhp\\IgorBundle\\",
			"Twig\\",
			"ApiPlatform\\",
		},
		ConsolePath: "bin/console",
		Env:         "dev",
		Verbose:     false,
	}
}

// LaravelSafeNamespaces are the framework namespaces skipped on a Laravel project unless igor.json
// sets safe_namespaces: Octane resets the framework's own state between requests.
var LaravelSafeNamespaces = []string{"Illuminate\\", "Laravel\\"}

// WarningOutput receives the warnings of LoadConfig (stderr; stdout carries the JSON and MCP output).
var WarningOutput io.Writer = os.Stderr

// LoadConfig loads the configuration from a file (defaulting to igor.json) in the given root directory.
func LoadConfig(root string, customConfigPath string) Config {
	c := DefaultConfig()

	// Auto-detect packages from composer.json
	if prod, dev, err := ParseComposer(root); err == nil {
		c.ProdPackages = prod
		c.DevPackages = dev
	}

	configPath := customConfigPath
	if configPath == "" {
		configPath = filepath.Join(root, "igor.json")
	}

	data, err := os.ReadFile(configPath)
	if err != nil {
		// No igor.json is the normal case; a file asked for with -c, or one that exists but cannot be read, is not
		if customConfigPath != "" || !errors.Is(err, fs.ErrNotExist) {
			warn(configPath, err)
		}
		return c
	}
	var userConfig Config
	if err := json.Unmarshal(data, &userConfig); err != nil {
		warn(configPath, err)
		return c
	}

	// Merge logic (optional): here we just override if provided
	if len(userConfig.Exclude) > 0 {
		c.Exclude = userConfig.Exclude
	}
	// Present in the file, even empty: "safe_namespaces": [] audits every namespace
	if userConfig.SafeNamespaces != nil {
		c.SafeNamespaces = userConfig.SafeNamespaces
		c.UserSafeNamespaces = true
	}
	if userConfig.IgnoreVendors {
		c.IgnoreVendors = true
	}
	if userConfig.IgnoreExternalBaseline {
		c.IgnoreExternalBaseline = true
	}
	if userConfig.BaselinePath != "" {
		c.BaselinePath = userConfig.BaselinePath
	}
	if userConfig.LLMConfig.Provider != "" || userConfig.LLMConfig.APIUrl != "" {
		c.LLMConfig = userConfig.LLMConfig
		if c.LLMConfig.Provider == "" {
			c.LLMConfig.Provider = "openai"
		}
	}
	return c
}

// warn says that the configuration file was not applied, so that an audit does not silently run with
// the defaults (safe_namespaces, exclude, baseline...) instead of the user's settings.
func warn(configPath string, err error) {
	_, _ = fmt.Fprintf(WarningOutput, "⚠️  Igor configuration %s ignored, the defaults are used: %v\n", configPath, err)
}

// IsExcluded returns true if the given path matches any of the excluded patterns.
func (c Config) IsExcluded(path string, rootPath string) bool {
	rel, err := filepath.Rel(rootPath, path)
	if err != nil {
		return false
	}
	rel = filepath.ToSlash(rel)
	for _, ex := range c.Exclude {
		// Normalize exclusion pattern by removing trailing slashes and converting separators to forward slashes
		ex = filepath.ToSlash(strings.TrimRight(ex, "/\\"))
		if rel == ex || strings.HasPrefix(rel, ex+"/") {
			return true
		}
	}
	return false
}

// InitConfig detects the project type and generates a default configuration file.
func InitConfig(root string, customConfigPath string) (string, error) {
	configPath := customConfigPath
	if configPath == "" {
		configPath = filepath.Join(root, "igor.json")
	}

	// Check if already exists
	if _, err := os.Stat(configPath); err == nil {
		return "", os.ErrExist
	}

	// Minimal base configuration
	c := DefaultConfig()
	c.Env = "prod"
	projectType := "Generic PHP"

	// 1. Detect Frameworks via composer.json
	composerPath := filepath.Join(root, "composer.json")
	if data, err := os.ReadFile(composerPath); err == nil {
		content := string(data)
		if strings.Contains(content, "symfony/framework-bundle") {
			projectType = "Symfony"
		}
		if strings.Contains(content, "laravel/framework") {
			projectType = "Laravel"
			// The written list replaces the defaults when it is loaded again: keep the Laravel ones in it
			c.SafeNamespaces = append(c.SafeNamespaces, LaravelSafeNamespaces...)
		}
	}

	// 2. Additional folder detection
	if _, err := os.Stat(filepath.Join(root, "bin/console")); err == nil && projectType == "Generic PHP" {
		projectType = "Symfony (detected via bin/console)"
	}

	// Deduplicate
	c.SafeNamespaces = uniqueStrings(c.SafeNamespaces)
	c.Exclude = uniqueStrings(c.Exclude)

	// 3. Write file
	file, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return "", err
	}

	if err := os.WriteFile(configPath, file, 0644); err != nil {
		return "", err
	}

	return projectType, nil
}

func uniqueStrings(input []string) []string {
	unique := make(map[string]bool)
	result := []string{}
	for _, s := range input {
		if s == "" {
			continue
		}
		if !unique[s] {
			unique[s] = true
			result = append(result, s)
		}
	}
	return result
}
