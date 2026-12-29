<?php

namespace App\Services;

use Illuminate\Session\Store;
use Illuminate\Support\Facades\Auth;
use Symfony\Bundle\SecurityBundle\Security;
use Symfony\Component\HttpFoundation\RequestStack;
use Symfony\Component\HttpFoundation\Session\Session;

class KeepsConcreteSessions
{
    private Session $symfony; // reported
    private Store $laravel; // reported
}

class ExtractsInConstructor
{
    private $locale;
    private $userId;
    private $guardId;
    private $copiedId;
    private $lastItem;
    private $lastKey;
    private $fixed;
    private $fixedKey;
    private $resolver;
    private $lastName;
    private $loopedLocale;
    private $stack;
    private $firstLocale;
    private $lastUser;
    private $nothing;
    private $brokenLocale;
    private $adminId;

    public function __construct(RequestStack $requestStack, Security $security, bool $stop = false)
    {
        $this->locale = $requestStack->getCurrentRequest()?->getLocale(); // reported
        $this->userId = Auth::id(); // reported
        $this->adminId = Auth::guard('admin')->id(); // reported

        // The guard is still the current one through a copy
        $auth = auth();
        $guard = $auth;
        $this->guardId = $guard->id(); // reported
        $user = \Auth::user();
        $this->copiedId = $user->id; // reported

        // The values of a per-request iterable are per-request too
        foreach (session()->all() as $key => $item) {
            $this->lastItem = $item; // reported
        }
        $this->lastKey = $key; // reported

        foreach (request('people') as ['name' => $personName]) {
        }
        $this->lastName = $personName; // reported

        // A loop over the service itself keeps it in the local
        foreach ([$requestStack] as $requestStack) {
        }
        $this->loopedLocale = $requestStack->getCurrentRequest()?->getLocale(); // reported

        foreach ([$requestStack, null] as $maybe) {
            $this->firstLocale = $maybe?->getCurrentRequest()?->getLocale(); // reported
        }
        $this->nothing = $maybe?->getCurrentRequest()?->getLocale(); // not reported
        foreach ([$requestStack, null] as $broken) {
            if ($stop) {
                break;
            }
        }
        $this->brokenLocale = $broken?->getCurrentRequest()?->getLocale(); // reported
        foreach ([$requestStack, $security] as $source) {
        }
        $this->lastUser = $source->getUser(); // reported
        $service = request('tenant');
        foreach ([$requestStack] as $service) {
        }
        $this->stack = $service; // not reported

        // A loop over fixed values replaces what the locals held
        $value = request('tenant');
        $name = request('name');
        foreach (['a' => 'fixed'] as $name => $value) {
        }
        $this->fixed = $value; // not reported
        $this->fixedKey = $name; // not reported

        $this->resolver = fn () => Auth::user(); // not reported
    }
}
