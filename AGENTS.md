# igor-php 🧟‍♂️⚡

`igor-php` is an ultra-fast static linter written in **Go** that prepares **Symfony** and **Laravel Octane** applications for the persistent memory model of **FrankenPHP Workers** by checking shared services and detecting state pollution or memory leaks.

---

## 📖 Reference Documents & Guidelines

As an AI agent, you **must** read, understand, and strictly adhere to the standards and processes defined in these key documentation files:
- **`README.md`**: Contains the pitch, the quick start and the index of the guides.
- **`docs/`**: The guides, one topic per file, indexed by `docs/README.md`: `rules.md` (the rules catalog), `installation.md`, `usage.md`, `configuration.md` (`igor.json`), `baseline.md`, `how-it-works.md`, `integrations.md`, `mcp.md`, `llm-review.md`, `ci.md`.
- **`CONTRIBUTING.md`**: Outlines the developer prerequisites, repository architecture, test suite execution steps, and local setup guidelines.
- **`Makefile`**: Defines all standard commands for compiling (`make build`), running tests (`make test`), linting (`make lint`), and executing the full local validation pipeline (`make ci`).
- **`.github/pull_request_template.md`**: The mandatory schema and checklist that must be used when drafting any Pull Request descriptions.
- **`.github/ISSUE_TEMPLATE/`**: The structured templates for raising bug reports or proposing new feature rules.

---

## 🛠 Stack & Architecture

- **Go**: 1.26+ (see `go.mod`; the main static analysis engine and CLI tool, built with CGO for tree-sitter).
- **PHP**: 8.1+ (Used for the container discovery bundle and deep audit/reflection to resolve service classes).
- **Framework Integration**: Symfony 6.4/7.0/8.0+ support via a lightweight custom PHP bundle (`IgorPhpBundle`), which runs with zero third-party dependencies.
- **Laravel Integration**: Laravel 12/13 with Octane 2 via `IgorServiceProvider` (`php artisan igor:dump`), also dependency-free. CI audits both example labs on every supported Symfony and Laravel version.

---

## 📂 Key Components & File Paths

- **CLI Entry point**: `cmd/igor/main.go`
- **MCP Server**: `cmd/igor/mcp.go` (`igor mcp`: stdio server on the official Go SDK, read-only tools over a project loaded once) `cmd/igor/mcp_version.go` (latest release from Packagist, cached for a day, and the update command to propose) and `cmd/igor/mcp_baseline.go` (baseline tools, left out by `--read-only`). The Claude Code plugin starts it through `plugins/igor/.mcp.json` and `plugins/igor/mcp/igor-mcp.php`.
- **AST Visitor & Detection Rules**: `internal/analyzer/visitor.go` (traverses PHP AST nodes to flag mutations, static state, execution terminators, superglobals, and closure leaks).
- **Framework Bridge**: `internal/auditor/bridge.go` (`FrameworkBridge`, what the auditor and the CLI know of the framework: container, class files, shared / excluded lookups). `SymfonyBridge` and `LaravelBridge` implement it over the same service map format.
- **Symfony Service Finder**: `internal/auditor/symfony.go` and `internal/auditor/find_class_files.php` (calls Symfony commands to dump container configuration).
- **Symfony Discovery Bundle**: `src/php/IgorPhpBundle.php` and `src/php/DependencyInjection/Compiler/IgorDiscoveryPass.php`.
- **Laravel Service Finder**: `internal/auditor/laravel.go` (detects `artisan` and runs `php artisan igor:dump`).
- **Laravel Discovery Provider**: `src/laravel/IgorServiceProvider.php` and `src/laravel/ServiceMapBuilder.php` (exports the services that persist in Octane workers).
- **Local Lab Playground**: `examples/demo-leak/` (the Docker-based Symfony playground for simulating leaks in persistent memory).
- **Laravel Lab Playground**: `examples/demo-leak-laravel/` (the same lab on Laravel Octane + FrankenPHP).
- **Claude Code Plugin**: `plugins/igor/` (skill `frankenphp-worker-audit`, `/igor:audit`, `/igor:watch`, the `PostToolUse` hook `hooks/igor-check.php`), published by `.claude-plugin/marketplace.json`.

---

## 🧪 Testing Strategy

- **Go Test Suite**: Unit, visitor, and integration tests can be run using `make test` or `go test ./...` (or **`make docker-test`** inside Docker, which is **highly preferred** to guarantee a clean environment).
- **PHP Fixtures**: Static code fixtures used in integration and visitor tests are located in `test/fixtures/`.
- **Formatting & Linting**: Run `make lint` to execute `golangci-lint` (or **`make docker-lint`** inside Docker, which is **highly preferred**).
- **Full local CI loop**: `make ci` (or **`make docker-ci`** inside Docker, which is **highly preferred**) executes `build`, `test`, and `lint` in sequence.
- **Labs Regression Snapshots**: `TestLabsRegression` (`cmd/igor/labs_regression_test.go`) compares the findings on both example labs with `cmd/igor/testdata/labs/*.golden`. After an intended change in the findings, regenerate them with `make update-labs` (or **`make docker-update-labs`**) and review the diff.

---

## 💡 Guidelines for Agents

### 1. Adding a New Static Analysis Rule
- Define the node matching and analysis logic inside `internal/analyzer/visitor.go`, or in its own file of `internal/analyzer/` when the rule needs more than a few functions (`temp_file.go`, `keyed_cache.go`), called from the visitor.
- Create a new PHP file under `test/fixtures/` demonstrating the correct detection and ignore cases.
- Update `internal/analyzer/visitor_test.go` or `cmd/igor/integration_test.go` with your test assertions using the new fixture.
- Give the rule a stable identifier: a `Rule*` constant in `pkg/symbol/models.go`, added to `symbol.Rules` and passed to `addFinding` (it becomes `rule_id` in the JSON output). `TestEveryFindingHasARuleID` fails on a finding without one.
- Add the rule to the catalog in `docs/rules.md` (a row in the summary table and a `### <Name> (<RuleId>)` section, the identifier in backticks) and give it a section (`## <RuleId>`: messages, why, fix, false positives) in `plugins/igor/skills/frankenphp-worker-audit/references/rules.md`, which `igor rule <RuleId>` prints. `TestAgentPluginCoversEveryRule` and `TestEveryRuleHasADoc` fail otherwise.
- **Ideally**, update the Docker laboratory under `examples/demo-leak/` (services, controller, and instructions) to showcase this new pattern and its impacts under persistent FrankenPHP worker runtime.

### 2. No External PHP Dependencies
- The Symfony Bundle under `src/php/` must remain dependency-free.
- Its `composer.json` should only require `"php": ">=8.1"`. Never add third-party PHP packages to `require`.

### 3. Local Verification
- **Always prioritize executing tests and CI loops inside Docker.** Always run **`make docker-ci`** (or `make docker-test` / `make docker-lint`) before suggesting or committing changes to ensure formatting, linting, and Go/PHP integration tests pass flawlessly in a consistent environment.
