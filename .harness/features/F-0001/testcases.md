# F-0001 · Test cases · r4

Generated from [spec.md](../../../docs/specs/F-0001/spec.md). Edit the source and sync.

| ID | REQ | Type | Case | Preconditions | Steps | Expected | Distinguishes | Priority | Automation | Evidence |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| TC-0001-01 | REQ-0001-01 | Positive | Theme keyboard toggle | Library open | Press Space on toggle, reload | Color scheme and switch state agree | Toggle is operable and persistent | High | Browser | Local browser |
| TC-0001-02 | REQ-0001-02 | Positive | Select spacing | Library or Settings open | Measure chevron geometry in desktop and mobile | Centered arrow with 12px end inset | Shared styling across controls | High | Browser | Local browser |
| TC-0001-03 | REQ-0001-03 | Boundary | Cover and missing cover | Local audio fixtures | Request their artwork | A valid image for embedded cover and 404 for missing cover | Embedded cover instead of a generic image | High | Go | Local tests |
| TC-0001-04 | REQ-0001-04 | Boundary | Empty library panel | No matching tracks | Search for missing title and open empty Favorites | No lower separator in either state | Empty panel differs from list separators | High | Browser | Local browser |

| TC-0001-05 | REQ-0001-05 | Boundary | Selected quality contrast | Settings open | Select audio and video presets with light and dark modes | Each foreground/background pair reaches 4.5:1 | Catches invisible audio text | High | Browser | Playwright |
| TC-0001-06 | REQ-0001-06 | Positive | Mounted root | Container displays the Locals mount | Open chooser, select child, go up, select and apply | Correct visible label and writable server path | UI label differs from internal path | High | Browser and Go | Playwright and Go |
| TC-0001-07 | REQ-0001-07 | Positive | UI interaction matrix | Chromium installed | Run all browser scenarios | At least 90% of declared scenarios execute successfully | Counts executed cases, independent of Go line coverage | High | Browser | Node runner |
