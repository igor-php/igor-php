package auditor

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/igor-php/igor-php/internal/config"
	"github.com/igor-php/igor-php/pkg/symbol"
)

// entryPointContainer is an agent map with the request entry points of the reachability fixtures
// and a console command, in the format IgorDiscoveryPass exports.
const entryPointContainer = `{"definitions": {
	"router": {"class": "Vendor\\Routing\\Router", "shared": true, "tags": []},
	"router.request_context": {"class": "Vendor\\Routing\\RequestContext", "shared": true, "tags": []},
	"locale_listener": {"class": "Vendor\\Routing\\LocaleListener", "shared": true, "tags": [
		{"name": "kernel.event_subscriber", "parameters": {"events": {"kernel.request": ["onKernelRequest"], "kernel.finish_request": ["onKernelFinishRequest"]}}}]},
	"tracker": {"class": "Vendor\\Routing\\Tracker", "shared": true, "tags": []},
	"App\\Controller\\PageController": {"class": "App\\Controller\\PageController", "shared": true, "tags": [
		{"name": "controller.service_arguments"}]},
	"App\\Command\\ConfigureRouterCommand": {"class": "App\\Command\\ConfigureRouterCommand", "shared": true, "tags": [
		{"name": "console.command"}]}
}, "aliases": {"Vendor\\Routing\\RequestContextAwareInterface": "router"}}`

func loadEntryPointContainer(t *testing.T, raw string) *bridgeBase {
	t.Helper()
	var container symbol.SymfonyContainer
	if err := json.Unmarshal([]byte(raw), &container); err != nil {
		t.Fatal(err)
	}
	return &bridgeBase{Framework: FrameworkSymfony, Container: &container, ClassToFile: map[string]string{}}
}

// auditEntryPointFixtures audits the entry point fixtures with the given bridge (nil: no framework)
// and returns the reachability and entry point of each finding, by Class::method.
func auditEntryPointFixtures(t *testing.T, bridge *bridgeBase) map[string][2]string {
	t.Helper()
	aud := NewAuditor(config.Config{})
	vendor := filepath.Join("..", "..", "test", "fixtures", "reachability_entry_vendor.php")
	if bridge != nil {
		// The return types of the router are read from its file, as Symfony's are from vendor/
		for _, class := range []string{"Router", "RequestContextAwareInterface", "RequestContext", "LocaleListener", "Tracker"} {
			bridge.ClassToFile[`Vendor\Routing\`+class] = vendor
		}
		aud.UseFramework(bridge)
	}
	var results []symbol.AuditStatus
	for _, name := range []string{"reachability_entry_app.php", "reachability_entry_vendor.php"} {
		path := filepath.Join("..", "..", "test", "fixtures", name)
		findings, err := aud.Audit(path, nil)
		if err != nil {
			t.Fatalf("audit %s: %v", name, err)
		}
		results = append(results, symbol.AuditStatus{FilePath: path, Findings: findings})
	}
	aud.recordProjectClass(`App\Controller\PageController`)
	aud.recordProjectClass(`App\Command\ConfigureRouterCommand`)
	aud.MarkReachability(results)

	got := make(map[string][2]string)
	for _, res := range results {
		for _, f := range res.Findings {
			got[f.ContextClass+"::"+f.ContextMethod] = [2]string{f.Reachability, f.ReachedFrom}
		}
	}
	return got
}

// RequestContext::setParameter() is the regression witness of #110: called by a kernel.request
// listener, it leaks to the next request (symfony/symfony#66924), while setBaseUrl() is only called
// at boot. Walking from the request entry points tells them apart; walking from any application
// code cannot.
func TestMarkReachability_FromRequestEntryPoints(t *testing.T) {
	got := auditEntryPointFixtures(t, loadEntryPointContainer(t, entryPointContainer))

	want := map[string][2]string{
		`Vendor\Routing\RequestContext::setParameter`: {"HIGH", `Vendor\Routing\LocaleListener::onKernelRequest (kernel.request)`},
		`Vendor\Routing\Tracker::track`:               {"HIGH", `App\Controller\PageController::show (controller)`},
		// Only a console command calls it: no request entry point reaches it, and it is not ranked down
		`Vendor\Routing\RequestContext::setBaseUrl`: {"", ""},
	}
	for key, w := range want {
		g, found := got[key]
		if !found {
			t.Errorf("no finding on %s (findings: %v)", key, got)
			continue
		}
		if g != w {
			t.Errorf("%s: got reachability %q from %q, want %q from %q", key, g[0], g[1], w[0], w[1])
		}
	}
}

// Without a framework map, the walk keeps starting from application code: the console command
// promotes setBaseUrl(), and nothing is ranked INFO.
func TestMarkReachability_WithoutEntryPointsStartsFromApplicationCode(t *testing.T) {
	got := auditEntryPointFixtures(t, nil)

	if g := got[`Vendor\Routing\RequestContext::setBaseUrl`]; g != [2]string{"HIGH", ""} {
		t.Errorf("setBaseUrl: got %v, want HIGH from application code", g)
	}
	if g := got[`Vendor\Routing\Tracker::track`]; g != [2]string{"HIGH", ""} {
		t.Errorf("track: got %v, want HIGH from application code", g)
	}
	for key, g := range got {
		if g[0] != "" && g[0] != "HIGH" {
			t.Errorf("%s: reachability must only promote, got %q", key, g[0])
		}
	}
}

// Reachability never ranks a finding down: a finding the walk does not reach keeps its severity
// and gets no reachability, whatever it had.
func TestMarkReachability_PromoteOnly(t *testing.T) {
	aud := NewAuditor(config.Config{})
	aud.UseFramework(loadEntryPointContainer(t, entryPointContainer))
	results := []symbol.AuditStatus{{Findings: []symbol.Finding{
		{ContextClass: `Vendor\Unreached`, ContextMethod: "boot", Severity: "ERROR"},
		{ContextClass: `Vendor\Unreached`, ContextMethod: "warm", Severity: "WARNING"},
	}}}
	aud.MarkReachability(results)
	for _, f := range results[0].Findings {
		if f.Reachability != "" || f.ReachedFrom != "" {
			t.Errorf("%s: an unreached finding must keep no reachability, got %q from %q", f.ContextMethod, f.Reachability, f.ReachedFrom)
		}
	}
	if results[0].Findings[0].Severity != "ERROR" || results[0].Findings[1].Severity != "WARNING" {
		t.Errorf("severities must not change: %+v", results[0].Findings)
	}
}

func TestRequestEntryPoints(t *testing.T) {
	const raw = `{"definitions": {
		"listener": {"class": "\\App\\Listener", "tags": [
			{"name": "kernel.event_listener", "parameters": {"event": "kernel.request", "method": "onRequest"}},
			{"name": "kernel.event_listener", "parameters": {"event": "kernel.response"}},
			{"name": "kernel.event_listener", "parameters": {"event": "console.command", "method": "onCommand"}},
			{"name": "kernel.event_listener", "parameters": {"event": "Symfony\\Component\\Console\\Event\\ConsoleErrorEvent", "method": "onError"}}]},
		"subscriber": {"class": "App\\Subscriber", "tags": [
			{"name": "kernel.event_subscriber", "parameters": {"events": {"kernel.exception": ["onException", "logException"], "console.terminate": ["onTerminate"]}}}]},
		"old_subscriber": {"class": "App\\OldSubscriber", "tags": [{"name": "kernel.event_subscriber"}]},
		"old_listener": {"class": "App\\OldListener", "tags": [{"name": "kernel.event_listener"}]},
		"handler": {"class": "App\\Handler", "tags": [{"name": "messenger.message_handler"}]},
		"named_handler": {"class": "App\\NamedHandler", "tags": [{"name": "messenger.message_handler", "parameters": {"method": "handle"}}]},
		"debug_container_controller": {"class": "App\\Controller", "tags": {"controller.service_arguments": [{}]}},
		"excluded": {"class": "App\\Excluded", "tags": [{"name": "controller.service_arguments"}, {"name": "container.excluded"}]},
		"command": {"class": "App\\Command", "tags": [{"name": "console.command"}]},
		"app_profiler": {"class": "App\\Controller\\ProfilerController", "tags": [{"name": "controller.service_arguments"}]},
		"profiler_controller": {"class": "Doctrine\\Bundle\\DoctrineBundle\\Controller\\ProfilerController", "tags": [{"name": "controller.service_arguments"}]},
		"collector": {"class": "App\\Collector", "tags": [{"name": "data_collector"}, {"name": "kernel.event_listener", "parameters": {"event": "kernel.response"}}]},
		"traceable": {"class": "Symfony\\Bundle\\SecurityBundle\\Debug\\TraceableFirewallListener", "tags": [{"name": "kernel.event_subscriber"}]},
		"vote_listener": {"class": "App\\VoteListener", "tags": [{"name": "kernel.event_listener", "parameters": {"event": "debug.security.authorization.vote"}}]},
		"idle_listener": {"class": "App\\IdleListener", "tags": [
			{"name": "kernel.event_listener", "parameters": {"event": "Symfony\\Component\\Messenger\\Event\\WorkerStartedEvent", "method": "onStart"}},
			{"name": "kernel.event_listener", "parameters": {"event": "Symfony\\Component\\Messenger\\Event\\WorkerStoppedEvent", "method": "onStop"}}]},
		"worker_listener": {"class": "App\\WorkerListener", "tags": [
			{"name": "kernel.event_listener", "parameters": {"event": "Symfony\\Component\\Messenger\\Event\\WorkerRunningEvent", "method": "onWorkerRunning"}}]},
		"authenticator": {"class": "App\\Security\\LoginAuthenticator", "tags": [],
			"implements": ["Symfony\\Component\\Security\\Http\\Authenticator\\AuthenticatorInterface"]},
		"voter": {"class": "App\\Security\\PostVoter", "tags": [{"name": "security.voter"}],
			"implements": ["Symfony\\Component\\Security\\Core\\Authorization\\Voter\\VoterInterface"]},
		"untagged_voter": {"class": "App\\Security\\UntaggedVoter", "tags": [],
			"implements": ["Symfony\\Component\\Security\\Core\\Authorization\\Voter\\VoterInterface"]},
		"twig_runtime": {"class": "App\\Twig\\PriceRuntime", "tags": [{"name": "twig.runtime"}]},
		"twig_extension": {"class": "App\\Twig\\PriceExtension", "tags": [{"name": "twig.extension"}]},
		"dump_extension": {"class": "Symfony\\Bridge\\Twig\\Extension\\DumpExtension", "tags": [{"name": "twig.extension"}]},
		"middleware": {"class": "App\\Messenger\\AuditMiddleware", "tags": [],
			"implements": ["Symfony\\Component\\Messenger\\Middleware\\MiddlewareInterface"]}
	}}`
	aud := NewAuditor(config.Config{})
	bridge := loadEntryPointContainer(t, raw)
	aud.Bridge = bridge

	want := []EntryPoint{
		{Class: `App\Controller`, Via: "controller", Context: ContextRequest},
		// Application code named like a profiler is not left out: only the framework's is dev-only
		{Class: `App\Controller\ProfilerController`, Via: "controller", Context: ContextRequest},
		{Class: `App\Handler`, Methods: []string{"__invoke"}, Via: "messenger.message_handler", Context: ContextMessenger},
		{Class: `App\Listener`, Methods: []string{"onRequest"}, Via: "kernel.request", Context: ContextRequest},
		{Class: `App\Listener`, Methods: []string{"__invoke", "onKernelResponse"}, Via: "kernel.response", Context: ContextRequest},
		{Class: `App\Messenger\AuditMiddleware`, Methods: []string{"handle"}, Via: "messenger.middleware", Context: ContextRequest},
		{Class: `App\NamedHandler`, Methods: []string{"handle"}, Via: "messenger.message_handler", Context: ContextMessenger},
		{Class: `App\OldListener`, Via: "kernel.event_listener"},
		{Class: `App\OldSubscriber`, Via: "kernel.event_subscriber"},
		{Class: `App\Security\LoginAuthenticator`, Methods: authenticatorMethods, Via: "security.authenticator", Context: ContextRequest},
		{Class: `App\Security\PostVoter`, Methods: voterMethods, Via: "security.voter", Context: ContextRequest},
		{Class: `App\Security\UntaggedVoter`, Methods: voterMethods, Via: "security.voter", Context: ContextRequest},
		{Class: `App\Subscriber`, Methods: []string{"onException", "logException"}, Via: "kernel.exception", Context: ContextRequest},
		{Class: `App\Twig\PriceExtension`, Except: twigRegistrationMethods, PublicOnly: true, Via: "twig.extension", Context: ContextRequest},
		{Class: `App\Twig\PriceRuntime`, Except: twigRegistrationMethods, PublicOnly: true, Via: "twig.runtime", Context: ContextRequest},
		{Class: `App\WorkerListener`, Methods: []string{"onWorkerRunning"}, Via: `Symfony\Component\Messenger\Event\WorkerRunningEvent`, Context: ContextMessenger},
	}
	if got := aud.requestEntryPoints(); !reflect.DeepEqual(got, want) {
		t.Errorf("entry points:\n got %+v\nwant %+v", got, want)
	}

	// A Laravel map has no Symfony tags: they are not entry points there
	bridge.Framework = FrameworkLaravel
	if got := aud.requestEntryPoints(); got != nil {
		t.Errorf("no Symfony entry points on Laravel, got %+v", got)
	}

	// Plain projects keep the walk from application code
	bridge.Framework = ""
	if got := aud.requestEntryPoints(); got != nil {
		t.Errorf("no entry points without a framework, got %+v", got)
	}
}

// laravelEntryPointContainer is a map written by igor:dump with the entry points of
// reachability_entry_laravel.php: the classes it tags igor.entrypoint, and the boot-time provider.
const laravelEntryPointContainer = `{"definitions": {
	"App\\Support\\Metrics": {"class": "App\\Support\\Metrics", "shared": true, "tags": []},
	"middleware.App\\Http\\Middleware\\CountRequests": {"class": "App\\Http\\Middleware\\CountRequests", "shared": false, "tags": [
		{"name": "igor.entrypoint", "parameters": {"kind": "middleware"}}]},
	"listener.App\\Listeners\\CountLogins": {"class": "App\\Listeners\\CountLogins", "shared": false, "tags": [
		{"name": "igor.entrypoint", "parameters": {"kind": "listener", "event": "Illuminate\\Auth\\Events\\Login", "method": "handle", "queued": false}}]},
	"listener.App\\Listeners\\SendWelcomeMail": {"class": "App\\Listeners\\SendWelcomeMail", "shared": false, "tags": [
		{"name": "igor.entrypoint", "parameters": {"kind": "listener", "event": "Illuminate\\Auth\\Events\\Registered", "method": "handle", "queued": true}}]},
	"listener.App\\Listeners\\LogMigrations": {"class": "App\\Listeners\\LogMigrations", "shared": false, "tags": [
		{"name": "igor.entrypoint", "parameters": {"kind": "listener", "event": "Illuminate\\Database\\Events\\MigrationsEnded", "method": "handle", "queued": false}}]},
	"job.App\\Jobs\\ProcessPodcast": {"class": "App\\Jobs\\ProcessPodcast", "shared": false, "tags": [
		{"name": "igor.entrypoint", "parameters": {"kind": "job", "method": "handle"}}]},
	"App\\Providers\\AppServiceProvider": {"class": "App\\Providers\\AppServiceProvider", "shared": true, "tags": []}
}, "aliases": {}}`

func TestLaravelEntryPoints(t *testing.T) {
	const raw = `{"definitions": {
		"controller.App\\Http\\Controllers\\OldController": {"class": "App\\Http\\Controllers\\OldController", "tags": [{"name": "igor.entrypoint"}]},
		"controller.App\\Http\\Controllers\\PageController": {"class": "App\\Http\\Controllers\\PageController", "tags": [
			{"name": "igor.entrypoint", "parameters": {"kind": "controller"}}]},
		"App\\Http\\Middleware\\Tenant": {"class": "App\\Http\\Middleware\\Tenant", "shared": true, "tags": [
			{"name": "igor.entrypoint", "parameters": {"kind": "middleware"}}]},
		"listener.App\\Listeners\\AuditListener": {"class": "App\\Listeners\\AuditListener", "tags": [
			{"name": "igor.entrypoint", "parameters": {"kind": "listener", "event": "Illuminate\\Auth\\Events\\Login", "method": "onLogin", "queued": false}},
			{"name": "igor.entrypoint", "parameters": {"kind": "listener", "event": "eloquent.created: App\\Models\\User", "method": "handle", "queued": false}},
			{"name": "igor.entrypoint", "parameters": {"kind": "listener", "event": "Illuminate\\Queue\\Events\\JobProcessing", "method": "onJob", "queued": false}},
			{"name": "igor.entrypoint", "parameters": {"kind": "listener", "event": "Illuminate\\Queue\\Events\\JobQueued", "method": "onQueued", "queued": false}},
			{"name": "igor.entrypoint", "parameters": {"kind": "listener", "event": "Illuminate\\Console\\Events\\CommandStarting", "method": "onCommand", "queued": false}},
			{"name": "igor.entrypoint", "parameters": {"kind": "listener", "event": "Illuminate\\Database\\Events\\MigrationsEnded", "method": "onMigrated", "queued": false}},
			{"name": "igor.entrypoint", "parameters": {"kind": "listener", "event": "Laravel\\Octane\\Events\\WorkerStarting", "method": "onStart", "queued": false}}]},
		"listener.App\\Listeners\\SendWelcomeMail": {"class": "App\\Listeners\\SendWelcomeMail", "tags": [
			{"name": "igor.entrypoint", "parameters": {"kind": "listener", "event": "Illuminate\\Auth\\Events\\Registered", "method": "handle", "queued": true}},
			{"name": "igor.entrypoint", "parameters": {"kind": "listener", "event": "Illuminate\\Database\\Events\\MigrationsEnded", "method": "onMigrated", "queued": true}}]},
		"job.App\\Jobs\\ProcessPodcast": {"class": "App\\Jobs\\ProcessPodcast", "tags": [
			{"name": "igor.entrypoint", "parameters": {"kind": "job", "method": "__invoke"}}]},
		"App\\Services\\Clock": {"class": "App\\Services\\Clock", "shared": true, "tags": []},
		"command": {"class": "App\\Console\\Command", "tags": [{"name": "console.command"}, {"name": "igor.entrypoint"}]}
	}}`
	aud := NewAuditor(config.Config{})
	bridge := loadEntryPointContainer(t, raw)
	aud.Bridge = bridge
	bridge.Framework = FrameworkLaravel

	want := []EntryPoint{
		{Class: `App\Http\Controllers\OldController`, Via: "controller", Context: ContextRequest},
		{Class: `App\Http\Controllers\PageController`, Via: "controller", Context: ContextRequest},
		{Class: `App\Http\Middleware\Tenant`, Methods: middlewareMethods, Via: "middleware", Context: ContextRequest},
		{Class: `App\Jobs\ProcessPodcast`, Methods: []string{"__invoke"}, Via: "queue job", Context: ContextQueue},
		{Class: `App\Listeners\AuditListener`, Methods: []string{"onLogin"}, Via: `Illuminate\Auth\Events\Login`, Context: ContextRequest},
		{Class: `App\Listeners\AuditListener`, Methods: []string{"onJob"}, Via: `Illuminate\Queue\Events\JobProcessing`, Context: ContextQueue},
		{Class: `App\Listeners\AuditListener`, Methods: []string{"onQueued"}, Via: `Illuminate\Queue\Events\JobQueued`, Context: ContextRequest},
		{Class: `App\Listeners\AuditListener`, Methods: []string{"handle"}, Via: `eloquent.created: App\Models\User`, Context: ContextRequest},
		{Class: `App\Listeners\SendWelcomeMail`, Methods: []string{"handle"}, Via: `Illuminate\Auth\Events\Registered`, Context: ContextQueue},
		// Queued from an Artisan event, it still runs in the queue worker
		{Class: `App\Listeners\SendWelcomeMail`, Methods: []string{"onMigrated"}, Via: `Illuminate\Database\Events\MigrationsEnded`, Context: ContextQueue},
	}
	if got := aud.requestEntryPoints(); !reflect.DeepEqual(got, want) {
		t.Errorf("entry points:\n got %+v\nwant %+v", got, want)
	}
}

// On Laravel the walk starts from the middlewares, listeners and queued jobs igor:dump tags: what
// they call is promoted, in the request or the queue context, while what only the service provider
// calls at boot, or a listener of an Artisan event, is not.
func TestMarkReachability_FromLaravelEntryPoints(t *testing.T) {
	bridge := loadEntryPointContainer(t, laravelEntryPointContainer)
	bridge.Framework = FrameworkLaravel
	aud := NewAuditor(config.Config{})
	aud.UseFramework(bridge)
	path := filepath.Join("..", "..", "test", "fixtures", "reachability_entry_laravel.php")
	findings, err := aud.Audit(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	results := []symbol.AuditStatus{{FilePath: path, Findings: findings}}
	aud.MarkReachability(results)

	got := make(map[string][3]string)
	for _, f := range results[0].Findings {
		got[f.ContextClass+"::"+f.ContextMethod] = [3]string{f.Reachability, f.ReachedFrom, f.ReachedContext}
	}
	want := map[string][3]string{
		`App\Support\Metrics::countRequest`: {"HIGH", `App\Http\Middleware\CountRequests::handle (middleware)`, ContextRequest},
		`App\Support\Metrics::countLogin`:   {"HIGH", `App\Listeners\CountLogins::handle (Illuminate\Auth\Events\Login)`, ContextRequest},
		`App\Support\Metrics::countMail`:    {"HIGH", `App\Listeners\SendWelcomeMail::handle (Illuminate\Auth\Events\Registered)`, ContextQueue},
		`App\Support\Metrics::countJob`:     {"HIGH", `App\Jobs\ProcessPodcast::handle (queue job)`, ContextQueue},
		// Only an Artisan event listener and the provider's boot() call them: not promoted, and
		// not ranked down either
		`App\Support\Metrics::countMigration`: {"", "", ""},
		`App\Support\Metrics::tag`:            {"", "", ""},
	}
	for method, w := range want {
		if g, ok := got[method]; !ok || g != w {
			t.Errorf("%s: got %v (reported: %v), want %v", method, g, ok, w)
		}
	}
}

func TestDefaultListenerMethod(t *testing.T) {
	for event, want := range map[string]string{
		"kernel.request":          "onKernelRequest",
		"kernel.finish_request":   "onKernelFinishRequest",
		"security.authentication": "onSecurityAuthentication",
	} {
		if got := defaultListenerMethod(event); got != want {
			t.Errorf("defaultListenerMethod(%q) = %q, want %q", event, got, want)
		}
	}
}

// A controller whose action is declared on its base class: the inherited action is an entry point
// too, reported on the tagged controller.
func TestMarkReachability_InheritedControllerAction(t *testing.T) {
	aud := NewAuditor(config.Config{})
	aud.UseFramework(loadEntryPointContainer(t, `{"definitions": {
		"App\\Controller\\PageController": {"class": "App\\Controller\\PageController", "tags": [{"name": "controller.service_arguments"}]}}}`))
	aud.RecordClassParent(`App\Controller\PageController`, `App\Controller\BaseController`)
	aud.RecordMethodDeclared(`App\Controller\BaseController`, "index")
	aud.RecordMethodCall(`App\Controller\BaseController`, "index", `Vendor\Tracker`, "track")

	results := []symbol.AuditStatus{{Findings: []symbol.Finding{{ContextClass: `Vendor\Tracker`, ContextMethod: "track"}}}}
	aud.MarkReachability(results)
	f := results[0].Findings[0]
	if f.Reachability != "HIGH" || f.ReachedFrom != `App\Controller\PageController::index (controller)` {
		t.Errorf("got %q from %q, want HIGH from the inherited action", f.Reachability, f.ReachedFrom)
	}
}

// A finding reached both from a Messenger handler and from a controller is reported in the request
// context, whichever entry point sorts first; one only a handler reaches is in the Messenger one.
func TestMarkReachability_RequestContextWins(t *testing.T) {
	aud := NewAuditor(config.Config{})
	aud.UseFramework(loadEntryPointContainer(t, `{"definitions": {
		"App\\AHandler": {"class": "App\\AHandler", "tags": [{"name": "messenger.message_handler"}]},
		"App\\ZController": {"class": "App\\ZController", "tags": [{"name": "controller.service_arguments"}]}}}`))
	aud.RecordMethodDeclared(`App\AHandler`, "__invoke")
	aud.RecordMethodCall(`App\AHandler`, "__invoke", `Vendor\Shared`, "mutate")
	aud.RecordMethodCall(`App\AHandler`, "__invoke", `Vendor\Worker`, "mutate")
	aud.RecordMethodDeclared(`App\ZController`, "show")
	aud.RecordMethodCall(`App\ZController`, "show", `Vendor\Shared`, "mutate")

	results := []symbol.AuditStatus{{Findings: []symbol.Finding{
		{ContextClass: `Vendor\Shared`, ContextMethod: "mutate"},
		{ContextClass: `Vendor\Worker`, ContextMethod: "mutate"},
	}}}
	aud.MarkReachability(results)

	want := [][3]string{
		{"HIGH", `App\ZController::show (controller)`, ContextRequest},
		{"HIGH", `App\AHandler::__invoke (messenger.message_handler)`, ContextMessenger},
	}
	for i, f := range results[0].Findings {
		if got := [3]string{f.Reachability, f.ReachedFrom, f.ReachedContext}; got != want[i] {
			t.Errorf("%s: got %v, want %v", f.ContextClass, got, want[i])
		}
	}
}

// A subscriber whose events an older bundle did not export has no known context: it is walked
// after the request and Messenger entry points, and its findings get no context.
func TestMarkReachability_UnknownContextComesLast(t *testing.T) {
	aud := NewAuditor(config.Config{})
	aud.UseFramework(loadEntryPointContainer(t, `{"definitions": {
		"App\\AOldSubscriber": {"class": "App\\AOldSubscriber", "tags": [{"name": "kernel.event_subscriber"}]},
		"App\\ZHandler": {"class": "App\\ZHandler", "tags": [{"name": "messenger.message_handler"}]}}}`))
	aud.RecordMethodDeclared(`App\AOldSubscriber`, "onWorkerRunning")
	aud.RecordMethodCall(`App\AOldSubscriber`, "onWorkerRunning", `Vendor\Shared`, "mutate")
	aud.RecordMethodCall(`App\AOldSubscriber`, "onWorkerRunning", `Vendor\Other`, "mutate")
	aud.RecordMethodDeclared(`App\ZHandler`, "__invoke")
	aud.RecordMethodCall(`App\ZHandler`, "__invoke", `Vendor\Shared`, "mutate")

	results := []symbol.AuditStatus{{Findings: []symbol.Finding{
		{ContextClass: `Vendor\Shared`, ContextMethod: "mutate"},
		{ContextClass: `Vendor\Other`, ContextMethod: "mutate"},
	}}}
	aud.MarkReachability(results)

	want := [][3]string{
		{"HIGH", `App\ZHandler::__invoke (messenger.message_handler)`, ContextMessenger},
		{"HIGH", `App\AOldSubscriber::onWorkerRunning (kernel.event_subscriber)`, ""},
	}
	for i, f := range results[0].Findings {
		if got := [3]string{f.Reachability, f.ReachedFrom, f.ReachedContext}; got != want[i] {
			t.Errorf("%s: got %v, want %v", f.ContextClass, got, want[i])
		}
	}
}

// A finding in code that never runs during a request (a profiler, a debug wrapper) is never
// promoted, even when an entry point reaches it.
func TestMarkReachability_NeverPromotesOutOfRequest(t *testing.T) {
	aud := NewAuditor(config.Config{})
	aud.UseFramework(loadEntryPointContainer(t, `{"definitions": {
		"App\\Controller": {"class": "App\\Controller", "tags": [{"name": "controller.service_arguments"}]}}}`))
	aud.RecordMethodDeclared(`App\Controller`, "show")
	aud.RecordMethodCall(`App\Controller`, "show", `Vendor\Collector`, "collect")

	results := []symbol.AuditStatus{{Findings: []symbol.Finding{{ContextClass: `Vendor\Collector`, ContextMethod: "collect", OutOfRequest: "profiler"}}}}
	aud.MarkReachability(results)
	if f := results[0].Findings[0]; f.Reachability != "" || f.ReachedFrom != "" {
		t.Errorf("an out-of-request finding must not be promoted, got %q from %q", f.Reachability, f.ReachedFrom)
	}
}

// Voters, Twig extensions and decorated services are reached during a request too: the walk
// starts from the voter's voteOnAttribute() (Voter::vote() cannot dispatch down to it), from the
// extension's callables but not getFilters(), and goes through a decorator to the service behind it.
func TestMarkReachability_SecurityTwigAndDecorators(t *testing.T) {
	const raw = `{"definitions": {
		"counter": {"class": "Vendor\\State\\Counter", "shared": true, "tags": []},
		"registry": {"class": "Vendor\\State\\FilterRegistry", "shared": true, "tags": []},
		"voter": {"class": "App\\Security\\PostVoter", "shared": true, "tags": [{"name": "security.voter"}],
			"implements": ["Symfony\\Component\\Security\\Core\\Authorization\\Voter\\VoterInterface"]},
		"twig_ext": {"class": "App\\Twig\\PriceExtension", "shared": true, "tags": [{"name": "twig.extension"}]},
		"mailer": {"class": "App\\Mailer\\LoggingMailer", "shared": true, "decorates": "mailer.inner", "decorates_class": "Vendor\\Mailer\\Mailer",
			"tags": [{"name": "container.decorator", "parameters": {"id": "mailer.inner"}}]},
		"queue": {"class": "App\\Queue\\DisabledQueue", "shared": true, "decorates": "queue.inner", "decorates_class": "Vendor\\Queue\\Queue",
			"tags": [{"name": "container.decorator", "parameters": {"id": "queue.inner"}}]},
		"cache": {"class": "App\\Cache\\TracedCache", "shared": true, "decorates": "cache.inner", "decorates_class": "Vendor\\Cache\\Cache",
			"tags": [{"name": "container.decorator", "parameters": {"id": "cache.inner"}}]},
		"logger": {"class": "App\\Log\\BufferedLogger", "shared": true, "decorates": "logger.inner", "decorates_class": "Vendor\\Log\\Logger",
			"tags": [{"name": "container.decorator", "parameters": {"id": "logger.inner"}}]},
		"event_dispatcher": {"class": "Symfony\\Component\\EventDispatcher\\EventDispatcher", "shared": true, "tags": []},
		"debug.event_dispatcher": {"class": "Symfony\\Component\\EventDispatcher\\Debug\\TraceableEventDispatcher", "shared": true,
			"decorates": "debug.event_dispatcher.inner", "decorates_class": "Symfony\\Component\\EventDispatcher\\EventDispatcher",
			"tags": [{"name": "container.decorator", "parameters": {"id": "event_dispatcher"}}]},
		"App\\Controller\\ContactController": {"class": "App\\Controller\\ContactController", "shared": true, "tags": [
			{"name": "controller.service_arguments"}]}
	}, "aliases": {"Vendor\\Mailer\\MailerInterface": "mailer", "Vendor\\Queue\\QueueInterface": "queue", "Vendor\\Cache\\CacheInterface": "cache", "Vendor\\Log\\LoggerInterface": "logger",
		"Symfony\\Component\\EventDispatcher\\EventDispatcherInterface": "debug.event_dispatcher"}}`

	aud := NewAuditor(config.Config{})
	path := filepath.Join("..", "..", "test", "fixtures", "reachability_entry_more.php")
	bridge := loadEntryPointContainer(t, raw)
	// The visibility of the extension's methods is read from its file
	bridge.ClassToFile[`App\Twig\PriceExtension`] = path
	aud.UseFramework(bridge)
	findings, err := aud.Audit(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	results := []symbol.AuditStatus{{FilePath: path, Findings: findings}}
	aud.MarkReachability(results)

	got := make(map[string][2]string)
	for _, f := range results[0].Findings {
		got[f.ContextClass+"::"+f.ContextMethod] = [2]string{f.Reachability, f.ReachedFrom}
	}
	want := map[string][2]string{
		`Vendor\State\Counter::hit`:             {"HIGH", `App\Security\PostVoter::voteOnAttribute (security.voter)`},
		`Vendor\Mailer\Mailer::send`:            {"HIGH", `App\Controller\ContactController::contact (controller)`},
		`Vendor\State\FilterRegistry::register`: {"", ""},
		// Forwarded through an inherited method, and through a helper
		`Vendor\Cache\Cache::get`: {"HIGH", `App\Controller\ContactController::contact (controller)`},
		`Vendor\Log\Logger::log`:  {"HIGH", `App\Controller\ContactController::contact (controller)`},
		// The disabled queue decorator never forwards push()
		`Vendor\Queue\Queue::push`: {"", ""},
		// The dev container's TraceableEventDispatcher is skipped: the walk goes to the real
		// dispatcher, without the addListener() calls the wrapper makes
		`Symfony\Component\EventDispatcher\EventDispatcher::dispatch`:    {"HIGH", `App\Controller\ContactController::contact (controller)`},
		`Symfony\Component\EventDispatcher\EventDispatcher::addListener`: {"", ""},
	}
	for method, w := range want {
		if g, ok := got[method]; !ok || g != w {
			t.Errorf("%s: got %v (reported: %v), want %v", method, g, ok, w)
		}
	}
}
