package auditor

import (
	"testing"

	"github.com/igor-php/igor-php/internal/config"
)

// playlistCases are the calls of PlaylistController in writes_without_assignment.php.
var playlistCases = []dependencyCallCase{
	// Reported on the property, in the class that writes it
	{"sort", callDropped, "Playlist::setSorted", "setSorted() sorts its tracks in place"},
	{"append", callDropped, "Playlist::addTrack", "addTrack() pushes on its tracks"},
	{"dropLast", callDropped, "Playlist::removeLast", "removeLast() pops its tracks"},
	{"match", callDropped, "Playlist::setLastMatch", "setLastMatch() has preg_match() fill a property"},
	{"shout", callDropped, "Playlist::setUpperCase", "setUpperCase() rewrites its tracks through a loop by reference"},
	{"drop", callDropped, "Playlist::removeTrack", "removeTrack() removes an entry of its tracks"},
	{"dropCover", callDropped, "Playlist::removeCover", "removeCover() removes an entry of a static property"},
	{"leave", callDropped, "ScopeStack::removeScope", "removeScope() pops a scope it did not push"},
	{"enterWhen", callDropped, "ScopeStack::pushScopeWhen", "pushScopeWhen() pops a scope it only pushed under a condition"},
	{"enterLate", callDropped, "ScopeStack::pushScopeLate", "pushScopeLate() pops a scope it pushes after a call that may throw"},
	{"enterOnce", callDropped, "ScopeStack::pushScopeOnce", "pushScopeOnce() pops twice the scope it pushed once"},
	{"walk", callDropped, "Playlist::setWalked", "setWalked() hands its tracks to a callback igor cannot read"},
	{"extract", callDropped, "Playlist::setVariables", "setVariables() extracts its tracks with flags igor cannot read"},
	{"run", callDropped, "ScopeStack::setRunning", "setRunning() sets an entry, which the unset() in finally does not report twice"},
	{"stop", callDropped, "ScopeStack::removeRunning", "removeRunning() removes an entry it did not set"},
	{"descend", callDropped, "ScopeStack::pushDepth", "pushDepth() pushes on a static property, which the pop in finally does not report twice"},

	// Left unreported on the property, on purpose: the call follows
	{"shuffle", callDropped, "", "setQuietOrder() shuffles on a line marked @igor-ignore"},
	{"reverse", callDropped, "", "setVouchedOrder() is marked #[WorkerSafe]"},
	{"enter", callDropped, "", "pushScope() pops in finally what it pushed"},
	{"remember", callDropped, "", "History empties in reset() what addPlayed() adds"},
	{"forget", callDropped, "", "History empties in reset() the property removePlayed() takes an entry from"},

	// Changed through a variable only the summary follows: the call stays an error
	{"playAll", callError, "", "setAllPlayed() changes its albums through the variable of a foreach"},
	{"archiveAll", callError, "", "setAllArchived() changes its albums through the value array_walk() hands to its closure"},

	// Nothing changes behind the call
	{"find", callDropped, "", "setFirstMatch() only reads its tracks"},
	{"print", callDropped, "", "setPrinted() walks its tracks without changing them"},
	{"listAll", callDropped, "", "setAllListed() walks its albums without changing them"},
	{"countAll", callDropped, "", "setAllCounted() only writes a local named like the parameter of its callback"},
	{"naturalOrder", callDropped, "", "setNaturalOrder() calls an imported natsort(), not PHP's"},
	{"tidy", callDropped, "", "setTidied() calls a function of another namespace"},
}

func TestResolveDependencyMutations_WritesWithoutAssignment(t *testing.T) {
	aud := NewAuditor(config.Config{})
	results := auditFixture(t, aud, "writes_without_assignment.php")
	before := callFindings(results[0].Findings, "PlaylistController")

	aud.ResolveDependencyMutations(results)

	for _, c := range playlistCases {
		if before[c.method].Severity != "ERROR" {
			t.Errorf("%s: expected the name-based finding before the method is read", c.method)
		}
	}
	assertDependencyCalls(t, results[0].Findings, "PlaylistController", playlistCases)
}
