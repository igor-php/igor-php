<?php

namespace Vendor\Routing;

interface RequestContextAwareInterface
{
    public function getContext(): RequestContext;
}

class Router implements RequestContextAwareInterface
{
    private RequestContext $context;

    public function getContext(): RequestContext
    {
        return $this->context;
    }
}

// The shape of Symfony's RequestContext (symfony/symfony#66924): setParameter() is called during
// requests and its parameters leak to the next one, setBaseUrl() is configuration set at boot.
class RequestContext
{
    private array $parameters = [];
    private string $baseUrl = '';

    public function setParameter(string $name, mixed $value): static
    {
        $this->parameters[$name] = $value;

        return $this;
    }

    public function setBaseUrl(string $baseUrl): static
    {
        $this->baseUrl = $baseUrl;

        return $this;
    }
}

class LocaleListener
{
    public function __construct(private ?RequestContextAwareInterface $router = null)
    {
    }

    public function onKernelRequest(object $event): void
    {
        $this->setRouterContext('fr');
    }

    private function setRouterContext(string $locale): void
    {
        $this->router?->getContext()->setParameter('_locale', $locale);
    }
}

class Tracker
{
    private array $hits = [];

    public function track(string $page): void
    {
        $this->hits[] = $page;
    }
}
