<?php

namespace App\EventListener;

use Symfony\Component\EventDispatcher\EventSubscriberInterface;
use Symfony\Component\HttpKernel\Event\FinishRequestEvent;
use Symfony\Component\HttpKernel\Event\RequestEvent;
use Symfony\Component\HttpKernel\Event\ResponseEvent;
use Symfony\Component\HttpKernel\Event\TerminateEvent as Terminate;
use Symfony\Component\HttpKernel\KernelEvents;

// An end-of-request listener that empties a property drops the request's data before the next
// request (nelmio's ContentSecurityPolicyListener, scheb's TwoFactorProviderPreparationListener):
// that write is not reported, while the writes that store the data still are.
final class NonceListener implements EventSubscriberInterface
{
    private ?string $nonce = null;
    private ?array $sha = null;
    private ?object $token = null;
    private string $label = '';
    private bool $enabled = true;
    private int $count = 0;
    private static ?string $current = null;

    public static function getSubscribedEvents(): array
    {
        return [
            KernelEvents::REQUEST => 'onKernelRequest',
            KernelEvents::RESPONSE => 'onKernelResponse',
            KernelEvents::FINISH_REQUEST => 'onKernelFinishRequest',
            KernelEvents::TERMINATE => 'onKernelTerminate',
        ];
    }

    public function getNonce(): string
    {
        return $this->nonce = bin2hex(random_bytes(16));              // reported: stores the request's data
    }

    public function onKernelRequest(RequestEvent $event): void
    {
        $this->sha = [];                                              // reported: not an end-of-request event
        $this->token = $event->getRequest()->attributes->get('token'); // reported
    }

    public function onKernelResponse(ResponseEvent $event): void
    {
        if (!$event->isMainRequest()) {
            return;
        }
        $token = $this->token;
        $this->token = null;                                          // not reported: the end-of-request clear
        $this->nonce = null;                                          // not reported
        $this->sha = [];                                              // not reported
        $this->label = '';                                            // not reported
        self::$current = null;                                        // not reported
        $this->enabled = false;                                       // reported: switches a feature off for the next requests
        $this->count = 0;                                             // reported: 0 is a value, not an empty slot
        $this->label = 'done';                                        // reported: not an empty value
        $this->nonce = $event->getRequest()->headers->get('X-Nonce'); // reported: carries data
        $event->getRequest()->attributes->set('later', function (): void {
            $this->label = '';                                        // reported: a callback may run in another request
        });
        $later = fn () => $this->sha = [];                            // reported: an arrow function too
    }

    public function onKernelFinishRequest(FinishRequestEvent $event): void
    {
        $this->nonce = null;                                          // not reported
    }

    public function onKernelTerminate(Terminate $event): void
    {
        $this->sha = null;                                            // not reported: an aliased import
    }

    public function onCustom(ResponseEvent|RequestEvent $event): void
    {
        $this->nonce = null;                                          // reported: a union may be a request event
    }

    public function handle(?ResponseEvent $event = null): void
    {
        $this->nonce = null;                                          // reported: nullable, may be called directly
    }

    public function handleDefault(ResponseEvent $event = null): void
    {
        $this->nonce = null;                                          // reported: callable without an event
    }

    public function clearToken(): void
    {
        $this->token = null;                                          // reported: not a listener
    }
}
