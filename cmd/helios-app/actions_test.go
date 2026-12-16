package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// The app reads `helios doctor` as helios v1.10.0 prints it, and offers the
// fixes its hints name as buttons.
func TestParseDoctor(t *testing.T) {
	out := "ok    helios: v1.10.0 at /home/ada/.local/bin/helios\n" +
		"note  Auto-sync: off; tokens, lines, and commits wait for `helios sync`\n" +
		"      Run `helios setup -auto-sync on`.\n" +
		"FIX   Site: no site set; run `helios login -server https://your-site`\n" +
		"FIX   Amp plugin: not installed; prompts count late or not at all\r\n" +
		"      Run `helios setup amp`.\r\n" +
		"note  Update: v1.11.0 is out\n" +
		"      Auto-update will install it soon, or run `helios update`.\n" +
		"FIX   Clock: 9 minutes behind\n" +
		"      Set this computer's clock automatically.\n" +
		"\n" +
		"3 problems to fix.\n"
	want := []check{
		{Name: "helios", Level: "ok", Detail: "v1.10.0 at /home/ada/.local/bin/helios"},
		{Name: "Auto-sync", Level: "note", Detail: "off; tokens, lines, and commits wait for `helios sync`", Fix: "auto-sync-on"},
		{Name: "Site", Level: "fix", Detail: "no site set", Fix: "login"},
		{Name: "Amp plugin", Level: "fix", Detail: "not installed; prompts count late or not at all", Fix: "setup:amp"},
		{Name: "Update", Level: "note", Detail: "v1.11.0 is out", Fix: "update"},
		{Name: "Clock", Level: "fix", Detail: "9 minutes behind", Hint: "Set this computer's clock automatically."},
	}
	if got := parseDoctor(out); !reflect.DeepEqual(got, want) {
		t.Errorf("parseDoctor:\n got %+v\nwant %+v", got, want)
	}
}

func TestSummary(t *testing.T) {
	for out, want := range map[string]string{
		"Reading logs: 77 files\nSent 12 records from this computer (td-1); 3 new.\nDashboard: https://h.example/dashboard\n": "Sent 12 records from this computer (td-1); 3 new.",
		"helios: no site set; run `helios login -server https://your-site`\n":                                                 "no site set",
		"helios v1.11.0 is out (you have v1.10.0). Run `helios update`.\n":                                                    "helios v1.11.0 is out (you have v1.10.0)",
	} {
		if got := summary(out); got != want {
			t.Errorf("summary(%q) = %q, want %q", out, got, want)
		}
	}
}

// Links out of the app open in the browser, and the window goes back to the
// last of the app's own pages, so it can't be left on a page with no way home.
func TestWindowStaysHome(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HELIOS_DATA_DIR", dir)
	os.WriteFile(filepath.Join(dir, "server"), []byte("https://h.example\n"), 0o600)
	var opened []string
	defer func(f func(string)) { openBrowser = f }(openBrowser)
	openBrowser = func(u string) { opened = append(opened, u) }
	a := &app{port: "7879"}
	stay := a.stay("http://localhost:7879/app.html")
	for _, c := range []struct{ loaded, back, opened string }{
		{"http://localhost:7879/projects.html", "", ""},
		{"https://github.com/part-avocado/helios", "http://localhost:7879/projects.html", "https://github.com/part-avocado/helios"},
		{"http://127.0.0.1:7879/settings.html#sync", "", ""},
		{"http://localhost:7879/docs.html#quick-start", "http://127.0.0.1:7879/settings.html#sync", "https://h.example/docs.html#quick-start"},
		{"http://localhost:7880/app.html", "http://127.0.0.1:7879/settings.html#sync", "http://localhost:7880/app.html"},
		{"about:blank", "http://127.0.0.1:7879/settings.html#sync", ""},
	} {
		opened = nil
		if got := stay(c.loaded); got != c.back {
			t.Errorf("stay(%q) = %q, want %q", c.loaded, got, c.back)
		}
		if want := []string{c.opened}; c.opened == "" && opened != nil || c.opened != "" && !reflect.DeepEqual(opened, want) {
			t.Errorf("stay(%q) opened %q, want %q", c.loaded, opened, c.opened)
		}
	}
	// With no site connected, the site's own pages have nowhere to open.
	os.Remove(filepath.Join(dir, "server"))
	if open, away := a.outside("http://localhost:7879/review/"); open != "" || !away {
		t.Errorf("outside(/review/) with no site = %q, %v", open, away)
	}
}
