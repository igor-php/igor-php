# 🧠 How it Works

## Deep Audit Mode (Symfony)
When a Symfony project is detected, Igor combines three layers of discovery to ensure maximum reliability:

1.  **Level 1: Container Services**: Igor audits the files of the shared services registered in the container, plus the parent classes and traits resolved by PHP Reflection. A parent class or trait that only non-shared services use (a Laravel controller, middleware, listener or queued job, a Livewire or Filament page component) is audited like them: only its static state is reported, since an instance is rebuilt for every request. It does **not** blindly scan the whole project directory, to avoid false positives on transient files; that recursive scan is only the fallback when no container can be loaded. Services that Symfony "inlines" for optimization are exported by the Igor Agent (Level 3) as `inlined.*` entries.
2.  **Level 2: Smart Filtering (Composer)**: Igor automatically parses your `composer.json`, `composer.lock`, and `installed.json` to identify all development packages (both direct in `require-dev` and transitive dependencies like `fakerphp/faker`). It automatically excludes any service originating from these packages to reduce noise and focus only on production-ready code.
3.  **Level 3: Igor Agent (Embedded Bundle)**: By enabling the optional PHP bundle, Igor works from your real container instead of guessing. The bundle hooks into the Symfony compilation process to export the exact map of all active shared services.

## 1. Smart Filtering
Igor inspects your Composer dependencies across `composer.json`, `composer.lock` (`packages-dev`), and `vendor/composer/installed.json` (`dev-package-names`). When it audits your Symfony container, it checks the physical path of each service. If a service is located inside a `vendor/` directory belonging to a direct or transitive dev package (like `phpunit/phpunit`, `symfony/maker-bundle`, or `fakerphp/faker`), Igor will automatically skip it. Packages required by production dependencies are never excluded.

## 2. Igor Agent (The PHP Bundle)
The `IgorPhpBundle` includes a `CompilerPass` that runs every time you clear your Symfony cache (`php bin/console cache:clear`).

> ⚠️ **Important**: You must run `php bin/console cache:clear` whenever you add or modify services in your Symfony project to ensure the Igor Agent map is up-to-date.

- **What it does**: It iterates through the `ContainerBuilder` (including inlined definitions) and extracts, for each service, its class, its `public`/`shared` flags, whether it is resettable (tagged `kernel.reset`: `services_resetter` only resets those, so a bundle service that implements `ResetInterface` without the tag is not resettable), the method that tag names, and its injected service dependencies, plus the container aliases (including private ones).
- **The Cache**: It writes this information into a small JSON file: `var/cache/<env>/igor_service_map.json`.
- **The Benefit**: The Go binary reads this file instead of executing the heavy `debug:container` command. This makes the audit launch near-instant, and the map reflects the compiled container, including services added by complex compiler passes or decorators.

### Example `igor_service_map.json`:
```json
{
    "definitions": {
        "app.mail_service": {
            "class": "App\\Service\\MailService",
            "public": true,
            "shared": true,
            "resettable": false,
            "arguments": [
                { "type": "service", "id": "logger" }
            ]
        },
        "logger": {
            "class": "Monolog\\Logger",
            "public": true,
            "shared": true,
            "resettable": true,
            "arguments": []
        }
    },
    "aliases": {
        "Psr\\Log\\LoggerInterface": "logger"
    }
}
```

## 3. Semantic Return-Type Tracking (Transient Analysis)
To prevent false positives on ephemeral objects (like OpenTelemetry Spans or Transient DTOs) returned by your shared services, Igor transitions from purely lexical checks (guessing based on method names) to **semantic type tracking**:

- **Method & Property Signature Parsing**: On the first lookup on a class, Igor locates its source file and parses its AST using Tree-Sitter to extract declared PHP return and property types (including `self`, `static`, or nullable types) and resolves relative namespaces. When a method or property has no native PHP type declaration (such as Doctrine ORM 2's `EntityRepository::$_em` or `EntityManagerInterface::createQuery()`), Igor falls back to `@return` / `@var` (and `@phpstan-*` / `@psalm-*`) PHPDoc annotations, stripping generic arguments (`EntityRepository<T>`) and collapsing nullable single types (`Cache|null`, `?Query`).
- **Fast O(1) In-Memory Cache**: This extraction runs only once per class. The signatures are stored in a double-keyed in-memory map to guarantee lightning-fast diagnostics with zero disk I/O overhead on subsequent calls.
- **Local Variable Type Propagation**: Igor tracks the types of local variables through assignment operations (e.g. `$span = $this->tracer->makeSpan();`).
- **Transient vs. Shared Evaluation**: Igor then checks if the resolved return type represents a shared singleton service registered in the Symfony container.
  - If the type is **NOT** a shared service (e.g., `Span`), Igor classifies it as a **transient/ephemeral object**.
  - Subsequent mutations on this variable (e.g., `$span->setAttribute('key', 'value')`) are considered **safe** and bypassed, which avoids false positives on request-scoped data.
  - If the return type is indeed a shared service (e.g., a shared `EntityManager`), mutations remain strictly protected.
  - An **interface or abstract class** counts as shared when the container aliases it to a shared service, or when a shared service implements or extends it: a registry declared to return `FactoryInterface` can hand out a shared factory. It is transient only when no shared service has that type (e.g., `AbstractUnicodeString`).

## 4. Reachability from Request Entry Points
Not every flagged mutator matters equally: a setter called once while the container boots is configuration, the same kind of setter called on every request leaks state into the next one. Igor ranks findings by whether a request reaches them:

- **Call-Graph Construction**: While auditing each file, Igor records a call-graph edge for every method call whose receiver resolves to a known class — including `$this->service->method()` chains, nullsafe calls (`$this->router?->getContext()`), calls on a returned object (`->getContext()->setParameter()`), and internal `$this->otherMethod()` self-calls.
- **Laravel Facades and Helpers**: On Laravel, Igor also finds the service behind a call that injects nothing: a facade (`View::share()`, a facade of `app/` or of a package, a global alias, a real-time `Facades\App\...` one), a helper (`view()->share()`, `cache('key')`, `auth()`, `event()`...), or the container (`app('view')`, `resolve(Board::class)`, `App::make(...)`), directly or through a local variable. `php artisan igor:dump` exports the id each facade names (`facades`) and, when no definition of the map tells it, the class the container gives for it (`services`), building the service when only its factory tells. A manager forwards what it does not declare to its default driver (`forwards`): `Cache::put()` reaches `Illuminate\Cache\Repository::put()`. An interface bound with `bind()` leads to the bound class. This only feeds the reachability walk: the rules do not see these types.
- **Entry Points**: On Symfony, the walk starts from the methods the framework calls while serving a request, read from the container by the `IgorPhpBundle` map: controllers (`controller.service_arguments`, every method), event listeners (`kernel.event_listener`, the method of their event) and subscribers (`kernel.event_subscriber`, the methods `getSubscribedEvents()` names), Messenger handlers (`messenger.message_handler`) and middlewares (`handle()`, in the `request` context since it also runs when a controller dispatches), security authenticators (the methods the firewall calls: `supports()`, `authenticate()`, `createToken()`, `onAuthentication*()`, `start()`) and voters (`security.voter`: `vote()`, `supports()`, `voteOnAttribute()`...), Twig runtimes (`twig.runtime`) and extensions (`twig.extension`): their public methods, but not `getFilters()`, `getFunctions()` and the other methods that only run when the environment is built, nor the ones that configure them (the constructor, `get*NodeVisitor()`, `EscaperRuntime::setEscaper()`...). Authenticators, voters and middlewares are recognized by the interface their class implements, which the bundle checks while the container compiles. Left out: listeners of console events (`console.*`), of the dev-only `debug.*` events and of `WorkerStartedEvent` / `WorkerStoppedEvent` (once per worker run, not per message), the services that never run during a request (console commands, data collectors, cache warmers, debug decorators), and the dev-only classes (profiler and its controllers, `Traceable*` wrappers, the asset dev server, Twig's `DumpExtension` and the Doctrine profiler's `DoctrineExtension`). A finding in code that never runs during a request is never promoted. On Laravel, `php artisan igor:dump` tags the classes the Octane worker runs (`igor.entrypoint`), and the walk starts from them: controllers (every method), middlewares (`handle()` and `terminate()`: the global ones and those of each route, its groups and aliases resolved by the router; the middlewares a controller declares itself are not read, since that builds the controller), event listeners registered on the dispatcher, discovered ones included (the method Laravel calls: `Class@method`, or `handle()` / `__invoke()`), and queued jobs (`handle()` or `__invoke()` of the `ShouldQueue` classes found in `app/`: they are not in the container, so the dump scans for them). Left out: the listeners of console events (`Illuminate\Console\Events\*`), of Artisan-only events (migrations, maintenance mode, `vendor:publish`) and of the once-per-worker `WorkerStarting` / `WorkerStopping` events. These classes are audited too, like controllers: only their static state persists. Without a framework map (`--no-agent`, a plain project, a Laravel application without any of these entry points), the walk starts from every method declared in your own project files, as before.
- **Walk**: Igor follows calls transitively (e.g. `LocaleListener::onKernelRequest()` → `setRouterContext()` → `RequestContext::setParameter()`), through interface aliases, inherited methods and decorators: an interface alias resolves to the outermost decorator, and a decorator's methods also reach the same methods of the service it decorates (`decorates` in the map), which its `$this->inner` calls. The bundle records that service's class (`decorates_class`) before Symfony inlines it into the decorator. The walk only goes through when the decorator forwards the call, and passes over the dev-only wrappers (`TraceableEventDispatcher`...) to the service they wrap, without what the wrapper does on its own.
- **Contexts**: each entry point runs in a context, `request` (controllers, kernel and security events, Laravel middlewares and listeners), `messenger` (Messenger handlers, and the listeners of the worker events such as `WorkerRunningEvent`) or `queue` (Laravel queued jobs and queued listeners, and the listeners of the queue worker events such as `JobProcessing`): a Messenger consumer or a Laravel queue worker is a long-running worker too, where state leaks from one message or job to the next. The request entry points are walked first, so a finding reached from several is reported in the `request` context.
- **Ranking — promote only**: A finding whose method is reached is tagged `[HIGH request]`, `[HIGH messenger]` or `[HIGH queue]` (`[HIGH]` without entry points), printed first within its file (request, then the workers), and names the entry point it was reached from (`reached_from` and `reached_context` in JSON and MCP). A finding the walk does not reach gets no tag and keeps its severity: reachability never hides or ranks down a finding, since the walk misses dynamic calls.

```text
📂 vendor/symfony/routing/RequestContext.php
  [VENDOR] [HIGH request] Mutation of state 'parameters' in RequestContext::setParameter()
  ↳ reached from Symfony\Component\HttpKernel\EventListener\LocaleListener::onKernelFinishRequest (kernel.finish_request)
```

> 💡 **Known limitation**: reachability matching works on exact `Class::Method` pairs. Igor conservatively follows direct and multi-level `extends` chains — a subclass that inherits, but doesn't override, a flagged parent method is linked through to the parent's finding, and an override correctly stops that promotion at the overriding class. It also follows interface aliases from the Symfony agent map or `--container-dump`, so a call through an interface type-hint is linked to the concrete implementation. It does **not** follow event dispatch, service locators, closures, traits or magic methods (`__call`, `__get`, etc.). On Laravel, the managers outside the framework, `Redis::` commands (building the connection would open it), macros and custom drivers are not followed through `__call`, a service resolved by a string no facade or typed binding tells the class of is unknown, a service only its untyped factory describes is not audited, so the walk stops at it, closure routes are not entry points, wildcard listeners and the middlewares a controller declares are not read, and only the queued jobs of `app/` are found. A Twig extension's callables count only when it is a service tagged `twig.extension`. A finding without `[HIGH]` means "not reached *with this analysis*", never dead code.

## 🔍 Understanding Deep Audit Filtering

When using the **Deep Audit** mode (Symfony), Igor might analyze fewer services than your total container count. Use the `--verbose` flag to see exactly why a service was skipped. Common reasons include:

- **🔄 Duplicate File**: Multiple Service IDs (aliases, locators, etc.) pointing to the same PHP file. Igor only audits each unique file once.
- **♻️ Non-shared (Prototype)**: Services marked as `shared: false` are recreated on every request and don't persist state between workers. They are safe by design.
- **λ Closures / Synthetic**: Services that don't map to a physical PHP class (like Closures or synthetic services) cannot be statically analyzed.
- **🛡️ Safe Namespace**: The class belongs to a namespace defined in `safe_namespaces` (like `Symfony\`, `Doctrine\`, `Twig\`, or `ApiPlatform\`).

> 💡 **Pro Tip**: Igor audits the classes the container keeps as services, with their parent classes and traits. Entities, DTOs and other data classes are not audited when Symfony does not register them as services: excluded from the `resource`, removed as unused, or only typed as a controller argument (Symfony then registers an `.errored.` placeholder, which no object is built from; Igor ignores these placeholders even in a service map written by an older bundle). If one appears in the audit anyway, run `igor-php . --verbose` to see under which service id it was collected, and exclude its directory from autowiring:
>
> ```yaml
> # config/services.yaml
> services:
>     App\:
>         resource: '../src/'
>         exclude:
>             - '../src/Entity/'
>             - '../src/Dto/'
>             - '../src/Kernel.php'
> ```

### 🗂️ Grouped findings: keyed caches and incomplete resets

The CLI output lists two kinds of findings apart from the others. Nothing is removed: they keep their severity, count in the summary and exit code, and still get one GitHub annotation each.

```
  [VENDOR] ⚠️  Twig\Environment (resettable) — 2 properties mutated but not reset in reset():
      globals (addGlobal, line 12), loadedTemplates (load, line 40)
  [VENDOR] 🗄️  Cache  Symfony\Component\Serializer\Serializer::$normalizerCache  key: [$format][$type]
```

- **Incomplete reset**: the "mutated but not reset in reset()" findings of a resettable class are grouped in one block per class, with the method that mutates each property.
- **Keyed cache**: a write to `$this->prop[$key]` or `self::$prop[$key]` (including nested array population `$this->prop[$key][] = ...`) whose property is named after a cache (`cache`, `memo`), that memoizes a computed value with `??=`, or that the method only does when the entry is missing (an `isset()`, `array_key_exists()` or `($this->prop[$key] ?? null) !== null` check that returns the entry), is shown with its key. Such caches are usually bounded (keyed by class, format or route), but a key derived from the request (URI, user, query) makes them grow with every request: the key is there to tell them apart.
- The JSON and LLM exports carry the same information in `category` (`cache`, `not-reset`), `property` and `cache_key`.

### 📥 Folded findings: code that never runs during a request

Some services are audited but never run while the worker serves a request. In the CLI output, their findings are folded into one line instead of being listed:

```
ℹ️  71 findings in code that does not run during a request (console, kernel boot, routing loader) — use --show-all to list them
```

| Reason | What is folded |
|---|---|
| `console` | Services tagged `console.command`, and those Symfony inlined into them |
| `profiler` | Services tagged `data_collector` |
| `cache warmer` / `cache clearer` | Services tagged `kernel.cache_warmer` / `kernel.cache_clearer`, and those Symfony inlined into them |
| `routing loader` / `translation loader` | Services tagged `routing.loader` / `translation.loader` |
| `debug` | Decorators (`container.decorator`) whose id starts with `debug.` or whose class starts with `Traceable` |
| `kernel boot` | The Symfony `Kernel` (and `MicroKernelTrait`) methods that build or load the container. `boot()` (which resets the services between requests), `handle()`, `reboot()` and `shutdown()` run in the worker and stay reported. |

- Services are classified by their container tags (exported by `IgorPhpBundle`), not by path. A private service Symfony inlined into the only service using it runs when that one does. What the Messenger commands own is never folded: `messenger:consume` is a long-running worker. A class that also backs a service running during a request is never folded.
- Folded findings do not count in the summary or the exit code. **`--show-all`** lists them, marked `[OUT OF REQUEST: <reason>]`, and counts them again.
- The JSON and LLM exports always contain every finding, with an `out_of_request` field naming the reason. `--generate-baseline` omits folded out-of-request findings by default unless `--show-all` is passed.
- Dev-mode workers still run the profiler and the debug decorators: use `--show-all` when you audit a worker that serves the dev environment.
