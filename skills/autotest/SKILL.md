---
name: autotest
description: >
  Run a real end-to-end user flow against a local or test server with synthetic
  data, verify visible or persisted results, report the failing step and
  re-verify after fixes. Never touches production services or real accounts.
  Use for "자동 테스트", "흐름 검증", "실제 화면 검증", "autotest", "e2e flow".
argument-hint: "<user flow and local/test URL>"
---

# Autotest

Flow to verify: $ARGUMENTS

Never connect to production services, live customer data or real user accounts. Stop and ask if the target looks like production.

1. **Confirm test boundary.** Verify the target is a local or dedicated test server and list the exact steps of one user flow plus the expected UI, HTTP or persisted state at each step.
2. **Prepare isolated test data.** Use synthetic fixtures only. If the flow needs a temporary test account or token, store it in Vault for the run and never print raw credentials in logs or reports.
3. **Execute the flow.** Run each step in order (browser, CLI, or HTTP client against the test server) and capture concrete evidence of the actual UI, response or saved state at each step.
4. **Record failures cleanly.** On failure, stop at the failing step and record step number, input (masked), expected result, observed result and minimal reproduction commands so the owner can fix it.
5. **Clean up and re-verify.** Delete temporary test accounts and Vault test entries when finished. After a fix lands, re-run the exact same flow from step 1 and report before/after results.

Report: target (local/test), step-by-step table (step · expected · actual · pass/fail), cleanup confirmation (temp data and Vault entries removed), and anything left unverified.
