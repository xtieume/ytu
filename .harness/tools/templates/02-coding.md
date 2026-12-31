---
description: Implementation scope
---
# Implementation scope

Follow the nearest module conventions and formatter. Keep changes inside approved feature paths. Preserve unrelated edits and regenerate derived files from their sources.

- When an edit reaches a shared helper or generated file, identify the source and check allowed_paths first.
- Stop before editing outside scope. Resolve the scope change in the feature spec.
- Record the generator command and review the resulting diff.
- For example, change a schema at its source and confirm a second generation produces no further changes.
