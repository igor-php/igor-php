package symbol

import (
	"path/filepath"
	"strings"
)

// Finding represents a single issue detected by the linter.
type Finding struct {
	// Rule is the stable identifier of the rule that reported the finding (one of the Rule* constants).
	Rule          string   `json:"rule_id,omitempty"`
	Message       string   `json:"message"`
	Code          string   `json:"code"`
	Snippet       string   `json:"snippet"`
	Remediation   string   `json:"remediation"`
	Severity      string   `json:"severity"` // "ERROR" or "WARNING"
	Line          int      `json:"line"`
	ASTDetails    string   `json:"ast_details"`
	Dependencies  []string `json:"dependencies"`
	ContextClass  string   `json:"context_class,omitempty"`
	ContextMethod string   `json:"context_method,omitempty"`
	// AlsoMethods are the other methods that lead to the finding (an unreset property written in
	// several methods): the finding is reachable as soon as one of them is called
	AlsoMethods []string `json:"also_methods,omitempty"`
	// Reachability is HIGH when the finding is reachable from a request entry point (or, without a
	// framework map listing them, from application code). It is left empty otherwise: reachability
	// only ever promotes a finding, it never ranks one down.
	Reachability string `json:"reachability,omitempty"`
	// ReachedFrom names the entry point the finding was reached from, with its event or tag,
	// e.g. App\EventListener\TenantListener::onKernelRequest (kernel.request).
	ReachedFrom string `json:"reached_from,omitempty"`
	// ReachedContext is where the entry point runs: "request" (HTTP), "messenger" (a Messenger
	// worker) or "queue" (a Laravel queue worker). A finding reached from several is in the request
	// context. Empty without entry points.
	ReachedContext string `json:"reached_context,omitempty"`
	Ignored        bool   `json:"ignored,omitempty"`
	IgnoreReason   string `json:"ignore_reason,omitempty"`
	// OutOfRequest names why the code never runs while the worker serves a request
	// (console, profiler, kernel boot...): the CLI folds these findings unless --show-all is set.
	OutOfRequest string `json:"out_of_request,omitempty"`
	// Category groups findings the CLI presents together: CategoryCache or CategoryNotReset.
	Category string `json:"category,omitempty"`
	// Property is the property a cache or not-reset finding is about.
	Property string `json:"property,omitempty"`
	// ResetMethod is the method that should reset the property of a not-reset finding.
	ResetMethod string `json:"-"`
	// CacheKey is the key expression of a keyed cache write, e.g. [$format][$type].
	CacheKey string `json:"cache_key,omitempty"`
	// Callee is the method called on an injected dependency for a dependency mutation finding.
	// The auditor drops the finding once it knows that method leaves the dependency's state as is.
	Callee *CallRef `json:"-"`
	// ClosureArg is the call a closure state leak finding is about: the method the closure is
	// passed to. The auditor drops the finding once it knows that method only calls the closure.
	ClosureArg *ClosureArgRef `json:"-"`
}

// ClosureArgRef names the parameter of a method that receives a closure.
type ClosureArgRef struct {
	// Class is the declared type of the receiver, or "" when it is unknown.
	Class  string
	Method string
	// Pos is the position of the argument holding the closure.
	Pos int
	// Positional is false when that argument, or one before it, is named or spread: Pos cannot
	// be trusted.
	Positional bool
	// Outer is set when the closure is given to a constructor (Method is __construct): the call
	// that receives the new object, $this->mapper->map(..., new ArrayModifier(..., $closure)).
	Outer *ClosureArgRef
}

// CallRef names a method of a class.
type CallRef struct {
	Class  string
	Method string
	// SharedArgs lists the positions of the arguments holding the caller's own state ($this->x,
	// or a local holding it).
	SharedArgs []int
	// UnknownArgs is true when a shared argument is named or spread: any parameter may receive it.
	UnknownArgs bool
}

const (
	// CategoryCache marks a write to a keyed memoization cache ($this->cache[$key] = ...).
	CategoryCache = "cache"
	// CategoryNotReset marks a property of a resettable service that reset() leaves as is.
	CategoryNotReset = "not-reset"
)

// Rule identifiers: stable names of the rules, as listed in the docs/rules.md catalog.
const (
	RuleStateMutation        = "StateMutation"
	RuleSingletonMutation    = "DetectSingletonMutation"
	RuleClosureStateLeak     = "DetectClosureStateLeak"
	RuleStaleDependency      = "StaleDependency"
	RuleIncompleteReset      = "IncompleteReset"
	RuleMissingResetTag      = "MissingResetTag"
	RuleUnsafeStateRestore   = "UnsafeStateRestore"
	RuleDoctrineFlushState   = "DoctrineFlushState"
	RuleDoctrineEntityState  = "DoctrineEntityState"
	RuleProcessStateMutation = "ProcessStateMutation"
	RuleLocalStaticVariable  = "LocalStaticVariable"
	RuleSuperglobalsUsage    = "SuperglobalsUsage"
	RuleExecutionTerminator  = "ExecutionTerminator"
	RuleMagicMethodDestruct  = "MagicMethodDestruct"
	RuleTempFileLeak         = "TempFileLeak"
)

// Rules lists every rule identifier, in the order of the docs/rules.md catalog.
var Rules = []string{
	RuleSingletonMutation, RuleClosureStateLeak, RuleStateMutation, RuleStaleDependency,
	RuleIncompleteReset, RuleMissingResetTag, RuleUnsafeStateRestore, RuleDoctrineFlushState,
	RuleDoctrineEntityState,
	RuleProcessStateMutation, RuleLocalStaticVariable, RuleSuperglobalsUsage, RuleExecutionTerminator,
	RuleMagicMethodDestruct, RuleTempFileLeak,
}

// Result groups findings by file.
type Result struct {
	FilePath string    `json:"file_path"`
	Findings []Finding `json:"findings"`
}

// SymfonyContainer represents the output of debug:container --format=json.
type SymfonyContainer struct {
	Definitions map[string]SymfonyService `json:"definitions"`
	Aliases     map[string]interface{}    `json:"aliases"`
	// EntrypointFiles are files run in the worker for every request without a class to map them,
	// such as the files declaring Laravel closure routes.
	EntrypointFiles []string `json:"entrypoint_files,omitempty"`
	// Facades maps each Laravel facade (its class, and its global alias) to the id of its service.
	Facades map[string]string `json:"facades,omitempty"`
	// Forwards maps a Laravel manager to the service its __call() forwards to, by id: Cache::put()
	// is called on cache.store.
	Forwards map[string]string `json:"forwards,omitempty"`
	// Services maps the Laravel services Definitions does not hold to their class, by id. They only
	// feed the reachability walk: nothing is known about their lifetime.
	Services map[string]string `json:"services,omitempty"`
	// Warnings reported by the exporter, such as services it could not resolve.
	Warnings []string `json:"warnings,omitempty"`
}

// EntrypointTag marks a class whose code the Laravel worker runs without it persisting (a
// controller, a middleware, an event listener, a queued job): it is audited, and its parameters
// (kind, event, method, queued) say where the reachability walk starts.
const EntrypointTag = "igor.entrypoint"

// SymfonyService represents a single service definition in Symfony.
type SymfonyService struct {
	Class      string `json:"class"`
	Public     bool   `json:"public"`
	Shared     bool   `json:"shared"`
	Arguments  []any  `json:"arguments"`
	Resettable bool   `json:"resettable"`
	Tags       any    `json:"tags"`
	// Decorates is the id of the service this decorator decorates, from its container.decorator tag
	Decorates string `json:"decorates,omitempty"`
	// DecoratesClass is the class of the service it decorates, recorded before Symfony inlines
	// that service (renamed <decorator>.inner) and drops its id from the map
	DecoratesClass string `json:"decorates_class,omitempty"`
	// Implements are the request entry point interfaces its class implements (an authenticator,
	// a voter, a Messenger middleware), which IgorDiscoveryPass checks: they are not tagged
	Implements []string `json:"implements,omitempty"`
}

// ImplementsInterface tells whether the class of the service implements an interface, as the
// discovery pass recorded it.
func (s *SymfonyService) ImplementsInterface(iface string) bool {
	for _, i := range s.Implements {
		if strings.EqualFold(strings.TrimPrefix(i, `\`), strings.TrimPrefix(iface, `\`)) {
			return true
		}
	}
	return false
}

// HasTag checks if this service has a specific tag in any supported format.
func (s *SymfonyService) HasTag(tagName string) bool {
	if s.Tags == nil {
		return false
	}
	// Try parsing as array/slice of maps (standard format)
	if slice, ok := s.Tags.([]any); ok {
		for _, item := range slice {
			if m, ok := item.(map[string]any); ok {
				if name, ok := m["name"].(string); ok && name == tagName {
					return true
				}
			}
		}
	}
	// Try parsing as map (alternative format)
	if m, ok := s.Tags.(map[string]any); ok {
		if _, exists := m[tagName]; exists {
			return true
		}
	}
	return false
}

// TagParameters returns the parameters of each instance of a tag, in the format of the igor agent
// and of debug:container ([{name, parameters}]). A tag exported without parameters gives one empty
// map per instance, and a missing tag gives nil.
func (s *SymfonyService) TagParameters(tagName string) []map[string]any {
	var instances []map[string]any
	if slice, ok := s.Tags.([]any); ok {
		for _, item := range slice {
			m, ok := item.(map[string]any)
			if !ok || m["name"] != tagName {
				continue
			}
			params, _ := m["parameters"].(map[string]any)
			if params == nil {
				params = map[string]any{}
			}
			instances = append(instances, params)
		}
	}
	if m, ok := s.Tags.(map[string]any); ok {
		if list, exists := m[tagName]; exists {
			items, _ := list.([]any)
			for _, item := range items {
				if params, ok := item.(map[string]any); ok {
					instances = append(instances, params)
				}
			}
			if len(items) == 0 {
				instances = append(instances, map[string]any{})
			}
		}
	}
	return instances
}

// IsResettable checks if this service is resettable in any supported format.
func (s *SymfonyService) IsResettable() bool {
	if s.Resettable {
		return true
	}
	return s.HasTag("kernel.reset")
}

// ResetMethods returns the methods its kernel.reset tags name, or nil for a service without the tag
// or a map that predates their export. The leading ? of an optional method (on-invalid="ignore"),
// which Symfony skips when the class does not have it, is not part of the name.
func (s *SymfonyService) ResetMethods() []string {
	var methods []string
	for _, params := range s.TagParameters("kernel.reset") {
		method, _ := params["method"].(string)
		if method = strings.TrimPrefix(method, "?"); method != "" {
			methods = append(methods, method)
		}
	}
	return methods
}

// IsExcluded checks if this service has been explicitly excluded by Symfony (container.excluded tag).
func (s *SymfonyService) IsExcluded() bool {
	return s.HasTag("container.excluded")
}

// AuditStatus represents the audit state of a single service.
type AuditStatus struct {
	ServiceID    string    `json:"service_id"`
	FilePath     string    `json:"file_path"`
	Status       string    `json:"status"` // "✅ OK", "❌ KO", "⚠️  WARN", "❓ MISSING"
	Findings     []Finding `json:"findings"`
	Dependencies []string  `json:"dependencies"`
	IsShared     bool      `json:"is_shared"`
	IsPublic     bool      `json:"is_public"`
	// OutOfRequest is set when every service backed by a class of this file only runs outside a request.
	OutOfRequest string `json:"out_of_request,omitempty"`
}

// IsVendor returns true if the file is part of the vendor directory.
func (a AuditStatus) IsVendor(projectRoot string) bool {
	// Normalize paths to forward slashes to make comparisons platform-independent
	filePath := filepath.ToSlash(a.FilePath)
	rootPath := filepath.ToSlash(projectRoot)

	relPath := filePath
	if rel, found := strings.CutPrefix(filePath, rootPath); found && rel != "" {
		relPath = strings.TrimPrefix(rel, "/")
	}

	if strings.HasPrefix(relPath, "vendor/") {
		return true
	}

	absPath, err := filepath.Abs(a.FilePath)
	if err == nil {
		absPathSlash := filepath.ToSlash(absPath)
		if strings.Contains(absPathSlash, "/vendor/") {
			return true
		}
	}

	return false
}
