# igor-php rules: what each finding means and how to fix it

Match a finding on its `rule_id` (the section title; `igor-php rule <rule_id>` prints the same
section), or on its `message` with versions of igor that have no `rule_id`. Each rule gives why it leaks in worker mode, the fix, and when
the finding is a false positive. Framework details: `symfony.md`, `laravel-octane.md`.

## StateMutation

**Messages**: `Mutation of state '<prop>' in <Class>::<method>()`,
`Mutation of static state '<Class>::$<prop>' in ...`, `Mutation of global variable '<var>' in ...`,
with `category: cache` when the write is a keyed memoization (`$this->cache[$key] = ...`, `??=`, or guarded by `isset()`, `array_key_exists()` or `?? null` compared with `null`, including nested `$this->prop[$key][] = ...`; see `cache_key`).

**Why**: a shared service writes one of its properties (or a static) while serving a request. The
value stays for the next requests. A write through a destructuring (`[$this->a, $this->b] = $row`,
`list(...)`, keyed and nested forms) or a `foreach` target (`foreach ($rows as $this->current)`)
counts the same as a plain assignment. A write to the global scope, through `$GLOBALS['x']` or a
variable declared `global $x;`, persists too: the worker script keeps its global variables.

An object a property holds is not the property. Changing it through a local reports nothing on the property: `foreach ($this->items as $item)` or a destructuring by value (`[$item] = $this->items`, `list()`, keyed and nested forms), then `$item->active = false` or `$item->setActive(false)`. The method still counts as changing state, so the callers of the method keep their `DetectSingletonMutation` error.

A destructuring that writes a property or an entry counts as the plain assignment does: `[$item->active, $item->label] = $row` through such a local is a change of the method, and `[$person->first, $person->last] = explode(' ', $name, 2)` is a change to the `$person` parameter.

A property written without being assigned counts too, and the finding sits on the property: one passed where a built-in takes a reference (`sort($this->items)`, `array_push()`, `array_pop()`, the `$matches` of `preg_match()`), one a `foreach` iterates by reference (`foreach ($this->lines as &$line)`), one that loses an entry (`unset($this->handlers[$name])`).

A local bound by reference is another name of what it is bound to: `$first = &$this->rows[0]`, or a destructuring by reference (`[&$first] = $this->rows`, `list()`, keyed and nested forms). Bound to an entry of a global variable, a write to the local is reported as `Mutation of global variable`. Bound to a property or a static property, nothing is reported in the class: the callers of the method keep their `DetectSingletonMutation` error.

In a `finally` block, an `array_pop()`, an `array_shift()` or the `unset()` of an entry is left alone only when it pairs with one addition of the same method that is sure to have run: `$this->stack[] = $item` before the `try`, or as the first statement of the `try` block when it calls nothing. Any other is reported.

**Fix**, from best to acceptable:
1. Make the value local: return it, or pass it as a method argument instead of storing it.
2. Read request data when needed (current request, security token, locale) instead of storing it.
3. Per-request state on purpose: reset it between requests (Symfony `ResetInterface` +
   `kernel.reset`; Laravel `scoped()` under Octane, or a `reset()` called from an Octane listener).
4. Cache (`category: cache`): keep it only if the key space is bounded and does not depend on the
   user (formats, class names, config keys). Otherwise bound it (LRU, max size) or move it to a
   real cache (PSR-6/PSR-16, APCu, Redis) and reset it.
5. Statics and globals: replace them with a property of a shared service that is reset, or a real cache.

**False positive**: the value is computed once from configuration (lazy init at boot), the class
is not shared (a DTO or entity scanned without the container map), or the write is cleaned up in
`finally`. A `\WeakMap` entry keyed by an object that ends with the request is safe too: igor skips
requests, responses, kernel events, forms, mounted Twig components and Twig nodes, whose class it also
reads in `@var \WeakMap<Request, ...>`, check the other keys by hand (a service or an enum case never
ends). An empty value (`null`, `[]`, `''`) written in a `ResponseEvent`, `FinishRequestEvent`
or `TerminateEvent` listener is already not reported: it is the end-of-request clear.
The writes that fill a property that listener empties on every main-request path are WARNINGs
(`emptied at the end of each request by onKernelResponse()`): a real leak only where the code runs
outside HTTP (Messenger, console). Use `#[WorkerSafe(reason: ...)]` on the property.

## DetectSingletonMutation

**Messages**: `Mutation detected on an injected dependency ($this-><dep>)`,
`Mutation detected on a local reference to a shared service ($<var>)`.

**Why**: a call such as `set*`, `add*`, `push*`, `register*`, `enable*`, `disable*`, `clear*`,
`remove*` on a shared dependency changes it for every request. Typical: `$em->getFilters()->disable('softdeleteable')`, `$translator->setLocale()`, `$client->setDefaultHeader()`.

**Fix**: restore the previous state in `finally`
(`$filters->disable('x'); try { ... } finally { $filters->enable('x'); }`; a setter called again in
`finally` with the value saved before is not reported), use an API that takes
the value per call (`$translator->trans($id, [], null, $locale)`), or build a dedicated instance
(clone, factory) for this request.

**Severity**: the method name is only a first guess. Igor reads the called method and the methods it calls in turn, on the class the container injects into the caller (an interface is read through the service behind it). Without a container map, or when the container has no service for that type, igor reads every audited class of the declared type and keeps the worst answer.

Igor reports nothing when the method changes nothing that outlives the request (it only writes to the database, the session or the current request), or when its writes are already reported, or left alone on purpose, in the class that makes them. Marking the called method `#[WorkerSafe]` silences its callers too, except for what it does to an object the caller keeps and hands over. Fix the `StateMutation` of the dependency, not its callers. A baseline entry, `@igor-ignore` or `#[WorkerSafe]` on that write silences its callers too.

An ERROR means igor read the method and found a change that nothing else reports. It also means igor could not name a method to read (untyped property, receiver returned by a getter, local reference).

A property the method binds to a local by reference is such a change: `$first = &$this->rows[0]` or `[&$first] = $this->rows`. The binding alone counts, whether or not the method then writes `$first`.

A WARNING means igor could not read the method and goes by its name. That happens when the class is not audited (vendor code, or another file when igor audits a single file) and the container does not name it or reading it did not clear the call, when an interface or an abstract class has no audited implementation, when the method comes from an unaudited trait or parent, or when a subclass igor could not read may override it. The advice names the method: read it yourself.

**False positive**: the dependency is reset between requests. Igor already ignores dependencies it knows are resettable (Symfony `kernel.reset`), but without the container map it cannot know.

For a WARNING, the method may keep nothing in the object (it only writes to a database, a cache or an API). In that case, add the finding to the baseline. Calls on objects of a safe namespace that only touch per-request, query or UnitOfWork state (`$this->getEntityManager()->persist()`, an injected Doctrine `Connection`, the session or the current request reached from the `RequestStack`) never count, nor do calls on a `DateTimeImmutable` in the method igor reads; persistent mutations on shared framework singletons (Doctrine `FilterCollection`, `EventManager` and `Configuration`, `Twig\Environment`, `EventDispatcher`, `RequestContext`) stay errors unless restored in `finally`.

## DetectClosureStateLeak

**Message**: `Potential Memory Leak: Injection of a closure capturing local state into a shared service.`

**Why**: `$dispatcher->addListener('x', function () use ($data) {...})` registers one more closure
on every request. The list grows forever and each closure keeps its captured data alive.

**Fix**: register the listener once (event subscriber, `boot()`), and pass the data through the
event or a request attribute. If a per-request callback is needed, remove it in `finally`.

**Severity**: igor reads the method the closure is passed to (vendor code included, an interface
resolved to its service through the container map). It reports an ERROR when that method stores
the closure, and nothing when it only calls it (`wrapInTransaction()`, `CacheInterface::get()`,
Sentry's `Hub::withScope()`). A closure given to a constructor in the call's arguments
(`new ArrayModifier($source, [$closure])`) is judged in that constructor first: one that only calls
it drops the finding, one that stores it in the new object leaves the decision to what the call
does with that object.
A WARNING means igor could not decide, and the method's name does not say it registers a
callback: read the method yourself. Its message says which case it is:
- "could not read": igor had no body to read (interface without a container map, a class it
  cannot locate, an untyped property);
- "could not prove": igor read the method, but could not follow the closure to the end (a subclass
  may override it, an abstract class, a named argument, or the closure, or an object holding it,
  goes on to code igor does not follow);
- "found no declaration": the class igor resolved, its traits and parents do not declare the
  method, so the object may be a subclass that declares it (foundry's `Factory::afterInstantiate()`
  is declared on `ObjectFactory`), or the call goes through `__call()`.

**False positive**: a WARNING on a method that calls the closure and returns. Type the property
with the concrete class so igor can read the method. When the method is the project's own and igor
cannot follow it to the end (a call on a returned object), mark it `#[WorkerSafe]` once, with a
reason: igor then drops the finding at every call site, but still reports a closure the method, or
a method it calls, provably stores. Otherwise add it to the baseline.

## StaleDependency

**Messages**: `Property '<prop>' of <Class> keeps the HTTP request (...)`,
`... keeps the HTTP session (...)`, `... keeps the security token (...)`,
`... keeps the authenticated user (...)`, `... keeps the application container (...)`,
`... keeps the configuration repository (...)`,
`Property '<prop>' of <Class> keeps a value from the HTTP request|the HTTP session|the security token|the authenticated user (...) across requests.`

**Why**: a persistent service outlives a single request. Keeping a per-request object in a typed
property or promoted parameter (`Request`, `SessionInterface`, `TokenInterface`, `UserInterface`,
Laravel `Session` or `Authenticatable`, or Octane's cloned `Container` / `Config\Repository`)
freezes the first request's instance on the singleton. Likewise, reading per-request state inside
`__construct()` — via `RequestStack::getCurrentRequest()` / `getMainRequest()` /
`getParentRequest()` / `getSession()`, `Security::getUser()` / `getToken()`,
`TokenStorageInterface::getToken()`, or Laravel's `request()`, `session()`, `auth()->user()`,
`auth()->id()` or the `Auth` facade — captures either `null` (when instantiated at worker boot) or the first request's
value for every subsequent request.

**Fix**:
- **Symfony**: inject and store `RequestStack`, `Security`, or `TokenStorageInterface` itself, and
  call `getCurrentRequest()`, `getSession()`, `getUser()`, or `getToken()` inside the method that
  handles the request (or pass the value as a method argument).
- **Laravel**: call `request()`, `session()`, `auth()->user()`, `auth()->id()`, `app()`, or
  `config()` when the value is needed, pass the request/user to the method that uses it, or inject
  a closure (`fn () => request()`). With Octane, making the service `scoped()` also works, but only
  if no persistent singleton keeps it: see `laravel-octane.md`.

**False positive**: the class is transient (`shared: false` in Symfony, `bind()` in Laravel) and
scanned without the container map, or the value read at construction is intentionally fixed for the
worker's lifetime (`#[WorkerSafe(reason: ...)]` on the property or constructor). Non-promoted
per-request properties cleared in `reset()` on a resettable service (`ResetInterface` /
`kernel.reset`) and never written in `__construct()` are already exempted.

## IncompleteReset

**Message**: `Property '<prop>' of <Class> is mutated but not reset in reset().`
(or the method named by the `kernel.reset` tag, e.g. `onClear()`)

**Fix**: clear that property in that method too (to its initial value). If it is a bounded cache that
must survive, mark the property `#[WorkerSafe(reason: ...)]`. For a call on a dependency, igor first reads the
called method, and reports a `readonly` dependency as `DetectSingletonMutation`: that method cannot replace it.

## MissingResetTag (Symfony)

**Message**: `<Class> has reset()|clear() but its service is never reset between requests (missing kernel.reset tag).`

**Fix**: tag the service so `services_resetter` calls the method after each request:
`->tag('kernel.reset', ['method' => 'reset', 'on_invalid' => 'ignore'])` or, with autoconfigure,
implement `Symfony\Contracts\Service\ResetInterface`.

## UnsafeStateRestore

**Messages**: `Property '<prop>' is restored without finally: an exception thrown after line N leaves it set for the next requests.`,
`Property '<prop>' is restored in catch (\Exception): an \Error leaves it set for the next requests.`

**Fix**: move the restoration into `finally` (or catch `\Throwable`):
```php
$previous = $this->locale;
$this->locale = $locale;
try {
    return $this->render();
} finally {
    $this->locale = $previous;
}
```

## DoctrineFlushState (Symfony / Doctrine)

**Message**: `Property '<prop>' collected in onFlush() is only cleared in postFlush(), which Doctrine skips when the commit fails: ...`

**Fix**: clear the property at the start of the collecting event (`onFlush`, `preFlush`), or also
in `onClear`, or make the listener resettable (`ResetInterface` + `kernel.reset`).

## DoctrineEntityState (Symfony / Doctrine)

**Message**: `Property '<prop>' of <Class> keeps a Doctrine entity (<EntityClass>) across requests, which becomes detached after EntityManager::clear().`
when only the constructor sets the property, `Mutation of state '<prop>' in <Class>::<method>()` (the
`StateMutation` message, with this `rule_id`) on each write otherwise.

**Why**: `DoctrineBundle` calls `EntityManager::clear()` after every request in worker mode. Any
`#[ORM\Entity]` / `@ORM\Entity` instance retained in a shared service property (directly, via
constructor promotion, or inside a `@var` typed array/collection) becomes detached on the next
request: lazy-loaded associations fail on uninitialized proxies, and associating the cached entity
with a newly persisted entity triggers `ORMInvalidArgumentException: A new entity was found through
the relationship...`.

**Fix**: store the scalar entity identifier (`int`, `string`, `Uuid`) instead of the entity
instance, and call `$em->find()` or `$em->getReference()` per request when needed; or implement
`ResetInterface` (tagged `kernel.reset`) and clear the property in `reset()`.

**False positive**: an intentionally detached, read-only lookup object with no lazy proxies and
never passed back to Doctrine (`#[WorkerSafe(reason: ...)]` on the property).

## ProcessStateMutation

**Messages**: `Function '<fn>' modifies the global PHP process ...` (`date_default_timezone_set`,
`setlocale`, `ini_set`, `chdir`, `umask`, `mb_internal_encoding`, `gc_disable`, `set_error_handler`...),
`Function '<fn>' directly mutates SAPI HTTP ...` (`header`, `header_remove`, `http_response_code`,
`setcookie`, `setrawcookie`), `Function '<fn>' registers|unregisters|modifies ... stream ...`
(`stream_wrapper_register`, `stream_wrapper_unregister`, `stream_context_set_default`),
`Function 'libxml_use_internal_errors' modifies the global libxml error buffer.`,
`Function 'ob_start' opens an output buffer on the worker process.`,
`Method 'Locale::setDefault'|'Carbon::setTestNow'|'CarbonImmutable::setTestNow'|'Carbon::setLocale'|'CarbonImmutable::setLocale'|'Date::setTestNow'|'Date::setLocale'|'Clock::set' modifies ...`
(and `locale_set_default()`).

**Why**: the PHP process, its SAPI output headers/cookies/buffers, libxml error state, stream
wrappers, and global clocks/locales are shared by every request of the worker.

**Fix**: pass the value explicitly (`new \DateTimeZone(...)`, `mb_strlen($s, 'UTF-8')`, a locale
given to `NumberFormatter`/`IntlDateFormatter` or per-instance `->locale($locale)`, `ClockInterface`
instead of `Clock::set()`/`Carbon::setTestNow()`, `$response->headers->setCookie()` /
`$response->cookie()`, `stream_context_create()`, absolute paths, `chmod()`), set it once at boot
or in configuration (`php.ini`, FrankenPHP `php_ini`), or clean up / restore the previous value in
`finally`:
- `libxml_use_internal_errors`: `$prev = libxml_use_internal_errors(true); try { ... } finally { libxml_clear_errors(); libxml_use_internal_errors($prev); }` (exempted automatically; 0-arg getter `libxml_use_internal_errors()` is also safe);
- `ob_start`: close the buffer with `ob_end_clean()`, `ob_get_clean()`, `ob_end_flush()`, or `ob_get_flush()` inside `finally` so an exception cannot leave an open buffer on the worker (exempted automatically, as is a buffer closed in the same block after nothing but `echo` and builtin output functions);
- `Carbon::setTestNow`: reset with `Carbon::setTestNow()` or `Carbon::setTestNow(null)` in `finally` (exempted automatically);
- `restore_error_handler()` after `set_error_handler()`, and for `ini_set()` the value it returned (`$previous = ini_set('x', $v); try { ... } finally { if ($previous !== false) { ini_set('x', $previous); } }`).
Not `ini_restore()`: it goes back to the startup value, not to the value set before.

**False positive**: the call runs only at boot (kernel boot, service provider `register()`) with a
constant value.

## LocalStaticVariable

**Message**: `Usage of local static variable is dangerous in Worker mode.`

**Fix**: a property of the (reset) service, or a real cache. Acceptable only for a bounded
memoization independent of the request.

**False positive**: Igor already leaves alone a local `static` inside a closure the function returns
directly, a read-only constant lookup table (`static $map = ['a' => 1]; return $map[$k] ?? null;`),
and a lazy initialization built only from constants (`$parser ??= new Parser()`, `if (!$parser)` /
`if ($parser === null)`, or after `if ($parser) { return $parser; }`) whose class is readable and
declares no property, itself or through its traits and parents. An object that has properties stays
reported: check that nothing changes them and that its constructor reads neither the clock nor the
current user, then use the baseline.

## SuperglobalsUsage

**Messages**: `Usage of PHP Superglobal $_GET|$_POST|$_SERVER|$_COOKIE|$_FILES|$_SESSION|$_REQUEST is discouraged in Worker mode.`

**Fix**: the framework request (`Request $request` argument, `RequestStack::getCurrentRequest()`,
Laravel `request()`). Reading `$_ENV` is allowed; writing it is not.

Binding a local to `$_ENV` by reference is a write: `$env = &$_ENV`, or a destructuring by reference such as `['TENANT' => &$tenant] = $_ENV`.

## ExecutionTerminator

**Message**: `Usage of exit/die is forbidden in Worker mode.`

**Fix**: return a response or throw an exception (an `HttpException` / `abort()` in Laravel).
`exit` stops the worker, which then restarts with the cost of a full boot.

## MagicMethodDestruct

**Message**: `Usage of __destruct() magic method is dangerous in Worker mode.`

**Why**: a shared service is destroyed when the worker stops, not after each request: cleanup in
`__destruct()` (flush, close, unlock) never runs per request.

**Fix**: move the cleanup to a reset (`ResetInterface`, Octane listener), to `kernel.terminate`, or
to a `finally` in the method that opens the resource.

## TempFileLeak

**Messages**: `Temporary file created with 'tempnam' ... is not guaranteed to be deleted after the request.`,
`Temporary file written via '<fn>' ... under sys_get_temp_dir() is not guaranteed to be deleted after the request.`

**Why**: unlike `tmpfile()`, files created with `tempnam()` or written under `sys_get_temp_dir()`
(`file_put_contents()`, `fopen(..., 'w'|'a'|'x'|'c')`, `copy()`, `touch()`) are not automatically
removed when the request finishes. In a long-running FrankenPHP worker (especially inside a
container with a tmpfs or small overlay `/tmp`), uncleaned temporary files accumulate across
requests until disk space or inodes run out. An `unlink($path)` outside `finally` is skipped
whenever an exception escapes between creation and cleanup. Igor checks every way out of the method:
look for the branch, the `return` or the loop iteration that skips the cleanup. A fixed name, a
`rename()` out of the temporary directory, and a private method returning the path are not reported.

**Fix**:
1. Wrap the work in `try { ... } finally { if ($path && file_exists($path)) { @unlink($path); } }`
   (or `$this->filesystem->remove($path)` in Symfony, `File::delete($path)` in Laravel).
2. When streaming or returning a download response, return `(new BinaryFileResponse($path))->deleteFileAfterSend(true)`
   (`$this->file($path)->deleteFileAfterSend(true)` in Symfony controllers,
   `response()->download($path)->deleteFileAfterSend(true)` in Laravel).
3. When no filesystem path is required, use `tmpfile()` or `fopen('php://temp', 'r+')` instead.

**False positive**: the file is intentionally a shared on-disk cache with a bounded set of filenames,
its path is kept in a property that `reset()` deletes, or it is handed to another component or async job responsible for deleting it. Mark the
method `#[WorkerSafe(reason: ...)]` or add `// @igor-ignore`.
