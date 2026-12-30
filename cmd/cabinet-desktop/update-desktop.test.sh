#!/bin/sh
# Run from the project folder with sh cmd/cabinet-desktop/update-desktop.test.sh.
# It installs only into a temporary APP_DIR from small fixture disk images.
set -eu
stage=$(mktemp -d)
running=
trap 'if [ -n "$running" ]; then kill "$running" 2>/dev/null || true; fi; rm -rf "$stage"' EXIT
export HOME="$stage/home"
mkdir "$HOME" "$stage/apps"
apps="$stage/apps"
app="$apps/Character Cabinet.app"
previous="$apps/Character Card Manager.app"

# fixture <bundle.app> <executable> <bundle-id>: a signed app whose binary waits.
fixture() {
  mkdir -p "$1/Contents/MacOS"
  printf '#include <unistd.h>\nint main(void) { sleep(60); return 0; }\n' | cc -x c -o "$1/Contents/MacOS/$2" -
  plutil -create xml1 "$1/Contents/Info.plist"
  plutil -insert CFBundleIdentifier -string "$3" "$1/Contents/Info.plist"
  plutil -insert CFBundleExecutable -string "$2" "$1/Contents/Info.plist"
  plutil -insert CFBundlePackageType -string APPL "$1/Contents/Info.plist"
  codesign --force --sign - "$1"
}
image() {
  hdiutil create -quiet -volname fixture -srcfolder "$stage/$1" -format UDZO "$stage/$1.dmg"
}
fixture "$stage/new/Character Cabinet.app" cabinet-desktop local.character-card-manager
fixture "$stage/other/Character Cabinet.app" cabinet-desktop local.something-else
image new
image other
printf 'not a disk image\n' > "$stage/broken.dmg"

run() { make "$1" APP_DIR="$apps" DMG="$2" > "$stage/make.log" 2>&1; }
refused() {
  if run "$1" "$2"; then printf 'Expected %s to fail.\n' "$1" >&2; exit 1; fi
}

# Install only if absent.
run install-desktop "$stage/new.dmg" || { cat "$stage/make.log" >&2; exit 1; }
codesign --verify --deep --strict "$app"
refused install-desktop "$stage/new.dmg"
grep -q 'already exists' "$stage/make.log"
rm -rf "$app"

# Failed updates keep the previous app, under its previous name.
fixture "$previous" ccm-desktop local.character-card-manager
inode=$(stat -f %i "$previous")
refused install-desktop "$stage/new.dmg"
for bad in broken other; do
  refused update-desktop "$stage/$bad.dmg"
  test ! -e "$app"
  test "$inode" = "$(stat -f %i "$previous")"
  codesign --verify --strict "$previous"
done

# A running app blocks the update.
"$previous/Contents/MacOS/ccm-desktop" &
running=$!
refused update-desktop "$stage/new.dmg"
grep -q 'Quit the app' "$stage/make.log"
test -d "$previous"
kill "$running"
wait "$running" 2>/dev/null || true
running=

# The update renames the previous app and replaces the whole bundle.
mkdir -p "$HOME/.config/character-card-manager"
printf 'token fixture\n' > "$HOME/.config/character-card-manager/pairing-token"
run update-desktop "$stage/new.dmg" || { cat "$stage/make.log" >&2; exit 1; }
test ! -e "$previous"
test ! -e "$app/Contents/MacOS/ccm-desktop"
test -x "$app/Contents/MacOS/cabinet-desktop"
codesign --verify --deep --strict "$app"
test "$(ls -A "$apps")" = 'Character Cabinet.app'
test "$(cat "$HOME/.config/character-card-manager/pairing-token")" = 'token fixture'

"$app/Contents/MacOS/cabinet-desktop" &
running=$!
refused update-desktop "$stage/new.dmg"
kill "$running"
wait "$running" 2>/dev/null || true
running=

# A different installed app is never replaced.
rm -rf "$app"
fixture "$app" cabinet-desktop local.something-else
refused update-desktop "$stage/new.dmg"
grep -q 'different app' "$stage/make.log"
