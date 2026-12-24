#!/bin/sh
# Läuft auf dem Mac: signiert die App ohne Entwicklerkonto und packt ein DMG.
# Aufruf: mac-fertig.sh Mailr-mac-arm64.tar.gz Mailr-arm64.dmg
set -eu
ablage=$(mktemp -d)
trap 'rm -rf "$ablage"' EXIT
tar -xzf "$1" -C "$ablage"
app="$ablage/Mailr.app"
xattr -cr "$app"
codesign --force --sign - "$app/Contents/Resources/mailr-dienst"
codesign --force --deep --sign - "$app"
codesign --verify --deep --strict "$app"
ln -s /Applications "$ablage/Programme"
hdiutil create -quiet -ov -volname Mailr -srcfolder "$ablage" -format UDZO "$2"
