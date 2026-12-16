package main

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

// The app updates itself as the helios CLI does (`helios update`): once a
// day it asks which helios-sdk release is the latest, downloads this
// computer's installer from it, and checks it against the release's
// checksums.txt. On macOS and Linux it also runs the new app to see that it
// says it is that release. Then it puts the new app in place when the app
// quits, or at the next start, so it never closes a window someone is
// using. The .deb needs the system's password, so that one waits for a
// click, as does a Helios.app in a folder the person can't write to.
//
// Auto-update is the CLI's own setting (auto-update-off in the data
// folder), so one switch turns both off. The CLI updates itself and the
// app updates itself; the app installs its bundled CLI only over an older
// one (ensureCLI), so neither undoes the other.

const appReleases = "https://github.com/part-avocado/helios-sdk/releases"

// releaseTag is what a release's version looks like. Any other version,
// such as a development or test build, never updates.
var releaseTag = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)

const (
	updateEvery  = 24 * time.Hour
	maxInstaller = 200 << 20 // far more than an installer takes
	// updatedFor is how long Updates says what the last update installed.
	updatedFor = 72 * time.Hour
)

// updater keeps the app's update in appDir/update: "checked", whose time
// is the last look, and "ready", the release that is downloaded, checked,
// and waiting to go in, and where it is.
type updater struct {
	dir      string
	releases string
	kind     string // how this copy was installed: setup, dmg, deb, or tar; "" when it can't update
	root     string // what an update replaces: the install folder, Helios.app, or the app's folder
	client   *http.Client
	mu       sync.Mutex // one look at a time
}

type update struct{ tag, path string }

func newUpdater(appDir string) *updater {
	u := &updater{dir: filepath.Join(appDir, "update"), releases: appReleases, client: &http.Client{Timeout: 10 * time.Minute}}
	// For tests of a whole update against a release served on this computer.
	if r := os.Getenv("HELIOS_APP_RELEASES"); r != "" {
		u.releases = r
	}
	u.kind, u.root = installKind(exeDir())
	// What an earlier version downloaded is done with once this one runs.
	if r := u.ready(); r == nil || !newer(r.tag, version) {
		u.clear()
	}
	return u
}

// installKind tells from the app's folder which installer put it there.
func installKind(dir string) (kind, root string) {
	switch runtime.GOOS {
	case "windows":
		return "setup", dir
	case "darwin":
		if app := filepath.Dir(filepath.Dir(dir)); filepath.Base(dir) == "MacOS" && strings.HasSuffix(app, ".app") {
			return "dmg", app
		}
	case "linux":
		if dir == "/usr/lib/helios-app" {
			return "deb", dir
		}
		if _, err := os.Stat(filepath.Join(dir, "helios")); err == nil {
			return "tar", dir
		}
	}
	return "", ""
}

// asset is this computer's installer in release tag.
func (u *updater) asset(tag string) string {
	num := strings.TrimPrefix(tag, "v")
	switch u.kind {
	case "setup":
		return fmt.Sprintf("helios-app_%s_windows_%s_setup.exe", num, runtime.GOARCH)
	case "dmg":
		return "helios-app_" + num + "_macos.dmg"
	case "deb":
		return fmt.Sprintf("helios-app_%s_%s.deb", num, runtime.GOARCH)
	}
	return fmt.Sprintf("helios-app_%s_linux_%s.tar.gz", num, runtime.GOARCH)
}

// exe is the app's executable once an update is in place.
func (u *updater) exe() string {
	if u.kind == "dmg" {
		return filepath.Join(u.root, "Contents", "MacOS", "helios-app")
	}
	return filepath.Join(u.root, "helios-app"+exeExt)
}

// ready is the update waiting to go in, or nil.
func (u *updater) ready() *update {
	b, err := os.ReadFile(filepath.Join(u.dir, "ready"))
	tag, p, ok := strings.Cut(strings.TrimSpace(string(b)), "\t")
	if err != nil || !ok || !releaseTag.MatchString(tag) {
		return nil
	}
	if _, err := os.Stat(p); err != nil {
		return nil
	}
	return &update{tag, p}
}

// needsYou reports whether r goes in only when the person asks: the OS
// asks for a password for it, or for them to drag Helios to Applications.
func (u *updater) needsYou(r *update) bool {
	return u.kind == "deb" || strings.HasSuffix(r.path, ".dmg")
}

// clear removes what an update left: its downloads, its unpacked app, and
// what it replaced.
func (u *updater) clear() {
	if u.kind == "dmg" || u.kind == "tar" {
		os.RemoveAll(u.beside("update"))
		os.RemoveAll(u.beside("old"))
	}
	entries, _ := os.ReadDir(u.dir)
	for _, e := range entries {
		if e.Name() != "checked" && e.Name() != "updated" {
			os.RemoveAll(filepath.Join(u.dir, e.Name()))
		}
	}
}

// beside is a hidden folder next to what an update replaces, on the same
// disk, so the new app moves into place with one rename.
func (u *updater) beside(what string) string {
	return filepath.Join(filepath.Dir(u.root), "."+filepath.Base(u.root)+"."+what)
}

// check looks for a newer release, at most once a day unless now is set,
// and downloads, checks, and readies it. It returns the release that is
// ready, if any.
func (u *updater) check(now bool) (*update, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.kind == "" || !releaseTag.MatchString(version) {
		return nil, nil
	}
	checked := filepath.Join(u.dir, "checked")
	if st, err := os.Stat(checked); !now && err == nil && time.Since(st.ModTime()) < updateEvery && time.Since(st.ModTime()) > -time.Hour {
		return u.ready(), nil
	}
	os.MkdirAll(u.dir, 0o700)
	os.WriteFile(checked, nil, 0o600)
	tag, err := u.latest()
	if err != nil {
		return nil, err
	}
	if !newer(tag, version) {
		u.clear()
		return nil, nil
	}
	if r := u.ready(); r != nil && r.tag == tag {
		return r, nil
	}
	u.clear()
	r, err := u.fetch(tag)
	if err != nil {
		u.clear()
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(u.dir, "ready"), []byte(r.tag+"\t"+r.path+"\n"), 0o600); err != nil {
		return nil, err
	}
	log.Printf("update %s ready: %s", r.tag, r.path)
	return r, nil
}

// latest asks where the releases' "latest" link leads, which ends in the
// newest release's tag: one request, and no GitHub API allowance.
func (u *updater) latest() (string, error) {
	c := *u.client
	c.Timeout = time.Minute
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := u.get(&c, u.releases+"/latest")
	if err != nil {
		return "", err
	}
	res.Body.Close()
	loc, err := res.Location()
	if err != nil {
		return "", fmt.Errorf("%s/latest answered %s", u.releases, res.Status)
	}
	if tag := path.Base(loc.Path); releaseTag.MatchString(tag) {
		return tag, nil
	}
	return "", fmt.Errorf("no release at %s", u.releases)
}

func (u *updater) get(c *http.Client, url string) (*http.Response, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "helios-app/"+version)
	return c.Do(req)
}

// fetch downloads this computer's installer from release tag, keeps it
// only if it matches the release's checksums.txt, and unpacks it where it
// can go in by a rename.
func (u *updater) fetch(tag string) (*update, error) {
	base := u.releases + "/download/" + tag
	asset := u.asset(tag)
	res, err := u.get(u.client, base+"/checksums.txt")
	if err != nil {
		return nil, err
	}
	sums, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	res.Body.Close()
	if err != nil || res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("checksums.txt of %s: %s %v", tag, res.Status, err)
	}
	want := ""
	for _, line := range strings.Split(string(sums), "\n") {
		if f := strings.Fields(line); len(f) == 2 && strings.TrimPrefix(f[1], "*") == asset {
			want = strings.ToLower(f[0])
		}
	}
	if want == "" {
		return nil, fmt.Errorf("%s has no %s", tag, asset)
	}
	file := filepath.Join(u.dir, asset)
	if err := u.download(base+"/"+asset, file, want); err != nil {
		return nil, err
	}
	switch u.kind {
	case "dmg":
		staged := u.beside("update")
		os.RemoveAll(staged)
		if err := unpackDmg(file, staged); err != nil {
			if err == errCantWrite {
				return &update{tag, file}, nil // the person drags it in
			}
			return nil, err
		}
		os.Remove(file)
		return u.tried(tag, staged, filepath.Join(staged, "Contents", "MacOS", "helios-app"))
	case "tar":
		staged := u.beside("update")
		os.RemoveAll(staged)
		if err := untar(file, staged); err != nil {
			os.RemoveAll(staged)
			return nil, err
		}
		os.Remove(file)
		return u.tried(tag, staged, filepath.Join(staged, "helios-app"))
	}
	return &update{tag, file}, nil
}

// download saves url to file, if its SHA-256 is sum.
func (u *updater) download(url, file, sum string) error {
	res, err := u.get(u.client, url)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", url, res.Status)
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o700)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(res.Body, maxInstaller+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	switch {
	case err != nil:
	case n > maxInstaller:
		err = fmt.Errorf("%s is too big", url)
	case hex.EncodeToString(h.Sum(nil)) != sum:
		err = fmt.Errorf("%s does not match checksums.txt", path.Base(url))
	}
	if err != nil {
		os.Remove(file)
	}
	return err
}

// tried runs the unpacked app's -version, and keeps it only if it says it
// is release tag.
func (u *updater) tried(tag, staged, exe string) (*update, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-version")
	hideWindow(cmd)
	out, err := cmd.Output()
	if got := strings.TrimSpace(string(out)); err != nil || got != "helios-app "+tag {
		os.RemoveAll(staged)
		return nil, fmt.Errorf("the new app did not run (%q, %v)", got, err)
	}
	return &update{tag, staged}, nil
}

// untar unpacks the .tar.gz's helios-app folder into dest.
func untar(file, dest string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name, ok := strings.CutPrefix(h.Name, "helios-app/")
		if !ok || name == "" {
			continue
		}
		if !filepath.IsLocal(name) {
			return fmt.Errorf("%s: bad path %q", file, h.Name)
		}
		p := filepath.Join(dest, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = os.MkdirAll(p, 0o755)
		case tar.TypeSymlink:
			if !filepath.IsLocal(filepath.Join(filepath.Dir(name), h.Linkname)) {
				return fmt.Errorf("%s: bad link %q", file, h.Name)
			}
			err = os.Symlink(h.Linkname, p)
		case tar.TypeReg:
			var w *os.File
			if w, err = os.OpenFile(p, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, h.FileInfo().Mode().Perm()|0o200); err == nil {
				_, err = io.Copy(w, tr)
				if cerr := w.Close(); err == nil {
					err = cerr
				}
			}
		}
		if err != nil {
			return err
		}
	}
}

// errCantWrite means the person can't change the folder Helios.app is in,
// such as when macOS runs it from a read-only copy.
var errCantWrite = errors.New("can't write next to Helios.app")

// unpackDmg copies the Helios.app in a .dmg to dest.
func unpackDmg(dmg, dest string) error {
	if os.Mkdir(dest, 0o755) != nil {
		return errCantWrite
	}
	os.Remove(dest)
	mnt, err := os.MkdirTemp("", "helios-dmg")
	if err != nil {
		return err
	}
	defer os.Remove(mnt)
	if out, err := exec.Command("hdiutil", "attach", "-nobrowse", "-readonly", "-noautoopen", "-mountpoint", mnt, dmg).CombinedOutput(); err != nil {
		return fmt.Errorf("hdiutil attach: %v: %s", err, out)
	}
	defer exec.Command("hdiutil", "detach", "-force", mnt).Run()
	if out, err := exec.Command("ditto", filepath.Join(mnt, "Helios.app"), dest).CombinedOutput(); err != nil {
		return fmt.Errorf("ditto: %v: %s", err, out)
	}
	return nil
}

// apply puts update r in place without asking: it swaps the app's folder
// for the new one, or runs the Windows setup silently. With relaunch, the
// new app starts in place of this one: on Windows the setup starts it, and
// the caller must exit; elsewhere this process becomes it.
func (u *updater) apply(r *update, relaunch bool) error {
	os.Remove(filepath.Join(u.dir, "ready")) // tried once, so a setup that fails can't run at every start
	if u.kind == "setup" {
		if err := startSetup(r.path, u.root, relaunch); err != nil {
			return err
		}
		u.installed(r.tag)
		return nil
	}
	old := u.beside("old")
	os.RemoveAll(old)
	if err := os.Rename(u.root, old); err != nil {
		return err
	}
	if err := os.Rename(r.path, u.root); err != nil {
		os.Rename(old, u.root)
		return err
	}
	os.RemoveAll(old)
	u.installed(r.tag)
	log.Printf("updated to %s", r.tag)
	if relaunch {
		return relaunchApp(u.exe())
	}
	return nil
}

// install puts in an update that needs the person: the .deb through the
// system's password prompt, or the .dmg opened for them to drag in.
func (u *updater) install(r *update) error {
	if strings.HasSuffix(r.path, ".dmg") {
		return exec.Command("open", r.path).Run()
	}
	if out, err := exec.Command("pkexec", "dpkg", "-i", r.path).CombinedOutput(); err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	os.Remove(filepath.Join(u.dir, "ready"))
	u.installed(r.tag)
	return nil
}

// installed notes what an update replaced, for the new app to say.
func (u *updater) installed(tag string) {
	os.WriteFile(filepath.Join(u.dir, "updated"), []byte(version+" "+tag+"\n"), 0o600)
}

// updated is the version the last update replaced, while this app is the
// one it installed and for three days after.
func (u *updater) updated() string {
	file := filepath.Join(u.dir, "updated")
	b, err := os.ReadFile(file)
	st, serr := os.Stat(file)
	f := strings.Fields(string(b))
	if err != nil || serr != nil || len(f) != 2 || f[1] != version || time.Since(st.ModTime()) > updatedFor {
		return ""
	}
	return f[0]
}

// autoUpdateOn is the CLI's auto-update setting, which the app follows too.
func autoUpdateOn() bool {
	_, err := os.Stat(filepath.Join(dataDir(), "auto-update-off"))
	return err != nil
}

// keepUpdated looks for an app update once a day while auto-update is on.
// Most hours that is one look at a file's time.
func (a *app) keepUpdated() {
	for {
		if autoUpdateOn() {
			if _, err := a.updates.check(false); err != nil {
				log.Printf("app update: %v", err)
			}
		}
		time.Sleep(time.Hour)
	}
}

// finish is the app's last step: it stops the dashboard, then puts a ready
// update in place, unless it waits for the person. Windows' setup runs at
// the next start rather than now, so shutting the computer down can't
// stop it halfway. With restart, the new app, or this one again, starts.
func (a *app) finish(restart bool) {
	a.dash.stop()
	u := a.updates
	r := u.ready()
	if r != nil && !u.needsYou(r) && (restart || autoUpdateOn() && u.kind != "setup") {
		if err := u.apply(r, restart); err != nil {
			log.Printf("app update %s: %v", r.tag, err)
		} else if restart {
			return // Windows' setup starts the new app
		}
	}
	if restart && u.kind != "" {
		if err := relaunchApp(u.exe()); err != nil {
			log.Printf("restart: %v", err)
		}
	}
}

// installUpdate is the Restart to update button, and the check's Fix.
func (a *app) installUpdate() map[string]any {
	u := a.updates
	r := u.ready()
	if r == nil {
		return map[string]any{"ok": false, "text": "No update ready"}
	}
	if u.needsYou(r) {
		if err := u.install(r); err != nil {
			return map[string]any{"ok": false, "text": err.Error()}
		}
		if u.kind != "deb" {
			return map[string]any{"ok": true, "text": "Drag Helios to Applications"}
		}
	}
	go func() {
		time.Sleep(300 * time.Millisecond) // the page gets its answer first
		select {
		case a.restart <- struct{}{}:
		default:
		}
	}()
	return map[string]any{"ok": true, "text": "Restarting…"}
}

// updateCheck is the app's line in Checks when an update waits for the
// person, which the dashboard shows too.
func (a *app) updateCheck() []check {
	r := a.updates.ready()
	if r == nil || !a.updates.needsYou(r) {
		return nil
	}
	return []check{{Name: "App", Level: "fix", Detail: r.tag + " ready", Fix: "app-update"}}
}

// updateInfo is what Updates shows about the app's own update.
func (a *app) updateInfo() map[string]any {
	info := map[string]any{"updated_from": a.updates.updated()}
	if r := a.updates.ready(); r != nil {
		info["ready"] = r.tag
		info["needs_you"] = a.updates.needsYou(r)
	}
	return info
}
