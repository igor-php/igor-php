<?php

namespace App\Seating;

// The worker keeps one plan. A destructuring by reference makes a local another name of a seat of
// the plan itself, as =& does: what is written to the local stays in the plan for the next request
class SeatingPlan
{
    private array $rows = [['A1', 'A2'], ['B1', 'B2']];
    private array $sections = ['north' => ['A1'], 'south' => ['B1']];
    private static array $aisles = [['left'], ['right']];
    private static array $gates = ['east' => ['E1'], 'west' => ['W1']];

    public function setFrontRow(): void
    {
        $front = &$this->rows[0]; // not reported here: UsherController::frontRow() is
        $front = ['VIP'];
    }

    public function setFirstRow(): void
    {
        [&$first] = $this->rows; // not reported here: UsherController::firstRow() is
        $first = ['VIP'];
    }

    public function addToSection(string $seat): void
    {
        ['north' => &$section] = $this->sections; // not reported here: UsherController::section() is
        $section[] = $seat;
    }

    public function setSecondRow(): void
    {
        list(, &$second) = $this->rows; // not reported here: UsherController::secondRow() is
        $second = ['staff'];
    }

    public function setCornerSeat(string $seat): void
    {
        [[&$corner]] = $this->rows; // not reported here: UsherController::cornerSeat() is
        $corner = $seat;
    }

    public function setFirstAisle(): void
    {
        [&$first] = self::$aisles; // not reported here: UsherController::firstAisle() is
        $first = ['closed'];
    }

    public function addToGate(string $queue): void
    {
        ['east' => &$gate] = self::$gates; // not reported here: UsherController::gate() is
        $gate[] = $queue;
    }

    public function setSecondAisle(): void
    {
        list(, &$second) = self::$aisles; // not reported here: UsherController::secondAisle() is
        $second = ['closed'];
    }

    public function setAisleSide(string $side): void
    {
        [[&$corner]] = static::$aisles; // not reported here: UsherController::aisleSide() is
        $corner = $side;
    }

    public function setCopiedRow(): void
    {
        [$first] = $this->rows; // not reported: $first is a copy of the row
        $first = ['VIP'];
    }

    public function setVenue(string $venue): void
    {
        ['VENUE' => &$current] = $_ENV; // reported: $current is an entry of the process environment
        $current = $venue;
    }

    public function setCopiedVenue(string $venue): void
    {
        ['VENUE' => $current] = $_ENV; // not reported: the environment is read
        $current = $venue;
    }

    public function setHouseRule(string $rule): void
    {
        [&$first] = $GLOBALS['houseRules']; // not reported: the write below is
        $first = $rule; // reported: $first is an entry of a global variable
    }

    public function setCopiedHouseRule(string $rule): void
    {
        [$first] = $GLOBALS['houseRules']; // not reported: $first is a copy of the entry
        $first = $rule; // not reported
    }
}

final class UsherController
{
    public function __construct(private SeatingPlan $plan)
    {
    }

    public function frontRow(): void
    {
        $this->plan->setFrontRow();
    }

    public function firstRow(): void
    {
        $this->plan->setFirstRow();
    }

    public function section(): void
    {
        $this->plan->addToSection('A3');
    }

    public function secondRow(): void
    {
        $this->plan->setSecondRow();
    }

    public function cornerSeat(): void
    {
        $this->plan->setCornerSeat('A0');
    }

    public function firstAisle(): void
    {
        $this->plan->setFirstAisle();
    }

    public function gate(): void
    {
        $this->plan->addToGate('E2');
    }

    public function secondAisle(): void
    {
        $this->plan->setSecondAisle();
    }

    public function aisleSide(): void
    {
        $this->plan->setAisleSide('centre');
    }

    public function copiedRow(): void
    {
        $this->plan->setCopiedRow();
    }

    public function venue(): void
    {
        $this->plan->setVenue('arena');
    }

    public function copiedVenue(): void
    {
        $this->plan->setCopiedVenue('arena');
    }

    public function houseRule(): void
    {
        $this->plan->setHouseRule('no flash');
    }

    public function copiedHouseRule(): void
    {
        $this->plan->setCopiedHouseRule('no flash');
    }
}
