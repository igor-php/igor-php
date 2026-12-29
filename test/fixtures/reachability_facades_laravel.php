<?php

// How Laravel code reaches a service without injecting it: a facade, a helper, app() or a binding
// of an interface. Every method of Board and Repository is only called one way, named after it.

namespace App\Support {
    class Board
    {
        private array $rows = [];

        public function viaFacade(): void { $this->rows[] = 1; }
        public function viaGlobalAlias(): void { $this->rows[] = 1; }
        public function viaRealTimeFacade(): void { $this->rows[] = 1; }
        public function viaAppClass(): void { $this->rows[] = 1; }
        public function viaAppId(): void { $this->rows[] = 1; }
        public function viaResolve(): void { $this->rows[] = 1; }
        public function viaAppMake(): void { $this->rows[] = 1; }
        public function viaAppFacade(): void { $this->rows[] = 1; }
        public function viaLocal(): void { $this->rows[] = 1; }
        public function viaInterface(): void { $this->rows[] = 1; }
        public function viaClosure(): void { $this->rows[] = 1; }
        public function viaChain(): void { $this->rows[] = 1; }
        public function viaReassigned(): void { $this->rows[] = 1; }
        public function viaStaticCall(): void { $this->rows[] = 1; }
        public function viaShadowedHelper(): void { $this->rows[] = 1; }
        public function atBoot(): void { $this->rows[] = 1; }

        public function self(): Board { return $this; }
    }

    interface BoardContract
    {
        public function viaInterface(): void;
    }
}

namespace Illuminate\View {
    class Factory
    {
        private array $shared = [];

        public function share(string $key, mixed $value): void { $this->shared[$key] = $value; }
        public function make(string $view): void { $this->shared[$view] = true; }
        public function composer(string $view): void { $this->shared[$view] = true; }
    }
}

namespace Illuminate\Cache {
    class CacheManager
    {
        private array $stores = [];

        public function extend(string $driver): void { $this->stores[$driver] = true; }
        public function store(): void { $this->stores['default'] = true; }
        public function __call(string $method, array $parameters): mixed { $this->store(); return null; }
    }

    // What CacheManager::__call() forwards to
    class Repository
    {
        private array $events = [];

        public function put(string $key): void { $this->events[] = $key; }
        public function get(string $key): void { $this->events[] = $key; }
        public function forget(string $key): void { $this->events[] = $key; }
        public function flush(): void { $this->events = [1]; }
        public function extend(string $driver): void { $this->events[] = $driver; }
    }
}

namespace App\Http\Controllers {
    use App\Facades\Board as BoardFacade;
    use App\Support\Board;
    use App\Support\BoardContract;
    use Illuminate\Support\Facades\App;
    use Illuminate\Support\Facades\Cache;
    use Illuminate\Support\Facades\View;

    class PageController
    {
        public function __construct(private BoardContract $contract)
        {
        }

        public function facades(): void
        {
            BoardFacade::viaFacade();
            \BoardAlias::viaGlobalAlias();
            \Facades\App\Support\Board::viaRealTimeFacade();
            View::share('user', 'alice');
            Cache::extend('custom');
            Cache::put('key');
        }

        public function helpers(): void
        {
            view()->composer('page');
            view('page');
            cache('key');
            cache()->forget('key');
        }

        public function container(): void
        {
            app(Board::class)->viaAppClass();
            app('board')->viaAppId();
            resolve(Board::class)->viaResolve();
            app()->make(Board::class)->viaAppMake();
            App::make(Board::class)->viaAppFacade();
            app('board')->self()->viaChain();
            $this->contract->viaInterface();

            $board = app('board');
            $board->viaLocal();
            array_map(function () use ($board) {
                $board->viaClosure();
            }, [1]);

            $board = $this->anything();
            $board->viaReassigned();

            // Not a facade: a static call says nothing about the container
            Board::viaStaticCall();
        }

        private function anything()
        {
            return null;
        }
    }
}

// app() here is the namespace's own function
namespace App\Legacy {
    function app(string $id): object
    {
        return new \stdClass();
    }

    class LegacyController
    {
        public function show(): void
        {
            app('board')->viaShadowedHelper();
        }
    }
}

namespace App\Providers {
    use App\Facades\Board;
    use Illuminate\Support\Facades\Cache;

    class AppServiceProvider
    {
        public function boot(): void
        {
            Board::atBoot();
            Cache::flush();
        }
    }
}
