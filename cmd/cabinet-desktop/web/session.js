import { ApprovePairing, Backup, Connect, InitializeLibrary, SetReadOnly, StartCompanion, UpgradeLibrary } from './bindings/github.com/atayarani/character-cabinet/internal/desktop/session.js';

const $ = id => document.getElementById(id);
const errorText = error => error?.message || String(error);
const libraryDialog = $('library-dialog');
let current;
let opened = false;
let lost = false;
let busy = false;

function show(state) {
  current = state;
  const ready = state.phase === 'ready';
  document.body.classList.toggle('read-only', state.readOnly);
  // inert blocks the pointer and the keyboard, and keeps the saved rating visible.
  document.querySelector('.rating-actions').inert = state.readOnly;
  const mode = state.readOnly ? 'Read-only' : 'Read-write';
  $('mode-badge').hidden = !ready;
  $('mode-badge').textContent = state.readOnly ? `${mode} · ${state.reason}` : mode;
  $('library-mode').textContent = state.readOnly ? `${mode}. ${state.reason}` : `${mode}. You can edit the library.`;
  $('library-location').textContent = state.location;
  $('library-companion').textContent = state.companion;
  $('library-identity').textContent = state.libraryID;
  $('library-toggle').textContent = state.readOnly ? 'Allow editing' : 'Open read-only';
  $('library-toggle').hidden = state.readOnly && !state.canAllowEditing;
  document.dispatchEvent(new Event('librarymode'));

  // Hide every library view without a connection, and close this dialog.
  document.body.classList.toggle('disconnected', !ready);
  if (!ready) libraryDialog.close();
  if (!ready && opened) lost = true;
  $('setup').hidden = ready;
  $('setup-message').textContent = state.message;
  $('setup-details').textContent = [
    state.expectedID && `Paired library: ${state.expectedID}`,
    state.libraryID && `Library found: ${state.libraryID}`,
    state.readOnly && `Read-only. ${state.reason}`,
  ].filter(Boolean).join('\n');
  $('setup-initialize').hidden = state.phase !== 'initialize';
  $('setup-start').hidden = state.phase !== 'start';
  $('setup-start').textContent = state.readOnly ? 'Open read-only' : 'Start companion and edit';
  $('setup-start-read-only').hidden = state.phase !== 'start' || state.readOnly;
  $('setup-upgrade').hidden = state.phase !== 'upgrade';
  $('setup-pair').hidden = state.phase !== 'pairing';
  $('setup-allow').hidden = ready || !state.canAllowEditing;
  $('setup-retry').hidden = ready;

  // Load the library again. It can differ from the one on screen.
  if (ready && lost) location.reload();
  if (ready && !opened) {
    opened = true;
    $('library').hidden = false;
    // The library view loads cards on import, so import it only after a connection.
    void import('./manager.js');
  }
}

async function run(action, working = 'Working…') {
  if (busy) return;
  busy = true;
  for (const button of document.querySelectorAll('#setup button, #library-dialog button')) button.disabled = true;
  $('setup-message').textContent = $('library-status-line').textContent = working;
  try {
    const done = await action();
    $('library-status-line').textContent = typeof done === 'string' ? done : '';
  } catch (error) {
    $('setup-message').textContent = $('library-status-line').textContent = errorText(error);
  } finally {
    busy = false;
    for (const button of document.querySelectorAll('#setup button, #library-dialog button')) button.disabled = false;
  }
}

$('setup-retry').addEventListener('click', () => void run(async () => show(await Connect()), 'Connecting…'));
$('setup-initialize').addEventListener('click', () => void run(async () => show(await InitializeLibrary())));
$('setup-start').addEventListener('click', () => void run(async () => show(await StartCompanion())));
$('setup-start-read-only').addEventListener('click', () => void run(async () => {
  await SetReadOnly(true);
  show(await StartCompanion());
}));
$('setup-upgrade').addEventListener('click', () => void run(async () => {
  const backup = await UpgradeLibrary(true);
  show(await Connect());
  // The library view covers this line, so open the dialog that shows it.
  if (current.phase === 'ready') libraryDialog.showModal();
  else $('setup-details').textContent += `\nBackup: ${backup}`;
  return `Library upgraded. Backup: ${backup}`;
}, 'Backing up and upgrading the library…'));
$('setup-pair').addEventListener('click', () => void run(async () => show(await ApprovePairing(current.libraryID))));
$('setup-allow').addEventListener('click', () => void run(async () => show(await SetReadOnly(false))));
// The library views close on Escape. Keep that key inside this dialog.
libraryDialog.addEventListener('keydown', event => { if (event.key === 'Escape') event.stopPropagation(); });
$('mode-badge').addEventListener('click', () => libraryDialog.showModal());
$('library-toggle').addEventListener('click', () => void run(async () => show(await SetReadOnly(!current.readOnly))));
$('library-backup').addEventListener('click', () => void run(async () => `Backup verified: ${await Backup()}`, 'Backing up the library…'));

void run(async () => show(await Connect()), 'Connecting…');
