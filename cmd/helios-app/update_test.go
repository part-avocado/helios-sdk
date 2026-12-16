package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// An app installed from the .tar.gz finds the latest release, takes its
// download only when it matches checksums.txt, and swaps itself for it.
func TestUpdateFromRelease(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows updates through its setup")
	}
	defer func(v string) { version = v }(version)
	version = "v1.2.3"

	// A release v1.3.0 whose app is a script that says its version.
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	script := []byte("#!/bin/sh\necho helios-app v1.3.0\n")
	tw.WriteHeader(&tar.Header{Name: "helios-app/", Typeflag: tar.TypeDir, Mode: 0o755})
	tw.WriteHeader(&tar.Header{Name: "helios-app/helios-app", Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(script))})
	tw.Write(script)
	tw.Close()
	gz.Close()
	asset := fmt.Sprintf("helios-app_1.3.0_linux_%s.tar.gz", runtime.GOARCH)
	sum := fmt.Sprintf("%x", sha256.Sum256(buf.Bytes()))
	mux := http.NewServeMux()
	mux.HandleFunc("/latest", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/tag/v1.3.0", http.StatusFound) })
	mux.HandleFunc("/download/v1.3.0/checksums.txt", func(w http.ResponseWriter, r *http.Request) { fmt.Fprintf(w, "%s  %s\n", sum, asset) })
	mux.HandleFunc("/download/v1.3.0/"+asset, func(w http.ResponseWriter, r *http.Request) { w.Write(buf.Bytes()) })
	srv := httptest.NewServer(mux)
	defer srv.Close()

	root := filepath.Join(t.TempDir(), "helios-app")
	os.MkdirAll(root, 0o755)
	os.WriteFile(filepath.Join(root, "helios-app"), []byte("#!/bin/sh\necho helios-app v1.2.3\n"), 0o755)
	u := &updater{dir: filepath.Join(t.TempDir(), "update"), releases: srv.URL, kind: "tar", root: root, client: srv.Client()}

	good := sum
	sum = fmt.Sprintf("%x", sha256.Sum256([]byte("something else")))
	if r, err := u.check(true); err == nil || r != nil || u.ready() != nil {
		t.Fatalf("a download that doesn't match checksums.txt: got %v, %v", r, err)
	}
	sum = good
	r, err := u.check(true)
	if err != nil || r == nil || r.tag != "v1.3.0" {
		t.Fatalf("check = %v, %v; want v1.3.0 ready", r, err)
	}
	if err := u.apply(r, false); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(filepath.Join(root, "helios-app")).Output()
	if string(out) != "helios-app v1.3.0\n" || err != nil {
		t.Fatalf("after the update the app says %q, %v", out, err)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(root), ".helios-app.*")); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}
