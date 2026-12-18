<?php

namespace App\Trails\Promoted;

// The constructor promotes a parameter it takes by reference: the property and the variable of
// the caller are one array, and a write through a local bound to the parameter reaches both
class SharedLogbook
{
    public function __construct(private string $title, private array &$entries)
    {
        $last = &$entries;
        $last[] = 'opened';
    }

    public function setEntries(array &$entries): void
    {
        $this->__construct('summit', $entries);
    }
}

// The same constructor with the parameter taken by value: it is a parameter all the same, and a
// reference to a parameter is followed with caution
class OwnLogbook
{
    public function __construct(private string $title, private array $entries)
    {
        $last = &$entries;
        $last[] = 'opened';
    }

    public function setEntries(array $entries): void
    {
        $this->__construct('summit', $entries);
    }
}

// A constructor that runs again replaces the properties it promotes, which igor does not read as
// a write: a reference between two locals of such a constructor is followed as it was
class StampedLogbook
{
    public function __construct(string $title, private array $entries)
    {
        $stamps = [];
        $last = &$stamps;
        $last[] = 'opened';
    }

    public function setEntries(array $entries): void
    {
        $this->__construct('summit', $entries);
    }
}

// The same with a parameter promoted by reference, which ties the property to the variable of
// the caller
class MirroredLogbook
{
    public function __construct(private array &$entries)
    {
        $stamps = [];
        $last = &$stamps;
        $last[] = 'opened';
    }

    public function setEntries(array &$entries): void
    {
        $this->__construct($entries);
    }
}

class LogbookController
{
    public function __construct(private SharedLogbook $shared, private OwnLogbook $own, private StampedLogbook $stamped, private MirroredLogbook $mirrored)
    {
    }

    public function sharedEntries(): void
    {
        $entries = [];
        $this->shared->setEntries($entries);
    }

    public function ownEntries(): void
    {
        $this->own->setEntries(['north']);
    }

    public function stampedEntries(): void
    {
        $this->stamped->setEntries(['north']);
    }

    public function mirroredEntries(): void
    {
        $entries = [];
        $this->mirrored->setEntries($entries);
    }
}
