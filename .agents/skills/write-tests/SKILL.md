---
name: write-tests
description: Use when asked to add or update tests for a requirement, bug fix or changed behavior.
---
# Write regression tests

## Inputs

Read .harness/workflow.md, applicable project rules and the current request. For existing features read feature.json and its linked spec. Use .harness/profile.json for module checks and provider policy.

## Procedure

1. Use the module's existing framework.
2. Connect case IDs to requirements in the spec.
3. Exercise success, rejection and boundaries.
4. For retries, ordering or concurrency, check intermediate state and side effects.
5. Run the test against a controlled fault in isolation and again after restoring.

## Handoff

Runnable cases, distinct obligations covered versus planned, omissions, faults caught versus injected, failure evidence and a restored passing run.

## On failure

Investigate zero matches, unexpected skips or a fault the test fails to detect.
