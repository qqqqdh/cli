---
name: replay
description: >
  Pin an intermittent or cross-session bug into a clean, isolated reproduction:
  app version, initial state, minimal steps, expected vs observed output with
  sensitive inputs masked. Hands root-cause analysis to debug. Use for "재현
  정리", "다른 세션에서 재현", "버그 재현서", "replay", "repro steps".
argument-hint: "<symptom, failing test or session context>"
---

# Replay

Symptom to capture: $ARGUMENTS

Do not modify product code or commit anything. Root-cause analysis belongs to the `debug` skill after reproduction is pinned.

1. **Pin environment.** Record app and tool versions, OS, branch, full commit SHA (`git rev-parse HEAD`), `git status --short`, and SHA-256 of relevant uncommitted files.
2. **Capture initial state and steps.** Write the smallest sequence of inputs, flags, config and commands that triggers the symptom, along with exact expected vs observed output.
3. **Mask and replace sensitive inputs.** Replace Vault values, environment variables, credentials, tokens, private keys and high-entropy strings with synthetic fixtures; generalize home paths (`~`), internal hosts, accounts and e-mail addresses. Report masked item counts by kind.
4. **Verify in isolation.** Run the exact recorded steps in a fresh temporary directory or isolated home/worktree without mutating project or user files. Confirm whether the same symptom reproduces and quote the key error lines. If it does not reproduce, state what differed.
5. **Hand off to `debug`.** Once verified, summarize the reproduction packet so another session or `/debug` can start immediately without re-discovery.

Report: environment table, initial state, numbered repro steps, expected vs observed output, isolation run result (reproduced / not reproduced + raw lines), masked counts by kind, and next command for `/debug`.
