---
name: open-pr
description: Use when asked to push a branch, or to open or update a GitHub pull request or GitLab merge request.
---
# Open or update a PR or MR

## Inputs

Read .harness/workflow.md, applicable project rules and the current request. For existing features read feature.json and its linked spec. Use .harness/profile.json for module checks and provider policy.

## Procedure

1. Confirm authorization, target branch and approval for HEAD.
2. Check evidence for required checks and call out missing verification.
3. Passing a push hook alone does not verify behavior.
4. Run scripts/harness lint.
5. Include a Feature: F-0001 r3 trailer per feature using actual IDs and revisions.
6. Fill all 15 provider template sections in order, using N/A with a reason when inapplicable.
7. Include the same IDs under Feature and revision.
8. For changes matching guard.protected_files on either side, link the current review
   evidence in Human review required with `Protected changes review: https://…`.
   Follow any separate approval rules. Validate with python3 .harness/tools/description.py BODY.md --base BASE_SHA using the current target branch SHA.
9. Push through the hook.
10. Check for an existing request before opening one.
11. Use GitHub gh pr create or GitLab glab mr create for new requests and the provider edit command for existing requests.
12. Read back the description and head SHA.

## Handoff

One request per change set with URL, head SHA, evidence and pending checks.

## On failure

On scope, approval or description failure, correct the source and rerun the gate. Without authorization, keep a local draft.
