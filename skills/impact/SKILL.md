---
name: impact
description: >
  Before changing code, find what the change touches: callers, tests, config,
  public APIs and docs. Separates confirmed references from guesses and lists
  the checks to run first. Read-only. Use for "영향 범위", "이거 바꾸면 어디가
  깨져", "impact", "blast radius", "what calls this".
argument-hint: "<function, file or planned change>"
---

# Impact

Planned change: $ARGUMENTS

Read only. Do not edit, format or run anything that writes files.

1. **Pin the target.** Name the exact symbols, files or settings that will change. If the request is vague, list the candidates and ask which one.
2. **Find direct references.** Use code navigation or search for every definition, call, import, embed, reflection or string lookup of each target. Search the exact name and likely aliases (exported name, JSON key, command name, config key).
3. **Follow one level out.** For each caller, note whether it exposes the target further: public API, command, network or file format, another package. Stop expanding once a path only reaches tests or local helpers.
4. **Find the guards.** List tests that exercise the target or its callers, and parity, snapshot or contract tests that compare outputs. Note code with no test.
5. **Check outside code.** Config defaults, docs, scripts, CI files, other language ports (for example JS and Go versions of the same feature) and stored data that a format change would break.
6. **Separate evidence.** Mark each item confirmed (file:line seen) or inferred (name match, dynamic call, not opened). Say what you could not search.

Report: the target, a table of affected places (file:line · kind · confirmed/inferred · why it matters), the tests to run first with their commands, and the risks that no test covers.
