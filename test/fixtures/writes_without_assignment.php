<?php

namespace App\Playlists;

use Igor\WorkerSafe;
use Symfony\Contracts\Service\ResetInterface;

use function App\Playlists\Support\natsort;

// Its tracks are set once, when it is built: every other method changes them without assigning them
class Playlist
{
    private array $tracks;
    private array $lastMatch = [];
    private static array $covers = [];

    public function __construct(array $tracks)
    {
        $this->tracks = $tracks;
        sort($this->tracks); // not reported: the constructor sets the initial state
    }

    public function setSorted(): void
    {
        sort($this->tracks); // reported: sort() takes the array by reference
    }

    public function addTrack(string $track): void
    {
        array_push($this->tracks, $track); // reported
    }

    public function removeLast(): void
    {
        array_pop($this->tracks); // reported
    }

    public function setLastMatch(string $title): void
    {
        preg_match('/^\d+/', $title, $this->lastMatch); // reported: preg_match() fills $matches
    }

    public function setUpperCase(): void
    {
        foreach ($this->tracks as &$track) { // reported: the loop rewrites the tracks in place
            $track = strtoupper($track);
        }
    }

    public function removeTrack(int $position): void
    {
        unset($this->tracks[$position]); // reported
    }

    public function removeCover(string $album): void
    {
        unset(self::$covers[$album]); // reported
    }

    public function setQuietOrder(): void
    {
        // @igor-ignore
        shuffle($this->tracks); // not reported
    }

    #[WorkerSafe]
    public function setVouchedOrder(): void
    {
        rsort($this->tracks); // not reported
    }

    public function setPrinted(): void
    {
        array_walk($this->tracks, function (string $track): void { // not reported: each track is passed by value
            echo $track;
        });
    }

    public function setWalked(callable $callback): void
    {
        array_walk($this->tracks, $callback, static fn () => null); // reported: igor cannot read the callback
    }

    public function setVariables(int $flags): void
    {
        extract($this->tracks, $flags); // reported: the flags may hold EXTR_REFS
    }

    public function setNaturalOrder(): void
    {
        natsort($this->tracks); // not reported: the function imported above, not PHP's natsort()
    }

    public function setTidied(): void
    {
        Support\usort($this->tracks); // not reported: a function of another namespace
    }

    public function setFirstMatch(string $title): bool
    {
        return in_array($title, $this->tracks, true) // not reported: only read
            && preg_match($this->tracks[0], $title) === 1; // not reported: the pattern is read
    }
}

// Its albums are objects: a callback that takes each one by value can still change them
class Library
{
    private array $albums;

    public function __construct(array $albums)
    {
        $this->albums = $albums;
    }

    public function setAllPlayed(): void
    {
        foreach ($this->albums as $album) {
            $album->played = true;
        }
    }

    public function setAllArchived(): void
    {
        array_walk($this->albums, static function (object $album): void {
            $album->archived = true;
        });
    }

    public function setAllCounted(): void
    {
        $album = new \stdClass();
        $album->count = 0;
        array_walk($this->albums, static function (object $album): void { // not reported: the albums are only read
            echo $album->title;
        });
        $album->count = count($this->albums);
    }

    public function setAllListed(): void
    {
        array_walk($this->albums, static function (object $album): void { // not reported: the albums are only read
            echo $album->title;
        });
    }
}

class ScopeStack
{
    private array $scopes = [];
    private array $running = [];
    private static array $depths = [];

    public function pushScope(string $scope, callable $work): mixed
    {
        array_push($this->scopes, $scope); // not reported: popped in finally
        try {
            return $work();
        } finally {
            array_pop($this->scopes); // not reported: takes back what the method pushed
        }
    }

    public function pushScopeWhen(bool $enabled, string $scope, callable $work): mixed
    {
        if ($enabled) {
            array_push($this->scopes, $scope); // not reported: popped in finally
        }
        try {
            return $work();
        } finally {
            array_pop($this->scopes); // reported: the push above may not have run
        }
    }

    public function pushScopeLate(string $scope, callable $work): void
    {
        try {
            $work();
            $this->scopes[] = $scope; // not reported: popped in finally
        } finally {
            array_pop($this->scopes); // reported: $work() may throw before the push
        }
    }

    public function pushScopeOnce(string $scope, callable $work): mixed
    {
        $this->scopes[] = $scope; // not reported: popped in finally
        try {
            return $work();
        } finally {
            array_pop($this->scopes); // not reported: takes back what the method pushed
            array_pop($this->scopes); // reported: the method pushed once
        }
    }

    public function removeScope(callable $work): mixed
    {
        try {
            return $work();
        } finally {
            array_pop($this->scopes); // reported: nothing here pushed it
        }
    }

    public function setRunning(string $scope, callable $work): mixed
    {
        $this->running[$scope] = true; // reported
        try {
            return $work();
        } finally {
            unset($this->running[$scope]); // not reported: takes back the entry the method set
        }
    }

    public function pushDepth(int $depth, callable $work): mixed
    {
        self::$depths[] = $depth; // reported: a static property is never left to its cleanup
        try {
            return $work();
        } finally {
            array_pop(self::$depths); // not reported: takes back what the method pushed
        }
    }

    public function removeRunning(string $scope, callable $work): mixed
    {
        try {
            return $work();
        } finally {
            unset($this->running[$scope]); // reported: nothing here set it
        }
    }
}

class History implements ResetInterface
{
    private array $played = [];

    public function addPlayed(string $track): void
    {
        array_unshift($this->played, $track); // not reported: emptied by reset()
    }

    public function removePlayed(int $position): void
    {
        unset($this->played[$position]); // not reported: emptied by reset()
    }

    public function reset(): void
    {
        $this->played = [];
    }
}

class Queue implements ResetInterface
{
    private array $pending = [];

    public function addPending(string $track): void
    {
        $this->pending[] = $track; // not reported here: the reset check answers for it
    }

    public function reset(): void
    {
        sort($this->pending); // not reported: but it empties nothing, the reset is still incomplete
    }
}

final class PlaylistController
{
    public function __construct(
        private Playlist $playlist,
        private ScopeStack $scopes,
        private History $history,
        private Library $library,
    ) {
    }

    public function sort(): void
    {
        $this->playlist->setSorted();
    }

    public function append(): void
    {
        $this->playlist->addTrack('intro');
    }

    public function dropLast(): void
    {
        $this->playlist->removeLast();
    }

    public function match(): void
    {
        $this->playlist->setLastMatch('01 intro');
    }

    public function shout(): void
    {
        $this->playlist->setUpperCase();
    }

    public function drop(): void
    {
        $this->playlist->removeTrack(0);
    }

    public function dropCover(): void
    {
        $this->playlist->removeCover('debut');
    }

    public function shuffle(): void
    {
        $this->playlist->setQuietOrder();
    }

    public function reverse(): void
    {
        $this->playlist->setVouchedOrder();
    }

    public function find(): bool
    {
        return $this->playlist->setFirstMatch('01 intro');
    }

    public function print(): void
    {
        $this->playlist->setPrinted();
    }

    public function walk(): void
    {
        $this->playlist->setWalked('trim');
    }

    public function extract(): void
    {
        $this->playlist->setVariables(EXTR_REFS);
    }

    public function enterWhen(): void
    {
        $this->scopes->pushScopeWhen(false, 'player', static fn () => null);
    }

    public function enterLate(): void
    {
        $this->scopes->pushScopeLate('player', static fn () => null);
    }

    public function enterOnce(): void
    {
        $this->scopes->pushScopeOnce('player', static fn () => null);
    }

    public function playAll(): void
    {
        $this->library->setAllPlayed();
    }

    public function archiveAll(): void
    {
        $this->library->setAllArchived();
    }

    public function listAll(): void
    {
        $this->library->setAllListed();
    }

    public function countAll(): void
    {
        $this->library->setAllCounted();
    }

    public function naturalOrder(): void
    {
        $this->playlist->setNaturalOrder();
    }

    public function tidy(): void
    {
        $this->playlist->setTidied();
    }

    public function descend(): void
    {
        $this->scopes->pushDepth(1, static fn () => null);
    }

    public function enter(): void
    {
        $this->scopes->pushScope('player', static fn () => null);
    }

    public function leave(): void
    {
        $this->scopes->removeScope(static fn () => null);
    }

    public function run(): void
    {
        $this->scopes->setRunning('player', static fn () => null);
    }

    public function stop(): void
    {
        $this->scopes->removeRunning('player', static fn () => null);
    }

    public function remember(): void
    {
        $this->history->addPlayed('intro');
    }

    public function forget(): void
    {
        $this->history->removePlayed(0);
    }
}
