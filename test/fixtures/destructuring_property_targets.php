<?php

namespace App\Harbor;

class Boat
{
    public bool $moored = false;
    public string $berth = '';
    public string $name = '';
    /** @var list<string> */
    public array $crew = [];
}

// Its boats are objects: a destructuring that writes one of their properties changes the boat
class Harbor
{
    /** @var list<Boat> */
    private array $boats = [];
    /** @var array{moored: bool} */
    private array $plan = ['moored' => true];
    /** @var list<Boat> */
    private static array $fleet = [];

    public function setFirstMoored(): void
    {
        $boat = $this->boats[0];
        $boat->moored = true;
        $boat->berth = 'A';
    }

    public function setFrontMoored(): void
    {
        $boat = $this->boats[0];
        [$boat->moored, $boat->berth] = [true, 'A'];
    }

    public function setSecondMoored(): void
    {
        $boat = $this->boats[1];
        list($boat->moored) = [true];
    }

    public function setPlannedMoored(): void
    {
        $boat = $this->boats[0];
        ['moored' => $boat->moored] = $this->plan;
    }

    public function setNestedMoored(): void
    {
        $boat = $this->boats[0];
        [[$boat->moored], $boat->berth] = [[true], 'B'];
    }

    public function setFirstCrewed(): void
    {
        $boat = $this->boats[0];
        [$boat->crew[0]] = ['Ana'];
    }

    public function setTakenOutMoored(): void
    {
        [$boat] = $this->boats;
        [$boat->moored] = [true];
    }

    public function setEachMoored(): void
    {
        foreach ($this->boats as $boat) {
            [$boat->moored] = [true];
        }
    }

    public function setFleetMoored(): void
    {
        $boat = self::$fleet[0];
        [$boat->moored] = [true];
    }

    public function setNamesOneByOne(Boat $boat, string $label): void
    {
        $parts = explode(' ', $label, 2);
        $boat->name = $parts[0];
        $boat->berth = $parts[1];
    }

    public function setNames(Boat $boat, string $label): void
    {
        [$boat->name, $boat->berth] = explode(' ', $label, 2);
    }

    public function setFreshMoored(): Boat
    {
        $fresh = new Boat();
        [$fresh->moored, $fresh->berth] = [true, 'C'];

        return $fresh;
    }

    /**
     * @param array<string, bool> $options
     *
     * @return array<string, bool>
     */
    public function setOptions(array $options): array
    {
        [$options['moored']] = [true];

        return $options;
    }
}

class HarbourMaster
{
    private Boat $flagship;
    /** @var array<string, bool> */
    private array $options = [];

    public function __construct(private Harbor $harbor)
    {
        $this->flagship = new Boat();
    }

    public function firstMoored(): void
    {
        $this->harbor->setFirstMoored();
    }

    public function frontMoored(): void
    {
        $this->harbor->setFrontMoored();
    }

    public function secondMoored(): void
    {
        $this->harbor->setSecondMoored();
    }

    public function plannedMoored(): void
    {
        $this->harbor->setPlannedMoored();
    }

    public function nestedMoored(): void
    {
        $this->harbor->setNestedMoored();
    }

    public function firstCrewed(): void
    {
        $this->harbor->setFirstCrewed();
    }

    public function takenOutMoored(): void
    {
        $this->harbor->setTakenOutMoored();
    }

    public function eachMoored(): void
    {
        $this->harbor->setEachMoored();
    }

    public function fleetMoored(): void
    {
        $this->harbor->setFleetMoored();
    }

    public function flagshipNamedOneByOne(): void
    {
        $this->harbor->setNamesOneByOne($this->flagship, 'Calypso A');
    }

    public function flagshipNamed(): void
    {
        $this->harbor->setNames($this->flagship, 'Calypso A');
    }

    public function newcomerNamed(): void
    {
        $this->harbor->setNames(new Boat(), 'Nautilus B');
    }

    public function freshMoored(): Boat
    {
        return $this->harbor->setFreshMoored();
    }

    /**
     * @return array<string, bool>
     */
    public function options(): array
    {
        return $this->harbor->setOptions($this->options);
    }
}
