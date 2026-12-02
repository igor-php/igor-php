# 🔌 Editor & Agent Integrations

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

## 🤖 Claude Code Plugin

Let Claude Code audit your project for worker mode and fix what Igor finds:

```text
/plugin marketplace add igor-php/igor-php
/plugin install igor@igor-php
```

Then ask *"audit my project for FrankenPHP worker mode"*, or run `/igor:audit`. Claude installs Igor if needed (and registers the Symfony bundle; on Laravel there is nothing to register), runs the audit, sorts the findings (reachable leaks first, boot-time and vendor code apart), fixes one service at a time with the Symfony or Laravel remedy, re-audits each file, and only accepts a finding with a written reason (`#[WorkerSafe]`, baseline).

- **`/igor:watch on`**: from then on, every PHP file Claude edits is audited and the findings on the lines it just wrote are handed back to it, so a leak is fixed before it lands. It informs, never blocks.
- **`igor-triage` agent**: sorts a large audit (real leak, bounded cache, false positive) without filling the conversation.

The skill follows the open Agent Skills format, so `plugins/igor/skills/frankenphp-worker-audit/` also works in other agents that read it. Details in [`plugins/igor/README.md`](../plugins/igor/README.md).

Any other agent that speaks MCP can use the [MCP server](mcp.md). To call Igor from your own editor or tool, see [Editor & IDE Integration](usage.md#-editor--ide-integration).
