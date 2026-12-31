<?php

namespace App\Service;

/** The lines marked "reported" leave the handler or the setting changed on some path, the others cannot. */
class RestoredHandlers
{
    private array $filter = [];

    private function handleError(): bool
    {
        return true;
    }

    public function restored(string $file): mixed
    {
        set_error_handler(static fn () => true);
        try {
            return fopen($file, 'a');
        } finally {
            restore_error_handler();
        }
    }

    public function firstOfTheTry(string $file): mixed
    {
        try {
            $previous = set_error_handler(static fn () => true);

            return fopen($file, 'a');
        } finally {
            restore_error_handler();
        }
    }

    public function chained(mixed $value): mixed
    {
        $previous = set_error_handler(static function ($type, $message) use (&$previous) {
            return $previous ? $previous($type, $message) : false;
        });
        $kept = $this->filter;
        if ($gc = gc_enabled()) {
            error_clear_last();
        }
        try {
            return $this->run($value);
        } finally {
            if ($gc) {
                gc_enable();
            }
            restore_error_handler();
            $this->after();
        }
    }

    public function twoHandlers(): void
    {
        set_error_handler(static fn () => true);
        set_error_handler(static fn () => false);
        try {
            $this->run(1);
        } finally {
            restore_error_handler();
            restore_error_handler();
        }
    }

    public function nested(): void
    {
        set_error_handler(static fn () => true);
        try {
            set_error_handler(static fn () => false);
            try {
                $this->run(1);
            } finally {
                restore_error_handler();
            }
            $this->run(2);
        } finally {
            restore_error_handler();
        }
    }

    public function restoredOnce(): void
    {
        set_error_handler(static fn () => true); // reported: one restore for two handlers
        set_error_handler(static fn () => false);
        try {
            $this->run(1);
        } finally {
            restore_error_handler();
        }
    }

    public function restoredTwice(): void
    {
        set_error_handler(static fn () => true); // reported: the second restore removes another handler
        try {
            $this->run(1);
            restore_error_handler();
        } finally {
            restore_error_handler();
        }
    }

    public function removesTheNextOne(): void
    {
        set_error_handler(static fn () => true); // reported: the second restore removes another handler
        try {
            $this->run(1);
        } finally {
            restore_error_handler();
            restore_error_handler();
        }
    }

    public function neverRestored(): void
    {
        set_error_handler(static fn () => true); // reported
        $this->run(1);
    }

    public function withoutFinally(string $dir): void
    {
        set_error_handler(static fn () => true); // reported: the handler may throw
        mkdir($dir);
        restore_error_handler();
    }

    public function throwsBeforeTheTry(): void
    {
        set_error_handler(static fn () => true); // reported: run() may throw before the try
        $this->run(1);
        try {
            $this->run(2);
        } finally {
            restore_error_handler();
        }
    }

    public function warnsBeforeTheTry(string $file): void
    {
        set_error_handler(static fn ($t, $m) => throw new \ErrorException($m)); // reported: unlink() may call the handler
        unlink($file);
        try {
            $this->run(1);
        } finally {
            restore_error_handler();
        }
    }

    public function warnsBeforeTheRestore($handle): void
    {
        set_error_handler(static fn ($t, $m) => throw new \ErrorException($m)); // reported: fclose() may call the handler
        try {
            $this->run(1);
        } finally {
            fclose($handle);
            restore_error_handler();
        }
    }

    public function mayNotRestore(bool $restore): void
    {
        set_error_handler(static fn () => true); // reported: the restore depends on a condition
        try {
            $this->run(1);
        } finally {
            if ($restore) {
                restore_error_handler();
            }
        }
    }

    public function mayNotSet(bool $set): void
    {
        if ($set) {
            set_error_handler(static fn () => true); // reported: restored even when it was not set
        }
        try {
            $this->run(1);
        } finally {
            restore_error_handler();
        }
    }

    public function restoredInCatch(): void
    {
        set_error_handler(static fn () => true); // reported: an exception of another class skips the restore
        try {
            $this->run(1);
            restore_error_handler();
        } catch (\RuntimeException) {
            restore_error_handler();
        }
    }

    public function setAgainInFinally(): void
    {
        $previous = set_error_handler(static fn () => true); // reported: the stack of handlers grows
        try {
            $this->run(1);
        } finally {
            set_error_handler($previous); // reported
        }
    }

    public function setting(): string
    {
        $previous = ini_set('precision', '17');
        try {
            return json_encode($this->run(1));
        } finally {
            ini_set('precision', $previous);
        }
    }

    public function settingIfChanged(): string
    {
        $previous = ini_set('precision', '17');
        try {
            return json_encode($this->run(1));
        } finally {
            if (false !== $previous) {
                ini_set('precision', $previous);
            }
        }
    }

    public function settingRead(): string
    {
        $previous = ini_get('precision');
        $value = $this->run(1);
        ini_set('precision', '17');
        try {
            return json_encode($value);
        } finally {
            ini_set('precision', (string) $previous);
        }
    }

    public function settingAndHandler(string $token): mixed
    {
        $setting = ini_set('unserialize_callback_func', __CLASS__.'::fail');
        $handler = set_error_handler(static fn () => false);
        try {
            return unserialize($token);
        } finally {
            restore_error_handler();
            ini_set('unserialize_callback_func', $setting);
        }
    }

    public function anotherSetting(): void
    {
        $previous = ini_set('precision', '17'); // reported
        try {
            $this->run(1);
        } finally {
            ini_set('memory_limit', $previous); // reported
        }
    }

    public function anotherValue(): void
    {
        $previous = ini_set('precision', '17'); // reported
        try {
            $this->run(1);
        } finally {
            ini_set('precision', '14'); // reported
        }
    }

    public function overwrittenValue(): void
    {
        $previous = ini_set('precision', '17'); // reported
        $previous = $this->filter;
        try {
            $this->run(1);
        } finally {
            ini_set('precision', $previous); // reported
        }
    }

    public function emptyValueNotRestored(): void
    {
        $previous = ini_set('error_log', '/tmp/x.log'); // reported: '' is a value too
        try {
            $this->run(1);
        } finally {
            if ($previous) {
                ini_set('error_log', $previous); // reported
            }
        }
    }

    public function settingThrowsBeforeTheTry(): void
    {
        $previous = ini_set('precision', '17'); // reported
        $this->run(1);
        try {
            $this->run(2);
        } finally {
            ini_set('precision', $previous); // reported
        }
    }

    public function settingWithoutFinally(): void
    {
        $previous = ini_set('precision', '17'); // reported
        $this->run(1);
        ini_set('precision', $previous); // reported
    }

    public function changedAfterTheFinally(): void
    {
        $previous = ini_set('precision', '17');
        try {
            $this->run(1);
        } finally {
            ini_set('precision', $previous);
        }
        ini_set('precision', '12'); // reported
    }

    public function firstOfTheTryWithACallable(): void
    {
        try {
            set_error_handler($this->handleError(...));
            $this->run(1);
        } finally {
            restore_error_handler();
        }
    }

    public function handlerBuiltInTheTry(): void
    {
        try {
            set_error_handler($this->makeHandler()); // reported: makeHandler() may throw, and the restore removes another handler
            $this->run(1);
        } finally {
            restore_error_handler();
        }
    }

    public function readsAMissingKeyBeforeTheTry(array $options): void
    {
        set_error_handler(static fn ($t, $m) => throw new \ErrorException($m)); // reported: a missing key calls the handler
        $value = $options['missing'];
        try {
            $this->run($value);
        } finally {
            restore_error_handler();
        }
    }

    public function readsAMissingKeyBeforeTheRestore(array $options): void
    {
        set_error_handler(static fn ($t, $m) => throw new \ErrorException($m)); // reported: a missing key calls the handler
        try {
            $this->run(1);
        } finally {
            $value = $options['missing'];
            restore_error_handler();
        }
    }

    public function missingMethodAsACallable(): void
    {
        try {
            set_error_handler($this->missing(...)); // reported: the class has no such method, and the restore removes another handler
            $this->run(1);
        } finally {
            restore_error_handler();
        }
    }

    public function callableOfAnotherObject($other): void
    {
        try {
            set_error_handler($other->handle(...)); // reported
            $this->run(1);
        } finally {
            restore_error_handler();
        }
    }

    public function readsAnUndefinedVariable(bool $set): void
    {
        if ($set) {
            $value = 1;
        }
        set_error_handler(static fn ($t, $m) => throw new \ErrorException($m)); // reported: $value may be undefined
        $copy = $value;
        try {
            $this->run($copy);
        } finally {
            restore_error_handler();
        }
    }

    public function readsAnUndefinedVariableBeforeTheRestore(): void
    {
        set_error_handler(static fn ($t, $m) => throw new \ErrorException($m)); // reported: run() may throw before $done is set
        try {
            $this->run(1);
            $done = true;
        } finally {
            if ($done) {
                $this->filter = [];
            }
            restore_error_handler();
        }
    }

    public function readsAnUndeclaredProperty(): void
    {
        set_error_handler(static fn ($t, $m) => throw new \ErrorException($m)); // reported
        $copy = $this->undeclared;
        try {
            $this->run($copy);
        } finally {
            restore_error_handler();
        }
    }

    public function readsDefinedVariables(int $level, ?string $name): void
    {
        $done = false;
        $handler = static fn () => true;
        set_error_handler($handler, $level);
        $copy = $name ?? $missing ?? $level;
        try {
            $this->run($copy);
            $done = true;
        } finally {
            if (!$done) {
                $level = 0;
            }
            restore_error_handler();
        }
    }

    public function readsAKeyWithADefault(array $options): void
    {
        set_error_handler(static fn () => true);
        $value = $options['a']['b'] ?? null;
        try {
            $this->run($value);
        } finally {
            restore_error_handler();
        }
    }

    public function readsAMissingDefault(array $options): void
    {
        set_error_handler(static fn ($t, $m) => throw new \ErrorException($m)); // reported: the default may be missing
        $value = $options['a'] ?? $options['b'];
        try {
            $this->run($value);
        } finally {
            restore_error_handler();
        }
    }

    public function castChangesTheSetting(): void
    {
        $previous = ini_set('precision', '17'); // reported: (bool) '14' gives '1'
        try {
            $this->run(1);
        } finally {
            ini_set('precision', (bool) $previous); // reported
        }
    }

    public function failedSave(): void
    {
        $previous = ini_set('memory_limit', '1');
        try {
            ini_set('memory_limit', '-1'); // reported: not restored when the first call failed
            $this->run(1);
        } finally {
            if (false !== $previous) {
                ini_set('memory_limit', $previous);
            }
        }
    }

    public function changedTwice(): void
    {
        $previous = ini_get('memory_limit');
        try {
            ini_set('memory_limit', '1G');
            ini_set('memory_limit', '-1');
            $this->run(1);
        } finally {
            ini_set('memory_limit', $previous);
        }
    }
}
