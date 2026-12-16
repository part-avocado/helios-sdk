//go:build !windows

package main

import (
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

func hideWindow(*exec.Cmd) {}

// tied makes a command that stops when the app does, even when the app is
// killed: a shell runs it and stops it once its input reaches its end,
// which happens when the app closes the pipe or exits.
func tied(name string, args ...string) *exec.Cmd {
	return exec.Command("/bin/sh", append([]string{"-c", `"$0" "$@" & read x; kill $!`, name}, args...)...)
}

// guarded is tied for a command that ends by itself: the shell waits for
// it and exits with its status, and still stops it if the app goes first.
func guarded(name string, args ...string) *exec.Cmd {
	return exec.Command("/bin/sh", append([]string{"-c", `exec 3<&0; "$0" "$@" </dev/null & p=$!; { read x <&3; kill $p; } & w=$!; wait $p; s=$?; kill $w 2>/dev/null; exit $s`, name}, args...)...)
}

// tie is for Windows; on Unix, tied and the core host's end of input do its job.
func tie(*os.Process) {}

// openBrowser is a variable so tests can see what would open.
var openBrowser = func(url string) {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	if err := exec.Command(name, url).Start(); err != nil {
		log.Printf("open %s yourself: %v", url, err)
	}
}

// showError tells someone who started the app from a menu or the Dock,
// with no terminal to read, why it stopped.
func showError(msg string) {
	if runtime.GOOS == "darwin" {
		exec.Command("osascript", "-e", `display alert "Helios" message `+quote(msg)).Run()
		return
	}
	for _, c := range [][]string{{"zenity", "--error", "--title=Helios", "--text=" + msg}, {"kdialog", "--error", msg}, {"notify-send", "Helios", msg}} {
		if exec.Command(c[0], c[1:]...).Run() == nil {
			return
		}
	}
}

func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// addToPath puts dir on the PATH of new terminals, as install.sh does, so
// `helios` works there. It returns the file it changed, or "" when it
// changed nothing.
func addToPath(dir string) string {
	for _, p := range filepath.SplitList(os.Getenv("PATH")) {
		if filepath.Clean(p) == filepath.Clean(dir) {
			return ""
		}
	}
	home, _ := os.UserHomeDir()
	line := `export PATH="` + dir + `:$PATH"`
	var profile string
	switch shell := os.Getenv("SHELL"); {
	case strings.HasSuffix(shell, "/zsh") || (shell == "" && runtime.GOOS == "darwin"):
		profile = filepath.Join(home, ".zshrc")
		if d := os.Getenv("ZDOTDIR"); d != "" {
			profile = filepath.Join(d, ".zshrc")
		}
	case strings.HasSuffix(shell, "/bash"):
		profile = filepath.Join(home, ".bashrc")
		if runtime.GOOS == "darwin" {
			profile = filepath.Join(home, ".bash_profile")
		}
	case strings.HasSuffix(shell, "/fish"):
		cfg := os.Getenv("XDG_CONFIG_HOME")
		if cfg == "" {
			cfg = filepath.Join(home, ".config")
		}
		profile = filepath.Join(cfg, "fish", "conf.d", "helios.fish")
		line = `fish_add_path "` + dir + `"`
	default:
		profile = filepath.Join(home, ".profile")
	}
	if b, err := os.ReadFile(profile); err == nil && strings.Contains(string(b), line) {
		return ""
	}
	os.MkdirAll(filepath.Dir(profile), 0o755)
	f, err := os.OpenFile(profile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return ""
	}
	defer f.Close()
	f.WriteString("\n# Added by the helios installer\n" + line + "\n")
	return profile
}

// relaunchApp turns this process into the app at exe, with the same
// arguments, so it keeps its place in the Dock or the taskbar.
func relaunchApp(exe string) error {
	return syscall.Exec(exe, append([]string{exe}, os.Args[1:]...), os.Environ())
}

// startSetup is for Windows.
func startSetup(string, string, bool) error { return errors.New("no setup here") }
