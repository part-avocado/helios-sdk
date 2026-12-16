# End-to-end test of one helios-app setup program on Windows.
#
#   test-windows.ps1 -Installer <setup.exe> -Expect window|browser [-NoWebView2]
#
# The app runs with a throwaway LOCALAPPDATA, APPDATA, and USERPROFILE, and
# without HELIOS_SERVER, HELIOS_KEY, or HELIOS_CLOUD, so nothing syncs anywhere.
# -NoWebView2 points WebView2 at an empty folder, as on a computer without
# the WebView2 Runtime. Writes results.txt (check|result|detail),
# screenshots, and logs to $env:OUT.
param([string]$Installer, [string]$Expect, [switch]$NoWebView2)
$ErrorActionPreference = 'Continue'
$out = if ($env:OUT) { $env:OUT } else { Join-Path $PWD 'e2e-out' }
New-Item -ItemType Directory -Force $out | Out-Null
$Installer = (Resolve-Path $Installer).Path
foreach ($v in 'HELIOS_SERVER', 'HELIOS_KEY', 'HELIOS_CLOUD', 'HELIOS_DATA_DIR', 'HELIOS_INSTALL_DIR') { Remove-Item "Env:$v" -ErrorAction SilentlyContinue }
$realLocal = [Environment]::GetFolderPath('LocalApplicationData')
$realProfile = $env:USERPROFILE
$lnk = Join-Path ([Environment]::GetFolderPath('Programs')) 'Helios.lnk'
$instDir = Join-Path $realLocal 'Programs\Helios App'
$app = Join-Path $instDir 'helios-app.exe'
$api = 'http://127.0.0.1:7879'
$arch = $env:PROCESSOR_ARCHITECTURE
$garch = @{ AMD64 = 'amd64'; ARM64 = 'arm64'; x86 = '386' }[$arch]
Add-Type -AssemblyName System.Windows.Forms, System.Drawing
Set-Content "$out\results.txt" ''

function Res($check, $result, $detail) { "$check|$result|$detail" | Tee-Object -Append "$out\results.txt" }
function NewHome {
	$h = Join-Path $env:RUNNER_TEMP ("hhome-" + [guid]::NewGuid().ToString('N').Substring(0, 8))
	New-Item -ItemType Directory -Force "$h\Local", "$h\Roaming" | Out-Null
	$env:USERPROFILE = $h; $env:HOME = $h
	$env:LOCALAPPDATA = "$h\Local"; $env:APPDATA = "$h\Roaming"
	$script:cli = "$h\Local\Programs\helios\helios.exe"
	$script:data = "$h\Local\helios"
}
Add-Type -TypeDefinition @'
using System; using System.Collections.Generic; using System.Runtime.InteropServices; using System.Text;
public static class Win {
	[DllImport("user32.dll")] public static extern bool PrintWindow(IntPtr h, IntPtr dc, uint flags);
	[DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h, out RECT r);
	[DllImport("user32.dll")] static extern bool EnumWindows(EnumProc f, IntPtr l);
	[DllImport("user32.dll")] static extern uint GetWindowThreadProcessId(IntPtr h, out uint pid);
	[DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr h);
	[DllImport("user32.dll", CharSet = CharSet.Unicode)] static extern int GetWindowText(IntPtr h, StringBuilder s, int n);
	delegate bool EnumProc(IntPtr h, IntPtr l);
	public struct RECT { public int L, T, R, B; }
	// The top-level windows of a process, with their titles.
	public static List<KeyValuePair<IntPtr, string>> Windows(uint pid) {
		var list = new List<KeyValuePair<IntPtr, string>>();
		EnumWindows((h, l) => { uint p; GetWindowThreadProcessId(h, out p); if (p == pid) { var sb = new StringBuilder(256); GetWindowText(h, sb, 256); list.Add(new KeyValuePair<IntPtr, string>(h, sb.ToString())); } return true; }, IntPtr.Zero);
		return list;
	}
}
'@
function Shot($name) {
	Start-Sleep 1
	# The window itself when there is one: the runner's screen may show something else on top.
	$hwnd = [IntPtr]::Zero; $what = ''
	foreach ($pp in Get-Process neutron-webview2-host, msedge, chrome, firefox -ErrorAction SilentlyContinue) {
		foreach ($kv in [Win]::Windows([uint32]$pp.Id)) {
			$r = New-Object Win+RECT; $null = [Win]::GetWindowRect($kv.Key, [ref]$r)
			"window of $($pp.ProcessName): '$($kv.Value)' visible=$([Win]::IsWindowVisible($kv.Key)) rect=$($r.L),$($r.T),$($r.R),$($r.B)" | Add-Content "$out\windows.log"
			if ($hwnd -eq [IntPtr]::Zero -and [Win]::IsWindowVisible($kv.Key) -and $kv.Value -and ($r.R - $r.L) -gt 200) { $hwnd = $kv.Key; $what = "$($pp.ProcessName): $($kv.Value)" }
		}
	}
	if ($hwnd -ne [IntPtr]::Zero) {
		$w = [pscustomobject]@{ MainWindowHandle = $hwnd; ProcessName = $what }
		try {
			# Draws the window as it is, even under other windows (PW_RENDERFULLCONTENT).
			$r = New-Object Win+RECT
			$null = [Win]::GetWindowRect($w.MainWindowHandle, [ref]$r)
			$bmp = [System.Drawing.Bitmap]::new($r.R - $r.L, $r.B - $r.T)
			$g = [System.Drawing.Graphics]::FromImage($bmp)
			$dc = $g.GetHdc(); $null = [Win]::PrintWindow($w.MainWindowHandle, $dc, 2); $g.ReleaseHdc($dc)
			$bmp.Save("$out\$name.png", [System.Drawing.Imaging.ImageFormat]::Png)
			return "screenshot $name.png (window $($w.ProcessName))"
		} catch { "window capture failed: $_" }
	}
	try {
		$b = [System.Windows.Forms.SystemInformation]::VirtualScreen
		$bmp = New-Object System.Drawing.Bitmap $b.Width, $b.Height
		$g = [System.Drawing.Graphics]::FromImage($bmp)
		$g.CopyFromScreen($b.Left, $b.Top, 0, 0, $bmp.Size)
		$bmp.Save("$out\$name.png", [System.Drawing.Imaging.ImageFormat]::Png)
		"screenshot $name.png"
	} catch { "screenshot $name failed: $_" }
}
function Info { try { Invoke-RestMethod -TimeoutSec 3 "$api/app/info" } catch { $null } }
function StartApp($log) {
	$script:proc = Start-Process $app -PassThru -RedirectStandardError "$out\$log.err"
	if (-not $script:proc) { return $false }
	for ($i = 0; $i -lt 60 -and -not (Info); $i++) { Start-Sleep -Milliseconds 500 }
	for ($i = 0; $i -lt 60; $i++) {
		$script:engine = (Info).engine
		if ($script:engine) { return $true }
		if ($script:proc.HasExited) { return $false }
		Start-Sleep 1
	}
	return $false
}
function Tree($id) {
	$all = Get-CimInstance Win32_Process
	$ids = @($id); $i = 0
	# Each process once: a dead parent's PID can be reused by one of its own descendants.
	while ($i -lt $ids.Count) { $ids += @($all | Where-Object { $_.ParentProcessId -eq $ids[$i] -and $_.ProcessId -notin $ids } | ForEach-Object ProcessId); $i++ }
	$ids
}
function Leftovers {
	Get-CimInstance Win32_Process | Where-Object { $_.Name -in 'helios-app.exe', 'neutron-webview2-host.exe' -or ($_.Name -eq 'helios.exe' -and $_.CommandLine -match 'dashboard') } | ForEach-Object { "$($_.Name) $($_.ProcessId)" }
}
function Gone($seconds) {
	for ($i = 0; $i -lt $seconds * 2 -and -not $script:proc.HasExited; $i++) { Start-Sleep -Milliseconds 500 }
	Start-Sleep 2
	-not (Leftovers)
}
function CleanUp { Get-Process helios-app, neutron-webview2-host -ErrorAction SilentlyContinue | Stop-Process -Force; Get-CimInstance Win32_Process -Filter "Name='helios.exe'" | Where-Object CommandLine -match dashboard | ForEach-Object { Stop-Process -Id $_.ProcessId -Force } }
function Sha($f) { (Get-FileHash $f -ErrorAction SilentlyContinue).Hash }

$os = Get-CimInstance Win32_OperatingSystem
$wv2 = (Get-ItemProperty 'HKLM:\SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}' -ErrorAction SilentlyContinue).pv
Res platform INFO "$($os.Caption) $($os.Version) $arch, WebView2 Runtime $wv2$(if ($NoWebView2) { ' (hidden from the app)' })"
if ($NoWebView2) {
	# As on Windows 10 without the runtime: its folder and registration are gone.
	Get-Process msedgewebview2 -ErrorAction SilentlyContinue | Stop-Process -Force
	Rename-Item "${env:ProgramFiles(x86)}\Microsoft\EdgeWebView" 'EdgeWebView.off'
	foreach ($k in 'HKLM:\SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients', 'HKLM:\SOFTWARE\Microsoft\EdgeUpdate\Clients', 'HKCU:\Software\Microsoft\EdgeUpdate\Clients') {
		$id = '{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}'
		if (Test-Path "$k\$id") { Rename-Item "$k\$id" "$id.off" }
	}
	Res no-webview2 INFO "runtime folder present: $(Test-Path "${env:ProgramFiles(x86)}\Microsoft\EdgeWebView")"
}
# Install, silently, as the installer's own UI would. (Before the throwaway
# profile: Windows works out the install folder from USERPROFILE.)
$p = Start-Process $Installer -ArgumentList '/S' -Wait -PassThru
NewHome
$firstHome = $env:USERPROFILE; $firstCli = $cli; $firstData = $data
$reg = Get-ItemProperty 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\Helios App' -ErrorAction SilentlyContinue
if ($p.ExitCode -eq 0 -and (Test-Path $app) -and (Test-Path $lnk) -and $reg) { Res install PASS "setup /S into $instDir, Start menu shortcut and uninstall entry ($($reg.DisplayVersion))" }
else { Res install FAIL "exit $($p.ExitCode), app $(Test-Path $app), shortcut $(Test-Path $lnk), registry $([bool]$reg)" }
Get-ChildItem -Recurse $instDir | Select-Object FullName, Length | Out-File "$out\installed-files.txt"
$want = (& "$instDir\helios.exe" -version) -replace '^helios ', ''
Res bundled-cli INFO "$want, core: $(if (Test-Path "$instDir\core\core.json") { Get-Content "$instDir\core\core.json" -Raw } else { 'none' })"

# First start: installs the CLI and opens the window (or the browser).
if (StartApp run1) {
	$got = if ($engine -eq 'browser') { 'browser' } else { 'window' }
	Start-Sleep 5
	$shown = foreach ($pp in Get-Process neutron-webview2-host -ErrorAction SilentlyContinue) { [Win]::Windows([uint32]$pp.Id) | Where-Object { $_.Value -eq 'Helios' -and [Win]::IsWindowVisible($_.Key) } }
	if ($got -eq 'window' -and -not $shown) { Res window FAIL "engine: $engine, but the Helios window is hidden" }
	elseif ($got -eq $Expect) { Res window PASS "engine: $engine$(if ($shown) { ', window visible' })" }
	else { Res window FAIL "engine: $engine, expected $Expect; log: $((Get-Content "$data\app\app.log" -ErrorAction SilentlyContinue | Select-String -Pattern 'no app window|error|core host' | Select-Object -First 3) -join ' ')" }
} else { Res window FAIL "the app did not start; log: $(Get-Content "$data\app\app.log" -Raw -ErrorAction SilentlyContinue)" }
$have = if (Test-Path $cli) { (& $cli -version) -replace '^helios ', '' } else { 'missing' }
if ($have -eq $want) { Res cli-install PASS "$cli is $have" } else { Res cli-install FAIL "$cli is $have, expected $want" }
Start-Sleep 10
Shot window-first-start

# "Start tracking" runs `helios setup -yes` (POST /app/setup, which the button sends).
try {
	$setup = Invoke-RestMethod -Method Post -TimeoutSec 120 -Headers @{ 'X-Helios-App' = '1' } "$api/app/setup"
	$setup | ConvertTo-Json | Out-File "$out\setup.json"
	if ($setup.ok -and (Test-Path "$data\app\setup-done")) { Res setup PASS "helios setup -yes ok; PATH: $($setup.path)" } else { Res setup FAIL ($setup.output | Out-String).Substring(0, 300) }
} catch { Res setup FAIL "$_" }
& $cli status *> "$out\status.txt"
$userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
Res path INFO "user PATH has the CLI folder: $($userPath -split ';' -contains (Split-Path $cli))"

# Live updates: a hook event reaches /app/live and the page.
$live = Start-Process curl.exe -ArgumentList '-sN', '--max-time', '20', "$api/app/live", '-o', "$out\live.txt" -PassThru -NoNewWindow
Start-Sleep 2
New-Item -ItemType Directory -Force "$firstHome\demo-project" | Out-Null
$payload = @{ hook_event_name = 'UserPromptSubmit'; session_id = 'e2e'; cwd = "$firstHome\demo-project"; prompt = 'hi' } | ConvertTo-Json -Compress
$payload | & $cli hook claude-code
Start-Sleep 7
$liveText = Get-Content "$out\live.txt" -Raw -ErrorAction SilentlyContinue
if ($liveText -match '"project":"demo-project"' -and $liveText -match '"tool":"claude-code"') { Res live-update PASS 'hook event streamed to /app/live' } else { Res live-update FAIL "live stream: $liveText" }
Shot window-live

# A second start brings the running app forward and exits.
$t = [Diagnostics.Stopwatch]::StartNew()
$second = Start-Process $app -PassThru
$null = $second.WaitForExit(15000)
if ($second.HasExited -and -not $proc.HasExited) { Res second-start PASS "exited in $([int]$t.Elapsed.TotalSeconds) s, first copy still running" } else { Res second-start FAIL "second: exited $($second.HasExited); first: exited $($proc.HasExited)"; if (-not $second.HasExited) { $second.Kill() } }

# Idle memory and CPU.
Start-Sleep 40
$ids = Tree $proc.Id
$c0 = @{}; foreach ($id in $ids) { $c0[$id] = (Get-Process -Id $id -ErrorAction SilentlyContinue).TotalProcessorTime.TotalSeconds }
Start-Sleep 30
$ws = 0; $priv = 0; $cpu = 0; $n = 0
$lines = foreach ($id in $ids) {
	$pp = Get-Process -Id $id -ErrorAction SilentlyContinue
	if (-not $pp) { continue }
	$n++; $ws += $pp.WorkingSet64; $priv += $pp.PrivateMemorySize64
	$c = ($pp.TotalProcessorTime.TotalSeconds - $c0[$id]) / 30 * 100
	$cpu += $c
	'{0} {1} ws={2:N0}MB private={3:N0}MB cpu={4:N2}%' -f $id, $pp.ProcessName, ($pp.WorkingSet64 / 1MB), ($pp.PrivateMemorySize64 / 1MB), $c
}
$lines | Out-File "$out\resources.txt"
Res idle INFO ('{0} processes, {1:N0} MB working set ({2:N0} MB private), {3:N2}% of one core over 30 s' -f $n, ($ws / 1MB), ($priv / 1MB), $cpu)

# Quitting.
if ($engine -ne 'browser') {
	$host_ = Get-Process neutron-webview2-host -ErrorAction SilentlyContinue | Where-Object MainWindowHandle -ne 0 | Select-Object -First 1
	if ($host_) { $null = $host_.CloseMainWindow() }
	if (Gone 10) { Res quit PASS 'closing the window ended the app, its dashboard, and the host' } else { Res quit FAIL "left after closing the window: $(Leftovers)" }
} else {
	Get-Process msedge, chrome, firefox -ErrorAction SilentlyContinue | Stop-Process -Force
	if (Gone 330) { Res quit PASS 'app exited on its own after its page closed' } else { Res quit FAIL "browser-mode app still running 5.5 min after its page closed: $(Leftovers)" }
}
CleanUp

# The next start leaves the CLI alone.
$before = Sha $cli
if (StartApp run2) {
	if ((Sha $cli) -eq $before) { Res restart PASS "CLI untouched on the next start ($(& $cli -version))" } else { Res restart INFO "CLI changed on the next start: $(& $cli -version)" }
	# A crash (or taskkill /F, as the installer does) should not leave the dashboard or the host running.
	Stop-Process -Id $proc.Id -Force
	if (Gone 8) { Res crash-cleanup PASS 'nothing left after the app was killed' } else { Res crash-cleanup FAIL "left after the app was killed: $(Leftovers)" }
} else { Res restart FAIL 'did not start again' }
CleanUp

# A newer installed CLI stays; an older one is replaced. The newer one is
# the latest release, once there is one newer than the CLI the app bundles.
$versions = @('v1.6.0')
try {
	$latest = ((Invoke-WebRequest -UseBasicParsing -MaximumRedirection 0 -ErrorAction SilentlyContinue 'https://github.com/part-avocado/helios/releases/latest').Headers.Location -split '/')[-1]
} catch { $latest = (($_.Exception.Response.Headers.Location.ToString()) -split '/')[-1] }
if ($latest -and [version]($latest.TrimStart('v')) -gt [version]($want.TrimStart('v'))) { $versions = @($latest, 'v1.6.0') }
else { Res keep-newer-cli INFO "no release newer than $want to test with" }
foreach ($v in $versions) {
	NewHome
	New-Item -ItemType Directory -Force (Split-Path $cli) | Out-Null
	Invoke-WebRequest -UseBasicParsing "https://github.com/part-avocado/helios/releases/download/$v/helios_windows_$garch.exe" -OutFile $cli
	$sum0 = Sha $cli
	if (StartApp "run-$v") {
		$have = (& $cli -version) -replace '^helios ', ''
		if ($v -ne 'v1.6.0') {
			if ($have -eq $v -and (Sha $cli) -eq $sum0) { Res keep-newer-cli PASS "installed $v kept (app bundles $want)" } else { Res keep-newer-cli FAIL "installed CLI is now $have" }
		} else {
			if ($have -eq $want) { Res replace-older-cli PASS "installed v1.6.0 replaced with $have" } else { Res replace-older-cli FAIL "installed CLI is $have" }
		}
	} else { Res "cli-$v" FAIL 'app did not start' }
	CleanUp
}
$env:USERPROFILE = $firstHome; $env:LOCALAPPDATA = "$firstHome\Local"; $env:APPDATA = "$firstHome\Roaming"; $cli = $firstCli; $data = $firstData

# Uninstall while the app is open, as from Settings > Apps.
$null = StartApp run-uninstall
$env:USERPROFILE = $realProfile
Start-Process "$instDir\uninstall.exe" -ArgumentList '/S' -Wait
for ($i = 0; $i -lt 30 -and (Test-Path $instDir); $i++) { Start-Sleep 1 }
$reg = Test-Path 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\Helios App'
if (-not (Test-Path $instDir) -and -not (Test-Path $lnk) -and -not $reg) { Res uninstall PASS 'uninstall.exe /S removed the folder, shortcut, and uninstall entry' }
else { Res uninstall FAIL "left: folder $(Test-Path $instDir) ($((Get-ChildItem -Recurse $instDir -ErrorAction SilentlyContinue).FullName -join ', ')), shortcut $(Test-Path $lnk), registry $reg; processes: $(Leftovers)" }
Res leftovers INFO "kept: CLI $(Test-Path $cli), data $(Test-Path $data), user PATH entry $(([Environment]::GetEnvironmentVariable('Path', 'User') -split ';') -contains (Split-Path $cli)); processes: $(Leftovers)"
CleanUp
Copy-Item "$data\app\app.log" "$out\app.log" -ErrorAction SilentlyContinue
if (Select-String -Path "$out\results.txt" -Pattern '\|FAIL\|' -Quiet) { exit 1 }
