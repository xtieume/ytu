---
id: F-0002
title: "Implement ytu design handoff"
revision: 11
issue: null
allowed_paths: [static/**, internal/**, main.go, main_test.go, package.json, package-lock.json, .harness/profile.json, go.mod, go.sum, "compose*.yaml", README.md, tests/**, .agents/**, AGENTS.md, .dockerignore, .gitattributes, ".githooks/**", ".github/**", ".harness/*", ".harness/tools/**", scripts/harness, Dockerfile, "docs/images/**", docs/specs/_template.md, docs/specs/F-0002/**, .harness/features/F-0002/**, .harness/index.json]
required_checks: [go-test, usb-test, ui-test, go-vet, go-build, coverage]
risk: high
---

## Overview

Implement the supplied ytu prototype as the visual reference, and the [supplied specification](design-spec.md) as the behavioral reference. Preserve the Go and vanilla JavaScript stack.

## Requirements

| REQ | Requirement | Dimension | Source | Quote |
| --- | --- | --- | --- | --- |
| REQ-0002-01 | Show five addressable views, shared search and a persistent player in the supplied responsive light and dark design. | Display | SPEC §§1–2 and screenshots | Đổi mục không ngắt nhạc |
| REQ-0002-02 | Search accent-insensitively and play real library audio with remembered settings. | Input | SPEC §§1–2 | Tìm không phân biệt hoa thường và dấu tiếng Việt |
| REQ-0002-03 | Queue and report real YouTube downloads with validation, recovery, retries, and history. | Integration | SPEC §§3,8–9 | Hàng chờ lưu ở máy chủ |
| REQ-0002-04 | Manage library files, recoverable trash, and covers using real local state. | State | SPEC §§2,4,9 | Chỉ ghi khi bấm Dùng N ảnh |
| REQ-0002-05 | Safely replace a version while retaining the original until the candidate opens. | State | SPEC §5 | Bản cũ chỉ bị thay sau khi bản mới tải xong và mở được |
| REQ-0002-06 | Compare and synchronize real targets using the direction and conflict rules. | Integration | SPEC §§6,9 | Chép xong hết mới tới xóa |
| REQ-0002-07 | Validate and save real settings and reflect failures without losing previous values. | State | SPEC §§7,9 | Lưu lỗi thì trả về giá trị cũ và báo |
| REQ-0002-10 | Move music and its catalog to a chosen folder, with the original library intact if copying or committing fails. | State | SPEC §7 | Chuyển lỗi giữa chừng thì vẫn dùng thư mục cũ |
| REQ-0002-13 | Keep the player at its normal size outside the Settings scroll area and show a neutral waveform when idle. Let the header use the full viewport and fit the search hint. | Display | User screenshot and feedback | thanh now playing đè lên luôn UI ở dưới |
| REQ-0002-14 | Keep the Sync preview readable when it has no rows. | Display | User screenshot and feedback | khung trống min height |
| REQ-0002-15 | Stack Settings cards at a consistent gap in both columns and in narrow layouts. | Display | User screenshot and prototype | chỗ thì trống chỗ thì tụt |
| REQ-0002-16 | Use a green keyboard focus indicator on the waveform and no outline on pointer seek. | Display | User screenshot and feedback | ko thích thanh viền xanh blue |
| REQ-0002-17 | Keep keyboard focus inside the playlist picker and return it to search when closed. | Display | AGENT.md | hộp thoại giữ focus bên trong |
| REQ-0002-18 | Keep a 1,000-song library scrollable and searchable. | Display | AGENT.md | Danh sách 1.000 bài cuộn mượt |
| REQ-0002-19 | Match the prototype's segmented USB and Google Drive switch, and show target capacity and actual planned actions. | Display | Prototype and user screenshots | style, kích thước |
| REQ-0002-20 | Keep search borderless when focused and show downloader updates in the System card. | Display | User screenshots | ko cần viền khi focus vào input |
| REQ-0002-21 | Size the batch cover dialog to the available space and show crop ratios in one segmented control. | Display | Prototype and user screenshots | tăng chiều rộng tự động với max width |
| REQ-0002-22 | Get a song from YouTube again with one click on its row. Use its own link, or search by name when it has none or the video is gone. Replace it only with a video whose title and length match, keep the quality, and otherwise ask for the link. | Integration | User request | thêm 1 nút tải lại trên từng bài ấy, nhấn 1 phát thì nó sẽ tìm bài đó bằng tên |
| REQ-0002-08 | Exercise at least 90% of statements in each of the Go and JavaScript codebases. | Integration | User coverage requirement | test bao phủ toàn bộ dự án yêu cầu đạt 90% trở lên nhé |

## Test cases

| ID | REQ | Type | Case | Preconditions | Steps | Expected | Distinguishes | Priority | Automation | Evidence |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| TC-0002-01 | REQ-0002-01 | Positive | View and player continuity | Browser and test library | Navigate and use Back | Exact view and same audio source | Persistent player | High | Browser | UI test |
| TC-0002-02 | REQ-0002-02 | Positive | Vietnamese search | Track with diacritics | Enter plain letters | Matching row | Unicode normalization | High | Browser | UI test |
| TC-0002-03 | REQ-0002-03 | Negative | Unsupported host | Test backend | Inspect a non-YouTube URL | Rejected before subprocess | Server allowlist | High | Go | Unit test |
| TC-0002-04 | REQ-0002-04 | Positive | Delete and undo | Test audio | Trash then restore | Original file restored | Recoverable operation | High | Go | Unit test |
| TC-0002-05 | REQ-0002-05 | Negative | Failed replacement | Existing version | Pass invalid replacement | Original retained | Atomic preservation | High | Go | Unit test |
| TC-0002-06 | REQ-0002-06 | Boundary | Sync comparison | Synthetic target | Compare missing and divergent files | Correct operations | Direction and conflict policy | High | Go | Unit test |
| TC-0002-07 | REQ-0002-07 | Negative | Invalid settings | Existing values | Submit outside bounds | Value retained | Validation | High | Go | Unit test |
| TC-0002-10 | REQ-0002-10 | Negative | Move with rollback | Synthetic source, destination and catalog | Cause a destination collision or settings write failure | Source files and configuration stay intact, partial copies are removed | No partial switch or overwrite | High | Go and browser | Folder migration tests |
| TC-0002-13 | REQ-0002-13 | Boundary | Settings player and header | Active Vietnamese UI at mobile and desktop sizes | Scroll to the last settings group and inspect the header and player | Every card fits above the full-size player and the search hint fits | No overlay or clipped search | High | Browser | LAYOUT scenarios |
| TC-0002-14 | REQ-0002-14 | Boundary | Empty sync preview | USB not selected or both sides match | Open Sync and simulate no changes | The status appears in a panel at least 168px tall | Collapsed empty panel | High | Browser | SYNCEMPTY scenario |
| TC-0002-15 | REQ-0002-15 | Positive | Independent Settings columns | Vietnamese controls at 390 and 1133 px | Inspect every Settings card | Consecutive cards are separated by 10px | Shared row leaves a hole | High | Browser | LAYOUT scenarios |
| TC-0002-16 | REQ-0002-16 | Positive | Accessible waveform focus | A playing track | Click the wave, then focus through Tab | No pointer outline and a green focus ring for keyboard | Blue outline on pointer seek | High | Browser | PLAYERFOCUS scenario |
| TC-0002-17 | REQ-0002-17 | Positive | Keyboard playlist | Synthetic playlist | Open it, cycle focus and press Escape | Focus stays in the picker and then returns to search | Blocking dialog | High | Browser | PLAYLISTKEYS scenario |
| TC-0002-18 | REQ-0002-18 | Boundary | Large library | 1,000 synthetic tracks | Scroll to the last track and search without accents | Last track is visible and uniquely matches | Large rendered list | High | Browser | LARGE scenario |
| TC-0002-19 | REQ-0002-19 | Positive | Target switch | Mobile and desktop | Switch USB and Drive | Icons and active thumb match the prototype | Plain dropdown or wrong geometry | High | Browser | SYNCTARGETS scenarios |
| TC-0002-20 | REQ-0002-20 | Positive | Inline settings feedback | Both themes and a mocked update | Focus search and update yt-dlp | No input outline and no player overlay | Feedback in the wrong region | High | Browser | SEARCHFOCUS and UPDATEINLINE scenarios |
| TC-0002-21 | REQ-0002-21 | Positive | Batch cover proportions | Long title in the desktop library | Open batch cover and choose a ratio | Dialog expands, tracks align, and four ratios share one row | Checkbox and title split into unnecessary rows | High | Browser | BULKDESIGN scenario |
| TC-0002-22 | REQ-0002-22 | Positive | One-click redownload | Songs with a link, without one, and with a gone video | Click the row button | The same quality is queued, a doubtful match asks for a link, and a second click is refused | A remix or live version replaces the song | High | Go and browser | TestRedownloadSameFindsTheSong, TestBestMatchRejectsDoubtfulVideos and the REDOWNLOAD scenario |
| TC-0002-08 | REQ-0002-08 | Boundary | Full-project coverage gate | Go and Chromium test dependencies | Run `npm run test:coverage` | Each codebase reaches at least 90% statement coverage | Missing cases in either language reject the build | High | Runner | Coverage totals |

## Case review

Use synthetic fixtures and controlled errors. Live external accounts and physical USB failures require independent evidence.

## Out of scope

Mock content from prototype assets.
