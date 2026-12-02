# 🧟‍♂️⚡ Igor-Php 
<p align="center">
  <img src="assets/igor-php.png" alt="Igor PHP Logo" width="600">
</p>

<p align="center">
  <a href="https://igor-php.dev">
    <img src="https://img.shields.io/badge/website-igor--php.dev-green?style=flat-square" alt="Website" />
  </a>
  <a href="https://github.com/igor-php/igor-php/actions/workflows/ci.yml">
    <img src="https://github.com/igor-php/igor-php/actions/workflows/ci.yml/badge.svg" alt="CI Status" />
  </a>
  <a href="https://codecov.io/gh/igor-php/igor-php">
    <img src="https://codecov.io/gh/igor-php/igor-php/graph/badge.svg" alt="codecov" />
  </a>
  <a href="https://packagist.org/packages/igor-php/igor-php">
    <img src="https://img.shields.io/packagist/dt/igor-php/igor-php.svg?style=flat-square&colorB=green" alt="Total Downloads" />
  </a>
  <a href="https://plugins.jetbrains.com/plugin/34646-igor-php">
    <img src="https://img.shields.io/jetbrains/plugin/v/34646.svg?label=PhpStorm%20Plugin&style=flat-square&colorB=blue" alt="JetBrains Plugin" />
  </a>
</p>

<p align="center">
  <a href="https://jb.gg/OpenSource">
    <img src="https://resources.jetbrains.com/storage/products/company/brand/logos/jetbrains.svg" alt="JetBrains logo" height="48" />
  </a>
  <br />
  Tooling provided by <a href="https://jb.gg/OpenSource">JetBrains</a>.
</p>

**The faithful assistant for your FrankenPHP Workers.**

🌐 **Website: [igor-php.dev](https://igor-php.dev)**

⭐️ **If you find Igor useful, please consider leaving a star! It encourages us to keep maintaining and improving the project.**

`igor-php` is an ultra-fast static linter written in **Go** that prepares your **Symfony** or **Laravel Octane** application for the persistent memory model of **FrankenPHP**.

Like the legendary assistant, `igor` checks every connection and part of your application to ensure it won't "blow up" when the lightning strikes (Worker Mode).

---

## ✨ Highlights

- **⚡ Lightning Fast**: Scans hundreds of files in milliseconds using Go's native multi-threading.
- **🔍 Deep Audit**: Automatically detects Symfony and Laravel projects and audits **every shared service** defined in the container (or, on Laravel, every service that persists in an Octane worker), including those in `vendor/` and external bundles.
- **🎯 Precise Detection**: Detects complex state mutations (`$this->prop[]`, `static::$prop`, increments) and skips the writes it can tell are safe, such as state cleaned up in a `finally` block.
- **🧠 Intelligent**: Verifies not just the presence of `ResetInterface`, but ensures all mutated properties are correctly reset. Automatically ignores **`readonly` properties and classes** (PHP 8.1+) as they are immutable by design.
- **🛡️ Safety First**: Catches dangerous `exit()` or `die()` calls, and warns about **PHP Superglobals** (`$_GET`, `$_POST`, etc.) or **local static variables** that could leak state between requests.
- **🔇 Less Noise**: Automatically ignores the `Symfony\` and `Doctrine\` namespaces, and audits only what the compiled container keeps: entities, DTOs and other data classes that Symfony never builds as services are not audited, even when a controller argument is typed with them.
- **📦 Project vs. Vendor**: Clear separation between your code and third-party dependencies, with tailored recommendations for each.
- **🎯 Reachability Ranking**: Cross-references every flagged mutator against your own call graph. Findings actually reachable from your application code are tagged `[HIGH]` and surface first; findings with no call site found are tagged `[INFO]`.
- **🎯 Selective Ignore**: Skip specific lines using the `// @igor-ignore` comment, or target entire classes, methods, and properties using modern **PHP 8 Attributes** (`#[WorkerSafe]`).
- **🌉 Framework-Agnostic Bridge**: Not on Symfony or Laravel? Feed Igor your container's service graph via `--container-dump <file.json>` so it skips transient (non-shared) value objects and per-request helpers — the same precision the Symfony bridge gives, for **any** framework (Laminas, …).

---

## 🔌 Official PhpStorm / JetBrains Plugin

Detect state pollution and memory leaks in real time as you write code!

<p align="center">
  <a href="https://plugins.jetbrains.com/plugin/34646-igor-php">
    <img src="https://img.shields.io/badge/JetBrains%20Marketplace-Install%20Igor--PHP%20Plugin-blue?logo=jetbrains&style=for-the-badge" alt="Install from JetBrains Marketplace" />
  </a>
</p>

- **⚡ Live Analysis**: Inspects the current editor buffer as you type, even before the file is saved.
- **🧟 Gutter Markers**: Visual status icons in the left margin for shared Symfony services and memory hazards.
- **🛡️ Zero-Pollution Baseline**: Ignore legacy warnings into `igor-baseline.json` in one click (`Alt + Enter`) with custom reasons without adding comments to your PHP code.
- **🚨 1-Click GitHub Reporting**: Pre-fills issue templates with environment and code context directly from the editor.
- **⚙️ Quality Tools Native Integration**: Located right under `Settings > PHP > Quality Tools > Igor-PHP`.
- **📜 Schema Autocompletion**: Interactive documentation and autocompletion for `igor.json`.

👉 **[Install Igor-PHP from JetBrains Marketplace](https://plugins.jetbrains.com/plugin/34646-igor-php)** or search for **`Igor-PHP`** in PhpStorm via `Settings > Plugins`.

---

## 🤖 Claude Code Plugin

Let Claude Code audit your project for worker mode and fix what Igor finds:

```text
/plugin marketplace add igor-php/igor-php
/plugin install igor@igor-php
```

Then ask *"audit my project for FrankenPHP worker mode"*, or run `/igor:audit`. Claude installs Igor if needed (and registers the Symfony bundle; on Laravel there is nothing to register), runs the audit, sorts the findings (reachable leaks first, boot-time and vendor code apart), fixes one service at a time with the Symfony or Laravel remedy, re-audits each file, and only accepts a finding with a written reason (`#[WorkerSafe]`, baseline).

- **`/igor:watch on`**: from then on, every PHP file Claude edits is audited and the findings on the lines it just wrote are handed back to it, so a leak is fixed before it lands. It informs, never blocks.
- **`igor-triage` agent**: sorts a large audit (real leak, bounded cache, false positive) without filling the conversation.

The skill follows the open Agent Skills format, so `plugins/igor/skills/frankenphp-worker-audit/` also works in other agents that read it. Details in [`plugins/igor/README.md`](plugins/igor/README.md).

---

## 🔗 MCP Server

`igor-php mcp` runs Igor as an [MCP](https://modelcontextprotocol.io) server over stdio, so any agent that speaks MCP can audit the project and check its fixes. It loads the project once (the Symfony or Laravel service map, the container dump) and answers each call from it.

Run it from the project root, or pass the directory: `vendor/bin/igor-php mcp [--no-agent] [--read-only] [directory]`. With the [Claude Code plugin](#-claude-code-plugin), the server is declared already: nothing to configure. For the other agents, declare it in the project (the commands assume Igor is installed with Composer, and a client that starts the server from the project root):

<details>
<summary><b>Claude Code</b> (without the plugin)</summary>

```bash
claude mcp add --scope project igor -- vendor/bin/igor-php mcp
```

This writes `.mcp.json` at the root of the project, to commit for the team.
</details>

<details>
<summary><b>Cursor</b> (<code>.cursor/mcp.json</code>)</summary>

```json
{
  "mcpServers": {
    "igor": {
      "command": "vendor/bin/igor-php",
      "args": ["mcp", "${workspaceFolder}"]
    }
  }
}
```
</details>

<details>
<summary><b>VS Code / GitHub Copilot</b> (<code>.vscode/mcp.json</code>)</summary>

```json
{
  "servers": {
    "igor": {
      "type": "stdio",
      "command": "${workspaceFolder}/vendor/bin/igor-php",
      "args": ["mcp", "${workspaceFolder}"]
    }
  }
}
```
</details>

<details>
<summary><b>Google Antigravity</b> (<code>.agents/mcp_config.json</code>)</summary>

```json
{
  "mcpServers": {
    "igor": {
      "command": "vendor/bin/igor-php",
      "args": ["mcp"]
    }
  }
}
```

The workspace file applies to this project only; `~/.gemini/config/mcp_config.json` applies to all of them, with an absolute path to the binary and the project.
</details>

<details>
<summary><b>OpenAI Codex</b> (<code>.codex/config.toml</code>, trusted projects)</summary>

```toml
[mcp_servers.igor]
command = "vendor/bin/igor-php"
args = ["mcp"]
```
</details>

If a client starts the server from another directory, give absolute paths: `"command": "/path/to/project/vendor/bin/igor-php", "args": ["mcp", "/path/to/project"]`. On Windows, use `vendor/bin/igor-php.bat`.

| Tool | What it does |
| :--- | :--- |
| `project_info` | Framework (Symfony, Laravel, Octane), whether the Deep Audit runs and why not, and the Igor version: whether it is the latest release on Packagist and the command to update it (`composer update` or `composer require` when the constraint is too narrow). `refresh` reloads the container. |
| `audit_project` | Audits the whole project. Findings sorted by severity and reachability, paginated, filtered by `severity`, `rule_id` or `path`. Findings in code that never runs during a request are hidden unless `include_out_of_request`. |
| `audit_file` | Audits one file with the project context. `content` audits an unsaved version, to check a fix before writing it. |
| `explain_service` | How Igor sees the services matching a name: shared or not, dependencies, verdict, findings. |
| `get_rule` | The [rule reference](#-rule-reference) of a `rule_id`: why it leaks, the Symfony and Laravel fix, the false positives. |
| `baseline_check` | Lists the entries of `igor-baseline.json` that Igor no longer detects. |
| `baseline_add` ✏️ | Accepts one finding (`path`, `line`, `rule_id`) in the baseline, with a `reason`. A placeholder (`TODO`...) or a too-short reason is refused. |
| `baseline_prune` ✏️ | Removes the stale entries from the baseline file. |

The ✏️ tools write the baseline file, and agents ask before calling them; `--read-only` leaves them out. The other tools are read-only. The paths the tools take must be inside the project root. A whole-project audit covers the same files as `igor-php .`, so it also reads and returns the code the project links from outside its root (symlinks, Composer `path` repositories). The server also offers the `audit-worker` prompt (audit and fix, the framework way) and the rules as `igor://rules/{rule_id}` resources.

Igor never updates itself: `project_info` gives the command and the agent proposes it. The latest release is read from Packagist at most once a day, with a 2 s timeout; set `IGOR_NO_UPDATE_CHECK=1` to skip it.

---

## 🔍 What Igor Tracks

During its static analysis of shared/singleton services, Igor recursively scans the AST to detect and flag several dangerous patterns that can lead to memory leaks or state pollution across requests:

| Category | Pattern / Rule | Description | Impact Level | Code Example |
| :--- | :--- | :--- | :---: | :--- |
| **Dependency Mutation** | `DetectSingletonMutation` | Calling mutation methods (starting with `set`, `add`, `push`, `register`, `append`, `disable`, `enable`, `clear`, `remove`) on injected properties, chained method calls, or local references of shared services (with smart alias tracking). When the injected property is typed with a concrete class that igor audits, igor reads the called method and drops the finding if it changes neither the dependency's state nor global state (a `setRating()` that only writes to the database). Calls it makes on objects of a safe namespace, through a property (`$this->connection->insert()`) or a getter (`$this->getEntityManager()->persist()`), do not count, as they do not at the first level. Interfaces, abstract classes, trait methods and classes igor does not audit keep the name-based finding. | 🔴 Critical | `$this->googleTagManager->addPush($data);`<br>`$entityManager->getFilters()->disable('softdeleteable');` |
| **Resettable Bypass** | *(Bypass)* | Igor automatically resolves Symfony autowire aliases and abstract interface/implementation chains to see if the dependency is marked as resettable, and **ignores mutation warnings** on it. | 🟢 Safe (Auto) | `$this->translator->setLanguage($lang);`<br>*(if translator is resettable)* |
| **Closure State Leak** | `DetectClosureStateLeak` | Passing anonymous functions that capture local variables (`use ($var)`) to shared service dependencies. Igor reads the called method, in `vendor/` and safe namespaces too, resolving an interface to the service behind it through the container map: a method that stores the closure keeps the error, a method that only calls it (`wrapInTransaction()`, a `runNow()` of yours) drops the finding. A closure given to a constructor in the arguments (`$this->mapper->map(..., new ArrayModifier($source, [$closure]))`) is judged in that constructor first: one that only calls it drops the finding, one that stores it in the new object leaves the decision to what the call does with the object. When the method cannot be read (interface without a container map, abstract class, untyped property, named argument), a name that registers a callback (`add*`, `register*`, `on*`, `listen*`, `subscribe*`…) keeps the error and any other becomes a warning. | 🔴 Critical<br>🟡 Warning when unread | `$this->dispatcher->addListener('response', function () use ($optin) {});` |
| **Finally Cleanup** | *(Bypass)* | Igor natively detects when a mutated state is guaranteed to be cleaned up inside a `finally` block (using `array_pop`, `unset`, or direct assignments), and **automatically bypasses the error**. | 🟢 Safe (Auto) | `try { $this->stack[] = $item; } finally { array_pop($this->stack); }` |
| **State Mutation** | `StateMutation` | Direct assignment or mutation of class properties or static variables at runtime, including writes to another class's static properties (`OtherClass::$prop`, `parent::$prop`) and writes through a destructuring (`[...] =`, `list()`, keyed and nested forms) or a `foreach` key or value target. | 🔴 Critical | `$this->count++;`<br>`self::$cache[] = $val;`<br>`Registry::$items[] = $val;`<br>`[$this->id, $this->name] = $row;` |
| **Lazy Init & Reset Writes** | *(Bypass)* | Two writes that cannot carry state from one request to the next are not reported: a lazy initialization `$this->x ??= new Foo(...)` whose arguments use no method parameter, local variable, function or method call, request, session or token, and an empty value (`null`, `[]`, `0`, `false`, `''`) written to a property in a method named exactly `clear()`, `close()` or `__destruct()`. `$this->locale ??= $request->getLocale()` (the first request wins) and `clearCache()` stay reported. | 🟢 Safe (Auto) | `return $this->lexer ??= new Lexer();`<br>`public function clear() { $this->instances = []; }` |
| **Stale Request Dependency** | `StaleDependency` | A persistent service keeps, in a typed property or a promoted constructor parameter, an object that belongs to one request: the HTTP `Request` (Laravel or Symfony), or the Laravel container or config repository that Octane clones for every request (without Octane they are shared by every request, and only the `Request` is reported). The service keeps the first request's copy for the whole worker life. | 🔴 Critical | `public function __construct(private Request $request) {}` |
| **Reset Interface** | `IncompleteReset` | Class implements `ResetInterface` but some of its mutated properties are not cleared inside `reset()`. | 🟡 Warning | `public function reset() {`<br>`  // forgot to clear $count`<br>`}` |
| **Missing Reset Tag** | `MissingResetTag` | *(Symfony)* A shared service whose class implements `ResetInterface`, or has a public `reset()` / `clear()` that rewrites properties its other methods mutate, but whose definition is not tagged `kernel.reset` (nor is the decorator that took over its tags): `services_resetter` never calls it. Reported once per class, on top of the mutations. The fix is the tag, with `on_invalid: ignore` so a decorator can replace the service. | 🔴 Critical | `public function clear(): void { $this->logs = []; }`<br>*(service without `kernel.reset`)* |
| **Unsafe State Restore** | `UnsafeStateRestore` | A method sets a property, does work that can throw, then restores it (the value saved before, a boolean switched back, or `null`) outside `finally`, or in a `catch` that lets `\Error` through (`catch (\Exception)`). An exception leaves the temporary value for every following request. A restoration in `finally` or in `catch (\Throwable)` stays silent. | 🔴 Critical | `$this->running = true;`<br>`try { $this->handle($m); }`<br>`catch (\Exception $e) { $this->running = false; throw $e; }` |
| **Doctrine Flush State** | `DoctrineFlushState` | A Doctrine listener (it declares `postFlush()`) collects objects in `onFlush`, `preFlush`, `prePersist`, `preUpdate` or `preRemove` and only clears them in `postFlush`. Doctrine skips `postFlush` when the commit fails, so the next flush of the worker processes the objects of the failed request. Not reported when the listener is resettable, clears the property at the start of the event, or also clears it elsewhere (`onClear`). | 🔴 Critical | `public function onFlush($args) { $this->pending[] = $entity; }`<br>`public function postFlush() { $this->pending = []; }` |
| **Process State Mutation** | `ProcessStateMutation` | Functions modifying global PHP configuration or runtime behavior that persist across requests. | 🟡 Warning | `date_default_timezone_set('UTC');`<br>`ini_set('memory_limit', '256M');` |
| **Local Static Variable** | `LocalStaticVariable` | Declaring local static variables inside methods, which persist across the PHP process lifecycle. | 🔴 Critical | `static $counter = 0;` |
| **PHP Superglobals** | `SuperglobalsUsage` | Direct access to legacy superglobals instead of injecting or using the framework's Request object. Reading `$_ENV` is not reported, since it holds the process environment rather than request data; writing to it (`$_ENV[...] = ...`, `unset($_ENV[...])`, `$env = &$_ENV`, `foreach ($_ENV as &$v)`, `array_pop($_ENV)` and the other by-reference functions) still is. | 🟡 Warning | `$_GET['id']` or `$_POST['name']` |
| **Process Termination** | `ExecutionTerminator` | Standard PHP termination statements that crash the persistent worker. | 🔴 Critical | `exit()` or `die()` |
| **Shared Service Lifecycle** | `MagicMethodDestruct` | Declaring `__destruct()` magic method on shared/singleton services. | 🔴 Critical | `public function __destruct() { ... }` |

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

---

## 📋 Prerequisites

- **Go 1.26+** and a C toolchain (the tree-sitter parser uses CGO): only required to compile or install the binary from source. The Composer package downloads a prebuilt binary.
- **PHP 8.1+**: Required for the **Deep Audit** mode (Symfony or Laravel). Igor uses PHP Reflection to precisely locate service files within your project and `vendor/` directory. Without PHP, Igor will fall back to a standard directory scan.

---

## 🚀 Installation

### Via Composer (Recommended)
```bash
composer require --dev igor-php/igor-php
```

When running Igor, the included php bootstrapper will download the Go binary of Igor in the version matching the installed composer-package version.  
You can override this behavior by setting the `IGOR_VERSION` environment variable to a version string (i.e. `0.8.9`) to use a specific version or to `latest` to always get the latest version.

In case your `autoload.php` is not in the standard location `vendor/autoload.php` you have to set it via the `IGOR_AUTOLOAD_LOCATION` environment variable.

### Enable the Symfony Bundle (Optional but Recommended)
To make Igor even more reliable, you can enable the embedded PHP bundle. It generates a precise service map directly from your container, which Igor Go will use to audit your services.

Add the bundle to your `config/bundles.php`:

```php
return [
    // ...
    IgorPhp\IgorBundle\IgorPhpBundle::class => ['dev' => true, 'test' => true],
];
```

Or manually in your `Kernel.php`:

```php
public function registerBundles(): iterable
{
    // ...
    if ($this->getEnvironment() === 'dev') {
        yield new IgorPhp\IgorBundle\IgorPhpBundle();
    }
}
```

### Laravel Octane (Automatic)
On a Laravel project, Composer's package discovery registers `IgorPhp\Laravel\IgorServiceProvider` for you. It adds an `igor:dump` Artisan command, which Igor runs on every audit to export your container (`bootstrap/cache/igor_service_map.json`). Igor then audits only what **persists in an Octane worker**:

- **Persistent**: the singletons resolved while the worker boots, by a service provider or listed in `octane.warm`. Their dependencies are audited too, since the singleton keeps them.
- **Per request (skipped)**: `bind()` and `scoped()` bindings, the bindings in `octane.flush`, and the singletons first resolved during a request, which live in the request's sandbox.
- **Resettable**: a persistent service that has a `reset()` method and is referenced by one of your Octane listeners on a request event (`RequestReceived`, `RequestHandled`, `RequestTerminated`, `OperationTerminated`). Igor then checks that `reset()` clears every property the service fills. Implementing `Symfony\Contracts\Service\ResetInterface` is not enough: nothing in Laravel calls it.
- **Controllers**: rebuilt for every request, so their own properties are not checked, but their code (`exit()`, superglobals, process functions…) is still audited. The files declaring closure routes are audited the same way.

**Without Octane** (a custom FrankenPHP worker loop that reuses one application), Igor detects that `laravel/octane` is not installed and switches to the worker model: the same container serves every request, so every `singleton()` and `scoped()` binding persists once resolved, whether or not it was resolved at boot. Only `bind()` services are built per request, and nothing is resettable, since no Octane listener runs. The container and the config repository are also the same for every request, so `StaleDependency` only reports a persistent service keeping the `Request` (the model is written in the service map as `"persistence": "worker"`).

The `Illuminate\` and `Laravel\` namespaces are skipped: Octane resets the framework's own state. If `igor:dump` cannot run, Igor falls back to a standard directory scan. `--no-agent` skips the Laravel detection entirely.

**Package discovery turned off?** If your `composer.json` lists `igor-php/igor-php` (or `*`) under `extra.laravel.dont-discover`, register the provider yourself. Igor is a dev dependency, so register it only when it is installed, for example in `AppServiceProvider::register()`:

```php
if (class_exists(\IgorPhp\Laravel\IgorServiceProvider::class)) {
    $this->app->register(\IgorPhp\Laravel\IgorServiceProvider::class);
}
```

Listing it in `bootstrap/providers.php` also works, as long as the dev dependencies are installed wherever the application boots. Check with `php artisan igor:dump`: it writes `bootstrap/cache/igor_service_map.json`.

### Via Go
```bash
go install github.com/igor-php/igor-php/cmd/igor@latest
```
This installs the binary as `igor`: replace `vendor/bin/igor-php` with `igor` in the commands of this README.

---

## 🛠️ Usage

### 🪄 Quick Start
Igor can automatically detect your project type Symfony and generate a default configuration for you:

```bash
# Initialize igor.json
vendor/bin/igor-php init

# Initialize with a custom name/path
vendor/bin/igor-php init -c custom-igor.json
```

### 🔍 Audit your project
Once initialized (or using defaults), let Igor audit your project:

```bash
# Standard usage
vendor/bin/igor-php .

# Generate a baseline to ignore existing errors
vendor/bin/igor-php --generate-baseline .

# Custom configuration file
vendor/bin/igor-php --config custom-igor.json .
# or shorthand
vendor/bin/igor-php -c custom-igor.json .

# Custom console path, environment and verbose mode
vendor/bin/igor-php --console app/console --env stage --verbose .

# Non-Symfony project or skip Symfony discovery
vendor/bin/igor-php --no-agent .

# Audit a single file
vendor/bin/igor-php src/Service/MyService.php

# Display the installed version
vendor/bin/igor-php --version
```

### 🔌 Editor & IDE Integration

Igor can audit a single file, including unsaved editor content, which is what the PhpStorm plugin relies on. Any editor or tool can use the same flags:

```bash
# Audit the unsaved buffer of a file, piped through standard input
cat src/Service/MyService.php | vendor/bin/igor-php --stdin-filepath src/Service/MyService.php --output json

# Also return baseline-exempt findings, flagged with "ignored": true and their "ignore_reason"
vendor/bin/igor-php --stdin-filepath src/Service/MyService.php --include-ignored --output json < src/Service/MyService.php
```

- **Single-file target**: Passing a file instead of a directory audits only that file. The project root is resolved from the nearest `composer.json`, `bin/console` or `igor.json` (or the host application for files under `vendor/`), so configuration, baselines and Symfony discovery behave as in a full audit.
- **`--stdin-filepath <path>`**: Reads the file content from standard input and audits it as if it were located at `<path>`. An empty input is audited as an empty file; the saved file on disk is never used instead.
- **`--include-ignored`**: Keeps findings exempted by the baseline in the output, marked as ignored with the baseline reason. They do not affect the audit status or exit code.
- In Symfony projects, a single file is only audited if one of its classes backs a shared service (or is a parent class or trait of one), exactly as in a full audit.
- Baseline management flags (`--generate-baseline`, `--check-baseline`, `--prune-baseline`) cannot be combined with a single-file target or `--stdin-filepath`.
- **`rule_id`**: Every finding of `--output json` and `--output llm` carries the stable identifier of its rule (the names of the [rules catalog](#-what-igor-tracks), e.g. `StateMutation`), which tools can rely on instead of the message. GitHub Actions annotations show it as their title.

### 📖 Rule Reference

```bash
vendor/bin/igor-php rule                      # list the rules
vendor/bin/igor-php rule UnsafeStateRestore   # why it leaks in worker mode, the Symfony and Laravel fix, the false positives
```

The reference is the one the [Claude Code plugin](#-claude-code-plugin) and the [MCP server](#-mcp-server) use (`plugins/igor/skills/frankenphp-worker-audit/references/rules.md`), embedded in the binary.

### 🧠 Semantic Explanation Matrix (Diagnostic Mode)
If you want to understand the exact semantics and diagnostic criteria that led Igor to flag or approve a service, you can run the `explain` command:

```bash
# Display diagnostic matrix for all services
vendor/bin/igor-php explain .

# Filter the matrix on a specific class or file name (case-insensitive)
vendor/bin/igor-php explain . SuperService
```

This prints a tabular matrix summarizing which rules (`Static` mutations, `Term` terminators, `Super` globals, or `Leak` closure captures) are triggered on each class, alongside a detailed diagnosis explaining why each class is either safe (`✅ OK`) or dangerous (`❌ KO`):

```text
🔍 Igor Explanation Matrix - Services Audit Diagnoses
=====================================================

+-----------------------------------------+--------+--------+-------+-------+-------+-------------------------+
| Service Class                           | Shared | Static | Term  | Super | Leak  | Verdict                 |
+-----------------------------------------+--------+--------+-------+-------+-------+-------------------------+
| App\Service\StatefulService             | YES    | NO     | NO    | NO    | NO    | ❌ KO (State Mutation)  |
| App\Service\LocalStaticService          | YES    | YES    | NO    | NO    | NO    | ❌ KO (State Poison)    |
| App\Controller\LeakDemoController       | YES    | YES    | YES   | YES   | YES   | ❌ KO (State Poison)    |
| App\Service\TracerLeakDemoService       | YES    | NO     | NO    | NO    | NO    | ✅ OK (Stateless)       |
+-----------------------------------------+--------+--------+-------+-------+-------+-------------------------+
```

It fully loads and respects local and external baselines, allowing you to debug exactly why your active findings occur.

### 🛡️ Baseline Management

In legacy projects or during initial integration, you might want to ignore existing findings to prevent CI pipeline failures and focus on new code. Igor supports baseline files with advanced checking and cleaning commands.

#### 1. Generating a baseline
To create a baseline of all currently detected findings:
```bash
vendor/bin/igor-php --generate-baseline .
```
This generates an `igor-baseline.json` file (or writes to the file path specified by `--baseline`). Each ignored entry has a `reason` field pre-filled with a default comment. We highly encourage developers to document why an exclusion is a false positive or safe rather than just hiding alerts:
```json
{
  "files": {
    "src/Service/MyService.php": [
      {
        "message": "Mutation of state 'static::$cache' in MyService::cache()",
        "line": 42,
        "reason": "TODO: Explain why this state mutation is a false positive or safe"
      }
    ]
  }
}
```

The `line` field tells you where the finding was when the baseline was written. Igor matches an entry by its `message` only, so an entry stays valid when the code above it moves, and a baseline without `line` keeps working.

#### 2. Checking baseline freshness (CI integration)
Over time, files get refactored, fixed, or deleted. To ensure your baseline doesn't become a graveyard of obsolete rules, run the check command:
```bash
vendor/bin/igor-php --check-baseline .
```
- If any baseline entries are **no longer detected** in the scanned files, Igor will report them as stale and exit with **code 1**. Each one is listed as `file:line: message`, with the line the baseline recorded (entries written before the `line` field existed show the file only).
- If the baseline is clean and perfectly up-to-date, it exits with **code 0**.

#### 3. Automatically pruning stale baseline entries
To automatically clean up your baseline by removing all stale/obsolete entries:
```bash
vendor/bin/igor-php --prune-baseline .
```
This will rewrite `igor-baseline.json` (or your custom baseline path) on disk, removing any rules that are no longer active, keeping your configuration neat and relevant.

### Non-Symfony Projects
Igor can also audit standard PHP projects that don't use the Symfony framework. In this case, use the `--no-agent` flag to disable automatic container discovery.

When using Igor without Symfony, you should manually define which directories or vendor packages to audit in your `igor.json`:

```json
{
  "scan_vendors": ["my-company/internal-library"],
  "exclude": ["tests", "Data", "vendor/symfony"]
}
```

> 💡 **Note**: Without Symfony, Igor performs a recursive scan of your project directory (excluding folders in `exclude`). Using `scan_vendors` allows you to force the audit of specific third-party libraries even without the Symfony service map.

### 🌉 Generic Container Bridge (`--container-dump`)

Frameworks with their **own DI container** can give Igor the same signal the Symfony bridge provides: which classes are real **shared services** versus **transient** ones (per-request value objects, per-resolution helpers). Without it, a plain directory scan flags legitimate mutators on immutable-by-design value objects (PSR-7 `Uri`/`Stream`/`Message`, PSR-6 `CacheItem`, …) as state leaks.

Export your container's graph to a framework-agnostic JSON file and pass it with `--container-dump`:

```json
{
  "services": [
    { "class": "App\\Http\\Uri", "shared": false },
    { "class": "App\\Cache\\CacheItem", "shared": false },
    { "class": "App\\Service\\MailService", "shared": true }
  ],
  "aliases": {
    "App\\Contract\\MailerInterface": "App\\Service\\MailService"
  }
}
```

```bash
vendor/bin/igor-php --no-agent --container-dump igor-container.json .
```

By convention, keep `igor-container.json` at the project root, side-by-side with `igor.json`. Any class listed with `"shared": false` is treated as transient and its state mutations are **skipped** — exactly as the Symfony bridge already skips non-shared (prototype) services. Classes marked `"shared": true`, or absent from the file, continue to be audited normally. The optional `"aliases"` map tells Igor which interface FQCN resolves to which concrete class, so reachability ranking can follow calls made through an interface type-hint. You can also set the path in `igor.json` via `"container_dump": "igor-container.json"`.

> 💡 The format is intentionally minimal so **any** framework can produce it (Laravel, Laminas, …). Symfony's `igor_service_map.json` is simply one richer producer of the same idea.
>
> If you **generate** this file from a framework command rather than committing it, a gitignored build path (e.g. `var/igor-container.json`) is also fine — just regenerate it in CI before running Igor, the same way the Symfony agent map is warmed up.

## 🌉 Community Bridges

Igor's core stays framework-agnostic — the Symfony bundle, the Laravel service provider and the generic `--container-dump` contract are all the engine needs. Anyone can ship a thin **bridge** that produces that signal for their own framework. Community-maintained bridges:

| Framework | Bridge | Notes |
|-----------|--------|-------|
| **Waffle** | [waffle-commons](https://github.com/waffle-commons) | Emits a `--container-dump` service map and adopts Igor's `#[WorkerSafe]` attribute for FrankenPHP worker-mode state audits. |

> Maintain a bridge for another framework? Open a PR adding a row — the only contract is the `--container-dump` JSON shape shown above.

## 🧪 See it in Action

Want to understand why Igor is vital for your Worker environment? Check these real-world scenarios from our **Leak Lab**:

| **1. Memory Pressure (The "BOOM" effect)** | **2. Global State Poisoning** |
|:---:|:---:|
| ![Memory Leak Demo](docs/heavy-load.gif) | ![Global State Leak Demo](docs/timezone-poison.gif) |
| *Adding data to a shared service without reset will accumulate in RAM until the worker crashes.* | *Modifying global PHP settings (like timezone) "poisons" the worker thread for all future requests.* |

### 🛡️ Igor's Verdict: Catching them all in < 1s
![Igor Scan Demo](docs/igor-audit.gif)
*Igor identifies all leaks (Static, Stateful, Incomplete Reset) and dangerous global function calls automatically.*

---

### 🧪 Try the Leak Lab yourself!
We've built an **interactive laboratory** using Symfony and FrankenPHP. You can run it locally with Docker and see the memory leaks with your own eyes.

[**Explore the Igor Leak Lab →**](examples/demo-leak/README.md)

Running Laravel? A twin lab built on **Laravel Octane** and FrankenPHP lives in [`examples/demo-leak-laravel/`](examples/demo-leak-laravel/README.md).

---

### Deep Audit Mode (Symfony)
When a Symfony project is detected, Igor combines three layers of discovery to ensure maximum reliability:

1.  **Level 1: Container Services**: Igor audits the files of the shared services registered in the container, plus the parent classes and traits resolved by PHP Reflection. It does **not** blindly scan the whole project directory, to avoid false positives on transient files; that recursive scan is only the fallback when no container can be loaded. Services that Symfony "inlines" for optimization are exported by the Igor Agent (Level 3) as `inlined.*` entries.
2.  **Level 2: Smart Filtering (Composer)**: Igor automatically parses your `composer.json`, `composer.lock`, and `installed.json` to identify all development packages (both direct in `require-dev` and transitive dependencies like `fakerphp/faker`). It automatically excludes any service originating from these packages to reduce noise and focus only on production-ready code.
3.  **Level 3: Igor Agent (Embedded Bundle)**: By enabling the optional PHP bundle, Igor works from your real container instead of guessing. The bundle hooks into the Symfony compilation process to export the exact map of all active shared services.

---

## 🧠 How it Works

### 1. Smart Filtering
Igor inspects your Composer dependencies across `composer.json`, `composer.lock` (`packages-dev`), and `vendor/composer/installed.json` (`dev-package-names`). When it audits your Symfony container, it checks the physical path of each service. If a service is located inside a `vendor/` directory belonging to a direct or transitive dev package (like `phpunit/phpunit`, `symfony/maker-bundle`, or `fakerphp/faker`), Igor will automatically skip it. Packages required by production dependencies are never excluded.

### 2. Igor Agent (The PHP Bundle)
The `IgorPhpBundle` includes a `CompilerPass` that runs every time you clear your Symfony cache (`php bin/console cache:clear`).

> ⚠️ **Important**: You must run `php bin/console cache:clear` whenever you add or modify services in your Symfony project to ensure the Igor Agent map is up-to-date.

- **What it does**: It iterates through the `ContainerBuilder` (including inlined definitions) and extracts, for each service, its class, its `public`/`shared` flags, whether it is resettable (tagged `kernel.reset`: `services_resetter` only resets those, so a bundle service that implements `ResetInterface` without the tag is not resettable) and its injected service dependencies, plus the container aliases (including private ones).
- **The Cache**: It writes this information into a small JSON file: `var/cache/<env>/igor_service_map.json`.
- **The Benefit**: The Go binary reads this file instead of executing the heavy `debug:container` command. This makes the audit launch near-instant, and the map reflects the compiled container, including services added by complex compiler passes or decorators.

#### Example `igor_service_map.json`:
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

### 3. Semantic Return-Type Tracking (Transient Analysis)
To prevent false positives on ephemeral objects (like OpenTelemetry Spans or Transient DTOs) returned by your shared services, Igor transitions from purely lexical checks (guessing based on method names) to **semantic type tracking**:

- **Method Signature Parsing**: On the first call to any method on a service class, Igor locates the class's source file and parses its AST using Tree-Sitter to extract the declared PHP return types (including `self`, `static`, or nullable types) and resolves relative namespaces.
- **Fast O(1) In-Memory Cache**: This extraction runs only once per class. The signatures are stored in a double-keyed in-memory map to guarantee lightning-fast diagnostics with zero disk I/O overhead on subsequent calls.
- **Local Variable Type Propagation**: Igor tracks the types of local variables through assignment operations (e.g. `$span = $this->tracer->makeSpan();`).
- **Transient vs. Shared Evaluation**: Igor then checks if the resolved return type represents a shared singleton service registered in the Symfony container.
  - If the type is **NOT** a shared service (e.g., `Span`), Igor classifies it as a **transient/ephemeral object**.
  - Subsequent mutations on this variable (e.g., `$span->setAttribute('key', 'value')`) are considered **safe** and bypassed, which avoids false positives on request-scoped data.
  - If the return type is indeed a shared service (e.g., a shared `EntityManager`), mutations remain strictly protected.
  - An **interface or abstract class** counts as shared when the container aliases it to a shared service, or when a shared service implements or extends it: a registry declared to return `FactoryInterface` can hand out a shared factory. It is transient only when no shared service has that type (e.g., `AbstractUnicodeString`).

### 4. Call-Site Reachability Ranking
Not every flagged mutator matters equally: a setter on a vendor class might never be called anywhere in your application, while another is hit on every request. Igor ranks findings accordingly:

- **Call-Graph Construction**: While auditing each file, Igor records a call-graph edge for every method call whose receiver resolves to a known class — including `$this->service->method()` chains and internal `$this->otherMethod()` self-calls.
- **BFS from Application Code**: Igor walks this graph starting from every method declared in your own project files (not `vendor/`), following calls transitively (e.g. `Controller::action()` → `Service::doWork()` → `VendorClass::mutate()`).
- **Ranking**: Each finding is tagged `[HIGH]` if its method is reachable from this walk, or `[INFO]` if no call site was found anywhere in the audited codebase. `[HIGH]` findings are printed first within each file so the actionable bugs surface before the noise.

```text
📂 vendor/knp/snappy/src/Knp/Snappy/AbstractGenerator.php
  [VENDOR] [HIGH] Mutation of state 'temporaryFiles' in AbstractGenerator::createTemporaryFile()
  513 | $this->temporaryFiles[] = $filename;

  [VENDOR] [INFO] Mutation of state 'binary' in AbstractGenerator::setBinary()
  275 | $this->binary = $binary;
```

> 💡 **Known limitation**: reachability matching works on exact `Class::Method` pairs. Igor conservatively follows direct and multi-level `extends` chains — a subclass that inherits, but doesn't override, a flagged parent method is linked through to the parent's finding, and an override correctly stops that promotion at the overriding class. It also follows interface aliases from the Symfony agent map or `--container-dump`, so a call through an interface type-hint is linked to the concrete implementation. It does **not** follow traits or magic methods (`__call`, `__get`, etc.), so a call resolved only through one of those still won't be linked through. Treat `[INFO]` as "no call site found *with this analysis*", not an absolute guarantee of dead code.

---

## ⚙️ Configuration

You can customize Igor's behavior by creating an `igor.json` file at the root of your project:

```json
{
  "exclude": ["vendor", "tests", "Entity"],
  "safe_namespaces": ["Symfony\\", "Doctrine\\", "Psr\\", "Twig\\", "ApiPlatform\\", "IgorPhp\\IgorBundle\\"],
  "scan_vendors": ["my-company/internal-bundle"],
  "ignore_vendors": false,
  "baseline": "igor-baseline.json",
  "ignore_external_baseline": false,
  "container_dump": "igor-container.json",
  "console_path": "bin/console",
  "env": "dev",
  "verbose": false
}
```

- **exclude**: List of directories to skip during indexing.
- **safe_namespaces**: Igor will ignore state mutations in classes starting with these prefixes (defaults: `Symfony\`, `Doctrine\`, `Psr\`, `Twig\`, `ApiPlatform\`, `IgorPhp\IgorBundle\`).
- **scan_vendors**: List of sub-directories within `vendor/` to scan recursively.
- **ignore_vendors**: Set to `true` to skip auditing all services located within the `vendor/` directory. Defaults to `false`.
- **baseline**: Path to a baseline file containing findings to ignore. Defaults to `igor-baseline.json` at the project root, which is loaded automatically when present.
- **ignore_external_baseline**: Set to `true` to skip discovering and merging baseline files from external vendor packages. Defaults to `false`.
- **container_dump**: Path to a generic container dump JSON (`{ "services": [ { "class": ..., "shared": bool } ], "aliases": { "Interface": "ConcreteClass" } }`) listing non-shared/transient classes to skip and optional interface-to-implementation aliases for reachability. Equivalent to the `--container-dump` flag.
- **console_path**: Custom path to the Symfony console binary. Defaults to `bin/console`.
- **env**: Symfony environment to use for container analysis. Defaults to `dev`.
- **verbose**: Enable verbose output to see skipped services and reasons. Defaults to `false`.

### 🛡️ Baselines & External Vendor Baselines

When you first adopt Igor, you might want to grandfather in existing technical debt by generating a baseline file:

```bash
# Generate a baseline file (default name: igor-baseline.json)
vendor/bin/igor-php --generate-baseline .
```

Subsequent audits will ignore findings present in this baseline file. If no `baseline` is configured and no `--baseline` flag is passed, Igor automatically loads `igor-baseline.json` from the project root when it exists.

#### Support for External Vendor Baselines
If your project depends on other local packages or vendor dependencies that also manage their technical debt with `igor-php`, Igor will **automatically discover, translate, and merge** their baselines into the audit!

- **Auto-Discovery & Nested Search**: Igor scans all packages inside `vendor/`. If a vendor package contains an `igor.json` with a custom `baseline` path, or has a default `igor-baseline.json` file, Igor automatically detects it. It natively supports configurations located at the package root or in common nested directories (such as `config/`, `config/ci/`, and `.github/`).
- **Container/Docker Absolute Path Fallback**: If an external configuration specifies an absolute baseline path (e.g., `/app/config/ci/igor-baseline.json` from a containerized CI environment) that does not exist on the host machine, Igor dynamically evaluates and resolves the longest matching suffix under the package directory to locate and load the correct file.
- **Path Translation**: Igor translates the relative paths within the vendor baseline (e.g., `src/Service.php` in the package) into the context of the parent project (e.g., `vendor/acme/package1/src/Service.php`).
- **Seamless Merging**: These translated paths are merged on the fly into the active baseline, meaning you won't have to manually copy-paste external baseline entries into your project's baseline!
- **Symlink Support**: If a local vendor package is installed as a symbolic link (e.g., via Composer's `path` repository type under development), Igor automatically detects the symlink, follows its target to discover the baseline, and maps analyzed file paths back to their vendor-relative equivalents (`vendor/acme/my-bundle/...`).

#### 🔍 Debugging Discovered External Baselines
To list all discovered vendor baselines, check their type (regular file vs. symbolic link), and inspect all ignored rules along with their documented reasons, run the debug subcommand:

```bash
vendor/bin/igor-php debug-external-baseline [directory]
```

This will print a clean tree structure of all active external baselines:

```text
🔍 Debugging external baselines for project at: /Users/thomas/projects/my-project

🛡️  Found regular external baseline for package acme/package1 at: /Users/thomas/projects/my-project/vendor/acme/package1/igor-baseline.json (1 files ignored)
🛡️  Found symlinked external baseline for package acme/package3 at: /Users/thomas/projects/local-packages/package3/igor-baseline.json (1 files ignored)
🛡️  Loaded 2 external baseline paths from vendor dependencies.

📋 Summary of loaded baseline files:
   - vendor/acme/package1/src/Service1.php (1 rules ignored)
       • State mutation detected in Service1
           ◦ Reason: Legacy code needing refactor
   - vendor/acme/package3/src/Service3.php (1 rules ignored)
       • State mutation detected in Service3
```

If you want to disable this behavior and only apply your root project's baseline:

```bash
# Ignore baselines from vendor dependencies
vendor/bin/igor-php --ignore-external-baseline .
```

You can also set this permanently in `igor.json`:

```json
{
  "ignore_external_baseline": true
}
```

```text
💡 RECOMMENDATIONS:
  [PROJECT] Since this is your code, you should refactor these services to be stateless
            or implement ResetInterface to clear the state between requests.
  [VENDOR]  This is third-party code. If you can't fix it, consider setting a 'max_requests' limit
            in your Worker configuration (e.g. FrankenPHP) to mitigate memory leaks.
            Determine if the issue is a simple leak or a critical data exchange between requests.
```

---

## 🧠 LLM Review & Triage

Igor can export findings in a structured JSON format and help you triage them using an LLM. This is particularly useful for distinguishing between harmless state (e.g., caches) and dangerous data leaks.

### 1. Frictionless Mode (No API key needed)
Generate a ready-to-use prompt for your favorite LLM (ChatGPT, Claude, etc.):

```bash
# 1. Export the audit to JSON
vendor/bin/igor-php --output llm . > audit.json

# 2. Generate the review prompt
vendor/bin/igor-php review audit.json
```
Igor will create `igor-review-prompt.md`. Simply copy its content into an LLM to get a detailed security analysis and remediation plan.

### 2. Expert Mode (Automatic)
Configure Igor to call an LLM directly by updating your `igor.json`:

#### Option A: Using Gemini CLI (Recommended if installed)
If you have `gemini-cli` installed and configured, Igor can use it directly:
```json
{
  "llm": {
    "provider": "gemini",
    "model": "gemini-1.5-pro"
  }
}
```

#### Option B: Using Ollama (Local LLM)
If you run Ollama locally, Igor can use its OpenAI-compatible endpoint. This is great for privacy, but **please note that triage quality depends heavily on the model size.** Smaller local models (like Llama 3 8B) are significantly less capable than large online models for complex security triage.

```json
{
  "llm": {
    "provider": "ollama",
    "model": "llama3" 
  }
}
```
*Note: Igor defaults the `api_url` to `http://localhost:11434/v1` for Ollama.*

#### Option C: OpenAI-Compatible API
```json
{
  "llm": {
    "provider": "openai",
    "api_url": "https://api.openai.com/v1",
    "api_key_env": "OPENAI_API_KEY",
    "model": "gpt-4o"
  }
}
```

Then run:
```bash
# For Option C, ensure the API key is set
export OPENAI_API_KEY=your_secret_key

vendor/bin/igor-php review audit.json
```
Igor will automatically send the audit to the LLM and save the report to `igor-review.md`.

---

### Selective Ignoring (Comments & Attributes)

#### 1. Line-by-Line Exclusions
If you have a specific line that you know is safe, you can use the `// @igor-ignore` annotation:

```php
// @igor-ignore
$this->cache = $data; // This line will be ignored

$this->counter++; // @igor-ignore - This line too
```

#### 2. Modern Exclusions with PHP 8 Attributes (Recommended)
Instead of line-by-line comments, you can use modern PHP 8 attributes to exclude entire classes, specific methods, or individual properties.

First, import the attribute. It ships with the Composer package and is autoloaded on Symfony and Laravel alike, with no bundle to enable, despite its `IgorBundle` namespace:
```php
use IgorPhp\IgorBundle\Attribute\WorkerSafe;
```

Then decorate your code elements:

*   **Class-level**: Ignore all state leak and mutation findings within the entire class.
    ```php
    #[WorkerSafe(scope: 'boot-time', reason: 'Configuration is frozen after warmup')]
    class MyService {
        // All mutations and state checks inside this class are ignored
    }
    ```

*   **Method-level**: Ignore state mutations occurring inside a specific method.
    ```php
    class MyService {
        #[WorkerSafe]
        public function warmUp() {
            $this->cache = ['foo' => 'bar']; // This mutation is ignored
        }
    }
    ```

*   **Property-level**: Ignore all mutations on a specific property and exclude it from the `ResetInterface` verification. Works flawlessly with both standard and constructor-promoted properties!
    ```php
    class MyService {
        #[WorkerSafe]
        private $cache = []; // Mutations and missing reset checks are ignored
        
        public function __construct(
            #[WorkerSafe]
            private StatefulService $safeService, // Promoted property is safe!
        ) {}
    }
    ```

---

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
- **Keyed cache**: a write to `$this->prop[$key]` or `self::$prop[$key]` whose property is named after a cache (`cache`, `memo`), or that memoizes a computed value with `??=`, is shown with its key. Such caches are usually bounded (keyed by class, format or route), but a key derived from the request (URI, user, query) makes them grow with every request: the key is there to tell them apart.
- The JSON and LLM exports carry the same information in `category` (`cache`, `not-reset`), `property` and `cache_key`.

### 📥 Folded findings: code that never runs during a request

Some services are audited but never run while the worker serves a request. In the CLI output, their findings are folded into one line instead of being listed:

```
ℹ️  71 findings in code that does not run during a request (console, kernel boot, routing loader) — use --show-all to list them
```

| Reason | What is folded |
|---|---|
| `console` | Services tagged `console.command` |
| `profiler` | Services tagged `data_collector` |
| `cache warmer` / `cache clearer` | Services tagged `kernel.cache_warmer` / `kernel.cache_clearer` |
| `routing loader` / `translation loader` | Services tagged `routing.loader` / `translation.loader` |
| `debug` | Decorators (`container.decorator`) whose id starts with `debug.` or whose class starts with `Traceable` |
| `kernel boot` | The Symfony `Kernel` (and `MicroKernelTrait`) methods that build or load the container. `boot()` (which resets the services between requests), `handle()`, `reboot()` and `shutdown()` run in the worker and stay reported. |

- Services are classified by their container tags (exported by `IgorPhpBundle`), not by path. A class that also backs a service running during a request is never folded.
- Folded findings do not count in the summary or the exit code. **`--show-all`** lists them, marked `[OUT OF REQUEST: <reason>]`, and counts them again.
- The JSON and LLM exports always contain every finding, with an `out_of_request` field naming the reason. Baselines are generated from every finding too.
- Dev-mode workers still run the profiler and the debug decorators: use `--show-all` when you audit a worker that serves the dev environment.

---

## 🤖 CI/CD Integration

Igor is designed to work out-of-the-box in your CI pipelines. It will exit with **code 1** if any error is found, effectively stopping your build.

### GitHub Actions support
When running inside GitHub Actions, Igor automatically generates **inline annotations**. This means errors will appear directly in your Pull Request review, right next to the code causing the issue.

<p align="center">
  <img src="assets/review.png" alt="Igor GitHub Review" width="800">
</p>

### GitHub Actions Example

```yaml
name: Static Analysis
on: [push, pull_request]

jobs:
  igor:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4

      - name: Setup PHP
        uses: shivammathur/setup-php@v2
        with:
          php-version: '8.3'

      - name: Install Dependencies
        run: composer install --no-progress --prefer-dist

      - name: Warmup Symfony Cache (for Deep Audit)
        run: php bin/console cache:warmup --env=dev

      - name: Run Igor Audit
        run: vendor/bin/igor-php .
```

---

## 🙏 Credits & Inspirations

- **[Phanalist](https://github.com/denzyldick/phanalist)**: Special thanks to `phanalist` and its rule `E0012` (Stateful Service) which inspired Igor's core mutation detection logic.
- **[Gemini CLI](https://github.com/google/gemini-cli)**: This project was built with the help of Gemini CLI.
- **[FrankenPHP](https://frankenphp.dev/)**: For the amazing server that makes these checks necessary!

---

## 🤝 Contributing

We welcome contributions of all kinds! Please refer to our **[CONTRIBUTING.md](./CONTRIBUTING.md)** guide for instructions on how to set up the project, run tests, and validate your changes using either **native tools** or **Docker**.

---

## 📄 License
MIT
