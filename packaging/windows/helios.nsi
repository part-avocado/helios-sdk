; The Windows installer: a per-user install, so it needs no administrator.
; scripts/package.sh passes VERSION, ARCH, SRC (the staged folder), and OUT.
Unicode true
SetCompressor /SOLID lzma
RequestExecutionLevel user
!include "MUI2.nsh"
!include "FileFunc.nsh"

Name "Helios"
OutFile "${OUT}"
InstallDir "$LOCALAPPDATA\Programs\Helios App"
!define UNINST "Software\Microsoft\Windows\CurrentVersion\Uninstall\Helios App"
VIProductVersion "${VERSION}.0"
VIAddVersionKey "ProductName" "Helios"
VIAddVersionKey "FileVersion" "${VERSION}"
VIAddVersionKey "FileDescription" "Helios installer"
VIAddVersionKey "LegalCopyright" "MIT; see NOTICE.txt"

!define MUI_ICON "${SRC}\helios.ico"
!define MUI_UNICON "${SRC}\helios.ico"
!define MUI_FINISHPAGE_RUN "$INSTDIR\helios-app.exe"
!define MUI_FINISHPAGE_RUN_TEXT "Open Helios"
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

Section
	; A running Helios holds its files open; ask it to close first.
	nsExec::Exec 'taskkill /IM helios-app.exe /F'
	Sleep 1000 ; its window and dashboard end with it
	SetOutPath "$INSTDIR"
	File /r "${SRC}\*.*"
	WriteUninstaller "$INSTDIR\uninstall.exe"
	CreateShortcut "$SMPROGRAMS\Helios.lnk" "$INSTDIR\helios-app.exe" "" "$INSTDIR\helios.ico"
	WriteRegStr HKCU "${UNINST}" "DisplayName" "Helios"
	WriteRegStr HKCU "${UNINST}" "DisplayVersion" "${VERSION}"
	WriteRegStr HKCU "${UNINST}" "Publisher" "part-avocado"
	WriteRegStr HKCU "${UNINST}" "DisplayIcon" "$INSTDIR\helios.ico"
	WriteRegStr HKCU "${UNINST}" "UninstallString" '"$INSTDIR\uninstall.exe"'
	WriteRegDWORD HKCU "${UNINST}" "NoModify" 1
	WriteRegDWORD HKCU "${UNINST}" "NoRepair" 1
	; The app updates itself with `setup.exe /S /relaunch /D=<its folder>`
	; (cmd/helios-app/update.go), and opens again after.
	${GetParameters} $0
	ClearErrors
	${GetOptions} $0 "/relaunch" $1
	IfErrors +2
	Exec '"$INSTDIR\helios-app.exe"'
SectionEnd

; Removes the app. The helios command it installed, its hooks, and your
; recorded time stay; `helios uninstall` removes those.
Section "Uninstall"
	nsExec::Exec 'taskkill /IM helios-app.exe /F'
	Delete "$SMPROGRAMS\Helios.lnk"
	RMDir /r "$INSTDIR"
	DeleteRegKey HKCU "${UNINST}"
SectionEnd
