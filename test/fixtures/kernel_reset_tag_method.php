<?php

namespace App\Reset;

// Tagged kernel.reset with method: onClear, through an interface carrying #[AutoconfigureTag] (#188)
final class TalentFactory
{
    private array $cache = [];
    private static int $count = 0;

    public function onClear(): void
    {
        $this->cache = [];
        self::$count = 0;
    }

    public function create(string $name): int
    {
        self::$count++;
        $this->cache[$name] ??= 0;

        return ++$this->cache[$name];
    }
}

// Tagged with method: clear, as the hint of MissingResetTag advises
final class LineBuffer
{
    private array $lines = [];
    private array $extra = [];

    public function clear(): void
    {
        [$this->lines, $this->extra] = [[], []];
    }

    public function add(string $line): void
    {
        $this->lines[] = $line;
        $this->extra[] = $line;
    }
}

// Tagged twice: each method resets its share
final class TwoTags
{
    private array $a = [];
    private array $b = [];

    public function clearA(): void
    {
        $this->a = [];
    }

    public function clearB(): void
    {
        $this->b = [];
    }

    public function add(string $v): void
    {
        $this->a[] = $v;
        $this->b[] = $v;
    }
}

// onClear() delegates to reset()
final class Delegates
{
    private array $items = [];

    public function onClear(): void
    {
        $this->reset();
    }

    public function reset(): void
    {
        $this->items = [];
    }

    public function add(string $v): void
    {
        $this->items[] = $v;
    }
}

// Reported: onClear() forgets $names
final class Forgets
{
    private array $items = [];
    private array $names = [];

    public function onClear(): void
    {
        $this->items = [];
    }

    public function add(string $v): void
    {
        $this->items[] = $v;
        $this->names[] = $v;
    }
}

// Reported: the container calls onClear(), and nothing calls reset()
final class WrongMethod
{
    private array $items = [];

    public function onClear(): void
    {
    }

    public function reset(): void
    {
        $this->items = [];
    }

    public function add(string $v): void
    {
        $this->items[] = $v;
    }
}

// Reported: reset() only runs under a condition
final class MaybeDelegates
{
    private array $items = [];

    public function onClear(): void
    {
        if (count($this->items) > 100) {
            $this->reset();
        }
    }

    public function reset(): void
    {
        $this->items = [];
    }

    public function add(string $v): void
    {
        $this->items[] = $v;
    }
}

// onClear() returns what reset() does
final class ReturnsReset
{
    private array $items = [];

    public function onClear()
    {
        return $this->reset();
    }

    public function reset(): void
    {
        $this->items = [];
    }

    public function add(string $v): void
    {
        $this->items[] = $v;
    }
}

// Reported: a path of onClear() leaves before reset()
final class LeavesEarly
{
    private array $items = [];
    private bool $keep = false;

    public function onClear(): void
    {
        if ($this->keep) {
            return;
        }
        $this->reset();
    }

    public function reset(): void
    {
        $this->items = [];
    }

    public function add(string $v): void
    {
        $this->items[] = $v;
    }
}

// A throw caught before reset() does not skip it
final class CatchesItsThrow
{
    private array $items = [];

    public function onClear(): void
    {
        try {
            throw new \RuntimeException();
        } catch (\RuntimeException $e) {
        }
        try {
            if ($this->items === []) {
                throw new \LogicException();
            }
        } catch (\Throwable) {
        }
        $this->reset();
    }

    public function reset(): void
    {
        $this->items = [];
    }

    public function add(string $v): void
    {
        $this->items[] = $v;
    }
}

// Reported: the catch lets the throw through
final class CatchesAnother
{
    private array $items = [];

    public function onClear(): void
    {
        try {
            throw new \RuntimeException();
        } catch (\LogicException $e) {
        }
        $this->reset();
    }

    public function reset(): void
    {
        $this->items = [];
    }

    public function add(string $v): void
    {
        $this->items[] = $v;
    }
}

// Two services of this class, one reset by clearA() and the other by clearB(). Reported: only the
// first one clears $a
final class TwoServices
{
    private array $a = [];
    private array $both = [];

    public function clearA(): void
    {
        $this->a = [];
        $this->both = [];
    }

    public function clearB(): void
    {
        $this->both = [];
    }

    public function add(string $v): void
    {
        $this->a[] = $v;
        $this->both[] = $v;
    }
}

// Not tagged: onClear() is a method like another
final class NotTagged
{
    private array $items = [];

    public function onClear(): void
    {
        $this->items = [];
    }

    public function add(string $v): void
    {
        $this->items[] = $v;
    }
}
