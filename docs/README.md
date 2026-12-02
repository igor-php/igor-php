# 📚 Igor-Php Documentation

`igor-php` is a static linter that prepares **Symfony** and **Laravel Octane** applications for **FrankenPHP** worker mode. New here? Start with the [project README](../README.md), then [Installation](installation.md).

## Getting started

| Guide | What you will find |
| :--- | :--- |
| [Installation](installation.md) | Composer, the Symfony bundle, Laravel Octane, the Go binary, non-Symfony projects, `--container-dump` and community bridges |
| [Usage](usage.md) | The audit commands, single-file and stdin audits for editors, `igor-php rule`, the `explain` matrix |
| [What Igor Tracks](rules.md) | The rules catalog: every pattern Igor reports, its impact level and a code example, plus the writes it knows are safe |

## Tuning the audit

| Guide | What you will find |
| :--- | :--- |
| [Configuration](configuration.md) | `igor.json`, `// @igor-ignore` and the `#[WorkerSafe]` attribute |
| [Baseline](baseline.md) | Generating, checking and pruning a baseline, baselines shipped by vendor packages |
| [How it Works](how-it-works.md) | Deep Audit, the Igor Agent, return-type tracking, reachability ranking, grouped and folded findings |

## Integrations

| Guide | What you will find |
| :--- | :--- |
| [Editor & Agent Integrations](integrations.md) | The PhpStorm plugin and the Claude Code plugin |
| [MCP Server](mcp.md) | `igor-php mcp` for Cursor, VS Code, Codex and any agent that speaks MCP |
| [LLM Review & Triage](llm-review.md) | Triage the findings with Gemini, Ollama or an OpenAI-compatible API |
| [CI/CD Integration](ci.md) | Exit codes, GitHub Actions annotations and a workflow example |

Want to see the leaks first? Run the [Symfony Leak Lab](../examples/demo-leak/README.md) or its [Laravel Octane twin](../examples/demo-leak-laravel/README.md).
