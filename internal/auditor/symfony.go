package auditor

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/igor-php/igor-php/internal/config"
	"github.com/igor-php/igor-php/pkg/symbol"
)

// SymfonyBridge reads the container of a Symfony application, from the map the Igor bundle writes or
// from debug:container.
type SymfonyBridge struct {
	bridgeBase
	ConsolePath string
	Config      config.Config
}

// NewSymfonyBridge creates a new bridge for a given project root.
func NewSymfonyBridge(root string, consolePath string, cfg config.Config) *SymfonyBridge {
	return &SymfonyBridge{
		bridgeBase:  newBridgeBase(FrameworkSymfony, root),
		ConsolePath: consolePath,
		Config:      cfg,
	}
}

// DetectSymfony attempts to find a Symfony project and initialize the bridge. It returns nil, nil
// when the project is not a Symfony project.
func DetectSymfony(rootPath string, cfg config.Config) (FrameworkBridge, error) {
	projectRoot := rootPath
	consolePath := cfg.ConsolePath

	// 1. Check if the console exists at the specified path
	fullPath := filepath.Join(projectRoot, consolePath)
	if _, err := os.Stat(fullPath); err != nil {
		// If custom path was provided but doesn't exist, it's an error
		if consolePath != "bin/console" {
			return nil, fmt.Errorf("symfony console not found at %s", fullPath)
		}

		// Fallback for default bin/console: try parent dir (useful for vendor/bin context)
		projectRoot = filepath.Dir(rootPath)
		fullPath = filepath.Join(projectRoot, consolePath)
		if _, err := os.Stat(fullPath); err != nil {
			return nil, nil // Not a Symfony project
		}
	}

	// 2. If we found a console, try to initialize the bridge
	fmt.Fprintf(os.Stderr, "🔍 Symfony project detected at %s. Initializing Deep Audit...\n", projectRoot)
	sb := NewSymfonyBridge(projectRoot, consolePath, cfg)
	if err := sb.LoadContainer(cfg.Env); err != nil {

		return nil, fmt.Errorf("could not load symfony container: %v\n👉 ensure your project is bootable in '%s' environment", err, cfg.Env)
	}

	return sb, nil
}

// LoadContainer fetches definitions and locates files via PHP Reflection in the configured environment.
func (b *SymfonyBridge) LoadContainer(env string) error {
	// 1. Try to load from Igor Agent map first (faster, no container boot)
	loaded, err := b.tryLoadFromAgent(env)
	if err != nil {
		return err
	}
	if loaded {
		return nil
	}

	// 2. Fallback to debug:container
	consolePath := filepath.Join(b.Root, b.ConsolePath)
	cmd := exec.Command("php", consolePath, "debug:container", "--format=json", "--show-hidden", "--env="+env, "--no-debug")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("failed to execute debug:container: %v", err)
	}

	strOutput := string(output)
	start := strings.Index(strOutput, "{")
	end := strings.LastIndex(strOutput, "}")
	if start == -1 || end == -1 || end < start {
		return fmt.Errorf("could not find a valid JSON object in Symfony output (check if your %s environment is valid)", env)
	}
	jsonPart := strOutput[start : end+1]

	var container symbol.SymfonyContainer
	if err := json.Unmarshal([]byte(jsonPart), &container); err != nil {
		return fmt.Errorf("failed to parse Symfony container JSON: %v", err)
	}
	dropUnresolvedPlaceholders(&container)
	b.Container = &container

	// 3. Locate files
	return b.locateFilesViaReflection(jsonPart)
}

func (b *SymfonyBridge) tryLoadFromAgent(env string) (bool, error) {
	if b.Config.NoAgent {
		return false, nil
	}

	// Possible paths for the agent map
	paths := []string{
		filepath.Join(b.Root, "var", "cache", env, "igor_service_map.json"),
		filepath.Join(b.Root, "var", "cache", "igor_service_map.json"),
	}

	found := false
	for _, path := range paths {
		if _, err := os.Stat(path); err == nil {
			found = true
			data, err := os.ReadFile(path)
			if err != nil {
				continue
			}

			var container symbol.SymfonyContainer
			if err := json.Unmarshal(data, &container); err != nil {
				continue
			}

			dropUnresolvedPlaceholders(&container)
			b.Container = &container
			fmt.Fprintf(os.Stderr, "⚡ Igor Agent detected: Using cached service map from %s\n", path)

			jsonPart, _ := json.Marshal(container)
			if err := b.locateFilesViaReflection(string(jsonPart)); err != nil {
				return false, err
			}
			return true, nil
		}
	}

	if !found {
		return false, fmt.Errorf("igor agent map not found (var/cache/%s/igor_service_map.json).\n   To ensure 100%% accuracy, please run 'php bin/console cache:clear' first.\n   If you want to perform a less precise scan without the agent, use the --no-agent flag", env)
	}

	return false, nil
}

// dropUnresolvedPlaceholders removes the ".errored." definitions Symfony registers for references it
// cannot resolve (a controller argument typed with an entity), and the aliases to them. Bundles before
// 0.11.0-beta.3 export them as shared services with a class: a binary newer than the bundle that
// wrote the map would take an entity for a shared service.
func dropUnresolvedPlaceholders(container *symbol.SymfonyContainer) {
	for id := range container.Definitions {
		if strings.HasPrefix(id, ".errored.") {
			delete(container.Definitions, id)
		}
	}
	for id, target := range container.Aliases {
		if strings.HasPrefix(resolveAliasTarget(target), ".errored.") {
			delete(container.Aliases, id)
		}
	}
}
