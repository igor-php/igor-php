<?php

namespace App\Trails\Shadowed;

use function App\Trails\Kit\restock as sizeof;
use function App\Trails\Kit\{strlen};
use function sprintf;

// The cairns of the trail being walked: shared state
class CairnPile
{
    private static ?\ArrayObject $cairns = null;

    public static function cairns(): \ArrayObject
    {
        return self::$cairns ??= new \ArrayObject();
    }
}

// Not the count() of PHP: it hands out the shared cairns
function count(array $stages): \ArrayObject
{
    return CairnPile::cairns();
}

// Binds a local that holds what a function returned. A function of the application that goes by
// the name of one PHP has may hand out the shared cairns: only \count(), and sprintf() which the
// file imports from PHP, are the functions of PHP here.
class CairnBuilder
{
    public function addDefinedHere(array $stages): void
    {
        $pile = count($stages);
        $top = &$pile;
        $top[] = 'summit';
    }

    public function addImportedAs(array $stages): void
    {
        $pile = sizeof($stages);
        $top = &$pile;
        $top[] = 'summit';
    }

    public function addImportedInGroup(array $stages): void
    {
        $pile = strlen($stages);
        $top = &$pile;
        $top[] = 'summit';
    }

    public function addQualified(array $stages): void
    {
        $pile = \App\Trails\Kit\count($stages);
        $top = &$pile;
        $top[] = 'summit';
    }

    public function addCounted(array $stages): array
    {
        $trail = [];
        $leg = &$trail;
        $leg[] = \count($stages);

        return $trail;
    }

    public function addLabelled(array $stages): array
    {
        $trail = [];
        $leg = &$trail;
        $leg[] = sprintf('%d stages', \count($stages));

        return $trail;
    }
}

class CairnController
{
    public function __construct(private CairnBuilder $builder)
    {
    }

    public function definedHere(): void
    {
        $this->builder->addDefinedHere(['north', 'south']);
    }

    public function importedAs(): void
    {
        $this->builder->addImportedAs(['north', 'south']);
    }

    public function importedInGroup(): void
    {
        $this->builder->addImportedInGroup(['north', 'south']);
    }

    public function qualified(): void
    {
        $this->builder->addQualified(['north', 'south']);
    }

    public function counted(): array
    {
        return $this->builder->addCounted(['north', 'south']);
    }

    public function labelled(): array
    {
        return $this->builder->addLabelled(['north', 'south']);
    }
}
