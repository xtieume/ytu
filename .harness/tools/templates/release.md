---
name: release
description: Use when the user explicitly asks to prepare, publish or roll back a release.
---
# Prepare an authorized release

## Inputs

Read .harness/workflow.md, applicable project rules and the current request. For existing features read feature.json and its linked spec. Use .harness/profile.json for module checks and provider policy.

## Procedure

1. Confirm the approved revision, required checks, version policy and target environment.
2. Inspect the configured packaging plan and artifact contents.
3. Use the trusted provider job only with explicit publication authorization.
4. Verify health and record the rollback point.

## Handoff

Release reference, artifact identity, health results and recovery instructions.

## On failure

Stop on missing approval or failed health checks. Follow the project's authorized recovery procedure.
