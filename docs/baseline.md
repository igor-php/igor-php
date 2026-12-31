# 🛡️ Baseline

In legacy projects or during initial integration, you might want to ignore existing findings to prevent CI pipeline failures and focus on new code. Igor supports baseline files with advanced checking and cleaning commands.

## 1. Generating a baseline
To create a baseline of the findings the audit currently reports:
```bash
vendor/bin/igor-php --generate-baseline .
```
This generates an `igor-baseline.json` file (or writes to the file path specified by `--baseline`). Each ignored entry has a `reason` field pre-filled with a default comment. We highly encourage developers to document why an exclusion is a false positive or safe rather than just hiding alerts:
```json
{
  "files": {
    "src/Service/MyService.php": [
      {
        "rule_id": "StateMutation",
        "message": "Mutation of state 'static::$cache' in MyService::cache()",
        "line": 42,
        "reason": "TODO: Explain why this state mutation is a false positive or safe"
      }
    ]
  }
}
```

The `rule_id` field names the rule that reported the finding (run `vendor/bin/igor-php rule <RuleId>` to read about it), and the `line` field tells you where the finding was when the baseline was written. Igor matches an entry by its `message` only, so an entry stays valid when the code above it moves, and a baseline without `rule_id` or `line` keeps working.

Out-of-request findings (console commands, cache warmers, profiler data collectors, kernel container-building methods) are folded by default during CLI runs and omitted by `--generate-baseline`; pass `--show-all` alongside `--generate-baseline` if you also want to record them. Igor prints how many it left out.

Use the same option for the baseline and for the audit: with a baseline generated without `--show-all`, an audit run with `--show-all` reports the out-of-request findings again and can fail on them. `--output json` and `--output llm` always list them, marked with `out_of_request`.

Subsequent audits will ignore findings present in this baseline file. If no `baseline` is configured and no `--baseline` flag is passed, Igor automatically loads `igor-baseline.json` from the project root when it exists.

## 2. Checking baseline freshness (CI integration)
Over time, files get refactored, fixed, or deleted. To ensure your baseline doesn't become a graveyard of obsolete rules, run the check command:
```bash
vendor/bin/igor-php --check-baseline .
```
- If any baseline entries are **no longer detected** in the scanned files, Igor will report them as stale and exit with **code 1**. Each one is listed as `file:line: message`, with the line the baseline recorded (entries written before the `line` field existed show the file only).
- If the baseline is clean and perfectly up-to-date, it exits with **code 0**.

## 3. Automatically pruning stale baseline entries
To automatically clean up your baseline by removing all stale/obsolete entries:
```bash
vendor/bin/igor-php --prune-baseline .
```
This will rewrite `igor-baseline.json` (or your custom baseline path) on disk, removing any rules that are no longer active, keeping your configuration neat and relevant.

## Findings settled where the write happens
Igor drops a [`DetectSingletonMutation`](rules.md#dependency-mutation-detectsingletonmutation) finding when the write the call leads to is already dealt with in the class that makes it. A baseline entry counts: once the `StateMutation` of a service is in the baseline, igor no longer reports the calls that reach that write, in any class. `@igor-ignore` and `#[WorkerSafe]` on the write have the same effect.

One entry therefore accepts the write for all its callers. Give it a `reason` that holds for every one of them.

After upgrading to a version of igor that reads the called method, the entries of the call sites it no longer reports are stale, and `--check-baseline` exits with code 1. Run `--prune-baseline` once and commit the result.

## Support for External Vendor Baselines
If your project depends on other local packages or vendor dependencies that also manage their technical debt with `igor-php`, Igor will **automatically discover, translate, and merge** their baselines into the audit!

- **Auto-Discovery & Nested Search**: Igor scans all packages inside `vendor/`. If a vendor package contains an `igor.json` with a custom `baseline` path, or has a default `igor-baseline.json` file, Igor automatically detects it. It natively supports configurations located at the package root or in common nested directories (such as `config/`, `config/ci/`, and `.github/`).
- **Container/Docker Absolute Path Fallback**: If an external configuration specifies an absolute baseline path (e.g., `/app/config/ci/igor-baseline.json` from a containerized CI environment) that does not exist on the host machine, Igor dynamically evaluates and resolves the longest matching suffix under the package directory to locate and load the correct file.
- **Path Translation**: Igor translates the relative paths within the vendor baseline (e.g., `src/Service.php` in the package) into the context of the parent project (e.g., `vendor/acme/package1/src/Service.php`).
- **Seamless Merging**: These translated paths are merged on the fly into the active baseline, meaning you won't have to manually copy-paste external baseline entries into your project's baseline!
- **Symlink Support**: If a local vendor package is installed as a symbolic link (e.g., via Composer's `path` repository type under development), Igor automatically detects the symlink, follows its target to discover the baseline, and maps analyzed file paths back to their vendor-relative equivalents (`vendor/acme/my-bundle/...`). `--generate-baseline` writes the same paths, so the baseline of an application that installs the packages of its monorepo this way applies to the next audits.

## 🔍 Debugging Discovered External Baselines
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
