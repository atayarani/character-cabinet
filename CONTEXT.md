---
type: workspace-contract
form: compact-system-map
scope: desktop-companion-library
---
# Desktop and companion system map

The desktop Manager edits the library. The companion owns the library and its authenticated API. Ardia uses the same API and handles downloads that need a signed-in browser session.

## Boundaries

| Area | Role | Authority |
|---|---|---|
| [Catalog](CLAUDE.md) | Task routing | The generated twins must match the catalog. |
| [README](README.md) | Operator guide and API reference | Use the runbook for commands. Use the source for behavior. |
| `cmd/` and `internal/` | Implementation and test inputs | The Go store and its schema own durable data. The web view and the extension are clients. |
| `cmd/cabinet-desktop/web/bindings/` | Generated output | [Regenerate bindings](README.md#regenerate-wails-bindings) after changing desktop methods or models. |
| XDG data, config, state, and backups | Live library, secrets, and local products | Keep them outside the source tree. Use a disposable library for checks. |
| [Extension workspace](../character-card-manager-compat/CLAUDE.md) | Separate client and preserved builds | Use its routes for Ardia and Zen. Do not edit or install a historical build as a shortcut. |

Approval for source work does not authorize a service restart, a restore, or changes to the normal browser profile. Keep the pairing token out of web content, logs, and generated products. Preserve original asset bytes and separate provenance from working edits. Check the requested route and the approval before any live action.

## Desktop

| Surface | Owners | Boundary |
|---|---|---|
| Window, Wails services, and assets | [Desktop startup](cmd/cabinet-desktop/main.go), [thumbnail generator](internal/desktop/thumbnail.go) | Go owns the API client and serves artwork to the window. |
| Setup, recovery, pairing, and companion lifetime | [Session](internal/desktop/session.go), [preferences](internal/desktop/config.go), [setup view](cmd/cabinet-desktop/web/session.js) | The app stops only the companion that it started. It never opens SQLite. |
| Read-only mode | [Client write gate](internal/libraryclient/client.go), [session mode](internal/desktop/session.go) | Every write fails in Go. CSS only removes controls. |
| Card grid, previews, and editor | [Manager UI](cmd/cabinet-desktop/web/manager.js), [HTML](cmd/cabinet-desktop/web/index.html), [Go editor](internal/desktop/editor.go#L14) | Summaries feed the grid. The detail view loads documents on demand. A stale edit must not overwrite newer text. |
| Lorebook workspace | [Lorebook UI](cmd/cabinet-desktop/web/lorebooks.js#L244), [draft binding](internal/desktop/library.go#L75), [entry edits](internal/desktop/lorebook_edit.go#L25) | Structured edits preserve unedited fields and exact large numbers. Card-link controls do not edit lorebook content. |
| Local import and export | [Native pickers](cmd/cabinet-desktop/import.go), [import client](internal/desktop/import.go), [export client](internal/desktop/export.go) | Go receives paths from native pickers. The web view does not receive paths or source file bytes. |

## Shared API and Ardia

The [companion entry](cmd/ccm-companion/main.go) binds numeric IPv4 loopback. The [API router](internal/api/api.go#L25) owns authentication, origin checks, library identity, and capability reporting. The [Go client](internal/libraryclient/client.go#L57) pins library identity and does not open SQLite.

- For an Ardia change, start with the [2.0.3.13 source candidate notes](../character-card-manager-compat/README.md#companion-site-processing--20313-source-candidate), not the historical copy workflow. A source candidate is not proof of installation.
- The candidate's [companion client](../character-card-manager-compat/ardia-botbooru-same-id-2.0.3.13/src/companion-client.js) and [paired library adapter](../character-card-manager-compat/ardia-botbooru-same-id-2.0.3.13/src/companion-library.js) use the API. The [extension worker](../character-card-manager-compat/ardia-botbooru-same-id-2.0.3.13/background.js) handles site saves and the drop transfer.
- The Go companion validates the data that Ardia sends. It does not fetch remote site URLs or fall back to browser storage. The [API contract](README.md#api-v1) documents the request shapes.

## Library objects

| Object | Source | What a change must preserve |
|---|---|---|
| Library and schema | [Store startup](internal/store/store.go), [base schema](internal/store/schema.sql), [identity migration](internal/store/schema_v3.sql) | A library ID identifies the database, not the port or token. Schema changes belong in migrations. Only `init`, `migrate`, and restore create or upgrade a library. |
| Asset | [Asset store](internal/store/assets.go#L37) | The SHA-256 identifies immutable original bytes. Artwork links do not replace the working card. |
| Working card | [Card store](internal/store/cards.go#L257) | Edit guards and private metadata stay separate from portable card content. |
| Import receipt | [Imports](internal/store/imports.go#L38), [site import](internal/store/site_import.go#L37), [site document](internal/store/site_document.go), [site cover](internal/store/site_cover.go) | Original file provenance and working content are distinct. Duplicate detection must not mutate the saved card. |
| Card version | [Version store](internal/store/card_versions.go), [schema](internal/store/schema_v8.sql), [version UI](cmd/cabinet-desktop/web/versions.js) | A site save adds a version and never changes the working card. Versions are immutable. Applying one saves a checkpoint first. |
| Private conversation | [Archive store](internal/store/conversations.go), [schema](internal/store/schema_v9.sql), [API](internal/api/conversations.go) | Archive records stay separate from cards and exports. A distinct local token protects their API. Backups contain them. |
| Lorebook revision and link | [Lorebook store](internal/store/lorebooks.go#L110), [card links](internal/store/cards.go) | A revision is a snapshot. A card can pin it or follow latest. Embedded lore and attached lore are distinct. |
| Lorebook origin | [Origin backfill](internal/store/schema_v4.sql), [origin reads](internal/store/lorebooks.go#L144), [origin badge](cmd/cabinet-desktop/web/lorebooks.js#L173) | Import records and inferred links are distinct. Later card links do not rewrite the origin. |
| Export PNG | [Shared writer](internal/cardpng/export.go), [desktop export](internal/desktop/export.go), [API export](internal/api/cardpng.go) | Export uses working text and the effective lorebook revision. It preserves APNG artwork and excludes private notes. |

### Real flows

1. **Site save:** Ardia fetches through its browser session. The worker sends site data or original bytes to the API. The store creates a card, adds a version to the card from that source, or returns the existing duplicate.
2. **Lorebook edit:** The workspace loads a draft through the Go client. The form applies changes in Go. A save creates a revision without changing pinned links.
3. **PNG export:** The desktop picker or Ardia API call selects a card. The shared writer combines working metadata and the effective lorebook with the original artwork.

## Local operations

The [Makefile](Makefile) owns command wiring for this Mac. The [runbook](README.md#macos-companion-operations) owns operational paths and instructions. The staged LaunchAgent, service binary, and logs live outside this workspace.

- `make init` creates a new library. `make migrate` backs up and upgrades one. Ordinary startup does neither.
- `make install-desktop` and `make update-desktop` use [install-desktop.sh](scripts/install-desktop.sh). `APP_DIR` selects the destination.
- `make setup` installs the LaunchAgent without loading it. `make start`, `make status`, `make restart`, and `make stop` control it. `make logs` passes `LOG_ARGS` to `tail`.
- [Backup](cmd/ccm-companion/backup.go) snapshots SQLite before copying checked assets, then tests a restore. Restore checks the snapshot before replacing the library and keeps the previous directory.
- The [disposable test](cmd/ccm-companion/backup_test.go) does not need the LaunchAgent or the live library. Confirm approval before running either command on live data.

## Change impact

| Change | Inspect and check | Outside the first check |
|---|---|---|
| Desktop card edits or private notes | [Editor](internal/desktop/editor.go), [card store](internal/store/cards.go), [desktop API tests](internal/desktop/library_test.go) | Original source files |
| Lorebook form or card link | [Lorebook UI](cmd/cabinet-desktop/web/lorebooks.js), [Go edits](internal/desktop/lorebook_edit.go), [draft test](internal/desktop/lorebook_edit_test.go) | Browser site adapters |
| Lorebook origin badge or backfill | [Badge](cmd/cabinet-desktop/web/lorebooks.js#L173), [draft binding](internal/desktop/library.go), [store and migration](internal/store/lorebooks.go), [origin test](internal/store/lorebook_origin_test.go) | The rules for pinning and following revisions |
| Site import or duplicate matching | [Site import](internal/store/site_import.go), [site tests](internal/store/site_processing_test.go), [Ardia fixture](../character-card-manager-compat/tools/ardia-companion.test.cjs) | Local desktop file pickers |
| Card versions or update badge | [Version store](internal/store/card_versions.go), [store tests](internal/store/card_versions_test.go), [version UI](cmd/cabinet-desktop/web/versions.js), [UI test](cmd/cabinet-desktop/versions.test.cjs) | Browser site adapters |
| Private conversation archive | [Archive store](internal/store/conversations.go), [API](internal/api/conversations.go), [archive tests](internal/api/conversations_test.go), [backup tests](cmd/ccm-companion/backup_test.go) | Card exports, access tokens, backups, and read-only mode |
| Export or APNG handling | [Shared writer](internal/cardpng/export.go), both export callers, [round-trip test](internal/desktop/export_test.go) | The write path for original assets |
| Setup, read-only mode, or companion lifetime | [Session](internal/desktop/session.go), [session tests](internal/desktop/session_test.go), [write gate tests](internal/desktop/readonly_test.go) | Card and lorebook formats |
| API identity or pairing | [Router](internal/api/api.go), both clients, [client tests](internal/libraryclient/client_test.go) | Lorebook entry format |
| Backup or restore safety | [Makefile](Makefile), [backup implementation](cmd/ccm-companion/backup.go), [round-trip test](cmd/ccm-companion/backup_test.go), [runbook](README.md#restore-a-backup) | Desktop rendering and Ardia settings |

Run `mise exec -- go test -race ./...` for Go changes across boundaries. For UI or Ardia changes, use the affected client and a disposable library before requesting a live check. A source edit or a passing fixture does not mean a build is installed.
