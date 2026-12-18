<?php

namespace App\Trails\First;

use function count;

// count() is the function of PHP here: the namespace imports it
class FirstSketcher
{
    public function addFirstStages(array $stages): array
    {
        $trail = [];
        $leg = &$trail;
        $leg[] = count($stages);

        return $trail;
    }
}

class FirstController
{
    public function __construct(private FirstSketcher $sketcher)
    {
    }

    public function firstStages(): array
    {
        return $this->sketcher->addFirstStages(['north', 'south']);
    }
}

namespace App\Trails\Second;

// The import above belongs to the other namespace: here count() may be a function this namespace
// declares in another file, which may hand out shared state
class SecondSketcher
{
    public function addSecondStages(array $stages): void
    {
        $pile = count($stages);
        $top = &$pile;
        $top[] = 'summit';
    }
}

class SecondController
{
    public function __construct(private SecondSketcher $sketcher)
    {
    }

    public function secondStages(): void
    {
        $this->sketcher->addSecondStages(['north', 'south']);
    }
}

namespace App\Trails\Third;

use function count;

// This namespace imports count() too: its own import is the one that applies here, not the one
// of the first namespace
class ThirdSketcher
{
    public function addThirdStages(array $stages): array
    {
        $trail = [];
        $leg = &$trail;
        $leg[] = count($stages);

        return $trail;
    }
}

class ThirdController
{
    public function __construct(private ThirdSketcher $sketcher)
    {
    }

    public function thirdStages(): array
    {
        return $this->sketcher->addThirdStages(['north', 'south']);
    }
}
