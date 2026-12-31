---
description: Branch and change request policy
---
# Branch and change request policy

Use a topic branch. Link each feature and revision in commit trailers and the request. Keep hooks enabled and fill all 15 sections. Obtain authorization before pushing or opening a request.

- When preparing a push, compare the target branch and outgoing commits with project policy and the approved revision.
- Stop if authorization is absent, a trailer is stale or a hook fails. Keep the request as a local draft until resolved.
- Record the branch, SHA and description validation result.
- For example, use Feature: F-0001 r2 only when the linked spec is actually at revision 2.
