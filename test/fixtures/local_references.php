<?php

namespace App\Trails;

// The stops of a trail: add() is its own write, reported here
class Waypoints
{
    public string $note = '';
    private array $names = [];

    public function add(string $name): void
    {
        $this->names[] = $name;
    }
}

// Hands out the waypoints of the trail being walked: shared state behind a getter
class TrailRegister
{
    private Waypoints $current;
    private \ArrayObject $log;

    public function current(): Waypoints
    {
        return $this->current;
    }

    public function log(): \ArrayObject
    {
        return $this->log;
    }
}

class Marker
{
    public string $label = '';
    public string $colour = 'white';
}

class MarkerPainter
{
    public function setColour(Marker $marker, string $colour): void
    {
        $marker->colour = $colour;
    }
}

// A helper the methods build themselves: it changes the waypoints it is given
class Surveyor
{
    public function append(Waypoints $stops): void
    {
        $stops->add('surveyed');
    }
}

// Replaces what it is given by reference: with the markers it holds, with a turnstile
class StageLoader
{
    private array $held = [];

    public function fill(array &$into): void
    {
        $into = $this->held;
    }

    public static function refill(array &$into, array $from): void
    {
        $into = $from;
    }

    public function swap(Marker &...$markers): void
    {
        foreach ($this->held as $at => $held) {
            $markers[$at] = $held;
        }
    }

    public function gate(mixed &$into, Turnstile $gate): void
    {
        $into = $gate;
    }
}

function restock(?Waypoints &$into, Waypoints $from): void
{
    $into = $from;
}

// Keeps the waypoints it is handed
class Satchel
{
    private ?Waypoints $kept = null;

    public function keep(Waypoints $stops): void
    {
        $this->kept = $stops;
    }

    public function kept(): ?Waypoints
    {
        return $this->kept;
    }
}

class Depot
{
    public static ?Marker $shown = null;
    public static int $mileage = 0;
    public static array $legs = [];
}

// Shows the marker of the depot: shared state its constructor takes on its own
class Shelf
{
    public ?Marker $shown;

    public function __construct()
    {
        $this->shown = Depot::$shown;
    }
}

// The signposts of the depot, by slot: shared state its array access reaches on its own
class Signposts implements \ArrayAccess
{
    public string $district = '';
    private static array $posts = [];

    public function offsetExists(mixed $slot): bool
    {
        return isset(self::$posts[$slot]);
    }

    public function offsetGet(mixed $slot): mixed
    {
        return self::$posts[$slot] ??= new Marker();
    }

    public function offsetSet(mixed $slot, mixed $post): void
    {
        self::$posts[$slot] = $post;
    }

    public function offsetUnset(mixed $slot): void
    {
        unset(self::$posts[$slot]);
    }

    public function addOwnPost(): void
    {
        $self = &$this;
        $self['north'] = 'cairn';
    }
}

// Adds to the mileage of the depot when PHP calls it: for count(), as a string, for a property it
// does not declare
class Turnstile implements \Countable
{
    public function count(): int
    {
        return ++Depot::$mileage;
    }

    public function __get(string $name): int
    {
        return ++Depot::$mileage;
    }

    public function __toString(): string
    {
        return (string) ++Depot::$mileage;
    }
}

// Shows the mileage of the depot: properties its constructor binds to shared state
class Odometer
{
    public int $distance;
    public array $legs;

    public function __construct()
    {
        $this->distance = &Depot::$mileage;
        $this->legs = &Depot::$legs;
    }

    public function advance(int $by): void
    {
        $this->distance += $by;
    }
}

// Binds one local to another by reference. Nothing outlives the call while both names only hold
// what the method built; a name that may hold shared state keeps every write through either.
class TrailSketcher
{
    public function __construct(private TrailRegister $register, private MarkerPainter $painter, private StageLoader $loader)
    {
    }

    public function addStages(array $stages): array
    {
        $trail = [];
        $leg = &$trail;
        $leg[] = \count($stages);

        return $trail;
    }

    public function addPlainStages(array $stages): array
    {
        $trail = [];
        $trail[] = count($stages);

        return $trail;
    }

    public function addBranches(array $path): array
    {
        $tree = [];
        $node = &$tree;
        foreach ($path as $step) {
            $node = &$node[$step];
        }
        $node['visited'] = true;

        return $tree;
    }

    public function addMarker(): Marker
    {
        $marker = new Marker();
        $pin = &$marker;
        $pin->label = 'summit';

        return $marker;
    }

    public function addPaintedMarker(): Marker
    {
        $marker = new Marker();
        $pin = &$marker;
        $this->painter->setColour($pin, 'red');

        return $marker;
    }

    public function addTally(array $stages): ?array
    {
        $tally = null;
        $slot = &$tally;
        $slot['stages'] = \count($stages);

        return $tally;
    }

    public function addDetour(bool $shared): void
    {
        $stops = new Waypoints();
        if ($shared) {
            $stops = $this->register->current();
        }
        $next = &$stops;
        $next->add('detour');
    }

    public function addLateDetour(bool $shared): void
    {
        $stops = new Waypoints();
        $next = &$stops;
        if ($shared) {
            $stops = $this->register->current();
        }
        $next->add('detour');
    }

    public function addLoopedDetour(array $names): void
    {
        $stops = new Waypoints();
        foreach ($names as $name) {
            $next = &$stops;
            $next->add($name);
            $stops = $this->register->current();
        }
    }

    public function addThroughAlias(): void
    {
        $stops = new Waypoints();
        $next = &$stops;
        $next = $this->register->current();
        $stops->add('summit');
    }

    public function addEachStop(): void
    {
        $stops = new Waypoints();
        $next = &$stops;
        foreach ([$this->register->current()] as $stops) {
            $next->add('pass');
        }
    }

    public function addToGiven(Waypoints $given): void
    {
        $target = &$given;
        $target->add('summit');
    }

    public function addToRebound(\ArrayObject $given): void
    {
        $target = [];
        $target = &$given;
        $target[] = 'summit';
    }

    public function addOnEachTurn(Waypoints $given): void
    {
        $target = new Waypoints();
        foreach ([1, 2] as $turn) {
            $target->add('summit');
            $target = &$given;
        }
    }

    public function addToMarkerOf(Marker $given): void
    {
        $marker = new Marker();
        $pin = &$marker;
        $pin = $given;
        $marker->label = 'summit';
    }

    public function addToFirstList(): void
    {
        $lists = [new Waypoints()];
        $first = &$lists[0];
        $first = $this->register->current();
        $lists[0]->add('ridge');
    }

    public function addToQueue(): void
    {
        $queue = new \ArrayObject();
        $tail = &$queue;
        $queue->append($this->register->current());
        foreach ($tail as $stops) {
            $stops->add('ford');
        }
    }

    public function addToCrate(Waypoints $given): void
    {
        $crate = [];
        $slot = &$crate;
        $slot[] = $given;
        $crate[0]->add('summit');
    }

    public function addSurveyed(Waypoints $given, bool $crated): void
    {
        $surveyor = new Surveyor();
        if ($crated) {
            $crate = &$surveyor;
        }
        $crate = new \ArrayObject();
        $surveyor->append($given);
    }

    public function addToStage(Waypoints $given): void
    {
        $stages = [];
        $stage = &$stages['summit'];
        $stages['summit'] = $given;
        $stage->add('summit');
    }

    public function addToCopy(): void
    {
        $crate = [new Waypoints()];
        $first = &$crate[0];
        $copy = $crate;
        $copy[0] = $this->register->current();
        $first->add('ridge');
    }

    public function addToEachSlot(): void
    {
        $crate = [new Waypoints()];
        $slots = &$crate;
        foreach ($slots as &$slot) {
            $slot = $this->register->current();
        }
        $crate[0]->add('ford');
    }

    public function addByName(): void
    {
        $log = [];
        $next = &$log;
        $name = 'log';
        $$name = $this->register->log();
        $next[] = 'pass';
    }

    public function addFromFile(string $file): void
    {
        $log = [];
        $next = &$log;
        include $file;
        $next[] = 'pass';
    }

    public function addWithProbe(): void
    {
        $stops = new Waypoints();
        $next = &$stops;
        $probe = new class($stops = $this->register->current()) {
            public function __construct(public Waypoints $probed)
            {
            }
        };
        $next->add('pass');
    }

    public function addExtracted(array $given): void
    {
        $log = [];
        $next = &$log;
        extract($given);
        $next[] = 'pass';
    }

    public function addEvaluated(string $code): void
    {
        $log = [];
        $next = &$log;
        eval($code);
        $next[] = 'pass';
    }

    public function addThroughVars(): void
    {
        $log = [];
        $next = &$log;
        $vars = get_defined_vars();
        $vars['log'] = $this->register->log();
        $next[] = 'pass';
    }

    public function addLoaded(): void
    {
        $markers = [];
        $pins = &$markers;
        $this->loader->fill($markers);
        $pins[0]->label = 'cairn';
    }

    public function addReloaded(array $given): void
    {
        $markers = [];
        $pins = &$markers;
        StageLoader::refill($markers, $given);
        $pins[0]->label = 'cairn';
    }

    public function addRestocked(): void
    {
        $stops = new Waypoints();
        $next = &$stops;
        restock($stops, $this->register->current());
        $next->add('ridge');
    }

    public function addSwapped(): void
    {
        $markers = [new Marker()];
        $pins = &$markers;
        $this->loader->swap(...$markers);
        $pins[0]->label = 'cairn';
    }

    public function addCounted(array $stages): int
    {
        $trail = [];
        $leg = &$trail;
        $leg[] = \count($stages);

        return \count($leg);
    }

    public function addNoted(array $stages): array
    {
        $trail = [];
        $leg = /* the stages walked so far */ &$trail;
        $leg[] = \count($stages);

        return $trail;
    }

    public function addPinned(): void
    {
        $crate = new \stdClass();
        $lid = &$crate;
        $lid->stops = $this->register->current();
        $crate->stops->note = 'cairn';
    }

    public function addStocked(): void
    {
        $crate = [];
        $slot = &$crate;
        $slot[] = $this->register->log();
        $crate[0][] = 'cairn';
    }

    public function addDeepStocked(): void
    {
        $crate = [];
        $slot = &$crate;
        $slot['north']['east'] = $this->register->log();
        $crate['north']['east'][] = 'cairn';
    }

    public function addGivenPin(Waypoints $given): void
    {
        $crate = new \stdClass();
        $lid = &$crate;
        $lid->stops = $given;
        $crate->stops->note = 'cairn';
    }

    public function addGivenStock(\ArrayObject $given): void
    {
        $crate = [];
        $slot = &$crate;
        $slot[] = $given;
        $crate[0][] = 'cairn';
    }

    public function addMerged(): void
    {
        $crate = [];
        $slot = &$crate;
        $slot += [$this->register->log()];
        $crate[0][] = 'cairn';
    }

    public function addDefaulted(): void
    {
        $crate = null;
        $slot = &$crate;
        $slot ??= $this->register->log();
        $crate[] = 'cairn';
    }

    public function addToSession(): void
    {
        $bag = [];
        $bag = &$_SESSION;
        $bag['trail'] = 'north';
    }

    public function addThroughCopy(): void
    {
        $crate = new \stdClass();
        $lid = &$crate;
        $other = $crate;
        $other->stops = $this->register->current();
        $lid->stops->add('cairn');
    }

    public function addThroughEach(): void
    {
        $crates = [new \stdClass()];
        $lids = &$crates;
        foreach ($crates as $crate) {
            $crate->stops = $this->register->current();
        }
        $lids[0]->stops->add('cairn');
    }

    public function addKept(): void
    {
        $satchel = new Satchel();
        $strap = &$satchel;
        $strap->keep($this->register->current());
        $satchel->kept()->add('cairn');
    }

    public function addOnShelf(): void
    {
        $shelf = new Shelf();
        $rack = &$shelf;
        $rack->shown->label = 'cairn';
    }

    public function addToPost(): void
    {
        $posts = new Signposts();
        $rack = &$posts;
        $rack['north']->label = 'cairn';
    }

    public function addPost(): Signposts
    {
        $posts = new Signposts();
        $rack = &$posts;
        $rack['north'] = 'cairn';

        return $rack;
    }

    public function addNestedPost(): void
    {
        $crate = [];
        $slot = &$crate;
        $slot[0] = new Signposts();
        $slot[0]['north'] = 'cairn';
    }

    public function addCratedPost(): void
    {
        $crate = ['cairn', new Signposts()];
        $slot = &$crate;
        $slot['spare']['pin'] = new Marker();
        $slot[1]['north'] = 'cairn';
    }

    public function addFromPost(): Marker
    {
        $stand = [];
        $slot = &$stand;
        $slot[0] = new Signposts();

        return $stand[0]['north'];
    }

    public function addTurnCount(): int
    {
        $gates = [];
        $slot = &$gates;
        $slot[] = new Turnstile();

        return \count($gates[0]);
    }

    public function addTurnReading(): int
    {
        $gates = [];
        $slot = &$gates;
        $slot[] = new Turnstile();

        return $slot[0]->passes;
    }

    public function addTurnText(): void
    {
        $gates = [];
        $slot = &$gates;
        $slot[] = new Turnstile();
        $slot[0] .= ' turns';
    }

    public function addCratedLog(): void
    {
        $crate = [$this->register->log()];
        $slot = &$crate;
        $slot[0][] = 'cairn';
    }

    public function addNotes(): array
    {
        $notes = [];
        $line = &$notes;
        $line['first'] = "north";
        $line['first'] .= ' ridge';

        return $notes;
    }

    public function addStampedNote(Turnstile $gate): array
    {
        $notes = [];
        $line = &$notes;
        $line['first'] = '';
        $line['first'] .= $gate;

        return $notes;
    }

    public function addBareStages(array $stages): array
    {
        $trail = [];
        $leg = &$trail;
        $leg[] = count($stages);

        return $trail;
    }

    public function addBareSized(): void
    {
        $trail = [];
        $leg = &$trail;
        sizeof($leg);
        $leg[] = 'north';
    }

    public function addCallable(): void
    {
        $tool = \count(...);
        $slot = &$tool;
        $slot[0] = 'north';
    }

    public function addOffset(): string
    {
        $text = 'abc';
        $slot = &$text;
        $slot[0] = new Turnstile();

        return $text;
    }

    public function addGateLabel(): string
    {
        $gates = [];
        $slot = &$gates;
        $slot[] = new Turnstile();

        return $slot[0];
    }

    public function addQuoted(Turnstile $gate): array
    {
        $trail = [];
        $leg = &$trail;
        $leg[] = "gate $gate";

        return $trail;
    }

    public function addKeyed(Turnstile $gate): array
    {
        $trail = [];
        $leg = &$trail;
        $leg[] = ["gate $gate" => 'north'];

        return $trail;
    }

    public function addMeasured(): array
    {
        $trail = [];
        $leg = &$trail;
        $leg[] = \strlen(new Turnstile());

        return $trail;
    }

    public function addCountedGate(Turnstile $gate): array
    {
        $trail = [];
        $leg = &$trail;
        $leg[] = \count($gate);

        return $trail;
    }

    public function addCountedEntry(array $gates): array
    {
        $trail = [];
        $leg = &$trail;
        $leg[] = \count($gates['north']);

        return $trail;
    }

    public function addRecounted(array $stages, Turnstile $gate): array
    {
        $stages = $gate;
        $trail = [];
        $leg = &$trail;
        $leg[] = \count($stages);

        return $trail;
    }

    public function addRegated(array $stages, Turnstile $gate): array
    {
        $this->loader->gate($stages, $gate);
        $trail = [];
        $leg = &$trail;
        $leg[] = \count($stages);

        return $trail;
    }

    public function addGateSlot(Turnstile $gate): array
    {
        $trail = [];
        $leg = &$trail;
        $leg["gate $gate"] = 'north';

        return $trail;
    }

    public function addNamedStage(string $name): array
    {
        $trail = [];
        $leg = &$trail;
        $leg[$name] = 'north';

        return $trail;
    }

    public function addScores(): array
    {
        $scores = [];
        $slot = &$scores;
        $slot[] = 1;
        $slot[] = 2.5;
        $slot[] = true;

        return $scores;
    }

    public function addFirstScore(): int
    {
        $scores = [];
        $slot = &$scores;
        $slot[] = 1;

        return $scores[0];
    }

    public function addJoinedGate(Turnstile $gate): string
    {
        $trail = [];
        $leg = &$trail;
        $leg[] = 'north';

        return \sprintf('%s %s', $leg[0], $gate);
    }

    public function addSpreadGates(array $gates): array
    {
        $trail = [];
        $leg = &$trail;
        $leg[] = \sprintf('%s', ...$gates);

        return $trail;
    }

    public function addSlotMarker(): array
    {
        $crate = [];
        $slot = &$crate;
        $slot[0] = new Marker();
        $slot[0]->label = 'summit';

        return $crate;
    }

    public function addMarkers(): array
    {
        $trail = [];
        $leg = &$trail;
        $leg[] = new Marker();

        return $trail;
    }

    public function addMileage(): void
    {
        $odometer = new Odometer();
        $gauge = &$odometer;
        $gauge->distance = 12;
    }

    public function addEntryMileage(): void
    {
        $rack = [];
        $slot = &$rack;
        $slot['north'][0] = new Odometer();
        $slot['north'][0]->distance = 12;
    }

    public function addMoreMileage(): void
    {
        $odometer = new Odometer();
        $gauge = &$odometer;
        $gauge->distance += 12;
    }

    public function addLeg(): void
    {
        $odometer = new Odometer();
        $gauge = &$odometer;
        $gauge->legs[] = 'north';
    }

    public function addWithoutMileage(): void
    {
        $odometer = new Odometer();
        $gauge = &$odometer;
        unset($gauge->distance);
    }

    public function addThroughLegs(): void
    {
        $odometer = new Odometer();
        $gauge = &$odometer;
        $legs = &$gauge->legs;
        $legs[] = 'north';
    }

    public function addAdvanced(): void
    {
        $rack = [];
        $slot = &$rack;
        $slot[] = new Odometer();
        $slot[0]->advance(12);
    }

    public function addPassed(): void
    {
        $stops = new Waypoints();
        $next = &$stops;
        $next->add('pass');
    }
}

class TrailController
{
    public function __construct(private TrailSketcher $sketcher, private Waypoints $waypoints, private Marker $marker, private \ArrayObject $log, private Turnstile $gate, private Signposts $signposts)
    {
    }

    public function stages(): array
    {
        return $this->sketcher->addStages(['north', 'south']);
    }

    public function plainStages(): array
    {
        return $this->sketcher->addPlainStages(['north', 'south']);
    }

    public function branches(): array
    {
        return $this->sketcher->addBranches(['north', 'ridge']);
    }

    public function marker(): Marker
    {
        return $this->sketcher->addMarker();
    }

    public function paintedMarker(): Marker
    {
        return $this->sketcher->addPaintedMarker();
    }

    public function tally(): ?array
    {
        return $this->sketcher->addTally(['north', 'south']);
    }

    public function detour(): void
    {
        $this->sketcher->addDetour(true);
    }

    public function lateDetour(): void
    {
        $this->sketcher->addLateDetour(true);
    }

    public function loopedDetour(): void
    {
        $this->sketcher->addLoopedDetour(['ford', 'pass']);
    }

    public function throughAlias(): void
    {
        $this->sketcher->addThroughAlias();
    }

    public function eachStop(): void
    {
        $this->sketcher->addEachStop();
    }

    public function toGiven(): void
    {
        $this->sketcher->addToGiven($this->waypoints);
    }

    public function toRebound(): void
    {
        $this->sketcher->addToRebound($this->log);
    }

    public function onEachTurn(): void
    {
        $this->sketcher->addOnEachTurn($this->waypoints);
    }

    public function toMarkerOf(): void
    {
        $this->sketcher->addToMarkerOf($this->marker);
    }

    public function toFirstList(): void
    {
        $this->sketcher->addToFirstList();
    }

    public function toQueue(): void
    {
        $this->sketcher->addToQueue();
    }

    public function toCrate(): void
    {
        $this->sketcher->addToCrate($this->waypoints);
    }

    public function surveyed(): void
    {
        $this->sketcher->addSurveyed($this->waypoints, false);
    }

    public function toStage(): void
    {
        $this->sketcher->addToStage($this->waypoints);
    }

    public function toCopy(): void
    {
        $this->sketcher->addToCopy();
    }

    public function toEachSlot(): void
    {
        $this->sketcher->addToEachSlot();
    }

    public function byName(): void
    {
        $this->sketcher->addByName();
    }

    public function fromFile(): void
    {
        $this->sketcher->addFromFile('stage.php');
    }

    public function withProbe(): void
    {
        $this->sketcher->addWithProbe();
    }

    public function extracted(): void
    {
        $this->sketcher->addExtracted(['stops' => $this->waypoints]);
    }

    public function evaluated(): void
    {
        $this->sketcher->addEvaluated('$stops = $this->register->current();');
    }

    public function throughVars(): void
    {
        $this->sketcher->addThroughVars();
    }

    public function loaded(): void
    {
        $this->sketcher->addLoaded();
    }

    public function reloaded(): void
    {
        $this->sketcher->addReloaded([$this->marker]);
    }

    public function restocked(): void
    {
        $this->sketcher->addRestocked();
    }

    public function swapped(): void
    {
        $this->sketcher->addSwapped();
    }

    public function counted(): int
    {
        return $this->sketcher->addCounted(['north', 'south']);
    }

    public function noted(): array
    {
        return $this->sketcher->addNoted(['north', 'south']);
    }

    public function pinned(): void
    {
        $this->sketcher->addPinned();
    }

    public function stocked(): void
    {
        $this->sketcher->addStocked();
    }

    public function deepStocked(): void
    {
        $this->sketcher->addDeepStocked();
    }

    public function givenPin(): void
    {
        $this->sketcher->addGivenPin($this->waypoints);
    }

    public function givenStock(): void
    {
        $this->sketcher->addGivenStock($this->log);
    }

    public function merged(): void
    {
        $this->sketcher->addMerged();
    }

    public function defaulted(): void
    {
        $this->sketcher->addDefaulted();
    }

    public function toSession(): void
    {
        $this->sketcher->addToSession();
    }

    public function throughCopy(): void
    {
        $this->sketcher->addThroughCopy();
    }

    public function throughEach(): void
    {
        $this->sketcher->addThroughEach();
    }

    public function kept(): void
    {
        $this->sketcher->addKept();
    }

    public function onShelf(): void
    {
        $this->sketcher->addOnShelf();
    }

    public function toPost(): void
    {
        $this->sketcher->addToPost();
    }

    public function post(): void
    {
        $this->sketcher->addPost();
    }

    public function nestedPost(): void
    {
        $this->sketcher->addNestedPost();
    }

    public function cratedPost(): void
    {
        $this->sketcher->addCratedPost();
    }

    public function fromPost(): Marker
    {
        return $this->sketcher->addFromPost();
    }

    public function turnCount(): int
    {
        return $this->sketcher->addTurnCount();
    }

    public function turnReading(): int
    {
        return $this->sketcher->addTurnReading();
    }

    public function turnText(): void
    {
        $this->sketcher->addTurnText();
    }

    public function cratedLog(): void
    {
        $this->sketcher->addCratedLog();
    }

    public function notes(): array
    {
        return $this->sketcher->addNotes();
    }

    public function stampedNote(): array
    {
        return $this->sketcher->addStampedNote($this->gate);
    }

    public function bareStages(): array
    {
        return $this->sketcher->addBareStages(['north', 'south']);
    }

    public function bareSized(): void
    {
        $this->sketcher->addBareSized();
    }

    public function callable(): void
    {
        $this->sketcher->addCallable();
    }

    public function offset(): string
    {
        return $this->sketcher->addOffset();
    }

    public function gateLabel(): string
    {
        return $this->sketcher->addGateLabel();
    }

    public function quoted(): array
    {
        return $this->sketcher->addQuoted($this->gate);
    }

    public function keyed(): array
    {
        return $this->sketcher->addKeyed($this->gate);
    }

    public function measured(): array
    {
        return $this->sketcher->addMeasured();
    }

    public function countedGate(): array
    {
        return $this->sketcher->addCountedGate($this->gate);
    }

    public function countedEntry(): array
    {
        return $this->sketcher->addCountedEntry(['north' => $this->gate]);
    }

    public function recounted(): array
    {
        return $this->sketcher->addRecounted(['north'], $this->gate);
    }

    public function regated(): array
    {
        return $this->sketcher->addRegated(['north'], $this->gate);
    }

    public function gateSlot(): array
    {
        return $this->sketcher->addGateSlot($this->gate);
    }

    public function namedStage(): array
    {
        return $this->sketcher->addNamedStage('north');
    }

    public function scores(): array
    {
        return $this->sketcher->addScores();
    }

    public function firstScore(): int
    {
        return $this->sketcher->addFirstScore();
    }

    public function joinedGate(): string
    {
        return $this->sketcher->addJoinedGate($this->gate);
    }

    public function spreadGates(): array
    {
        return $this->sketcher->addSpreadGates([$this->gate]);
    }

    public function ownPost(): void
    {
        $this->signposts->addOwnPost();
    }

    public function slotMarker(): array
    {
        return $this->sketcher->addSlotMarker();
    }

    public function markers(): array
    {
        return $this->sketcher->addMarkers();
    }

    public function mileage(): void
    {
        $this->sketcher->addMileage();
    }

    public function entryMileage(): void
    {
        $this->sketcher->addEntryMileage();
    }

    public function moreMileage(): void
    {
        $this->sketcher->addMoreMileage();
    }

    public function leg(): void
    {
        $this->sketcher->addLeg();
    }

    public function withoutMileage(): void
    {
        $this->sketcher->addWithoutMileage();
    }

    public function throughLegs(): void
    {
        $this->sketcher->addThroughLegs();
    }

    public function advanced(): void
    {
        $this->sketcher->addAdvanced();
    }

    public function passed(): void
    {
        $this->sketcher->addPassed();
    }
}
