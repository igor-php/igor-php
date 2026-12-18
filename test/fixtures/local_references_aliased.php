<?php

namespace App\Trails\Aliased;

// An import only applies to the code that follows it: here census() and count() are still
// functions of the namespace, which another file may declare, and which may hand out shared state.
class EarlyKeeper
{
    public function addEarlyCensus(array $stages): void
    {
        $pile = census($stages);
        $top = &$pile;
        $top[] = 'summit';
    }

    public function addEarlyCount(array $stages): void
    {
        $pile = count($stages);
        $top = &$pile;
        $top[] = 'summit';
    }
}

class EarlyController
{
    public function __construct(private EarlyKeeper $keeper)
    {
    }

    public function earlyCensus(): void
    {
        $this->keeper->addEarlyCensus(['north', 'south']);
    }

    public function earlyCount(): void
    {
        $this->keeper->addEarlyCount(['north', 'south']);
    }
}

use function count;
use function count as census;
use function count as tally;
use function extract;
use function extract as loadLocals;
use function \extract as unpackLocals;
use function get_defined_vars as allLocals, extract as spreadLocals;
use function extract as strlen;

// Binds two locals in a method that calls a function of PHP under the name the file imports it
// with. extract() and get_defined_vars() reach the locals by name whatever they are called here:
// the log the caller hands over replaces the bound local. count() still only gives a number.
class LogKeeper
{
    public function addLoadedLocals(array $given): array
    {
        $log = [];
        $next = &$log;
        loadLocals($given);
        $next[] = 'summit';

        return $log;
    }

    public function addUnpackedLocals(array $given): array
    {
        $log = [];
        $next = &$log;
        unpackLocals($given);
        $next[] = 'summit';

        return $log;
    }

    public function addSpreadLocals(array $given): array
    {
        $log = [];
        $next = &$log;
        spreadLocals($given);
        $next[] = 'summit';

        return $log;
    }

    public function addImportedLocals(array $given): array
    {
        $log = [];
        $next = &$log;
        extract($given);
        $next[] = 'summit';

        return $log;
    }

    public function addMeasuredLocals(array $given): array
    {
        $log = [];
        $next = &$log;
        $next[] = strlen($given);

        return $log;
    }

    public function addFromAllLocals(\ArrayObject $shared): array
    {
        $log = [];
        $next = &$log;
        $all = allLocals();
        $all['log'] = $shared;
        $next[] = 'summit';

        return $log;
    }

    public function addTallied(array $stages): array
    {
        $log = [];
        $next = &$log;
        $next[] = tally($stages);

        return $log;
    }
}

class LogController
{
    public function __construct(private LogKeeper $keeper, private \ArrayObject $log)
    {
    }

    public function loadedLocals(): array
    {
        return $this->keeper->addLoadedLocals(['log' => $this->log]);
    }

    public function unpackedLocals(): array
    {
        return $this->keeper->addUnpackedLocals(['log' => $this->log]);
    }

    public function spreadLocals(): array
    {
        return $this->keeper->addSpreadLocals(['log' => $this->log]);
    }

    public function importedLocals(): array
    {
        return $this->keeper->addImportedLocals(['log' => $this->log]);
    }

    public function measuredLocals(): array
    {
        return $this->keeper->addMeasuredLocals(['log' => $this->log]);
    }

    public function fromAllLocals(): array
    {
        return $this->keeper->addFromAllLocals($this->log);
    }

    public function tallied(): array
    {
        return $this->keeper->addTallied(['north', 'south']);
    }
}
