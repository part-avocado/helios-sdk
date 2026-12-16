#!/bin/bash
# End-to-end test of the app updating itself, from the .deb or the .dmg.
#
#   test-update-unix.sh <releases-dir> <asset>
#
# <releases-dir> holds v0.0.1/ and v0.0.2/, each with that version's
# installers. The test installs v0.0.1, serves v0.0.2 as the latest release
# on this computer (release-server.py), and checks that the app finds it,
# downloads and checks it, and puts it in place when Restart to update (or,
# for the .deb, Install update) is pressed. Runs with a throwaway HOME and
# without HELIOS_SERVER, HELIOS_KEY, or HELIOS_CLOUD. Adds its checks to
# $OUT/results.txt.
set -u
rel=$(cd "$1" && pwd)
asset=$2
out=${OUT:-$PWD/e2e-out}
mkdir -p "$out"
out=$(cd "$out" && pwd)
here=$(cd "$(dirname "$0")" && pwd)
unset HELIOS_SERVER HELIOS_KEY HELIOS_CLOUD HELIOS_DATA_DIR HELIOS_INSTALL_DIR XDG_DATA_HOME XDG_CONFIG_HOME
os=$(uname -s)
api=http://127.0.0.1:7879
HOME=$(mktemp -d /tmp/uhome.XXXXXX)
export HOME HELIOS_APP_RELEASES=http://127.0.0.1:8765
if [ "$os" = Darwin ]; then DATA="$HOME/Library/Application Support/helios"; else DATA=$HOME/.local/share/helios; fi

res() { echo "update-$1|$2|$3" | tee -a "$out/results.txt"; }
info() { curl -fsS --max-time 3 "$api/app/info" 2>/dev/null; }
# until <seconds> <pattern>: waits for /app/info to hold pattern.
until_info() {
	for _ in $(seq "$1"); do info | grep -q "$2" && return 0; sleep 1; done
	return 1
}

old=$(ls "$rel"/v0.0.1/*_"$asset")
(cd "$rel/v0.0.2" && { sha256sum * 2>/dev/null || shasum -a 256 *; } >checksums.txt)
python3 -I "$here/release-server.py" "$rel" v0.0.2 8765 >"$out/update-server.log" 2>&1 &
server=$!
# The app looks once, then waits a day after a failed look, so the server answers first.
for _ in $(seq 60); do curl -fsS -o /dev/null --max-time 2 \
	"$HELIOS_APP_RELEASES/download/v0.0.2/checksums.txt" && break; sleep 1; done

case "$asset" in
*.deb)
	# No window is needed here, so without the web view it recommends.
	sudo apt-get update -qq >"$out/update-install.log" 2>&1
	sudo apt-get install -y --no-install-recommends "$old" >>"$out/update-install.log" 2>&1
	APP=/usr/bin/helios-app
	# What the system's password prompt does when the person allows it.
	sudo apt-get install -y -qq pkexec polkitd >>"$out/update-install.log" 2>&1
	echo "polkit.addRule(function(a, s) { if (a.id == 'org.freedesktop.policykit.exec' && s.user == '$USER') return polkit.Result.YES; });" | sudo tee /etc/polkit-1/rules.d/49-helios-e2e.rules >/dev/null
	sudo systemctl restart polkit 2>/dev/null
	;;
*.dmg)
	mnt=$(mktemp -d)
	hdiutil attach -nobrowse -readonly -mountpoint "$mnt" "$old" >"$out/update-install.log" 2>&1
	dest=/Applications
	[ -w $dest ] || dest=$HOME/Applications
	mkdir -p "$dest"
	rm -rf "$dest/Helios.app"
	cp -R "$mnt/Helios.app" "$dest/"
	hdiutil detach "$mnt" >>"$out/update-install.log" 2>&1
	APP=$dest/Helios.app/Contents/MacOS/helios-app
	;;
esac
v=$("$APP" -version)
[ "$v" = "helios-app v0.0.1" ] && res install PASS "$v" || { res install FAIL "installed: '$v'"; kill $server; exit 1; }

"$APP" >"$out/update-run.log" 2>&1 &
pid=$!
if until_info 180 '"ready":"v0.0.2"'; then
	res ready PASS "found v0.0.2, checked it against checksums.txt: $(info | grep -o '"app_update":{[^}]*}')"
else
	res ready FAIL "no update ready after 3 min: $(info | grep -o '"app_update":{[^}]*}'); log: $(tail -c 400 "$DATA/app/app.log")"
fi
case "$asset" in
*.deb) info | grep -q '"needs_you":true' && res asks PASS "the .deb waits for Install update" || res asks FAIL "the .deb would install without asking" ;;
*) info | grep -q '"needs_you":false' && res asks PASS "installs without asking" || res asks FAIL "asks the person" ;;
esac

# The button.
curl -fsS --max-time 120 -X POST -H 'X-Helios-App: 1' -H 'content-type: application/json' -d '{"action":"app-update"}' "$api/app/run" >"$out/update-click.json" 2>&1
if until_info 120 '"version":"v0.0.2"'; then
	res restart PASS "the app restarted as v0.0.2: $(info | grep -o '"updated_from":"[^"]*"'), engine $(info | sed -n 's/.*"engine":"\([^"]*\)".*/\1/p')"
else
	res restart FAIL "still $(info | grep -o '"version":"[^"]*"'); click: $(head -c 300 "$out/update-click.json"); log: $(tail -c 400 "$DATA/app/app.log")"
fi
case "$asset" in
*.deb)
	got=$(dpkg-query -W -f '${Version}' helios-app)
	[ "$got" = 0.0.2 ] && res installed PASS "dpkg has helios-app $got" || res installed FAIL "dpkg has helios-app $got"
	;;
*.dmg)
	got=$(defaults read "$dest/Helios.app/Contents/Info.plist" CFBundleShortVersionString)
	left=$(ls -a "$dest" | grep '^\.Helios\.app\.')
	codesign --verify --deep --strict "$dest/Helios.app" 2>"$out/update-codesign.log" && sig=ok || sig="fails: $(head -c 200 "$out/update-codesign.log")"
	[ "$got" = 0.0.2 ] && [ -z "$left" ] && [ "$sig" = ok ] && res installed PASS "Helios.app is $got, signature ok, nothing left beside it" || res installed FAIL "Helios.app is $got, signature $sig, left: $left"
	;;
esac
"$APP" -version | grep -q v0.0.2 && res exe PASS "$APP is v0.0.2" || res exe FAIL "$APP is $("$APP" -version)"

kill -TERM $pid 2>/dev/null
sleep 3
pkill -f 'dashboard -no-open' 2>/dev/null
kill $server
cp "$DATA/app/app.log" "$out/update-app.log" 2>/dev/null
case "$asset" in
*.deb) sudo apt-get remove -y helios-app >>"$out/update-install.log" 2>&1 ;;
*.dmg) rm -rf "$dest/Helios.app" ;;
esac
grep -q '^update-.*|FAIL|' "$out/results.txt" && exit 1 || exit 0
