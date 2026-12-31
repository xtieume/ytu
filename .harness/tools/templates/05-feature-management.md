---
description: Feature identity
---
# Feature identity

Use one folder per feature. Update the source spec and increment revision for changes. Reconcile dependencies, required checks and allowed paths. Preserve earlier evidence.

- When an accepted requirement changes, compare its ID and revision with the linked tests and verifier session.
- Stop if the same ID names two features or evidence still points to the previous revision.
- Record the revised acceptance condition and affected checks alongside the feature.
- For example, changing the retry limit from two to three requires a new revision and a case for the fourth attempt.
