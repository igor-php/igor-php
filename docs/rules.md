# 🔍 What Igor Tracks

During its static analysis of shared/singleton services, Igor recursively scans the AST to detect and flag several dangerous patterns that can lead to memory leaks or state pollution across requests:
| Rule | Identifier | Impact |
| :--- | :--- | :--- |
| [Dependency Mutation](#dependency-mutation-detectsingletonmutation) | `DetectSingletonMutation` | 🔴 Critical, 🟡 Warning when unread |
| [Closure State Leak](#closure-state-leak-detectclosurestateleak) | `DetectClosureStateLeak` | 🔴 Critical, 🟡 Warning when unread |
| [State Mutation](#state-mutation-statemutation) | `StateMutation` | 🔴 Critical |
| [Stale Request Dependency](#stale-request-dependency-staledependency) | `StaleDependency` | 🔴 Critical |
| [Reset Interface](#reset-interface-incompletereset) | `IncompleteReset` | 🟡 Warning |
| [Missing Reset Tag](#missing-reset-tag-missingresettag) | `MissingResetTag` | 🔴 Critical |
| [Unsafe State Restore](#unsafe-state-restore-unsafestaterestore) | `UnsafeStateRestore` | 🔴 Critical |
| [Doctrine Flush State](#doctrine-flush-state-doctrineflushstate) | `DoctrineFlushState` | 🔴 Critical |
| [Doctrine Entity State](#doctrine-entity-state-doctrineentitystate) | `DoctrineEntityState` | 🔴 Critical |
| [Process State Mutation](#process-state-mutation-processstatemutation) | `ProcessStateMutation` | 🟡 Warning |
| [Local Static Variable](#local-static-variable-localstaticvariable) | `LocalStaticVariable` | 🔴 Critical |
| [PHP Superglobals](#php-superglobals-superglobalsusage) | `SuperglobalsUsage` | 🟡 Warning |
| [Process Termination](#process-termination-executionterminator) | `ExecutionTerminator` | 🔴 Critical |
| [Shared Service Lifecycle](#shared-service-lifecycle-magicmethoddestruct) | `MagicMethodDestruct` | 🔴 Critical |
| [Temporary File Leak](#temporary-file-leak-tempfileleak) | `TempFileLeak` | 🟡 Warning |

Igor also recognizes [patterns that are safe](#patterns-igor-knows-are-safe) and does not report them.

## Rules

### Dependency Mutation (`DetectSingletonMutation`)

**Impact:** 🔴 Critical, 🟡 Warning when unread

Calling mutation methods (starting with `set`, `add`, `push`, `register`, `append`, `disable`, `enable`, `clear`, `remove`) on injected properties, chained method calls, or local references of shared services (with smart alias tracking).

```php
$this->googleTagManager->addPush($data);
$entityManager->getFilters()->disable('softdeleteable');
```

The method name is only a first guess. Igor reads the called method and the methods it calls in turn, and keeps the error only for a change that nothing else reports.

Igor reads the method on the class the container injects into the caller (including methods declared on audited traits, with `insteadof` and `as` aliases), so a property typed with an interface is read through the service behind it. Without a container map, or when the container has no service for that type, igor reads every audited class of the declared type (the class itself, its subclasses, the implementations of an interface) and keeps the worst answer.

| What the method does | Finding |
| :--- | :--- |
| Changes nothing that outlives the request: a `setRating()` that only writes to the database, a `setTheme()` that writes to the session | Dropped |
| Writes state that igor already reports where it is written (a `StateMutation` in the dependency), or deliberately leaves alone there (`#[WorkerSafe]`, `@igor-ignore`, a lazy initialization, a value the method puts back in `finally`, a property of a resettable service) | Dropped: each write is reported once, in the class that makes it |
| Is marked `#[WorkerSafe]` (or its class is) | Dropped, whatever it does to its own object. Changing an object the caller handed over from its own state still counts |
| Makes a change that nothing reports where it happens, or changes an object the caller handed over from its own state | 🔴 Error |
| Cannot be read | 🟡 Warning |

With `ignore_vendors`, or when a single file is audited, igor still reads the method when the container names the injected class: a repository inheriting an `add()` from a bundle that only writes to the database is dropped. Nothing is reported on the classes read that way, and a change found there keeps the warning.

Igor checks each write on its own: a finding that sits next to it for something else (another property, another statement on the same line) does not cover it. Removing a whole property with `unset($this->items)` is covered when the writes to that property are reported. Removing one entry (`unset($this->items[$key])`) is a write of its own, reported as a `StateMutation` in the class that makes it.

A local bound to a property by reference is a change that nothing reports where it happens. That covers `$first = &$this->rows[0]` and a destructuring by reference: `[&$first] = $this->rows`, `list()`, keyed and nested forms, on a static property too. The binding alone counts: whatever is written to `$first` afterwards is written to the property. A call to that method from another service stays an error.

A method cannot be read when its class is not audited: a vendor class outside the safe namespaces, an excluded file, or the other files of the project when igor [audits a single file](usage.md). The same goes for an interface or an abstract class with no audited implementation, for a method that comes from an unaudited trait or parent, and for a caller that receives several services of the same type.

A subclass that overrides the method is read like any other class. The warning only remains when igor cannot read that subclass, and its advice says so.

The advice of the warning names the method to check. If it keeps nothing in the object, add the finding to the baseline.

Calls with no method to name stay errors: an untyped property, a receiver returned by a getter (`$this->registry->current()->setName()`), a local reference.

Calls on objects of a safe namespace never count when they only touch per-request, query or UnitOfWork state, in the called method as at the first level. That covers a property (`$this->connection->insert()`), a getter (`$this->getEntityManager()->persist()`), a property of such an object whose declared type is in a safe namespace too (`$this->requestStack->getCurrentRequest()->attributes->set()`), a local variable that only ever holds one (`$session = $this->requestStack->getSession(); $session->set()`) and chained calls on such a local variable (`$em = $this->getEntityManager(); $query = $em->createQuery($dql); $query->setParameter(...)`). When native PHP property or return types are omitted (as in Doctrine ORM 2), Igor falls back to `@var` and `@return` (including `@phpstan-*` and `@psalm-*`) PHPDoc annotations to resolve those types. A PHPDoc type only counts when it names one class (`Query`, `Cache|null`) or values without a class (`int|string`): a union with a class, an intersection, `mixed`, `object` or a `@template` says nothing about the object, and the type stays unknown. Persistent runtime mutations on shared framework singletons — Doctrine's `FilterCollection`, `EventManager` and `Configuration`, `Twig\Environment`, Symfony's `EventDispatcher` (`addListener`, `addSubscriber`, `removeListener`, `removeSubscriber`) and `RequestContext` — are still reported as errors unless undone in `finally`: a filter turned off then on again (`try { $filters->disable('x'); ... } finally { $filters->enable('x'); }`), a filter turned on only when `$filters->isEnabled('x')` said it was off, then turned off under the same test, or a saved value written back (`$context->setHost($old['host'])`).

In the called method, calls on a `DateTimeImmutable` never count either: `add()` or `setTime()` return another object.

The message of a finding does not change with its severity, so existing baseline entries still match.

A baseline entry on the write itself also covers the calls that reach it: see [Findings settled where the write happens](baseline.md#findings-settled-where-the-write-happens).

### Closure State Leak (`DetectClosureStateLeak`)

**Impact:** 🔴 Critical, 🟡 Warning when unread

Passing anonymous functions that capture local variables (`use ($var)`) to shared service dependencies.

Igor reads the called method, in `vendor/` and safe namespaces too, resolving an interface to the service behind it through the container map: a method that stores the closure keeps the error, a method that only calls it (`wrapInTransaction()`, a `runNow()` of yours) drops the finding.

The receiver can be a local variable: igor takes its type from the property, the method or the static factory (`$rows = Rows::fromList(...)`) it comes from, when that one declares its type. A closure nested in the body of another closure is judged on the call it is passed to.

A closure given to a constructor in the arguments (`$this->mapper->map(..., new ArrayModifier($source, [$closure]))`) is judged in that constructor first: one that only calls it drops the finding, one that stores it in the new object leaves the decision to what the call does with the object.

When the method cannot be read (interface without a container map, abstract class, untyped property, named argument), a name that registers a callback (`add*`, `register*`, `on*`, `listen*`, `subscribe*`…) keeps the error and any other becomes a warning.

A wrapper igor cannot follow to the end (`return $this->getEntityManager()->wrapInTransaction($callback);`) can be marked once with `#[WorkerSafe]` on the method: igor then trusts that it only calls the closure, for every caller, also when a subclass inherits the method. The attribute lifts a doubt, not a proof: a closure the method, or a method it calls, provably stores keeps its error, and a subclass that overrides the method without the attribute is not covered.

```php
$this->dispatcher->addListener('response', function () use ($optin) {});
```

### State Mutation (`StateMutation`)

**Impact:** 🔴 Critical

Direct assignment or mutation of class properties or static variables at runtime, including writes to another class's static properties (`OtherClass::$prop`, `parent::$prop`) and writes through a destructuring (`[...] =`, `list()`, keyed and nested forms) or a `foreach` key or value target. Writes to the global scope count too (`$GLOBALS['x']`, or a variable declared `global $x;`): the worker script keeps its global variables between requests.

```php
$this->count++;
self::$cache[] = $val;
Registry::$items[] = $val;
[$this->id, $this->name] = $row;
$GLOBALS['tenant'] = $tenant;
```

A reference makes a local another name of what it is bound to. Once a local is bound to an entry of a global variable, by `$first = &$GLOBALS['hosts'][0]` or by a destructuring by reference (`[&$first] = $GLOBALS['hosts']`), a write to that local is reported as a write to the global scope.

A local bound the same way to a property (`[&$first] = $this->rows`) is not reported here. The method counts as changing state, so [a call to it from another service](#dependency-mutation-detectsingletonmutation) stays reported.

A property can be written without being assigned. Igor reports three such forms, on the property itself:

- the property is passed where a built-in takes a reference: `sort()`, `array_push()`, `array_pop()`, `array_splice()`, the `$matches` of `preg_match()`, the `$count` of `str_replace()`. `array_walk()` counts unless its callback is a closure that takes each value by value, and `extract()` unless it has no flags or its flags are only `EXTR_*` constants without `EXTR_REFS`;
- a `foreach` iterates the property by reference;
- an entry of the property is removed with `unset()`.

```php
sort($this->items);
foreach ($this->lines as &$line) { $line = trim($line); }
unset($this->handlers[$name]);
```

Only PHP's own functions count: `sort($this->items)` and `\sort($this->items)`. A qualified call (`Helper\sort($this->items)`) or a name the file imports with `use function`, alias included, names another function that igor does not read, so nothing is reported. If another file defines a function of the same name in the current namespace, igor still takes the unqualified call for PHP's function.

A closure that `array_walk()` calls with each value by value does not write the property, so igor reports nothing on the property. If the closure changes an object through that value (`$item->active = false`, `$item->setActive(false)`), the method still counts as changing state, exactly as with `foreach ($this->items as $item)`, so a call to that method from another service stays reported.

These writes follow the same exemptions as an assignment: a constructor, `reset()`, a resettable service, `#[WorkerSafe]`, `@igor-ignore` (on the line of the call, the `unset()` or the `foreach`, or the line above it), a [`finally` cleanup](#finally-cleanup).

In `reset()` they are not reported, but they do not reset the property either: `sort($this->items)` or `unset($this->items[$key])` empties nothing, so the `IncompleteReset` warning stays.

An object a property holds is not the property. If you take it out into a local and change it there, nothing is reported on the property. This covers `foreach ($this->items as $item)` and a destructuring by value (`[$item] = $this->items`, `list()`, keyed and nested forms), on a static property too. The local holds the object itself, not a copy: `$item->active = false` or `$item->setActive(false)` makes the method count as changing state, so [a call to it from another service](#dependency-mutation-detectsingletonmutation) stays reported.

An entry written through the local (`$item[] = $line`) counts too, because igor cannot tell an array, which PHP copies, from an `ArrayAccess` object, which it does not. Giving the local another value (`$item = null`) changes nothing. An object taken the same way out of a parameter is a change to that parameter, which matters when the caller passed its own state.

A destructuring that writes a property or an entry counts as the plain assignment does. `[$item->active, $item->label] = $row` through such a local makes the method count as changing state, like `$item->active = false`. `[$person->first, $person->last] = explode(' ', $name, 2)` is a change to the `$person` parameter. A property of an object the method built (`$fresh = new Item()`) and an entry of an array parameter passed by value (`[$options['tmp']] = [1]`) change nothing shared.

Keyed memoization writes to `$this->prop[$key]` or `self::$prop[$key]` (including nested list population `$this->prop[$key][] = ...`) keep their `StateMutation` finding and carry `category: cache` with `cache_key` when the property name contains `cache` or `memo`, when the entry is computed once with `??=`, or when the method checks for the entry first and returns it. The check is an `isset()`, an `array_key_exists()`, or a comparison of `$this->prop[$key] ?? null` with `null`, on the entry or on the local that holds it:

```php
$rate = $this->rates[$currency] ?? null;
if ($rate !== null) {
    return $rate;
}

return $this->rates[$currency] = $this->fetch($currency); // category: cache
```

The category goes away when `$currency` (or what it is read from, `$row['currency']`) changes between the check and the write, and when the method updates the entry before returning it: that is a counter or a list, not a cache.

### Stale Request Dependency (`StaleDependency`)

**Impact:** 🔴 Critical

A persistent service keeps, in a typed property or a promoted constructor parameter, an object that belongs to one request: the HTTP request (`Symfony\Component\HttpFoundation\Request`, `Illuminate\Http\Request`), the session (`SessionInterface` and `Session` in Symfony, `Illuminate\Contracts\Session\Session` and `Illuminate\Session\Store` in Laravel), the security token or authenticated user (`TokenInterface`, `UserInterface`, `Authenticatable`), or the Laravel container or config repository that Octane clones for every request. The service keeps the first request's copy for the whole worker life.

Igor also reports constructor assignments (`$this->prop = ...` in `__construct()`) that extract per-request values from `RequestStack` (`getCurrentRequest()`, `getMainRequest()`, `getParentRequest()`, `getSession()`), `Security` (`getUser()`, `getToken()`), `TokenStorageInterface` (`getToken()`), or Laravel's `request()`, `session()`, `auth()->user()`, and `auth()->id()` helpers and the `Auth` facade — including values chained from them (`$requestStack->getCurrentRequest()?->getLocale()`). Depending on when the container builds the service, the property stays `null` (built at worker boot) or keeps the first request's value for every following request.

Without a container map, igor cannot tell a service from a value object, so an event or a DTO that carries the user (`new UserLoggedIn($user)`) is reported too.

A non-promoted, non-`readonly` property of a resettable service (`ResetInterface` / `kernel.reset`) that is not written in `__construct()` and is unconditionally cleared (`null`, `[]`, `''`, or `unset()`) in `reset()`, or in the method the tag names, is not reported.

```php
public function __construct(private Request $request) {}

public function __construct(RequestStack $requestStack)
{
    $this->locale = $requestStack->getCurrentRequest()?->getLocale() ?? 'en';
}
```

### Reset Interface (`IncompleteReset`)

**Impact:** 🟡 Warning

Class implements `ResetInterface` (or its service is tagged `kernel.reset`) but some of its mutated properties are not cleared inside `reset()`.

*(Symfony)* When the `kernel.reset` tag names another method (`method: onClear`), igor checks that method instead, and the message names it. This needs the service map: with the Igor bundle, run `cache:clear` after updating igor, so that the map carries the method. `reset()` then only counts when a tagged method calls `$this->reset()`.

A call such as `$this->manager->setStatus($order)` on an injected dependency is judged as in any other class (see [Dependency Mutation](#dependency-mutation-detectsingletonmutation)): nothing is reported when the called method changes nothing. An argument that `reset()` clears on every path (`null`, `[]`, `''`, or `unset()`) is not state the service keeps. When the call does change the dependency, the finding is an `IncompleteReset` if `reset()` could replace the property, and a `DetectSingletonMutation` if it is `readonly`.

```php
public function reset() {
  // forgot to clear $count
}
```

### Missing Reset Tag (`MissingResetTag`)

**Impact:** 🔴 Critical

*(Symfony)* A shared service whose class implements `ResetInterface`, or has a public `reset()` / `clear()` that rewrites properties its other methods mutate, but whose definition is not tagged `kernel.reset` (nor is the decorator that took over its tags): `services_resetter` never calls it. Reported once per class, on top of the mutations. The fix is the tag, with `on_invalid: ignore` so a decorator can replace the service.

```php
public function clear(): void { $this->logs = []; }
```

*(service without `kernel.reset`)*

### Unsafe State Restore (`UnsafeStateRestore`)

**Impact:** 🔴 Critical

A method sets a property, does work that can throw, then restores it (the value saved before, a boolean switched back, or `null`) outside `finally`, or in a `catch` that lets `\Error` through (`catch (\Exception)`). An exception leaves the temporary value for every following request. A restoration in `finally` or in `catch (\Throwable)` stays silent.

```php
$this->running = true;
try { $this->handle($m); }
catch (\Exception $e) { $this->running = false; throw $e; }
```

### Doctrine Flush State (`DoctrineFlushState`)

**Impact:** 🔴 Critical

A Doctrine listener (it declares `postFlush()`) collects objects in `onFlush`, `preFlush`, `prePersist`, `preUpdate` or `preRemove` and only clears them in `postFlush`. Doctrine skips `postFlush` when the commit fails, so the next flush of the worker processes the objects of the failed request. Not reported when the listener is resettable, clears the property at the start of the event, or also clears it elsewhere (`onClear`).

```php
public function onFlush($args) { $this->pending[] = $entity; }
public function postFlush() { $this->pending = []; }
```

### Doctrine Entity State (`DoctrineEntityState`)

**Impact:** 🔴 Critical

A shared service keeps a Doctrine ORM entity (`#[ORM\Entity]` or `@ORM\Entity`) across requests in a typed property, a promoted constructor parameter, or an array/collection typed via PHPDoc (`@var Organization[]`, `@var array<string, Organization>`), even when lazy-initialized with `$this->defaultOrg ??= $this->em->find(...)`. `DoctrineBundle` calls `EntityManager::clear()` between requests, which detaches every cached entity, breaks lazy-loading proxies, and causes `ORMInvalidArgumentException: A new entity was found through the relationship...` on subsequent flushes. Not reported when the service is resettable (`ResetInterface` tagged `kernel.reset`), non-shared, when the method puts the property back in a `finally` block, or when the property is marked `#[WorkerSafe]`.

When a method writes the property, the finding is on that write, in place of the `StateMutation` one and with the same message (`Mutation of state 'defaultOrg' in ...`), so existing baselines keep matching. When only the constructor sets it, the finding is on the declaration, where `// @igor-ignore` silences it.

```php
private ?Organization $defaultOrg = null;
```

Igor recognizes an entity by its attribute or annotation, not by an XML, YAML or PHP mapping, and reads the type of the property: an untyped property without `@var` gets the usual `StateMutation` finding. Without a container map, igor cannot tell a DTO that carries an entity from a service: [exclude](configuration.md) the DTO directory, or run igor with the container.

### Process State Mutation (`ProcessStateMutation`)

**Impact:** 🟡 Warning

Functions and static methods modifying global PHP configuration, clocks, locales, SAPI HTTP output, stream registries, libxml error buffering, or output buffers that persist across requests on a worker:

- **PHP runtime & locale**: `ini_set()`, `date_default_timezone_set()`, `putenv()`, `chdir()`, `umask()`, `setlocale()`, `locale_set_default()`, `Locale::setDefault()`, `mb_internal_encoding()`, `mb_regex_encoding()`, `bcscale()`, `error_reporting()`, `gc_disable()`, `set_error_handler()`, `set_exception_handler()`, `register_shutdown_function()`, `session_start()`, `session_destroy()`, `session_id()`;
- **Clocks & Carbon locales**: `Carbon::setTestNow()`, `CarbonImmutable::setTestNow()`, `Carbon::setLocale()`, `CarbonImmutable::setLocale()`, `Illuminate\Support\Carbon::setTestNow()`, `Illuminate\Support\Carbon::setLocale()`, `Date::setTestNow()` and `Date::setLocale()` (Laravel facade), `Symfony\Component\Clock\Clock::set()`;
- **Direct SAPI HTTP output**: `header()`, `header_remove()`, `http_response_code()`, `setcookie()`, `setrawcookie()`;
- **Streams**: `stream_wrapper_register()`, `stream_wrapper_unregister()`, `stream_context_set_default()`;
- **Libxml & output buffers**: `libxml_use_internal_errors($enable)` (the 0-argument getter `libxml_use_internal_errors()` is allowed) and `ob_start()` (unless the method always closes it, see [Patterns Igor knows are safe](#patterns-igor-knows-are-safe)).

```php
date_default_timezone_set('UTC');
ini_set('memory_limit', '256M');
\Locale::setDefault('fr_FR');
Carbon::setTestNow('2025-01-01');
setcookie('theme', 'dark');
ob_start();
```

### Local Static Variable (`LocalStaticVariable`)

**Impact:** 🔴 Critical

Declaring local static variables inside methods, which persist across the PHP process lifecycle.

```php
static $counter = 0;
```

Igor does not report a local `static` variable that cannot carry anything from one request to the next:

- one declared inside a closure the function returns directly: each call creates a new closure with its own static variable;
- a constant lookup table that is only read (`static $map = ['a' => 1]; return $map[$k] ?? null;`);
- an object built once from constants (`$parser ??= new Parser()`, `if ($parser === null) { $parser = new Parser(); }`, or `if ($parser) { return $parser; } return $parser = new Parser();`), when igor can read its class and neither the class, its traits nor its parents declare or use a property. Nothing may depend on whether the object is already built: a flag (`if (!$done) { $this->log(); } $done ??= true;`) stays reported. An object with properties stays reported, even if nothing seems to change it: its name and its methods do not tell what it keeps. So does a class of PHP itself, such as `new \DateTimeImmutable()`, which freezes the time of the first call.

The finding also stays when the variable is written again, unset, bound by reference, returned by reference, passed to a function or method other than the usual read-only PHP functions (the parameter may be taken by reference), or in scope of an `include`, an `eval()` or an `extract()`.

### PHP Superglobals (`SuperglobalsUsage`)

**Impact:** 🟡 Warning

Direct access to legacy superglobals instead of injecting or using the framework's Request object. Reading `$_ENV` is not reported, since it holds the process environment rather than request data; writing to it (`$_ENV[...] = ...`, `unset($_ENV[...])`, `$env = &$_ENV`, `['TENANT' => &$tenant] = $_ENV`, `foreach ($_ENV as &$v)`, `array_pop($_ENV)` and the other by-reference functions) still is.

```php
$_GET['id'];
$_POST['name'];
```

### Process Termination (`ExecutionTerminator`)

**Impact:** 🔴 Critical

Standard PHP termination statements that crash the persistent worker.

```php
exit();
die();
```

### Shared Service Lifecycle (`MagicMethodDestruct`)

**Impact:** 🔴 Critical

Declaring `__destruct()` magic method on shared/singleton services.

```php
public function __destruct() { ... }
```

### Temporary File Leak (`TempFileLeak`)

**Impact:** 🟡 Warning

Creating a temporary file via `tempnam()` or writing a file under `sys_get_temp_dir()` (`file_put_contents()`, `fopen()` in `'w'`/`'a'`/`'x'`/`'c'` mode, `copy()`, `touch()`) during a request without guaranteed cleanup. Unlike `tmpfile()`, files created with `tempnam()` or written directly into the system temporary directory remain on disk when the request ends, filling `/tmp` across thousands of worker requests.

```php
$path = sprintf('%s/export_%s.csv', sys_get_temp_dir(), $id);
file_put_contents($path, $csv);

return new File($path);
```

When `$path = tempnam(...)` is followed by writes to `$path` (`file_put_contents($path, ...)`), Igor reports the uncleaned file once on `$path = tempnam(...)`. Purely reading from `sys_get_temp_dir()` (`file_get_contents()`, `is_file()`, `file_exists()`, `fopen($path, 'r')`) does not create a file and is never reported.

Igor follows the file through the method and reports it when one way out leaves it on disk: a cleanup in one branch, on one of several `return`s, or for the last file of a loop only does not cover the others. It leaves the file alone when every way out does one of these:

- a `finally` block deletes `$path` with `unlink($path)` (including `@unlink($path)` and `if (file_exists($path)) { unlink($path); }`), or with `remove()` or `delete()` on a filesystem (`Filesystem::remove($path)`, `File::delete($path)`);
- the `try` body and a `catch (\Exception)` or `catch (\Throwable)` both delete it;
- `unlink($path)` runs after calls that cannot throw (`file_put_contents()`, `mime_content_type()`), so nothing skips it;
- `$path` is handed to `BinaryFileResponse` (`new BinaryFileResponse($path)`, `$this->file($path)`, `response()->download($path)`) with `->deleteFileAfterSend(true)`, or to a `StreamedResponse` (`response()->stream()`, `response()->streamDownload()`) whose callback deletes it;
- `rename($path, $target)` moves it out of the temporary directory: writing a file and renaming it into place is an atomic write;
- a private or protected method returns the path, or an object built around it: the caller, in the same class, owns the file. A public method that does the same is reported, since nothing tells its callers to delete the file.

Several files are covered through the array that holds them: `$paths[] = $path`, then a `foreach` that deletes each entry, `array_map('unlink', $paths)` or `$filesystem->remove($paths)`.

A path that is the same on every request (`sys_get_temp_dir() . '/app.lock'`) is not reported: the next request writes the same file. Symfony's `Filesystem::tempnam()` and `dumpFile()` count like `tempnam()` and `file_put_contents()`. Igor does not follow `SplFileObject`, `mkdir()` and `ZipArchive::open()`, nor a path kept in a property and deleted by another method.

## Patterns Igor knows are safe

These writes are recognized automatically and never reported.

### Resettable Bypass

Igor automatically resolves Symfony autowire aliases and abstract interface/implementation chains to see if the dependency is marked as resettable, and **ignores mutation warnings** on it.

```php
$this->translator->setLanguage($lang);
```

*(if translator is resettable)*

### Finally Cleanup

Igor natively detects when a mutated state is guaranteed to be cleaned up inside a `finally` block (using `array_pop`, `unset`, or direct assignments), and **automatically bypasses the error**.

```php
try { $this->stack[] = $item; } finally { array_pop($this->stack); }
```

The same goes for the other balanced save/restore idioms:

- a counter incremented by the method and decremented in `finally` (`++$this->depth; try { ... } finally { $this->depth--; }`, also through a key: `$this->depth[$fiber]--`);
- a dependency setter called again in `finally` with the value read before (`$orig = $this->app->areExceptionsCaught(); $this->app->setCatchExceptions(false); try { ... } finally { $this->app->setCatchExceptions($orig); }`): no `DetectSingletonMutation` for that setter in the method;
- a superglobal or `putenv()` value saved in a local and written back in `finally`: neither the save (`$prev = $_SERVER['X'] ?? null`) nor the restore (`$_SERVER['X'] = $prev`, `putenv('X='.$prev)`) is reported. The write the restore undoes still is, when it happens in another method;
- `libxml_use_internal_errors` saved in a local and restored in `finally` (`$prev = libxml_use_internal_errors(true); try { ... } finally { libxml_clear_errors(); libxml_use_internal_errors($prev); }`);
- `Carbon::setTestNow(...)` or `CarbonImmutable::setTestNow(...)` paired with `setTestNow()` or `setTestNow(null)` (or a `getTestNow()` value saved before) in `finally`;
- `ob_start()` paired with `ob_end_clean()`, `ob_get_clean()`, `ob_end_flush()`, or `ob_get_flush()` in `finally`.

For these last three, nothing that may throw runs between the change and its `try`: in `ob_start(); $this->prepare(); try { ... }`, an exception in `prepare()` leaves the buffer open. Nothing that may throw runs before the restore in the `finally` block either (`finally { $this->cleanup(); ob_end_clean(); }` stays reported), unless a `try` that catches `\Throwable` holds it. An `ob_start()` with a third argument stays reported: its flags may forbid closing the buffer. They need no `finally` when only quiet code separates the change from the restore, in the same block: `ob_start(); imagejpeg($image); return ob_get_clean();`, or `$prev = libxml_use_internal_errors(true); $xml = simplexml_load_string($text); libxml_use_internal_errors($prev);`. Quiet code is `echo` and the PHP functions that print or read without throwing. Igor takes the values they read as plain ones: it does not follow a `count()` or `__toString()` method that throws. A division by a variable may throw. A method call, an `include` or a function igor does not know may throw, so `ob_start(); include $template; return ob_get_clean();` stays reported. `ob_end_clean(); ob_start();` opens no additional buffer and is not reported.

These restores must run on every path that needs them and write back the saved value unchanged. A `++` under an `if` paired with an unconditional `--`, a restore under an `if` that does not test the saved value (`if ($restore) { ... }`, only `\function_exists()` checks are allowed), and a changed value (`putenv('X='.$prev.'-x')`) keep their findings.

An `array_pop()`, an `array_shift()` or the `unset()` of an entry in a `finally` block is only a cleanup when it pairs with one addition made by the same method: `array_pop()` with `$this->stack[] = $item` or `array_push()`, `array_shift()` with `array_unshift()`, `unset($this->running[$id])` with `$this->running[$id] = ...`. Both sides must work on the same array and the same key. One addition pairs with one cleanup only.

The addition must stand before the `try` in the same block, outside any loop or closure, and inside no `if` that does not also wrap the cleanup. It can also be the first statement of the `try` block, as long as that statement calls nothing (a call could throw before the addition runs).

Any other cleanup is reported as a `StateMutation`, because it may remove an entry the method never added. If the code is balanced in a way igor cannot pair, mark the line with `@igor-ignore`.

```php
if ($enabled) { $this->stack[] = $item; } try { $work(); } finally { array_pop($this->stack); } // the push may not have run
try { $work(); $this->stack[] = $item; } finally { array_pop($this->stack); } // $work() may throw before the push
$this->stack[] = $item; try { $work(); } finally { array_pop($this->stack); array_pop($this->stack); } // pushed once, popped twice
```

When a paired cleanup works on an entry (`array_pop($this->stack[$key])`, `unset($this->running[$id])`) or on a static property, igor leaves the cleanup alone and still reports the write it undoes.

A fluent chain on a dependency (`$this->context->setHost()->setPort()`) is one statement: it is reported once.

### Lazy Init & Reset Writes

Two writes that cannot carry state from one request to the next are not reported: a lazy initialization `$this->x ??= new Foo(...)` whose arguments use no method parameter, local variable, function or method call, request, session or token, and an empty value (`null`, `[]`, `0`, `false`, `''`) written to a property in a method named exactly `clear()`, `close()` or `__destruct()`. `$this->locale ??= $request->getLocale()` (the first request wins) and `clearCache()` stay reported.

```php
return $this->lexer ??= new Lexer();
public function clear() { $this->instances = []; }
```

### Request-keyed WeakMap

PHP drops an entry of a `\WeakMap` together with its key. An entry whose key ends with the request is therefore not reported: a Symfony, Laravel or PSR-7 request, a response, an event of the HttpKernel component, a Symfony form, a mounted Twig component or a Twig node, when igor knows its class from the declared type of a parameter, the return type of a getter, or else the docblock of the property (`@var \WeakMap<FormInterface, bool>`). Nor is the `unset()` of such an entry, or `$this->map = new \WeakMap()`.

```php
private \WeakMap $contexts;

$this->contexts[$request] = $context;               // not reported
$this->contexts[$event->getRequest()] = $context;   // not reported
$this->queries[$this->entityManager][] = $sql;      // reported: the key lives as long as the worker
$this->contexts[$request] = new Context($request);  // reported: the value keeps its own key alive
```

Any other key stays reported (`object $key`, a Doctrine metadata, a service): igor cannot tell that it ends with the request. A value that refers to its key does too, because PHP only collects such an entry since 8.3.

### End-of-request Clears

*(Symfony)* A property emptied (`null`, `[]`, `''`) by a listener of an end-of-request event is not reported: a method whose first parameter is typed `ResponseEvent`, `FinishRequestEvent` or `TerminateEvent` runs once each request is handled, and the write drops that request's data before the next one. The writes that store the data in the other methods stay reported, as do `false` and `0` (they can switch a feature off for the next requests), and a method whose parameter is nullable or a union.

```php
public function onKernelResponse(ResponseEvent $event): void { $this->nonce = null; }
```

The writes that fill such a property in the other methods of the class are reported as a `StateMutation` **WARNING** instead of an error, when the listener empties it on every path a main request takes (after at most an `if (!$event->isMainRequest()) { return; }` guard, and early returns that empty it first). The message names the listener. In HTTP the value lasts one request; a Messenger or console worker never dispatches `kernel.response`, so there it still carries over: reset it there too (`ResetInterface` tagged `kernel.reset`) if the code also runs outside HTTP. A property emptied only under a condition, or after an early return that skips it, keeps its errors.

## Notes


> 💡 **Philosophy & False Positives**:
> Igor's primary mission is to shield you as much as possible from dangerous code patterns that can pollute state or leak memory in persistent worker environments.
>
> To achieve this, Igor is deliberately strict: **we chose to report as many potential issues as possible** to guide your eyes to where things might go wrong. Consequently, Igor may occasionally raise false positives. It remains your responsibility to analyze Igor's findings and decide if they can be safely ignored (e.g., using `// @igor-ignore` or the `#[WorkerSafe]` attribute).
>
> **Pro-Tip**: Enabling the **Symfony Bundle** dramatically reduces false positives. It grants Igor direct visibility into Symfony's compiled container, allowing it to bypass warnings for transient (non-shared) services and automatically ignore mutations on services marked as resettable (tagged with `kernel.reset`).
>
> **Smart Alias & Interface Resolution**: Igor is smart enough to traverse Symfony **aliases** and **interface-to-implementation autowire chains**. If your class property is type-hinted with an interface (e.g. `TranslatorInterface`), Igor will automatically resolve the alias chain in the container to find the concrete service definition (even if it uses decorated IDs like `.abstract.instanceof...`) to check if it's resettable, preventing false positive warnings.

> 🧠 **Smart Stack Cleanup (Finally Blocks)**:
> If your service manages temporary state using a stack or push/pop pattern (like Symfony's `AuthorizationChecker`), Igor is smart enough to scan `finally` clauses. If it detects that a mutated property is guaranteed to be restored or cleaned up inside the `finally` block (using `array_pop()`, `array_shift()`, `unset()`, or direct resets), the mutation is marked as safe and the warning is automatically bypassed.

> 🧠 **Infrastructure Taint Breakers**:
> Igor's taint-tracking is incredibly powerful, but mutating query-scoped objects or transient builders (like Doctrine Queries, QueryBuilders, Symfony's `ConstraintViolationBuilder` from `$this->context->buildViolation(...)`, or PSR-6 cache items via `$this->cache->getItem(...)`) is completely safe. Igor has built-in **Taint Breakers** for these standard design patterns: any chained calls or assignments coming from methods starting with `find`, `create`, `build`, or calling `getItem`/`getItems`/`expr` are recognized as transient/ephemeral. This automatically halts taint propagation and eliminates noise on your repositories, cache services, and validator classes.


