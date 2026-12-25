# Character Cabinet

This workspace owns the Wails desktop app, the Go companion, and the library API. Ardia is a separate client in the [compatibility workspace](../character-card-manager-compat/CLAUDE.md).

| Task | Open |
|---|---|
| Use or launch the desktop app | [Desktop guide](README.md#wails-desktop-manager) |
| Change desktop cards, artwork, or lorebook UI | [Desktop ownership](CONTEXT.md#desktop) |
| Change pairing, API behavior, or Ardia integration | [Shared API and Ardia](CONTEXT.md#shared-api-and-ardia) |
| Change imports, storage, origin badges, or export | [Library objects](CONTEXT.md#library-objects) |
| Install, restart, inspect logs, back up, or restore | [macOS runbook](README.md#macos-companion-operations) |
| Change the service or backup process | [Local operations](CONTEXT.md#local-operations) |
| Check the effect and tests for a change | [Change impact](CONTEXT.md#change-impact) |

Read one matching section before opening implementation files. [Workspace boundaries](CONTEXT.md#boundaries) govern approval and data handling.

## Maintain this catalog

Edit `CLAUDE.md` only. From this folder, generate its twins with `for f in AGENTS.md routing.md; do cp CLAUDE.md "$f"; done`.
Check both with `cmp CLAUDE.md AGENTS.md && cmp CLAUDE.md routing.md`.
