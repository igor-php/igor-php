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

function app_helper(string $tenant): void
{
    global $helperTenant;
    $helperTenant = $tenant; // reported: a plain function writes the global scope too
}
