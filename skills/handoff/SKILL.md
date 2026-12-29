---
name: handoff
description: >
  Write a handoff note so another model or session can continue this work
  without re-explaining: goal, constraints, base commit, changed files, failed
  approaches, test results and next steps. Secrets are masked. Nothing is sent
  anywhere. Use for "인수인계", "다른 모델로 넘기기", "이어서 할 수 있게 정리",
  "handoff", "summarize for the next agent".
argument-hint: "[focus or file path to save]"
---

# Handoff

Focus: $ARGUMENTS

Write the note from facts you can check now. Do not send it to another model, provider, MCP server or URL. The user decides where it goes.

1. **Current state.** Run `git status --short`, `git log -1 --format=%H` and `git diff --stat`. Record the branch, the full base commit and every changed or untracked file that belongs to this task.
2. **Goal and limits.** State the goal, the agreed scope, the files that must not change and decisions already made with the user.
3. **What was tried.** List approaches that failed with the reason and the evidence (command and error line). List what works and how it was verified.
4. **Checks.** For each test or command run: command, result, date. Mark checks that were not run.
5. **Next steps.** Ordered, each small enough to start without asking. Note open questions for the user.
6. **Mask before showing.** Replace with `[masked]`: API keys, tokens, passwords, private keys, values that look like credentials, and environment variable values. Replace the user's home path with `~`, and internal hosts, account names and e-mail addresses with a generic label. Say how many items you masked by kind.

Show the note in the reply. Save it only if the user gave a file path, and only inside the project or a folder the user named. Tell the user to review it before pasting it into another tool.

Note format: `## 목표` · `## 기준` (branch, commit, changed files) · `## 결정 사항` · `## 시도와 결과` · `## 검사` · `## 다음 작업` · `## 확인 필요`.
