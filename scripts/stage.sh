#!/bin/sh
# Puts together one platform's app folder: the app, the helios CLI it
# installs (from part-avocado/helios's release named in HELIOS_VERSION), and,
# where Neutron releases one, the system web view core that draws its window
# (from neutron-core's release named in NEUTRON_VERSION). Both downloads are
# checked against their release's checksums.
#
#   scripts/stage.sh <os> <arch> <out-dir> [version]
#
# Without a core, the app opens its page in the default browser instead.
set -eu
os="${1:?usage: stage.sh <os> <arch> <out-dir> [version]}"
arch="${2:?}"
out="${3:?}"
version="${4:-dev}"
root=$(cd "$(dirname "$0")/.." && pwd)
helios=$(tr -d '[:space:]' <"$root/HELIOS_VERSION")
neutron=$(tr -d '[:space:]' <"$root/NEUTRON_VERSION")
cache="$root/.cache"
mkdir -p "$out" "$cache"

fetch() { # url file
	[ -s "$2" ] || curl -fsSL --retry 3 -o "$2" "$1"
}
sha() {
	if command -v sha256sum >/dev/null; then sha256sum "$1" | cut -d' ' -f1; else shasum -a 256 "$1" | cut -d' ' -f1; fi
}
verify() { # file sums-file
	want=$(awk -v n="$(basename "$1")" '{ f = $2; sub(/^\*/, "", f) } f == n { print $1 }' "$2")
	[ -n "$want" ] && [ "$(sha "$1")" = "$want" ] || { echo "checksum mismatch: $1" >&2; exit 1; }
}

ext=""
[ "$os" = windows ] && ext=".exe"
ldflags="-s -w -X main.version=$version"
[ "$os" = windows ] && ldflags="$ldflags -H=windowsgui" # a window app, with no console of its own
(cd "$root" && CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath -ldflags "$ldflags" -o "$out/helios-app$ext" ./cmd/helios-app)

# The helios CLI.
base="https://github.com/part-avocado/helios/releases/download/$helios"
fetch "$base/checksums.txt" "$cache/helios-$helios-checksums.txt"
asset="helios_${os}_${arch}${ext}"
mkdir -p "$cache/helios-$helios"
fetch "$base/$asset" "$cache/helios-$helios/$asset"
verify "$cache/helios-$helios/$asset" "$cache/helios-$helios-checksums.txt"
cp "$cache/helios-$helios/$asset" "$out/helios$ext"
chmod +x "$out/helios$ext"

# The Neutron core, for the platforms it is released for. Windows on Arm
# runs the x64 host.
case "$os/$arch" in
linux/amd64) core=webkitgtk-system-2.52.6-linux-x64.tar.gz ;;
darwin/arm64) core=wkwebview-system-20621.3.11.11.3-macos-arm64.tar.gz ;;
windows/amd64 | windows/arm64) core=webview2-system-158.0.4370.45-windows-x64.zip ;;
*) core= ;;
esac
if [ -n "$core" ]; then
	nbase="https://github.com/neutron-foundation/neutron-core/releases/download/$neutron"
	fetch "$nbase/SHA256SUMS" "$cache/neutron-$neutron-SHA256SUMS"
	mkdir -p "$cache/neutron-$neutron"
	fetch "$nbase/$core" "$cache/neutron-$neutron/$core"
	verify "$cache/neutron-$neutron/$core" "$cache/neutron-$neutron-SHA256SUMS"
	tmp=$(mktemp -d)
	case "$core" in
	*.zip) unzip -q "$cache/neutron-$neutron/$core" -d "$tmp" ;;
	*) tar xzf "$cache/neutron-$neutron/$core" -C "$tmp" ;;
	esac
	chmod -R u+w "$tmp" # the archives' folders are read-only
	rm -rf "$out/core"
	mv "$tmp"/* "$out/core"
	rmdir "$tmp"
fi
cp "$root/packaging/NOTICE.txt" "$root"/web/fonts/OFL-*.txt "$out/"
echo "staged $os/$arch in $out${core:+ with $core}"
