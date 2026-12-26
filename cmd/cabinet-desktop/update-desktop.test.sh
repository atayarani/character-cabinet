#!/bin/sh
# Run from the project folder with sh cmd/cabinet-desktop/update-desktop.test.sh.
set -eu
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
previous="$stage/Character Card Manager.app"
app="$stage/Character Cabinet.app"
mkdir -p "$previous/Contents/MacOS" "$previous/Contents/Resources"
printf 'int main(void) { return 0; }\n' | cc -x c -o "$previous/Contents/MacOS/ccm-desktop" -
plist="$previous/Contents/Info.plist"
plutil -create xml1 "$plist"
plutil -insert CFBundleIdentifier -string local.character-card-manager "$plist"
plutil -insert CFBundleExecutable -string ccm-desktop "$plist"
plutil -insert CFBundlePackageType -string APPL "$plist"
printf 'Previous icon fixture\n' > "$previous/Contents/Resources/AppIcon.icns"
codesign --force --sign - "$previous"
inode=$(stat -f %i "$previous")

mkdir "$stage/bin"
printf '%s\n' '#!/bin/sh' 'echo simulated-build-failure >&2' 'exit 1' > "$stage/bin/mise"
# The disposable app is never running. Ignore other installations on this Mac.
printf '%s\n' '#!/bin/sh' 'exit 1' > "$stage/bin/pgrep"
chmod +x "$stage/bin/mise" "$stage/bin/pgrep"
export PATH="$stage/bin:$PATH"
if make update-desktop desktop_app="$app" > "$stage/update.log" 2>&1; then
  printf 'Expected the update to fail.\n' >&2
  exit 1
fi
grep -q simulated-build-failure "$stage/update.log"
test ! -e "$app"
test "$inode" = "$(stat -f %i "$previous")"
codesign --verify --strict "$previous"

# Use the same Go toolchain as the rest of CI without requiring Mise on the runner.
cat > "$stage/bin/mise" <<'SH'
#!/bin/sh
set -eu
test "$1 $2" = 'exec --'
shift 2
exec "$@"
SH
make update-desktop desktop_app="$app" > "$stage/update.log" 2>&1 || { cat "$stage/update.log" >&2; exit 1; }
if grep 'ld: warning:.*built for newer' "$stage/update.log"; then exit 1; fi
test "$(plutil -extract LSMinimumSystemVersion raw -o - "$app/Contents/Info.plist")" = 27.0
test "$(plutil -extract CFBundleExecutable raw -o - "$app/Contents/Info.plist")" = cabinet-desktop
test ! -e "$app/Contents/MacOS/ccm-desktop"
xcrun vtool -show-build "$app/Contents/MacOS/cabinet-desktop" | grep -Eq '^[[:space:]]*minos 27\.0$'
test ! -e "$previous"
test "$inode" != "$(stat -f %i "$app")"
test "$(plutil -extract CFBundleIdentifier raw -o - "$app/Contents/Info.plist")" = local.character-card-manager
test "$(plutil -extract CFBundleDisplayName raw -o - "$app/Contents/Info.plist")" = 'Character Cabinet'
test "$(plutil -extract CFBundleName raw -o - "$app/Contents/Info.plist")" = 'Character Cabinet'
codesign --verify --strict "$app"
test "$(plutil -extract CFBundleIconFile raw -o - "$app/Contents/Info.plist")" = AppIcon
iconutil -c iconset "$app/Contents/Resources/AppIcon.icns" -o "$stage/result.iconset"
test -f "$stage/result.iconset/icon_512x512@2x.png"
