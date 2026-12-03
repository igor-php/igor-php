<?php

namespace App\EventListener;

use Symfony\Component\HttpKernel\Event\RequestEvent;
use Symfony\Component\HttpKernel\Event\ResponseEvent;

// State filled during a request and emptied by the class's own kernel.response listener on every
// path: still reported, as a warning (a Messenger or console worker never empties it).
final class CspListener
{
    private ?string $nonce = null;
    private ?array $sha = null;
    private ?string $style = null;
    private ?string $kept = null;
    private ?string $late = null;
    private ?string $refilled = null;
    private ?string $maybe = null;
    private static array $seen = [];

    public function onKernelRequest(RequestEvent $event): void
    {
        $this->sha = [];                                              // warning
    }

    public function getNonce(): string
    {
        return $this->nonce = bin2hex(random_bytes(8));               // warning
    }

    public function addSha(string $sha): void
    {
        $this->sha[] = $sha;                                          // warning
    }

    public function setStyle(string $style): void
    {
        $this->style = $style;                                        // error: not emptied on the redirect path
    }

    public function keep(string $value): void
    {
        $this->kept = $value;                                         // error: emptied only under a condition
    }

    public function setLate(string $value): void
    {
        $this->late = $value;                                         // error: an early return skips the clear
    }

    public function setRefilled(string $value): void
    {
        $this->refilled = $value;                                     // error: the listener fills it again
    }

    public function setMaybe(string $value): void
    {
        $this->maybe = $value;                                        // error: refilled under a condition
    }

    public function see(string $id): void
    {
        self::$seen[$id] = true;                                      // warning: a static emptied by the listener
    }

    public function onKernelResponse(ResponseEvent $event): void
    {
        if (!$event->isMainRequest()) {
            return;
        }

        if ($event->getResponse()->isRedirection()) {
            $this->nonce = null;
            $this->sha = null;
            self::$seen = [];
            return;
        }

        if ($event->getRequest()->isXmlHttpRequest()) {
            $this->kept = null;
        }

        $this->nonce = null;
        $this->sha = null;
        $this->style = null;
        self::$seen = [];
        $this->refilled = null;
        $this->refilled = $event->getRequest()->attributes->get('token'); // error
        $this->maybe = null;
        if ($event->getRequest()->isSecure()) {
            $this->maybe = 'secure';                                  // error
        }

        if ($event->getResponse()->isEmpty()) {
            return;
        }

        $this->late = null;
    }
}

// The same writes without any end-of-request listener stay errors.
final class PlainHolder
{
    private ?string $nonce = null;

    public function getNonce(): string
    {
        return $this->nonce = bin2hex(random_bytes(8));               // error
    }

    public function clear(?ResponseEvent $event = null): void
    {
        $this->nonce = null;
    }
}
