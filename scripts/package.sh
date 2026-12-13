#!/bin/sh
# Makes the app's installers for one OS into <out-dir>:
#
#   scripts/package.sh linux   <out-dir> [version]   .deb and .tar.gz, amd64 and arm64
#   scripts/package.sh windows <out-dir> [version]   setup .exe (NSIS), x64, arm64, and 32-bit
#   scripts/package.sh macos   <out-dir> [version]   .dmg with a universal Helios.app (run on macOS)
#
# Each holds the app, the helios CLI, and a Neutron core where one is
# released (scripts/stage.sh).
set -eu
os="${1:?usage: package.sh linux|windows|macos <out-dir> [version]}"
out="${2:?}"
version="${3:-dev}"
num="${version#v}"
case "$num" in [0-9]*) ;; *) num=0.0.0 ;; esac
root=$(cd "$(dirname "$0")/.." && pwd)
mkdir -p "$out"
out=$(cd "$out" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

case "$os" in
linux)
	for arch in amd64 arm64; do
		dir="$work/$arch/helios-app"
		"$root/scripts/stage.sh" linux "$arch" "$dir" "$version"
		tar czf "$out/helios-app_${num}_linux_${arch}.tar.gz" -C "$work/$arch" helios-app

		deb="$work/deb-$arch"
		mkdir -p "$deb/DEBIAN" "$deb/usr/lib" "$deb/usr/bin" "$deb/usr/share/applications" "$deb/usr/share/icons/hicolor/512x512/apps"
		cp -R "$dir" "$deb/usr/lib/helios-app"
		ln -s ../lib/helios-app/helios-app "$deb/usr/bin/helios-app"
		cp "$root/packaging/linux/helios.desktop" "$deb/usr/share/applications/"
		mkdir -p "$deb/usr/share/helios-app"
		cp "$root/packaging/linux/apparmor" "$deb/usr/share/helios-app/apparmor"
		cp "$root/packaging/linux/postinst" "$root/packaging/linux/postrm" "$deb/DEBIAN/"
		magick "$root/packaging/icon.png" -resize 512x512 "$deb/usr/share/icons/hicolor/512x512/apps/helios.png" 2>/dev/null ||
			cp "$root/packaging/icon.png" "$deb/usr/share/icons/hicolor/512x512/apps/helios.png"
		size=$(du -sk "$deb/usr" | cut -f1)
		sed -e "s/@VERSION@/$num/" -e "s/@ARCH@/$arch/" -e "s/@SIZE@/$size/" "$root/packaging/linux/control" >"$deb/DEBIAN/control"
		dpkg-deb --root-owner-group --build "$deb" "$out/helios-app_${num}_${arch}.deb" >/dev/null
	done
	;;
windows)
	for arch in amd64 arm64 386; do
		dir="$work/$arch"
		"$root/scripts/stage.sh" windows "$arch" "$dir" "$version"
		cp "$root/packaging/icon.ico" "$dir/helios.ico"
		makensis -V2 -DVERSION="${num%%-*}" -DARCH="$arch" -DSRC="$dir" -DOUT="$out/helios-app_${num}_windows_${arch}_setup.exe" "$root/packaging/windows/helios.nsi"
	done
	;;
macos)
	app="$work/Helios.app"
	mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
	"$root/scripts/stage.sh" darwin arm64 "$work/arm64" "$version"
	"$root/scripts/stage.sh" darwin amd64 "$work/amd64" "$version"
	for exe in helios-app helios; do
		lipo -create -output "$app/Contents/MacOS/$exe" "$work/arm64/$exe" "$work/amd64/$exe"
	done
	# The core host runs from the app's own folder, so macOS names the
	# window, menu bar, and Dock icon Helios (cmd/helios-app/window.go).
	# The core is released for Apple silicon only; Intel Macs use the browser.
	cp -R "$work/arm64/core" "$app/Contents/Resources/core"
	host=$(sed -n 's/.*"host": *"\([^"]*\)".*/\1/p' "$app/Contents/Resources/core/core.json")
	mv "$app/Contents/Resources/core/$host" "$app/Contents/MacOS/$host"
	cp "$work/arm64/NOTICE.txt" "$work/arm64"/OFL-*.txt "$app/Contents/Resources/"
	sed "s/@VERSION@/$num/g" "$root/packaging/macos/Info.plist" >"$app/Contents/Info.plist"
	icons="$work/helios.iconset"
	mkdir -p "$icons"
	for s in 16 32 128 256 512; do
		sips -z $s $s "$root/packaging/icon.png" --out "$icons/icon_${s}x${s}.png" >/dev/null
		sips -z $((s * 2)) $((s * 2)) "$root/packaging/icon.png" --out "$icons/icon_${s}x${s}@2x.png" >/dev/null
	done
	iconutil -c icns "$icons" -o "$app/Contents/Resources/helios.icns"
	# Not notarized: signed ad hoc, so Apple silicon runs it once it is allowed in Privacy & Security.
	codesign --force --deep --sign - "$app"
	dmg="$work/dmg"
	mkdir -p "$dmg"
	cp -R "$app" "$dmg/"
	ln -s /Applications "$dmg/Applications"
	hdiutil create -quiet -volname Helios -srcfolder "$dmg" -format UDZO "$out/helios-app_${num}_macos.dmg"
	;;
*)
	echo "unknown OS $os" >&2
	exit 2
	;;
esac
ls -l "$out"
