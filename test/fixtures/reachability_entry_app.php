<?php

namespace App\Controller {
    use Vendor\Routing\Tracker;

    class PageController
    {
        public function __construct(private Tracker $tracker)
        {
        }

        public function show(string $page): string
        {
            $this->tracker->track($page);

            return $page;
        }
    }
}

namespace App\Command {
    use Vendor\Routing\RequestContext;

    // Application code that only runs in the console: it calls setBaseUrl(), never during a request
    class ConfigureRouterCommand
    {
        public function __construct(private RequestContext $context)
        {
        }

        public function execute(): int
        {
            $this->context->setBaseUrl('/app');

            return 0;
        }
    }
}
