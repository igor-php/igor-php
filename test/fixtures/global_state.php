<?php

namespace App\Service;

use Locale as IcuLocale;

class TenantContext
{
    public function viaGlobalsArray(string $tenant): void
    {
        $GLOBALS['tenant'] = $tenant; // reported
        $GLOBALS['config']['locale'] = 'fr'; // reported
    }

    public function viaGlobalKeyword(string $tenant): void
    {
        global $currentTenant, $requestCount;
        $currentTenant = $tenant; // reported
        $requestCount++; // reported
        $local = $tenant; // not reported: a local variable
    }

    public function readsOnly(): ?string
    {
        global $currentTenant;
        $copy = $GLOBALS['tenant'] ?? null; // not reported: a read

        return $currentTenant ?? $copy;
    }

    public function closureScope(): void
    {
        $f = function () {
            global $inner;
            $inner = 1; // reported: the closure writes the global
        };
        $inner = 2; // not reported: the method's own local, not the closure's global
        $f();
    }

    public function changeIcuLocale(string $locale): void
    {
        \Locale::setDefault($locale); // reported
        IcuLocale::setDefault($locale); // reported, through the import
        locale_set_default($locale); // reported
        $current = \Locale::getDefault(); // not reported: a read
    }

    public function ignored(): void
    {
        // @igor-ignore
        $GLOBALS['ignored'] = true;
    }

    public function reset(): void
    {
        $GLOBALS['tenant'] = null; // not reported: the cleanup
    }
}

class TenantCache
{
    private array $items = [];

    public function clear(string $tenant): void
    {
        global $lastTenant;
        [$this->items, $lastTenant] = [[], $tenant]; // reported once: the global, not the emptied property
    }
}

final readonly class ReadonlyTenantContext
{
    public function __construct(string $tenant)
    {
        $GLOBALS['tenant'] = $tenant; // reported: the global outlives this readonly object
    }
}

class ScopeEdgeCases
{
    public function destructuring(string $tenant): void
    {
        global $currentTenant;
        [$currentTenant] = [$tenant]; // reported: a destructuring into a global
    }

    public function nestedFunction(string $tenant): void
    {
        global $outerTenant;
        $helper = static fn (string $x): string => strtoupper($x);
        $outerTenant = $helper($tenant); // reported: the arrow function did not drop the binding
    }

    public function arrowFunctionCapturesByValue(): callable
    {
        global $counter;

        return fn () => $counter++; // not reported: the arrow function increments its own copy
    }

    public function unsetDropsTheBinding(): void
    {
        global $detached;
        unset($detached);
        $detached = 1; // not reported: a local again
    }

    public function conditionalUnsetKeepsTheBinding(bool $detach, string $tenant): void
    {
        global $maybeDetached;
        if ($detach) {
            unset($maybeDetached);
        }
        $maybeDetached = $tenant; // reported: the unset may not have run
    }
}

function app_helper(string $tenant): void
{
    global $helperTenant;
    $helperTenant = $tenant; // reported: a plain function writes the global scope too

    function nested_helper(): void
    {
    }

    $helperTenant .= '!'; // reported: declaring a nested function does not drop the binding
}

class CallableEdgeCases
{
    public function referenceCapture(string $tenant): void
    {
        global $byReference, $byValue;
        (function () use (&$byReference, $byValue, $tenant): void {
            $byReference = $tenant; // reported: captured by reference, the closure writes the global
            $byValue = $tenant; // not reported: the closure writes its own copy
        })();
    }

    public function callables(): array
    {
        return [\Locale::setDefault(...), locale_set_default(...)]; // not reported: nothing is called
    }
}

class ReferenceEdgeCases
{
    public function entryReference(string $tenant): void
    {
        global $bound;
        $GLOBALS['tenant'] = &$tenant; // reported: ReferenceEdgeCases::entryReference()
        $bound['tenant'] = &$tenant; // reported: ReferenceEdgeCases::entryReference()
    }

    public function rebinding(): void
    {
        global $rebound;
        $local = 1;
        $rebound = &$local; // not reported: $rebound is now another name of $local
        $rebound = 5; // not reported: writes $local
    }

    public function conditionalRebinding(bool $rebind): void
    {
        global $maybeRebound;
        $local = 1;
        if ($rebind) {
            $maybeRebound = &$local;
        }
        $maybeRebound = 5; // reported: ReferenceEdgeCases::conditionalRebinding()
    }

    public function aliasOfAGlobal(string $tenant): void
    {
        $alias = &$GLOBALS['tenant'];
        $alias = $tenant; // reported: ReferenceEdgeCases::aliasOfAGlobal()
    }
}

$GLOBALS['booted'] = true; // not reported: runs once, at boot
(function (): void {
    $GLOBALS['booted'] = true; // not reported: called right here, at boot
})();

Route::get('/', function (): void {
    $GLOBALS['tenant'] = 1; // reported: a closure
});

\frankenphp_handle_request(static function (): void {
    global $handled;
    $handled++; // reported: a closure
    array_map(function (): void {
        $GLOBALS['tenant'] = 1; // reported: a closure
    }, [1]);
});

Route::get('/arrow', fn () => $GLOBALS['tenant'] = 1); // reported: a closure
