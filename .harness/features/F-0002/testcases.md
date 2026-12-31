# F-0002 · Test cases · r11

Generated from [spec.md](../../../docs/specs/F-0002/spec.md). Edit the source and sync.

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
