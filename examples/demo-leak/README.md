# 🧟‍♂️ Igor-Php: Global State Leak Demo

This project demonstrates several ways PHP state can "leak" between requests when running in a persistent environment like FrankenPHP Worker mode.

## 🧪 The Experiments

Start the project using Docker (only Docker is required: Composer runs inside the FrankenPHP image):
```bash
make start
```
This builds the image, runs `composer install` in a container and starts both services:

| Service | URL | Runtime |
|---|---|---|
| `php-worker` | [http://localhost:8080](http://localhost:8080) | FrankenPHP worker mode: Symfony boots once and serves every request |
| `php-classic` | [http://localhost:8081](http://localhost:8081) | Classic FrankenPHP: Symfony boots on every request |

Visit [http://localhost:8080](http://localhost:8080) to access the **Igor Leak Lab** in worker mode, and compare with the classic mode on port 8081. `make start-worker` and `make start-classic` start only one of them.

### 🔍 What to look for?
In this laboratory, no experiment state is stored in a database, session, cookie, or cache file.
The leak demonstrations use **PHP's RAM only**, except experiment 11, which writes a disk-backed log (`var/destructor_demo.log`) to show when constructors and destructors run.

1.  **Stateful Service Leak**: Property mutation without ResetInterface.
2.  **Incomplete Reset Leak**: Implementing ResetInterface but forgetting a property.
3.  **Static Property Leak**: How static data survives everything (Class level).
4.  **Global State Poisoning**: Changing process settings (Timezone).
5.  **Memory Pressure**: See how RAM usage grows and STAYS high.
6.  **The Danger of Exit/Die**: Killing the worker thread.
7.  **Shared Service Indirect Mutation**: Disabling filters on an EntityManager instance fetched into a local variable, showing how its state is modified permanently for all future requests.
8.  **Closure State Leak**: Leaking state or request data via unmanaged closures. Three pages: a closure kept by a service of the lab (8), a closure kept by Symfony's `EventDispatcher` (8b), and a closure that a service only calls (8c), which does not leak and which Igor does not report.
9.  **Local Static Variable**: Retaining state inside method execution using static variables.
10. **PHP Superglobals**: Direct pollution of `$_SERVER`, `$_GET`, `$_POST`, etc.
11. **Magic Method __destruct() Bypass**: `__destruct()` never runs in persistent workers until worker exit.
12. **Dangerous Process State Mutations**: Functions altering process-wide C/PHP state (`chdir`, `umask`, `mb_internal_encoding`, `gc_disable`).
13. **clear() Never Called**: A service with a `clear()` method but no `kernel.reset` tag, so nothing calls it between requests.
14. **State Written Through a Destructuring**: `[$this->lastVisitor, $this->visits] = [...]` writes the properties like plain assignments, and each request sees the visitor of the one before.
15. **Dependency Mutation**: A controller changes an injected service through one of its methods. There are two pages. On the first (15), `ShippingOptions` stands in for a library in `src/ThirdParty/`, a folder `igor.json` keeps out of the audit. Igor cannot read `removeCarrier()` and goes by the method name, so it reports the call as a warning. On the second (15b), a wishlist is injected as `WishlistInterface`. Igor reads `addItem()` on `InMemoryWishlist`, the service behind it, and reports the write there. The call in the controller has no finding of its own.

## 🛡️ How Igor-Php helps

Igor is designed to catch all these issues automatically. Run it on this project:

```bash
igor-php examples/demo-leak
```

Igor reports each write once, in the service that makes it. The `stateful()`, `heavyLoad()` and `closureLeak()` actions of `LeakDemoController` carry no finding of their own: the leaks they trigger are reported in `StatefulService::addData()` and `ClosureLeakService::addListener()`.

### 🪦 Dead & inlined services

Most lab services are public so they are easy to explore, but `src/Model/` and `src/Internal/` are registered as private services, like in a standard Symfony application. They show how the `IgorPhpBundle` service map follows what the compiled container actually keeps:

| Class | What Symfony does | What Igor does |
|---|---|---|
| `App\Model\Order` | Never injected: removed by `RemoveUnusedDefinitionsPass` | Not audited (it never exists at runtime) |
| `App\Internal\OrphanStatefulHelper` | Never injected: removed by `RemoveUnusedDefinitionsPass` | Not audited (it never exists at runtime) |
| `App\Internal\InlinedRequestCounter` | Injected only into `InlinedConsumerService`: inlined into that singleton | Audited as a shared service (`inlined.*` entry), its `$count` mutation is reported |
| `App\Entity\Invoice` | Excluded from the services, but typed as an argument of `InvoiceController::pay()`: registered as an `.errored.` placeholder in the controller's argument locator. `InvoiceValueResolver` builds it for each request (`/invoice/{number}`) | Not audited (no service of it exists), although `markPaid()` changes its state |

## 🧹 Cleanup
```bash
make stop
```
