# Contributing to Igor PHP 🧟‍♂️⚡

Thank you for your interest in contributing to **Igor PHP**! We welcome and appreciate all contributions, whether it's fixing bugs, adding new rules, improving documentation, or suggesting features.

To ensure a smooth collaboration, please read and follow these contribution guidelines.

---

## Table of Contents
1. [Reporting Issues](#reporting-issues)
2. [Development Setup](#development-setup)
3. [Project Architecture](#project-architecture)
4. [Testing & Quality Checks](#testing--quality-checks)
5. [Commit Guidelines](#commit-guidelines)
6. [Submitting a Pull Request](#submitting-a-pull-request)

---

## Reporting Issues

Before opening a new issue, please search the existing issues to see if it has already been reported.

- **Bug Reports**: If you find a bug, please use our **Bug Report template**. Be sure to include a minimal, reproducible PHP example that triggers the issue and state the expected vs. actual behavior.
- **Feature Requests**: If you have an idea for an enhancement or a new analysis rule, please use our **Feature Request template** to explain the use case and show target code snippets.

---

## Development Setup

Igor PHP is a hybrid tool: the static analysis engine is written in **Go**, and the Symfony and Laravel container discovery/deep auditing is written in **PHP**.

### Prerequisites

You can develop and run tests either **natively** on your machine or inside **Docker** (recommended if you do not want to install Go or PHP locally).

#### Option A: Native Development (Best IDE support)
- **Go**: 1.26 or higher (see `go.mod`), with a C toolchain since the tree-sitter parser uses CGO.
- **PHP**: 8.1 or higher (required for deep audit and reflection).
- **Composer**: To manage PHP dependencies.

#### Option B: Docker-based Development (Zero local dependencies)
- **Docker**: Installed and running.

### Local Setup
1. Fork the repository on GitHub and clone it locally:
   ```bash
   git clone https://github.com/YOUR_USERNAME/igor-php.git
   cd igor-php
   ```

*Note: The PHP bundle has no third-party vendor dependencies, so no `composer install` is necessary to develop or run the tool natively!*

---

## Project Architecture

Understanding where everything lives will help you make targeted changes:

- `cmd/igor/`: The entry point for the Go command-line tool.
- `internal/analyzer/`: The core static analysis parser and visitor logic. This is where AST traversing and leak detection rules are defined.
- `internal/auditor/`: Logic for invoking the PHP bridge and auditing services.
- `pkg/reporter/`: Formatter for reports (console, JSON, LLM-friendly review).
- `src/php/`: The Symfony Bundle (`IgorPhpBundle`) that compiles container definitions.
- `src/laravel/`: The Laravel service provider and its `igor:dump` command, which export the services that persist in Octane workers.
- `test/fixtures/`: PHP code fixtures used in integration and visitor tests.
- `examples/demo-leak/`: The "Igor Leak Lab", a Docker-based Symfony playground used to demonstrate state pollution and memory leaks in FrankenPHP.
- `examples/demo-leak-laravel/`: The Laravel twin of the Leak Lab, running on Laravel Octane with FrankenPHP workers.

---

## Testing & Quality Checks

We use a standard `Makefile` to simplify local development, testing, and linting.

### 1. Build the Binary
To compile the Go executable:
```bash
make build
```
This builds the `igor` binary under `bin/igor`.

To build and run it on a target path, or to print the `explain` diagnostic matrix:
```bash
make run path=test/fixtures
make explain path=test/fixtures filter=SuperService   # alias: make debug
```

### 2. Run Tests
We have a comprehensive test suite including Go unit tests, AST visitor tests, and integration tests using real PHP fixtures.
```bash
make test
```
*Note: Ensure PHP is available on your path as integration tests call PHP scripts to test reflection and bundle discovery.*

#### Example labs regression test
`TestLabsRegression` (`cmd/igor/labs_regression_test.go`) runs Igor on both example labs (`examples/demo-leak/` and `examples/demo-leak-laravel/`) and compares every finding with a reviewed snapshot in `cmd/igor/testdata/labs/<lab>.golden`. A change to the engine can no longer drop a detected leak, or add a new finding, without failing the test.

- The Symfony lab is audited through its real container: it needs `composer install` and `php bin/console cache:clear` in `examples/demo-leak/` (run `make install` there), with a PHP version its installed dependencies support (PHP >= 8.4 for the committed Symfony 8 lock). Otherwise it is skipped, unless `IGOR_LABS_REQUIRED=1` is set, as in CI and in `make update-labs`.
- The `Symfony compatibility` CI job installs the same lab on Symfony 6.4 and 7.4 (PHP 8.1 to 8.4) and expects the same snapshot, so the bundle keeps working on every Symfony version it supports. To reproduce it locally, run in `examples/demo-leak/`: `composer require --no-update "php:>=8.1" "symfony/console:6.4.*" "symfony/dotenv:6.4.*" "symfony/framework-bundle:6.4.*" "symfony/runtime:6.4.*" "symfony/yaml:6.4.*" && composer update -W && php bin/console cache:clear`, then restore `composer.json` and `composer.lock`.
- The Laravel lab is audited through `php artisan igor:dump`: it needs `composer install` in `examples/demo-leak-laravel/`, with a PHP version its installed dependencies support (PHP >= 8.4 for the committed Laravel 13 lock). The `Laravel compatibility` CI job installs the same lab on Laravel 12 (PHP 8.2 and 8.4) and expects the same snapshot. To reproduce it locally, run in `examples/demo-leak-laravel/`: `composer require --no-update "php:>=8.2" "laravel/framework:^12.0" && composer update -W`, then restore `composer.json` and `composer.lock`.
- When a change in the findings is **intended** (a new rule, a fixed false positive, a new lab experiment), regenerate the snapshots and review the diff in your pull request:
  ```bash
  make update-labs        # or: make docker-update-labs
  ```

#### Regression corpus
The labs are small and synthetic. The regression corpus runs igor on real open-source applications, pinned to a commit in `corpus/projects.json` (Symfony: `symfony/demo`, Part-DB, `api-platform/demo` and Sylius, audited with `ignore_vendors`; Laravel: solidtime on Octane with Inertia and Filament, UNIT3D on Octane with Livewire, and laravel.io with Livewire and Filament), to catch the false positives and missed leaks the labs cannot show:

```bash
make corpus                  # every project
make corpus PROJECT=part-db  # one project
make corpus-update           # rewrite corpus/baseline/ after an intended change
```

For each project, `scripts/corpus.sh` clones it at its commit, runs `composer install --no-scripts`, installs igor from your checkout through a Composer `path` repository (as a user would with `composer require --dev igor-php/igor-php`), builds the service map (`cache:clear` with the bundle registered, on Symfony), and runs the binary built from your checkout. `scripts/corpus-report.php` then:
- checks the **invariants**, which fail the run: igor runs the Deep Audit without error, the Symfony service map holds no `.errored.` placeholder, and no Doctrine entity has a finding;
- compares the **number of findings per rule and severity** with `corpus/baseline/<project>.json`. Locally, a difference is reported, not a failure.

The `Corpus` workflow (`.github/workflows/corpus.yml`) runs it on every pull request, one job per project, with `scripts/corpus.sh --strict`, without cache (Part-DB installs and runs in about a minute on a GitHub runner): there, a difference with the baseline fails the job too. When the change is intended, run `make corpus-update`, commit the baselines and explain the new counts in your pull request, as for the labs snapshots. The job summary shows the table, and the full reports are uploaded as the `corpus-<project>` artifact.

The projects are installed once in `IGOR_CORPUS_DIR` (default `~/.cache/igor-php/corpus`), so only the first run pays for `composer install`; the full report of each run is in `results/` there. It needs `git`, `composer`, `go`, `jq` and `php`: the local PHP runs every project, so run each project with a PHP version its lock accepts: `make corpus PROJECT=part-db` works with PHP 8.4, `api-platform/demo` and laravel.io need PHP 8.5, the corpus installs Sylius for PHP 8.3, and solidtime requires PHP 8.3 exactly, so no single local PHP runs `make corpus` on every project. Each project runs its own code (`composer install`, `cache:clear`): keep them pinned to a commit.

A project entry can also set `"framework": "laravel"`, `setup` commands (`cp .env.example .env`, `php artisan key:generate`, or `composer require laravel/octane:<version>` for a Laravel application without Octane, which igor requires: laravel.io) and `env` variables, for the applications that need them to boot; `root` when the application is in a subdirectory of the repository (`"root": "api"` for `api-platform/demo`); and `php`, the PHP version the `Corpus` workflow installs for it (8.4 by default) when its lock requires another one.

A project that commits no `composer.lock` (Sylius) needs `versions`: a file of `corpus/versions/` with one `package:version` per line, which `scripts/corpus.sh` passes to `composer update --with`. Without it, a new release of a dependency could change the findings and fail the workflow on an unrelated pull request. To move the project to another commit, resolve its dependencies again in a checkout of that commit, with the PHP version of its entry, and rewrite the file:

```bash
composer update --no-install --no-scripts
jq -r '(.packages + .["packages-dev"])[] | "\(.name):\(.version)"' composer.lock | LC_ALL=C sort
```

### 3. Linting
We use `golangci-lint` to maintain Go code quality:
```bash
make lint
```

### 4. Full CI Validation
Before committing or pushing, run the entire local CI suite to ensure everything is correct:
```bash
make ci
```
This command runs `build`, `test`, and `lint` in sequence.

---

### Docker Alternative (Zero Local Dependencies)

If you choose **Option B (Docker)** during setup, you can build, test, and lint the codebase without having Go, PHP, or any other compilation tools installed on your host system:

* **Build the Docker Dev Image:**
  ```bash
  make docker-build
  ```
* **Run Tests inside Docker:**
  ```bash
  make docker-test
  ```
* **Run the Go Linter inside Docker:**
  ```bash
  make docker-lint
  ```
* **Run full CI validation inside Docker:**
  ```bash
  make docker-ci
  ```
* **Run the linter binary on a target path inside Docker:**
  ```bash
  make docker-run path=test/fixtures
  ```
* **Print the `explain` diagnostic matrix inside Docker:**
  ```bash
  make docker-explain path=test/fixtures filter=SuperService   # alias: make docker-debug
  ```

*Note: The Docker environment mounts caching volumes (`igor-go-cache`, `igor-go-mod`, `igor-golangci-cache`) under the hood so subsequent container runs are extremely fast.*

---

## Commit Guidelines

We follow the [Conventional Commits](https://www.conventionalcommits.org/) specification for clear and structured history.

Format: `<type>(<scope>): <description>`

Common types:
- `feat`: A new analysis rule or CLI feature.
- `fix`: A bug fix (e.g. false positive resolution, parsing error fix).
- `docs`: Documentation updates.
- `test`: Adding or correcting tests.
- `chore`: Maintenance tasks, dependencies updates.

Example:
```bash
feat(analyzer): detect local static variable assignment
fix(reporter): handle empty lines in CLI output formatting
```

---

## Submitting a Pull Request

1. Create a descriptive branch from `main`:
   ```bash
   git checkout -b feat/my-awesome-feature
   ```
2. Implement your changes and add corresponding tests:
   - Add a new PHP fixture under `test/fixtures/` and update the visitor or integration tests.
   - **If you are adding a new analysis rule**, ideally update our "Igor Leak Lab" laboratory under `examples/demo-leak/` (including services, the controller, and instructions) to demonstrate the issue in action.
3. Run `make ci` and fix any test failures or linter warnings.
4. Push your branch to your fork:
   ```bash
   git push -u origin HEAD
   ```
5. Open a Pull Request against the upstream repository.
6. Fill in the **Pull Request Template** with the required details.

Thank you again for helping make Igor PHP safer and faster! 🧟‍♂️⚡
