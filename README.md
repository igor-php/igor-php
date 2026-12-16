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
- **🎯 Reachability Ranking**: Walks the call graph from the request entry points (on Symfony: controllers, kernel event listeners and subscribers, security authenticators and voters, Twig extensions and runtimes, Messenger handlers and middlewares, through decorators; on Laravel: controllers, middlewares, event listeners and queued jobs; elsewhere: your application code). Findings reached from one are tagged `[HIGH request]`, `[HIGH messenger]` or `[HIGH queue]`, name the entry point, and surface first. Reachability only promotes: a finding it does not reach keeps its level.
- **🎯 Selective Ignore**: Skip specific lines using the `// @igor-ignore` comment, or target entire classes, methods, and properties using modern **PHP 8 Attributes** (`#[WorkerSafe]`).
- **🌉 Framework-Agnostic Bridge**: Not on Symfony or Laravel? Feed Igor your container's service graph via `--container-dump <file.json>` so it skips transient (non-shared) value objects and per-request helpers — the same precision the Symfony bridge gives, for **any** framework (Laminas, …).

---

## 🚀 Installation

```bash
composer require --dev igor-php/igor-php
```

Igor needs **PHP 8.1+**. On Symfony, enable the bundle for a precise audit; on Laravel Octane there is nothing to register. See [Installation](docs/installation.md) for the bundle, Laravel, the Go binary and other frameworks.

## 🪄 Quick Start

```bash
# Initialize igor.json
vendor/bin/igor-php init

# Audit your project
vendor/bin/igor-php .
```

Every command and flag is in [Usage](docs/usage.md).

![Igor Scan Demo](docs/igor-audit.gif)

Want to see the leaks with your own eyes? Run the [**Igor Leak Lab**](examples/demo-leak/README.md) (Symfony) or its [Laravel Octane twin](examples/demo-leak-laravel/README.md) locally with Docker.

---

## 📚 Documentation

The guides live in [`docs/`](docs/README.md):

| Guide | What you will find |
| :--- | :--- |
| [What Igor Tracks](docs/rules.md) | The rules catalog: every pattern Igor reports, its impact level and a code example, plus the writes it knows are safe |
| [Installation](docs/installation.md) | Composer, the Symfony bundle, Laravel Octane, the Go binary, non-Symfony projects, `--container-dump` and community bridges |
| [Usage](docs/usage.md) | The audit commands, single-file and stdin audits for editors, `igor-php rule`, the `explain` matrix |
| [Configuration](docs/configuration.md) | `igor.json`, `// @igor-ignore` and the `#[WorkerSafe]` attribute |
| [Baseline](docs/baseline.md) | Generating, checking and pruning a baseline, baselines shipped by vendor packages |
| [How it Works](docs/how-it-works.md) | Deep Audit, the Igor Agent, return-type tracking, reachability ranking, grouped and folded findings |
| [Editor & Agent Integrations](docs/integrations.md) | The PhpStorm plugin and the Claude Code plugin |
| [MCP Server](docs/mcp.md) | `igor-php mcp` for Cursor, VS Code, Codex and any agent that speaks MCP |
| [LLM Review & Triage](docs/llm-review.md) | Triage the findings with Gemini, Ollama or an OpenAI-compatible API |
| [CI/CD Integration](docs/ci.md) | Exit codes, GitHub Actions annotations and a workflow example |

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
