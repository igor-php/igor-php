package auditor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/igor-php/igor-php/internal/config"
	"github.com/igor-php/igor-php/pkg/symbol"
)

// What becomes of a dependency mutation finding once the called method is read.
const (
	callDropped = "dropped"
	callError   = "ERROR"
	callWarning = "WARNING"
)

// dependencyCallCase is a controller method calling a mutator-named method on a dependency.
type dependencyCallCase struct {
	method string
	want   string
	// source is the Class::method that reports the change itself when the call is dropped for
	// being reported there: a call may only lose its finding to one that exists.
	source string
	why    string
}

// auditFixture audits a fixture file as a project without a container would.
func auditFixture(t *testing.T, aud *Auditor, name string) []symbol.AuditStatus {
	t.Helper()
	path := filepath.Join("..", "..", "test", "fixtures", name)
	findings, err := aud.Audit(path, nil)
	if err != nil {
		t.Fatalf("failed to audit fixture: %v", err)
	}
	return []symbol.AuditStatus{{FilePath: path, Findings: findings}}
}

// callFindings gives the dependency mutation finding of each method of the class named controller.
func callFindings(findings []symbol.Finding, controller string) map[string]symbol.Finding {
	reported := map[string]symbol.Finding{}
	for _, f := range findings {
		if f.Rule == symbol.RuleSingletonMutation && strings.HasSuffix(f.ContextClass, controller) {
			reported[f.ContextMethod] = f
		}
	}
	return reported
}

// reportedAt tells whether a finding sits in the method written as Class::method.
func reportedAt(findings []symbol.Finding, source string) bool {
	class, method, _ := strings.Cut(source, "::")
	for _, f := range findings {
		if strings.HasSuffix(f.ContextClass, `\`+class) && f.ContextMethod == method {
			return true
		}
	}
	return false
}

// assertDependencyCalls checks what became of each call, and that a call dropped for being
// reported at its source did not lose the only finding of that change.
func assertDependencyCalls(t *testing.T, findings []symbol.Finding, controller string, cases []dependencyCallCase) {
	t.Helper()
	reported := callFindings(findings, controller)
	for _, c := range cases {
		f, kept := reported[c.method]
		got := callDropped
		if kept {
			got = f.Severity
		}
		if got != c.want {
			t.Errorf("%s: got %s, want %s (%s)", c.method, got, c.want, c.why)
		}
		if c.source != "" && !reportedAt(findings, c.source) {
			t.Errorf("%s: no finding left in %s(), which makes the change (%s)", c.method, c.source, c.why)
		}
	}
}

func TestResolveDependencyMutations(t *testing.T) {
	aud := NewAuditor(config.Config{})
	results := auditFixture(t, aud, "stateless_dependency_calls.php")

	before := callFindings(results[0].Findings, "StatelessCallsController")
	for _, m := range []string{"rate", "renameFreshIndex", "renameHeldSharedIndex", "readEncoding", "switchLocale"} {
		if before[m].Severity != "ERROR" {
			t.Fatalf("%s: expected the name-based finding before the method is read", m)
		}
	}
	for _, f := range results[0].Findings {
		if strings.Contains(f.Message, "($statistics)") {
			t.Errorf("a collection built by collect() is not a shared service: %s", f.Message)
		}
	}

	if !aud.ResolveDependencyMutations(results) {
		t.Fatal("expected some dependency mutation findings to change")
	}

	assertDependencyCalls(t, results[0].Findings, "StatelessCallsController", []dependencyCallCase{
		// Nothing changes behind the call
		{"rate", callDropped, "", "RatingService::setRating() only writes to the database"},
		{"renameFreshIndex", callDropped, "", "setRootName() only renames a new index"},
		{"addSongsForSharedUser", callDropped, "", "addSongs() changes the playlist it is given, not the shared user"},
		{"renameFreshIndexWithHelper", callDropped, "", "setNameWith() only hands a new index to a local helper"},
		{"renameFromSharedFactory", callDropped, "", "setFreshName() renames a new index built by the shared factory"},
		{"collectSharedIndex", callDropped, "", "setItems() only stores the shared index in a local collection"},
		{"renameClone", callDropped, "", "setCopy() only changes the clone itself"},
		{"advanceReplacedCursor", callDropped, "", "setQuiet() replaces the moving cursor before calling advance()"},
		{"trimSharedOptions", callDropped, "", "setOptions() only changes its own copy of the array"},
		{"readEncoding", callDropped, "", "setEncodingCheck() reads the encoding and calls the namespace's own setlocale()"},
		{"listSharedIndex", callDropped, "", "setListed() only fills and empties a local array holding the shared index"},
		{"checkSlug", callDropped, "", "setSlugCheck() only reads its properties in str_replace() and preg_match()"},

		// The change is reported where it happens: the call does not repeat it
		{"switchLocale", callDropped, "LocaleSwitcher::setLocale", "setLocale() assigns $this->locale"},
		{"addLocales", callDropped, "LocaleSwitcher::storeLocale", "addLocales() assigns through a private method"},
		{"register", callDropped, "StaticRegistry::registerHandler", "registerHandler() writes a static property"},
		{"notifyParent", callDropped, "BaseNotifier::setRecipient", "MailNotifier::setRecipient() writes through parent::"},
		{"renameNestedSharedIndex", callDropped, "RootRenamer::setRoot", "setRoot() hands its own index to a method that renames it: its own call says so"},
		{"changeTimezone", callDropped, "TimezoneSetter::setTimezone", "setTimezone() changes the process timezone"},
		{"switchTenant", callDropped, "TenantSwitcher::setTenant", "setTenant() writes $_ENV"},
		{"pushThroughReusedLocal", callDropped, "ReusedLocal::setQueued", "setQueued() appends to its own queue through a local that held a collection"},
		{"touchInherited", callDropped, "SelfToucher::touch", "the inherited setValue() calls self::touch(), which is the parent's writing touch()"},
		{"advanceCursor", callDropped, "Cursor::advance", "setNext() calls advance(), which moves its own cursor, through a local"},
		{"renameClonedChild", callDropped, "QueueHolder::setCopyName", "setCopyName() renames the index a shallow clone still shares"},
		{"advanceBranchCursor", callDropped, "Cursor::advance", "setNext() calls advance() on either cursor, one of which moves"},
		{"advanceFluentCursor", callDropped, "Cursor::advance", "setFluent() calls advance() on the moving cursor before reassigning the local"},
		{"matchSlug", callDropped, "SlugMatcher::setLastMatch", "setLastMatch() has preg_match() fill its own property"},
		{"countReplacements", callDropped, "SlugMatcher::setReplacedCount", "setReplacedCount() has str_replace() count into its own property"},
		{"flash", callDropped, "CollectsMessages::addMessage", "addMessage() writes in the audited trait CollectsMessages, where it is reported"},

		// An interface, an abstract class, a class with subclasses: every class the object may be is read
		{"rateThroughInterface", callDropped, "", "RatingService, the only class implementing the interface, only writes to the database"},
		{"expireLater", callDropped, "", "addLifetime() calls add() on the DateTimeImmutable its own method returns"},
		{"openAtNine", callDropped, "", "setOpeningTime() calls setTime() on a DateTimeImmutable property"},
		{"notifyAbstract", callDropped, "BaseNotifier::setRecipient", "MailNotifier, the only subclass, calls the parent method that is reported for its write"},
		{"setOverriddenValue", callDropped, "StoredValue::setValue", "the subclass overriding the empty setValue() is reported for its write"},
		{"labelBadge", callDropped, "", "FlashBadge's audited trait CollectsMessages does not declare setLabel()"},

		// The called method could not be read: its name is all igor has
		{"sendThroughInterface", callWarning, "", "no class igor audits implements the interface"},
		{"exportAbstract", callWarning, "", "no class igor audits extends the abstract class"},
		{"callUnknown", callWarning, "", "a class igor does not audit"},

		// A change igor read, that nothing reports where it happens
		{"addContext", callError, "", "addContext() inserts into a queue the auditor cannot read"},
		{"closeAtSix", callError, "", "setClosingTime() changes in place the DateTime its own method returns"},
		{"renameSharedIndex", callError, "", "setRootName() renames the shared index it is given"},
		{"writeThroughAlias", callError, "", "setValue() writes $this->value through local aliases of $this"},
		{"setDynamicOption", callError, "", "setOption() calls any method on its own options"},
		{"clearStaticCache", callError, "", "clearCache() flushes a static registry it cannot read"},
		{"addSongsToSharedPlaylist", callError, "", "addSongs() changes the shared playlist it is given"},
		{"renameHeldSharedIndex", callError, "", "setHeldName() renames the index held by the shared holder it is given"},
		{"renameSharedIndexWithHelper", callError, "", "setNameWith() hands the shared index to a local helper's setter"},
		{"setSharedIndexWithHelper", callError, "", "setWithHelper() hands the shared index to a helper's set(), which is not a collection"},
		{"renameStoredSharedIndex", callError, "", "setFirstName() renames the shared index through the collection it stored it in"},
		{"renameAliasedSharedIndex", callError, "", "setAliasName() renames the shared index through a local alias"},
		{"renameWrappedSharedIndex", callError, "", "setItems() hands the shared index, wrapped in an array, to a method that renames it"},
		{"bumpSharedCounter", callError, "", "setCount() increments a property of the shared counter it is given"},
		{"resetSharedCounters", callError, "", "setAll() writes each shared counter it loops over"},
		{"pushCurrentQueue", callError, "", "setCurrent() pushes onto a queue current() hands back from its own state"},
		{"renameListedSharedIndex", callError, "", "setListedName() renames the shared index through the local array it put it in"},
		{"countSharedEntries", callError, "", "setEntry() writes an entry of the shared collection through a local alias"},
		{"countNestedSharedEntries", callError, "", "setNestedEntry() writes an entry of the shared collection held in a local array"},
	})
}

// A call igor could not read keeps its message, so that a baseline entry still matches, and says
// in its advice which method it could not read.
func TestResolveDependencyMutations_UnreadCallExplainsItself(t *testing.T) {
	aud := NewAuditor(config.Config{})
	results := auditFixture(t, aud, "stateless_dependency_calls.php")
	before := callFindings(results[0].Findings, "StatelessCallsController")["sendThroughInterface"]

	aud.ResolveDependencyMutations(results)

	after := callFindings(results[0].Findings, "StatelessCallsController")["sendThroughInterface"]
	if after.Message != before.Message {
		t.Errorf("message changed: %q, was %q", after.Message, before.Message)
	}
	if !strings.Contains(after.Remediation, `App\Stateless\MailTransportInterface::setSender()`) || !strings.Contains(after.Remediation, "could not read") {
		t.Errorf("the advice does not name the method igor could not read: %q", after.Remediation)
	}
}

// A change igor read keeps the advice of the rule: there is something to fix.
func TestResolveDependencyMutations_ReadCallKeepsItsAdvice(t *testing.T) {
	aud := NewAuditor(config.Config{})
	results := auditFixture(t, aud, "stateless_dependency_calls.php")
	before := callFindings(results[0].Findings, "StatelessCallsController")["renameSharedIndex"]

	aud.ResolveDependencyMutations(results)

	after := callFindings(results[0].Findings, "StatelessCallsController")["renameSharedIndex"]
	if after.Remediation != before.Remediation || after.Severity != "ERROR" {
		t.Errorf("got %s %q, want ERROR %q", after.Severity, after.Remediation, before.Remediation)
	}
}

// A mutator-named method on an injected dependency that only calls a stateless local-static lazy
// initializer (such as rize/uri-template's createNodeParser()) settles cleanly once read.
func TestResolveDependencyMutations_StatelessLocalStaticLazyInitSettlesCaller(t *testing.T) {
	dir := t.TempDir()
	src := `<?php
namespace App\Uri;

final class Parser {
    public function parse(string $uri): array {
        return [$uri];
    }
}

final class Bag {
    private array $items = [];
    public function add(string $item): void {
        $this->items[] = $item;
    }
}

class UriTemplate {
    public function setDefaultTemplate(string $uri): array {
        return $this->createNodeParser()->parse($uri);
    }

    protected function createNodeParser(): Parser {
        static $parser;
        if ($parser) {
            return $parser;
        }

        return $parser = new Parser();
    }
}

class LeakingTemplate {
    public function addTemplate(string $uri): void {
        static $bag = null;
        $bag ??= new Bag();
        $bag->add($uri);
    }
}

final class UriController {
    public function __construct(
        private UriTemplate $uriTemplate,
        private LeakingTemplate $leakingTemplate,
    ) {}

    public function expandSafe(): array {
        return $this->uriTemplate->setDefaultTemplate('{id}');
    }

    public function expandLeaking(): void {
        $this->leakingTemplate->addTemplate('{id}');
    }
}
`
	file := filepath.Join(dir, "UriController.php")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	aud := NewAuditor(config.Config{})
	findings, err := aud.Audit(file, nil)
	if err != nil {
		t.Fatalf("audit failed: %v", err)
	}
	results := []symbol.AuditStatus{{FilePath: file, Findings: findings}}

	if before := callFindings(results[0].Findings, "UriController"); before["expandSafe"].Severity != "ERROR" {
		t.Fatalf("expected name-based ERROR on expandSafe before resolution, got %+v", before["expandSafe"])
	}

	if !aud.ResolveDependencyMutations(results) {
		t.Fatal("expected ResolveDependencyMutations to drop settled findings")
	}

	assertDependencyCalls(t, results[0].Findings, "UriController", []dependencyCallCase{
		{"expandSafe", callDropped, "", "createNodeParser() only lazy-initializes a stateless Parser"},
		{"expandLeaking", callDropped, "LeakingTemplate::addTemplate", "addTemplate() reports LocalStaticVariable where $bag is mutated"},
	})
	for _, f := range results[0].Findings {
		if strings.HasSuffix(f.ContextClass, `\UriTemplate`) {
			t.Errorf("unexpected finding on stateless UriTemplate: %+v", f)
		}
	}
}
