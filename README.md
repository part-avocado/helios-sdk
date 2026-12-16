# helios-sdk

The Helios desktop app: your AI coding time on this computer, by day and by project, updated as you work. Installing the app is enough. It installs and sets up the [helios](https://github.com/part-avocado/helios) command itself.

## Install

Download the installer for your computer from the [latest release](https://github.com/part-avocado/helios-sdk/releases/latest):

| System | File |
| --- | --- |
| Windows (64-bit, Arm, or 32-bit) | `helios-app_<version>_windows_<arch>_setup.exe`. Installs for you only, no administrator needed. |
| macOS | `helios-app_<version>_macos.dmg`. Drag Helios to Applications. |
| Debian, Ubuntu | `helios-app_<version>_<arch>.deb` |
| Other Linux | `helios-app_<version>_linux_<arch>.tar.gz`. Run `helios-app` from the folder. |

On first start, choose **Start tracking**. The app:

1. installs the `helios` command where the helios installers put it (`~/.local/bin`, or `%LOCALAPPDATA%\Programs\helios` on Windows) and adds that folder to your PATH;
2. runs `helios setup -yes`, which adds hooks to Claude Code, Codex, Amp, Cursor, Copilot, OpenCode, and the other tools it finds, and keeps Claude Code's history from being deleted after 30 days.

From then on, time counts whether the app is open or not. Open it to see today, your streak, a timeline of the day by tool, a year of days, and your projects. A line at the top lights up while an agent works, and the numbers update a few seconds after each prompt.

At each start and after each update, the app runs `helios doctor` and fixes what it safely can by itself: missing or outdated hooks and plugins, the PATH, a stale helios, auto-sync or auto-update turned off, and a failed sync. It never undoes what you chose in the app, such as **Stop tracking** or turning auto-sync off. What needs you, such as connecting a site, shows as one line on the dashboard.

**Settings** does what the `helios` command does, with no terminal: connect a site (`helios login`), sync and resend all (`sync -force`), auto-sync and auto-update, checks (`doctor`, `ping`), set up again or stop tracking, report a problem, update, save a stats file (`export`), calibrate, theme, and uninstall.

Everything is read from logs on this computer. Nothing leaves it unless you connect a helios site.

> [!NOTE]
> The installers are not signed yet. Windows may show a SmartScreen warning (choose **More info**, then **Run anyway**). On macOS, open Helios once, then allow it under System Settings, Privacy & Security.

## How it works

The app is a small Go program (about 8 MB) with three parts:

- **Data.** It runs the CLI's `helios dashboard` on a free port of `localhost`, so every number comes from the same code as the CLI and the website.
- **Page.** It serves the CLI's dashboard, projects, and settings pages with the app's own parts added: the live line, first-run setup, and Settings for this computer (`web/`). Settings runs the installed CLI for each action (`cmd/helios-app/actions.go`). The site's fonts are bundled, so opening the app contacts no one.
- **Window.** It speaks the [Neutron](https://neutronfoundation.org) core protocol to a Neutron *system core*: a small host program around the web view your OS already has (WebView2 on Windows, WKWebView on macOS, WebKitGTK on Linux). No browser engine is bundled, so installers are 5 to 6 MB. Without a core, it opens the same page in your default browser and quits once that tab has been closed for two minutes.

Neutron 0.1.0 releases cores for Windows x64 (Arm runs it too), macOS on Apple silicon, and Linux x64 with WebKitGTK 6 and GLib 2.76 or later (Ubuntu 24.04 and newer). Elsewhere, such as 32-bit Windows, Intel Macs, and older Linux, the app uses the browser. On Ubuntu 24.04 and later, WebKitGTK's sandbox needs the AppArmor profile that the `.deb` installs; run from the `.tar.gz` there, the app uses the browser. Windows 10 needs the [WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/), which Windows 11 includes; without it the app uses the browser too.

When the app's bundled CLI is a newer release than the one installed, the app installs it on start. It never replaces a newer one, so `helios update` keeps working.

The app updates itself too. Once a day, while auto-update is on (the same setting as the CLI's), it looks for a newer helios-sdk release, downloads this computer's installer, and keeps it only if it matches the release's `checksums.txt`. On macOS and the Linux `.tar.gz`, it also runs the new app to check it starts. The update goes in when you quit the app, or at its next start, or right away with **Restart to update** in Settings, Updates. On Windows, the setup runs silently. Two updates wait for a click, because the OS asks: the `.deb`, which needs your password, and a Helios.app in a folder you can't change, which opens the new `.dmg` for you to drag in. **Update** in Settings updates both the CLI and the app.

## Develop

```sh
go test ./...
go run ./cmd/helios-app -browser   # uses the helios on your PATH
```

Any helios you run on a computer signed in to a helios site counts as your work there. To try the app without that, clear `HELIOS_SERVER`, `HELIOS_KEY`, and `HELIOS_CLOUD`, and set `HOME` and `HELIOS_DATA_DIR` to throwaway folders.

`scripts/package.sh linux|windows|macos dist` builds installers (Windows needs `makensis`; macOS builds on a Mac). `HELIOS_VERSION` and `NEUTRON_VERSION` pick the CLI and core releases they ship.

## Release

Set `HELIOS_VERSION` to the helios release to ship, run the Installer E2E workflow (it installs and checks every installer on the systems it targets), then push a `v<version>` tag. The Release workflow builds every installer and publishes them with `checksums.txt`.

## License

MIT. The installers also contain the helios CLI (AGPL-3.0, [source](https://github.com/part-avocado/helios)), a Neutron core (MIT), and the Geist and Instrument Serif fonts (SIL OFL 1.1); see `packaging/NOTICE.txt`.
