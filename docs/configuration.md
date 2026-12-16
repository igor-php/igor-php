# ⚙️ Configuration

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
- **safe_namespaces**: Igor will ignore state mutations in classes starting with these prefixes (defaults: `Symfony\`, `Doctrine\`, `Psr\`, `Twig\`, `ApiPlatform\`, `IgorPhp\IgorBundle\`, plus `Illuminate\` and `Laravel\` on a Laravel project). A list set here, even empty, replaces all of them, the Laravel ones included: to audit the framework itself, keep only what you trust, for example `["Psr\\"]`, or `[]` to audit everything. `igor init` writes the Laravel ones into the file on a Laravel project.
- **scan_vendors**: List of sub-directories within `vendor/` to scan recursively.
- **ignore_vendors**: Set to `true` to skip auditing all services located within the `vendor/` directory. Defaults to `false`.
- **baseline**: Path to a baseline file containing findings to ignore. Defaults to `igor-baseline.json` at the project root, which is loaded automatically when present.
- **ignore_external_baseline**: Set to `true` to skip discovering and merging baseline files from external vendor packages. Defaults to `false`.
- **container_dump**: Path to a generic container dump JSON (`{ "services": [ { "class": ..., "shared": bool } ], "aliases": { "Interface": "ConcreteClass" } }`) listing non-shared/transient classes to skip and optional interface-to-implementation aliases for reachability. Equivalent to the `--container-dump` flag.
- **console_path**: Custom path to the Symfony console binary. Defaults to `bin/console`.
- **env**: Symfony environment to use for container analysis. Defaults to `dev`.
- **verbose**: Enable verbose output to see skipped services and reasons. Defaults to `false`.

If `igor.json` is not valid JSON, or the file given with `-c` cannot be read, Igor prints a warning on stderr and runs with the defaults.

Baseline files have their own page: [Baseline](baseline.md).

## Selective Ignoring (Comments & Attributes)

### 1. Line-by-Line Exclusions
If you have a specific line that you know is safe, you can use the `// @igor-ignore` annotation:

```php
// @igor-ignore
$this->cache = $data; // This line will be ignored

$this->counter++; // @igor-ignore - This line too
```

### 2. Modern Exclusions with PHP 8 Attributes (Recommended)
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

    On a method given a closure, the attribute also vouches that the method only calls it: `DetectClosureStateLeak` drops its finding at every call site, subclasses inheriting the method included. A closure that igor can prove the method stores is still reported.
    ```php
    abstract class AbstractManager {
        #[WorkerSafe(reason: 'Calls the callback inside EntityManager::wrapInTransaction() and returns')]
        public function wrapInTransaction(callable $callback): mixed {
            return $this->getEntityManager()->wrapInTransaction($callback);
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
