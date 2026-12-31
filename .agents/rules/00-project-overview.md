---
description: ytu entry points
---
# ytu

ytu is one Go module with a browser frontend embedded from `static/`. The
HTTP routes and process configuration live in `main.go`. Download processing,
settings, history and the music library live in `internal/`. The search,
player, preferences and USB export run in the browser.

- Use `.harness/workflow.md` for changes and `.harness/profile.json` for checks.
- Run the Go and USB unit tests with `./scripts/harness gate test`.
- Keep test data in temporary folders. Use synthetic audio for tests.
- Keep deployment credentials in a local `.env`. Use the Synology Compose
  override for the NAS. USB copies run on the browser's computer.


<!-- harness:begin -->
### Project workflow

Role: 00-project-overview. Apply this rule within its declared scope.

Provider: github. Languages: go, javascript. Configured gates: build, lint, test.
Read `.harness/workflow.md` for sequencing and `.harness/profile.json` for commands. Preserve project-specific requirements.
<!-- harness:end -->
