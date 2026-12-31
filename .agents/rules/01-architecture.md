---
description: Architecture and dependencies
---
# Architecture and dependencies

Trace callers and data owners before changing an interface. Include affected consumers, migrations and compatibility in the feature plan. Reject dependency cycles.

- When changing a public field, trace writers, readers and stored records across supported versions.
- Stop if an existing consumer would break without a migration or an agreed compatibility window.
- Record the affected callers and a compatibility check in plan.md.
- For example, read both field names during a rename and test a record saved by the old writer.
