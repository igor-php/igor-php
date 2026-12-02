package auditor

import (
	"sort"
	"strings"
	"unicode"

	"github.com/igor-php/igor-php/pkg/symbol"
)

// EntryPoint is a method the framework calls while the worker serves a request (or consumes a
// message): reachability is computed from these methods.
type EntryPoint struct {
	Class string
	// Methods are the methods the framework calls; empty means any method of the class (a
	// controller, or a subscriber whose events are unknown).
	Methods []string
	// Via is what calls the entry point: the event, or the tag.
	Via string
}

// entryTagController marks the controllers registered as services (AbstractController, #[AsController]).
const entryTagController = "controller.service_arguments"

// requestEntryPoints lists the request entry points of the Symfony container: controllers, event
// listeners and subscribers (but not of console events), and Messenger handlers. It returns nil
// outside Symfony, where reachability keeps starting from application code.
func (a *Auditor) requestEntryPoints() []EntryPoint {
	if a.Symfony == nil || a.Symfony.Framework != FrameworkSymfony || a.Symfony.Container == nil {
		return nil
	}

	var entries []EntryPoint
	for _, def := range a.Symfony.Container.Definitions {
		class := normalizeClassName(def.Class)
		if class == "" || def.IsExcluded() {
			continue
		}
		if def.HasTag(entryTagController) {
			entries = append(entries, EntryPoint{Class: class, Via: "controller"})
		}
		entries = append(entries, listenerEntryPoints(class, def)...)
		entries = append(entries, subscriberEntryPoints(class, def)...)
		for _, params := range def.TagParameters("messenger.message_handler") {
			method, _ := params["method"].(string)
			if method == "" {
				method = "__invoke"
			}
			entries = append(entries, EntryPoint{Class: class, Methods: []string{method}, Via: "messenger.message_handler"})
		}
	}

	// The container map has no order: sort so that the entry point a finding is reported reached
	// from does not change between runs
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].Class != entries[j].Class {
			return entries[i].Class < entries[j].Class
		}
		return entries[i].Via < entries[j].Via
	})
	return entries
}

// listenerEntryPoints returns the methods of a kernel.event_listener service, one per event.
func listenerEntryPoints(class string, def symbol.SymfonyService) []EntryPoint {
	var entries []EntryPoint
	for _, params := range def.TagParameters("kernel.event_listener") {
		event, _ := params["event"].(string)
		if event == "" {
			// A map written by an older bundle: the event and the method are unknown
			entries = append(entries, EntryPoint{Class: class, Via: "kernel.event_listener"})
			continue
		}
		if isConsoleEvent(event) {
			continue
		}
		methods := []string{"__invoke"}
		if method, _ := params["method"].(string); method != "" {
			methods = []string{method}
		} else {
			// RegisterListenersPass: on + the camelized event name, or __invoke when it does not exist
			methods = append(methods, defaultListenerMethod(event))
		}
		entries = append(entries, EntryPoint{Class: class, Methods: methods, Via: event})
	}
	return entries
}

// subscriberEntryPoints returns the methods of a kernel.event_subscriber service, one entry per
// event, or the whole class when the map does not list its events.
func subscriberEntryPoints(class string, def symbol.SymfonyService) []EntryPoint {
	var entries []EntryPoint
	for _, params := range def.TagParameters("kernel.event_subscriber") {
		events, _ := params["events"].(map[string]any)
		if len(events) == 0 {
			// An agent map of an older bundle, or debug:container: the events are unknown
			entries = append(entries, EntryPoint{Class: class, Via: "kernel.event_subscriber"})
			continue
		}
		names := make([]string, 0, len(events))
		for event := range events {
			names = append(names, event)
		}
		sort.Strings(names)
		for _, event := range names {
			if isConsoleEvent(event) {
				continue
			}
			list, _ := events[event].([]any)
			var methods []string
			for _, m := range list {
				if method, ok := m.(string); ok && method != "" {
					methods = append(methods, method)
				}
			}
			if len(methods) > 0 {
				entries = append(entries, EntryPoint{Class: class, Methods: methods, Via: event})
			}
		}
	}
	return entries
}

// isConsoleEvent tells whether an event is only dispatched by the console application, by its name
// (console.command...) or by its class.
func isConsoleEvent(event string) bool {
	return strings.HasPrefix(event, "console.") ||
		strings.HasPrefix(normalizeClassName(event), `Symfony\Component\Console\Event\`)
}

// defaultListenerMethod is the method RegisterListenersPass calls on a listener tagged without one:
// kernel.request gives onKernelRequest.
func defaultListenerMethod(event string) string {
	var b strings.Builder
	b.WriteString("on")
	upper := true
	for _, r := range event {
		if r == '.' || r == '_' {
			upper = true
			continue
		}
		if upper {
			r = unicode.ToUpper(r)
			upper = false
		}
		b.WriteRune(r)
	}
	return b.String()
}

// entryPointLabel names an entry point method for the reached_from field.
func entryPointLabel(class, method, via string) string {
	return class + "::" + method + " (" + via + ")"
}

// rootNodes expands the entry points into call graph nodes, each with the label of its entry point.
// An entry point on any method of its class starts from every method of the class the analysis
// saw: those it declares and those that call something.
func (a *Auditor) rootNodes(entries []EntryPoint, graph map[string]map[string]bool) []rootNode {
	methodsByClass := make(map[string][]string)
	for caller := range graph {
		if class, method, found := strings.Cut(caller, "::"); found {
			methodsByClass[class] = append(methodsByClass[class], method)
		}
	}
	for class, methods := range a.declaredMethods {
		for method := range methods {
			methodsByClass[class] = append(methodsByClass[class], method)
		}
	}

	var roots []rootNode
	for _, e := range entries {
		methods := e.Methods
		if len(methods) == 0 {
			methods = a.classMethods(e.Class, methodsByClass)
		}
		for _, method := range methods {
			roots = append(roots, rootNode{node: e.Class + "::" + method, from: entryPointLabel(e.Class, method, e.Via)})
		}
	}
	return roots
}

// classMethods returns the methods of a class and the ones it inherits (an action declared on a
// base controller), sorted. The walk resolves an inherited method to the ancestor declaring it.
func (a *Auditor) classMethods(class string, methodsByClass map[string][]string) []string {
	seen := make(map[string]bool)
	var methods []string
	visited := make(map[string]bool)
	for c := class; c != "" && !visited[c]; c = a.classParents[c] {
		visited[c] = true
		for _, m := range methodsByClass[c] {
			if !seen[m] {
				seen[m] = true
				methods = append(methods, m)
			}
		}
	}
	sort.Strings(methods)
	return methods
}

type rootNode struct {
	node string
	from string
}

// applicationRoots are the roots without a list of entry points: every method of application code
// that calls something.
func applicationRoots(graph map[string]map[string]bool, projectClasses map[string]bool) []rootNode {
	var roots []rootNode
	for caller := range graph {
		class, _, found := strings.Cut(caller, "::")
		if found && projectClasses[class] {
			roots = append(roots, rootNode{node: caller})
		}
	}
	sort.Slice(roots, func(i, j int) bool { return roots[i].node < roots[j].node })
	return roots
}

// markReachable promotes the findings reachable from the roots to HIGH and records the entry point
// they were reached from. It never ranks a finding down: the others keep their level, since calls
// the analysis cannot follow (event dispatch, __call, closures, service locators) still run.
func markReachable(results []symbol.AuditStatus, reached map[string]string) {
	for i := range results {
		for j := range results[i].Findings {
			finding := &results[i].Findings[j]
			if finding.ContextClass == "" || finding.ContextMethod == "" {
				continue
			}
			class := normalizeClassName(finding.ContextClass)
			for _, method := range append([]string{finding.ContextMethod}, finding.AlsoMethods...) {
				if from, ok := reached[class+"::"+method]; ok {
					finding.Reachability = "HIGH"
					finding.ReachedFrom = from
					break
				}
			}
		}
	}
}
