#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."

if [[ $(uname -s) != Darwin ]]; then
  echo 'Building the Character Cabinet disk image requires macOS.' >&2
  exit 1
fi
version=${CABINET_VERSION-0.0.0}
if [[ ! $version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo 'CABINET_VERSION must be a numeric version such as 0.1.0.' >&2
  exit 1
fi

GOARCH=$(go env GOHOSTARCH)
export GOOS=darwin GOARCH CGO_ENABLED=1
mkdir -p dist
stage=$(mktemp -d dist/.build.XXXXXX)
trap 'rm -rf "$stage"' EXIT
image="$stage/image"
bundle="$image/Character Cabinet.app"
contents="$bundle/Contents"
mkdir -p "$contents/MacOS" "$contents/Helpers" "$contents/Resources"
ln -s /Applications "$image/Applications"

sh scripts/build-desktop.sh "$stage/desktop"
mv "$stage/desktop/cabinet-desktop" "$contents/MacOS/"
mv "$stage/desktop/AppIcon.icns" "$contents/Resources/"
go build -trimpath -buildvcs=false -o "$contents/Helpers/ccm-companion" ./cmd/ccm-companion

# Include notices only for Go and the modules compiled into the two executables.
licenses="$contents/Resources/licenses"
copy_notices() {
  mkdir -p "$licenses/$2"
  cp "$1"/LICENSE* "$licenses/$2/"
  for notice in NOTICE PATENTS; do
    if [[ -f "$1/$notice" ]]; then cp "$1/$notice" "$licenses/$2/"; fi
  done
}

goroot=$(go env GOROOT)
copy_notices "$goroot" go
for dir in "$goroot"/src/vendor/golang.org/x/*; do
  if [[ -f "$dir/LICENSE" ]]; then copy_notices "$dir" "go/vendor/golang.org/x/${dir##*/}"; fi
done
go list -tags desktop -deps -f '{{with .Module}}{{if not .Main}}{{.Path}}|{{.Dir}}{{end}}{{end}}' ./cmd/... |
  sort -u > "$stage/modules"
while IFS='|' read -r name dir; do
  if [[ -n $name ]]; then copy_notices "$dir" "$name"; fi
done < "$stage/modules"

cat > "$contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleExecutable</key><string>cabinet-desktop</string>
  <key>CFBundleIdentifier</key><string>local.character-card-manager</string>
  <key>CFBundleName</key><string>Character Cabinet</string>
  <key>CFBundleDisplayName</key><string>Character Cabinet</string>
  <key>CFBundleIconFile</key><string>AppIcon</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>$version</string>
  <key>CFBundleVersion</key><string>$version</string>
  <key>LSMinimumSystemVersion</key><string>27.0</string>
</dict>
</plist>
PLIST
plutil -lint "$contents/Info.plist"
codesign --force --sign - "$contents/Helpers/ccm-companion"
codesign --force --sign - "$bundle"
codesign --verify --deep --strict "$bundle"
# The image must not carry paths from this Mac.
if grep -rqaF -e "$PWD" -e "$HOME/" "$bundle"; then
  echo 'The app bundle contains a personal path.' >&2
  exit 1
fi

dmg="dist/Character-Cabinet-$version-macos-$GOARCH.dmg"
hdiutil create -volname "Character Cabinet" -srcfolder "$image" -format UDZO "$stage/app.dmg"
hdiutil verify "$stage/app.dmg"
mv -f "$stage/app.dmg" "$dmg"
echo "Built $dmg"
