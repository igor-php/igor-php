package auditor

import (
	"testing"

	"github.com/igor-php/igor-php/internal/config"
	"github.com/igor-php/igor-php/pkg/symbol"
)

// A dependency method that only changes the current request or its session, reached from the
// request stack, does not change the dependency: the request does not outlive the request. The
// object may be reached through a property of the request or held in a local variable. A local
// that may hold something else, or an object of the application, keeps the finding.
func TestResolveDependencyMutations_RequestScopedObjects(t *testing.T) {
	paths := writeFiles(t, t.TempDir(), map[string]string{
		"RequestStack.php": `<?php
namespace Symfony\Component\HttpFoundation;
use Symfony\Component\HttpFoundation\Session\SessionInterface;
class RequestStack {
    public function getCurrentRequest(): ?Request { return null; }
    public function getSession(): SessionInterface {}
}`,
		"Request.php": `<?php
namespace Symfony\Component\HttpFoundation;
class Request {
    public ParameterBag $attributes;
    public ParameterBag $cookies;
    public $query;
    public $legacy;
    public \App\Theme\Palette $palette;
    public object $payload;
}`,
		"ParameterBag.php": `<?php
namespace Symfony\Component\HttpFoundation;
class ParameterBag {
    public function set(string $key, mixed $value): void {}
    public function remove(string $key): void {}
}`,
		"SessionInterface.php": `<?php
namespace Symfony\Component\HttpFoundation\Session;
interface SessionInterface {
    public function set(string $name, mixed $value): void;
    public function remove(string $name): mixed;
}`,
		"Palette.php": `<?php
namespace App\Theme;
class Palette {
    public Shades $shades;
    private array $names = [];
    public function set(string $key, string $name): void { $this->names[$key] = $name; }
}`,
		"Shades.php": `<?php
namespace App\Theme;
class Shades {
    private array $levels = [];
    public function set(string $shade, int $level): void { $this->levels[$shade] = $level; }
}`,
		"PaletteRegistry.php": `<?php
namespace App\Theme;
class PaletteRegistry {
    private Palette $current;
    public function current(): Palette { return $this->current; }
}`,
		"ThemeContext.php": `<?php
namespace App\Theme;
use Symfony\Component\HttpFoundation\RequestStack;
class ThemeContext {
    public function __construct(private RequestStack $requestStack, private PaletteRegistry $registry, private array $palettes) {}
    public function setTheme(string $theme): void {
        $this->requestStack->getCurrentRequest()?->attributes->set('theme', $theme);
    }
    public function removeTheme(): void {
        $request = $this->requestStack->getCurrentRequest();
        $request->attributes->remove('theme');
        $request->cookies->remove('theme');
    }
    public function setQueryTheme(string $theme): void {
        $this->requestStack->getCurrentRequest()?->query->set('theme', $theme);
    }
    public function setRequestPalette(): void {
        $this->requestStack->getCurrentRequest()->palette->set('name', 'dark');
    }
    public function setLegacyTheme(): void {
        $request = $this->requestStack->getCurrentRequest();
        $request->legacy->set('theme', 'dark');
    }
    public function setPayloadTheme(): void {
        $request = $this->requestStack->getCurrentRequest();
        $request->payload->set('theme', 'dark');
    }
    public function setEitherTheme(bool $inSession): void {
        $holder = $this->requestStack->getCurrentRequest();
        if ($inSession) {
            $holder = $this->requestStack->getSession();
        }
        $holder->attributes->set('theme', 'dark');
    }
    public function setLoopedTheme(): void {
        $holder = $this->requestStack->getCurrentRequest();
        foreach ($this->palettes as $name) {
            $holder->attributes->set('theme', $name);
            $holder = $this->requestStack->getSession();
        }
    }
    public function setEachTheme(): void {
        foreach ($this->palettes as $name) {
            $request = $this->requestStack->getCurrentRequest();
            $request->attributes->set('theme', $name);
        }
    }
    public function setAccent(string $accent): void {
        $session = $this->requestStack->getSession();
        $session->set('accent', $accent);
    }
    public function setFont(string $font): void {
        $this->requestStack->getSession()->set('font', $font);
    }
    public function setContrast(bool $high): void {
        $bag = $this->registry->current();
        $bag = $this->requestStack->getSession();
        $bag->set('contrast', $high ? 'high' : 'low');
    }
    public function setPaletteName(bool $inSession): void {
        $target = $this->requestStack->getSession();
        if (!$inSession) {
            $target = $this->registry->current();
        }
        $target->set('name', 'dark');
    }
    public function setLoopedName(): void {
        $target = $this->requestStack->getSession();
        foreach ($this->palettes as $target) {
            $target->set('name', 'dark');
        }
    }
    public function setEachName(): void {
        $target = $this->requestStack->getSession();
        foreach ($this->palettes as $name) {
            $target->set('name', $name);
            $target = $this->registry->current();
        }
    }
    public function setSplitAccent(string $accent): void {
        [$session, $other] = [$this->requestStack->getSession(), null];
        $session->set('accent', $accent);
    }
    public function setSplitName(): void {
        $target = $this->requestStack->getSession();
        [$target, $other] = [$this->registry->current(), null];
        $target->set('name', 'dark');
    }
    public function setShade(): void {
        $this->registry->current()->shades->set('dark', 1);
    }
    public function setLocalShade(): void {
        $palette = $this->registry->current();
        $palette->shades->set('dark', 1);
    }
    public function setFallbackName(bool $inSession): void {
        $target = $this->registry->current();
        if ($inSession) {
            $target = $this->requestStack->getSession();
        }
        $target->set('name', 'dark');
    }
    public function setNameOn(Palette $target, bool $inSession): void {
        if ($inSession) {
            $target = $this->requestStack->getSession();
        }
        $target->set('name', 'dark');
    }
    public function setBoundName(Palette $palette): void {
        $target = $this->requestStack->getSession();
        $target = &$palette;
        $target->set('name', 'dark');
    }
    public function setRefName(Palette $palette): void {
        $target = &$palette;
        $target->set('name', 'dark');
    }
    public function setBoundSession(): void {
        $session = $this->requestStack->getSession();
        $target = &$session;
        $target = $this->registry->current();
        $session->set('name', 'dark');
    }
    public function setLoopBoundName(Palette $palette): void {
        $target = $this->requestStack->getSession();
        foreach ([1, 2] as $turn) {
            $target->set('name', 'dark');
            $target = &$palette;
        }
    }
}`,
		"ThemeController.php": `<?php
namespace App\Controller;
use App\Theme\Palette;
use App\Theme\ThemeContext;
class ThemeController {
    public function __construct(private ThemeContext $context, private Palette $palette) {}
    public function pick(): void { $this->context->setTheme('dark'); }
    public function unpick(): void { $this->context->removeTheme(); }
    public function queryTheme(): void { $this->context->setQueryTheme('dark'); }
    public function paintRequest(): void { $this->context->setRequestPalette(); }
    public function legacyTheme(): void { $this->context->setLegacyTheme(); }
    public function payloadTheme(): void { $this->context->setPayloadTheme(); }
    public function eitherTheme(): void { $this->context->setEitherTheme(false); }
    public function loopedTheme(): void { $this->context->setLoopedTheme(); }
    public function eachTheme(): void { $this->context->setEachTheme(); }
    public function accent(): void { $this->context->setAccent('teal'); }
    public function font(): void { $this->context->setFont('mono'); }
    public function contrast(): void { $this->context->setContrast(true); }
    public function rename(): void { $this->context->setPaletteName(false); }
    public function renameAll(): void { $this->context->setLoopedName(); }
    public function renameEach(): void { $this->context->setEachName(); }
    public function splitAccent(): void { $this->context->setSplitAccent('teal'); }
    public function renameSplit(): void { $this->context->setSplitName(); }
    public function shade(): void { $this->context->setShade(); }
    public function localShade(): void { $this->context->setLocalShade(); }
    public function fallback(): void { $this->context->setFallbackName(false); }
    public function paint(): void { $this->context->setNameOn($this->palette, false); }
    public function paintBound(): void { $this->context->setBoundName($this->palette); }
    public function paintRef(): void { $this->context->setRefName($this->palette); }
    public function renameBound(): void { $this->context->setBoundSession(); }
    public function paintLoopBound(): void { $this->context->setLoopBoundName($this->palette); }
}`,
	})
	aud := NewAuditor(config.Config{SafeNamespaces: []string{`Symfony\`}})
	// The request, its bags, the session and the palettes are no services of the container
	shared := map[string]symbol.SymfonyService{}
	for _, class := range []string{`Symfony\Component\HttpFoundation\RequestStack`, `App\Theme\PaletteRegistry`, `App\Theme\ThemeContext`, `App\Controller\ThemeController`} {
		shared[class] = symbol.SymfonyService{Class: class, Shared: true}
	}
	aud.Symfony = &SymfonyBridge{Container: &symbol.SymfonyContainer{Definitions: shared}, ClassToFile: map[string]string{
		`Symfony\Component\HttpFoundation\RequestStack`:             paths["RequestStack.php"],
		`Symfony\Component\HttpFoundation\Request`:                  paths["Request.php"],
		`Symfony\Component\HttpFoundation\ParameterBag`:             paths["ParameterBag.php"],
		`Symfony\Component\HttpFoundation\Session\SessionInterface`: paths["SessionInterface.php"],
		`App\Theme\Palette`:              paths["Palette.php"],
		`App\Theme\Shades`:               paths["Shades.php"],
		`App\Theme\PaletteRegistry`:      paths["PaletteRegistry.php"],
		`App\Theme\ThemeContext`:         paths["ThemeContext.php"],
		`App\Controller\ThemeController`: paths["ThemeController.php"],
	}}
	var results []symbol.AuditStatus
	for _, name := range []string{"ThemeController.php", "ThemeContext.php", "PaletteRegistry.php", "Palette.php", "Shades.php"} {
		findings, err := aud.Audit(paths[name], nil)
		if err != nil {
			t.Fatal(err)
		}
		results = append(results, symbol.AuditStatus{FilePath: paths[name], Findings: findings})
	}
	cases := []dependencyCallCase{
		{"pick", callDropped, "", "setTheme() sets an attribute of the current request"},
		{"unpick", callDropped, "", "removeTheme() changes the current request, held in a local"},
		{"queryTheme", callDropped, "", "setQueryTheme() fills the query bag, which the request declares without a type before Symfony 7"},
		{"eachTheme", callDropped, "", "setEachTheme() fills the attributes of the request, held in a local of its loop"},
		{"accent", callDropped, "", "setAccent() writes to the session, held in a local"},
		{"font", callDropped, "", "setFont() writes to the session"},
		{"contrast", callDropped, "", "setContrast() replaces the palette its local held with the session before writing"},
		{"splitAccent", callDropped, "", "setSplitAccent() writes to the session, which a destructuring took out of an array literal"},

		{"paintRequest", callError, "", "setRequestPalette() writes to a palette of the application, which a property of the request holds"},
		{"legacyTheme", callError, "", "setLegacyTheme() writes to what the request holds in a property without a type"},
		{"payloadTheme", callError, "", "setPayloadTheme() writes to what the request holds in a property typed object"},
		{"eitherTheme", callError, "", "setEitherTheme() reads a property of a local holding the request or the session: its class is not known"},
		{"loopedTheme", callError, "", "setLoopedTheme() reads a property of a local that holds the session from the second turn of its loop"},
		{"rename", callError, "", "setPaletteName() writes to a local that may hold the current palette"},
		{"renameAll", callError, "", "setLoopedName() writes to each of its palettes, through a local that held the session"},
		{"renameEach", callError, "", "setEachName() writes to the current palette from the second turn of its loop"},
		{"renameSplit", callError, "", "setSplitName() writes to the palette a destructuring put in its local"},
		{"shade", callError, "", "setShade() changes the shades of the palette its registry holds"},
		{"localShade", callError, "", "setLocalShade() changes the shades of the palette its registry holds, through a local"},
		{"fallback", callError, "", "setFallbackName() writes to a local that holds the current palette unless a branch replaces it"},
		{"paint", callError, "", "setNameOn() writes to the palette it is given, the controller's own, unless a branch replaces it"},
		{"paintBound", callError, "", "setBoundName() binds its local by reference to the palette it is given before writing"},
		{"paintRef", callError, "", "setRefName() writes to the palette it is given through a reference to it"},
		{"renameBound", callError, "", "setBoundSession() replaces the session with the current palette through a reference to its local"},
		{"paintLoopBound", callError, "", "setLoopBoundName() binds its local to the palette it is given at the end of its loop"},
	}
	before := injectedMutations(results[0].Findings)
	for _, c := range cases {
		if !before[c.method] {
			t.Errorf("%s: expected the name-based finding before the method is read", c.method)
		}
	}

	aud.ResolveDependencyMutations(results)

	var findings []symbol.Finding
	for _, r := range results {
		findings = append(findings, r.Findings...)
	}
	assertDependencyCalls(t, findings, "ThemeController", cases)
}
