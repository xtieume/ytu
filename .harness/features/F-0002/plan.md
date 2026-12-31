# F-0002 · Implementation plan

## Scope and dependencies

Keep the existing Go server and vanilla JavaScript. Use the supplied design for
layout, colors, typography, and navigation. Use its behavioral specification
for expected results. Run the browser suite in Chromium. Serve synthetic audio
and artwork, and replace remote dependencies with local fixtures in tests.
Google Drive deployment requires local OAuth credentials. USB folder access
requires a browser with the File System Access API.

## Implementation steps

| Requirement | Change | Check | Expected result |
| --- | --- | --- | --- |
| REQ-0002-01 | Route five views and keep the audio element mounted | `YTU_UI_GROUP=HANDOFF npm run test:ui` | Back restores the previous view and retains audio |
| REQ-0002-02 | Normalize text and restore transport preferences | Browser search and player suites | Accents match and settings survive reload |
| REQ-0002-03 | Validate URLs and persist jobs and history | Go download suite and browser job suite | Recover queued work and distinguish retryable errors |
| REQ-0002-04 | Store catalog changes and trash safely | Go catalog/cover and browser catalog suites | Restore the original file and apply selected covers |
| REQ-0002-05 | Stage and validate candidate media before publishing | Replacement tests | A failed candidate leaves the original intact |
| REQ-0002-06 | Plan both directions and apply copies before deletion | Go sync and browser sync suites | Preview matches the run and failed copies preserve files |
| REQ-0002-07 | Validate folders and patch persisted settings | Go settings and browser settings suites | Failed saves retain previous settings |
| REQ-0002-08 | Measure both runtime codebases | `npm run test:coverage` | Go and JavaScript each meet 90% statement coverage |

The browser USB implementation can test copying and deletion. A native
component is required to eject physical devices and continue a USB operation
after Chromium closes. Record separate evidence for those requirements. Record
physical USB and actual Google Drive tests once those targets are available.
The music-folder picker can migrate local music and recoverable trash. Test
copy and settings-write failures before changing the configured library.
Compare the responsive views and all situation images before claiming full
design verification.

## Rollback

Keep the previous container image and persisted-state backup before replacing
the running instance. Restore the previous image with the same music mount if
the new image fails. Keep downloaded media, including files in recoverable
trash, during rollback.
