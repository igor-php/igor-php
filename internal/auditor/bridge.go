package auditor

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/igor-php/igor-php/pkg/symbol"
)

//go:embed find_class_files.php
var phpHelperScript []byte

// Frameworks whose service container igor reads.
const (
	FrameworkSymfony = "Symfony"
	FrameworkLaravel = "Laravel"
)

// FrameworkBridge is what the audit knows of the framework of a project: its service container and
// the files of its classes. SymfonyBridge and LaravelBridge implement it, each with its own way to
// load them. A project audited by a plain directory scan has no bridge: the interface is nil.
type FrameworkBridge interface {
	// FrameworkName is FrameworkSymfony or FrameworkLaravel.
	FrameworkName() string
	// ProjectRoot is the directory of the console script (bin/console, artisan).
	ProjectRoot() string
	// ServiceContainer returns the services the framework defines, or nil when they are not loaded.
	ServiceContainer() *symbol.SymfonyContainer
	// ClassFiles maps the classes of the services, their parent classes and traits to their file.
	ClassFiles() map[string]string
	// IsSharedService reports whether the class has a shared definition.
	IsSharedService(className string) bool
	// IsExcludedService reports whether the class is only defined as excluded from the container.
	IsExcludedService(className string) bool
	// OnlyInNonSharedHierarchy reports whether only non-shared definitions use the class.
	OnlyInNonSharedHierarchy(className string) bool
}

// bridgeBase is the part common to the bridges. Laravel's map (php artisan igor:dump) uses the
// format of the Symfony bundle, so both are looked up the same way.
type bridgeBase struct {
	Framework   string
	Root        string
	Container   *symbol.SymfonyContainer
	ClassToFile map[string]string
	// SharedHierarchy holds the classes, parent classes and traits of the shared definitions.
	// A class of ClassToFile missing from it is only used by non-shared definitions (controllers,
	// Livewire components): its instance state never outlives a request. Nil when unknown.
	SharedHierarchy map[string]bool
}

func newBridgeBase(framework, root string) bridgeBase {
	return bridgeBase{Framework: framework, Root: root, ClassToFile: make(map[string]string)}
}

// FrameworkName implements FrameworkBridge.
func (b *bridgeBase) FrameworkName() string { return b.Framework }

// ProjectRoot implements FrameworkBridge.
func (b *bridgeBase) ProjectRoot() string { return b.Root }

// ServiceContainer implements FrameworkBridge.
func (b *bridgeBase) ServiceContainer() *symbol.SymfonyContainer { return b.Container }

// ClassFiles implements FrameworkBridge.
func (b *bridgeBase) ClassFiles() map[string]string { return b.ClassToFile }

// locateFilesViaReflection asks PHP for the file of each class of the map, given as JSON.
func (b *bridgeBase) locateFilesViaReflection(jsonPart string) error {
	tmpHelper, err := os.CreateTemp("", "igor_helper_*.php")
	if err != nil {
		return fmt.Errorf("failed to create temp helper file: %v", err)
	}
	defer func() { _ = os.Remove(tmpHelper.Name()) }()

	if _, err := tmpHelper.Write(phpHelperScript); err != nil {
		_ = tmpHelper.Close()
		return fmt.Errorf("failed to write to temp helper: %v", err)
	}
	if err := tmpHelper.Close(); err != nil {
		return fmt.Errorf("failed to close temp helper: %v", err)
	}

	reflectCmd := exec.Command("php", tmpHelper.Name(), b.Root)
	reflectCmd.Dir = b.Root
	reflectCmd.Stdin = bytes.NewReader([]byte(jsonPart))

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	reflectCmd.Stdout = &stdout
	reflectCmd.Stderr = &stderr

	err = reflectCmd.Run()
	if err != nil {
		return fmt.Errorf("failed to locate files via reflection: %v (stderr: %s)", err, stderr.String())
	}

	strOutput := stdout.String()
	start := strings.Index(strOutput, "{")
	end := strings.LastIndex(strOutput, "}")
	if start == -1 || end == -1 || end < start {
		return fmt.Errorf("failed to parse reflection mapping (no JSON object found in output: %q)", strOutput)
	}

	return b.parseReflectionMapping([]byte(strOutput[start : end+1]))
}

// parseReflectionMapping reads the output of find_class_files.php: the file of each class and
// the classes used by a shared definition.
func (b *bridgeBase) parseReflectionMapping(data []byte) error {
	var mapping struct {
		Files  map[string]string `json:"files"`
		Shared []string          `json:"shared"`
	}
	if err := json.Unmarshal(data, &mapping); err != nil {
		return fmt.Errorf("failed to parse reflection mapping: %v", err)
	}
	if mapping.Files == nil {
		mapping.Files = make(map[string]string)
	}
	b.ClassToFile = mapping.Files
	b.SharedHierarchy = make(map[string]bool, len(mapping.Shared))
	for _, class := range mapping.Shared {
		b.SharedHierarchy[normalizeClassName(class)] = true
	}
	return nil
}

// OnlyInNonSharedHierarchy reports whether the class is a parent class or a trait that only
// non-shared definitions use: it is located through them, but no shared definition reaches it.
func (b *bridgeBase) OnlyInNonSharedHierarchy(className string) bool {
	if b.SharedHierarchy == nil {
		return false
	}
	className = normalizeClassName(className)
	if _, located := b.ClassToFile[className]; !located {
		return false
	}
	return !b.SharedHierarchy[className]
}

// IsSharedService checks if a FQCN has a shared definition in the service map. Every class may be shared without one.
func (b *bridgeBase) IsSharedService(className string) bool {
	if b.Container == nil {
		return true
	}
	className = strings.TrimPrefix(className, "\\")
	hasShared := false
	hasNonShared := false
	for _, def := range b.Container.Definitions {
		if strings.TrimPrefix(def.Class, "\\") == className {
			if def.IsExcluded() {
				continue
			}
			if def.Shared {
				hasShared = true
			} else {
				hasNonShared = true
			}
		}
	}
	if hasShared {
		return true
	}
	if hasNonShared {
		return false
	}
	return false
}

// IsExcludedService checks if a FQCN is explicitly excluded from the container (container.excluded tag)
// and has no other active shared definition.
func (b *bridgeBase) IsExcludedService(className string) bool {
	if b.Container == nil {
		return false
	}
	className = strings.TrimPrefix(className, "\\")
	hasExcluded := false
	hasActive := false
	for _, def := range b.Container.Definitions {
		if strings.TrimPrefix(def.Class, "\\") == className {
			if def.IsExcluded() {
				hasExcluded = true
			} else if def.Shared {
				hasActive = true
			}
		}
	}
	return hasExcluded && !hasActive
}
