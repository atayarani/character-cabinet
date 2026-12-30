#!/bin/bash
# Installs a desktop app from a disk image, or replaces it atomically.
# It changes only the app bundle: no libraries, settings, or services.
set -euo pipefail

fail() { printf '%s\n' "$1" >&2; exit 1; }

if [[ $(uname -s) != Darwin || $# -ne 4 || ( $1 != install && $1 != update ) ]]; then
  fail 'On macOS, run: bash scripts/install-desktop.sh install|update <dmg> <destination.app> <bundle-id>'
fi
action=$1 dmg=$2 app=$3 id=$4
[[ -f $dmg ]] || fail "No disk image at $dmg."
[[ $app == /*.app ]] || fail 'Use an absolute .app destination.'
parent=$(dirname -- "$app")
[[ -d $parent ]] || fail "No directory at $parent."
parent=$(cd -- "$parent" && pwd -P)
app=$parent/$(basename -- "$app")

verify() {
  [[ -d $1 && ! -L $1 ]] &&
    [[ $(plutil -extract CFBundleIdentifier raw -o - "$1/Contents/Info.plist" 2>/dev/null) == "$id" ]] &&
    codesign --verify --deep --strict "$1"
}
# Ask for the executables in use, not process names: a process can be started
# through a link or another spelling of the path.
running() { [[ -n $(/usr/sbin/lsof -t -a -d txt +D "$app/Contents" 2>/dev/null) ]]; }
# Flag 2 swaps two paths atomically. Flag 4 refuses to overwrite.
rename_path() {
  swift -e 'import Darwin
let a = CommandLine.arguments
if renameatx_np(AT_FDCWD, a[1], AT_FDCWD, a[2], a[3] == "swap" ? UInt32(RENAME_SWAP) : UInt32(RENAME_EXCL)) != 0 {
  perror("rename"); exit(1)
}' "$1" "$2" "$3"
}

if [[ $action == install ]]; then
  [[ ! -e $app && ! -L $app ]] || fail "$app already exists. Run make update-desktop."
else
  [[ -d $app && ! -L $app ]] || fail "No app to update at $app."
  [[ $(plutil -extract CFBundleIdentifier raw -o - "$app/Contents/Info.plist" 2>/dev/null) == "$id" ]] ||
    fail "$app is a different app. Nothing changed."
fi

work=$(mktemp -d)
stage=$(mktemp -d "$parent/.desktop-update.XXXXXX")
mounted=
cleanup() {
  if [[ -n $mounted ]]; then hdiutil detach "$work/mount" -quiet || true; fi
  rm -rf -- "$work" ${stage:+"$stage"}
}
trap cleanup EXIT

hdiutil verify -quiet "$dmg" || fail 'The disk image did not pass verification.'
hdiutil attach "$dmg" -nobrowse -readonly -noautoopen -mountpoint "$work/mount" -quiet
mounted=1
sources=("$work/mount/"*.app)
[[ ${#sources[@]} -eq 1 && -d ${sources[0]} ]] || fail 'Expected one app in the disk image.'
new="$stage/$(basename -- "$app")"
ditto "${sources[0]}" "$new"
verify "$new" || fail 'The new app did not pass verification. Nothing changed.'

if [[ $action == install ]]; then
  rename_path "$new" "$app" exclusive
  printf 'Installed %s\n' "$app"
  exit 0
fi
if running; then fail 'Quit the app before you update it.'; fi
# The swap moves the previous bundle into the staging directory. Do not let an
# exit or a signal remove that directory until the installed app verifies.
kept=$stage
stage=
if ! rename_path "$new" "$app" swap; then
  stage=$kept
  fail 'Could not replace the app. Nothing changed.'
fi
if ! verify "$app"; then
  rename_path "$new" "$app" swap || fail "Could not restore. The previous app is at $new."
  stage=$kept
  fail 'The installed app did not pass verification. The previous app was restored.'
fi
stage=$kept
printf 'Updated %s\n' "$app"
