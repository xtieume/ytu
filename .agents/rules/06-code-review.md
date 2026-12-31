---
description: Review and verification
---
# Review and verification

Use code-review-expert when available. Review the exact commit and full change scope. Require evidence for every applicable check. Reproduce faults, verify fixes and repeat review after edits. Never fabricate approval.

- When a commit is ready, match its SHA to the verification evidence and inspect the full diff from the merge base.
- Stop on stale evidence, unresolved blocking findings or missing required independent review.
- Record the base, HEAD, reviewer, verdict and disposition of findings in the review report.
- For example, after amending a commit, verify and review the replacement SHA before push.
