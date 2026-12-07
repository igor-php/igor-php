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

        // Configuration, not a template callable
        public function setDefaultCurrency(string $currency): void
        {
            $this->registry->register('currency');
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

namespace App\Controller {
    use Vendor\Mailer\MailerInterface;
    use Vendor\Queue\QueueInterface;

    class ContactController
    {
        public function __construct(private MailerInterface $mailer, private QueueInterface $queue)
        {
        }

        public function contact(): void
        {
            $this->mailer->send('hello');
            $this->queue->push('contact');
        }
    }
}
