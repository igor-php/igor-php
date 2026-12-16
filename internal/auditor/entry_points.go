package auditor

import (
	"slices"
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
	// Except are the methods left out when Methods is empty: a Twig extension's getFilters() only
	// runs when the environment is built.
	Except []string
	// PublicOnly keeps, when Methods is empty, only the public methods that do not configure the
	// class: a template calls a Twig callable, never a private helper or EscaperRuntime::setEscaper().
	PublicOnly bool
	// Via is what calls the entry point: the event, or the tag.
	Via string
	// Context is where the entry point runs: ContextRequest, ContextMessenger or ContextQueue, or
	// empty when its events are unknown (a map written by an older bundle).
	Context string
}

// The contexts an entry point runs in. A finding reached from both is reported in the request one.
const (
	// ContextRequest is the HTTP request served by the worker.
	ContextRequest = "request"
	// ContextMessenger is the message consumed by a Messenger worker (messenger:consume).
	ContextMessenger = "messenger"
	// ContextQueue is the job consumed by a Laravel queue worker (queue:work).
	ContextQueue = "queue"
)

// messengerEventPrefix starts the events the Messenger worker dispatches (WorkerStartedEvent...).
const messengerEventPrefix = `Symfony\Component\Messenger\Event\`

// eventContext tells whether an event is dispatched by the Messenger worker or during a request.
func eventContext(event string) string {
	if strings.HasPrefix(normalizeClassName(event), messengerEventPrefix) {
		return ContextMessenger
	}
	return ContextRequest
}

// entryTagController marks the controllers registered as services (AbstractController, #[AsController]).
const entryTagController = "controller.service_arguments"

// requestEntryPoints lists the request entry points of the framework map. On Symfony: controllers,
// event listeners and subscribers (but not of console events), Messenger handlers and the other
// tagged services. On Laravel: the controllers, middlewares, event listeners and queued jobs
// igor:dump tags. It returns nil without a framework map, where reachability keeps starting from
// application code.
func (a *Auditor) requestEntryPoints() []EntryPoint {
	if a.Symfony == nil || a.Symfony.Container == nil {
		return nil
	}
	if a.Symfony.Framework != FrameworkSymfony && a.Symfony.Framework != FrameworkLaravel {
		return nil
	}
	laravel := a.Symfony.Framework == FrameworkLaravel

	var entries []EntryPoint
	for id, def := range a.Symfony.Container.Definitions {
		class := normalizeClassName(def.Class)
		if class == "" || def.IsExcluded() || OutOfRequestCategory(id, def) != "" || isDevOnlyClass(class) {
			continue
		}
		if laravel {
			entries = append(entries, laravelEntryPoints(class, def)...)
			continue
		}
		if def.HasTag(entryTagController) {
			entries = append(entries, EntryPoint{Class: class, Via: "controller", Context: ContextRequest})
		}
		entries = append(entries, taggedEntryPoints(class, def)...)
		entries = append(entries, listenerEntryPoints(class, def)...)
		entries = append(entries, subscriberEntryPoints(class, def)...)
		for _, params := range def.TagParameters("messenger.message_handler") {
			method, _ := params["method"].(string)
			if method == "" {
				method = "__invoke"
			}
			entries = append(entries, EntryPoint{Class: class, Methods: []string{method}, Via: "messenger.message_handler", Context: ContextMessenger})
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

// The interfaces of the request entry points that are not tagged, as IgorDiscoveryPass exports them.
const (
	authenticatorInterface = `Symfony\Component\Security\Http\Authenticator\AuthenticatorInterface`
	voterInterface         = `Symfony\Component\Security\Core\Authorization\Voter\VoterInterface`
	middlewareInterface    = `Symfony\Component\Messenger\Middleware\MiddlewareInterface`
)

// authenticatorMethods are the methods the firewall calls on an authenticator for each request,
// and start() of an authentication entry point.
var authenticatorMethods = []string{"supports", "authenticate", "createToken", "onAuthenticationSuccess", "onAuthenticationFailure", "start"}

// voterMethods are the methods the access decision manager calls on a voter, and those Voter::vote()
// calls on the subclass, which the walk cannot follow down from the base class.
var voterMethods = []string{"vote", "supports", "voteOnAttribute", "supportsAttribute", "supportsType"}

// twigRegistrationMethods are the methods of a Twig extension that only run when the environment
// is built, once per worker.
var twigRegistrationMethods = []string{"getFilters", "getFunctions", "getTests", "getTokenParsers", "getNodeVisitors", "getOperators", "getExpressionParsers"}

// twigConfigurationMethods are the public methods of Twig's own runtimes that configure them when
// the environment is built, rather than serve a template. A name is not enough: FormRenderer's
// setTheme() is what {% form_theme %} compiles to.
var twigConfigurationMethods = map[string][]string{
	`Twig\Runtime\EscaperRuntime`: {"setEscaper", "setSafeClasses", "addSafeClass"},
}

// isConfigurationMethod tells whether a public method of a Twig extension or runtime configures
// it rather than serving a template: the constructor, getTranslationNodeVisitor(), and Twig's own
// configuration methods. Such methods are not entry points; a finding in them keeps its level.
func isConfigurationMethod(class, method string) bool {
	return method == "__construct" || strings.HasSuffix(method, "NodeVisitor") || slices.Contains(twigConfigurationMethods[class], method)
}

// taggedEntryPoints returns the security, Twig and Messenger middleware entry points of a service:
// authenticators and voters run during the firewall, Twig runtimes and extension callables while
// a template renders, middlewares on each message.
func taggedEntryPoints(class string, def symbol.SymfonyService) []EntryPoint {
	var entries []EntryPoint
	if def.ImplementsInterface(authenticatorInterface) {
		entries = append(entries, EntryPoint{Class: class, Methods: authenticatorMethods, Via: "security.authenticator", Context: ContextRequest})
	}
	if def.HasTag("security.voter") || def.ImplementsInterface(voterInterface) {
		entries = append(entries, EntryPoint{Class: class, Methods: voterMethods, Via: "security.voter", Context: ContextRequest})
	}
	if def.HasTag("twig.runtime") {
		entries = append(entries, EntryPoint{Class: class, Except: twigRegistrationMethods, PublicOnly: true, Via: "twig.runtime", Context: ContextRequest})
	}
	if def.HasTag("twig.extension") {
		entries = append(entries, EntryPoint{Class: class, Except: twigRegistrationMethods, PublicOnly: true, Via: "twig.extension", Context: ContextRequest})
	}
	// A middleware runs on every dispatch: during the request that dispatches the message, and in
	// the worker that consumes it
	if def.ImplementsInterface(middlewareInterface) {
		entries = append(entries, EntryPoint{Class: class, Methods: []string{"handle"}, Via: "messenger.middleware", Context: ContextRequest})
	}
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
		if !isEntryEvent(event) {
			continue
		}
		methods := []string{"__invoke"}
		if method, _ := params["method"].(string); method != "" {
			methods = []string{method}
		} else {
			// RegisterListenersPass: on + the camelized event name, or __invoke when it does not exist
			methods = append(methods, defaultListenerMethod(event))
		}
		entries = append(entries, EntryPoint{Class: class, Methods: methods, Via: event, Context: eventContext(event)})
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
			if !isEntryEvent(event) {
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
				entries = append(entries, EntryPoint{Class: class, Methods: methods, Via: event, Context: eventContext(event)})
			}
		}
	}
	return entries
}

// isEntryEvent tells whether the listeners of an event run for every request or message. It
// leaves out the console events (console.command...), the debug events only the dev container
// dispatches (debug.security.authorization.vote), and the Messenger events dispatched once per
// worker run (WorkerStartedEvent, WorkerStoppedEvent): a listener setting its state there sets it
// once, not per message.
func isEntryEvent(event string) bool {
	class := normalizeClassName(event)
	switch {
	case strings.HasPrefix(event, "console."), strings.HasPrefix(class, `Symfony\Component\Console\Event\`):
		return false
	case strings.HasPrefix(event, "debug."):
		return false
	case class == messengerEventPrefix+"WorkerStartedEvent", class == messengerEventPrefix+"WorkerStoppedEvent":
		return false
	}
	return true
}

// devOnlyVendors are the vendors whose profiler, Traceable* and dev server classes isDevOnlyClass
// recognizes by name. Application code is never matched by name: an App\...\ProfilerController
// may well serve production requests.
var devOnlyVendors = []string{`Symfony\`, `Doctrine\`, `Twig\`, `ApiPlatform\`}

// devOnlyClasses are framework classes only the dev tools use: dump() in templates, and the SQL
// formatting of the Doctrine profiler panel.
var devOnlyClasses = []string{
	`Symfony\Bridge\Twig\Extension\DumpExtension`,
	`Doctrine\Bundle\DoctrineBundle\Twig\DoctrineExtension`,
}

// isDevOnlyClass tells whether a framework class only runs in the dev container: the profiler and
// its controllers, the Traceable* debug wrappers, the debug and web profiler bundles, and the asset
// dev server. Their request listeners must not promote what they call.
func isDevOnlyClass(class string) bool {
	if strings.HasPrefix(class, `Symfony\Bundle\WebProfilerBundle\`) || strings.HasPrefix(class, `Symfony\Bundle\DebugBundle\`) || slices.Contains(devOnlyClasses, class) {
		return true
	}
	vendor := false
	for _, prefix := range devOnlyVendors {
		vendor = vendor || strings.HasPrefix(class, prefix)
	}
	short := shortClass(class)
	return vendor && (strings.HasPrefix(short, "Traceable") ||
		strings.Contains(short, "Profiler") ||
		strings.Contains(short, "DevServer"))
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
func (a *Auditor) rootNodes(entries []EntryPoint, graph map[string]map[string]bool, nonPublic map[string]map[string]bool) []rootNode {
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
			methods = without(a.classMethods(e.Class, methodsByClass), e.Except)
			if e.PublicOnly {
				methods = slices.DeleteFunc(methods, func(m string) bool { return nonPublic[e.Class][m] || isConfigurationMethod(e.Class, m) })
			}
		}
		for _, method := range methods {
			roots = append(roots, rootNode{node: e.Class + "::" + method, from: entryPointLabel(e.Class, method, e.Via), context: e.Context})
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

// without returns the methods that are not in except.
func without(methods, except []string) []string {
	if len(except) == 0 {
		return methods
	}
	kept := methods[:0:0]
	for _, m := range methods {
		if !slices.Contains(except, m) {
			kept = append(kept, m)
		}
	}
	return kept
}

// nonPublicMethods returns the private and protected methods of the classes whose public methods
// are entry points, and of their parents, by class. It parses their files: call it unlocked.
func (a *Auditor) nonPublicMethods(entries []EntryPoint) map[string]map[string]bool {
	nonPublic := make(map[string]map[string]bool)
	for _, e := range entries {
		if !e.PublicOnly || nonPublic[e.Class] != nil {
			continue
		}
		methods := make(map[string]bool)
		visited := make(map[string]bool)
		// The nearest declaration wins: a child overriding a protected method as public calls it public
		declared := make(map[string]bool)
		for c := e.Class; c != "" && !visited[c]; {
			visited[c] = true
			decl, ok := a.classDeclaration(c)
			if !ok {
				break
			}
			for m := range decl.methods {
				if !declared[m] {
					declared[m] = true
					methods[m] = decl.nonPublic[m]
				}
			}
			c = normalizeClassName(decl.parent)
		}
		nonPublic[e.Class] = methods
	}
	return nonPublic
}

// decoratedClasses maps the class of each decorator to the classes of the services it decorates:
// its $this->inner->handle() is typed with the interface, which resolves to the decorator itself.
func (a *Auditor) decoratedClasses() map[string][]string {
	decorated := make(map[string][]string)
	if a.Symfony == nil || a.Symfony.Container == nil {
		return decorated
	}
	defs := a.Symfony.Container.Definitions
	for _, def := range defs {
		if def.Decorates == "" || def.Class == "" {
			continue
		}
		innerClass := def.DecoratesClass
		if inner, ok := defs[def.Decorates]; ok && inner.Class != "" {
			innerClass = inner.Class
		}
		if innerClass == "" {
			continue
		}
		class, innerClass := normalizeClassName(def.Class), normalizeClassName(innerClass)
		if class != innerClass && !slices.Contains(decorated[class], innerClass) {
			decorated[class] = append(decorated[class], innerClass)
		}
	}
	for class := range decorated {
		sort.Strings(decorated[class])
	}
	return decorated
}

type rootNode struct {
	node    string
	from    string
	context string
}

// reach is how a node was reached: from which entry point, in which context.
type reach struct {
	from    string
	context string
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
// and the context they were reached from. It never ranks a finding down: the others keep their
// level, since calls the analysis cannot follow (event dispatch, __call, closures, service
// locators) still run. A finding with several methods takes the request context first.
func markReachable(results []symbol.AuditStatus, reached map[string]reach) {
	for i := range results {
		for j := range results[i].Findings {
			finding := &results[i].Findings[j]
			if finding.ContextClass == "" || finding.ContextMethod == "" {
				continue
			}
			// Code that never runs during a request (profiler, debug wrapper, kernel boot) is
			// never promoted, whatever reaches it
			if finding.OutOfRequest != "" {
				continue
			}
			class := normalizeClassName(finding.ContextClass)
			var best *reach
			for _, method := range append([]string{finding.ContextMethod}, finding.AlsoMethods...) {
				r, ok := reached[class+"::"+method]
				if ok && (best == nil || contextRank(r.context) < contextRank(best.context)) {
					best = &r
				}
			}
			if best != nil {
				finding.Reachability = "HIGH"
				finding.ReachedFrom = best.from
				finding.ReachedContext = best.context
			}
		}
	}
}

// contextRank orders the contexts: the request first, then the workers (Messenger, Laravel queue), then unknown (entry points
// whose events are unknown, or application code without entry points).
func contextRank(context string) int {
	switch context {
	case ContextRequest:
		return 0
	case ContextMessenger, ContextQueue:
		return 1
	}
	return 2
}
