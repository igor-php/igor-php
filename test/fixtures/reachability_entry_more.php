<?php

// Request entry points that are not controllers or event listeners: a voter, a Twig extension,
// a Messenger middleware, and a decorator whose $this->inner is typed with the interface.

namespace Vendor\State {
    class Counter
    {
        private array $hits = [];

        public function hit(string $key): void
        {
            $this->hits[$key] = ($this->hits[$key] ?? 0) + 1;
        }
    }

    // Only called when the Twig environment is built
    class FilterRegistry
    {
        private array $filters = [];

        public function register(string $name): void
        {
            $this->filters[] = $name;
        }
    }
}

namespace Vendor\Security {
    abstract class Voter
    {
        public function vote(mixed $subject, array $attributes): int
        {
            foreach ($attributes as $attribute) {
                if ($this->voteOnAttribute($attribute, $subject)) {
                    return 1;
                }
            }

            return 0;
        }

        abstract protected function voteOnAttribute(string $attribute, mixed $subject): bool;
    }
}

namespace Vendor\Mailer {
    interface MailerInterface
    {
        public function send(string $message): void;
    }

    class Mailer implements MailerInterface
    {
        private array $sent = [];

        public function send(string $message): void
        {
            $this->sent[] = $message;
        }
    }
}

namespace App\Security {
    use Vendor\Security\Voter;
    use Vendor\State\Counter;

    class PostVoter extends Voter
    {
        public function __construct(private Counter $counter)
        {
        }

        protected function voteOnAttribute(string $attribute, mixed $subject): bool
        {
            $this->counter->hit('vote');

            return true;
        }
    }
}

namespace App\Twig {
    use Vendor\State\Counter;
    use Vendor\State\FilterRegistry;

    class PriceExtension
    {
        public function __construct(private Counter $counter, private FilterRegistry $registry)
        {
        }

        public function getFilters(): array
        {
            $this->registry->register('price');

            return [];
        }

        public function formatPrice(float $price): string
        {
            $this->counter->hit('price');

            return (string) $price;
        }

        private function format(float $price): string
        {
            $this->registry->register('format');

            return (string) $price;
        }
    }
}

namespace App\Mailer {
    use Vendor\Mailer\MailerInterface;

    // Decorates the mailer service: the interface alias resolves to this class
    class LoggingMailer implements MailerInterface
    {
        public function __construct(private MailerInterface $inner)
        {
        }

        public function send(string $message): void
        {
            $this->inner->send($message);
        }
    }
}

namespace Vendor\Queue {
    interface QueueInterface
    {
        public function push(string $job): void;
    }

    class Queue implements QueueInterface
    {
        private array $jobs = [];

        public function push(string $job): void
        {
            $this->jobs[] = $job;
        }
    }
}

namespace App\Queue {
    use Vendor\Queue\QueueInterface;
    use Symfony\Component\EventDispatcher\EventDispatcherInterface;

    // Decorates the queue without forwarding: the queue behind it is never called
    class DisabledQueue implements QueueInterface
    {
        public function __construct(private QueueInterface $inner)
        {
        }

        public function push(string $job): void
        {
        }
    }
}

namespace Symfony\Component\EventDispatcher {
    interface EventDispatcherInterface
    {
        public function dispatch(object $event): object;

        public function addListener(string $name, callable $listener): void;
    }

    class EventDispatcher implements EventDispatcherInterface
    {
        private array $listeners = [];
        private array $sorted = [];

        public function dispatch(object $event): object
        {
            $this->sorted[$event::class] = true;

            return $event;
        }

        public function addListener(string $name, callable $listener): void
        {
            $this->listeners[$name][] = $listener;
        }
    }
}

namespace Symfony\Component\EventDispatcher\Debug {
    use Symfony\Component\EventDispatcher\EventDispatcherInterface;

    // The dev container's wrapper: it wraps the listeners with addListener() on every dispatch
    class TraceableEventDispatcher implements EventDispatcherInterface
    {
        public function __construct(private EventDispatcherInterface $dispatcher, private CacheInterface $cache, private LoggerInterface $logger)
        {
        }

        public function dispatch(object $event): object
        {
            $this->dispatcher->addListener('wrapped', static fn () => null);

            return $this->dispatcher->dispatch($event);
        }

        public function addListener(string $name, callable $listener): void
        {
            $this->dispatcher->addListener($name, $listener);
        }
    }
}

namespace Vendor\Cache {
    interface CacheInterface
    {
        public function get(string $key): mixed;
    }

    class Cache implements CacheInterface
    {
        private array $items = [];

        public function get(string $key): mixed
        {
            return $this->items[$key] ??= $key;
        }
    }
}

namespace App\Cache {
    use Vendor\Cache\CacheInterface;

    abstract class AbstractCacheDecorator implements CacheInterface
    {
        public function __construct(protected CacheInterface $inner)
        {
        }

        public function get(string $key): mixed
        {
            return $this->inner->get($key);
        }
    }

    // Decorates the cache and forwards get() through the method it inherits
    class TracedCache extends AbstractCacheDecorator
    {
    }
}

namespace Vendor\Log {
    interface LoggerInterface
    {
        public function log(string $message): void;
    }

    class Logger implements LoggerInterface
    {
        private array $records = [];

        public function log(string $message): void
        {
            $this->records[] = $message;
        }
    }
}

namespace App\Log {
    use Vendor\Log\LoggerInterface;

    // Decorates the logger and forwards log() through a private helper
    class BufferedLogger implements LoggerInterface
    {
        public function __construct(private LoggerInterface $inner)
        {
        }

        public function log(string $message): void
        {
            $this->flush($message);
        }

        private function flush(string $message): void
        {
            $this->inner->log($message);
        }
    }
}

namespace App\Controller {
    use Vendor\Mailer\MailerInterface;
    use Vendor\Queue\QueueInterface;
    use Vendor\Cache\CacheInterface;
    use Vendor\Log\LoggerInterface;

    class ContactController
    {
        public function __construct(private MailerInterface $mailer, private QueueInterface $queue, private EventDispatcherInterface $dispatcher, private CacheInterface $cache, private LoggerInterface $logger)
        {
        }

        public function contact(): void
        {
            $this->mailer->send('hello');
            $this->queue->push('contact');
            $this->dispatcher->dispatch(new \stdClass());
            $this->cache->get('contact');
            $this->logger->log('contact');
        }
    }
}
