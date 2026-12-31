---
name: fix-review
description: Use when asked to fix review comments, address PR or MR feedback, resolve review threads, or repair failing CI checks.
---
# Fix review findings and failing checks

## Inputs

Read .harness/workflow.md, applicable project rules and the current request. For existing features read feature.json and its linked spec. Use .harness/profile.json for module checks and provider policy.

## Procedure

1. Read the original thread and reproduce the issue on the reviewed revision. If a finding does not reproduce, record what you checked and why, then ask the reviewer or resolve it with that explanation instead of changing code blindly.
2. Add a regression test, fix the source and regenerate affected outputs.
3. Re-run the failing check and affected suite.
4. Link the result to the thread before resolving it.

## Handoff

A corrected revision, regression evidence and disposition for each finding.

## On failure

Keep unresolved risks open. Repeat verification and review before another push.
