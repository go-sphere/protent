# Compatibility Baseline

`scripts/check-api-compat.sh` compares the current module with the latest full
release tag using `golang.org/x/exp/cmd/apidiff` and compiles
`internal/compatconsumer`. The baseline tag is resolved with
`git describe --tags --abbrev=0 --match 'v[0-9]*' --exclude 'v*-*'`, which
skips pre-releases such as `v0.1.0-rc.3`. Before the first full release tag
(`v0.1.0`) exists, the script verifies that `internal/compatconsumer` builds
and that `apidiff` produces a non-empty API snapshot for the module; once a
full release is tagged, baseline diffing activates automatically. When the
resolved tag points at `HEAD` the script falls back to the previous full
release tag. Set `API_BASELINE_VERSION` to measure against a different tag.

`api-incompatibilities.txt` is the active allowlist: it records incompatible
changes, relative to the latest full release tag, that are accepted. The check
fails when `apidiff` reports a change the file does not contain, and when the
file contains an entry `apidiff` does not report. Once a full release is tagged
it becomes the baseline, the changes it shipped are no longer reported, and
their entries must be removed in the first commit after the tag — left behind,
they would accept the same break again if the symbol were restored and later
removed. `CHANGELOG.md` keeps the record for upgraders. The stale-entry check is
skipped when `API_BASELINE_VERSION` is set, since the list is written against
the latest full release tag only.

`behavior-changes.md` records changes that keep the same signature but change
runtime behaviour. `apidiff` cannot see those, so they are maintained by hand.

`internal/compatconsumer` is a source-level consumer fixture for the primary
public contracts and options across `protent`, `protent/atlas`, and the public
`ent/dialect/...` packages. It is compiled by `scripts/check-api-compat.sh` and
the test suite, and kept under `internal` so it does not add another public
package to the module.
