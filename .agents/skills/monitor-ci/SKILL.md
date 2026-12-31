---
name: monitor-ci
description: Use when asked to check CI status, pending checks, review threads or merge readiness of an open PR or MR.
---
# Monitor checks and review

## Inputs

Read .harness/workflow.md, applicable project rules and the current request. For existing features read feature.json and its linked spec. Use .harness/profile.json for module checks and provider policy.

## Procedure

1. Inspect checks, review threads and required approvals for the current SHA using the configured provider.
2. Classify failures and collect relevant log excerpts.
3. Recheck after new commits.
4. Start a fresh GitLab pipeline after description edits.

## Handoff

Current SHA, required check results, unresolved threads and release readiness.

## On failure

Send code failures to fix-review. Retry infrastructure faults only when justified. Keep skipped or pending work visible.
