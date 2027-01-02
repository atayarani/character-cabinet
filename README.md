# Character Cabinet

A Go companion for the Ardia extension and a standalone Wails app. SQLite holds card documents, lorebook revisions, and provenance. Original PNG/APNG and JSON files are stored as immutable binary assets keyed by SHA-256. Library lists return summaries and asset IDs, not image bytes or full documents.

This project does not install the extension or inspect a browser profile. Automatic upstream polling is not implemented. Start with the [task catalog](CLAUDE.md) to find the source and tests for a change.

## Run locally

From this folder, with the Go version supplied by Mise:

```sh
mise exec -- go test ./...
mise exec -- go run ./cmd/ccm-companion
```

The companion uses XDG paths on macOS and Linux. Unset or relative XDG variables fall back to the home-directory defaults.

| Stored files | XDG location | Default when unset |
|---|---|---|
| `library.sqlite3` and `assets/` | `$XDG_DATA_HOME/character-card-manager/` | `~/.local/share/character-card-manager/` |
| Private `pairing-token` | `$XDG_CONFIG_HOME/character-card-manager/` | `~/.config/character-card-manager/` |

Use `-data-dir` or `-config-dir` to override either location. If you previously ran with an explicit data directory, keep passing `-data-dir` to open that library. To keep using its existing token in place, also point `-config-dir` at the old directory. Nothing moves automatically. The desktop app does not write thumbnails to disk.

### Keep library data out of Git

Initialize or clone the code repository in this source folder. Keep the live library, pairing token, backups, and private exports outside the repository. If you set `-data-dir` or `-config-dir`, use absolute paths outside the repository. `.gitignore` excludes common local storage paths, but it does not untrack files already in Git or protect private exports saved under arbitrary names.

The companion listens only on `127.0.0.1:8765` by default (`-port` changes the port). Requests need `Authorization: Bearer <token>`. To rotate the token, stop the companion, remove the token file from the configuration directory, and restart; the library remains intact.

For browser requests, also pass `-origin` with the full `chrome-extension://…` value from **Settings → Local companion** in the [extension](https://github.com/atayarani/character-cabinet-extension). The companion accepts one exact origin. Origin checking is not a substitute for the token. The extension should keep the token in extension-owned contexts, never site content scripts, and call the numeric loopback address. No browser integration is enabled by starting the service.

The companion logs authenticated site-import requests to standard error. Each line shows `POST /v1/site-imports`, the client type, and `saved`, `duplicate`, or `rejected`. This log does not include tokens, URLs, card names, or request contents.

## CI and macOS builds

Run `make ci` from the repository root for the same checks and build as [GitHub Actions](.github/workflows/app.yml). Use macOS with Xcode Command Line Tools, Go 1.26 or later, and the Node.js version in [mise.toml](mise.toml). The desktop app requires macOS 27.0 or later.

| Command | Result |
|---|---|
| `make check` | Verify Go modules, run `go vet` and race tests with the desktop tag, run Node tests, and test install and update on temporary apps. |
| `make build` | Build the desktop app and companion for this Mac. Sign both with ad hoc signatures. Verify the signatures and the DMG. |
| `make ci` | Run `make check` before `make build`. A failed check stops the build. |
| `make install-desktop` | Build, then install the app into `APP_DIR` (default `/Applications`) if it is absent. |
| `make update-desktop` | Build, then replace the installed app atomically. |

To use an existing disk image without a build, add `DMG=/path/to/image.dmg`.

The build writes `dist/Character-Cabinet-0.0.0-macos-<arch>.dmg` by default. Use `CABINET_VERSION=0.1.0 make ci` for a versioned build. A successful build replaces the DMG for the same version and architecture.

Neither the checks nor the build need an installed app, a running companion, or a live library. The build does not install software or restart services. The build fails if the app bundle contains the source path or the home path.

### GitHub Actions

The **App** workflow runs on pull requests, pushes to `main`, and pushes of `app-v*` tags. For example, `app-v0.1.0` sets the version to `0.1.0`. To start a manual build, select **Actions → App → Run workflow**.

Download the **character-cabinet-macos** artifact from a successful run. The workflow does not publish a GitHub Release. Apple has not notarized the app.

### Companion in the DMG

The DMG contains `Character Cabinet.app` and an Applications shortcut. The app includes `Contents/Helpers/ccm-companion` and third-party license files. Drag the app to Applications, then open it. You do not need Terminal.

The app checks the companion port first. It does not install a LaunchAgent or a browser extension.

| State at launch | Result |
|---|---|
| A compatible companion answers. | The app uses it and leaves it running when you quit. |
| No companion and no library exist. | The app asks before it creates a new, empty library. |
| No companion runs and a library exists. | The app asks before it first starts the bundled companion. Later launches start it automatically. |
| The library needs a schema upgrade. | The app asks, makes a backup, tests a restore, and then upgrades. |
| The library ID differs from the remembered ID. | The app asks before it pairs with the new library. |
| The paired library is missing, a LaunchAgent is installed but not running, or the port owner cannot be verified. | A recovery screen gives the reason. The app changes nothing. |

The app stops only the companion that it started. That companion allows no browser origin, so Ardia cannot connect to it. For Ardia, install the [persistent companion](#macos-companion-operations).

With `-port`, `-data-dir`, or `-library-id`, the app does not save settings and does not use the saved pairing or approval. It still honors a saved read-only choice. Add `-config-dir` to keep separate settings for that target.

The app stores the library ID, your approval to start the companion, and your read-only choice in `~/.config/character-card-manager/desktop.json`. The file has mode `0600` in a `0700` directory. To forget a pairing, quit the app and remove that file.

## Read-only mode

Select the **Read-write** or **Read-only** badge to see the library location, the companion, and the reason. Use **Open read-only** or **Allow editing** there. The app saves this choice.

Start the desktop with `-read-only` to prevent a change of that choice. In read-only mode, the Go client rejects every write, including imports and direct web view calls. The bundled companion then starts with its own `-read-only` flag, which opens the database without write access. Other clients of a running companion can still write.

The app also opens read-only when the running companion lacks a current capability, including `edit_preconditions`. Update and restart that companion with the current build to edit. Ardia and other clients do not need to send the precondition fields.

## macOS companion operations

Run the commands in this section from the app source folder. Use `make -C /path/to/character-cabinet <target>` from another folder. The [Makefile](Makefile) uses the existing paths and the `local.ccm-companion` LaunchAgent.

| Item | Path or setting |
|---|---|
| Staged LaunchAgent | `~/.local/state/character-card-manager/local.ccm-companion.plist` |
| Installed LaunchAgent | `~/Library/LaunchAgents/local.ccm-companion.plist` |
| Installed companion | `~/.local/state/character-card-manager/ccm-companion` |
| Log file | `~/.local/state/character-card-manager/companion.log` |
| Live database and assets | `~/.local/share/character-card-manager/` |
| Pairing token | `~/.config/character-card-manager/pairing-token` |
| Desktop preferences | `~/.config/character-card-manager/desktop.json` |
| Listener | `127.0.0.1:8765` |
| Extension origin | The `-origin` value in the LaunchAgent. It must match **Settings → Local companion** in the extension. |

### Create or upgrade a library

A companion start never creates or upgrades a library. It stops with an error instead.

- Run `make init` once to create a new, empty library. It refuses a location that has library data.
- Run `make stop`, then `make migrate`, then `make start` to apply a pending upgrade. The command makes a backup and tests a restore before the upgrade. It prints the backup path.

The conversation archive needs schema v9. The migration adds archive storage to `library.sqlite3`. Older companion builds cannot open the upgraded database. The archive API is a foundation for later import and review features. It does not start chat capture.

Only one writing companion can use a library directory. It holds `companion.lock` in that directory. Older builds do not use this lock.

### Install, start, restart, and stop

1. Make sure the staged LaunchAgent and installed companion binary exist at the paths above.
2. Stop any companion that runs outside `launchd` before the first install.
3. Run `make setup` to validate and install the staged LaunchAgent without starting it.
4. Run `make start` to start the companion in the background.

Setup does not build or update the companion binary. To apply new plist settings, run `make stop` before setup and start. The `make install` shortcut still runs setup and start together. Ardia pairing stays separate from LaunchAgent setup.

| Command | Action |
|---|---|
| `make start` | Load the installed LaunchAgent and return while the companion runs in the background. |
| `make status` | Show the LaunchAgent status. |
| `make restart` | Send `SIGTERM` to the running companion for a clean shutdown. `KeepAlive` starts it again. |
| `make stop` | Unload the LaunchAgent and stop the companion until the next start or login. |
| `make logs` | Show the last 80 lines of the companion log. |

The companion runs independently of the desktop window. The LaunchAgent starts at login after installation. `make restart` does not load an unloaded LaunchAgent.

### Check the service and view logs

```sh
make status
lsof -nP -iTCP:8765 -sTCP:LISTEN
make logs
make logs LOG_ARGS='-n 200 -F'
```

`LOG_ARGS` passes options to `tail`. The last example shows 200 lines and follows new log entries. Press Control-C to stop watching the log without stopping the companion.

If `launchctl` reports status 113, the LaunchAgent is not loaded. Use `make start` if the plist is installed. Use `make setup` followed by `make start` for the first install. If another process holds port 8765, identify it with `lsof` before you stop it or try to start the LaunchAgent again.

### Back up the library

```sh
make backup
```

You can also select the mode badge in the desktop app, then **Back up library…**.

You can run the backup while the companion runs. The command restores each new backup into a temporary directory to test it. It prints the new `backup-*` directory under `~/.local/share/character-card-manager-backups/`. The directory contains `library.sqlite3` and `assets/`. The backup checks SQLite integrity and foreign keys. It copies the exact asset bytes in the database snapshot and checks each SHA-256.

The backup includes the conversation archive in `library.sqlite3`, including messages and revisions. Conversation content is private local data. The database and backups are not encrypted by Cabinet. Keep the library and its backups private. The backup also includes card data and private notes. It excludes both tokens, the LaunchAgent, binaries, and logs. Keep both the database and the `assets/` directory when you copy a backup to another disk. The targets do not schedule backups or remove older copies.

### Restore a backup

1. Run `make stop` if the LaunchAgent is loaded.
2. Run `make restore BACKUP='/path/to/backup-directory'` with the directory printed by `make backup`.
3. Run `make start` only after the restore succeeds.
4. Open the desktop Manager to check the restored cards and lorebooks.

Restore requires the LaunchAgent to be unloaded and port 8765 to be free. Stop any manually started companion that uses this library before the restore. A database-only copy is not a full backup unless it also has every asset listed in the snapshot.

Restore validates the backup before replacing the current library state with the snapshot. It rejects a different library ID if it can read the current library ID. It does not change the pairing token. Changes made after the snapshot do not appear in the restored library. A conversation deleted after a backup remains in that backup. Restoring that backup restores the deleted conversation.

### Restore a backup from before library IDs

A library older than schema v3 has no library ID. Its upgrade creates one, and the backup from before that upgrade does not have it. Restore then reports a different library. The check stays. To recover on purpose:

1. Run `make stop` and quit the desktop app.
2. Move the current library aside: `mv ~/.local/share/character-card-manager ~/.local/share/character-card-manager.upgraded`
3. Run `make restore BACKUP='/path/to/backup-directory'`.
4. Run `make start`, then open the desktop app and approve the pairing.
5. Pair Ardia again. The restored library has a new ID.

Keep the moved directory until you verify the restore.

Restore prints the previous library's path under a `character-card-manager-pre-restore-*` directory next to the live library. Keep that directory until you verify the restore. If the restore stops during the directory move, do not start the companion. Locate the previous `library` directory first. If the live directory is missing, move that previous `library` directory to the live path before you start the companion.

For custom data paths, use the Go command directly. For restore, pass the companion's actual port after you stop it.

```sh
mise exec -- go run ./cmd/ccm-companion -data-dir '/path/to/live-library' backup
mise exec -- go run ./cmd/ccm-companion -data-dir '/path/to/live-library' -port 8765 restore '/path/to/backup-directory'
```

### Check the backup and restore code

```sh
mise exec -- go test -race ./cmd/ccm-companion
```

The tests use disposable libraries. They check backup with an open database, restore refusal on a busy port, corrupt asset rejection, and retention of the previous library. They also check conversation IDs and revisions after restore. They check that deletion after backup does not remove the conversation from the backup.

## Go library client

The desktop app can use [`internal/libraryclient`](internal/libraryclient/client.go) without opening SQLite. Both the app and Ardia use the same companion.

Call `libraryclient.Connect(ctx, port, token, expectedLibraryID)` with the companion port and pairing token. Pass an empty library ID only on the first connection. Use `LibraryID()` to get the ID for later connections. Keep the token in Go code, outside the web view. The client sends it only to numeric loopback, without proxies or redirects.

- `ListCards` returns summaries and cover IDs. Use `GetCard` to read the document.
- `OpenAsset` returns a binary stream. The caller must close it. `PutAsset` uploads directly from an `io.Reader`.
- Card operations and lorebook revisions use the existing API. Browser migration, settings, and Wails bindings are outside this client.

If the companion is unavailable or serves a different library, the client returns an error. It never opens another store. No API or database upgrade is needed to use this client.

## Wails desktop Manager

### Start the desktop app

Open **Character Cabinet** from Applications or Spotlight. See [Companion in the DMG](#companion-in-the-dmg) for first-run setup.

To run the current source instead, start a companion first. A source run has no bundled companion.

```sh
mise exec -- go run -tags desktop ./cmd/cabinet-desktop
```

The desktop command uses Wails v3 and needs the platform's native WebView build tools. The `desktop` tag keeps those tools optional for backend builds and tests. Go reads the existing XDG pairing-token file. The web view does not get the token, a companion URL, or direct filesystem access. Pass `-port`, `-config-dir`, or `-data-dir` if the companion uses custom settings. Pass `-library-id` to require one library. The app does not save that flag.

### Update the desktop app

1. Quit the desktop app.
2. Run `make update-desktop` from the app source folder. Use `make install-desktop` if no app is installed.
3. Open **Character Cabinet** from Applications.

The updated app requires macOS 27.0 or later. The first update renames an existing `Character Card Manager.app` to `Character Cabinet.app`. Character Cabinet keeps the existing bundle identifier, XDG library and configuration paths, and Ardia pairing.

The command builds the DMG, verifies the new bundle, and swaps the whole bundle atomically with [install-desktop.sh](scripts/install-desktop.sh). The build generates the Finder icon from the desktop app’s original [SVG mark](cmd/cabinet-desktop/web/card-mark.svg). A failed update leaves the installed bundle unchanged. The command does not change the library, the preferences, or the companion service.

### Appearance

Choose **Appearance** in the card library to switch between System, Light, Dark, and imported Ghostty themes. Select **Import Ghostty theme** to choose one or more theme files, including files with no extension. Import a file with the same name to update its theme. Select an imported theme and choose **Remove theme** to remove it and switch to System. Built-in Ghostty themes are in `/Applications/Ghostty.app/Contents/Resources/ghostty/themes` on macOS. Use Command–Shift–G in the file picker to open that folder.

The app uses hexadecimal foreground and background colors, plus cursor, selection, and ANSI palette colors. It ignores unrelated terminal settings and does not follow configuration includes. The app saves the selected appearance and imported themes locally.

### Browse and edit cards

The Manager uses the Ardia 2.0.3.8 theme, icon, grid and card preview styles, Markdown renderer, and token estimate. The desktop copies live in [the embedded web directory](cmd/cabinet-desktop/web). Search by card name or sort the full library without loading card documents. Open **Tag filters** to find tags by partial name. Each suggestion shows the number of cards with that tag in the current results across all pages. A card must match every included tag and none of the excluded tags. Remove individual filters or use **Clear tags** to keep the name search. See [Explore tags](#explore-tags) to browse tags. Select a card to see its fields, animated artwork, and the linked lorebook revision and entries. Use Refresh after changing the library in Ardia.

The grid uses still PNG thumbnails up to 320 pixels on the longest edge. It loads them as needed from `/library-assets/thumb/{sha256}`. A missing or oversized cover uses a placeholder. The detail view gets original PNG/APNG bytes from `/library-assets/{sha256}`, outside the JavaScript bindings. The desktop app does not change the originals.

Select **Edit card** to change the card text, tags, greetings, or private notes. Save changes to the same library that Ardia uses. A text or metadata change in the library blocks a stale save and leaves the draft in the form. Saving keeps the cover, linked lorebook, and original imports unchanged. Private notes stay outside the card document. Select **Delete card** and confirm to remove the working card. The action keeps the original asset and lorebook.

Use the current companion build for guarded saves. Restart an older companion with the same data directory, configuration directory, and Ardia origin. No schema change is required.

### Card version history

Use **Save to Cabinet** on the same source page again to check a card for changes. Cabinet compares the page with the upstream versions that it saved, not with your edits. A changed card becomes a new version, and the grid shows **Update available**. Your working copy does not change.

Open **Version history** in a card preview to review the versions:

- **Compare** shows a version beside the working copy. It marks changed fields, artwork, and lorebook entries. **Local edit** marks a part that you changed after the applied version.
- **Apply update** and **Restore** replace the parts that you select: character content, cover artwork, or the linked lorebook. Cabinet saves the working copy as a local checkpoint first. Private notes, the rating, gallery images, and the card ID do not change.

A version counts as applied only when all its parts match the working copy. **Update available** stays visible after a partial update. Cabinet links the saved lorebook revision and never edits a lorebook that other cards use. A lorebook from a version that you did not apply does not appear in **Lorebooks**.

Cabinet assigns the version numbers. They are not the author's **Card version** field. New gallery images, a different page URL for the same site ID, and rewritten PNG metadata do not make a version. PNG and CharX exports use the working copy. Manual edits do not make versions.

If two library cards use the same source, Cabinet refuses the save unless only one card holds that exact content. Merge or delete the extra card, then save again. A merge moves the history of the other card to the survivor. Card deletion removes the version history but keeps import receipts and original assets.

**Version history needs database schema v8.** See [Create or upgrade a library](#create-or-upgrade-a-library). Older companion builds cannot open the upgraded database. The upgrade keeps every working copy. It recovers upstream versions from site import receipts when the original file is readable. Other cards have an unknown baseline until the next save from their source page.

### Card ratings

Select **Like** or **Dislike** in a card preview. Select the active button again to clear the rating. Use the **Rating** filter to find liked, disliked, or unrated cards. Ratings are private library data. They do not change the card document, edit timestamp, or exported PNG.

Deleting a card keeps its rating in the library. A later import can reconnect it using matching original asset, card content, or source identity. Content matching uses a projection of card fields, not the complete document. Different cards can match the same source or content. The newest matching detached rating is used. Clearing a rating also removes matching detached ratings. Merging duplicates keeps the survivor's rating and deletes the other card's rating record.

**Ratings need database schema v7.** See [Create or upgrade a library](#create-or-upgrade-a-library). Older companion builds cannot open the upgraded database. Library backups include rating records. Restoring a backup replaces later rating changes.

### Import and export

Use **Save to Manager** in the updated Ardia extension to save images from Chub, CharacterHub, BotBooru, Wyvern, and AICharacterCards. For BotBooru, the save includes the character’s alternate images. For AICharacterCards, it includes the site-hosted artwork and description images. Select **Gallery** beside the card cover to open the collapsed gallery. Select a section title in the card preview to open or close that section. Select a gallery image to open the image viewer. Select **Actual size** to inspect pixels at their saved size. Use the on-screen arrows or the Left and Right Arrow keys to move between images. Select one or more images and confirm **Remove selected** to remove them from that card. Save from the source page again to restore the available images. Reopen the preview if you save a gallery while the preview is open. Save an existing card again to add its gallery without creating another card. PNG export does not include gallery images.

Saved presets and standalone lorebook duplicate checks need database schema v6. Older companion builds cannot open an upgraded database. The upgrade preserves v5 gallery links.

The [browser extension](https://github.com/atayarani/character-cabinet-extension) can save standalone lorebooks from Chub, CharacterHub and BotBooru. Open **Lorebooks** in the desktop app to view them. For Chub and CharacterHub presets, use **Presets** in the extension to download the saved JSON.

Select **Import cards** to choose local PNG, APNG, or JSON card files. Select **Import lorebooks** to choose standalone JSON lorebooks. Lorebook imports do not create cards or change card links. The native picker gives the paths to Go. Go streams the original bytes to the companion, then records each import with its source filename. Embedded lorebooks stay linked to their imported revision. The Manager reports failed files separately from successful imports. Importing the same file again makes another library item but reuses the stored asset. Site imports still run in Ardia. Cover editing and folder sync are not part of the desktop UI.

Select **Export PNG** from a card preview without gallery images to save the card and its linked lorebook revision. PNG export keeps APNG animation. A card without artwork gets a plain PNG cover.

For a card with gallery images, select **Export** to choose a format. **Character + gallery (.charx)** includes the saved card, its linked lorebook, the cover, and its gallery images. **Character card (.png)** does not include the gallery. Both formats exclude private notes and ratings. The native save dialog gives the destination only to Go. Export does not change the original artwork or the library.

To import a CharX file in SillyTavern, use its character import control and select the `.charx` file. Open the character's image gallery to see the additional images. The importer was tested with SillyTavern 1.20.2 at commit `ee4bd4fd7bcafc58e35bbad0df2af8b8498859e4`. Gallery display order depends on SillyTavern's gallery settings. SillyTavern uses the character name for the gallery folder. Characters with the same name share that folder, and an import can overwrite images with matching filenames. Repeated imports can leave older images in the folder. The archive preserves animated gallery images, but their playback depends on the viewer. SillyTavern cannot decode an animated cover during import. CharX export includes a still main icon and preserves the animated cover separately in the archive. CharX export validates every frame. The default decoded scanline budget is 1 GiB per image, across all frames. Indexed images also use temporary disk space for the previous scanline. A failed export does not replace the destination.

To retry an export that exceeds the budget, quit the desktop app. Start the installed app from Terminal with a larger budget, then retry the export:

```sh
CCM_CHARX_MAX_DECODED_BYTES=2147483648 "/Applications/Character Cabinet.app/Contents/MacOS/$(/usr/libexec/PlistBuddy -c 'Print CFBundleExecutable' '/Applications/Character Cabinet.app/Contents/Info.plist')"
```

The example sets 2 GiB in bytes. Use the installed app path if it differs. The value must be a positive decimal uint64. A larger budget permits more validation work for untrusted images. Remove any inherited `CCM_CHARX_MAX_DECODED_BYTES` setting to restore the default budget.

### Manage lorebooks and card links

Select **Lorebooks** to open the workspace. Search the library by title. Search the selected lorebook by entry name, keywords, or content. Use the entry form to change the name, keywords, content, or enabled state. **Advanced** shows the full JSON. The form preserves array and object entry formats, entry IDs, and fields you do not edit.

Use **Revision history** to read an older revision. Select **Use as draft** to start a draft from that revision. Saving updates cards that follow latest and leaves pinned cards unchanged. From a card preview, **Open lorebook** opens the linked revision. **Change link** lets you pin a revision, follow latest, or detach the lorebook without changing the card text or artwork.

The lorebook header shows **Imported with** when a card import records the source. The header shows **Likely from** for a single current card link without an import record at the time of the v4 database upgrade. The header shows **Origin unknown** when there is no record or the evidence is ambiguous. Later link changes do not change the recorded origin. The card name opens the source card when it is still in the library.

The v4 migration records these origins without changing existing documents, links, or files.

### Explore tags

Select **Explore tags** to see all tags with their card counts for the whole library. Sort by **Most popular** or **A–Z**. Tags on only one card stay hidden until you search for them. Press Enter to pick the first result, or the down arrow to move into the list.

- Selecting a tag in the explorer or in a card preview opens the library with only that tag included. The name search and the other filters are cleared, so the result matches the count.
- **← Back** restores the previous name search, tag filters, sort order, and page. If you selected the tag in a card preview, that card opens again first.
- **Often together** appears while a tag filter is active. It shows up to eight tags that are more common in the matching cards than in the whole library. The number is the count of matching cards. Selecting a tag adds it to the current filters.

**Often together** needs at least three matching cards and a share at least 1.25 times the library share. It ranks tags by how far the count is above a random selection of the same size. A very broad filter can have no such tags. The row is then hidden.

### Similar cards

A card preview shows up to eight **Similar cards** with up to three of the rarest tags that both cards have. **Show more** expands the list to at most 24 cards. Select the section title to collapse it. It stays collapsed for other cards until you open it again or restart the app.

- Rare shared tags count more than common ones. Extra tags that the cards do not share lower the rank. Tags on only one card are ignored.
- A match needs at least two shared tags that are not on more than half of the cards.
- Active tag filters do not affect the list. A copy with the same name and the same tags as the open card is left out.
- Select a similar card to open it. **← Back** or Escape returns to the previous card, and then to the library with its previous search, filters, sort order, and page. After you delete a card, the previous card opens again.

The section is hidden if the card has no matches, or if the companion does not supply tags.

### Similar concepts

**Similar concepts** is a separate, collapsed section in card previews. It ranks cards by their working description, personality, and scenario, not by tags. Open the section to see up to eight cards. **Show more** expands it to at most 24. The tag-based **Similar cards** section does not change.

The feature is off by default. To enable it, add these options to the companion command or to its LaunchAgent `ProgramArguments`. Use a local EmbeddingGemma 2 text GGUF and a `llama-server` build that supports that model and Unix sockets. Use absolute paths in a LaunchAgent.

```sh
ccm-companion -concepts-model /path/to/embeddinggemma-2-Q8_0.gguf -concepts-llama-server /path/to/llama-server
```

Keep the existing companion arguments, including its extension origin. Do not start a second companion for the same library. The companion does not download the model or contact a remote service. It runs the model only for indexing and sends text through a private Unix socket. It does not send tags, creator notes, or private metadata to the model.

Store the model outside temporary caches and the library directory. For example, use `~/.local/share/character-card-manager-models/embeddinggemma-2-Q8_0.gguf`. This directory is not included in library backups or replaced by library restores. Make a separate backup of the model if you need offline recovery.

Before replacing the model, keep a copy of the current model and both LaunchAgent plists. Verify the new model's checksum. Update `-concepts-model` in both the staged and installed LaunchAgent configurations. Stop and start the LaunchAgent to load the changed configuration. The model checksum identifies cached vectors, so a different model rebuilds the index. To recover from a failed replacement, restore the previous model and plists, then restart the LaunchAgent. Use the install and restart procedures in [macOS companion operations](#macos-companion-operations).

The first index can take several minutes. Matches appear as cards are indexed. The companion checks for new, changed, or deleted cards automatically. Reopen or refresh a preview to see the latest results. The section stays hidden when there are no indexed matches or when the feature is off. No ratings are required.

The companion stores a private, rebuildable `concept-vectors.json` beside the library database. It does not change the database schema. Library backups do not include this cache. To disable indexing, remove the model option from the companion configuration.

### Review duplicates

Select **Review duplicates** in the desktop library toolbar to scan the library on demand. The scan is read-only. An explicit merge removes one working card. Neither action changes import duplicate detection or recommendations.

The scan compares complete working card documents inside a read-only SQLite snapshot. It uses two passes so it keeps only SHA-256 keys in memory for unique cards before re-reading candidate groups to verify exact equality.

| Classification | Criteria |
|---|---|
| Exact duplicate | Identical complete working documents (including tags) and identical cover asset bytes. |
| Near-duplicate | Identical working documents except for tags, or identical documents with different cover asset bytes. |
| Excluded | Cards with different character text, greetings, prompts, versions, extensions, or other non-tag fields. |

- Summary counts show duplicate groups, cards involved, redundant cards, exact pairs, near-duplicate pairs, and groups with metadata or lorebook conflicts.
- Select any group (or use Up and Down arrow keys) to open a side-by-side comparison. For groups with three or more cards, use **Card A**, **Card B**, and **Swap** to compare any pair.
- Identical fields are listed once instead of repeating their text. Differences appear side by side, including unique normalized tags, cover asset hashes, private notes, metadata keys, lorebook links and pinning modes, gallery images, import receipts, and legacy Ardia migration receipts.
- Missing import provenance never implies identical original files. Visually similar covers can still have different asset hashes. Matching cards can still conflict in notes, lorebooks, or migration receipts.
- **Skip** hides a group for the current review session only. **Show skipped** reveals skipped groups. **Cancel**, **← Library**, or Escape returns to the library with the previous search, tag filters, sort order, page, and scroll position. **Rescan** refreshes the scan and resets skipped groups.
- **Compatibility and scan limits:** Review requires a companion that serves `GET /v1/duplicate-cards`. Legacy Ardia receipt checks require `duplicate_review: 1` in `GET /v1/health`. Scans return HTTP 413 without partial results above 32 MiB of working/retained memory or 256 MiB of streamed card data. They also return 413 above 100,000 pairs or 16 MiB of JSON response. Ambiguous repeated JSON keys and invalid Unicode fall back to conservative raw comparisons.

#### Merge duplicate cards

Back up the library before a merge. A merge removes the other working card. Use the [backup and restore runbook](#back-up-the-library) to recover from an unwanted merge. Restore replaces the library with the snapshot and removes later changes from the restored library.

1. Select a group and compare two cards.
2. Select the survivor in **Keep card**.
3. Select a **Cover** from the two cards.
4. Select **Preview merge**.
5. Review the card IDs, cover, tags, gallery assets, lorebook, import count, and any blocking reasons.
6. Confirm that the other card will be removed.
7. Select **Merge cards**.

If either card has a cover, the selected cover must belong to one of the cards. If neither has a cover, select **No cover**. A change to the selected pair, survivor, or cover requires a new preview. The companion rejects a stale preview. If either card changes after comparison, rescan or compare the cards again. Preview again before retrying a failed merge. After a successful merge, the Manager refreshes the library and scans again. If the refresh fails after the merge, close review and refresh the library.

The survivor keeps its ID and working document, except for the combined tags. The merge combines tags using normalized, case-insensitive matching and keeps the first spelling. It combines gallery links and adds unselected covers to the gallery. It moves import receipts, a single Ardia receipt, and lorebook origins to the survivor. It keeps the existing lorebook link, or copies the other card's link if the survivor has none. Original assets and lorebooks remain in the library.

The preview blocks a merge when non-tag content or titles differ, private metadata differs, or both lorebook links differ. It also blocks a merge when both cards have Ardia receipts or tags cannot be merged safely. Repeated `data` or `tags` keys, invalid Unicode, and invalid tag values can prevent a safe tag merge. The merged working document cannot exceed 4 MiB. Resolve conflicts outside the merge workflow and preview again.

Merge requires a desktop build with merge controls and a companion that reports `duplicate_merge: 1` in `GET /v1/health`. An older companion can support review without supporting merge. Update and restart the companion with the current build to enable merge. The existing v6 upgrade warning also applies when changing companion builds.

### Tag search source

Update [tagsearch.js](cmd/cabinet-desktop/web/tagsearch.js) here first. Copy the same file to `../character-cabinet-extension/extension/tagsearch.js`. Use `cmp` to check that both files match.

### Regenerate Wails bindings

After changing the desktop service or its models, regenerate the web view bindings:

```sh
mise exec -- go run github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0 generate bindings \
  -f '-tags desktop' -b -noevents -d cmd/cabinet-desktop/web/bindings ./cmd/cabinet-desktop
```

## API v1

JSON requests use `Content-Type: application/json`. Asset upload and retrieval are binary HTTP bodies, not base64 or extension messages. The service currently accepts PNG/APNG up to 256 MiB and JSON documents up to 4 MiB. List endpoints return JSON arrays and accept `limit` (1–200, default 100) and zero-based `offset`.

Private conversation endpoints require the separate `~/.config/character-card-manager/archive-token` bearer token. They reject requests with an `Origin` header. The regular pairing token cannot access them. The archive token cannot access ordinary library endpoints. A local process that can read the archive token can access the archive, so keep the token private. Backups exclude both tokens. Use the configured `-config-dir` instead when it differs from the default.

| Method and path | Contract |
|---|---|
| `GET /v1/health` | Returns API and Ardia feature versions. Authenticated responses identify the database in `X-CCM-Library-ID`. If a request supplies that header, the companion rejects a different library before executing the request. |
| `POST /v1/conversations` | Create one private conversation with `{source, source_ref, title?, card_id?, metadata?, messages:[{speaker, timestamp?, selected?, metadata?, revisions:[{text, timestamp?, metadata?}]}]}`. The companion assigns the conversation, message, and revision IDs. Supplying IDs is rejected. This operation never overwrites an existing conversation. |
| `GET /v1/conversations` | List conversation summaries (`id`, `title`, `card_id`, `source`, `message_count`, `last_activity`, `models`) without message text. |
| `GET /v1/conversations/{id}`, `PATCH /v1/conversations/{id}`, `DELETE /v1/conversations/{id}` | Read, relink (`{card_id}` with a card ID or `null`), or delete a private conversation by ID. Deletion does not change earlier backups. |
| `PUT /v1/migration/ardia/cards/{id}` | Copy a working Ardia card, preserving its ID and timestamps. Accepts `{document, cover_asset, imported_at, updated_at, metadata}`. Exact retries return `already_copied`; changed snapshots, ID collisions, and retries after deletion return 409. |
| `GET /v1/migration/ardia/cards/{id}` | Read the copy receipt and its private legacy metadata. Ordinary card reads do not include the receipt. |
| `POST /v1/assets` | Raw `image/png`, `image/apng`, or `application/json`; returns `sha256`, `media_type`, and `byte_count`. APNGs use the common `image/png` type on retrieval. |
| `GET /v1/assets/{sha}` | Returns the exact original bytes. |
| `POST /v1/site-documents` | Requires `site_documents: 1` in health. Send `{kind, asset, source:{site, url, remote_id?}}` after uploading JSON. Use `lorebook` for standalone books or `preset` for Chub preset definitions with `definition.config`. Returns `{id, duplicate}` with 201 for new documents or 200 for identical assets. The ID identifies the lorebook or preset asset. |
| `GET /v1/presets` | Lists `{id, title, source, saved_at}` summaries with limit and offset. Use the ID with `GET /v1/assets/{sha}` for the saved JSON. |
| `POST /v1/imports` | `{kind, asset, source?, card_id?, metadata?, document?}`. New card imports can save private card metadata. A new PNG/APNG card import can supply a working document without changing the asset or its embedded lore. `asset` is the uploaded SHA-256. Kinds: `card` (PNG/APNG or JSON), `lorebook` (standalone JSON), `image` (PNG/APNG, no card created). Supply a source object such as `{site, remote_id, url, filename}` where known. |
| `POST /v1/site-covers` | Accepts a separate cover as binary. Returns a PNG asset hash. PNG and APNG inputs pass through unchanged. JPEG, GIF, and WebP inputs convert to PNG. |
| `POST /v1/site-imports` | Accepts `{source:{site,url,remote_id?}, asset?, document?, site_data?, cover_asset?, source_file_name?, gallery_assets?}`. Supply the original asset hash, or the parsed card document and an optional cover hash. An image asset can also have a working document. Supply `site_data` instead of `document` for JannyAI, Wyvern, Character Tavern, Chub, or CharacterHub API responses. Character Tavern data can fill missing tags or greetings in an original image. With `chub_site_data: 1` in `GET /v1/health`, Chub and CharacterHub data (`{definition, topics?}`) can fill blank text fields, tags, or greetings. Matches a card by site and `remote_id`, then by site and page URL, then by the existing duplicate checks. A URL match ignores the query, the fragment, and `www`. It skips cards with a different `remote_id`. Returns 409 if more than one card uses the source, unless only one holds this exact content. Never changes the working copy. Returns `{card_id, card_name, duplicate, result, version}`. The result is `created` or `version_saved` with 201, or `unchanged` or `gallery_updated` with 200. A site import can add up to 240 uploaded gallery assets. |
| `GET /v1/cards/{id}/versions` | Requires `card_versions: 1` in health. Returns `{card_id, baseline_state, applied_version?, latest_upstream_version?, update_available, state_token, versions}`, newest first. `baseline_state` is `known` or `unknown`. Each summary has `id`, `version`, `kind` (`upstream` or `checkpoint`), `cover_asset?`, `lorebook_id?`, `lorebook_revision?`, `source`, `content_hash`, `created_at`, and `changed_fields?`. |
| `GET /v1/cards/{id}/versions/{version}` | Returns one summary with its `document`, `lorebook?`, `state_token`, and `differences`. `differences` holds the booleans `content`, `cover`, and `lorebook`, which compare the version with the working copy. |
| `POST /v1/cards/{id}/versions/{version}/apply` | Send `{state_token, content?, cover?, lorebook?}`. Omit all three booleans to apply every part. Saves a checkpoint first if a selected part differs. Returns `{card, checkpoint_version?, applied_version?, state_token}`. A missing or stale token returns 409. |
| `GET /v1/imports`, `GET /v1/imports/{id}` | List import history (optional `?card_id=…`) or read one import and its image attachments. |
| `POST /v1/imports/{id}/lorebooks` | Attach a lorebook to one PNG/APNG import with `{id, pinned_revision?}`. Omitting the revision snapshots the latest at attach time. |
| `POST /v1/cards` | Create a working card with `{document, cover_asset?, metadata?}`. The metadata object can hold private app fields and is not part of the card document. |
| `GET /v1/cards` | List lightweight card summaries with a `tags` array from each working card document. The array contains only nonblank strings in document order, or `[]` if none exist. The list does not include card documents or private metadata. Rated cards include `rating` (`like` or `dislike`). Cards with an unapplied upstream version include `update_available: true`. |
| `GET /v1/duplicate-cards` | Scan all working cards on demand in a read-only snapshot. Returns groups of card IDs and pairwise `exact` or `near` classifications, plus `metadata_conflict` and `lorebook_conflict` flags. Exact pairs have identical complete documents and cover assets. Near pairs differ only in tags or covers. The scan does not paginate, modify cards, or change import duplicate detection. It returns 413 without partial results above 32 MiB of working/retained memory, 256 MiB of streamed card data, 100,000 pairs, or 16 MiB of JSON response. Ambiguous repeated `data` or `tags` keys and invalid Unicode can prevent a near match. Results can become stale after library changes. |
| `POST /v1/duplicate-cards/preview` | Requires `duplicate_merge: 1` in health. Send `{survivor_id, other_id, cover_asset}` for two different cards. Use an empty cover string only when neither card has a cover. Returns `pair_state_token`, `state_token`, `blocked_reasons`, `tags`, `gallery_assets`, `import_count`, `cover_asset`, and the resulting `lorebook` link. A nonempty `blocked_reasons` array prevents a merge. The merged document limit is 4 MiB. |
| `POST /v1/duplicate-cards/merge` | Send the same selection with the preview's `state_token`. Returns the preview fields on success. The companion checks the state again in the write transaction. A missing or stale token or a blocked merge returns 409 without merging. Invalid selections return 400, and missing cards return 404. An oversized merged document blocks the merge. The merge removes `other_id` and keeps `survivor_id`. See [Merge duplicate cards](#merge-duplicate-cards) for preservation and conflict rules. |
| `GET /v1/cards/{id}/ardia-receipt` | Read the legacy Ardia copy receipt (`source_id`, `card_id`, `metadata`, `copied_at`) linked to a card ID, omitting `payload_sha256`. Returns 404 when no receipt exists. Health reports `duplicate_review: 1` when supported. |
| `GET /v1/cards/{id}/concepts` | Returns up to 24 indexed card summaries in text-similarity order. Returns `[]` if unavailable. The response contains no source text, vectors, or scores. Health reports `similar_concepts: 1` when configured. |
| `GET /v1/cards/{id}` | Get a card summary, its document, and its resolved lorebook ID and revision. |
| `PATCH /v1/cards/{id}` | Independently change `document`, `cover_asset`, or `lorebook`. An optional `if_edit_version` from the card read rejects the patch with 409 if the card text or private metadata changed. An optional `if_lorebook` (the link from the card read, or `null`) rejects the patch with 409 if the link changed. It needs `edit_preconditions: 1`. Use a SHA-256 for the cover, or `null` to clear it. The book link is `{id, pinned_revision?}` (omitting the pin follows the latest), or `null` to detach. Omitted fields stay unchanged. |
| `PUT /v1/cards/{id}/rating` | Requires `card_ratings: 1` in `GET /v1/health`. Accepts `{"rating": "like" | "dislike" | null}` and an optional `if_rating` with the same values. A different current rating returns 409. `if_rating` needs `edit_preconditions: 1`. The request can set, switch, or clear a card's rating without changing `updated_at`, `edit_version`, or exported PNG bytes. Returns the updated card. Clearing deletes the card's rating record and any detached matching records. |
| `GET /v1/ratings` | List durable rating records (`id`, `card_id`, `card_title`, `rating`, `rated_at`), including detached records where `card_id` is `null` after card deletion. Supports `limit`, `offset`, and optional `?rating=like` or `?rating=dislike`. |
| `POST /v1/cards/{id}/png` | Streams a PNG or APNG for the saved card and its linked lorebook revision. Accepts `{creator?}` to replace the creator in the export only. Never writes to the library. |
| `DELETE /v1/cards/{id}` | Deletes the working card, not its original assets or lorebooks. A rated card leaves a detached rating record that re-links when a matching card is imported again. |
| `POST /v1/cards/{id}/gallery/remove` | Accepts `{assets:[sha256,...]}` and returns the remaining gallery hashes in order. Removes only the selected links, not the stored files or links on other cards. |
| `GET /v1/lorebooks`, `POST /v1/lorebooks` | List standalone and extracted lorebooks or create a new one with `{document}`. |
| `GET /v1/lorebooks/{id}` | Read latest, or request `?revision=N` to load a snapshot. When known, `origin` gives `card_title`, `kind` (`imported`, `included`, or `inferred`), and `card_id` if the card still exists. |
| `POST /v1/lorebooks/{id}/revisions` | Append `{document}` as a new revision, without changing older snapshots. An optional `if_revision` returns 409 if it is not the latest revision. It needs `edit_preconditions: 1`. |

### Extension import contract

Ardia 2.0.3.10 checks for `ardia_site_import` in `GET /v1/health` before it downloads a site card. It sends the original file or parsed site data to `POST /v1/site-imports`; the companion never requests the site URL. The companion checks for matching working content and, for unchanged original assets, an existing import. It checks and saves in one transaction. The desktop app can stay closed. Ardia 2.0.3.13 requires `ardia_site_processing: 1` and sends site API data without mapping card fields in the browser.

For file imports outside the site flow, Ardia and the desktop app use the asset and import endpoints below. Original-file imports record provenance.

1. Keep the existing in-browser APNG chunk transfer. From the worker, upload the reassembled original bytes to `POST /v1/assets`. For an authenticated asset read, use `fetch` then a Blob URL rather than a token in an image URL.
2. Call `POST /v1/imports` with the digest, `kind: "card"`, and provenance. PNG/APNG card text can be read from `chara` or `ccv3` text chunks, including compressed chunks. The image is not decoded or re-encoded. Embedded books are extracted and the imported revision is pinned.
3. Use the returned `card_id` to open the card. The API keeps its editable document and lorebook link separate. To build an extension-compatible card payload, fetch the resolved book revision and insert the linked document back into `character_book` in the proper card data object. Standalone SillyTavern world info and embedded Character Card lorebooks are stored as supplied, not converted between formats.
4. To stage an upstream update, pass the existing `card_id` with a new card import. The import records the new original and any embedded lorebook, but does **not** change the current working card. Apply a cover or lorebook change explicitly via a patch.

Files are deduplicated by bytes, not cards. Keep ordinary import duplicate detection separate from asset identity. Don't fall back silently to IndexedDB after a future cutover to the companion.

### Use the companion as Ardia's active library

This section describes the historical **2.0.3.8 source candidate**. Use the [compatibility workspace](../character-card-manager-compat/README.md#ardia-fork--botbooru) for newer Ardia candidates. The v3 database migration backfills private metadata from copy receipts. Use `ccm-companion migrate` to run the pending migrations.

1. Back up the browser library and any existing app library.
2. Close other Manager tabs and finish pending imports.
3. In the candidate, open **Settings → paired-folder settings → Copy to local companion**.
4. Choose **Preview copy** and resolve any skipped records.
5. Enter the pairing token and choose **Verify copy and switch library**.
6. Reopen the Manager and refresh any open card-site tabs.

The switch requires an accepted copy or matching receipt for every current source card. A mismatch, unsupported card, or copy error blocks the switch. There is no automatic reconciliation of conflicting source edits. The candidate preserves the local IndexedDB copy and turns off paired-folder sync while paired. It does not roll back to IndexedDB if the companion stops.

Ardia keeps the pairing token in extension-origin IndexedDB, isolated from site content scripts. The companion pins the database identity on requests. If the token or port changes, use **Reconnect active library** on the same settings page. Reconnect cannot change which database Ardia uses.

The library UI still loads card text for its existing filters and token estimates. It fetches covers separately as they become visible and reads the complete cover for details and export. The backend does not generate thumbnails yet.

### Copy an Ardia library before cutover

The same-ID Ardia **2.0.3.7 source candidate** has a **Copy to local companion** page under Settings → paired-folder settings. It is separate from the existing card store and doesn't change which database the extension uses. Check it first in a disposable profile. Copy receipts need schema v2 or later. Run `ccm-companion migrate` for an older store.

1. Start the companion with the exact extension origin (see above).
2. In the extension, choose **Preview copy**. The preview reads cards one at a time without upgrading or writing IndexedDB. It does not contact the companion.
3. Review skipped rows. This first pass supports inline PNG/APNG covers and cards with no cover. It does not fetch URL avatars, copy non-PNG images, read the paired folder, or migrate settings or credentials.
4. Paste the pairing token and choose **Copy eligible cards**. The extension verifies each uploaded image digest and size and checks the copy acknowledgment. If the copy is interrupted, the same source snapshot can be retried; it will not overwrite app edits.
5. Inspect the copies before any cutover. The current working lorebook becomes a pinned revision; artwork is stored byte-for-byte as a cover, not claimed to be the original source file. Private notes and other legacy metadata stay in the receipt, separate from portable character data. Source IndexedDB remains intact.

## Storage notes

Asset upload publishes the completed file before registering its metadata. Import records, card documents, and lorebook links commit together in SQLite. A failed import can leave an unused uploaded asset; this version does not delete or garbage-collect originals. Use the [backup and restore runbook](#back-up-the-library) for a verified copy of the database and its assets. Treat the pairing token as a secret, not part of a portable card export.
