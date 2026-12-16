<?php

// The Laravel entry points igor:dump tags (igor.entrypoint): a middleware, a listener of a request
// event, a queued listener, a queued job, and a console listener. AppServiceProvider::boot() only
// runs while the worker boots.

namespace App\Support {
    class Metrics
    {
        private array $requests = [];
        private array $jobs = [];
        private array $logins = [];
        private array $mails = [];
        private array $migrations = [];
        private array $tags = [];

        public function countRequest(string $path): void
        {
            $this->requests[] = $path;
        }

        public function countJob(string $job): void
        {
            $this->jobs[] = $job;
        }

        public function countLogin(string $user): void
        {
            $this->logins[] = $user;
        }

        public function countMail(string $to): void
        {
            $this->mails[] = $to;
        }

        public function countMigration(string $name): void
        {
            $this->migrations[] = $name;
        }

        public function tag(string $tag): void
        {
            $this->tags[] = $tag;
        }
    }
}

namespace App\Http\Middleware {
    use App\Support\Metrics;

    class CountRequests
    {
        public function __construct(private Metrics $metrics)
        {
        }

        public function handle(object $request, \Closure $next): mixed
        {
            $this->metrics->countRequest('/');

            return $next($request);
        }
    }
}

namespace App\Listeners {
    use App\Support\Metrics;

    class CountLogins
    {
        public function __construct(private Metrics $metrics)
        {
        }

        public function handle(object $event): void
        {
            $this->metrics->countLogin('user');
        }
    }

    // Queued: CallQueuedListener runs it in the queue worker
    class SendWelcomeMail
    {
        public function __construct(private Metrics $metrics)
        {
        }

        public function handle(object $event): void
        {
            $this->metrics->countMail('user');
        }
    }

    // Listens to MigrationsEnded: it only runs in `php artisan migrate`
    class LogMigrations
    {
        public function __construct(private Metrics $metrics)
        {
        }

        public function handle(object $event): void
        {
            $this->metrics->countMigration('all');
        }
    }
}

namespace App\Jobs {
    use App\Support\Metrics;

    class ProcessPodcast
    {
        public function __construct(private Metrics $metrics)
        {
        }

        public function handle(): void
        {
            $this->metrics->countJob('podcast');
        }
    }
}

namespace App\Providers {
    use App\Support\Metrics;

    class AppServiceProvider
    {
        public function __construct(private Metrics $metrics)
        {
        }

        public function boot(): void
        {
            $this->metrics->tag('booted');
        }
    }
}
