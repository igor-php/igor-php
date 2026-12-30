<?php

namespace App\EventListener;

use Doctrine\ORM\EntityManagerInterface;
use Symfony\Component\HttpFoundation\Request;
use Symfony\Component\HttpFoundation\Response;
use Symfony\Component\HttpKernel\Event\RequestEvent;

/** The lines marked "reported" may keep an entry for the life of the worker, the others cannot. */
final class WeakMaps
{
    private \WeakMap $contexts;
    private ?\WeakMap $responses = null;
    private static \WeakMap $shared;
    private \SplObjectStorage $storage;
    private array $list = [];

    public function __construct(private EntityManagerInterface $em)
    {
        $this->contexts = new \WeakMap();
    }

    public function requestKey(Request $request, string $context): void
    {
        $this->contexts[$request] = $context;
        $this->contexts[$request]['host'] = $context;
        $this->contexts[$request] = [...$this->contexts[$request] ?? [], $context];
        self::$shared[$request] ??= $context;
        unset($this->contexts[$request]);
    }

    public function eventKey(RequestEvent $event, Response $response): void
    {
        $this->contexts[$event] = true;
        $this->contexts[$event->getRequest()] = $this->context();
        $this->responses[$response] ??= false;
    }

    public function localKey(RequestEvent $event): void
    {
        $request = $event->getRequest();
        $this->contexts[$request] = true;
    }

    public function localKeyChanged(RequestEvent $event, bool $main): void
    {
        $key = $event->getRequest();
        if ($main) {
            $key = $this->em;
        }
        $this->contexts[$key] = true; // reported
    }

    public function closureKey(Request $request): \Closure
    {
        return function (object $request): void {
            $this->contexts[$request] = true; // reported: another $request
        };
    }

    public function replaced(): void
    {
        $this->responses = new \WeakMap();
    }

    public function serviceKey(string $sql): void
    {
        $this->contexts[$this->em][] = $sql; // reported: the entity manager lives as long as the worker
    }

    public function selfKey(string $value): void
    {
        $this->contexts[$this] = $value; // reported
    }

    public function unknownKey(object $key, $other): void
    {
        $this->contexts[$key] = true; // reported
        $this->contexts[$other] = true; // reported
        unset($this->contexts[$key]); // reported
    }

    public function changedKey(Request $request): void
    {
        $request = $this->em;
        $this->contexts[$request] = true; // reported
    }

    public function valueHoldsItsKey(Request $request, RequestEvent $event): void
    {
        $this->contexts[$request] = $request; // reported
        $this->contexts[$request] = static fn () => $request->getUri(); // reported
        $this->contexts[$request] = new Context($request); // reported
        $this->contexts[$event->getRequest()] = $event; // reported
    }

    public function anotherMap(Request $request, \WeakMap $map): void
    {
        $this->responses = $map; // reported
        $this->storage[$request] = true; // reported
        $this->list[$request->getUri()] = true; // reported
    }

    public function valueBuiltFromItsKey(Request $request, RequestEvent $event, Context $unknown, string $name): void
    {
        $context = new Context($request);
        $this->contexts[$request] = $context; // reported
        $wrapper = [$context];
        $this->contexts[$request] = $wrapper; // reported
        $filled = new Context($name);
        $filled->setRequest($request);
        $this->contexts[$request] = $filled; // reported
        $this->contexts[$request] = $unknown; // reported: it may refer to the request
        $current = $event->getRequest();
        $this->contexts[$current] = new Context($event); // reported
        $this->contexts[$request] = $unknown->isMain() || !$request->isSecure();
        $this->contexts[$request] = 'host-'.$request->getHost();
        $plain = new Context($name);
        $this->contexts[$request] = $plain;
    }

    public function keyReplacedByReference(Request $request, string $sql): void
    {
        $alias = &$request;
        $alias = $this->em;
        $this->contexts[$request][] = $sql; // reported
    }

    public function closures(Request $request, string $name): void
    {
        $this->contexts[$request] = static fn () => !$request->isSecure(); // reported
        $this->contexts[$request] = static fn () => $this->contexts[$request]; // reported
        $this->contexts[$request] = static function () use ($request) { return 1; }; // reported
        $this->contexts[$request] = static fn (Request $other) => $other->getHost().$name;
        $this->contexts[$request] = static function (Request $request) { return $request->getHost(); };
    }

    public function referenceOfAnotherFunction(Request $request): void
    {
        $read = static function (object $request) { $alias = &$request; return $alias; };
        $this->contexts[$request] = true;
    }

    public function referenceCapturedByAClosure(Request $request): void
    {
        $replace = function () use (&$request) { $request = $this->em; };
        $replace();
        $this->contexts[$request] = true; // reported
    }

    public function keyReplacedInAForeach(Request $request): void
    {
        foreach ([&$request] as &$item) {
            $item = $this->em;
        }
        $this->contexts[$request] = true; // reported
    }

    public function gettersOfEachOther(): void
    {
        $parent = $child->getParent();
        $child = $parent->getChild();
        $this->contexts[$child] = true; // reported
    }

    public function eitherType(RequestEvent $event): void
    {
        $this->contexts[$event->eventOrManager()] = true; // reported
    }
}
