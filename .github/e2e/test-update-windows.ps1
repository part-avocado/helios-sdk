# End-to-end test of the app updating itself on Windows.
#
#   test-update-windows.ps1 -Releases <dir> -Asset <windows_<arch>_setup.exe>
#
# <dir> holds v0.0.1\ and v0.0.2\, each with that version's setup programs.
# The test installs v0.0.1, serves v0.0.2 as the latest release on this
# computer (release-server.py), and checks that the app finds it, downloads
# and checks it, and that Restart to update runs its setup silently and
# opens the new app. Runs with a throwaway LOCALAPPDATA, APPDATA, and
# USERPROFILE, and without HELIOS_SERVER, HELIOS_KEY, or HELIOS_CLOUD. Adds
# its checks to $env:OUT\results.txt.
param([string]$Releases, [string]$Asset)
$ErrorActionPreference = 'Continue'
$out = if ($env:OUT) { $env:OUT } else { Join-Path $PWD 'e2e-out' }
New-Item -ItemType Directory -Force $out | Out-Null
$Releases = (Resolve-Path $Releases).Path
foreach ($v in 'HELIOS_SERVER', 'HELIOS_KEY', 'HELIOS_CLOUD', 'HELIOS_DATA_DIR', 'HELIOS_INSTALL_DIR') { Remove-Item "Env:$v" -ErrorAction SilentlyContinue }
$instDir = Join-Path ([Environment]::GetFolderPath('LocalApplicationData')) 'Programs\Helios App'
$app = Join-Path $instDir 'helios-app.exe'
$api = 'http://127.0.0.1:7879'
$uninst = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\Helios App'

function Res($check, $result, $detail) { "update-$check|$result|$detail" | Tee-Object -Append "$out\results.txt" }
function Info { try { Invoke-RestMethod -TimeoutSec 3 "$api/app/info" } catch { $null } }
function WaitFor($seconds, $test) {
	for ($i = 0; $i -lt $seconds; $i++) { $i_ = Info; if ($i_ -and (& $test $i_)) { return $true }; Start-Sleep 1 }
	$false
}
# The app is a window program, so PowerShell doesn't wait for what it prints.
function AppVersion { $f = New-TemporaryFile; Start-Process $app -ArgumentList '-version' -Wait -NoNewWindow -RedirectStandardOutput $f; (Get-Content $f -Raw).Trim(); Remove-Item $f }
function Brief { $i_ = Info; if ($i_) { "version $($i_.version), update $($i_.app_update | ConvertTo-Json -Compress)" } else { 'no answer' } }

$old = (Get-ChildItem "$Releases\v0.0.1\*_$Asset").FullName
$sums = @(Get-ChildItem "$Releases\v0.0.2" -File | ForEach-Object { "$((Get-FileHash $_.FullName).Hash.ToLower())  $($_.Name)" })
Set-Content "$Releases\v0.0.2\checksums.txt" $sums
$server = Start-Process python -ArgumentList '-I', "$PSScriptRoot\release-server.py", $Releases, 'v0.0.2', '8765' -PassThru -WindowStyle Hidden -RedirectStandardError "$out\update-server.log"

# The app looks once, then waits a day after a failed look, so the server answers first.
for ($i = 0; $i -lt 60; $i++) { try { $null = Invoke-WebRequest -UseBasicParsing -TimeoutSec 2 'http://127.0.0.1:8765/download/v0.0.2/checksums.txt'; break } catch { Start-Sleep 1 } }
# Install v0.0.1 (before the throwaway profile, which would move the install folder).
$p = Start-Process $old -ArgumentList '/S' -Wait -PassThru
$h = Join-Path $env:RUNNER_TEMP ('uhome-' + [guid]::NewGuid().ToString('N').Substring(0, 8))
New-Item -ItemType Directory -Force "$h\Local", "$h\Roaming" | Out-Null
$env:USERPROFILE = $h; $env:HOME = $h; $env:LOCALAPPDATA = "$h\Local"; $env:APPDATA = "$h\Roaming"
$env:HELIOS_APP_RELEASES = 'http://127.0.0.1:8765'
$data = "$h\Local\helios"
$v = AppVersion
if ($p.ExitCode -eq 0 -and $v -eq 'helios-app v0.0.1') { Res install PASS $v } else { Res install FAIL "exit $($p.ExitCode), installed: '$v'" }

$proc = Start-Process $app -PassThru
if (WaitFor 180 { param($i) $i.app_update.ready -eq 'v0.0.2' }) { Res ready PASS "found v0.0.2, checked it against checksums.txt ($(Brief))" }
else { Res ready FAIL "no update ready after 3 min ($(Brief)); log: $(Get-Content "$data\app\app.log" -Raw -ErrorAction SilentlyContinue)" }
if ((Info).app_update.needs_you -eq $false) { Res asks PASS 'installs without asking' } else { Res asks FAIL "asks the person ($(Brief))" }

# The button: the setup runs silently, closes this app, and opens the new one.
try { $click = Invoke-RestMethod -Method Post -TimeoutSec 60 -Headers @{ 'X-Helios-App' = '1' } -ContentType 'application/json' -Body '{"action":"app-update"}' "$api/app/run" } catch { $click = "$_" }
$t = [Diagnostics.Stopwatch]::StartNew()
if (WaitFor 180 { param($i) $i.version -eq 'v0.0.2' }) { Res restart PASS "the app opened again as v0.0.2 in $([int]$t.Elapsed.TotalSeconds) s, updated from $((Info).app_update.updated_from), engine $((Info).engine)" }
else { Res restart FAIL "($(Brief)); click: $($click | ConvertTo-Json -Compress); log: $(Get-Content "$data\app\app.log" -Raw -ErrorAction SilentlyContinue)" }
$reg = (Get-ItemProperty $uninst -ErrorAction SilentlyContinue).DisplayVersion
$v = AppVersion
if ($v -eq 'helios-app v0.0.2' -and $reg -eq '0.0.2') { Res installed PASS "$app is v0.0.2, uninstall entry $reg" } else { Res installed FAIL "$app is '$v', uninstall entry $reg" }
if ($proc.HasExited) { Res old-exited PASS 'the old app closed' } else { Res old-exited FAIL 'the old app is still running' }

Get-Process helios-app, neutron-webview2-host -ErrorAction SilentlyContinue | Stop-Process -Force
Get-CimInstance Win32_Process -Filter "Name='helios.exe'" | Where-Object CommandLine -match dashboard | ForEach-Object { Stop-Process -Id $_.ProcessId -Force }
Copy-Item "$data\app\app.log" "$out\update-app.log" -ErrorAction SilentlyContinue
Stop-Process -Id $server.Id -Force -ErrorAction SilentlyContinue
Start-Process "$instDir\uninstall.exe" -ArgumentList '/S' -Wait
if (Select-String -Path "$out\results.txt" -Pattern '^update-.*\|FAIL\|' -Quiet) { exit 1 }
exit 0
