<?php

namespace App\Parcels;

use Igor\WorkerSafe;
use Symfony\Component\HttpKernel\Event\ResponseEvent;
use Symfony\Contracts\Service\ResetInterface;

// Buffers what it sends during a batch, keeps one link per carrier and drops one on demand: three
// writes of its own
class Courier
{
    private array $links = [];
    private array $pending = [];
    private bool $batching = false;

    public function addParcel(string $carrier, array $parcel): void
    {
        $this->send($carrier, ['parcel' => $parcel]);
    }

    public function notify(string $carrier): void
    {
        $this->send($carrier, ['ping' => true]);
    }

    private function send(string $carrier, array $command): void
    {
        if ($this->batching) {
            $this->pending[$carrier][] = $command;

            return;
        }
        $this->link($carrier)->post($command);
    }

    private function link(string $carrier): Link
    {
        if (!isset($this->links[$carrier])) {
            $this->links[$carrier] = new Link($carrier);
        }

        return $this->links[$carrier];
    }

    public function removeLink(string $carrier): void
    {
        unset($this->links[$carrier]);
    }
}

// Reaches the courier by a name that says nothing (notify) and by one that does (addParcel)
class Shelf
{
    public function __construct(private Courier $courier)
    {
    }

    public function courier(): Courier
    {
        return $this->courier;
    }

    public function addBook(string $isbn): void
    {
        $this->courier->notify('post');
    }

    public function removeBook(string $isbn): void
    {
        $this->courier->addParcel('post', ['isbn' => $isbn]);
    }
}

class Catalog
{
    public function __construct(private Shelf $shelf)
    {
    }

    public function setFeatured(string $isbn): void
    {
        $this->shelf->addBook($isbn);
    }
}

// Writes igor does not report where they happen, on purpose
class Tokenizer
{
    private ?Lexer $lexer = null;
    private array $tokens = [];
    #[WorkerSafe]
    private array $seen = [];

    public function setUp(): Lexer
    {
        return $this->lexer ??= new Lexer();
    }

    public function clear(): void
    {
        $this->tokens = [];
    }

    #[WorkerSafe]
    public function setTokens(array $tokens): void
    {
        $this->tokens = $tokens;
    }

    public function addToken(string $token): void
    {
        // @igor-ignore
        $this->tokens[] = $token;
    }

    public function addSeen(string $token): void
    {
        $this->seen[] = $token;
    }
}

#[WorkerSafe]
class Memo
{
    private mixed $value = null;

    public function setValue(mixed $value): void
    {
        $this->value = $value;
    }
}

class ScopeTracker
{
    private array $stack = [];

    public function pushScope(string $scope, callable $work): mixed
    {
        $this->stack[] = $scope;
        try {
            return $work();
        } finally {
            array_pop($this->stack);
        }
    }
}

class LocaleHolder implements ResetInterface
{
    private string $locale = 'en';

    public function setLocale(string $locale): void
    {
        $this->locale = $locale;
    }

    public function reset(): void
    {
        $this->locale = 'en';
    }
}

class NonceHolder
{
    private ?string $nonce = null;

    public function setNonce(string $nonce): void
    {
        $this->nonce = $nonce;
    }

    public function onKernelResponse(ResponseEvent $event): void
    {
        $this->nonce = null;
    }
}

class Ledger
{
    private array $entries = [];

    public function addEntry(string $account, int $amount): void
    {
        $this->entries[
            $account
        ] = [
            'amount' => $amount,
        ];
    }
}

// One write is reported here, the other change is not: the call keeps its finding
class MixedWriter
{
    private int $calls = 0;

    public function setFlushed(): void
    {
        $this->calls++;
        Registry::flush();
    }
}

class Label
{
    private string $text = '';

    public function setText(string $text): void
    {
        $this->text = $text;
    }
}

class LabelPrinter
{
    public function rename(Label $label): void
    {
        $label->setText('renamed');
    }
}

// rename() is not a name the rule looks at: nothing here says the desk's own label changes
class LabelDesk
{
    public function __construct(private LabelPrinter $printer, private Label $label)
    {
    }

    public function setLabelText(): void
    {
        $this->printer->rename($this->label);
    }
}

interface Archive
{
    public function store(string $isbn): void;

    public function setLatest(string $isbn): void;
}

class Archivist
{
    public function __construct(private Archive $archive)
    {
    }

    public function addToArchive(string $isbn): void
    {
        $this->archive->store($isbn);
    }

    public function setLatest(string $isbn): void
    {
        $this->archive->setLatest($isbn);
    }
}

// A transient service: its instance state is not reported, its static state is
class DraftBasket
{
    private array $items = [];
    private static int $created = 0;

    public function addItem(string $isbn): void
    {
        $this->items[] = $isbn;
    }

    public function registerDraft(): void
    {
        self::$created++;
    }
}

// Its handlers are set once, when it is built: removing one is the only write, reported where it
// is made
class HandlerMap
{
    private array $handlers;

    public function __construct(array $handlers)
    {
        $this->handlers = $handlers;
    }

    public function removeHandler(string $name): void
    {
        unset($this->handlers[$name]);
    }
}

class Stamp
{
    private string $ink = '';

    public function setInk(string $ink): void
    {
        $this->ink = $ink;
    }
}

class StampPad
{
    public function setStampInk(Stamp $stamp): void
    {
        $stamp->setInk('red');
    }
}

// Hands on the stamp it is given: whose stamp it is decides
class StampDesk
{
    public function __construct(private StampPad $pad)
    {
    }

    public function setInkOf(Stamp $stamp): void
    {
        $this->pad->setStampInk($stamp);
    }
}

interface Inker
{
    public function setInk(Stamp $stamp): void;
}

class InkDesk
{
    public function __construct(private Inker $inker)
    {
    }

    public function setInkWith(Stamp $stamp): void
    {
        $this->inker->setInk($stamp);
    }
}

class QuietDesk
{
    public function __construct(private StampPad $pad, private Stamp $stamp)
    {
    }

    public function setQuietInk(): void
    {
        // @igor-ignore
        $this->pad->setStampInk($this->stamp);
    }
}

// A readonly property cannot be assigned again, but the object it holds still takes entries: no
// rule looks at that write
class Pigeonholes
{
    public function __construct(private readonly \ArrayObject $slots)
    {
    }

    public function setSlot(string $name, string $letter): void
    {
        $this->slots[$name] = $letter;
    }
}

// Puts its routes back after a detour, in the method taking it: a route removed elsewhere stays
// removed
class RouteMap
{
    private array $routes;

    public function __construct(array $routes)
    {
        $this->routes = $routes;
    }

    public function withDetour(string $route, callable $work): mixed
    {
        $saved = $this->routes;
        $this->routes['detour'] = $route;
        try {
            return $work();
        } finally {
            $this->routes = $saved;
        }
    }

    public function removeRoute(string $name): void
    {
        unset($this->routes[$name]);
    }
}

// One write to its zones is silenced, where it is made: removing a zone is another change
class ZoneMap
{
    private array $zones;

    public function __construct(array $zones)
    {
        $this->zones = $zones;
    }

    public function addQuietZone(string $name): void
    {
        // @igor-ignore
        $this->zones[$name] = true;
    }

    public function removeZone(string $name): void
    {
        unset($this->zones[$name]);
    }
}

class SortingBay
{
    protected array $seen = [];
}

// Resets itself, but its reset is only checked against the properties it declares
class SortingDesk extends SortingBay implements ResetInterface
{
    private array $sorted = [];

    public function addSeen(string $parcel): void
    {
        $this->seen[] = $parcel;
    }

    public function reset(): void
    {
        $this->sorted = [];
    }
}

class ArchiveRoom
{
    public function __construct(private Archive $archive)
    {
    }

    public function archive(): Archive
    {
        return $this->archive;
    }
}

// Resets itself, but its reset is only checked against the calls made on its own properties
class ArchiveClerk implements ResetInterface
{
    public function __construct(private ArchiveRoom $room)
    {
    }

    public function setFiled(string $isbn): void
    {
        $this->room->archive()->setLatest($isbn);
    }

    public function reset(): void
    {
    }
}

// Rewrites its lines in place, in a loop by reference: the lines are reported, the style built
// once in the same loop is left alone
class Banner
{
    private array $lines;
    private ?\stdClass $style = null;

    public function __construct(array $lines)
    {
        $this->lines = $lines;
    }

    public function setUpperCase(): void
    {
        foreach ($this->lines as &$line) {
            $line = strtoupper($line);
            $this->style ??= new \stdClass();
        }
    }
}

// Sets the fallback of a static catalogue through a call no rule reports: what else is reported
// on that line says nothing of it
class LocalePicker
{
    private int $picks = 0;

    public function setFromHeader(): void
    {
        Catalogue::setFallback($_SERVER['HTTP_ACCEPT_LANGUAGE'] ?? 'en');
    }

    public function setCounted(): void
    {
        Catalogue::setFallback('en_' . $this->picks++);
    }

    public function setLater(): void
    {
        Catalogue::setFallback(array_map(fn (string $tag) => $tag . $this->picks++, ['en'])[0]);
    }

    public function setProcessDefault(string $locale): void
    {
        \Locale::setDefault($locale);
    }
}

// Writes and empties two properties in one destructuring
class Hamper
{
    private array $items = [];
    private array $labels = [];

    public function setPair(array $items, array $labels): void
    {
        [$this->items, $this->labels] = [$items, $labels];
    }

    public function clear(): void
    {
        [$this->items, [$this->labels]] = [[], [[]]];
    }
}

// Fills the collection it is given, unless a branch replaced it with a new one
class Sorter
{
    public function setEntry(\ArrayObject $target, string $key, string $value): void
    {
        $entries = $target;
        if (count($entries) > 100) {
            $entries = new \ArrayObject();
        }
        $entries[$key] = $value;
    }

    public function setEntries(\ArrayObject $target, array $values): void
    {
        $entries = new \ArrayObject();
        foreach ($values as $key => $value) {
            $entries[$key] = $value;
            $entries = $target;
        }
    }

    public function setSpare(\ArrayObject $target, string $key, string $value): void
    {
        $entries = null;
        if (count($target) < 100) {
            $entries = $target;
        }
        $entries[$key] = $value;
    }

    public function setTagged(\ArrayObject $target, ?string $label): string
    {
        $tags = null;
        if (count($target) > 0) {
            $tags = ['first' => $target['first']];
        }
        if ($label !== null) {
            $tags['label'] = $label;
        }

        return implode(',', $tags ?? []);
    }
}

final class ParcelController
{
    public function __construct(
        private Courier $courier,
        private Shelf $shelf,
        private Catalog $catalog,
        private Tokenizer $tokenizer,
        private Memo $memo,
        private ScopeTracker $scopes,
        private LocaleHolder $localeHolder,
        private NonceHolder $nonceHolder,
        private Ledger $ledger,
        private MixedWriter $mixed,
        private LabelDesk $labelDesk,
        private Archivist $archivist,
        private DraftBasket $basket,
        private HandlerMap $handlerMap,
        private StampDesk $stampDesk,
        private InkDesk $inkDesk,
        private QuietDesk $quietDesk,
        private Stamp $stamp,
        private Pigeonholes $pigeonholes,
        private RouteMap $routeMap,
        private ZoneMap $zoneMap,
        private SortingDesk $sortingDesk,
        private ArchiveClerk $archiveClerk,
        private Banner $banner,
        private LocalePicker $localePicker,
        private Sorter $sorter,
        private Hamper $hamper,
        private \ArrayObject $bin,
        private $anyCourier,
    ) {
    }

    public function fillPigeonhole(): void
    {
        $this->pigeonholes->setSlot('a', 'letter');
    }

    public function closeRoute(): void
    {
        $this->routeMap->removeRoute('north');
    }

    public function closeZone(): void
    {
        $this->zoneMap->removeZone('north');
    }

    public function trackSeen(): void
    {
        $this->sortingDesk->addSeen('parcel');
    }

    public function fileThroughRoom(): void
    {
        $this->archiveClerk->setFiled('978-0');
    }

    public function shout(): void
    {
        $this->banner->setUpperCase();
    }

    public function pickLocale(): void
    {
        $this->localePicker->setFromHeader();
    }

    public function pickCountedLocale(): void
    {
        $this->localePicker->setCounted();
    }

    public function pickLocaleLater(): void
    {
        $this->localePicker->setLater();
    }

    public function pickProcessLocale(): void
    {
        $this->localePicker->setProcessDefault('en');
    }

    public function sortIntoBin(): void
    {
        $this->sorter->setEntry($this->bin, 'k', 'v');
    }

    public function sortAllIntoBin(): void
    {
        $this->sorter->setEntries($this->bin, ['k' => 'v']);
    }

    public function sortIntoSpare(): void
    {
        $this->sorter->setSpare($this->bin, 'k', 'v');
    }

    public function tagBin(): string
    {
        return $this->sorter->setTagged($this->bin, 'fragile');
    }

    public function fillHamper(): void
    {
        $this->hamper->setPair(['jam'], ['fragile']);
    }

    public function emptyHamper(): void
    {
        $this->hamper->clear();
    }

    public function sendParcel(): void
    {
        $this->courier->addParcel('post', []);
    }

    public function shelveBook(): void
    {
        $this->shelf->addBook('978-0');
    }

    public function unshelveBook(): void
    {
        $this->shelf->removeBook('978-0');
    }

    public function featureBook(): void
    {
        $this->catalog->setFeatured('978-0');
    }

    public function prepareTokenizer(): void
    {
        $this->tokenizer->setUp();
    }

    public function emptyTokenizer(): void
    {
        $this->tokenizer->clear();
    }

    public function replaceTokens(): void
    {
        $this->tokenizer->setTokens([]);
    }

    public function appendToken(): void
    {
        $this->tokenizer->addToken('a');
    }

    public function rememberToken(): void
    {
        $this->tokenizer->addSeen('a');
    }

    public function memoize(): void
    {
        $this->memo->setValue(1);
    }

    public function enterScope(): void
    {
        $this->scopes->pushScope('checkout', static fn () => null);
    }

    public function switchLocale(): void
    {
        $this->localeHolder->setLocale('fr');
    }

    public function issueNonce(): void
    {
        $this->nonceHolder->setNonce('abc');
    }

    public function bookEntry(): void
    {
        $this->ledger->addEntry('sales', 10);
    }

    public function flushMixed(): void
    {
        $this->mixed->setFlushed();
    }

    public function relabel(): void
    {
        $this->labelDesk->setLabelText();
    }

    public function archive(): void
    {
        $this->archivist->addToArchive('978-0');
    }

    public function archiveLatest(): void
    {
        $this->archivist->setLatest('978-0');
    }

    public function fillBasket(): void
    {
        $this->basket->addItem('978-0');
    }

    public function countDraft(): void
    {
        $this->basket->registerDraft();
    }

    public function dropLink(): void
    {
        $this->courier->removeLink('post');
    }

    public function forgetHandler(): void
    {
        $this->handlerMap->removeHandler('mail');
    }

    public function stampFresh(): void
    {
        $this->stampDesk->setInkOf(new Stamp());
    }

    public function stampOwn(): void
    {
        $this->stampDesk->setInkOf($this->stamp);
    }

    public function inkFresh(): void
    {
        $this->inkDesk->setInkWith(new Stamp());
    }

    public function inkOwn(): void
    {
        $this->inkDesk->setInkWith($this->stamp);
    }

    public function quietInk(): void
    {
        $this->quietDesk->setQuietInk();
    }

    public function sendThroughGetter(): void
    {
        $this->shelf->courier()->addParcel('post', []);
    }

    public function sendUntyped(): void
    {
        $this->anyCourier->addParcel('post', []);
    }
}
