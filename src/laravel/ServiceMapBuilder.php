<?php

namespace IgorPhp\Laravel;

use Closure;
use Illuminate\Contracts\Foundation\Application;

/**
 * Builds the igor service map of a Laravel application, in the format written by the
 * Symfony bundle (definitions + aliases), so the igor binary audits both the same way.
 *
 * Under Octane, an object outlives the request only if it lives in the base application
 * that Octane clones for every request: the singletons resolved while the worker boots
 * (by the service providers, or listed in octane.warm). A singleton first resolved during
 * a request lives in the request's clone and is dropped with it, like bind() and scoped()
 * services and the bindings listed in octane.flush.
 *
 * A Laravel application runs in a FrankenPHP worker through Octane: without it, the map cannot
 * say what persists (see octaneInstalled()), and igor:dump refuses to write one.
 */
final class ServiceMapBuilder
{
    /**
     * Tag of the classes whose code the framework runs in the worker without them persisting:
     * controllers, middlewares, event listeners and queued jobs. Its parameters say which methods
     * run and when ('kind', and 'event', 'method' and 'queued' for a listener); igor starts its
     * reachability walk from them.
     */
    public const ENTRYPOINT_TAG = 'igor.entrypoint';

    /** Laravel's queued job interface: such a job runs in a queue worker (queue:work), another long-running process. */
    private const SHOULD_QUEUE = 'Illuminate\\Contracts\\Queue\\ShouldQueue';

    /** Base class of the facades. */
    private const FACADE = 'Illuminate\\Support\\Facades\\Facade';

    /**
     * The managers whose __call() forwards to their default driver, with the id of that driver:
     * Cache::put() is called on cache.store. redis.connection is left out, since building it
     * connects to the server.
     */
    private const FORWARDS = [
        'auth' => 'auth.driver',
        'cache' => 'cache.store',
        'db' => 'db.connection',
        'filesystem' => 'filesystem.disk',
        'mail.manager' => 'mailer',
        'queue' => 'queue.connection',
        'session' => 'session.store',
    ];

    private const MAX_DEPTH = 10;

    /** Framework classes whose dependencies are left to Octane, which resets the framework state itself. */
    private const FRAMEWORK_NAMESPACES = ['Illuminate\\', 'Laravel\\'];

    /** Octane events fired around every request: a listener on any other event does not reset state between requests. */
    private const REQUEST_EVENTS = [
        'Laravel\\Octane\\Events\\RequestReceived',
        'Laravel\\Octane\\Events\\RequestHandled',
        'Laravel\\Octane\\Events\\RequestTerminated',
        'Laravel\\Octane\\Contracts\\OperationTerminated',
    ];

    private array $definitions = [];

    private array $warnings = [];

    /** @var array<string, true> Files of the closure routes, which run in the worker without any class */
    private array $entrypointFiles = [];

    /** @var array<string, string> Id of the definition of each entry point class */
    private array $entrypointIds = [];

    /** @var array<string, string> Id of the service of each facade class and global alias */
    private array $facades = [];

    /**
     * Class of the services the definitions do not hold, because only building them tells it. They
     * stay apart: a definition says how long a service lives, and would change what igor reports.
     *
     * @var array<string, string>
     */
    private array $services = [];

    /** @var list<string>|null Classes declared in app/ */
    private ?array $appClasses = null;

    /** @var array<string, string>|null Source code of the Octane listeners, by class */
    private ?array $listenerSources = null;

    public function __construct(private Application $app)
    {
    }

    /** Octane runs Laravel in a worker: igor audits an application as it runs under Octane. */
    public static function octaneInstalled(): bool
    {
        return class_exists('Laravel\\Octane\\Octane');
    }

    public function build(): array
    {
        if (!self::octaneInstalled()) {
            throw new \LogicException('Laravel Octane is not installed.');
        }

        $this->definitions = [];
        $this->entrypointFiles = [];
        $this->entrypointIds = [];
        $this->facades = [];
        $this->services = [];
        $this->appClasses = null;
        $this->warm();

        [$instances, $scoped, $aliases] = (function () {
            return [$this->instances, $this->scopedInstances, $this->aliases];
        })->call($this->app);

        // Bindings Octane drops before every request never outlive it
        $transient = array_fill_keys(array_merge($scoped, $this->config('octane.flush', [])), true);

        // 1. Objects of the base application: they persist across requests
        foreach ($instances as $abstract => $instance) {
            if (is_object($instance) && !isset($transient[$abstract])) {
                $this->addDefinition($abstract, get_class($instance), true);
            }
        }

        // 2. Other bindings: bind(), scoped(), flushed or lazy singletons, created per request
        foreach ($this->app->getBindings() as $abstract => $binding) {
            if (!isset($this->definitions[$abstract])) {
                $this->addDefinition($abstract, $this->concreteClass($abstract, $binding['concrete'] ?? null), false);
            }
        }

        // 3. Controllers, middlewares, listeners and jobs are rebuilt for every request (or job), but
        // their code still runs in the worker
        $this->addControllers();
        $this->addMiddlewares();
        $this->addListeners();
        $this->addJobs();

        // 4. What persistent services retain through their constructor persists with them
        foreach ($this->definitions as $id => $definition) {
            if ($definition['shared']) {
                $this->definitions[$id]['arguments'] = $this->dependencies($definition['class'], 0);
            }
        }

        // 5. The services behind the facades, once what persists is known: building one here says
        // nothing about its lifetime
        $this->addFacades();
        $forwards = $this->addForwards();

        return [
            // Each request gets its own clone of the container and the config: a persistent
            // service that keeps them keeps a stale copy
            'persistence' => 'octane',
            'definitions' => $this->definitions,
            'aliases' => $aliases,
            'entrypoint_files' => array_keys($this->entrypointFiles),
            // How the code reaches a service without injecting it, for the reachability walk
            'facades' => (object) $this->facades,
            'forwards' => (object) $forwards,
            'services' => (object) $this->services,
            'warnings' => $this->warnings,
        ];
    }

    /** @return string[] */
    public function getWarnings(): array
    {
        return $this->warnings;
    }

    /** Resolves the octane.warm services like Octane does when a worker boots. */
    private function warm(): void
    {
        foreach ($this->config('octane.warm', []) as $service) {
            if (!is_string($service) || !$this->app->bound($service)) {
                continue;
            }
            try {
                $this->app->make($service);
            } catch (\Throwable $e) {
                $this->warnings[] = sprintf('Could not warm %s: %s', $service, $e->getMessage());
            }
        }
    }

    private function addDefinition(string $id, ?string $class, bool $shared, array $tags = []): void
    {
        if ($class === null || $class === Closure::class || str_contains($class, '@anonymous')) {
            return;
        }

        $this->definitions[$id] = [
            'class' => $class,
            'public' => true,
            'shared' => $shared,
            'resettable' => $shared && $this->isResettable($class),
            'arguments' => [],
            'tags' => $tags,
        ];
    }

    /** Finds the class a binding builds without resolving it, or null when only running its closure would tell. */
    private function concreteClass(string $abstract, mixed $concrete): ?string
    {
        if (is_string($concrete)) {
            return class_exists($concrete) ? $concrete : null;
        }
        if (!$concrete instanceof Closure) {
            return null;
        }

        $closure = new \ReflectionFunction($concrete);

        // bind(A::class, B::class) and singleton(A::class) wrap the class name in a closure
        $vars = $closure->getStaticVariables();
        if (isset($vars['concrete']) && is_string($vars['concrete'])) {
            return class_exists($vars['concrete']) ? $vars['concrete'] : null;
        }

        // A factory closure: trust its declared return type
        $type = $closure->getReturnType();
        if ($type instanceof \ReflectionNamedType && !$type->isBuiltin() && class_exists($type->getName())) {
            return $type->getName();
        }

        if (!class_exists($abstract)) {
            return null;
        }
        // Class names ignore case: 'redis' is the id of Laravel's manager, not the Redis class of phpredis
        $class = new \ReflectionClass($abstract);

        return $class->isAbstract() || $class->getName() !== ltrim($abstract, '\\') ? null : $abstract;
    }

    /** Builds a binding whose class only its factory knows, like the service that retained it did. */
    private function resolvedClass(string $abstract): ?string
    {
        try {
            $instance = $this->app->make($abstract);
        } catch (\Throwable $e) {
            $this->warnings[] = sprintf('Could not resolve %s to audit it: %s', $abstract, $e->getMessage());

            return null;
        }

        return is_object($instance) ? get_class($instance) : null;
    }

    private function addControllers(): void
    {
        if (!$this->app->bound('router')) {
            return;
        }

        foreach ($this->app['router']->getRoutes() as $route) {
            $uses = $route->getAction('uses');
            if ($uses instanceof Closure) {
                $file = (new \ReflectionFunction($uses))->getFileName();
                if ($file !== false) {
                    $this->entrypointFiles[$file] = true;
                }
                continue;
            }

            $action = $route->getAction('controller');
            if (!is_string($action)) {
                continue;
            }
            $class = explode('@', $action)[0];
            if (class_exists($class)) {
                $this->addEntryPoint('controller', $class, ['kind' => 'controller']);
            }
        }
    }

    /**
     * Registers an entry point class, tagged with what runs it. A class already in the map (a
     * singleton middleware) gets the tag on its own definition, so it is still audited as persistent.
     */
    private function addEntryPoint(string $kind, string $class, array $parameters): void
    {
        $tag = ['name' => self::ENTRYPOINT_TAG, 'parameters' => $parameters];
        $id = $this->entrypointIds[$class] ?? null;
        if ($id === null) {
            foreach ($this->definitions as $definitionId => $definition) {
                if ($definition['class'] === $class) {
                    $id = $definitionId;
                    break;
                }
            }
        }
        if ($id === null) {
            $id = $kind . '.' . $class;
            $this->addDefinition($id, $class, false);
            if (!isset($this->definitions[$id])) {
                return;
            }
        }
        $this->entrypointIds[$class] = $id;
        if (!in_array($tag, $this->definitions[$id]['tags'], true)) {
            $this->definitions[$id]['tags'][] = $tag;
        }
    }

    /**
     * Middlewares run for every request: the global ones, and those of each route (its groups and
     * aliases resolved by the router). handle() runs before the response, terminate() after it.
     * The middlewares a controller declares itself are left out: reading them builds the controller.
     */
    private function addMiddlewares(): void
    {
        $names = [];
        $kernel = 'Illuminate\\Contracts\\Http\\Kernel';
        if ($this->app->bound($kernel)) {
            try {
                $http = $this->app->make($kernel);
                if (method_exists($http, 'getGlobalMiddleware')) {
                    $names = array_merge($names, $http->getGlobalMiddleware());
                }
            } catch (\Throwable $e) {
                $this->warnings[] = sprintf('Could not read the global middlewares: %s', $e->getMessage());
            }
        }

        if ($this->app->bound('router')) {
            $router = $this->app['router'];
            foreach ($router->getRoutes() as $route) {
                if (!method_exists($router, 'resolveMiddleware') || !method_exists($route, 'middleware')) {
                    break;
                }
                try {
                    $excluded = method_exists($route, 'excludedMiddleware') ? $route->excludedMiddleware() : [];
                    $names = array_merge($names, $router->resolveMiddleware($route->middleware(), $excluded));
                } catch (\Throwable $e) {
                    $this->warnings[] = sprintf('Could not resolve the middlewares of route %s: %s', $route->uri(), $e->getMessage());
                }
            }
        }

        foreach ($names as $name) {
            if (!is_string($name)) {
                continue;
            }
            // 'throttle:60,1' resolves to 'Illuminate\Routing\Middleware\ThrottleRequests:60,1'
            $class = explode(':', $name, 2)[0];
            if (class_exists($class)) {
                $this->addEntryPoint('middleware', $class, ['kind' => 'middleware']);
            }
        }
    }

    /**
     * Event listeners registered on the dispatcher, discovered ones included: the method Laravel
     * calls for each event, and whether the listener is queued (it then runs in a queue worker).
     */
    private function addListeners(): void
    {
        if (!$this->app->bound('events')) {
            return;
        }
        $events = $this->app['events'];
        if (!method_exists($events, 'getRawListeners')) {
            return;
        }

        foreach ($events->getRawListeners() as $event => $listeners) {
            foreach ((array) $listeners as $listener) {
                [$class, $method] = $this->listenerCallable($listener);
                if ($class === null || !class_exists($class)) {
                    continue;
                }
                $this->addEntryPoint('listener', $class, [
                    'kind' => 'listener',
                    'event' => (string) $event,
                    'method' => $method,
                    'queued' => is_a($class, self::SHOULD_QUEUE, true),
                ]);
            }
        }
    }

    /**
     * Returns the class and method of a listener like Dispatcher::createClassCallable() does:
     * 'Class@method', [Class, method], or a class whose handle() (or else __invoke()) is called.
     * A closure has no class: [null, null].
     *
     * @return array{0: ?string, 1: ?string}
     */
    private function listenerCallable(mixed $listener): array
    {
        if (is_array($listener) && isset($listener[0], $listener[1]) && is_string($listener[1])) {
            $class = is_object($listener[0]) ? get_class($listener[0]) : $listener[0];

            return is_string($class) ? [$class, $listener[1]] : [null, null];
        }
        if (is_object($listener) && !$listener instanceof Closure) {
            return [get_class($listener), '__invoke'];
        }
        if (!is_string($listener)) {
            return [null, null];
        }

        [$class, $method] = array_pad(explode('@', $listener, 2), 2, null);
        if ($method === null || $method === '') {
            $method = class_exists($class) && !method_exists($class, 'handle') ? '__invoke' : 'handle';
        }

        return [$class, $method];
    }

    /**
     * Queued jobs run in a queue worker: handle() (or __invoke()) of the ShouldQueue classes of
     * the application. They are not in the container, so app/ is scanned for them. Queued
     * listeners are already tagged as listeners.
     */
    private function addJobs(): void
    {
        if (!interface_exists(self::SHOULD_QUEUE)) {
            return;
        }

        foreach ($this->appClasses() as $class) {
            if (isset($this->entrypointIds[$class])) {
                continue;
            }
            try {
                if (!class_exists($class)) {
                    continue;
                }
                $reflection = new \ReflectionClass($class);
            } catch (\Throwable) {
                continue;
            }
            if ($reflection->isAbstract() || !$reflection->implementsInterface(self::SHOULD_QUEUE)) {
                continue;
            }
            // A mailable or a notification is queued too, but has no handle(): the framework job sending it is the entry point
            $method = $reflection->hasMethod('handle') ? 'handle' : ($reflection->hasMethod('__invoke') ? '__invoke' : null);
            if ($method !== null) {
                $this->addEntryPoint('job', $class, ['kind' => 'job', 'method' => $method]);
            }
        }
    }

    /**
     * Maps the facades to the service they stand for: those registered as global aliases (Laravel's
     * and the packages'), the ones of Illuminate\Support\Facades, and those of app/. A service
     * whose class no binding told yet is added to $services.
     */
    private function addFacades(): void
    {
        if (!class_exists(self::FACADE)) {
            return;
        }

        $names = [];
        $loader = 'Illuminate\\Foundation\\AliasLoader';
        if (class_exists($loader)) {
            $names = $loader::getInstance()->getAliases();
        }
        $file = (new \ReflectionClass(self::FACADE))->getFileName();
        foreach ($file === false ? [] : (glob(dirname($file) . '/*.php') ?: []) as $path) {
            $names[] = 'Illuminate\\Support\\Facades\\' . basename($path, '.php');
        }

        foreach (array_merge($names, $this->appClasses()) as $alias => $class) {
            try {
                if (!is_string($class) || !class_exists($class) || !is_subclass_of($class, self::FACADE)) {
                    continue;
                }
                $class = (new \ReflectionClass($class))->getName();
                $id = $this->facades[$class] ?? $this->facadeService($class);
            } catch (\Throwable) {
                // An abstract facade, or one whose accessor needs a request
                continue;
            }
            if ($id === null) {
                continue;
            }
            $this->facades[$class] = $id;
            if (is_string($alias)) {
                $this->facades[$alias] = $id;
            }
        }
    }

    /** Returns the id of the service behind a facade, or null when nothing tells its class. */
    private function facadeService(string $facade): ?string
    {
        $accessor = (fn () => $facade::getFacadeAccessor())->bindTo(null, $facade)();
        if (is_object($accessor)) {
            $id = 'facade.' . $facade;
            $this->services[$id] = get_class($accessor);
        } else {
            $id = $this->app->getAlias($accessor);
            $this->addService($id, true);
        }

        return $this->knowsService($id) ? $id : null;
    }

    private function knowsService(string $id): bool
    {
        return isset($this->definitions[$id]) || isset($this->services[$id]);
    }

    /**
     * Adds the default driver of the managers.
     *
     * @return array<string, string> Id of the driver each manager forwards to
     */
    private function addForwards(): array
    {
        $forwards = [];
        foreach (self::FORWARDS as $manager => $driver) {
            if (!$this->knowsService($manager)) {
                continue;
            }
            // Without a warning: the application may not configure every driver
            $this->addService($driver, false);
            if ($this->knowsService($driver)) {
                $forwards[$manager] = $driver;
            }
        }

        return $forwards;
    }

    /** Finds the class of a service the definitions do not hold. */
    private function addService(string $id, bool $warn): void
    {
        if ($this->knowsService($id)) {
            return;
        }
        if (!$this->app->bound($id)) {
            if (class_exists($id)) {
                $this->services[$id] = $id;
            }

            return;
        }

        $warnings = $this->warnings;
        $class = $this->concreteClass($id, $this->app->getBindings()[$id]['concrete'] ?? null) ?? $this->resolvedClass($id);
        if (!$warn) {
            $this->warnings = $warnings;
        }
        if ($class !== null && !str_contains($class, '@anonymous')) {
            $this->services[$id] = $class;
        }
    }

    /**
     * Returns the first class of each file of app/, without loading it.
     *
     * @return list<string>
     */
    private function appClasses(): array
    {
        if ($this->appClasses !== null) {
            return $this->appClasses;
        }

        $this->appClasses = [];
        $path = method_exists($this->app, 'path') ? $this->app->path() : null;
        if (!is_string($path) || !is_dir($path)) {
            return $this->appClasses;
        }
        $files = new \RecursiveIteratorIterator(new \RecursiveDirectoryIterator($path, \FilesystemIterator::SKIP_DOTS));
        foreach ($files as $file) {
            if (!$file->isFile() || $file->getExtension() !== 'php') {
                continue;
            }
            $class = $this->declaredClass($file->getPathname());
            if ($class !== null) {
                $this->appClasses[] = $class;
            }
        }

        return $this->appClasses;
    }

    /** Returns the first class a PHP file declares, read from its tokens without loading it. */
    private function declaredClass(string $file): ?string
    {
        $code = @file_get_contents($file);
        if ($code === false) {
            return null;
        }

        $namespace = '';
        try {
            $tokens = \PhpToken::tokenize($code);
        } catch (\Throwable) {
            // A file that does not even lex declares no job igor can audit
            return null;
        }
        $count = count($tokens);
        for ($i = 0; $i < $count; $i++) {
            $token = $tokens[$i];
            if ($token->is(T_NAMESPACE)) {
                $namespace = '';
                for ($i++; $i < $count && !$tokens[$i]->is([';', '{']); $i++) {
                    if ($tokens[$i]->is([T_STRING, T_NAME_QUALIFIED])) {
                        $namespace .= $tokens[$i]->text;
                    }
                }
                continue;
            }
            if (!$token->is(T_CLASS)) {
                continue;
            }
            // Skip Foo::class and new class (...) {}
            $previous = $i - 1;
            while ($previous >= 0 && $tokens[$previous]->isIgnorable()) {
                $previous--;
            }
            if ($previous >= 0 && $tokens[$previous]->is([T_DOUBLE_COLON, T_NEW])) {
                continue;
            }
            for ($next = $i + 1; $next < $count && $tokens[$next]->isIgnorable(); $next++) {
            }
            if ($next < $count && $tokens[$next]->is(T_STRING)) {
                return ltrim($namespace . '\\' . $tokens[$next]->text, '\\');
            }
        }

        return null;
    }

    /** Lists the services a class receives in its constructor, registering the ones it retains. */
    private function dependencies(string $class, int $depth): array
    {
        if ($depth >= self::MAX_DEPTH || $this->isFrameworkClass($class) || !class_exists($class)) {
            return [];
        }

        $constructor = (new \ReflectionClass($class))->getConstructor();
        if ($constructor === null) {
            return [];
        }

        $deps = [];
        foreach ($constructor->getParameters() as $parameter) {
            $type = $parameter->getType();
            if ($type instanceof \ReflectionNamedType && !$type->isBuiltin()) {
                $deps[] = ['type' => 'service', 'id' => $this->retainedDependency($type->getName(), $depth)];
            }
        }

        return $deps;
    }

    /** Returns the id of a dependency a persistent service retains, registering it as persistent if needed. */
    private function retainedDependency(string $type, int $depth): string
    {
        $abstract = $this->app->getAlias($type);
        if (isset($this->definitions[$abstract]) && $this->definitions[$abstract]['shared']) {
            return $abstract;
        }

        // Even a per-request binding is kept for the whole worker life by the service that received it
        $id = 'retained.' . $type;
        if (!isset($this->definitions[$id])) {
            $binding = $this->app->getBindings()[$abstract] ?? null;
            $class = $binding !== null
                ? ($this->concreteClass($abstract, $binding['concrete'] ?? null) ?? $this->resolvedClass($abstract))
                : (class_exists($type) ? $type : null);
            $this->addDefinition($id, $class, true);
            if (isset($this->definitions[$id])) {
                $this->definitions[$id]['arguments'] = $this->dependencies($this->definitions[$id]['class'], $depth + 1);
            }
        }

        return $id;
    }

    /**
     * A persistent service is resettable when an Octane listener resets it between requests: it has
     * a reset() method and the code of a listener of a request event references its class. Nothing
     * in Laravel calls Symfony's ResetInterface, so implementing it is not enough.
     */
    private function isResettable(string $class): bool
    {
        if (!method_exists($class, 'reset')) {
            return false;
        }

        foreach ($this->listenerSources() as $source) {
            if (str_contains($source, $class)) {
                return true;
            }
        }

        return false;
    }

    /** @return array<string, string> */
    private function listenerSources(): array
    {
        if ($this->listenerSources !== null) {
            return $this->listenerSources;
        }

        $this->listenerSources = [];
        foreach ($this->config('octane.listeners', []) as $event => $listeners) {
            if (!in_array(ltrim((string) $event, '\\'), self::REQUEST_EVENTS, true)) {
                continue;
            }
            foreach ((array) $listeners as $listener) {
                if (!is_string($listener) || $this->isFrameworkClass($listener) || !class_exists($listener)) {
                    continue;
                }
                $file = (new \ReflectionClass($listener))->getFileName();
                if ($file !== false && is_readable($file)) {
                    $this->listenerSources[$listener] = (string) file_get_contents($file);
                }
            }
        }

        return $this->listenerSources;
    }

    private function isFrameworkClass(string $class): bool
    {
        foreach (self::FRAMEWORK_NAMESPACES as $namespace) {
            if (str_starts_with(ltrim($class, '\\'), $namespace)) {
                return true;
            }
        }

        return false;
    }

    private function config(string $key, array $default): array
    {
        $value = $this->app['config']->get($key, $default);

        return is_array($value) ? $value : $default;
    }
}
