package main

import "testing"

// The app replaces the installed CLI only with a later release, so it never
// undoes `helios update`, and a development build is never swapped either way.
func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"1.6.0", "1.5.1", true},
		{"1.5.1", "1.6.0", false},
		{"1.10.0", "1.9.9", true}, // numbers, not text
		{"1.6.0", "1.6.0", false},
		{"v2.0.0", "1.9.0", true},
		{"dev", "1.6.0", false},
		{"1.6.0", "dev", false},
	} {
		if got := newer(c.a, c.b); got != c.want {
			t.Errorf("newer(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}
