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

// tied is command: tie stops it with the app on Windows.
func tied(name string, args ...string) *exec.Cmd { return command(name, args...) }

// guarded is tied for a command that ends by itself; tie does the rest.
func guarded(name string, args ...string) *exec.Cmd { return command(name, args...) }

// job holds the processes the app starts, and ends them when the app exits
// for any reason, since Windows lets a killed process's children run on.
var job = func() syscall.Handle {
	h, _, _ := kernel32.NewProc("CreateJobObjectW").Call(0, 0)
	// JOBOBJECT_EXTENDED_LIMIT_INFORMATION with JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE.
	var info struct {
		basicLimit
		_                                  [(8 - unsafe.Sizeof(basicLimit{})%8) % 8]byte // C aligns the next field to 8 on 386 too
		io                                 [6]uint64
		processMemoryLimit, jobMemoryLimit uintptr
		peakProcessMemory, peakJobMemory   uintptr
	}
	info.limitFlags = 0x2000
	kernel32.NewProc("SetInformationJobObject").Call(h, 9, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info))
	return syscall.Handle(h)
}()

var kernel32 = syscall.NewLazyDLL("kernel32.dll")

// basicLimit is JOBOBJECT_BASIC_LIMIT_INFORMATION.
type basicLimit struct {
	perProcessUserTimeLimit, perJobUserTimeLimit int64
	limitFlags                                   uint32
	minWorkingSet, maxWorkingSet                 uintptr
	activeProcessLimit                           uint32
	affinity                                     uintptr
	priorityClass, schedulingClass               uint32
}

// tie ends p when the app ends.
func tie(p *os.Process) {
	const setQuotaAndTerminate = 0x0100 | 0x0001
	h, err := syscall.OpenProcess(setQuotaAndTerminate, false, uint32(p.Pid))
	if err != nil {
		return
	}
	defer syscall.CloseHandle(h)
	kernel32.NewProc("AssignProcessToJobObject").Call(uintptr(job), uintptr(h))
}

// openBrowser is a variable so tests can see what would open.
var openBrowser = func(url string) {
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
	if !addToUserPath("Path", dir) {
		return ""
	}
	return "your user PATH"
}

// addToUserPath adds dir to the user's environment variable name, a list of
// folders, unless it holds dir already, and reports whether it changed it.
// It edits the registry itself, keeping the value's type, so entries such
// as %USERPROFILE%\bin stay as they are, rather than starting PowerShell
// twice, which takes seconds on an old laptop.
func addToUserPath(name, dir string) bool {
	var key syscall.Handle
	if syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, utf16("Environment"), 0, syscall.KEY_QUERY_VALUE|syscall.KEY_SET_VALUE, &key) != nil {
		return false
	}
	defer syscall.RegCloseKey(key)
	cur, typ := "", uint32(syscall.REG_EXPAND_SZ)
	var size uint32
	switch err := syscall.RegQueryValueEx(key, utf16(name), nil, &typ, nil, &size); {
	case err == syscall.ERROR_FILE_NOT_FOUND:
		typ = syscall.REG_EXPAND_SZ
	case err != nil || typ != syscall.REG_SZ && typ != syscall.REG_EXPAND_SZ:
		return false
	case size > 0:
		buf := make([]uint16, size/2+1)
		if syscall.RegQueryValueEx(key, utf16(name), nil, &typ, (*byte)(unsafe.Pointer(&buf[0])), &size) != nil {
			return false
		}
		cur = syscall.UTF16ToString(buf)
	}
	for _, p := range strings.Split(cur, ";") {
		if strings.EqualFold(filepath.Clean(strings.TrimRight(expand(p), `\`)), filepath.Clean(dir)) {
			return false
		}
	}
	next := strings.TrimRight(cur, ";")
	if next != "" {
		next += ";"
	}
	data := syscall.StringToUTF16(next + dir)
	if r, _, _ := advapi32.NewProc("RegSetValueExW").Call(uintptr(key), uintptr(unsafe.Pointer(utf16(name))), 0, uintptr(typ), uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)*2)); r != 0 {
		return false
	}
	// Tell Explorer, which starts new terminals, that the environment changed (WM_SETTINGCHANGE to HWND_BROADCAST, aborting if a window hangs).
	syscall.NewLazyDLL("user32.dll").NewProc("SendMessageTimeoutW").Call(0xffff, 0x001A, 0, uintptr(unsafe.Pointer(utf16("Environment"))), 0x0002, 5000, 0)
	return true
}

var advapi32 = syscall.NewLazyDLL("advapi32.dll")

func utf16(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}

// expand is s with its %VARIABLES% filled in, as Windows reads a PATH entry.
func expand(s string) string {
	buf := make([]uint16, 1024)
	for {
		r, _, _ := kernel32.NewProc("ExpandEnvironmentStringsW").Call(uintptr(unsafe.Pointer(utf16(s))), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		n := uint32(r)
		if n == 0 {
			return s
		}
		if int(n) <= len(buf) {
			return syscall.UTF16ToString(buf[:n])
		}
		buf = make([]uint16, n)
	}
}

// relaunchApp starts the app at exe again.
func relaunchApp(exe string) error { return exec.Command(exe).Start() }

// startSetup runs an update's setup with no window: it closes the app,
// installs over dir, and with relaunch, starts the new app. The setup
// wants /D last and unquoted, even with spaces in it, so the command line
// is written by hand.
func startSetup(setup, dir string, relaunch bool) error {
	cmd := exec.Command(setup)
	line := `"` + setup + `" /S`
	if relaunch {
		line += " /relaunch"
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: line + " /D=" + dir}
	return cmd.Start()
}
