---
name: verify-feature
description: Use when asked to verify a feature, check that it is done, or collect test evidence before review or delivery.
---
# Verify a feature against evidence

## Inputs

Read .harness/workflow.md, applicable project rules and the current request. For existing features read feature.json and its linked spec. Use .harness/profile.json for module checks and provider policy.

## Procedure

For delivery require a clean index and worktree. Record git rev-parse HEAD outside the checkout. Keep project checks such as screenshot inspection. Check push approval after review and before push.

Run ./scripts/harness lint and ./scripts/harness gate test. Run all additional required checks in their declared directories. Reject zero matches, unexpected skips and failed checks. Use the adapter selected by the profile. For a custom adapter follow its proof contract.

For a custom adapter run ./scripts/harness verify and require its documented success evidence. Skip the Goalrun instructions below unless the adapter uses Goalrun.

### Goalrun

For Goalrun reuse the owned session from define-feature. For a new shell inspect the named run and follow its ownership protocol. Map every requirement in reqs.txt to reviewed checks and isolated reversible faults. Use a private JSON array outside the checkout. Example for the Login implementation only:

```json
[
  {"req":"REQ-0001-01","what":"Return the created session including ID zero","check":"python3 -B -m unittest test_auth.LoginTests.test_valid test_auth.LoginTests.test_zero","break":"auth.py :: if user_id is None: :: if not user_id:"},
  {"req":"REQ-0001-02","what":"No session for rejected login","check":"python3 -B -m unittest test_auth.LoginTests.test_denied","break":"auth.py :: return None :: return sessions.create(user_id)"}
]
```

Confirm each replacement matches one location. Use the actual project commands and current source. Set ROWS to that private file. Validate the complete ledger, then run the project adapter:

```sh
python3 "$GOALRUN" write-ledger "$GOALRUN_RUN" --token "$GOALRUN_TOKEN" < "$ROWS"
python3 "$GOALRUN" --run "$GOALRUN_RUN" --token "$GOALRUN_TOKEN" --lint-ledger
./scripts/harness verify
python3 "$GOALRUN" inspect "$GOALRUN_RUN"
```

Stop on any failed command. If the adapter succeeded but inspect reports a runtime mismatch, check interpreter, PATH and environment changes. For the default adapter only, re-run the complete proof and inspect together in the intended controller environment. Never clear stale flags by hand.

```sh
python3 "$GOALRUN" --run "$GOALRUN_RUN" --token "$GOALRUN_TOKEN" --verify
python3 "$GOALRUN" inspect "$GOALRUN_RUN"
```

Require whole-run exit 0, last_proof.whole_ledger_verified true and proof_stale false. A subset or an earlier revision cannot authorize delivery. Before handing control to another owner release the session:

```sh
python3 "$GOALRUN" release "$GOALRUN_RUN" --token "$GOALRUN_TOKEN" --note "Review current evidence and resume at review-code"
unset GOALRUN_TOKEN
```

Use the real next step in the note, including unresolved failures.

### All adapters

Record sanitized results by revision outside the tracked tree. Compare HEAD with the recorded SHA and confirm a clean index and worktree before review-code. Any new commit, including tracked reports or an empty commit, requires fresh verification and renewed approval.

## Handoff

Requirement results, tested commit, evidence paths and explicit coverage limits.

## On failure

Keep verification incomplete for missing inputs, stale evidence or failed checks. Return to implementation or test design.
