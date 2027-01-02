# Character Development: Capture Foundation

**Status:** Proposal. This plan covers private conversation capture and review. [Developing characters from chat history](character-development.md) describes how to use that material later.

## Goal

Preserve the details that are hard to reconstruct after a chat: the character you used, the replies you considered, and your reactions. Leave analysis and character edits for later.

**Character Cabinet must work without SillyTavern.** Users can also import and review conversations without installing a chat application or an extension.

## How to use this plan

**Work through Phases 1–12 in order.** This sequence prioritizes automatic chat archiving before annotations and review.

1. Choose the first unchecked phase in the list.
2. Ask for that phase only. For example: “Implement Phase 1 of `character-development-capture-plan.md`. Run its checks and stop.”
3. Review the result against the phase’s **Done when** criteria.
4. Mark the phase complete only after its checks pass.

### Progress

- [x] [Phase 1: Private archive](#phase-1-private-archive)
- [x] [Phase 2: Manual imports and card matching](#phase-2-manual-imports-and-card-matching)
- [ ] [Phase 3: Capture permissions](#phase-3-capture-permissions)
- [ ] [Phase 4: One-time profile import](#phase-4-one-time-profile-import)
- [ ] [Phase 5: Automatic file import](#phase-5-automatic-file-import)
- [ ] [Phase 6: Native extension pairing](#phase-6-native-extension-pairing)
- [ ] [Phase 7: Live replies and corrections](#phase-7-live-replies-and-corrections)
- [ ] [Phase 8: Character snapshots](#phase-8-character-snapshots)
- [ ] [Phase 9: Desktop annotations](#phase-9-desktop-annotations)
- [ ] [Phase 10: In-chat annotations](#phase-10-in-chat-annotations)
- [ ] [Phase 11: Combined capture](#phase-11-combined-capture)
- [ ] [Phase 12: Development inbox](#phase-12-development-inbox)

### Milestones

| After phase | What you can do |
|---|---|
| 2 | Import chats manually and link them to cards. |
| 5 | Archive saved SillyTavern chats automatically without a native extension. |
| 7 | Preserve live replies before edits, including corrections and swipe selections. |
| 8 | See which character snapshot each generation used. |
| 10 | Annotate replies in Cabinet or SillyTavern. |
| 11 | Combine live capture with file recovery for the same profile. |
| 12 | Review observations across characters in one inbox. |

Until Phase 11 passes, use only one automatic capture method per profile.

**SillyTavern remains optional.** For manual imports and desktop review alone, complete Phases 1, 2, 9, and 12. The [phase instructions](#phase-instructions) list the minimum prerequisites for each feature.

## Three independent choices

| Layer | What it does | What it requires |
|---|---|---|
| Character Cabinet | Manages cards, versions, lorebooks, galleries, ratings, imports, and exports | No chat software or chat archive |
| Character Development | Stores private conversations, character snapshots, and message annotations | A manual import, pasted text, or an enabled source |
| SillyTavern integration | Automates capture from local files or live events | Explicit permission for each capture method |

The archive belongs to Cabinet. SillyTavern is one source of conversation data. Another chat application can use the same archive without adopting SillyTavern’s file layout or event names.

### Supported configurations

| Configuration | What the user gets |
|---|---|
| Cabinet alone | The existing desktop experience, with no integration setup or warnings |
| Cabinet and the browser extension | Existing site saves, browsing, exports, and optional card transfers |
| Cabinet and manual imports | Private review of selected JSONL files or pasted conversations |
| Cabinet and the SillyTavern file importer | Automatic archiving of saved conversations without a SillyTavern extension |
| Cabinet and the native SillyTavern extension | Live capture and in-chat annotations without granting directory access |
| Cabinet with both capture methods | Live observations plus recovery of saved messages after a connection gap |

## Settings and consent

All SillyTavern capture settings default to **off**. The existing browser extension’s card transfer permission does not grant chat access.

```text
Settings → Integrations → SillyTavern                        [ Off ]

  Automatic chat import                                    [ Off ]
    Local profile directory                              [ Browse ]
    Import existing conversations                        [ Review ]

  Live message capture                                     [ Off ]
  Character snapshots                                      [ Off ]
  In-chat annotations                                      [ Off ]
    Native extension                                   [ Pair… ]

  Excluded characters and conversations                 [ Manage ]
  Capture status                                         [ Pause ]
```

- **Off:** Cabinet does not search for SillyTavern, read its files, start a watcher, or attempt a connection. It rejects incoming capture requests. A missing installation produces no warning.
- **Enabled:** Only the selected capture methods run. File import requires a directory that the user selects. Live features require a separate pairing with the native extension.
- **Existing chats:** The user can preview the scope before importing historical conversations. Enabling capture alone does not import the full history.
- **Paused:** Both capture methods stop. The archive remains available for review. Resuming must not silently import conversations from the paused period.
- **Disabled after use:** Cabinet stops collection and retains the archive. The user can revoke pairing or delete archived conversations separately.

Exclusions apply to both capture methods. Cabinet must not silently restore excluded or deliberately deleted conversations during a later scan.

## What to preserve

| Record | Details | Why it matters later |
|---|---|---|
| Conversation | Source, profile, source reference, title, participants, timestamps, and branch relationships when available | Distinguishes storylines and supports repeat imports |
| Message | Speaker, text, timestamp, and position in the captured conversation | Preserves the exchange around a reply |
| Reply alternative | Text, selection, and available generation metadata for each alternative | Shows which options the user considered |
| Correction | Original and revised text when Cabinet observed both | Shows what the user changed without guessing why |
| Generation | Model, API, preset name, and snapshot reference when available | Distinguishes changes in the character from changes in the generation settings |
| Character snapshot | Character data the chat application exposed at the time, including local edits and available lorebook context | Preserves the character even if the working card changes later |
| Annotation | Marker, optional note, timestamp, and the specific message or reply revision | Keeps the user’s reaction attached to the exact text they saw |

Record what each source actually supplies. Leave missing information unknown. A selected reply is not necessarily a favorite, and a regeneration is not necessarily a rejection.

### Character identity and snapshots

A conversation links to a Cabinet card by its stable library ID after a reliable match or user confirmation. A name alone is not sufficient. Ambiguous conversations stay unlinked until the user chooses a card.

The character in SillyTavern can differ from the latest Cabinet version. For example, the user can edit the character in SillyTavern after importing it.

- Capture the available character data at chat creation and before a new generation when snapshots are enabled.
- Reuse an existing snapshot when the relevant data has not changed.
- Link later generations to a new snapshot when the character changes during a chat.
- Label a snapshot taken during a historical import as an import-time observation, not the original chat state.
- Keep snapshots separate from upstream versions and local checkpoints. Capture never edits the working card or creates a card version.

A character snapshot is not a complete record of the prompt. Preset names alone cannot reproduce settings that the user later changed.

## Capture methods

### 1. Manual import

The user selects a conversation file or pastes text in Cabinet. Cabinet previews the conversation and suggests a card association. The user can confirm the match or leave the conversation unlinked.

This path needs no SillyTavern installation, directory access, background process, or live extension. It also gives users of other chat applications a way to start.

### 2. Read-only SillyTavern file import

The Go companion reads saved JSONL conversations under the selected local profile. A persistent companion can continue importing while the desktop window is closed. Cabinet does not install a background service just for capture.

The importer can recover saved messages, timestamps, retained swipes, selected replies, and available model or branch metadata. A saved file cannot reliably reveal overwritten text, discarded alternatives, or the original preset.

SillyTavern can rewrite a whole conversation when a message changes. The importer must handle edits and renames, not just new lines. Repeated imports must not duplicate messages or detach annotations from earlier revisions.

A failed or incomplete read must leave the last successful archive intact. A missing directory must not block Cabinet startup or ordinary library operations.

### 3. Optional native SillyTavern extension

The extension uses SillyTavern’s public context and event APIs. It does not patch SillyTavern or require the Cabinet browser extension.

The following event names come from the local SillyTavern 1.20.2 source. Test their timing with synthetic chats before relying on them.

| Event | Capture opportunity |
|---|---|
| `CHAT_CREATED` | Record the chat association and initial character snapshot. |
| `GENERATION_STARTED` | Record available character and preset information for an actual reply. Exclude dry runs and background requests. |
| `MESSAGE_RECEIVED` | Preserve the generated reply and available model information before a later edit. Distinguish greetings from generated replies. |
| `MESSAGE_SWIPED` | Record a change in the selected alternative. |
| `MESSAGE_EDITED` | Compare the revised text with the previously captured reply. The event alone does not supply the original. |
| `MESSAGE_SWIPE_DELETED` | Record which alternative disappeared if Cabinet previously observed it. |
| `CHAT_RENAMED` | Keep the conversation association when the title changes. |

Live capture must not interrupt chat generation if Cabinet is unavailable. The extension must show capture gaps rather than claim a complete history. File import can recover only what SillyTavern still holds.

When both methods run, they must identify the same conversation and reply revisions. A later file scan must not erase live corrections or duplicate a conversation. Uncertain matches require review.

## Annotations and review

The desktop conversation browser and the optional in-chat menu use the same markers. Each marker takes one action. Notes are optional.

| Marker | What the user wants to remember |
|---|---|
| Favorite | A particularly enjoyable response |
| In character | Behavior worth preserving |
| Out of character | A break in characterization |
| Great dialogue | A distinctive example of the character’s voice |
| Discovery | A possible trait or backstory detail |
| Lore | A setting, event, or supporting character |
| Relationship | A development specific to one storyline |
| Scene | A possible alternate greeting or scenario |
| Contradiction | A conflict with established information |

For example, a user marks Mara’s reply about reheating soup as **Great dialogue**. Later, they edit the reply and choose a different alternative. The annotation must still open the original wording with the preceding question.

A card’s **Conversations** section shows its chats, last activity, message counts, available model information, snapshots, and annotations. A private **Development inbox** groups unreviewed observations across cards. Each item opens the supporting exchange.

Reviewers can accept or reject an observation. Acceptance means “keep this for later,” not “edit the card.” A future editing workflow can mark an observation as applied after the user approves a change.

## Privacy and data ownership

- Store conversations and annotations locally, outside the source tree and portable card documents.
- Keep chat data out of card exports, ordinary library responses, and logs.
- Never send conversations to an external model without separate, explicit approval.
- Limit file reads to approved paths within the selected profile. Never read credentials or modify SillyTavern files.
- Give the native extension a revocable, capture-only permission. Never expose the library pairing token or general library access to the extension.
- Respect read-only mode for archive writes. No capture method can bypass it.
- Let users delete an archived conversation and its private observations without changing the source chat or working card.
- Explain backup coverage and retention before enabling capture. Deleting an archive record does not erase earlier backups.

## Repository boundaries

| Repository | Responsibility |
|---|---|
| `character-cabinet/` | Desktop review, private archive, companion API, manual import, and optional read-only SillyTavern file import |
| `character-cabinet-extension/` | Existing browser features and optional card transfers. No chat capture permission required. |
| `character-cabinet-sillytavern/` | Proposed separate repository for the optional native extension, live observations, and in-chat annotations |

Cabinet builds, tests, and runs without either extension repository. The native extension installs separately. No SillyTavern core changes are required by this design.

## Phase instructions

For each phase, use synthetic chats and disposable libraries. Add a regression test for the phase’s acceptance criteria. Run the applicable [acceptance checks](#acceptance-checks) before marking the phase complete. Record what passed and what remains unverified.

Stop after the selected phase. A completed phase does not authorize a live installation, service restart, profile scan, or library migration. Any schema upgrade requires separate approval and the existing [backup and migration procedure](README.md#create-or-upgrade-a-library).

### Phase 1: Private archive

**Requires:** Nothing. **Scope:** Cabinet companion and private storage.

1. Store conversations, source references, messages, and observed reply revisions under stable archive IDs.
2. Support saving, reading, and deleting a synthetic conversation through the companion.
3. Enforce read-only mode and the [privacy rules](#privacy-and-data-ownership).
4. Document backup coverage, restore behavior, and retention before accepting real data.

**Done when:** A test saves a conversation, reopens the archive, and retrieves the same messages. Deletion removes the conversation. Read-only mode rejects writes. A unique test phrase appears nowhere in logs, ordinary card responses, or card exports.

**Result:** Complete in source. `internal/store/conversations_test.go` checks persistence, stable IDs, deletion, read-only writes, and the schema upgrade gate. `internal/api/conversations_test.go` checks privacy, token separation, card responses, and PNG exports. `cmd/ccm-companion/conversations_test.go` checks a running companion with separate credentials. `cmd/ccm-companion/backup_test.go` checks backup and restore, including deletion after backup. The full Go race suite and all desktop tests passed. No live library upgrade or deployment was performed.

### Phase 2: Manual imports and card matching

**Requires:** Phase 1. **Scope:** Cabinet desktop and companion. This is the first usable manual workflow.

1. Preview a selected JSONL file or pasted conversation before saving anything.
2. Preserve available speakers, timestamps, alternatives, selections, and generation metadata.
3. Offer a confirmed card match or an unlinked import when identity is uncertain.
4. Add a conversation list and transcript viewer for linked and unlinked chats.
5. Let users correct a link or delete an archived chat without changing the source.

**Done when:** With SillyTavern absent, import a sample chat and reopen it from the correct card. Two cards with identical names require a choice. Canceling the preview saves nothing. An invalid file leaves the archive intact.

**Result:** Complete in source. `internal/store/conversations.go` stores optional titles and header metadata and computes summary source, message count, last activity, and model lists without schema changes. `internal/api/api.go` advertises `conversations: 1` only when a separate archive token is configured and adds `GET /v1/conversations` and `PATCH /v1/conversations/{id}`. `internal/libraryclient/client.go` isolates the archive token and enforces read-only mode. `internal/desktop/conversation_parse.go`, `cmd/cabinet-desktop/import.go`, `cmd/cabinet-desktop/web/conversations.js`, and `cmd/cabinet-desktop/web/manager.js` provide preview, cancel, name-based match guidance (defaulting to unlinked and requiring explicit choice on duplicate names), transcript viewing with collapsible metadata, relinking, `<dialog>` delete confirmation, and the card-level Conversations section. Wails bindings were regenerated. `go mod verify`, `go vet -tags desktop ./...`, `go test -race -tags desktop ./...`, all 34 desktop JS tests, `update-desktop.test.sh`, and headless Chrome end-to-end checks against a disposable companion passed with no console errors or transcript log leaks. The live library, installed app, native macOS file picker dialog, and SillyTavern were not touched or tested.

### Phase 3: Capture permissions

**Requires:** Phase 2. **Scope:** Shared Cabinet controls for both optional capture methods.

1. Implement the [consent rules](#settings-and-consent) with all capture permissions off by default.
2. Enforce pause, exclusions, deletion, and read-only mode in the companion before saving any incoming data.
3. Require separate approval for historical imports and previously paused periods.
4. Keep unavailable capture methods disabled until their phases are complete.

**Done when:** Synthetic capture requests cannot bypass a disabled, paused, excluded, or read-only state. Existing chats remain readable. A fresh Cabinet installation performs no SillyTavern discovery, scans, or connection attempts.

### Phase 4: One-time profile import

**Requires:** Phase 3. **Scope:** Cabinet only. No native extension or background monitoring.

1. Let the user select a local SillyTavern profile directory.
2. Limit reads to approved chat files within that directory, including when paths contain symbolic links.
3. Preview existing conversations and import only the confirmed selection.
4. Reuse the manual importer and preserve source identities for repeat imports.

**Done when:** Import one of two synthetic chats twice. Cabinet stores one conversation and leaves the other untouched. An out-of-scope link cannot expose a file. The source files remain unchanged. No background scan starts.

### Phase 5: Automatic file import

**Requires:** Phase 4. **Scope:** Cabinet companion and desktop status controls.

1. Add an explicit switch for automatic imports while the companion runs.
2. Track new saves, rewrites, renames, and retained alternatives without duplicating conversations.
3. Keep the last successful archive entry after a partial read or missing directory.
4. Show the last successful import and any gaps that require review.

**Done when:** A disposable persistent companion imports a new message while the desktop is closed. Renaming and rescanning preserve one conversation. A partial write loses nothing. Resuming skips paused history unless the user approves it. Deleted chats stay deleted.

### Phase 6: Native extension pairing

**Requires:** Phase 3. **Scope:** Cabinet and the separate `character-cabinet-sillytavern/` repository.

1. Create an optional native extension that uses SillyTavern’s public APIs.
2. Add explicit pairing with a revocable, capture-only permission.
3. Show pairing status and a revocation control in Cabinet.
4. Verify the connection with a synthetic test event before sending any chat content.

**Done when:** Pairing works without directory access or the Cabinet browser extension. The extension cannot list or edit cards. Revocation blocks the next test event. Cabinet still starts normally without the extension.

### Phase 7: Live replies and corrections

**Requires:** Phase 6. **Scope:** Native extension and Cabinet companion.

1. Verify the [event timing](#3-optional-native-sillytavern-extension) in an isolated SillyTavern installation.
2. Capture completed replies, available model and preset details, swipe selections, and observed corrections.
3. Distinguish greetings and real replies from dry runs, background requests, and incomplete streams.
4. Report missed events without interrupting the chat when Cabinet is unavailable.

**Done when:** Generate a reply, select another swipe, and edit it. The archive shows both alternatives and the observed correction exactly once. Streaming and non-streaming tests pass. A disconnected companion does not block chat. No directory access is necessary.

### Phase 8: Character snapshots

**Requires:** Phase 7. **Scope:** Native extension, companion, and desktop viewer.

1. Add a separate opt-in for [character snapshots](#character-identity-and-snapshots).
2. Capture available character data at chat creation and before actual reply generation.
3. Reuse unchanged snapshots and link each generation to the state observed at that time.
4. Show snapshot timing and missing details without substituting the current Cabinet card.

**Done when:** Two replies with unchanged character data share a snapshot. A character edit creates a new snapshot for the next reply. A preset change updates generation metadata without rewriting earlier records. Cabinet creates no card versions.

### Phase 9: Desktop annotations

**Requires:** Phase 2. **Scope:** Cabinet desktop and companion.

1. Add the [message markers](#annotations-and-review) and optional notes to the transcript viewer.
2. Attach each annotation to the exact reply revision and its surrounding exchange.
3. Support editing and removing annotations without changing the transcript.

**Done when:** Mark one alternative as **Great dialogue**. Select a different alternative in the test data. Reopening the marker still shows the original reply and preceding question. Deleting the archived chat removes its annotations.

### Phase 10: In-chat annotations

**Requires:** Phases 7 and 9. **Scope:** Native extension and Cabinet. Snapshots and the inbox are optional.

1. Add a separate opt-in for the in-chat marker menu.
2. Reuse the desktop markers and exact reply revision references.
3. Show whether Cabinet saved a marker or could not receive it.

**Done when:** Mark a reply inside SillyTavern, then change swipes. The desktop opens the marked wording and its context. An unavailable companion never produces a false success. Disabling the menu stops annotation capture.

### Phase 11: Combined capture

**Requires:** Phases 5 and 7. **Scope:** Cabinet companion and review UI. Until this phase passes, enable only one automatic capture method per profile.

1. Match live events to saved conversations and reply revisions across both sources.
2. Recover missing saved messages after a connection gap without replacing observed corrections.
3. Send uncertain matches to review instead of silently joining or duplicating conversations.
4. Apply permissions, exclusions, and deletion decisions consistently across both sources.

**Done when:** Capture a chat live, disconnect, save another reply, reconnect, and rescan. One conversation contains each observed revision once. Existing annotations still open the correct text. A second scan makes no changes. Excluded and deleted conversations stay absent.

### Phase 12: Development inbox

**Requires:** Phase 9. **Scope:** Cabinet desktop. This phase does not require automatic capture.

1. List unreviewed annotations across cards with links to their original exchanges.
2. Allow review by character and marker.
3. Save **Accepted** or **Rejected** decisions separately from the card.

**Done when:** Review annotations from two characters. After reopening Cabinet, only pending items remain in the unreviewed list. Neither decision changes card text, lorebooks, or version history.

### Outside these phases

The capture foundation does not require an LLM. Defer conversation scoring, preference analysis, card edits, lorebook suggestions, and memory injection. The [character development proposal](character-development.md) covers that later work.

## Acceptance checks

Use disposable libraries, synthetic conversations, and an isolated SillyTavern installation. Never test against a live profile.

| Scenario | Expected result |
|---|---|
| Install Cabinet without SillyTavern or either extension | Core features work. No scan, connection attempt, setup prompt, or missing-integration warning occurs. |
| Import a transcript manually with the integration off | The user can review and annotate it. Background capture stays off. |
| Enable file import without the native extension | Only approved files enter the archive. Repeated scans create no duplicates. |
| Enable live capture without directory access | The extension records permitted events without reading the profile directory. |
| Edit a reply, change swipes, rename the chat, and rescan | The archive preserves the observed revisions and the original annotation target. |
| Change the character or preset during a chat | Later replies reference the new observed state. Earlier replies retain their original references. |
| Import an old chat with missing metadata or ambiguous card names | Cabinet shows unknown values or requests a match. It does not invent historical details. |
| Pause, exclude, disable, or revoke access | Collection stops for the affected scope. Existing observations remain available until explicitly deleted. |
| Delete an archived conversation and rescan | The conversation stays deleted from Cabinet. The SillyTavern source remains unchanged. |
| Export a card after capture | The export contains no transcript, annotation, or capture credential. The card’s version history remains unchanged. |
