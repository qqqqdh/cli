---
name: learn
description: >
  Extract a repeatable procedure from a successful session into a SKILL.md
  draft with inputs, decision rules and checks. Masks secrets before review
  and reuses skill-creator rules. Use for "스킬로 만들어줘", "절차 저장",
  "다음에도 이렇게", "learn", "extract skill".
argument-hint: "[skill name or workflow to capture]"
---

# Learn

Target workflow: $ARGUMENTS

Do not save any file until the user reviews the masked draft.

1. **Gather facts.** Inspect only successful steps from this session or verified logs: required inputs, branching or decision criteria, exact tools or commands, and the checks that proved success. Drop dead ends unless they are explicit warnings.
2. **Draft with `skill-creator` shape.** Pick a kebab-case name (2-48 chars, avoiding reserved device names) and target path (`~/.ollacode/skills/<name>/SKILL.md` for personal or `.ollacode/skills/<name>/SKILL.md` for this project). Keep the draft under ~60 lines with YAML frontmatter (`name`, `description` with Korean and English triggers, `argument-hint`), numbered imperative steps, and an output contract.
3. **Check collisions.** Run `/skills` or search existing skills for the chosen name. If a user, project or builtin skill already uses it, warn which source wins and suggest a distinct name.
4. **Mask sensitive data.** Before showing the draft:
   - Replace values matching Vault entries or environment variables with `[masked]`.
   - Replace API keys, tokens, passwords, private keys and high-entropy long strings with `[masked]`.
   - Replace user home paths with `~`, and internal hosts, account names and e-mail addresses with generic labels.
   - Report the count of masked items by kind.
5. **Review and save.** Show the full masked draft, target path and masked counts. Write with `write_file` only after explicit user approval, then tell the user to run `/skills reload` and test `/<name>`.

Report: proposed name and path, collision check, masked item counts by kind, and the full `SKILL.md` draft ready for review.
