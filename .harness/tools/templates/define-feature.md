---
name: define-feature
description: Use when asked to write or revise a feature spec, requirements or acceptance criteria before implementation.
---
# Define or revise a feature spec

## Inputs

Read .harness/workflow.md, applicable project rules and the current request. For existing features read feature.json and its linked spec. Use .harness/profile.json for module checks and provider policy.

## Procedure

### 1. Identify the change before editing product code

Read git status, the configured base branch and the rules for affected paths. Search docs/specs and .harness/features for the behavior, issue and consumers. Inspect the linked feature.json, revision history and source spec. Reuse a match. Never allocate a second ID for a revision.

For a new feature run this once from the project root (replace the title):

```sh
./scripts/harness feature --title "Export a report"
```

Read the allocated ID from the new docs/specs directory. Keep revision 1 for the initial authored scope. If the scaffold is already indexed and sync reports a changed specification, increment the revision. For changed accepted behavior bump the existing revision once. Preserve prior decisions and evidence.

### 2. Write an executable agreement

Edit docs/specs/<ID>/spec.md, not generated tables. Keep the front matter and table columns. State the actor, input, observable result, failure side effects and exclusions. Use stable atomic requirement IDs and cite the request. Read the actual check keys in .harness/profile.json and select required_checks. Set risk and list product, tests, spec, feature folder and index in allowed_paths. Use * within one path segment and ** across directories. Do not widen scope just to pass.

Example for an existing feature F-0001 r2 with handler.py and test_handler.py:

- REQ-0001-01: a valid identifier, including zero, creates exactly one record and returns that same object. A truthiness check must fail the zero case.
- REQ-0001-02: a rejected request returns None and creates no record. Assert both facts. Keep secrets out of records.
- Scope: handler.py, test_handler.py, docs/specs/F-0001/**, .harness/features/F-0001/** and .harness/index.json. Use project paths for your request.

```sh
./scripts/harness sync
./scripts/harness lint
```

Compare feature.json, requirements.md and history.md against the spec. Resolve missing IDs, unknown checks or ambiguous acceptance before continuing. Lint alone proves no behavior.

### 3. Start the selected verifier before product edits

Read verification.adapter and its script. For a custom verifier follow its initialization, ownership and evidence rules instead of the following Goalrun commands. Preserve the same feature revision and proof requirements.

Read packages.goalrun in .harness/profile.json. Use its repo at the exact commit in a separate clean checkout. Run python3 -I .harness/tools/policy.py goalrun CHECKOUT. Stop on mismatch. Use the returned directory as the installed skill. For the default adapter locate the installed Goalrun skill's scripts/goalrun.py with named-run support. Use an absolute path. Read its references/run-context.md. Run from the repository root in a POSIX shell (WSL on Windows). Substitute the real ID and revision from feature.json. Never invent a run by selecting the newest directory.

```sh
export GOALRUN="/absolute/path/to/goalrun/scripts/goalrun.py"
FEATURE=F-0001
REV=2
SPEC="docs/specs/$FEATURE/spec.md"
export GOALRUN_RUN="$FEATURE-r$REV"
python3 "$GOALRUN" list
```

For a new F-0001-r2 only, after the baseline spec exists and before tests or implementation:

```sh
python3 "$GOALRUN" init "$GOALRUN_RUN" --goal "Implement Login r2" --spec "$SPEC"
```

For an existing run skip init. Inspect goal, source, revision, generation and owner. If another controller holds it, follow the handoff policy. Never steal ownership or overwrite existing requirements. For an available run capture the top-level token privately in the same shell. Use the actual controller identity. Reuse an active session instead of resuming twice.

```sh
set +x
python3 "$GOALRUN" inspect "$GOALRUN_RUN"
GOALRUN_TOKEN=$(python3 "$GOALRUN" resume "$GOALRUN_RUN" --owner feature-controller | python3 -c 'import json,sys; print(json.load(sys.stdin)["token"])') || exit 1
export GOALRUN_TOKEN
```

Keep the token out of chat, Git, logs and evidence. Use the run's paths.goalrun_dir/reqs.txt for one line per requirement, for example:

```text
REQ-0001-01: Return one session for every authenticated ID including zero
REQ-0001-02: Reject without creating a session
```

Reconcile existing lines against the spec. Follow the project's document and case reviews. Keep permanent IDs. Confirm coverage before writing tests. For an implementation request continue to plan-feature then write-tests. For creation only stop after recording the next step and releasing the owned run with a handoff note.

## Handoff

A linked spec and feature.json with stable ID and revision.

## On failure

Resolve conflicting requirements or duplicate IDs before planning.
