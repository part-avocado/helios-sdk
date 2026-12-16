package main

import (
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
