package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

const createNoWindow = 0x08000000

// hideWindow keeps a console window from flashing up for each CLI run.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}

func openBrowser(url string) {
	exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
}

func showError(msg string) {
	user32 := syscall.NewLazyDLL("user32.dll")
	text, _ := syscall.UTF16PtrFromString(msg)
	title, _ := syscall.UTF16PtrFromString("Helios")
	user32.NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(title)), 0x10)
}

// addToPath puts dir on the user's PATH, as install.ps1 does, so `helios`
// works in new terminals. It returns what it changed, or "".
func addToPath(dir string) string {
	out, err := command("powershell", "-NoProfile", "-Command", "[Environment]::GetEnvironmentVariable('Path','User')").Output()
	if err != nil {
		return ""
	}
	cur := strings.TrimSpace(string(out))
	for _, p := range strings.Split(cur, ";") {
		if strings.EqualFold(filepath.Clean(strings.TrimRight(p, `\`)), filepath.Clean(dir)) {
			return ""
		}
	}
	next := strings.TrimRight(cur, ";")
	if next != "" {
		next += ";"
	}
	next += dir
	cmd := command("powershell", "-NoProfile", "-Command", "[Environment]::SetEnvironmentVariable('Path', $env:HELIOS_NEW_PATH, 'User')")
	cmd.Env = append(os.Environ(), "HELIOS_NEW_PATH="+next)
	if cmd.Run() != nil {
		return ""
	}
	return "your user PATH"
}
