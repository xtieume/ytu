---
description: Test design
---
# Test design

Map each requirement to observable checks. Exercise valid input, invalid input, boundaries and relevant state transitions. Record skipped cases and missing runners separately.

- When behavior changes, run a focused assertion before implementation and the applicable suite afterward.
- Stop if the runner discovers zero cases, a fixture fails during setup or the assertion misses the fault.
- Record the requirement ID, command, case count and observed failure and recovery.
- For example, test an input at its allowed limit and one past it. Confirm the rejected case leaves state unchanged.

For UI work bind evidence.ui.argv to the real headless producer and list the required PNG filenames in screens. The last argument is a fresh output directory. Exercise the feature and assert visible outcomes before capture. Use synthetic data. Keep user content and secrets out of images. Set baseline_dir to an approved project-relative directory for exact image comparison on a reproducible renderer. Never refresh approved images to hide a mismatch.

On the clean delivery commit run the test gate. Inspect the images referenced by git rev-parse --git-path ui-evidence/current.json. Recheck with python3 -I .harness/tools/ui_evidence.py --check. Missing, stale or altered evidence blocks delivery. Without a baseline, report integrity and functional checks separately from visual approval.
