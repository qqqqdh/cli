---
name: prove
description: >
  Turn a "done" claim into evidence: run each check, record command, expected
  and actual result, and mark every requirement passed, failed or unverified.
  Use for "증명해줘", "검증 근거", "정말 됐어?", "prove it", "show evidence".
argument-hint: "<requirements or change to verify>"
---

# Prove

Claim to verify: $ARGUMENTS

1. **List requirements.** Split the claim into checkable requirements. If the claim is vague, ask which behaviour must hold before running anything.
2. **Pin the target.** Record the branch, commit and `git status --short`. For uncommitted work, record SHA-256 of the files under test.
3. **Check each requirement.** Run the smallest command that shows it (test, build, script, request). Write the expected result before you run it. Never edit code or tests to make a check pass.
4. **Bug fixes.** Show the failure before the fix and the same command passing after it. If the old state cannot be reproduced, say so.
5. **Keep raw output.** Quote the relevant lines of each log. Mask secrets, tokens and personal paths.
6. **Classify.** Passed only when the actual output matches the expectation. Failed when it differs. Unverified when the check could not run (missing tool, account, OS, cost). Never count agreement between models as a pass.

Report a table with one row per requirement: requirement · command · expected · actual · result. End with the environment (OS, tool versions), anything left unverified and how to verify it.
