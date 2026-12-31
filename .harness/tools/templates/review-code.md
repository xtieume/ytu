---
name: review-code
description: Use when asked to review a diff, branch or commit, or before pushing a change.
---
# Review the change before pushing

## Inputs

Read .harness/workflow.md, applicable project rules and the current request. For existing features read feature.json and its linked spec. Use .harness/profile.json for module checks and provider policy.

## Procedure

1. For code-review-expert read packages.code_review_expert in .harness/profile.json. Use its repo and exact commit in an isolated checkout. Run python3 -I .harness/tools/policy.py code_review_expert CHECKOUT and use the returned SKILL.md and checklists. Record the commit. If unavailable, use step 3 only when permitted.
2. Keep any required project reviewer and independence rules.
3. If unavailable, perform the following local review and label it as such.
4. Record the merge base, full HEAD SHA, feature revisions and diff statistics.
5. Trace changed behavior through callers and tests.
6. Assess responsibility boundaries, coupling and interface compatibility.
7. Separate safe removals from migrations that need a rollback plan.
8. Check authorization, untrusted inputs, secrets, concurrency and data loss.
9. Examine swallowed errors, resource costs, empty inputs and numeric boundaries.
10. Try a counterexample for each changed invariant.
11. Report P0 critical, P1 high, P2 medium and P3 low findings with file, line, impact, reproduction and a minimal fix.
12. State untested areas and choose APPROVE, REQUEST_CHANGES or COMMENT.
13. Keep the report outside the repository when required.
14. Never claim a missing tool ran or bypass a required approval.

## Handoff

Findings with severity, location and reproduction, or a supported approval.

## On failure

Route findings to fix-review. Invalidate approval on a new commit.
