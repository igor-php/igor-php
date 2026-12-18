package auditor

import (
	"testing"

	"github.com/igor-php/igor-php/internal/config"
	"github.com/igor-php/igor-php/pkg/symbol"
)

// parcelCases are the calls of ParcelController in dependency_mutation_at_source.php.
var parcelCases = []dependencyCallCase{
	// Reported where the write happens, however deep the call goes
	{"sendParcel", callDropped, "Courier::send", "addParcel() buffers the command in send()"},
	{"shelveBook", callDropped, "Courier::send", "addBook() reaches the courier's buffer through notify()"},
	{"unshelveBook", callDropped, "Courier::send", "removeBook() reaches the courier's buffer through addParcel()"},
	{"featureBook", callDropped, "Courier::link", "setFeatured() reaches the courier's links two services down"},
	{"issueNonce", callDropped, "NonceHolder::setNonce", "setNonce() is reported as a warning: a listener empties the nonce"},
	{"bookEntry", callDropped, "Ledger::addEntry", "addEntry() writes its entries in a statement spread over several lines"},
	{"archiveLatest", callDropped, "Archivist::setLatest", "setLatest() calls a setter igor cannot read: its own call says so"},
	{"countDraft", callDropped, "DraftBasket::registerDraft", "a transient service still reports its static state"},
	{"dropLink", callDropped, "Courier::removeLink", "removeLink() removes a link from its own links"},
	{"forgetHandler", callDropped, "HandlerMap::removeHandler", "removeHandler() removes a handler, though nothing else writes the handlers"},
	{"closeRoute", callDropped, "RouteMap::removeRoute", "removeRoute() removes a route: withDetour() putting its own back says nothing of it"},
	{"closeZone", callDropped, "ZoneMap::removeZone", "removeZone() removes a zone: the write silenced in addQuietZone() is another one"},
	{"shout", callDropped, "Banner::setUpperCase", "setUpperCase() rewrites its lines through a loop by reference"},
	{"inkFresh", callDropped, "InkDesk::setInkWith", "setInkWith() hands a new stamp to a setter igor cannot read: its own call says so"},
	{"fillHamper", callDropped, "Hamper::setPair", "setPair() writes both properties in one destructuring, each reported"},
	{"pickProcessLocale", callDropped, "LocalePicker::setProcessDefault", "setProcessDefault() sets the process locale, reported as a warning where it is called"},

	// Left unreported where the write happens, on purpose: the call follows
	{"prepareTokenizer", callDropped, "", "setUp() only builds its lexer once, from nothing of the request"},
	{"emptyTokenizer", callDropped, "", "clear() empties the tokens"},
	{"emptyHamper", callDropped, "", "clear() empties both properties in one destructuring"},
	{"replaceTokens", callDropped, "", "setTokens() is marked #[WorkerSafe]"},
	{"appendToken", callDropped, "", "addToken() writes on a line marked @igor-ignore"},
	{"rememberToken", callDropped, "", "addSeen() writes a property marked #[WorkerSafe]"},
	{"memoize", callDropped, "", "Memo is marked #[WorkerSafe]"},
	{"enterScope", callDropped, "", "pushScope() pops in finally what it pushed"},
	{"switchLocale", callDropped, "", "LocaleHolder resets its locale in reset()"},
	{"quietInk", callDropped, "", "setQuietInk() inks its own stamp on a line marked @igor-ignore"},

	// Nothing changes behind the call for this caller
	{"stampFresh", callDropped, "", "setInkOf() inks the stamp it is given, a new one"},
	{"tagBin", callDropped, "", "setTagged() fills tags that start as null or as an array it built, never the bin"},

	// Nothing reports the change where it happens: the call is all there is
	{"flushMixed", callError, "", "setFlushed() also flushes a static registry, which nothing reports"},
	{"relabel", callError, "", "setLabelText() hands its own label to rename(), a name the rule does not look at"},
	{"archive", callError, "", "addToArchive() calls store() on an interface: nothing reports it there"},
	{"fillBasket", callError, "", "a transient service does not report its instance state"},
	{"stampOwn", callError, "", "setInkOf() inks the controller's own stamp, two services down"},
	{"inkOwn", callError, "", "setInkWith() hands the controller's own stamp to a setter igor cannot read"},

	// What the rules settle answers for that write alone, not for another one near it
	{"fillPigeonhole", callError, "", "setSlot() fills the object a readonly property holds: no rule looks at that write"},
	{"trackSeen", callError, "", "addSeen() fills a property of its parent, which the reset check does not look at"},
	{"fileThroughRoom", callError, "", "setFiled() calls a setter through a getter, which the reset check does not look at"},
	{"pickLocale", callError, "", "setFromHeader() sets a static fallback: reading $_SERVER there reports nothing of it"},
	{"pickCountedLocale", callError, "", "setCounted() sets a static fallback: the counter reported on that line is another write"},
	{"pickLocaleLater", callError, "", "setLater() sets a static fallback: the counter reported in its closure is another write"},
	{"sortIntoBin", callError, "", "setEntry() fills the bin it is given unless a branch replaced it with a new one"},
	{"sortAllIntoBin", callError, "", "setEntries() fills the bin it is given from the second turn of its loop"},
	{"sortIntoSpare", callError, "", "setSpare() starts from null and fills the bin it is given when a branch takes it"},

	// No method igor can name: the call keeps the finding its name earns it
	{"sendThroughGetter", callError, "", "addParcel() is called on what a getter returns"},
	{"sendUntyped", callError, "", "an untyped property names no class to read"},
}

func TestResolveDependencyMutations_ReportedAtSource(t *testing.T) {
	aud := NewAuditor(config.Config{})
	aud.NonSharedServices = map[string]bool{`App\Parcels\DraftBasket`: true}
	results := auditFixture(t, aud, "dependency_mutation_at_source.php")
	before := callFindings(results[0].Findings, "ParcelController")

	aud.ResolveDependencyMutations(results)

	for _, c := range parcelCases {
		if before[c.method].Severity != "ERROR" {
			t.Errorf("%s: expected the name-based finding before the method is read", c.method)
		}
	}
	assertDependencyCalls(t, results[0].Findings, "ParcelController", parcelCases)
}

// The services between the controller and the write do not repeat it either: one finding per
// write, in the class that makes it.
func TestResolveDependencyMutations_NoRepeatAlongTheCallChain(t *testing.T) {
	aud := NewAuditor(config.Config{})
	results := auditFixture(t, aud, "dependency_mutation_at_source.php")

	aud.ResolveDependencyMutations(results)

	for _, class := range []string{"Shelf", "Catalog"} {
		if got := callFindings(results[0].Findings, class); len(got) != 0 {
			t.Errorf("%s repeats a write reported in Courier: %+v", class, got)
		}
	}
	writes := 0
	for _, f := range results[0].Findings {
		if f.Rule == symbol.RuleStateMutation && f.ContextClass == `App\Parcels\Courier` {
			writes++
		}
	}
	if writes != 3 {
		t.Errorf("want the three writes of Courier reported once each, got %d", writes)
	}
}

// A call the class makes on a dependency it cannot read is its own finding, a warning: the
// services calling that class do not repeat it.
func TestResolveDependencyMutations_UnreadCallIsReportedByItsCaller(t *testing.T) {
	aud := NewAuditor(config.Config{})
	results := auditFixture(t, aud, "dependency_mutation_at_source.php")

	aud.ResolveDependencyMutations(results)

	got := callFindings(results[0].Findings, "Archivist")
	if got["setLatest"].Severity != "WARNING" {
		t.Errorf("Archivist::setLatest(): got %q, want a WARNING for the setter of an interface", got["setLatest"].Severity)
	}
	if _, reported := got["addToArchive"]; reported {
		t.Errorf("Archivist::addToArchive(): store() is not a name the rule looks at")
	}
}

// The baseline hides a finding from the report, not from the audit: a write that is baselined
// where it happens is still reported there, so its callers stay silent.
func TestResolveDependencyMutations_IgnoredSourceFindingStillCounts(t *testing.T) {
	aud := NewAuditor(config.Config{})
	results := auditFixture(t, aud, "dependency_mutation_at_source.php")
	kept := results[0].Findings[:0]
	for _, f := range results[0].Findings {
		if f.ContextClass != `App\Parcels\Courier` {
			kept = append(kept, f)
		}
	}
	results[0].Findings = kept

	aud.ResolveDependencyMutations(results)

	if f, reported := callFindings(results[0].Findings, "ParcelController")["sendParcel"]; reported {
		t.Errorf("sendParcel(): the baselined write of Courier came back as %s on its caller", f.Severity)
	}
}

// A dependency the container resets between requests gets its own properties back, nothing more:
// what its method changes elsewhere still counts for the services calling it from further up.
func TestResolveDependencyMutations_ResettableDependencyOnlyAnswersForItsProperties(t *testing.T) {
	paths := writeFiles(t, t.TempDir(), map[string]string{
		"Journal.php": `<?php
namespace App\Relay;
class Journal {
    public static function store(string $entry): void {}
}`,
		"Tracker.php": `<?php
namespace App\Relay;
use Symfony\Contracts\Service\ResetInterface;
class Tracker implements ResetInterface {
    private array $seen = [];
    public function setSeen(string $parcel): void { $this->seen[] = $parcel; }
    public function setJournaled(string $parcel): void {
        $this->seen[] = $parcel;
        Journal::store($parcel);
    }
    public function reset(): void { $this->seen = []; }
}`,
		"Relay.php": `<?php
namespace App\Relay;
class Relay {
    public function __construct(private Tracker $tracker) {}
    public function setTracked(string $parcel): void { $this->tracker->setSeen($parcel); }
    public function setRecorded(string $parcel): void { $this->tracker->setJournaled($parcel); }
}`,
		"RelayController.php": `<?php
namespace App\Controller;
use App\Relay\Relay;
class RelayController {
    public function __construct(private Relay $relay) {}
    public function track(): void { $this->relay->setTracked('parcel'); }
    public function record(): void { $this->relay->setRecorded('parcel'); }
}`,
	})
	aud := NewAuditor(config.Config{})
	aud.Symfony = &SymfonyBridge{
		Container: &symbol.SymfonyContainer{Definitions: map[string]symbol.SymfonyService{
			`App\Relay\Tracker`:              {Class: `App\Relay\Tracker`, Shared: true, Resettable: true},
			`App\Relay\Relay`:                {Class: `App\Relay\Relay`, Shared: true},
			`App\Controller\RelayController`: {Class: `App\Controller\RelayController`, Shared: true},
		}},
		ClassToFile: map[string]string{
			`App\Relay\Journal`:              paths["Journal.php"],
			`App\Relay\Tracker`:              paths["Tracker.php"],
			`App\Relay\Relay`:                paths["Relay.php"],
			`App\Controller\RelayController`: paths["RelayController.php"],
		},
	}
	var results []symbol.AuditStatus
	for _, name := range []string{"RelayController.php", "Relay.php", "Tracker.php", "Journal.php"} {
		findings, err := aud.Audit(paths[name], nil)
		if err != nil {
			t.Fatal(err)
		}
		results = append(results, symbol.AuditStatus{FilePath: paths[name], Findings: findings})
	}

	aud.ResolveDependencyMutations(results)

	var findings []symbol.Finding
	for _, r := range results {
		findings = append(findings, r.Findings...)
	}
	if got := callFindings(findings, "Relay"); len(got) != 0 {
		t.Errorf("Relay calls a dependency the container resets: got %+v", got)
	}
	assertDependencyCalls(t, findings, "RelayController", []dependencyCallCase{
		{"track", callDropped, "", "setSeen() only fills a property the tracker resets"},
		{"record", callError, "", "setJournaled() also writes to a static journal, which no reset empties"},
	})
}

// A file whose services only run outside a request has its findings folded away in the report: a
// write reported there would go unseen, so the call leading to it keeps its own finding.
func TestResolveDependencyMutations_FoldedSourceDoesNotSettleItsCallers(t *testing.T) {
	paths := writeFiles(t, t.TempDir(), map[string]string{
		"Tally.php": `<?php
namespace App\Game;
class Tally {
    private array $points = [];
    public function addPoint(int $player): void { $this->points[] = $player; }
}`,
		"Board.php": `<?php
namespace App\Game;
class Board {
    public function __construct(private Tally $tally) {}
    public function score(): void { $this->tally->addPoint(1); }
}`,
	})
	for name, c := range map[string]struct {
		outOfRequest string
		call         dependencyCallCase
	}{
		"shown":  {"", dependencyCallCase{"score", callDropped, "Tally::addPoint", "addPoint() is reported in Tally, which the report shows"}},
		"folded": {"console", dependencyCallCase{"score", callError, "", "Tally only runs in console commands: its finding is folded away"}},
	} {
		t.Run(name, func(t *testing.T) {
			aud := NewAuditor(config.Config{})
			var results []symbol.AuditStatus
			for _, file := range []string{"Board.php", "Tally.php"} {
				findings, err := aud.Audit(paths[file], nil)
				if err != nil {
					t.Fatal(err)
				}
				results = append(results, symbol.AuditStatus{FilePath: paths[file], Findings: findings})
			}
			results[1].OutOfRequest = c.outOfRequest

			aud.ResolveDependencyMutations(results)

			findings := append(append([]symbol.Finding{}, results[0].Findings...), results[1].Findings...)
			assertDependencyCalls(t, findings, "Board", []dependencyCallCase{c.call})
		})
	}
}
