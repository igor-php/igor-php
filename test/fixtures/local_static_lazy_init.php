<?php

namespace App\StaticLazy;

final class Parser
{
    public const STRICT = 1;

    public function __construct(int $mode = 0, string $encoding = 'utf-8') {}

    public function parse(string $input): array
    {
        return [$input];
    }
}

final class Bag
{
    public function add(string $item): void {}
}

final class StatelessLocalStatics
{
    private object $dep;

    public function __construct(object $dep)
    {
        $this->dep = $dep;
    }

    public function rizeUriTemplate(string $uri): array
    {
        static $parser; // not reported
        if ($parser) {
            return $parser->parse($uri);
        }

        return ($parser = new Parser())->parse($uri);
    }

    protected function createNodeParser(): Parser
    {
        static $parser; // not reported
        if ($parser) {
            return $parser;
        }

        return $parser = new Parser();
    }

    public function nullCoalesceAssign(): Parser
    {
        static $parser = null; // not reported

        return $parser ??= new Parser(Parser::STRICT, 'utf-8');
    }

    public function strictNullGuard(): Parser
    {
        static $parser = null; // not reported
        if ($parser === null) {
            $parser = new Parser();
        }

        return $parser;
    }

    public function yodaNullGuard(): Parser
    {
        static $parser = null; // not reported
        if (null === $parser) {
            $parser = new Parser();
        }

        return $parser;
    }

    public function negatedVarGuard(): Parser
    {
        static $parser; // not reported
        if (!$parser) {
            $parser = new Parser();
        }

        return $parser;
    }

    public function negatedIssetGuard(): Parser
    {
        static $parser = null; // not reported
        if (!isset($parser)) {
            $parser = new Parser();
        }

        return $parser;
    }

    public function constantLookupTable(string $key): ?int
    {
        static $map = ['a' => 1, 'b' => 2]; // not reported

        return $map[$key] ?? null;
    }

    public function parameterCaptured(string $requestInput): Parser
    {
        static $parser = null; // reported

        return $parser ??= new Parser(0, $requestInput);
    }

    public function thisPropertyCaptured(): object
    {
        static $parser = null; // reported

        return $parser ??= new \ReflectionObject($this->dep);
    }

    public function callInInitializer(): object
    {
        static $parser = null; // reported

        return $parser ??= new Parser(time());
    }

    public function containerClass(): \ArrayObject
    {
        static $items = null; // reported

        return $items ??= new \ArrayObject();
    }

    public function keyedCache(string $key, string $val): string
    {
        static $cache = []; // reported
        $cache[$key] = $val;

        return $cache[$key];
    }

    public function incrementedCounter(): int
    {
        static $counter = 0; // reported
        $counter++;

        return $counter;
    }

    public function mutatedAfterLazyInit(string $item): Bag
    {
        static $bag = null; // reported
        $bag ??= new Bag();
        $bag->add($item);

        return $bag;
    }

    public function unsetEntry(string $key): array
    {
        static $map = ['a' => 1, 'b' => 2]; // reported
        unset($map[$key]);

        return $map;
    }

    public function referenceBound(): array
    {
        static $map = ['a' => 1]; // reported
        $ref = &$map;

        return $ref;
    }

    public function byRefBuiltin(): ?int
    {
        static $map = ['a' => 1]; // reported

        return array_pop($map);
    }

    public function unguardedOverwrite(): Parser
    {
        static $parser = null; // reported
        $parser = new Parser();

        return $parser;
    }

    public function runOnceSideEffect(): void
    {
        static $booted = null; // reported
        if (!$booted) {
            $booted = true;
            $this->createNodeParser();
        }
    }

    public function runOnceAfterEarlyReturn(string $message): bool
    {
        static $done; // reported
        if ($done) {
            return $done;
        }
        error_log($message);

        return $done = true;
    }

    public function runOnceBeforeTheReturn(string $message): bool
    {
        static $done; // reported
        if ($done) {
            return $done;
        }
        $done = true;
        error_log($message);

        return $done;
    }

    public function runOnceBeforeTheWrite(string $message): bool
    {
        static $done; // reported
        if (!$done) {
            error_log($message);
        }

        return $done ??= true;
    }

    public function arrayAsAFlag(string $message): array
    {
        static $done; // reported
        if (!$done) {
            error_log($message);
        }

        return $done ??= ['done'];
    }

    public function arrayAsAFlagAfterTheReturn(string $message): array
    {
        static $done; // reported
        if (!$done) {
            $done = ['done'];

            return $done;
        }
        error_log($message);

        return $done;
    }

    public function elseBuildsTheTable(): array
    {
        static $table; // not reported
        if ($table) {
            return $table;
        } else {
            $table = ['a' => 1];
        }

        return $table;
    }

    public function skipsTheFirstCall(string $message): void
    {
        static $started; // reported
        if (!$started) {
            $started = 1;

            return;
        }
        error_log($message);
    }

    public function runOnceThroughACopy(string $message): void
    {
        static $done; // reported
        $before = $done;
        $done ??= true;
        if (!$before) {
            error_log($message);
        }
    }

    public function earlyReturnThenAssign(): Parser
    {
        static $parser; // not reported
        if ($parser) {
            return $parser;
        }
        // Built once
        $parser = new Parser();

        return $parser;
    }

    public function clock(): \DateTimeImmutable
    {
        static $now = null; // reported

        return $now ??= new \DateTimeImmutable();
    }

    public function mutatedWithoutMutatorName(): \DateTime
    {
        static $date = null; // reported
        $date ??= new \DateTime('2000-01-01');
        $date->modify('+1 day');

        return $date;
    }

    public function objectTakenOutOfTheArray(string $item): void
    {
        static $items = null; // reported
        $items ??= [new Bag()];
        $bag = $items[0];
        $bag->add($item);
    }

    public function statelessObjectsInAnArray(string $uri): array
    {
        static $parsers = null; // not reported
        $parsers ??= ['strict' => new Parser(Parser::STRICT), 'loose' => new Parser(-1)];
        $parser = $parsers['strict'];

        return array_values($parser->parse($uri));
    }

    public function userFunctionByReference(): array
    {
        static $map = ['a' => 1]; // reported
        change($map);

        return $map;
    }

    public function methodByReference(): array
    {
        static $map = ['a' => 1]; // reported
        $this->dep->change($map);

        return $map;
    }

    public function constructorByReference(): object
    {
        static $map = ['a' => 1]; // reported

        return new Bag($map);
    }

    public function internalPointer(): int
    {
        static $map = [1, 2, 3]; // reported

        return next($map);
    }

    public function includedCode(): array
    {
        static $map = ['a' => 1]; // reported
        include 'update.php';

        return $map;
    }

    public function evaluatedCode(string $code): array
    {
        static $map = ['a' => 1]; // reported
        eval($code);

        return $map;
    }

    public function readOnlyFunctions(string $key): bool
    {
        static $map = ['a' => 1, 'b' => -2]; // not reported
        static $patterns = ['/^a/', '/^b/']; // not reported
        foreach ($patterns as $pattern) {
            if (preg_match($pattern, $key)) {
                return true;
            }
        }

        return in_array($key, $map, true) || array_key_exists($key, $map) || count($map) > 3;
    }

    public function capturedByClosure(array $keys): array
    {
        static $map = ['a' => 1]; // not reported

        return array_map(function (string $key) use ($map) {
            return $map[$key] ?? null;
        }, $keys);
    }

    public function initializedElse(): Parser
    {
        static $parser = null; // not reported
        if ($parser !== null) {
            return $parser;
        } else {
            $parser = new Parser();
        }

        return $parser;
    }
}
