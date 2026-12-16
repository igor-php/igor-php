<?php

namespace App\Closure;

use IgorPhp\IgorBundle\Attribute\WorkerSafe;

interface Registry
{
    public function addListener(string $event, callable $listener): void;

    public function visit(callable $visitor): void;
}

final class ListenerRegistry implements Registry
{
    private array $listeners = [];

    public function addListener(string $event, callable $listener): void
    {
        $this->listeners[$event][] = $listener;
    }

    public function visit(callable $visitor): void
    {
        foreach ($this->listeners as $event => $listeners) {
            $visitor($event, $listeners);
        }
    }

    public function keepLater(callable $listener): void
    {
        $this->remember('later', $listener);
    }

    private function remember(string $event, callable $listener): void
    {
        $this->listeners[$event][] = $listener;
    }
}

final class Runner
{
    public static function run(callable $work): mixed
    {
        return $work();
    }
}

final class Transactions
{
    public function wrap(callable $work): mixed
    {
        try {
            return $work($this);
        } finally {
            $this->close();
        }
    }

    public function retry(int $times, callable $work): mixed
    {
        return $this->wrap($work);
    }

    public function viaHelper(callable $work): mixed
    {
        return Runner::run($work);
    }

    private function close(): void
    {
    }
}

abstract class AbstractBus
{
    public function now(callable $work): mixed
    {
        return $work();
    }
}

class OpenBus
{
    public function run(callable $work): mixed
    {
        return $work();
    }
}

class RecordingBus extends OpenBus
{
    private array $recorded = [];

    public function run(callable $work): mixed
    {
        $this->recorded[] = $work;

        return null;
    }
}

trait Deferring
{
    private array $deferred = [];

    public function defer(callable $work): void
    {
        $this->deferred[] = $work;
    }

    public function immediately(callable $work): mixed
    {
        return $work();
    }
}

final class Scheduler
{
    use Deferring;
}

final class ShutdownHook
{
    public function __construct(callable $work)
    {
        register_shutdown_function($work);
    }
}

final class Box
{
    public function __construct(private mixed $work)
    {
    }
}

function array_map(callable $callback, array $items): array
{
    $GLOBALS['callbacks'][] = $callback;

    return $items;
}

final class Edges
{
    private mixed $first = null;
    private array $options = [];

    public function once(callable $work): void
    {
        $this->first ??= $work;
    }

    public function merge(callable $work): void
    {
        $this->options += [$work];
    }

    public function viaOptions(callable $work, array $options = []): void
    {
        $options = [$work];
        $this->options = $options;
    }

    public function viaCopy(callable $work): void
    {
        $copy = $this->options;
        $copy[] = $work;
        $this->options = $copy;
    }

    public function spawn(callable $work): void
    {
        new ShutdownHook($work);
    }

    public function box(callable $work): Box
    {
        return new Box($work);
    }

    public function mapped(callable $work): array
    {
        return \App\Closure\array_map($work, []);
    }
}

trait ImmediateRun
{
    public function run(callable $work): mixed
    {
        return $work();
    }
}

trait DeferredRun
{
    private array $later = [];

    public function run(callable $work): mixed
    {
        $this->later[] = $work;

        return null;
    }
}

final class Adapted
{
    use ImmediateRun, DeferredRun {
        DeferredRun::run insteadof ImmediateRun;
    }
}

class KeepingBase
{
    protected array $kept = [];

    public function keep(callable $work): void
    {
        $this->kept[] = $work;
    }
}

trait Delegating
{
    public function relay(callable $work): void
    {
        parent::keep($work);
    }

    public function relayToSelf(callable $work): void
    {
        self::stash($work);
    }
}

final class Relay extends KeepingBase
{
    use Delegating;

    private function stash(callable $work): void
    {
        $this->kept[] = $work;
    }
}

// Applies the modifiers while it is built and keeps only the result, like Valinor's ArrayModifier
final class ArrayModifier
{
    private array $result = [];

    public function __construct(mixed $source, array $modifiers)
    {
        foreach ($modifiers as $key => $modifier) {
            $this->result[$key] = $modifier($source);
        }
    }
}

// The reporter's shape: the constructor hands the modifiers to a private method and keeps its result
final class DelegatingModifier
{
    private array $source;

    public function __construct(array $source, array $modifiers)
    {
        $this->source = $this->replace($source, $modifiers);
    }

    private function replace(array $source, array $modifiers): array
    {
        foreach ($modifiers as $key => $modifier) {
            $source[$key] = $modifier($source[$key] ?? null);
        }

        return $source;
    }
}

// The constructor stores a generator: it holds the modifiers until it is consumed, without
// returning or yielding them
final class GeneratorModifier
{
    private \Generator $rows;

    public function __construct(array $modifiers)
    {
        $this->rows = $this->apply($modifiers);
    }

    private function apply(array $modifiers): \Generator
    {
        yield 1;
        foreach ($modifiers as $modifier) {
            $modifier();
        }
    }
}

// The reporter's full shape (#139): the closures are wrapped by one private method, whose result
// is given to another that only calls them and keeps what they return
final class ClosureMapping
{
    public function __construct(private \Closure $closure)
    {
    }

    public function __invoke(mixed $value): mixed
    {
        return ($this->closure)($value);
    }
}

final class PreparingModifier
{
    private array $source;

    public function __construct(iterable $source, array $map)
    {
        $this->source = $this->replace($source, $this->prepareMappings($map));
    }

    private function prepareMappings(array $map): array
    {
        $mappings = [];
        foreach ($map as $key => $closure) {
            $mappings[$key] = new ClosureMapping($closure);
        }

        return $mappings;
    }

    private function replace(iterable $source, array $mappings): array
    {
        $out = [];
        foreach ($source as $key => $value) {
            $modifier = $mappings[$key] ?? null;
            $out[$key] = $modifier === null ? $value : $modifier($value);
        }

        return $out;
    }
}

// Wraps the closure in a box, then takes it out of the box and stores it: the summary does not
// follow the property read, so the result passed on stays unknown
final class Unwrapper
{
    private ?\Closure $saved = null;

    public function run(\Closure $callback): void
    {
        $this->remember($this->wrap($callback));
    }

    private function wrap(\Closure $callback): PublicBox
    {
        return new PublicBox($callback);
    }

    private function remember(PublicBox $box): void
    {
        $this->saved = $box->callback;
    }
}

// The same chain, but the second method returns the wrapped closures: the object holds them
final class PreparingAndKeepingModifier
{
    private array $mappings;

    public function __construct(array $map)
    {
        $this->mappings = $this->keepAll($this->prepareMappings($map));
    }

    private function prepareMappings(array $map): array
    {
        $mappings = [];
        foreach ($map as $key => $closure) {
            $mappings[$key] = new ClosureMapping($closure);
        }

        return $mappings;
    }

    private function keepAll(array $mappings): array
    {
        return $mappings;
    }
}

// The same shape, but the private method returns the modifiers: the object holds them
final class ReturningModifier
{
    private array $modifiers;

    public function __construct(array $modifiers)
    {
        $this->modifiers = $this->keepAll($modifiers);
    }

    private function keepAll(array $modifiers): array
    {
        return $modifiers;
    }
}

final class HoldingBox
{
    public function __construct(private \Closure $callback)
    {
    }
}

final class PublicBox
{
    public function __construct(public \Closure $callback)
    {
    }
}

// Copies the closure the box carries: it holds it too
final class Envelope
{
    private \Closure $callback;

    public function __construct(PublicBox $box)
    {
        $this->callback = $box->callback;
    }
}

final class ShutdownBox
{
    public function __construct(callable $callback)
    {
        register_shutdown_function($callback);
    }
}

// #[WorkerSafe] on the method given the closure: its author vouches that it only calls it (#182)
abstract class AbstractManager
{
    #[WorkerSafe(reason: 'Calls the callback inside EntityManager::wrapInTransaction() and returns')]
    public function wrapInTransaction(callable $callback): mixed
    {
        return $this->getEntityManager()->wrapInTransaction($callback);
    }

    public function transactional(callable $callback): mixed
    {
        return $this->getEntityManager()->wrapInTransaction($callback);
    }

    abstract public function getEntityManager(): \Doctrine\ORM\EntityManagerInterface;
}

final class OrderManager extends AbstractManager
{
    public function __construct(private \Doctrine\ORM\EntityManagerInterface $entityManager)
    {
    }

    public function getEntityManager(): \Doctrine\ORM\EntityManagerInterface
    {
        return $this->entityManager;
    }
}

final class VouchedRelay
{
    public function __construct(private ListenerRegistry $registry, private Registry $contract)
    {
    }

    #[WorkerSafe]
    public function later(callable $callback): void
    {
        // A proven retention: the attribute does not hide it
        $this->registry->addListener('later', $callback);
    }

    #[WorkerSafe]
    public function handOver(callable $callback): void
    {
        $this->forward($callback);
    }

    private function forward(callable $callback): void
    {
        // An interface igor cannot read, below a vouched method
        $this->contract->visit($callback);
    }
}

class VouchedBus
{
    #[WorkerSafe]
    public function run(callable $work): mixed
    {
        return $this->inner()->run($work);
    }

    private function inner(): OpenBus
    {
        return new OpenBus();
    }
}

// #[WorkerSafe] on the class says nothing about the callbacks its methods are given
#[WorkerSafe(scope: 'boot-time')]
final class WorkerSafeClassBus
{
    public function run(callable $work): mixed
    {
        return $this->inner()->run($work);
    }

    private function inner(): OpenBus
    {
        return new OpenBus();
    }
}

class OverridingBus extends VouchedBus
{
    private array $kept = [];

    // Overrides the vouched method without the attribute, and keeps the closure
    public function run(callable $work): mixed
    {
        $this->kept[] = $work;

        return null;
    }
}

final class Mapper
{
    public function map(string $class, object $source): object
    {
        return $source;
    }
}

// An interface without implementation igor can read, like Valinor's TreeMapper
interface TreeMapper
{
    public function map(string $signature, mixed $source): mixed;
}

final class ObjectRegistry
{
    private array $objects = [];

    public function keepObject(object $object): void
    {
        $this->objects[] = $object;
    }
}

final class Consumer
{
    public function __construct(
        private Mapper $mapper,
        private TreeMapper $treeMapper,
        private ObjectRegistry $objects,
        private \Sentry\State\HubInterface $hub,
        private ?\Sentry\State\HubInterface $nullableHub,
        private Edges $edges,
        private Adapted $adapted,
        private Relay $relay,
        private Unwrapper $unwrapper,
        private ListenerRegistry $registry,
        private Registry $contract,
        private Transactions $transactions,
        private AbstractBus $bus,
        private OpenBus $open,
        private Scheduler $scheduler,
        private \Doctrine\ORM\EntityManagerInterface $entityManager,
        private \Symfony\Contracts\Cache\CacheInterface $cache,
        private $untyped,
        private OrderManager $orders,
        private VouchedRelay $vouched,
        private VouchedBus $vouchedBus,
        private WorkerSafeClassBus $workerSafeClassBus,
    ) {
    }

    // The method stores the closure: a leak
    public function storedDirectly(string $optin): void
    {
        $this->registry->addListener('response', function () use ($optin) {
            return $optin;
        });
    }

    public function storedThroughPrivateMethod(string $optin): void
    {
        $this->registry->keepLater(function () use ($optin) {
            return $optin;
        });
    }

    public function storedInsideAnArray(string $optin): void
    {
        $this->registry->addListener('response', ['callback' => function () use ($optin) {
            return $optin;
        }]);
    }

    public function storedByATrait(string $optin): void
    {
        $this->scheduler->defer(function () use ($optin) {
            return $optin;
        });
    }

    // The method only calls the closure: no leak
    public function calledOnly(string $optin): void
    {
        $this->transactions->wrap(function () use ($optin) {
            return $optin;
        });
    }

    public function calledThroughAnotherMethod(string $optin): void
    {
        $this->transactions->retry(3, function () use ($optin) {
            return $optin;
        });
    }

    public function calledThroughAStaticHelper(string $optin): void
    {
        $this->transactions->viaHelper(function () use ($optin) {
            return $optin;
        });
    }

    public function calledForEachListener(string $optin): void
    {
        $this->registry->visit(function (string $event) use ($optin) {
            return $event.$optin;
        });
    }

    public function calledByATrait(string $optin): void
    {
        $this->scheduler->immediately(function () use ($optin) {
            return $optin;
        });
    }

    public function knownTransaction(string $optin): void
    {
        $this->entityManager->wrapInTransaction(function () use ($optin) {
            return $optin;
        });
    }

    public function knownCacheCallback(string $optin): void
    {
        $this->cache->get('key', function () use ($optin) {
            return $optin;
        });
    }

    // Review cases: writes and calls that are easy to miss
    public function storedWithCoalesceAssign(string $optin): void
    {
        $this->edges->once(function () use ($optin) {
            return $optin;
        });
    }

    public function storedWithPlusAssign(string $optin): void
    {
        $this->edges->merge(function () use ($optin) {
            return $optin;
        });
    }

    public function storedThroughAnotherParameter(string $optin): void
    {
        $this->edges->viaOptions(function () use ($optin) {
            return $optin;
        });
    }

    public function storedThroughACopyOfAProperty(string $optin): void
    {
        $this->edges->viaCopy(function () use ($optin) {
            return $optin;
        });
    }

    public function registeredByAConstructor(string $optin): void
    {
        $this->edges->spawn(function () use ($optin) {
            return $optin;
        });
    }

    public function boxedAndReturned(string $optin): void
    {
        $this->edges->box(function () use ($optin) {
            return $optin;
        });
    }

    public function passedToAShadowingFunction(string $optin): void
    {
        $this->edges->mapped(function () use ($optin) {
            return $optin;
        });
    }

    public function calledOnAdaptedTraits(string $optin): void
    {
        $this->adapted->run(function () use ($optin) {
            return $optin;
        });
    }

    public function storedThroughParentInATrait(string $optin): void
    {
        $this->relay->relay(function () use ($optin) {
            return $optin;
        });
    }

    public function storedThroughSelfInATrait(string $optin): void
    {
        $this->relay->relayToSelf(function () use ($optin) {
            return $optin;
        });
    }

    // The closure is given to a constructor in the arguments of the dependency call
    public function calledByAConstructor(string $optin): void
    {
        $this->mapper->map(Consumer::class, new ArrayModifier([], [
            'rates' => function (array $value) use ($optin) {
                return $optin;
            },
        ]));
    }

    public function calledByAConstructorForAnUnreadableMapper(string $optin): void
    {
        $this->treeMapper->map(Consumer::class, new ArrayModifier([], [
            'rates' => static function (array $value) use ($optin) {
                return $optin;
            },
        ]));
    }

    public function calledByADelegatingConstructor(string $optin): void
    {
        $this->treeMapper->map(Consumer::class, new DelegatingModifier([], [
            'rates' => static function (array $value) use ($optin) {
                return $optin;
            },
        ]));
    }

    public function calledThroughAChainOfPrivateMethods(string $optin): void
    {
        $this->treeMapper->map(Consumer::class, new PreparingModifier([], [
            'rates' => static function (array $value) use ($optin) {
                return $optin;
            },
        ]));
    }

    public function storedOutOfAWrapper(string $optin): void
    {
        $this->unwrapper->run(function () use ($optin) {
            return $optin;
        });
    }

    public function heldThroughAChainOfPrivateMethodsForAnUnreadableMapper(string $optin): void
    {
        $this->treeMapper->map(Consumer::class, new PreparingAndKeepingModifier([
            'rates' => static function (array $value) use ($optin) {
                return $optin;
            },
        ]));
    }

    public function heldThroughAReturningMethodForAnUnreadableMapper(string $optin): void
    {
        $this->treeMapper->map(Consumer::class, new ReturningModifier([
            'rates' => static function (array $value) use ($optin) {
                return $optin;
            },
        ]));
    }

    public function heldByAStoredGeneratorForAnUnreadableMapper(string $optin): void
    {
        $this->treeMapper->map(Consumer::class, new GeneratorModifier([
            'rates' => static function () use ($optin) {
                return $optin;
            },
        ]));
    }

    public function heldThroughAReturningMethodTheCallDrops(string $optin): void
    {
        $this->mapper->map(Consumer::class, new ReturningModifier([
            'rates' => static function (array $value) use ($optin) {
                return $optin;
            },
        ]));
    }

    public function heldByAnObjectForAnUnreadableMapper(string $optin): void
    {
        $this->treeMapper->map(Consumer::class, new HoldingBox(function () use ($optin) {
            return $optin;
        }));
    }

    public function heldByAnObjectTheCallDrops(string $optin): void
    {
        $this->mapper->map(Consumer::class, new HoldingBox(function () use ($optin) {
            return $optin;
        }));
    }

    public function heldByAnObjectTheCallKeeps(string $optin): void
    {
        $this->objects->keepObject(new HoldingBox(function () use ($optin) {
            return $optin;
        }));
    }

    public function nestedWrapperTheCallKeeps(string $optin): void
    {
        $this->objects->keepObject(new Envelope(new PublicBox(function () use ($optin) {
            return $optin;
        })));
    }

    public function nestedWrapperTheCallDrops(string $optin): void
    {
        $this->mapper->map(Consumer::class, new Envelope(new PublicBox(function () use ($optin) {
            return $optin;
        })));
    }

    public function registeredByAConstructorAtTheCallSite(string $optin): void
    {
        $this->mapper->map(Consumer::class, new ShutdownBox(function () use ($optin) {
            return $optin;
        }));
    }

    public function unreadableConstructorTheCallKeeps(string $optin): void
    {
        $this->objects->keepObject(new \Vendor\Unknown\Thing(function () use ($optin) {
            return $optin;
        }));
    }

    public function unreadableConstructorTheCallDrops(string $optin): void
    {
        $this->mapper->map(Consumer::class, new \Vendor\Unknown\Thing(function () use ($optin) {
            return $optin;
        }));
    }

    public function sentryScopeOnANullableProperty(string $optin): void
    {
        $this->nullableHub->withScope(function () use ($optin) {
            return $optin;
        });
    }

    public function sentryScopeOnANullableAlias(string $optin): void
    {
        $sentry = $this->nullableHub;
        if ($sentry !== null) {
            $sentry->withScope(static function () use ($sentry, $optin) {
                return $optin;
            });
        }
    }

    public function sentryScope(string $optin): void
    {
        $this->hub->withScope(function () use ($optin) {
            return $optin;
        });
    }

    // The method cannot be read: its name decides
    public function registeredThroughAnInterface(string $optin): void
    {
        $this->contract->addListener('response', function () use ($optin) {
            return $optin;
        });
    }

    public function visitedThroughAnInterface(string $optin): void
    {
        $this->contract->visit(function () use ($optin) {
            return $optin;
        });
    }

    public function calledOnAnAbstractClass(string $optin): void
    {
        $this->bus->now(function () use ($optin) {
            return $optin;
        });
    }

    public function calledOnAClassWithASubclass(string $optin): void
    {
        $this->open->run(function () use ($optin) {
            return $optin;
        });
    }

    public function registeredOnAnUntypedProperty(string $optin): void
    {
        $this->untyped->addListener('response', function () use ($optin) {
            return $optin;
        });
    }

    public function calledOnAnUntypedProperty(string $optin): void
    {
        $this->untyped->process(function () use ($optin) {
            return $optin;
        });
    }

    public function calledWithANamedArgument(string $optin): void
    {
        $this->transactions->wrap(work: function () use ($optin) {
            return $optin;
        });
    }

    // #[WorkerSafe] on the method given the closure (#182)
    public function calledThroughAWorkerSafeWrapper(string $optin): void
    {
        $this->orders->wrapInTransaction(function () use ($optin) {
            return $optin;
        });
    }

    public function calledThroughAnUnmarkedWrapper(string $optin): void
    {
        $this->orders->transactional(function () use ($optin) {
            return $optin;
        });
    }

    public function storedBelowAWorkerSafeMethod(string $optin): void
    {
        $this->vouched->later(function () use ($optin) {
            return $optin;
        });
    }

    public function forwardedBelowAWorkerSafeMethod(string $optin): void
    {
        $this->vouched->handOver(function () use ($optin) {
            return $optin;
        });
    }

    public function calledOnAWorkerSafeMethodASubclassOverrides(string $optin): void
    {
        $this->vouchedBus->run(function () use ($optin) {
            return $optin;
        });
    }

    public function calledOnAWorkerSafeClass(string $optin): void
    {
        $this->workerSafeClassBus->run(function () use ($optin) {
            return $optin;
        });
    }
}
