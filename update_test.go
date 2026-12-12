package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// platformAsset is the release asset fetchUpdate picks on this machine:
// apitool-<goos>-<arch>, plus .exe on Windows.
func platformAsset() string {
	name := "apitool-" + runtime.GOOS + "-" + runtime.GOARCH
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return name
}

// TestUpdateCheck covers the version gate: semver comparison, picking the
// platform's asset out of a release, and a full check against a fake
// releases/latest endpoint (newer, equal and broken payloads).
func TestUpdateCheck(t *testing.T) {
	if !semverLess("v0.1.0", "0.2.0") || !semverLess("0.1.9", "v0.10.0") || semverLess("v0.1.1", "v0.1.1") || semverLess("v0.2.0", "v0.1.9") {
		t.Fatal("semverLess is wrong")
	}

	assets := []relAsset{
		{Name: "apitool-windows-amd64.exe", Size: 15093760, BrowserDownloadURL: "https://example.com/win.exe"},
		{Name: "apitool-linux-amd64", Size: 15908128, BrowserDownloadURL: "https://example.com/linux"},
		{Name: "apitool-darwin-arm64", Size: 0, BrowserDownloadURL: "https://example.com/mac"},
	}
	a, ok := pickAsset(assets, "windows", "amd64")
	if !ok || a.Name != "apitool-windows-amd64.exe" {
		t.Fatalf("windows asset = %+v ok=%v", a, ok)
	}
	if a2, ok := pickAsset(assets, "darwin", "arm64"); ok || a2.Name != "" {
		t.Fatal("the zero-size darwin asset must be rejected")
	}
	if _, ok := pickAsset(assets, "linux", "arm64"); ok {
		t.Fatal("no linux-arm64 asset exists")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/"+repoSlug+"/releases/latest" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `{"tag_name":"v9.9.9","html_url":"https://github.com/oyzy/api-tool/releases/tag/v9.9.9","body":"修复与改进","assets":[{"name":"%s","size":123,"browser_download_url":"%s/win.exe"}]}`, platformAsset(), srvAssetBase)
	}))
	defer srv.Close()
	srvAssetBase = srv.URL

	old := updateAPIBase
	updateAPIBase = srv.URL
	defer func() { updateAPIBase = old }()

	info, err := fetchUpdate(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !info.available || info.version != "v9.9.9" || info.assetName != platformAsset() || info.notes != "修复与改进" {
		t.Fatalf("update info = %+v", info)
	}
	if info.upToDate {
		t.Fatal("v9.9.9 must not read as up to date for v0.1.0")
	}

	// the same version reads as up to date
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"tag_name":"v`+appVersion+`"}`)
	}))
	defer srv2.Close()
	updateAPIBase = srv2.URL
	info, err = fetchUpdate(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if info.available || !info.upToDate {
		t.Fatalf("same version = %+v, want up to date", info)
	}

	// a broken endpoint reports the error, not a phantom update
	srv3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `not json`)
	}))
	defer srv3.Close()
	updateAPIBase = srv3.URL
	if _, err = fetchUpdate(context.Background()); err == nil {
		t.Fatal("garbage payload must error")
	}
}

// srvAssetBase lets the fake release point its download URL back at the test
// server.
var srvAssetBase string

// TestUpdateApply drives the self-swap: the old exe steps aside as .old, the
// downloaded bytes take its place, and a second apply puts the old content
// back (the rollback path).
func TestUpdateApply(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "apitool.exe")
	if err := os.WriteFile(exe, []byte("OLD-BYTES"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := applyUpdateFile(exe, []byte("NEW-BYTES")); err != nil {
		t.Fatal(err)
	}
	live, err := os.ReadFile(exe)
	if err != nil || string(live) != "NEW-BYTES" {
		t.Fatalf("live exe = %q (%v), want NEW-BYTES", live, err)
	}
	old, err := os.ReadFile(exe + ".old")
	if err != nil || string(old) != "OLD-BYTES" {
		t.Fatalf(".old = %q (%v), want OLD-BYTES", old, err)
	}

	// a second apply steps the previous version into .old again
	if err := applyUpdateFile(exe, []byte("NEWEST")); err != nil {
		t.Fatal(err)
	}
	live, _ = os.ReadFile(exe)
	if string(live) != "NEWEST" {
		t.Fatalf("live exe = %q, want NEWEST", live)
	}
	old, _ = os.ReadFile(exe + ".old")
	if string(old) != "NEW-BYTES" {
		t.Fatalf(".old = %q, want NEW-BYTES", old)
	}
	_ = os.Remove(exe)
	_ = os.Remove(exe + ".old")
}

// TestUpdateChecksum: the check carries the platform asset's expected hash
// from the release's checksums.txt, and the download verifies it.
func TestUpdateChecksum(t *testing.T) {
	old := updateAPIBase
	defer func() { updateAPIBase = old }()

	payload := []byte("new-exe-bytes")
	sum := sha256.Sum256(payload)
	hash := hex.EncodeToString(sum[:])

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/" + repoSlug + "/releases/latest":
			fmt.Fprintf(w, `{"tag_name":"v9.9.9","assets":[`+
				`{"name":"%s","size":%d,"browser_download_url":"%s/bin"},`+
				`{"name":"checksums.txt","size":99,"browser_download_url":"%s/sums"}]}`, platformAsset(), len(payload), srv.URL, srv.URL)
		case "/bin":
			w.Write(payload)
		case "/sums":
			fmt.Fprintf(w, "%s  %s\n%s  other-file", hash, platformAsset(), strings.Repeat("0", 64))
		}
	}))
	defer srv.Close()
	updateAPIBase = srv.URL

	info, err := fetchUpdate(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if info.sha256 != hash {
		t.Fatalf("sha256 = %q, want %q", info.sha256, hash)
	}

	// the honest download passes; a tampered one is rejected
	got, err := downloadUpdate(context.Background(), info)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "new-exe-bytes" {
		t.Fatalf("downloaded = %q", got)
	}
	bad := info
	bad.sha256 = strings.Repeat("0", 64)
	if _, err := downloadUpdate(context.Background(), bad); err == nil {
		t.Fatal("a checksum mismatch must abort the download")
	}
}

// TestFetchUpdateAtomFallback: when the API is rate-limited (403), the check
// falls back to the releases.atom feed — a newer tag surfaces with the release
// page, an older one stays up-to-date, and no phantom update is invented.
func TestFetchUpdateAtomFallback(t *testing.T) {
	feed := `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom" xmlns:media="http://search.yahoo.com/mrss/" xml:lang="en-US">
  <id>tag:github.com,2008:https://github.com/oyzy/api-tool/releases</id>
  <link rel="self" type="application/atom+xml" href="https://github.com/oyzy/api-tool/releases.atom"/>
  <title>Release notes from api-tool</title>
  <entry>
    <id>tag:github.com,2008:Repository/1/1</id>
    <updated>2026-11-28T12:00:00Z</updated>
    <link rel="alternate" type="text/html" href="https://github.com/oyzy/api-tool/releases/tag/v9.9.9"/>
    <title type="text">v9.9.9：x</title>
  </entry>
  <entry>
    <id>tag:github.com,2008:Repository/1/0</id>
    <updated>2026-11-27T12:00:00Z</updated>
    <link rel="alternate" type="text/html" href="https://github.com/oyzy/api-tool/releases/tag/v0.1.17"/>
    <title type="text">v0.1.17：y</title>
  </entry>
</feed>`

	// the API is rate-limited; the atom feed carries a newer tag
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/releases/latest"):
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"message":"API rate limit exceeded"}`)
		case strings.HasSuffix(r.URL.Path, "/releases.atom"):
			fmt.Fprint(w, feed)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	old := updateAPIBase
	updateAPIBase = srv.URL
	defer func() { updateAPIBase = old }()

	info, err := fetchUpdate(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !info.available || info.version != "v9.9.9" || info.assetURL != "" {
		t.Fatalf("atom fallback info = %+v, want v9.9.9 without assets", info)
	}
	if info.url != "https://github.com/"+repoSlug+"/releases/tag/v9.9.9" {
		t.Fatalf("atom url = %q", info.url)
	}

	// an atom feed whose newest tag is the running version: up to date, no
	// phantom update
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"message":"API rate limit exceeded"}`)
	}))
	defer srv2.Close()
	updateAPIBase = srv2.URL
	older := strings.Replace(feed, "v9.9.9", appVersion, 1)
	srvAtom := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/releases.atom") {
			fmt.Fprint(w, older)
			return
		}
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"message":"API rate limit exceeded"}`)
	}))
	defer srvAtom.Close()
	updateAPIBase = srvAtom.URL
	info, err = fetchUpdate(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if info.available || !info.upToDate {
		t.Fatalf("older atom tag = %+v, want up to date", info)
	}
}

// TestNewestAtomTag: the first /releases/tag/ link wins, garbage errors.
func TestNewestAtomTag(t *testing.T) {
	feed := []byte(`<feed><entry><link rel="alternate" href="https://github.com/oyzy/api-tool/releases/tag/v1.2.3"/><link href="https://github.com/oyzy/api-tool"/></entry></feed>`)
	tag, err := newestAtomTag(feed)
	if err != nil || tag != "v1.2.3" {
		t.Fatalf("tag = %q err = %v", tag, err)
	}
	if _, err := newestAtomTag([]byte(`<feed><entry><link href="https://github.com"/></entry></feed>`)); err == nil {
		t.Fatal("a feed without release tags must error")
	}
}
