# Implementation notes

- The Go server embeds the HTML, CSS, JavaScript, and two locale JSON files from
  `static/`. Update both locale files when adding interface copy.
- Run `./scripts/harness gate test` for the Go checks and the browser USB copy
  unit tests, `./scripts/harness gate lint` for Go vet, and
  `./scripts/harness gate build` for the Go build.
- Browser verification covers search and link input, light and dark themes,
  playback, and USB permission handling. Use a disposable directory for USB
  checks. The unit tests use a simulated filesystem.
- Authorization for a repository change does not include publishing or
  changing production secrets. Stop or roll back the affected Compose service
  independently and retain its data directories.
