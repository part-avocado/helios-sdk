#!/bin/bash
# End-to-end test of one helios-app installer on Linux or macOS.
#
#   test-unix.sh <installer> <expect: window|browser>
#
# Runs with a throwaway HOME and without HELIOS_SERVER, HELIOS_KEY, or
# HELIOS_CLOUD, so nothing syncs anywhere. Writes results.txt (check|result|detail),
# screenshots, and logs to $OUT.
set -u
asset=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
expect=$2
out=${OUT:-$PWD/e2e-out}
mkdir -p "$out"
out=$(cd "$out" && pwd)
unset HELIOS_SERVER HELIOS_KEY HELIOS_CLOUD HELIOS_DATA_DIR HELIOS_INSTALL_DIR XDG_DATA_HOME XDG_CONFIG_HOME
os=$(uname -s)
arch=$(uname -m)
case "$arch" in x86_64) garch=amd64 ;; arm64 | aarch64) garch=arm64 ;; esac
gos=linux
[ "$os" = Darwin ] && gos=darwin
api=http://127.0.0.1:7879

res() { echo "$1|$2|$3" | tee -a "$out/results.txt"; }
new_home() {
	HOME=$(mktemp -d /tmp/hhome.XXXXXX)
	export HOME
	CLI=$HOME/.local/bin/helios
	if [ "$os" = Darwin ]; then DATA="$HOME/Library/Application Support/helios"; else DATA=$HOME/.local/share/helios; fi
}
shot() { # name
	sleep 1
	if [ "$os" = Darwin ]; then
		screencapture -x "$out/$1.png" 2>>"$out/shot.log"
	else
		import -window root "$out/$1.png" 2>>"$out/shot.log"
	fi
	[ -s "$out/$1.png" ] && echo "screenshot $1.png" || echo "screenshot $1 failed"
}
info() { curl -fsS --max-time 3 "$api/app/info" 2>/dev/null; }
field() { sed -n "s/.*\"$1\":\"\{0,1\}\([^\",}]*\).*/\1/p"; }
start_app() { # log-name
	"$APP" >"$out/$1.log" 2>&1 &
	APPPID=$!
	for _ in $(seq 60); do info >/dev/null && break; sleep 0.5; done
	# The engine is empty until the window is open or the app fell back to the browser.
	for _ in $(seq 60); do
		ENGINE=$(info | field engine)
		[ -n "$ENGINE" ] && return 0
		kill -0 $APPPID 2>/dev/null || return 1
		sleep 1
	done
	return 1
}
descendants() { # pid
	local c
	for c in $(pgrep -P "$1"); do echo "$c"; descendants "$c"; done
}
# The app's own processes and its web view's, not the browser it opened.
app_pids() {
	{
		echo $APPPID
		descendants $APPPID
		# macOS runs WebKit's processes as XPC services, not as the host's children.
		[ "$os" = Darwin ] && [ "$ENGINE" != browser ] && pgrep -f 'com.apple.WebKit.(WebContent|Networking|GPU)'
	} | sort -u | while read -r p; do
		case $(ps -o comm= -p "$p" 2>/dev/null) in *helios* | sh | */sh | *neutron* | *WebKit* | bwrap | xdg-dbus-proxy) echo "$p" ;; esac
	done
}
cpu_secs() { # pid
	if [ -r /proc/$1/stat ]; then
		awk -v t="$(getconf CLK_TCK)" '{ sub(/^.*\) /, ""); print ($12 + $13) / t }' /proc/$1/stat
	else
		ps -o time= -p "$1" | awk -F: '{ s = 0; for (i = 1; i <= NF; i++) s = s * 60 + $i; print s }'
	fi
}
measure_idle() { # check-name
	local pids total_rss=0 total_cpu=0 p rss c1 cpu
	pids=$(app_pids)
	for p in $pids; do echo "$p $(cpu_secs "$p")"; done >"$out/cpu0.txt"
	sleep 30
	: >"$out/resources-$1.txt"
	for p in $pids; do
		rss=$(ps -o rss= -p "$p" 2>/dev/null | tr -d ' ')
		[ -n "$rss" ] || continue
		c1=$(cpu_secs "$p")
		cpu=$(awk -v a="$(awk -v p="$p" '$1 == p { print $2 }' "$out/cpu0.txt")" -v b="$c1" 'BEGIN { printf "%.2f", (b - a) / 30 * 100 }')
		echo "$p $(ps -o comm= -p "$p" | head -c 60) rss=${rss}KB cpu=${cpu}%" >>"$out/resources-$1.txt"
		total_rss=$((total_rss + rss))
		total_cpu=$(awk -v a="$total_cpu" -v b="$cpu" 'BEGIN { print a + b }')
	done
	res "$1" INFO "$(echo "$pids" | wc -w | tr -d ' ') processes, $((total_rss / 1024)) MB RSS, ${total_cpu}% CPU over 30 s"
}
quit_window() {
	if [ "$os" = Darwin ]; then
		osascript -e 'tell application id "dev.helios.app" to quit' >>"$out/quit.log" 2>&1
	else
		wmctrl -c Helios >>"$out/quit.log" 2>&1
	fi
}
gone() { # seconds
	for _ in $(seq $(($1 * 2))); do
		kill -0 $APPPID 2>/dev/null || break
		sleep 0.5
	done
	sleep 1
	left=$(pgrep -fl 'helios(-app)? |dashboard -no-open|neutron-(webkitgtk|wkwebview)-host' | grep -v -e test-unix -e pgrep)
	! kill -0 $APPPID 2>/dev/null && [ -z "$left" ]
}

: >"$out/results.txt"
res platform INFO "$os $arch $( (sw_vers -productVersion 2>/dev/null) || (. /etc/os-release && echo "$PRETTY_NAME")) glib=$(pkg-config --modversion glib-2.0 2>/dev/null || dpkg-query -W -f '${Version}' libglib2.0-0t64 libglib2.0-0 2>/dev/null | head -c 20)"
new_home
FIRST_HOME=$HOME FIRST_DATA=$DATA

# Install.
case "$asset" in
*.deb)
	if sudo apt-get install -y "$asset" >"$out/install.log" 2>&1; then res install PASS "apt-get install ./$(basename "$asset")"; else res install FAIL "apt-get install failed; see install.log"; fi
	APP=/usr/bin/helios-app
	BUNDLED=/usr/lib/helios-app/helios
	desktop-file-validate /usr/share/applications/helios.desktop >"$out/desktop-file.log" 2>&1 && res desktop-entry PASS "helios.desktop is valid" || res desktop-entry FAIL "$(head -c 300 "$out/desktop-file.log")"
	res recommends INFO "libwebkitgtk-6.0-4: $(dpkg-query -W -f '${Status}' libwebkitgtk-6.0-4 2>/dev/null || echo not available)"
	;;
*.tar.gz)
	mkdir -p "$HOME/apps" && tar xzf "$asset" -C "$HOME/apps" && res install PASS "tar xzf" || res install FAIL "tar xzf failed"
	APP=$HOME/apps/helios-app/helios-app
	BUNDLED=$HOME/apps/helios-app/helios
	;;
*.dmg)
	mnt=$(mktemp -d)
	hdiutil attach -nobrowse -readonly -mountpoint "$mnt" "$asset" >"$out/install.log" 2>&1
	dest=/Applications
	[ -w $dest ] || dest=$HOME/Applications
	mkdir -p "$dest"
	rm -rf "$dest/Helios.app"
	cp -R "$mnt/Helios.app" "$dest/" && res install PASS "copied Helios.app from the .dmg to $dest" || res install FAIL "copy from .dmg failed"
	ls -la "$mnt" >>"$out/install.log"
	hdiutil detach "$mnt" >>"$out/install.log" 2>&1
	APPBUNDLE=$dest/Helios.app
	APP=$APPBUNDLE/Contents/MacOS/helios-app
	BUNDLED=$APPBUNDLE/Contents/MacOS/helios
	res universal INFO "helios-app: $(lipo -archs "$APP"); helios: $(lipo -archs "$BUNDLED"); host: $(lipo -archs "$APPBUNDLE"/Contents/MacOS/neutron-wkwebview-host)"
	codesign --verify --deep --strict "$APPBUNDLE" >"$out/codesign.log" 2>&1 && res codesign PASS "ad hoc signature verifies" || res codesign FAIL "$(head -c 300 "$out/codesign.log")"
	res gatekeeper INFO "$(spctl -a -vv "$APPBUNDLE" 2>&1 | tr '\n' ' ' | head -c 200)"
	;;
esac
[ -x "$APP" ] || { res install FAIL "$APP missing"; exit 1; }
want=$("$BUNDLED" -version | sed 's/^helios //')
res bundled-cli INFO "$want"

# First start: installs the CLI, opens the window (or the browser).
[ -e "$CLI" ] && res first-start FAIL "a CLI was already at $CLI"
if start_app run1; then
	if [ "$ENGINE" = browser ]; then got=browser; else got=window; fi
	[ "$got" = "$expect" ] && res window PASS "engine: $ENGINE" || res window FAIL "engine: $ENGINE, expected $expect; log: $(grep -i -m3 -e 'no app window' -e error "$out/run1.log" | tr '\n' ' ' | head -c 400)"
else
	res window FAIL "the app did not start; log: $(tail -c 400 "$out/run1.log")"
fi
have=$("$CLI" -version 2>/dev/null | sed 's/^helios //')
[ "$have" = "$want" ] && res cli-install PASS "$CLI is $have" || res cli-install FAIL "$CLI is '${have:-missing}', expected $want"
sleep 8
shot window-first-start

# "Start tracking" runs `helios setup -yes`. On Linux, click the button in the
# window (where openbox puts it on the 1440x960 screen); elsewhere, send what it sends.
if [ "$os" = Linux ] && [ "$ENGINE" != browser ]; then
	xdotool search --name '^Helios$' getwindowgeometry >>"$out/click.log" 2>&1
	xdotool mousemove 253 586 click 1
	for _ in $(seq 90); do [ -e "$DATA/app/setup-done" ] && break; sleep 1; done
	[ -e "$DATA/app/setup-done" ] && res setup-click PASS "clicking Start tracking ran helios setup" || res setup-click FAIL "no setup-done 90 s after the click"
	sleep 2
	shot window-after-click
fi
setup=$(curl -fsS --max-time 120 -X POST -H 'X-Helios-App: 1' "$api/app/setup")
echo "$setup" >"$out/setup.json"
case "$setup" in
*'"ok":true'*) [ -e "$DATA/app/setup-done" ] && res setup PASS "helios setup -yes ok; PATH: $(echo "$setup" | field path)" || res setup FAIL "ok but no setup-done" ;;
*) res setup FAIL "$(echo "$setup" | head -c 400)" ;;
esac
"$CLI" status >"$out/status.txt" 2>&1
sleep 3
shot window-after-setup

# Live updates: a hook event reaches /app/live and the page.
curl -sN --max-time 20 "$api/app/live" >"$out/live.txt" 2>&1 &
sleep 2
mkdir -p "$HOME/demo-project"
echo "{\"hook_event_name\":\"UserPromptSubmit\",\"session_id\":\"e2e\",\"cwd\":\"$HOME/demo-project\",\"prompt\":\"hi\"}" | "$CLI" hook claude-code
sleep 7
grep '^data:' "$out/live.txt" | grep '"tool":"claude-code"' | grep -q '"project":"demo-project"' && res live-update PASS "hook event streamed in $(grep -c '^data:' "$out/live.txt") event(s)" || res live-update FAIL "live stream: $(head -c 300 "$out/live.txt")"
shot window-live

# A second start brings the running app forward and exits.
t0=$(date +%s)
"$APP" >"$out/run-second.log" 2>&1 &
second=$!
for _ in $(seq 30); do kill -0 $second 2>/dev/null || break; sleep 0.5; done
kill $second 2>/dev/null
[ $(($(date +%s) - t0)) -lt 10 ] && kill -0 $APPPID && res second-start PASS "exited in $(($(date +%s) - t0)) s, first copy still running" || res second-start FAIL "took $(($(date +%s) - t0)) s"

# Idle memory and CPU.
sleep 40
measure_idle idle
# Quitting.
if [ "$ENGINE" != browser ]; then
	quit_window
	gone 10 && res quit PASS "closing the window ended the app, its dashboard, and the host" || { res quit FAIL "still running after closing the window: $(pgrep -fl 'helios|neutron' | grep -v test-unix | tr '\n' ';' | head -c 300)"; kill $APPPID; }
else
	pkill -f -i 'firefox|chrome|chromium|safari' 2>/dev/null
	if gone 330; then res quit PASS "app exited on its own after its page closed"; else
		res quit FAIL "browser mode app still running 5.5 min after its page closed"
		kill $APPPID
	fi
fi
pkill -f 'dashboard -no-open' 2>/dev/null
sleep 1

# Second launch: the CLI is not installed again.
before=$(shasum -a 256 "$CLI"; stat -c %Y "$CLI" 2>/dev/null || stat -f %m "$CLI")
# With animations off (prefers-reduced-motion in WebKitGTK), to tell repainting from other work.
if [ "$os" = Linux ] && [ "$ENGINE" != browser ]; then
	mkdir -p "$HOME/.config/gtk-4.0" && printf '[Settings]\ngtk-enable-animations=0\n' >"$HOME/.config/gtk-4.0/settings.ini"
fi
if start_app run2; then
	[ -e "$HOME/.config/gtk-4.0/settings.ini" ] && sleep 20 && measure_idle idle-no-animations
	after=$(shasum -a 256 "$CLI"; stat -c %Y "$CLI" 2>/dev/null || stat -f %m "$CLI")
	[ "$before" = "$after" ] && res restart PASS "CLI untouched on the next start ($("$CLI" -version))" || res restart INFO "CLI changed on the next start: $("$CLI" -version)"
	kill -TERM $APPPID
	gone 10 && res sigterm PASS "SIGTERM ended the app and its children" || res sigterm FAIL "left: $(pgrep -fl 'helios|neutron' | grep -v test-unix | tr '\n' ';')"
else
	res restart FAIL "did not start again"
fi
pkill -f 'dashboard -no-open' 2>/dev/null

# A crash (SIGKILL) should not leave the dashboard or the host running.
if start_app run-kill; then
	kill -9 $APPPID
	gone 8 && res crash-cleanup PASS "nothing left after SIGKILL" || res crash-cleanup FAIL "left after SIGKILL: $(pgrep -fl 'dashboard -no-open|neutron-(webkitgtk|wkwebview)-host' | cut -c1-80 | tr '\n' ';')"
fi
pkill -f 'dashboard -no-open|neutron-(webkitgtk|wkwebview)-host' 2>/dev/null
sleep 1

# A newer installed CLI stays; an older one is replaced. The newer one is
# the latest release, once there is one newer than the CLI the app bundles.
latest=$(curl -fsSLI -o /dev/null -w '%{url_effective}' https://github.com/part-avocado/helios/releases/latest | sed 's|.*/||')
newer=
if [ -n "$latest" ] && [ "$latest" != "$want" ] && [ "$(printf '%s\n%s\n' "$want" "$latest" | sort -V | tail -1)" = "$latest" ]; then
	newer=$latest
else
	res keep-newer-cli INFO "no release newer than $want to test with"
fi
for v in $newer v1.6.0; do
	new_home
	mkdir -p "$(dirname "$CLI")"
	curl -fsSL -o "$CLI" "https://github.com/part-avocado/helios/releases/download/$v/helios_${gos}_${garch}" && chmod +x "$CLI"
	sum0=$(shasum -a 256 "$CLI" | cut -d' ' -f1)
	if start_app "run-$v"; then
		have=$("$CLI" -version | sed 's/^helios //')
		sum1=$(shasum -a 256 "$CLI" | cut -d' ' -f1)
		if [ $v != v1.6.0 ]; then
			[ "$have" = $v ] && [ "$sum0" = "$sum1" ] && res keep-newer-cli PASS "installed $v kept (app bundles $want)" || res keep-newer-cli FAIL "installed CLI is now $have"
		else
			[ "$have" = "$want" ] && res replace-older-cli PASS "installed v1.6.0 replaced with $have" || res replace-older-cli FAIL "installed CLI is $have"
		fi
		kill -TERM $APPPID
		gone 10 || kill -9 $APPPID 2>/dev/null
	else
		res "cli-$v" FAIL "app did not start"
	fi
	pkill -f 'dashboard -no-open' 2>/dev/null
done
HOME=$FIRST_HOME DATA=$FIRST_DATA

# Uninstall.
case "$asset" in
*.deb)
	sudo apt-get remove -y helios-app >"$out/uninstall.log" 2>&1
	[ ! -e /usr/lib/helios-app ] && [ ! -e /usr/bin/helios-app ] && [ ! -e /usr/share/applications/helios.desktop ] && res uninstall PASS "apt-get remove removed the app" || res uninstall FAIL "files left: $(ls -d /usr/lib/helios-app /usr/bin/helios-app 2>/dev/null)"
	;;
*.tar.gz) rm -rf "$FIRST_HOME/apps/helios-app" && res uninstall PASS "deleted the folder" ;;
*.dmg) rm -rf "$APPBUNDLE" && res uninstall PASS "deleted Helios.app" ;;
esac
res leftovers INFO "kept: CLI $([ -e "$FIRST_HOME/.local/bin/helios" ] && echo yes || echo no), data $([ -d "$DATA" ] && echo yes || echo no), PATH line in $(grep -l 'Added by the helios installer' "$FIRST_HOME"/.zshrc "$FIRST_HOME"/.bashrc "$FIRST_HOME"/.bash_profile "$FIRST_HOME"/.profile 2>/dev/null | xargs -n1 basename 2>/dev/null | tr '\n' ' ')"
cp "$DATA/app/app.log" "$out/app.log" 2>/dev/null
grep -q '|FAIL|' "$out/results.txt" && exit 1 || exit 0
