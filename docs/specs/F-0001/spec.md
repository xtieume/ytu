---
id: F-0001
title: "Theme switch, dropdown alignment and library artwork"
revision: 4
issue: null
allowed_paths:
  - static/index.html
  - .gitignore
  - package.json
  - package-lock.json
  - go.mod
  - go.sum
  - .harness/profile.json
  - .github/workflows/test.yml
  - static/library.css
  - static/library.js
  - static/app.js
  - tests/ui*
  - internal/folders*
  - internal/handlers.go
  - internal/settings.go
  - compose*.yaml
  - static/style.css
  - static/theme.js
  - static/locales/*.json
  - internal/library.go
  - internal/library_test.go
  - main.go
  - .agents/rules/02-coding.md
  - docs/specs/F-0001/**
  - .harness/features/F-0001/**
  - .harness/index.json
required_checks: [go-test, usb-test, ui-test, go-vet, go-build]
risk: low
---

## Overview

Refine library controls and display embedded artwork from files in the music folder.

## Requirements

| REQ | Requirement | Dimension | Source | Quote |
| --- | --- | --- | --- | --- |
| REQ-0001-01 | Toggle light and dark from a round-thumb switch with a keyboard or pointer. Save the choice and retain a system override in Settings. | State | User | nên dùng nút swithc tròn |
| REQ-0001-02 | Use the same centered chevron and trailing inset for all native dropdowns and document the standard in the coding rules. | Display | User | mũi tên ko cân đối quá sát bên phải |
| REQ-0001-03 | Display the embedded cover in the track row, latest track, and player. Keep a fallback for missing or unreadable covers. | Integration | User | nhạc chưa hiện thumb chuẩn |
| REQ-0001-04 | An empty Favorites or search result has no separator at the bottom. | Display | User | trang này vẫn thừa cái line ở dưới |

| REQ-0001-05 | Selected quality chips remain readable in both themes. | Display | User | lỗi khi selected |
| REQ-0001-06 | The Settings folder chooser lists configured storage roots and shows the host mount label when available. | Integration | User | sao ko chọn folder đc |
| REQ-0001-07 | Executed browser cases cover at least 90% of the declared UI interaction states for this change. | Verification | User | độ phủ tối thiểu 90% |

## Test cases

| ID | REQ | Type | Case | Preconditions | Steps | Expected | Distinguishes | Priority | Automation | Evidence |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| TC-0001-01 | REQ-0001-01 | Positive | Theme keyboard toggle | Library open | Press Space on toggle, reload | Color scheme and switch state agree | Toggle is operable and persistent | High | Browser | Local browser |
| TC-0001-02 | REQ-0001-02 | Positive | Select spacing | Library or Settings open | Measure chevron geometry in desktop and mobile | Centered arrow with 12px end inset | Shared styling across controls | High | Browser | Local browser |
| TC-0001-03 | REQ-0001-03 | Boundary | Cover and missing cover | Local audio fixtures | Request their artwork | A valid image for embedded cover and 404 for missing cover | Embedded cover instead of a generic image | High | Go | Local tests |
| TC-0001-04 | REQ-0001-04 | Boundary | Empty library panel | No matching tracks | Search for missing title and open empty Favorites | No lower separator in either state | Empty panel differs from list separators | High | Browser | Local browser |

| TC-0001-05 | REQ-0001-05 | Boundary | Selected quality contrast | Settings open | Select audio and video presets with light and dark modes | Each foreground/background pair reaches 4.5:1 | Catches invisible audio text | High | Browser | Playwright |
| TC-0001-06 | REQ-0001-06 | Positive | Mounted root | Container displays the Locals mount | Open chooser, select child, go up, select and apply | Correct visible label and writable server path | UI label differs from internal path | High | Browser and Go | Playwright and Go |
| TC-0001-07 | REQ-0001-07 | Positive | UI interaction matrix | Chromium installed | Run all browser scenarios | At least 90% of declared scenarios execute successfully | Counts executed cases, independent of Go line coverage | High | Browser | Node runner |

## Case review

Use local music files for the UI and synthetic silent audio for automated artwork tests.

## Out of scope

Fetching new covers from online sources or writing tags into music files.
