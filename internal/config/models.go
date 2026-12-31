package config

import (
	"path/filepath"
	"strings"
)

// Config stores linter settings.
type Config struct {
	Exclude                []string          `json:"exclude"`
	SafeNamespaces         []string          `json:"safe_namespaces"`
	ScanVendors            []string          `json:"scan_vendors"`
	IgnoreVendors          bool              `json:"ignore_vendors"`
	IgnoreExternalBaseline bool              `json:"ignore_external_baseline"`
	ConsolePath            string            `json:"console_path"`
	Env                    string            `json:"env"`
	Verbose                bool              `json:"verbose"`
	BaselinePath           string            `json:"baseline"`
	NoAgent                bool              `json:"-"` // Skip Igor Agent even if available
	ProdPackages           []string          `json:"-"` // List of production packages from composer.json and composer.lock
	DevPackages            []string          `json:"-"` // List of dev packages from composer.json, composer.lock, and installed.json
	GenerateBaseline       bool              `json:"-"` // Internal: set if --generate-baseline is used
	CheckBaseline          bool              `json:"-"` // Internal: set if --check-baseline is used
	PruneBaseline          bool              `json:"-"` // Internal: set if --prune-baseline is used
	OutputFormat           string            `json:"output"`
	ContainerDump          string            `json:"container_dump"` // Path to a generic container dump (framework-agnostic non-shared service graph)
	LLMConfig              LLMConfig         `json:"llm"`
	SymlinkMap             map[string]string `json:"-"` // Maps real path of symlinked vendors to their vendor-relative paths
	TargetFile             string            `json:"-"` // Internal: set if a single file is audited instead of a directory
	StdinContent           []byte            `json:"-"` // Internal: set if file content is provided via stdin
	IncludeIgnored         bool              `json:"-"` // Internal: set if --include-ignored is used
	ShowAll                bool              `json:"-"` // Internal: set if --show-all is used
	// UserSafeNamespaces is set when igor.json defines safe_namespaces: the list then replaces the
	// framework defaults, including the Laravel ones (Illuminate\, Laravel\), so the framework can be audited
	UserSafeNamespaces bool `json:"-"`
}

// NormalizePath translates a physical path (which may be a resolved symlink)
// back into its corresponding vendor-relative path if it belongs to a symlinked vendor package.
func (c Config) NormalizePath(filePath string) string {
	if c.SymlinkMap == nil {
		return filePath
	}
	// A package may hold another one (src/Map/src/Bridge/Google in a monorepo): the innermost wins
	cleaned, innermost := filepath.Clean(filePath), ""
	for realPath := range c.SymlinkMap {
		if len(realPath) > len(innermost) && (cleaned == realPath || strings.HasPrefix(cleaned, realPath+string(filepath.Separator))) {
			innermost = realPath
		}
	}
	if innermost != "" {
		return filepath.Join(c.SymlinkMap[innermost], strings.TrimPrefix(cleaned, innermost))
	}
	return filePath
}

// LLMConfig stores settings for LLM-based review.
type LLMConfig struct {
	Provider  string `json:"provider"` // "openai" (default), "gemini", or "ollama"
	APIUrl    string `json:"api_url"`
	APIKeyEnv string `json:"api_key_env"`
	Model     string `json:"model"`
}

// Baseline represents a collection of ignored findings.
type Baseline struct {
	Files map[string][]BaselineEntry `json:"files"`
}

// BaselineEntry represents a single finding in the baseline.
type BaselineEntry struct {
	// RuleID is the rule that reported the finding. It is never used to match a finding.
	RuleID  string `json:"rule_id,omitempty"`
	Message string `json:"message"`
	// Line is where the finding was when the entry was written. It is never used to match a finding.
	Line   int    `json:"line,omitempty"`
	Reason string `json:"reason,omitempty"`
}
