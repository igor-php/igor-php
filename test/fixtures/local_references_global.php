<?php

use function App\Trails\Kit\restock as sizeof;

// The same binds in a file with no namespace: an unqualified count() can only be the function of
// PHP there, sizeof() is the function of the application the file imports under that name, and
// namespace\extract() is the extract() of PHP.
class RootSketcher
{
    public function addRootStages(array $stages): array
    {
        $trail = [];
        $leg = &$trail;
        $leg[] = count($stages);

        return $trail;
    }

    public function addRootRestocked(array $stages): void
    {
        $pile = sizeof($stages);
        $top = &$pile;
        $top[] = 'summit';
    }

    public function addRootRelative(array $given): array
    {
        $log = [];
        $next = &$log;
        namespace\extract($given);
        $next[] = 'summit';

        return $log;
    }
}

class RootController
{
    public function __construct(private RootSketcher $sketcher, private \ArrayObject $log)
    {
    }

    public function rootStages(): array
    {
        return $this->sketcher->addRootStages(['north', 'south']);
    }

    public function rootRestocked(): void
    {
        $this->sketcher->addRootRestocked(['north', 'south']);
    }

    public function rootRelative(): array
    {
        return $this->sketcher->addRootRelative(['log' => $this->log]);
    }
}
