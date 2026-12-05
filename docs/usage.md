# 🛠️ Usage

## 🪄 Quick Start
Igor can automatically detect your project type Symfony and generate a default configuration for you:

```bash
# Initialize igor.json
vendor/bin/igor-php init

# Initialize with a custom name/path
vendor/bin/igor-php init -c custom-igor.json
```

## 🔍 Audit your project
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

The audit ends with recommendations, one for your code and one for third-party code:

```text
💡 RECOMMENDATIONS:
  [PROJECT] Since this is your code, you should refactor these services to be stateless
            or implement ResetInterface to clear the state between requests.
  [VENDOR]  This is third-party code. If you can't fix it, consider setting a 'max_requests' limit
            in your Worker configuration (e.g. FrankenPHP) to mitigate memory leaks.
            Determine if the issue is a simple leak or a critical data exchange between requests.
```

## 🔌 Editor & IDE Integration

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
- Igor reads only that file. A [dependency mutation](rules.md#dependency-mutation-detectsingletonmutation) that calls a method declared in another file is a warning here. The full audit reads that method and decides.
- Baseline management flags (`--generate-baseline`, `--check-baseline`, `--prune-baseline`) cannot be combined with a single-file target or `--stdin-filepath`.
- **`rule_id`**: Every finding of `--output json` and `--output llm` carries the stable identifier of its rule (the names of the [rules catalog](rules.md), e.g. `StateMutation`), which tools can rely on instead of the message. GitHub Actions annotations show it as their title.

## 📖 Rule Reference

```bash
vendor/bin/igor-php rule                      # list the rules
vendor/bin/igor-php rule UnsafeStateRestore   # why it leaks in worker mode, the Symfony and Laravel fix, the false positives
```

The reference is the one the [Claude Code plugin](integrations.md#-claude-code-plugin) and the [MCP server](mcp.md) use (`plugins/igor/skills/frankenphp-worker-audit/references/rules.md`), embedded in the binary.

## 🧠 Semantic Explanation Matrix (Diagnostic Mode)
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
