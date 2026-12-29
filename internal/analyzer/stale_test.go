package analyzer

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/igor-php/igor-php/pkg/symbol"
	sitter "github.com/tree-sitter/go-tree-sitter"
	php "github.com/tree-sitter/tree-sitter-php/bindings/go"
)

func runStaleVisitor(t *testing.T, code string, framework string, nonShared NonSharedServiceMap) []symbol.Finding {
	t.Helper()
	content := []byte(code)
	p := sitter.NewParser()
	defer p.Close()
	if err := p.SetLanguage(sitter.NewLanguage(php.LanguagePHP())); err != nil {
		t.Fatal(err)
	}
	tree := p.Parse(content, nil)
	defer tree.Close()

	v := NewVisitor(content, &mockEngine{})
	if framework != "" {
		v.SetFramework(framework)
	}
	if nonShared != nil {
		v.SetNonSharedServices(nonShared)
	}
	v.Walk(tree.RootNode())
	return v.Findings()
}

func staleFindingMessages(t *testing.T, code string, framework string) []string {
	t.Helper()
	findings := runStaleVisitor(t, code, framework, nil)
	out := []string{}
	for _, f := range findings {
		if f.Rule != symbol.RuleStaleDependency {
			t.Errorf("unexpected non-StaleDependency finding: %s (%s)", f.Rule, f.Message)
			continue
		}
		if f.Severity != "ERROR" {
			t.Errorf("expected ERROR severity for StaleDependency, got %q (%s)", f.Severity, f.Message)
		}
		out = append(out, fmt.Sprintf("%d: %s", f.Line, f.Message))
	}
	sort.Strings(out)
	return out
}

func TestStaleDependency_SessionAndAuthTypedProperties(t *testing.T) {
	code := `<?php
namespace App\Service;

use Illuminate\Contracts\Auth\Authenticatable;
use Illuminate\Contracts\Session\Session as LaravelSession;
use Symfony\Component\HttpFoundation\Session\SessionInterface;
use Symfony\Component\Security\Core\Authentication\Token\TokenInterface;
use Symfony\Component\Security\Core\User\UserInterface;

final class AuthContext
{
    private ?SessionInterface $symfonySession = null;
    private ?TokenInterface $token = null;

    public function __construct(
        private UserInterface $symfonyUser,
        private LaravelSession $laravelSession,
        private ?Authenticatable $laravelUser = null,
    ) {}
}
`
	want := []string{
		`12: Property 'symfonySession' of AuthContext keeps the HTTP session (Symfony\Component\HttpFoundation\Session\SessionInterface) across requests.`,
		`13: Property 'token' of AuthContext keeps the security token (Symfony\Component\Security\Core\Authentication\Token\TokenInterface) across requests.`,
		`16: Property 'symfonyUser' of AuthContext keeps the authenticated user (Symfony\Component\Security\Core\User\UserInterface) across requests.`,
		`17: Property 'laravelSession' of AuthContext keeps the HTTP session (Illuminate\Contracts\Session\Session) across requests.`,
		`18: Property 'laravelUser' of AuthContext keeps the authenticated user (Illuminate\Contracts\Auth\Authenticatable) across requests.`,
	}
	sort.Strings(want)
	if got := staleFindingMessages(t, code, ""); !reflect.DeepEqual(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestStaleDependency_SymfonyConstructorExtracts(t *testing.T) {
	code := `<?php
namespace App\Service;

use Symfony\Bundle\SecurityBundle\Security;
use Symfony\Component\HttpFoundation\RequestStack;
use Symfony\Component\Security\Core\Authentication\Token\Storage\TokenStorageInterface;
use Symfony\Component\Security\Core\Security as LegacySecurity;

final class RequestSnapshotService
{
    private ?string $locale;
    private ?string $authHeader;
    private ?string $mainHost;
    private ?string $parentHost;
    private string $sessionId;
    private $rawUser;
    private ?string $username;
    private array $roles;
    private ?string $legacyTokenUser;

    public function __construct(
        private readonly RequestStack $requestStack,
        Security $security,
        TokenStorageInterface $tokenStorage,
        LegacySecurity $legacySecurity,
    ) {
        $this->locale = $requestStack->getCurrentRequest()?->getLocale();
        $this->authHeader = $this->requestStack->getCurrentRequest()?->headers->get('Authorization');
        $this->mainHost = $requestStack->getMainRequest()?->getHost();
        $this->parentHost = $requestStack->getParentRequest()?->getHost();
        $this->sessionId = $requestStack->getSession()->getId();
        $this->rawUser = $security->getUser();
        $this->username = $security->getUser()?->getUserIdentifier();
        $token = $tokenStorage->getToken();
        $this->roles = $token?->getRoleNames() ?? [];
        $this->legacyTokenUser = $legacySecurity->getToken()?->getUserIdentifier();
    }
}
`
	want := []string{
		`27: Property 'locale' of RequestSnapshotService keeps a value from the HTTP request (RequestStack::getCurrentRequest()) across requests.`,
		`28: Property 'authHeader' of RequestSnapshotService keeps a value from the HTTP request (RequestStack::getCurrentRequest()) across requests.`,
		`29: Property 'mainHost' of RequestSnapshotService keeps a value from the HTTP request (RequestStack::getMainRequest()) across requests.`,
		`30: Property 'parentHost' of RequestSnapshotService keeps a value from the HTTP request (RequestStack::getParentRequest()) across requests.`,
		`31: Property 'sessionId' of RequestSnapshotService keeps a value from the HTTP session (RequestStack::getSession()) across requests.`,
		`32: Property 'rawUser' of RequestSnapshotService keeps a value from the authenticated user (Security::getUser()) across requests.`,
		`33: Property 'username' of RequestSnapshotService keeps a value from the authenticated user (Security::getUser()) across requests.`,
		`35: Property 'roles' of RequestSnapshotService keeps a value from the security token (TokenStorageInterface::getToken()) across requests.`,
		`36: Property 'legacyTokenUser' of RequestSnapshotService keeps a value from the security token (Security::getToken()) across requests.`,
	}
	sort.Strings(want)
	if got := staleFindingMessages(t, code, ""); !reflect.DeepEqual(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestStaleDependency_NoDuplicateWhenPropertyAlreadyTyped(t *testing.T) {
	code := `<?php
namespace App\Service;

use Symfony\Bundle\SecurityBundle\Security;
use Symfony\Component\HttpFoundation\Request;
use Symfony\Component\HttpFoundation\RequestStack;
use Symfony\Component\Security\Core\User\UserInterface;

final class UserActivityProcessor
{
    private ?Request $request;
    private ?UserInterface $user;

    public function __construct(RequestStack $requestStack, Security $security)
    {
        $this->request = $requestStack->getCurrentRequest();
        $this->user = $security->getUser();
    }

    private ?Request $declaredAfterConstructor = null;
}

final class DeclaredAfterCtorProcessor
{
    public function __construct(RequestStack $requestStack)
    {
        $this->lateRequest = $requestStack->getCurrentRequest();
    }

    private ?Request $lateRequest = null;
}
`
	want := []string{
		`11: Property 'request' of UserActivityProcessor keeps the HTTP request (Symfony\Component\HttpFoundation\Request) across requests.`,
		`12: Property 'user' of UserActivityProcessor keeps the authenticated user (Symfony\Component\Security\Core\User\UserInterface) across requests.`,
		`20: Property 'declaredAfterConstructor' of UserActivityProcessor keeps the HTTP request (Symfony\Component\HttpFoundation\Request) across requests.`,
		`30: Property 'lateRequest' of DeclaredAfterCtorProcessor keeps the HTTP request (Symfony\Component\HttpFoundation\Request) across requests.`,
	}
	sort.Strings(want)
	if got := staleFindingMessages(t, code, ""); !reflect.DeepEqual(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestStaleDependency_LaravelConstructorExtracts(t *testing.T) {
	code := `<?php
namespace App\Services;

final class TenantApiClient
{
    private ?string $tenant;
    private mixed $userId;
    private ?string $email;
    private ?string $currency;

    public function __construct()
    {
        $this->tenant = request()->header('X-Tenant');
        $this->userId = auth()->id();
        $this->email = auth('api')->user()?->email;
        $this->currency = session('currency', 'EUR');
    }
}
`
	want := []string{
		`13: Property 'tenant' of TenantApiClient keeps a value from the HTTP request (request()) across requests.`,
		`14: Property 'userId' of TenantApiClient keeps a value from the authenticated user (auth()->id()) across requests.`,
		`15: Property 'email' of TenantApiClient keeps a value from the authenticated user (auth()->user()) across requests.`,
		`16: Property 'currency' of TenantApiClient keeps a value from the HTTP session (session()) across requests.`,
	}
	sort.Strings(want)
	if got := staleFindingMessages(t, code, FrameworkLaravel); !reflect.DeepEqual(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestStaleDependency_SafeConstructorsAndExclusions(t *testing.T) {
	code := `<?php
namespace App\Service;

use Igor\Attribute\WorkerSafe;
use Symfony\Bundle\SecurityBundle\Security;
use Symfony\Component\HttpFoundation\RequestStack;
use Symfony\Component\Security\Core\Authentication\Token\Storage\TokenStorageInterface;

final class SafeService
{
    private RequestStack $assignedStack;
    private \Closure $localeResolver;
    private \Closure $callableGetter;
    private string $env;

    #[WorkerSafe(reason: 'Boot-time CLI fallback locale')]
    private ?string $safeProp = null;

    public function __construct(
        private readonly RequestStack $requestStack,
        private readonly Security $security,
        private readonly TokenStorageInterface $tokenStorage,
        string $appEnv = 'prod',
    ) {
        $this->assignedStack = $requestStack;
        $this->env = $appEnv;
        $this->localeResolver = fn () => $requestStack->getCurrentRequest()?->getLocale();
        $this->callableGetter = $requestStack->getCurrentRequest(...);
        $this->safeProp = $requestStack->getCurrentRequest()?->getLocale();
        // @igor-ignore
        $this->ignoredProp = $security->getUser()?->getUserIdentifier();
    }

    private ?string $ignoredProp = null;
}

final class SafeConstructorAttribute
{
    private ?string $locale;

    #[WorkerSafe]
    public function __construct(RequestStack $requestStack)
    {
        $this->locale = $requestStack->getCurrentRequest()?->getLocale();
    }
}

#[WorkerSafe]
final class SafeClassAttribute
{
    private ?string $locale;

    public function __construct(RequestStack $requestStack)
    {
        $this->locale = $requestStack->getCurrentRequest()?->getLocale();
    }
}

final class TransientRequestReader
{
    private ?string $locale;

    public function __construct(RequestStack $requestStack)
    {
        $this->locale = $requestStack->getCurrentRequest()?->getLocale();
    }
}
`
	findings := runStaleVisitor(t, code, "", NonSharedServiceMap{
		"App\\Service\\TransientRequestReader": true,
	})
	if len(findings) != 0 {
		t.Fatalf("expected 0 findings on safe/excluded constructors, got %+v", findings)
	}
}

func TestStaleDependency_ResettableServices(t *testing.T) {
	code := `<?php
namespace App\Service;

use Symfony\Bundle\SecurityBundle\Security;
use Symfony\Component\Security\Core\Authentication\Token\TokenInterface;
use Symfony\Component\Security\Core\User\UserInterface;
use Symfony\Contracts\Service\ResetInterface;

// Safe: per-request scratch properties cleared in reset() and never captured in __construct()
final class CurrentUserContext implements ResetInterface
{
    private ?UserInterface $user = null;
    private ?TokenInterface $token = null;

    public function setContext(UserInterface $user, TokenInterface $token): void
    {
        $this->user = $user;
        $this->token = $token;
    }

    public function reset(): void
    {
        $this->user = null;
        $this->token = null;
    }
}

// Unsafe: ResetInterface service that forgets to clear $user in reset()
final class IncompleteUserContext implements ResetInterface
{
    private ?UserInterface $user = null;

    public function reset(): void {}
}

// Unsafe: ResetInterface service that captures $user in __construct() (null on request #2)
final class BootCapturedUserContext implements ResetInterface
{
    private ?UserInterface $user = null;

    public function __construct(Security $security)
    {
        $this->user = $security->getUser();
    }

    public function reset(): void
    {
        $this->user = null;
    }
}

// Unsafe: the constructor writes $user in a loop and $token through a reference
final class LoopCapturedUserContext implements ResetInterface
{
    private ?UserInterface $user = null;
    private ?TokenInterface $token = null;

    public function __construct(array $users, TokenInterface $first)
    {
        foreach ($users as $this->user) {
        }
        $token = &$this->token;
        $token = $first;
    }

    public function reset(): void
    {
        $this->user = null;
        $this->token = null;
    }
}
`
	want := []string{
		`31: Property 'user' of IncompleteUserContext keeps the authenticated user (Symfony\Component\Security\Core\User\UserInterface) across requests.`,
		`39: Property 'user' of BootCapturedUserContext keeps the authenticated user (Symfony\Component\Security\Core\User\UserInterface) across requests.`,
		`55: Property 'user' of LoopCapturedUserContext keeps the authenticated user (Symfony\Component\Security\Core\User\UserInterface) across requests.`,
		`56: Property 'token' of LoopCapturedUserContext keeps the security token (Symfony\Component\Security\Core\Authentication\Token\TokenInterface) across requests.`,
	}
	sort.Strings(want)
	if got := staleFindingMessages(t, code, ""); !reflect.DeepEqual(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestStaleDependency_LaravelCopiedAuthAndLoopOverwrite(t *testing.T) {
	code := `<?php
namespace App\Services;

final class CopiedAuthAndLoopService
{
    private mixed $copiedUserId;
    private string $overwrittenByFixedLoop;
    private ?string $keptAcrossPossiblyEmptyLoop;
    private ?string $extractedFromRequestLoop;

    public function __construct(array $maybeEmpty)
    {
        $auth = auth();
        $guard = $auth;
        $this->copiedUserId = $guard->id();

        $val = request('tenant');
        foreach (['fixed'] as $val) {
        }
        $this->overwrittenByFixedLoop = $val;

        $maybe = request('tenant');
        foreach ($maybeEmpty as $maybe) {
        }
        $this->keptAcrossPossiblyEmptyLoop = $maybe;

        foreach (request()->headers->all() as $headerVal) {
            $this->extractedFromRequestLoop = $headerVal[0] ?? null;
        }
    }
}
`
	want := []string{
		`15: Property 'copiedUserId' of CopiedAuthAndLoopService keeps a value from the authenticated user (auth()->id()) across requests.`,
		`25: Property 'keptAcrossPossiblyEmptyLoop' of CopiedAuthAndLoopService keeps a value from the HTTP request (request()) across requests.`,
		`28: Property 'extractedFromRequestLoop' of CopiedAuthAndLoopService keeps a value from the HTTP request (request()) across requests.`,
	}
	sort.Strings(want)
	if got := staleFindingMessages(t, code, FrameworkLaravel); !reflect.DeepEqual(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestStaleDependency_ConstructorExtractsFixture(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "test", "fixtures", "stale_constructor_extracts.php"))
	if err != nil {
		t.Fatal(err)
	}
	reported := map[int]bool{}
	for _, f := range runStaleVisitor(t, string(content), "", nil) {
		if f.Rule != symbol.RuleStaleDependency {
			t.Errorf("unexpected finding on line %d: %s", f.Line, f.Message)
		}
		reported[f.Line] = true
	}
	for i, line := range strings.Split(string(content), "\n") {
		if want := strings.HasSuffix(strings.TrimSpace(line), "// reported"); reported[i+1] != want {
			t.Errorf("line %d: reported = %v, want %v: %s", i+1, reported[i+1], want, strings.TrimSpace(line))
		}
	}
}
