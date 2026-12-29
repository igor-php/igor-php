<?php

namespace App\Service;

use Carbon\Carbon;
use Illuminate\Support\Facades\Date;

/** The lines marked "reported" leave the process changed on some path, the others cannot. */
class BalancedState
{
    public function thumbnail(\GdImage $image): string
    {
        ob_start();
        imagejpeg($image, null, 80);

        return ob_get_clean();
    }

    public function dump(array $rows): string
    {
        ob_start();
        foreach ($rows as $row) {
            print_r($row);
        }
        $text = ob_get_clean() ?: '';

        return trim($text);
    }

    public function nested(array $rows): string
    {
        ob_start();
        ob_start();
        print_r($rows);
        ob_end_clean();
        echo 'done';

        return ob_get_clean();
    }

    public function xml(string $text): ?\SimpleXMLElement
    {
        $previous = libxml_use_internal_errors(true);
        $xml = simplexml_load_string($text);
        libxml_clear_errors();
        libxml_use_internal_errors($previous);

        return $xml ?: null;
    }

    public function reopened(): void
    {
        if (ob_get_length() > 0) {
            ob_end_clean();
            ob_start();
        }
        $this->render();
    }

    public function levelSavedEarlier(): void
    {
        $level = ob_get_level();
        $this->render();
        ob_start();
        try {
            $this->render();
        } finally {
            while (ob_get_level() > $level) {
                ob_end_clean();
            }
        }
    }

    public function dateFacade(): void
    {
        Date::setTestNow('2025-01-01');
        try {
            $this->render();
        } finally {
            Date::setTestNow();
        }
    }

    public function template(string $file): string
    {
        ob_start(); // reported: the template may throw
        include $file;

        return ob_get_clean();
    }

    public function earlyReturn(array $rows): string
    {
        ob_start(); // reported: the buffer stays open when there are no rows
        if ($rows === []) {
            return '';
        }
        print_r($rows);

        return ob_get_clean();
    }

    public function closedOnOneSide(bool $close): void
    {
        ob_start(); // reported: closed on one condition only
        $close && ob_end_clean();
    }

    public function onlyTheInnerOneIsClosed(): string
    {
        ob_start(); // reported: the outer buffer stays open
        ob_start();
        echo 'x';

        return ob_get_clean();
    }

    public function throwsBeforeTheTry(): void
    {
        ob_start(); // reported: render() may throw before the try
        $this->render();
        try {
            $this->render();
        } finally {
            ob_end_clean();
        }
    }

    public function clockChangedTooEarly(): void
    {
        Carbon::setTestNow('2025-01-01'); // reported: render() may throw before the try
        $this->render();
        try {
            $this->render();
        } finally {
            Carbon::setTestNow(); // reported with it
        }
    }

    public function loopStopsAtTheFirstBuffer(): void
    {
        $level = ob_get_level();
        ob_start(); // reported: the loop closes one buffer only
        ob_start(); // reported: the loop closes one buffer only
        try {
            $this->render();
        } finally {
            while (ob_get_level() > $level) {
                ob_end_clean();
                break;
            }
        }
    }

    public function reopenedAfterItsOwnBuffer(): void
    {
        ob_start();
        ob_end_clean();
        ob_start(); // reported: the call above closed the first buffer
    }

    public function savedValueDestructured(): void
    {
        $previous = libxml_use_internal_errors(true); // reported: the value restored is another one
        [$previous] = [true];
        try {
            $this->render();
        } finally {
            libxml_use_internal_errors($previous); // reported with it
        }
    }

    public function savedValueLooped(array $flags): void
    {
        $previous = libxml_use_internal_errors(true); // reported: the value restored is another one
        try {
            foreach ($flags as $previous) {
                $this->render();
            }
        } finally {
            libxml_use_internal_errors($previous); // reported with it
        }
    }

    public function cleanupMayThrow(): void
    {
        ob_start(); // reported: render() may throw before the close
        try {
            $this->render();
        } finally {
            $this->render();
            ob_end_clean();
        }
    }

    public function clockCleanupMayThrow(): void
    {
        Carbon::setTestNow('2025-01-01'); // reported: render() may throw before the reset
        try {
            $this->render();
        } finally {
            $this->render();
            Carbon::setTestNow(); // reported with it
        }
    }

    public function libxmlCleanupMayThrow(): void
    {
        $previous = libxml_use_internal_errors(true); // reported: render() may throw before the restore
        try {
            $this->render();
        } finally {
            $this->render();
            libxml_use_internal_errors($previous); // reported with it
        }
    }

    public function loopCleanupMayThrow(): void
    {
        $level = ob_get_level();
        ob_start(); // reported: render() may throw before the loop
        try {
            $this->render();
        } finally {
            $this->render();
            while (ob_get_level() > $level) {
                ob_end_clean();
            }
        }
    }

    public function quietCleanup(): void
    {
        ob_start();
        try {
            $this->render();
        } finally {
            libxml_clear_errors();
            restore_error_handler();
            try {
                $this->render();
            } catch (\Throwable) {
            }
            $this->keep(ob_get_clean());
        }
    }

    public function divisionMayThrow(int $count): string
    {
        ob_start(); // reported: DivisionByZeroError
        echo 100 / $count;

        return ob_get_clean();
    }

    public function divisionByANumber(int $count): string
    {
        ob_start();
        echo $count / 100;

        return ob_get_clean();
    }

    public function notRemovable(): void
    {
        ob_start(null, 0, 0); // reported: these flags forbid closing the buffer
        try {
            $this->render();
        } finally {
            ob_end_clean();
        }
    }

    public function notRemovableByName(): void
    {
        ob_start(flags: 0); // reported: these flags forbid closing the buffer
        try {
            $this->render();
        } finally {
            ob_end_clean();
        }
    }

    public function chunked(): void
    {
        ob_start(chunk_size: 4096);
        try {
            $this->render();
        } finally {
            ob_end_clean();
        }
    }

    public function loopBodyMayThrow(): void
    {
        $level = ob_get_level();
        ob_start(); // reported: render() may throw before the close
        try {
            $this->render();
        } finally {
            while (ob_get_level() > $level) {
                $this->render();
                ob_end_clean();
            }
        }
    }

    public function hexadecimalZero(): string
    {
        ob_start(); // reported: DivisionByZeroError
        echo 100 / 0x0;

        return ob_get_clean();
    }

    public function moduloByAFraction(): string
    {
        ob_start(); // reported: DivisionByZeroError, 0.5 is read as 0
        echo 100 % 0.5;

        return ob_get_clean();
    }

    public function moduloByAWholeFloat(): string
    {
        ob_start();
        echo 100 % 2.0;

        return ob_get_clean();
    }

    public function divisionByAFraction(int $count): string
    {
        ob_start();
        echo $count / 0.5;

        return ob_get_clean();
    }

    public function innerBufferClosedBeforeTheTry(): void
    {
        ob_start();
        ob_start();
        ob_end_clean();
        try {
            $this->render();
        } finally {
            ob_end_clean();
        }
    }

    private function keep(string $output): void
    {
    }

    private function render(): void
    {
    }
}
