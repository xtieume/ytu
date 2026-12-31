---
description: Project entry points
---
# Project entry points

Start with .harness/workflow.md and the repository instructions. Resolve modules, branch policy and commands from .harness/profile.json. Confirm each command against the project before execution.

- When starting work or changing a manifest, compare the module list with the manifests and CI jobs in the checkout.
- Stop if a required runner or working directory is missing. Refresh the profile and inspect the diff before running checks.
- Record the module, working directory and selected gate in the plan.
- For example, a newly added module needs its own test command even if the root suite passes.
