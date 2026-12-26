#!/bin/sh
# Both the installer and the local updater build into a new staging directory.
set -eu
out=$1
mkdir -- "$out"
min_flag=-mmacosx-version-min=27.0
CGO_CFLAGS="-O2 -g $min_flag" CGO_CXXFLAGS="-O2 -g $min_flag" CGO_LDFLAGS="-O2 -g $min_flag" \
  go build -trimpath -buildvcs=false -tags desktop -ldflags="-extldflags=$min_flag" \
    -o "$out/cabinet-desktop" ./cmd/cabinet-desktop

iconset="$out/CharacterCabinet.iconset"
mkdir "$iconset"
sips -s format png cmd/cabinet-desktop/web/card-mark.svg --out "$out/icon.png" >/dev/null
for size in 16 32 128 256 512; do
  sips -z "$size" "$size" "$out/icon.png" --out "$iconset/icon_${size}x${size}.png" >/dev/null
  sips -z "$((size * 2))" "$((size * 2))" "$out/icon.png" --out "$iconset/icon_${size}x${size}@2x.png" >/dev/null
done
iconutil -c icns "$iconset" -o "$out/AppIcon.icns"
