# Duplicate merge acceptance audit

All library fixtures in this audit were disposable. No live cards were merged.

| Definition of done | Evidence |
|---|---|
| The scan identifies the synthetic Tammy Weller pair. | `TestDuplicateMergeOriginalReceiptsAndThreeCards` scans a synthetic 23/24-tag pair and a third copy. It finds one group of three. |
| The comparison explains why the cards match. | `TestDuplicateReviewScenariosAndReadOnly` checks the synthetic Tammy comparison. The disposable desktop showed that its synthetic cards matched except for tags. |
| The user can select the surviving card and cover. | The desktop merge controls offer both choices. `duplicates.test.cjs` checks valid cover options and choice changes. The store test rejects a token when either choice changes. |
| The merge produces one card with all 24 tags. | `TestDuplicateMergeOriginalReceiptsAndThreeCards` merges the 23/24-tag pair and a third copy sequentially. The survivor has all 24 tags. |
| Both original files and import receipts remain accessible. | The same store integration test checks three receipt owners and reads each original asset byte-for-byte. It also checks both cover assets. |
| Conflicting information prevents unsafe merges. | Store tests reject differing metadata, lorebooks, documents, and two Ardia receipts. A disposable desktop preview showed a metadata conflict and disabled merge. |
| Failed or cancelled merges leave the library unchanged. | Store tests check cancellation, stale tokens, and a forced transaction failure. The forced failure preserves both cards and receipt ownership. A native desktop Cancel check left both cards and their card API responses unchanged. |
| Both clients reflect the merged library. | A native disposable desktop merge refreshed the scan. `TestExtensionRefreshAfterMerge` uses the extension refresh handler with a simulated DOM and a disposable companion. It checks the survivor and merged tags. It does not test an installed browser extension. |
| All automated and disposable integration checks pass. | `GOWORK=off mise exec -- make ci`, `GOWORK=off mise exec -- go test -race ./...`, the extension `node check.mjs`, the disposable extension refresh test, and `git diff --check` passed. The desktop build produced a verified DMG. |
| The final audit records the evidence for each acceptance criterion. | This table records the checks and their limits. |

The native desktop checks used production-tagged temporary binaries and separate temporary libraries. The tests covered preview, confirmation, merge, blocked metadata, and Cancel. The temporary processes and libraries were removed. The normal desktop app, companion, browser profile, and live library were not changed.

The extension refresh test requires the separate extension checkout. Run it with:

```sh
CABINET_EXTENSION_DIR="$(cd ../character-cabinet-extension/extension && pwd)" GOWORK=off mise exec -- go test -race -v ./internal/api -run '^TestExtensionRefreshAfterMerge$' -count=1
```
