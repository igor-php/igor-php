package auditor

import (
	"slices"
	"strings"

	"github.com/igor-php/igor-php/pkg/symbol"
)

// middlewareMethods are the methods Laravel calls on a middleware: handle() before the response,
// terminate() after it is sent, both in the worker.
var middlewareMethods = []string{"handle", "terminate"}

// laravelEntryPoints returns the entry points igor:dump tags on a Laravel class (igor.entrypoint),
// one per tag: a controller (any method), a middleware, an event listener or a queued job. A tag
// without parameters, written by an older provider, is a controller.
func laravelEntryPoints(class string, def symbol.SymfonyService) []EntryPoint {
	var entries []EntryPoint
	for _, params := range def.TagParameters(symbol.EntrypointTag) {
		kind, _ := params["kind"].(string)
		method, _ := params["method"].(string)
		switch kind {
		case "", "controller":
			entries = append(entries, EntryPoint{Class: class, Via: "controller", Context: ContextRequest})
		case "middleware":
			entries = append(entries, EntryPoint{Class: class, Methods: middlewareMethods, Via: "middleware", Context: ContextRequest})
		case "listener":
			event, _ := params["event"].(string)
			queued, _ := params["queued"].(bool)
			// A queued listener runs in the queue worker (CallQueuedListener), whatever dispatched
			// the event: even an Artisan event queues a job
			if event == "" || (!queued && !isLaravelEntryEvent(event)) {
				continue
			}
			if method == "" {
				method = "handle"
			}
			context := laravelEventContext(event)
			if queued {
				context = ContextQueue
			}
			entries = append(entries, EntryPoint{Class: class, Methods: []string{method}, Via: event, Context: context})
		case "job":
			if method == "" {
				method = "handle"
			}
			entries = append(entries, EntryPoint{Class: class, Methods: []string{method}, Via: "queue job", Context: ContextQueue})
		}
	}
	return entries
}

// laravelQueueEventPrefix starts the events of the queue, most of them dispatched by the worker
// around each job (JobProcessing, JobProcessed, JobFailed, Looping...).
const laravelQueueEventPrefix = `Illuminate\Queue\Events\`

// laravelQueuedEvents are the queue events dispatched by the process that pushes a job (during a
// request), not by the worker.
var laravelQueuedEvents = []string{"JobQueueing", "JobQueued"}

// laravelEventContext tells whether an event is dispatched by the queue worker or during a request.
func laravelEventContext(event string) string {
	class := normalizeClassName(event)
	if name, ok := strings.CutPrefix(class, laravelQueueEventPrefix); ok && !slices.Contains(laravelQueuedEvents, name) {
		return ContextQueue
	}
	return ContextRequest
}

// laravelOutOfRequestEvents are the events dispatched outside the requests and jobs: by Artisan
// commands (migrations, maintenance mode, vendor:publish), or once per worker run (WorkerStarting,
// WorkerStopping). A listener setting its state there sets it once, not per request.
var laravelOutOfRequestEvents = []string{
	`Illuminate\Database\Events\MigrationsStarted`,
	`Illuminate\Database\Events\MigrationsEnded`,
	`Illuminate\Database\Events\MigrationStarted`,
	`Illuminate\Database\Events\MigrationEnded`,
	`Illuminate\Database\Events\MigrationSkipped`,
	`Illuminate\Database\Events\NoPendingMigrations`,
	`Illuminate\Database\Events\DatabaseRefreshed`,
	`Illuminate\Database\Events\SchemaDumped`,
	`Illuminate\Database\Events\SchemaLoaded`,
	`Illuminate\Foundation\Events\MaintenanceModeEnabled`,
	`Illuminate\Foundation\Events\MaintenanceModeDisabled`,
	`Illuminate\Foundation\Events\PublishingStubs`,
	`Illuminate\Foundation\Events\VendorTagPublished`,
	`Illuminate\Queue\Events\WorkerStarting`,
	`Illuminate\Queue\Events\WorkerStopping`,
	`Laravel\Octane\Events\WorkerStarting`,
	`Laravel\Octane\Events\WorkerStopping`,
}

// isLaravelEntryEvent tells whether the listeners of an event run for every request or job. It
// leaves out the console events (Illuminate\Console\Events\*: ArtisanStarting, CommandStarting,
// ScheduledTaskStarting...) and laravelOutOfRequestEvents.
func isLaravelEntryEvent(event string) bool {
	class := normalizeClassName(event)
	if strings.HasPrefix(class, `Illuminate\Console\Events\`) {
		return false
	}
	return !slices.Contains(laravelOutOfRequestEvents, class)
}
