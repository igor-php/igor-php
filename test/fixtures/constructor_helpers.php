<?php

namespace App\Service;

/** Only the constructor calls these private methods: what they write is set once, at boot. */
final class ConstructorHelpers
{
    private array $options = [];
    private string $name;

    public function __construct(array $options, string $name)
    {
        $this->setOptions($options);
        $this->name = $this->normalize($name);
    }

    private function setOptions(array $options): void
    {
        $this->options = $options;
        $this->options['debug'] ??= false;
    }

    private function normalize(string $name): string
    {
        $this->name = trim($name);

        return $this->name;
    }
}

final class HelpersCalledLater
{
    private array $a = [];
    private array $b = [];
    private array $c = [];
    private array $d = [];
    private array $e = [];
    private array $f = [];
    private array $g = [];

    public function __construct(array $v)
    {
        $this->alsoCalledByAMethod($v);
        $this->isPublic($v);
        $this->isProtected($v);
        $this->calledOnAClone($v);
        $this->calledByName($v);
        $this->firstClassCallable($v);
        $this->later = function () use ($v): void { $this->calledInAClosure($v); };
    }

    public function handle(array $v): static
    {
        $this->alsoCalledByAMethod($v);
        array_map([$this, 'calledByName'], $v);
        $this->callback = $this->firstClassCallable(...);
        $clone = clone $this;
        $clone->calledOnAClone($v);

        return $clone;
    }

    private function alsoCalledByAMethod(array $v): void
    {
        $this->a = $v; // reported
    }

    public function isPublic(array $v): void
    {
        $this->b = $v; // reported
    }

    protected function isProtected(array $v): void
    {
        $this->c = $v; // reported: a child class may call it
    }

    private function calledOnAClone(array $v): void
    {
        $this->d = $v; // reported
    }

    private function calledByName(array $v): void
    {
        $this->e = $v; // reported
    }

    private function firstClassCallable(array $v): void
    {
        $this->f = $v; // reported
    }

    private function calledInAClosure(array $v): void
    {
        $this->g = $v; // reported: the closure may run later
    }
}

final class HelperWithACallback
{
    private string $locale = 'en';

    public function __construct()
    {
        $this->init();
    }

    private function init(): void
    {
        $this->locale = 'fr';
        $this->callback = function (string $locale): void {
            $this->locale = $locale; // reported: the callback may run in any request
        };
    }
}

final class ComputedCallable
{
    private array $a = [];

    public function __construct(array $v)
    {
        $this->init($v);
    }

    public function run(string $method, array $v): void
    {
        call_user_func([$this, $method], $v);
    }

    private function init(array $v): void
    {
        $this->a = $v; // reported: run('init') may call it
    }
}

final class JoinedCallable
{
    private array $a = [];

    public function __construct(array $v)
    {
        $this->init($v);
    }

    public function run(array $v): void
    {
        call_user_func([$this, 'in'.'it'], $v);
    }

    private function init(array $v): void
    {
        $this->a = $v; // reported
    }
}

final class DynamicCalls
{
    private array $a = [];

    public function __construct(array $v)
    {
        $this->init($v);
    }

    public function run(string $method, array $v): void
    {
        $this->$method($v);
    }

    private function init(array $v): void
    {
        $this->a = $v; // reported: run('init') may call it
    }
}

trait InitTrait
{
    private array $a = [];

    public function __construct(array $v)
    {
        $this->init($v);
    }

    private function init(array $v): void
    {
        $this->a = $v; // reported: the class that uses the trait may call it
    }
}
