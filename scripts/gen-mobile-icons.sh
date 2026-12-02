#!/usr/bin/env bash
# Generate the Android and iOS app icons from build/appicon.png (the desktop
# icon, transparent background). Requires ImageMagick 7 (`magick`).
#
#   iOS:     build/ios/appicon.png, opaque 1024px (the App Store rejects alpha).
#            `wails3 ios xcode:gen -icon` renders every size from it.
#   Android: an adaptive icon (cream background + bread foreground) for API 26+,
#            plus legacy PNG icons for older versions.
set -euo pipefail

cd "$(dirname "$0")/.."

SRC=build/appicon.png
BG="#FFF6E5"
RES=build/android/app/src/main/res

# The bread fills ~86% of the source canvas.
# iOS: keep it at ~76% of the tile so the rounded mask never clips it.
magick -size 1024x1024 "xc:$BG" \( "$SRC" -resize 900x900 \) -gravity center -composite \
  -alpha off -strip build/ios/appicon.png

# Android adaptive foreground: 108dp canvas; only the central 72dp is always
# visible and launchers may mask it to a 66dp circle, so the bread spans ~63dp.
# Legacy launcher icons (API < 26) are 48dp, and the bread nearly fills them.
# Each entry: density, foreground px (108dp), legacy px (48dp).
for spec in mdpi:108:48 hdpi:162:72 xhdpi:216:96 xxhdpi:324:144 xxxhdpi:432:192; do
  IFS=: read -r d fg legacy <<<"$spec"
  inner=$((fg * 74 / 100))
  magick -size "${fg}x${fg}" xc:none \( "$SRC" -resize "${inner}x${inner}" \) \
    -gravity center -composite -strip "$RES/mipmap-$d/ic_launcher_foreground.png"
  magick "$SRC" -resize "${legacy}x${legacy}" -strip "$RES/mipmap-$d/ic_launcher.png"
  cp "$RES/mipmap-$d/ic_launcher.png" "$RES/mipmap-$d/ic_launcher_round.png"
done

mkdir -p "$RES/mipmap-anydpi-v26"
for name in ic_launcher ic_launcher_round; do
  cat > "$RES/mipmap-anydpi-v26/$name.xml" <<'EOF'
<?xml version="1.0" encoding="utf-8"?>
<adaptive-icon xmlns:android="http://schemas.android.com/apk/res/android">
    <background android:drawable="@color/ic_launcher_background" />
    <foreground android:drawable="@mipmap/ic_launcher_foreground" />
</adaptive-icon>
EOF
done

cat > "$RES/values/ic_launcher_background.xml" <<EOF
<?xml version="1.0" encoding="utf-8"?>
<resources>
    <color name="ic_launcher_background">$BG</color>
</resources>
EOF
