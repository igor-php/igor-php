<?php

namespace App\Greenhouse;

class Planter
{
    public bool $watered = false;

    public function setWatered(bool $watered): void
    {
        $this->watered = $watered;
    }

    public function isWatered(): bool
    {
        return $this->watered;
    }
}

// Its planters are objects: taking one out of a property copies its handle, not the planter
class Greenhouse
{
    /** @var array<int|string, Planter> */
    private array $planters = [];
    /** @var list<list<Planter>> */
    private array $benches = [];
    /** @var list<string> */
    private array $labels = [];
    /** @var list<Planter> */
    private static array $nursery = [];

    public function setFirstWatered(): void
    {
        $planter = $this->planters[0];
        $planter->watered = true;
    }

    public function setFirstSoaked(): void
    {
        $planter = $this->planters[0];
        $planter->setWatered(true);
    }

    public function setAllWatered(): void
    {
        foreach ($this->planters as $planter) {
            $planter->watered = true;
        }
    }

    public function setFrontWatered(): void
    {
        [$planter] = $this->planters;
        $planter->watered = true;
    }

    public function setFrontSoaked(): void
    {
        [$planter] = $this->planters;
        $planter->setWatered(true);
    }

    public function setSecondWatered(): void
    {
        list(, $planter) = $this->planters;
        $planter->watered = true;
    }

    public function setFernWatered(): void
    {
        ['fern' => $planter] = $this->planters;
        $planter->watered = true;
    }

    public function setBenchWatered(): void
    {
        [[$planter]] = $this->benches;
        $planter->watered = true;
    }

    public function setSeedlingWatered(): void
    {
        [$seedling] = self::$nursery;
        $seedling->watered = true;
    }

    public function setCopyWatered(): void
    {
        $planters = $this->planters;
        [$planter] = $planters;
        $planter->watered = true;
    }

    public function setLeadWatered(): void
    {
        [$lead, $newcomer] = [$this->planters[0], new Planter()];
        $lead->watered = true;
        $newcomer->watered = false;
    }

    public function setNewcomerWatered(): void
    {
        [$lead, $newcomer] = [$this->planters[0], new Planter()];
        $newcomer->watered = $lead->isWatered();
    }

    public function setRelabeledFrontWatered(): void
    {
        [$this->labels, $front] = [['fern'], $this->planters[0]];
        $front->watered = true;
    }

    public function setRelabeledSpareWatered(): void
    {
        [$this->labels, $spare] = [['fern'], new Planter()];
        $spare->watered = true;
    }

    public function setGivenWatered(array $planters): void
    {
        [$planter] = $planters;
        $planter->watered = true;
    }

    public function setFirstLabel(): void
    {
        [$label] = $this->labels;
        $label = 'basil';
    }

    public function setSpareWatered(): void
    {
        $spares = [new Planter(), new Planter()];
        [$spare] = $spares;
        $spare->watered = true;
    }

    public function setFrontChecked(): bool
    {
        [$planter] = $this->planters;

        return $planter->isWatered();
    }
}

class GardenerController
{
    /** @var list<Planter> */
    private array $tray = [];

    public function __construct(private Greenhouse $greenhouse)
    {
    }

    public function firstWatered(): void
    {
        $this->greenhouse->setFirstWatered();
    }

    public function firstSoaked(): void
    {
        $this->greenhouse->setFirstSoaked();
    }

    public function allWatered(): void
    {
        $this->greenhouse->setAllWatered();
    }

    public function frontWatered(): void
    {
        $this->greenhouse->setFrontWatered();
    }

    public function frontSoaked(): void
    {
        $this->greenhouse->setFrontSoaked();
    }

    public function secondWatered(): void
    {
        $this->greenhouse->setSecondWatered();
    }

    public function fernWatered(): void
    {
        $this->greenhouse->setFernWatered();
    }

    public function benchWatered(): void
    {
        $this->greenhouse->setBenchWatered();
    }

    public function seedlingWatered(): void
    {
        $this->greenhouse->setSeedlingWatered();
    }

    public function copyWatered(): void
    {
        $this->greenhouse->setCopyWatered();
    }

    public function leadWatered(): void
    {
        $this->greenhouse->setLeadWatered();
    }

    public function newcomerWatered(): void
    {
        $this->greenhouse->setNewcomerWatered();
    }

    public function relabeledFrontWatered(): void
    {
        $this->greenhouse->setRelabeledFrontWatered();
    }

    public function relabeledSpareWatered(): void
    {
        $this->greenhouse->setRelabeledSpareWatered();
    }

    public function trayWatered(): void
    {
        $this->greenhouse->setGivenWatered($this->tray);
    }

    public function newcomersWatered(): void
    {
        $this->greenhouse->setGivenWatered([new Planter()]);
    }

    public function firstLabel(): void
    {
        $this->greenhouse->setFirstLabel();
    }

    public function spareWatered(): void
    {
        $this->greenhouse->setSpareWatered();
    }

    public function frontChecked(): bool
    {
        return $this->greenhouse->setFrontChecked();
    }
}
