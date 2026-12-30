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

// ownerCategories are the reasons a service hands down to what it alone uses. A debug decorator does
// not: the service it wraps is the one of the application.
var ownerCategories = map[string]bool{"console": true, "cache warmer": true, "cache clearer": true}

// messengerCommands is the namespace of the commands that are long-running workers themselves
// (messenger:consume): what they own lives from one message to the next.
const messengerCommands = `Symfony\Component\Messenger\Command\`

// inlinedPrefix starts the ids IgorDiscoveryPass gives to the services Symfony inlined.
const inlinedPrefix = "inlined."

// OutOfRequestCategories returns why each service that never runs during a request does not, by
// service id. A service Symfony inlined runs when the services using it do. Another private service
// is left alone: the map does not list every way to use one (a factory, a property).
func OutOfRequestCategories(definitions map[string]symbol.SymfonyService) map[string]string {
	categories := make(map[string]string)
	users := make(map[string][]string)
	for id, def := range definitions {
		if category := OutOfRequestCategory(id, def); category != "" {
			categories[id] = category
		}
		for _, used := range serviceArguments(def) {
			if strings.HasPrefix(used, inlinedPrefix) {
				users[used] = append(users[used], id)
			}
		}
	}
	for settled := false; !settled; {
		settled = true
		for id, by := range users {
			if _, known := definitions[id]; !known || categories[id] != "" {
				continue
			}
			if category := handedDown(by, definitions, categories); category != "" {
				categories[id] = category
				settled = false
			}
		}
	}
	return categories
}

// handedDown returns the reason a service only used by the services by never runs during a request,
// the first in alphabetical order, or "" when one of them may run then.
func handedDown(by []string, definitions map[string]symbol.SymfonyService, categories map[string]string) string {
	reason := ""
	for _, user := range by {
		category := categories[user]
		if !ownerCategories[category] || strings.HasPrefix(normalizeClassName(definitions[user].Class), messengerCommands) {
			return ""
		}
		if reason == "" || category < reason {
			reason = category
		}
	}
	return reason
}

// shortClass returns the class name without its namespace.
func shortClass(class string) string {
	return class[strings.LastIndex(class, `\`)+1:]
}
