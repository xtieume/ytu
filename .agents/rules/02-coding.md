---
description: Implementation scope
---
# Implementation scope

Follow the nearest module conventions and formatter. Keep changes inside approved feature paths. Preserve unrelated edits and regenerate derived files from their sources.

- When an edit reaches a shared helper or generated file, identify the source and check allowed_paths first.
- Stop before editing outside scope. Resolve the scope change in the feature spec.
- Record the generator command and review the resulting diff.
- For example, change a schema at its source and confirm a second generation produces no further changes.

## UI controls

- Never ship a native `<select>`, `<option>` or `<datalist>`. Every dropdown
  uses `uiSelect` from `static/ui.js`, so its button and list follow the app
  design. Keep the arrow, Home, End, Enter, Escape and type-ahead keys working.
- Never call `alert()`, `confirm()`, `prompt()` or `reportValidity()`, and never
  rely on native validation bubbles. Use `showToast` for results, inline text
  for field errors, and an inline choice or a `dialog.ovd` for questions.
- A focused or open dropdown has no border, ring or outline. Show the state with
  its background tint. Forced-colors mode is the only exception.
- Verify dropdown labels in Vietnamese and English at 390px and 1440px.
- The header theme and language switches are icon buttons that show the choice
  the next press selects. Keep system appearance available in Settings.
- Checkboxes use `uiTick`, the rounded 22px tick box with a 44px target.
- Check selected and unselected labels for contrast in both themes. The text
  of a selected option needs at least 4.5:1 contrast against its background.
- Draw separators between items. Leave the bottom of a list or empty state
  clear when the containing panel already has a border.


<!-- harness:begin -->
### Project workflow

Role: 02-coding. Apply this rule within its declared scope.

Provider: github. Languages: go, javascript. Configured gates: build, lint, test.
Read `.harness/workflow.md` for sequencing and `.harness/profile.json` for commands. Preserve project-specific requirements.
<!-- harness:end -->
