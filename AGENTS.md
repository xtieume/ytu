# Project workflow

For requests to implement, add or change a feature, start the bound implement-feature skill in [.harness/workflow.md](.harness/workflow.md). Follow the stages through testing, verification, review and authorized PR/MR delivery. Preserve project approval and release restrictions.

Read [.harness/workflow.md](.harness/workflow.md) for stage skills, rules and recovery steps. Follow the project-specific bindings before using a generic procedure.
1. Run `./scripts/harness sync-agents --check` at the start. For a missing tool, follow README setup. If manifests changed, run `./scripts/harness sync`, inspect the diff, and recheck. Preserve local rules, custom commands and existing hooks.
2. Find the matching feature in `docs/specs/`. For a new behavior, use `./scripts/harness feature --title "Short title"`. Keep existing IDs, increment the revision for changes to requirements and list affected consumers. Keep diagrams and rules beside the spec.
3. Map requirements to concrete cases. Record the input, observable result, and a counterexample for each case. Run each relevant tool from its module directory. Record missing dependencies, zero matches, skipped cases and remaining decisions.
4. Run the project verifier through `./scripts/harness verify` to check the feature and dependent cases at the current revision. Run a controlled break and restore it in isolation. Require current evidence for every required check before claiming completion. Never change expected results just to pass.
5. Recheck configuration before handing off. Include commands, observed counts, evidence, unverified cases and rollback notes in the change request. Keep secrets and raw local runs private.

## Change descriptions

Always include all 15 template sections in order, including drafts and updates.
Fill each with actual results or N/A and a concrete reason. State pending work
explicitly. Never check an unverified item. Validate the body file before submission
with `python3 .harness/tools/description.py BODY.md`. After GitLab description edits,
start a new merge request pipeline. Require the description job in merge settings.
