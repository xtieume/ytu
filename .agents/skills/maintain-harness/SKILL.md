---
name: maintain-harness
description: Use when build tools, manifests, project rules, skills or hooks change, or when harness sync reports drift.
---
# Maintain project automation

## Inputs

Read .harness/workflow.md, applicable project rules and the current request. For existing features read feature.json and its linked spec. Use .harness/profile.json for module checks and provider policy.

## Procedure

1. Compare changed manifests, rules, skills, hooks and provider jobs with .harness/profile.json.
2. Update project-owned commands and workflow bindings.
3. Preview with python3 .harness/tools/harness.py sync --check.
4. Run scripts/harness sync, regenerate project mirrors and inspect the diff.
5. Repeat lint and run affected checks.

## Handoff

An idempotent sync, current instruction links and refreshed evidence.

## On failure

Preserve manual edits and prior evidence. Resolve drift at the source instead of editing generated hashes.
