---
description: Release and recovery
---
# Release and recovery

Separate verification, merge and publication. Check version, protected environments and rollback. Use the authorized release job only. Stop rollout on failed health checks.

- When an authorized release starts, match the candidate artifact to the verified commit and identify the rollback target.
- Stop if the version differs from the approved candidate or the previous artifact cannot be recovered.
- Record the release job, artifact identity, health check result and rollback decision.
- For example, if a canary fails its smoke test, halt promotion and follow the approved recovery procedure.
