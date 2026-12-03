package auditor

import (
	"strings"

	"github.com/igor-php/igor-php/pkg/symbol"
)

// outOfRequestTags are the Symfony tags of the services that never run while the worker serves a request:
// commands run in the console, warmers and clearers at deploy time, loaders when the router or translator
// cache is built, and data collectors only in the profiler of the dev container.
var outOfRequestTags = []struct{ tag, category string }{
	{"console.command", "console"},
	{"data_collector", "profiler"},
	{"kernel.cache_warmer", "cache warmer"},
	{"kernel.cache_clearer", "cache clearer"},
	{"routing.loader", "routing loader"},
	{"translation.loader", "translation loader"},
}

// OutOfRequestCategory returns why a service never runs during a request, or "" when it may.
func OutOfRequestCategory(id string, def symbol.SymfonyService) string {
	for _, t := range outOfRequestTags {
		if def.HasTag(t.tag) {
			return t.category
		}
	}
	// Debug decorators (debug.event_dispatcher, TraceableAdapter...) only exist in the dev container
	if def.HasTag("container.decorator") && (strings.HasPrefix(id, "debug.") || strings.HasPrefix(shortClass(def.Class), "Traceable")) {
		return "debug"
	}
	return ""
}

// shortClass returns the class name without its namespace.
func shortClass(class string) string {
	return class[strings.LastIndex(class, `\`)+1:]
}
