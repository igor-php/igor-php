<?php

namespace App\Service;

class Caches
{
    private array $normalizerCache = [];
    private array $resolved = [];
    private array $items = [];
    private static array $cache = [];

    public function run(string $format, string $type, object $other, string $k): void
    {
        $this->normalizerCache[$format][$type] = $other; // cache [$format][$type]
        $this->resolved[$k] ??= $this->compute($k); // cache [$k]
        self::$cache[$k] = 1; // cache [$k]
        $this->items[$k] = $other; // mutation
        $this->resolved[$k] ??= 0; // mutation
        $this->resolved[$k] ??= [$this->compute($k)]; // cache [$k]
        $this->resolved[$k] ??= "v-{$k}"; // cache [$k]
        $this->resolved[$k] ??= ['a', 1]; // mutation
        $this->resolved[$k] ??= "plain\n"; // mutation
        $this->normalizerCache[] = $other; // mutation
        $this->normalizerCache = []; // mutation
    }

    /** The entry is checked before it is computed, whatever the form of the check. */
    public function guarded(string $k): string
    {
        if (isset($this->items[$k])) {
            return $this->items[$k];
        }

        return $this->items[$k] = $this->compute($k); // cache [$k]
    }

    public function guardedByNullCheck(string $k): string
    {
        if (null !== ($this->items[$k] ?? null)) {
            return $this->items[$k];
        }

        return $this->items[$k] = $this->compute($k); // cache [$k]
    }

    public function guardedThroughALocal(string $k): string
    {
        $hit = $this->items[$k] ?? null;
        if ($hit !== null) {
            return $hit;
        }

        return $this->items[$k] = $this->compute($k); // cache [$k]
    }

    public function guardedByAnAssignmentInTheCondition(string $k): string
    {
        if (($hit = $this->items[$k] ?? null) !== null) return $hit;

        return $this->items[$k] = $this->compute($k); // cache [$k]
    }

    public function populatedOnMiss(string $k): string
    {
        $hit = $this->items[$k] ?? null;
        if (null === $hit) {
            $hit = $this->compute($k);
            $this->items[$k] = $hit; // cache [$k]
        }

        return $hit;
    }

    public function populatedWithElse(string $k): string
    {
        if (!isset($this->items[$k])) {
            $this->items[$k] = $this->compute($k); // cache [$k]

            return $this->items[$k];
        } else {
            return $this->items[$k];
        }
    }

    /** The key or the entry changes after the check: the write is not the one that was checked. */
    public function keyEntryChanged(array $parts): string
    {
        if (isset($this->items[$parts['id']])) {
            return $this->items[$parts['id']];
        }
        $parts['id'] = uniqid();

        return $this->items[$parts['id']] = 'x'; // mutation
    }

    public function keySortedByReference(array $parts): string
    {
        if (isset($this->items[$parts[0]])) {
            return $this->items[$parts[0]];
        }
        sort($parts);

        return $this->items[$parts[0]] = 'x'; // mutation
    }

    public function keyObjectChanged(object $query): string
    {
        if (isset($this->items[$query->id])) {
            return $this->items[$query->id];
        }
        $query->id++;

        return $this->items[$query->id] = 'x'; // mutation
    }

    public function keyDestructured(string $k): string
    {
        if (isset($this->items[$k])) {
            return $this->items[$k];
        }
        [, [$k]] = $this->compute($k);

        return $this->items[$k] = 'x'; // mutation
    }

    public function otherLocalChecked(string $k): string
    {
        $hit = $this->items[$k] ?? null;
        if ($k !== null) {
            return $hit;
        }

        return $this->items[$k] = 'x'; // mutation
    }

    public function otherEntryReturned(string $k): string
    {
        if (isset($this->items[$k])) {
            return $this->items['default'];
        }

        return $this->items[$k] = 'x'; // mutation
    }

    public function counter(string $k): int
    {
        $n = $this->items[$k] ?? null;
        if ($n === null) {
            $this->items[$k] = 0; // mutation
        }
        $this->items[$k]++; // mutation

        return $this->items[$k];
    }

    public function localDiscarded(string $k): object
    {
        $hit = $this->items[$k] ?? null;
        if ($hit === null) {
            $this->items[$k] = new \stdClass(); // cache
        }
        unset($hit);

        return $this->items[$k];
    }

    public function localReplaced(string $k): object
    {
        $hit = $this->items[$k] ?? null;
        if ($hit === null) {
            $this->items[$k] = new \stdClass(); // mutation
        }
        $hit = new \stdClass();

        return $hit;
    }

    public function growingObject(string $k, string $value): \ArrayObject
    {
        $hit = $this->items[$k] ?? null;
        if ($hit === null) {
            $this->items[$k] = $hit = new \ArrayObject(); // mutation
        }
        $hit[] = $value;

        return $this->items[$k];
    }

    public function objectCounter(string $k): object
    {
        $hit = $this->items[$k] ?? null;
        if ($hit === null) {
            $hit = new \stdClass();
            $this->items[$k] = $hit; // mutation
        }
        $hit->count++;

        return $hit;
    }

    public function exitsBeforeTheReturn(string $k): string
    {
        if (!isset($this->items[$k])) {
            $this->items[$k] = 'x'; // mutation
        }
        if ($k === 'a') {
            return 'a';
        }

        return $this->items[$k];
    }

    private function compute(string $k): string
    {
        return $k;
    }
}
