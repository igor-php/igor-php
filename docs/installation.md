# 🚀 Installation

## 📋 Prerequisites

- **Go 1.26+** and a C toolchain (the tree-sitter parser uses CGO): only required to compile or install the binary from source. The Composer package downloads a prebuilt binary.
- **PHP 8.1+**: Required for the **Deep Audit** mode (Symfony or Laravel). Igor uses PHP Reflection to precisely locate service files within your project and `vendor/` directory. Without PHP, Igor will fall back to a standard directory scan.

## Via Composer (Recommended)
```bash
composer require --dev igor-php/igor-php
```

When running Igor, the included php bootstrapper will download the Go binary of Igor in the version matching the installed composer-package version.  
You can override this behavior by setting the `IGOR_VERSION` environment variable to a version string (i.e. `0.8.9`) to use a specific version or to `latest` to always get the latest version.

In case your `autoload.php` is not in the standard location `vendor/autoload.php` you have to set it via the `IGOR_AUTOLOAD_LOCATION` environment variable.

## Enable the Symfony Bundle (Optional but Recommended)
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

## Laravel Octane (Automatic)
On a Laravel project, Composer's package discovery registers `IgorPhp\Laravel\IgorServiceProvider` for you. It adds an `igor:dump` Artisan command, which Igor runs on every audit to export your container (`bootstrap/cache/igor_service_map.json`). Igor then audits only what **persists in an Octane worker**:

- **Persistent**: the singletons resolved while the worker boots, by a service provider or listed in `octane.warm`. Their dependencies are audited too, since the singleton keeps them.
- **Per request (skipped)**: `bind()` and `scoped()` bindings, the bindings in `octane.flush`, and the singletons first resolved during a request, which live in the request's sandbox.
- **Resettable**: a persistent service that has a `reset()` method and is referenced by one of your Octane listeners on a request event (`RequestReceived`, `RequestHandled`, `RequestTerminated`, `OperationTerminated`). Igor then checks that `reset()` clears every property the service fills. Implementing `Symfony\Contracts\Service\ResetInterface` is not enough: nothing in Laravel calls it.
- **Controllers**: rebuilt for every request, so their own properties are not checked, but their code (`exit()`, superglobals, process functions…) is still audited. The files declaring closure routes are audited the same way.

**Octane is required.** A Laravel application runs in a FrankenPHP worker through Octane, and what persists depends on Octane's sandbox and listeners. When `laravel/octane` is not installed, Igor stops with an error that says how to install it (`composer require laravel/octane && php artisan octane:install --server=frankenphp`), instead of guessing: installing the package is enough for the audit, no server needs to run. To check whether an application is ready for worker mode, install Octane first, then run Igor.

The `Illuminate\` and `Laravel\` namespaces are skipped: Octane resets the framework's own state. A `safe_namespaces` list in `igor.json` replaces them, so the framework itself can be audited (see [Configuration](configuration.md)). If `igor:dump` cannot run for another reason (the application does not boot from the CLI), Igor falls back to a standard directory scan. `--no-agent` skips the Laravel detection entirely.

**Package discovery turned off?** If your `composer.json` lists `igor-php/igor-php` (or `*`) under `extra.laravel.dont-discover`, register the provider yourself. Igor is a dev dependency, so register it only when it is installed, for example in `AppServiceProvider::register()`:

```php
if (class_exists(\IgorPhp\Laravel\IgorServiceProvider::class)) {
    $this->app->register(\IgorPhp\Laravel\IgorServiceProvider::class);
}
```

Listing it in `bootstrap/providers.php` also works, as long as the dev dependencies are installed wherever the application boots. Check with `php artisan igor:dump`: it writes `bootstrap/cache/igor_service_map.json`.

## Via Go
```bash
go install github.com/igor-php/igor-php/cmd/igor@latest
```
This installs the binary as `igor`: replace `vendor/bin/igor-php` with `igor` in the commands of this documentation.

## Non-Symfony Projects
Igor can also audit standard PHP projects that don't use the Symfony framework. In this case, use the `--no-agent` flag to disable automatic container discovery.

When using Igor without Symfony, you should manually define which directories or vendor packages to audit in your `igor.json`:

```json
{
  "scan_vendors": ["my-company/internal-library"],
  "exclude": ["tests", "Data", "vendor/symfony"]
}
```

> 💡 **Note**: Without Symfony, Igor performs a recursive scan of your project directory (excluding folders in `exclude`). Using `scan_vendors` allows you to force the audit of specific third-party libraries even without the Symfony service map.

## 🌉 Generic Container Bridge (`--container-dump`)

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
