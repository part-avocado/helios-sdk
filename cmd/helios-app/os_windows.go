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
