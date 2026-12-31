---
name: plan-feature
description: Use when asked to plan a feature, refactor or maintenance change, or to break a spec into implementation steps.
---
# Plan a change

## Inputs

Read .harness/workflow.md, applicable project rules and the current request. For existing features read feature.json and its linked spec. Use .harness/profile.json for module checks and provider policy.

## Procedure

1. Read the feature, matching path rules and dependent features.
2. Trace the changed entry points to consumers.
3. Before writing cases enumerate required states, boundaries, transitions and relevant concurrent histories.
4. Record the finite bounds and exclusions.
5. Map each requirement to a concrete example, failure, affected module and check.
6. Write implementation steps, checks and rollback to plan.md.
7. Record trade-offs in decisions.md.

## Handoff

A scoped plan with test expectations and dependencies.

## On failure

Reconcile missing owners, ambiguous outcomes or uncovered paths in the spec.
