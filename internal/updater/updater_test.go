package updater

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
		ok   bool
	}{
		{"v0.1.9", "v0.1.10", -1, true},
		{"v0.1.10", "v0.1.9", 1, true},
		{"v0.1.9", "0.1.9", 0, true},
		{"v1.0.0-rc.1", "v1.0.0", -1, true},
		{"v1.0.0-rc.2", "v1.0.0-rc.10", -1, true},
		{"v0.2.0+meta", "v0.2.0", 0, true},
		{"dev+abc123", "v0.1.9", 0, false},
	}
	for _, tc := range cases {
		got, ok := CompareVersions(tc.a, tc.b)
		if ok != tc.ok || got != tc.want {
			t.Errorf("CompareVersions(%q, %q) = (%d, %v), want (%d, %v)", tc.a, tc.b, got, ok, tc.want, tc.ok)
		}
	}
	if !IsDevVersion("dev") || !IsDevVersion("dev+d26b0ac.dirty") || !IsDevVersion("v0.0.0-20261201-abc") {
		t.Fatal("expected dev versions to be classified as dev")
	}
	if IsDevVersion("v0.1.9") {
		t.Fatal("v0.1.9 should not be classified as dev")
	}
}

func makeZipBytes(t *testing.T, files map[string][]byte) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()
	sum := sha256.Sum256(raw)
	return raw, "sha256:" + hex.EncodeToString(sum[:])
}

func TestCheckAndApplyEndToEnd(t *testing.T) {
	dir := t.TempDir()
	binName, rtName := expectedFilesForOS(runtime.GOOS)
	exePath := filepath.Join(dir, binName)
	rtPath := filepath.Join(dir, rtName)

	if err := os.WriteFile(exePath, []byte("old-binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rtPath, []byte("old-runtime"), 0o755); err != nil {
		t.Fatal(err)
	}

	tag := "v0.2.0"
	assetName := "harness-observer_" + tag + "_" + runtime.GOOS + "-" + runtime.GOARCH + ".zip"
	folder := strings.TrimSuffix(assetName, ".zip")
	zipData, digest := makeZipBytes(t, map[string][]byte{
		folder + "/" + binName: []byte("new-binary-v0.2.0"),
		folder + "/" + rtName:  []byte("new-runtime-1.5"),
		folder + "/README.txt": []byte("Harness Observer v0.2.0"),
	})

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/billyham07/harness-observer/releases/latest":
			_ = json.NewEncoder(w).Encode(githubRelease{
				TagName:     tag,
				Name:        tag,
				Body:        "### Changes\n- Added auto-updater",
				HTMLURL:     "https://github.com/billyham07/harness-observer/releases/tag/" + tag,
				PublishedAt: "2026-12-01T10:00:00Z",
				Assets: []githubAsset{{
					Name:               assetName,
					Size:               int64(len(zipData)),
					Digest:             digest,
					BrowserDownloadURL: srv.URL + "/download/" + assetName,
				}},
			})
		case "/download/" + assetName:
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(zipData)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	var restarted atomic.Bool
	mgr := NewManager(Options{
		APIBase:           srv.URL,
		CurrentVersion:    "v0.1.9",
		ExePath:           exePath,
		AllowInsecureHost: true,
		SkipSmokeTest:     true,
		RestartDelay:      10 * time.Millisecond,
		OnRestart:         func() { restarted.Store(true) },
	})

	st, err := mgr.Check(context.Background())
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if !st.UpdateAvailable || st.Latest == nil || st.Latest.TagName != tag || st.Latest.AssetName != assetName {
		t.Fatalf("unexpected check status: %+v", st)
	}

	st, err = mgr.Apply(context.Background(), false)
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	if st.State != StateRestarting || st.TargetVersion != tag {
		t.Fatalf("expected StateRestarting for %s, got %+v", tag, st)
	}

	gotBin, err := os.ReadFile(exePath)
	if err != nil || string(gotBin) != "new-binary-v0.2.0" {
		t.Fatalf("binary not updated: err=%v content=%q", err, string(gotBin))
	}
	gotRT, err := os.ReadFile(rtPath)
	if err != nil || string(gotRT) != "new-runtime-1.5" {
		t.Fatalf("runtime lib not updated: err=%v content=%q", err, string(gotRT))
	}
	gotReadme, err := os.ReadFile(filepath.Join(dir, "README.txt"))
	if err != nil || string(gotReadme) != "Harness Observer v0.2.0" {
		t.Fatalf("README not updated: err=%v content=%q", err, string(gotReadme))
	}

	// Wait briefly for OnRestart callback.
	deadline := time.After(2 * time.Second)
	for !restarted.Load() {
		select {
		case <-deadline:
			t.Fatal("OnRestart callback was not invoked")
		default:
			time.Sleep(5 * time.Millisecond)
		}
	}

	// On Windows, .old backups are cleaned up by cleanupOldFilesFor.
	cleanupOldFilesFor(exePath)
	if _, err := os.Stat(exePath + ".old"); !os.IsNotExist(err) {
		t.Fatalf("expected %s.old to be removed after cleanup", exePath)
	}
}

func TestApplyRejectsBadDigestAndZipSlip(t *testing.T) {
	dir := t.TempDir()
	binName, _ := expectedFilesForOS(runtime.GOOS)
	exePath := filepath.Join(dir, binName)
	if err := os.WriteFile(exePath, []byte("original-binary"), 0o755); err != nil {
		t.Fatal(err)
	}

	tag := "v0.2.0"
	assetName := "harness-observer_" + tag + "_" + runtime.GOOS + "-" + runtime.GOARCH + ".zip"
	zipData, _ := makeZipBytes(t, map[string][]byte{
		binName: []byte("tampered"),
	})

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/billyham07/harness-observer/releases/latest":
			_ = json.NewEncoder(w).Encode(githubRelease{
				TagName: tag,
				Assets: []githubAsset{{
					Name:               assetName,
					Size:               int64(len(zipData)),
					Digest:             "sha256:0000000000000000000000000000000000000000000000000000000000000000",
					BrowserDownloadURL: srv.URL + "/download/" + assetName,
				}},
			})
		case "/download/" + assetName:
			_, _ = w.Write(zipData)
		}
	}))
	defer srv.Close()

	mgr := NewManager(Options{
		APIBase:           srv.URL,
		CurrentVersion:    "v0.1.9",
		ExePath:           exePath,
		AllowInsecureHost: true,
		SkipSmokeTest:     true,
	})
	if _, err := mgr.Apply(context.Background(), false); err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Fatalf("expected sha256 mismatch error, got %v", err)
	}
	got, _ := os.ReadFile(exePath)
	if string(got) != "original-binary" {
		t.Fatalf("original binary must remain untouched on digest failure")
	}

	// Verify zip-slip entry is rejected.
	slipZip, _ := makeZipBytes(t, map[string][]byte{
		"../evil.txt": []byte("pwn"),
		binName:       []byte("x"),
	})
	slipPath := filepath.Join(dir, "slip.zip")
	if err := os.WriteFile(slipPath, slipZip, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.extractReleaseZip(slipPath, t.TempDir()); err == nil || !strings.Contains(err.Error(), "unsafe path") {
		t.Fatalf("expected unsafe path error for zip-slip, got %v", err)
	}
}

func TestValidateDownloadURLRejectsUntrustedHosts(t *testing.T) {
	mgr := NewManager(Options{CurrentVersion: "v0.1.9", ExePath: filepath.Join(t.TempDir(), "harness-observer")})
	if err := mgr.validateDownloadURL("https://github.com/billyham07/harness-observer/releases/download/v0.1.9/a.zip"); err != nil {
		t.Fatalf("expected github.com to be allowed: %v", err)
	}
	if err := mgr.validateDownloadURL("https://objects.githubusercontent.com/some-asset"); err != nil {
		t.Fatalf("expected githubusercontent.com to be allowed: %v", err)
	}
	if err := mgr.validateDownloadURL("http://github.com/insecure.zip"); err == nil {
		t.Fatal("expected http:// to be rejected")
	}
	if err := mgr.validateDownloadURL("https://evil.example.com/a.zip"); err == nil {
		t.Fatal("expected untrusted host to be rejected")
	}
}

func TestSmokeTestBinaryRealExecutable(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not in PATH")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "main.go")
	code := `package main
import "fmt"
func main() { fmt.Println("harness-observer v0.2.5\ngo1.25") }
`
	if err := os.WriteFile(src, []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}
	binName, _ := expectedFilesForOS(runtime.GOOS)
	binPath := filepath.Join(dir, binName)
	cmd := exec.Command("go", "build", "-o", binPath, src)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build helper failed: %v (%s)", err, string(out))
	}

	mgr := NewManager(Options{CurrentVersion: "v0.1.9", ExePath: binPath})
	if err := mgr.smokeTestBinary(context.Background(), binPath, dir, "v0.2.5"); err != nil {
		t.Fatalf("expected smoke test to pass for matching tag: %v", err)
	}
	if err := mgr.smokeTestBinary(context.Background(), binPath, dir, "v0.9.9"); err == nil {
		t.Fatal("expected smoke test to fail for mismatched tag")
	}
}
