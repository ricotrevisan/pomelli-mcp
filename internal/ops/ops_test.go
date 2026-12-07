package ops

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ricotrevisan/pomelli-mcp/internal/driver"
)

func makeTestTarGz(t *testing.T, binContent []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{
		Name:     "pomelli-mcp",
		Mode:     0o755,
		Size:     int64(len(binContent)),
		Typeflag: tar.TypeReg,
	}); err != nil {
		t.Fatalf("tar header: %v", err)
	}
	if _, err := tw.Write(binContent); err != nil {
		t.Fatalf("tar write: %v", err)
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar close: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

func TestDoctorHealthyCDPAndHarnesses(t *testing.T) {
	cdpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/json/version" {
			_, _ = w.Write([]byte(`{"Browser":"Chrome/158.0","webSocketDebuggerUrl":"ws://127.0.0.1:9222/devtools/browser/abc"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer cdpSrv.Close()

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"tag_name":"v0.4.1-go"}`))
	}))
	defer apiSrv.Close()

	home := t.TempDir()
	fakeBin := filepath.Join(home, "bin", "pomelli-mcp")
	if err := os.MkdirAll(filepath.Dir(fakeBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Write mock OpenClaw & Hermes configs with dummy secrets to ensure none leak
	ocDir := filepath.Join(home, ".openclaw")
	_ = os.MkdirAll(ocDir, 0o755)
	_ = os.WriteFile(filepath.Join(ocDir, "openclaw.json"), []byte(fmt.Sprintf(`{
		"secrets": {"api_key": "SUPER_SECRET_DO_NOT_LEAK"},
		"mcp": {"servers": {"pomelli": {"command": %q, "env": {"POMELLI_CDP_URL": "http://127.0.0.1:18800"}}}}
	}`, fakeBin)), 0o600)

	hermesDir := filepath.Join(home, ".hermes")
	_ = os.MkdirAll(hermesDir, 0o755)
	_ = os.WriteFile(filepath.Join(hermesDir, "config.yaml"), []byte(fmt.Sprintf(`
mcp_servers:
  pomelli:
    command: %s
    env:
      POMELLI_CDP_URL: http://100.124.111.25:9222
`, fakeBin)), 0o600)

	rep := RunDoctor(context.Background(), nil, DoctorOptions{
		Version:     "0.4.0-go",
		Config:      driver.Config{CDPURL: cdpSrv.URL, DebugDir: "/tmp/pomelli-debug"},
		CheckUpdate: true,
		SkipSession: true,
		HomeDir:     home,
		APIBaseURL:  apiSrv.URL,
	})

	if !rep.OK || !rep.CDP.Reachable || rep.CDP.Browser != "Chrome/158.0" {
		t.Fatalf("expected healthy doctor report, got %+v", rep)
	}
	if rep.Release == nil || !rep.Release.UpdateAvailable || rep.Release.LatestTag != "v0.4.1-go" {
		t.Fatalf("expected update available v0.4.1-go, got %+v", rep.Release)
	}

	byName := map[string]HarnessCheck{}
	for _, h := range rep.Harnesses {
		byName[h.Name] = h
	}
	if !byName["openclaw"].Configured || !byName["openclaw"].BinaryExists || byName["openclaw"].CDPURL != "http://127.0.0.1:18800" {
		t.Fatalf("unexpected openclaw harness check: %+v", byName["openclaw"])
	}
	if !byName["hermes"].Configured || !byName["hermes"].BinaryExists || byName["hermes"].CDPURL != "http://100.124.111.25:9222" {
		t.Fatalf("unexpected hermes harness check: %+v", byName["hermes"])
	}
}

func TestIsNewerVersion(t *testing.T) {
	if !isNewerVersion("v0.4.1-go", "0.4.0-go") {
		t.Errorf("expected v0.4.1-go > 0.4.0-go")
	}
	if isNewerVersion("v0.3.1-go", "0.4.0-go") {
		t.Errorf("expected v0.3.1-go NOT newer than 0.4.0-go")
	}
	if isNewerVersion("v0.4.0-go", "0.4.0-go") {
		t.Errorf("expected identical versions not newer")
	}
}

func TestDoctorPort18800RecoveryHint(t *testing.T) {
	hint := cdpRecoveryHint("http://127.0.0.1:18800")
	if !strings.Contains(hint, "openclaw browser start") {
		t.Fatalf("expected openclaw browser start hint, got %q", hint)
	}
}

func TestSelfUpdateSuccessAndBackup(t *testing.T) {
	newBin := []byte("NEW_BINARY_V040")
	tarball := makeTestTarGz(t, newBin)
	sum := sha256.Sum256(tarball)
	hashHex := hex.EncodeToString(sum[:])
	asset := "pomelli-mcp_v0.4.0-go_linux_amd64.tar.gz"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/ricotrevisan/pomelli-mcp/releases/latest":
			_, _ = w.Write([]byte(`{"tag_name":"v0.4.0-go"}`))
		case "/dl/checksums.txt":
			_, _ = fmt.Fprintf(w, "%s  %s\n", hashHex, asset)
		case "/dl/" + asset:
			_, _ = w.Write(tarball)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	execPath := filepath.Join(dir, "pomelli-mcp")
	if err := os.WriteFile(execPath, []byte("OLD_BINARY_V031"), 0o755); err != nil {
		t.Fatal(err)
	}

	res, err := SelfUpdate(context.Background(), UpdateOptions{
		CurrentVersion:  "0.3.1-go",
		ExecPath:        execPath,
		OS:              "linux",
		Arch:            "amd64",
		APIBaseURL:      srv.URL,
		DownloadBaseURL: srv.URL + "/dl",
		VerifyFn:        func(context.Context, string) error { return nil },
	})
	if err != nil {
		t.Fatalf("SelfUpdate failed: %v", err)
	}
	if !res.Updated || res.TargetVersion != "v0.4.0-go" || res.SHA256 != hashHex {
		t.Fatalf("unexpected UpdateResult: %+v", res)
	}
	got, _ := os.ReadFile(execPath)
	if string(got) != "NEW_BINARY_V040" {
		t.Fatalf("expected updated binary contents, got %q", string(got))
	}
	bak, _ := os.ReadFile(res.BackupPath)
	if string(bak) != "OLD_BINARY_V031" {
		t.Fatalf("expected backup binary contents, got %q", string(bak))
	}
}

func TestSelfUpdateRejectsBadChecksum(t *testing.T) {
	tarball := makeTestTarGz(t, []byte("TAMPERED"))
	asset := "pomelli-mcp_v0.4.0-go_linux_amd64.tar.gz"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/dl/checksums.txt":
			_, _ = fmt.Fprintf(w, "0000000000000000000000000000000000000000000000000000000000000000  %s\n", asset)
		case "/dl/" + asset:
			_, _ = w.Write(tarball)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	execPath := filepath.Join(dir, "pomelli-mcp")
	if err := os.WriteFile(execPath, []byte("ORIGINAL"), 0o755); err != nil {
		t.Fatal(err)
	}

	_, err := SelfUpdate(context.Background(), UpdateOptions{
		CurrentVersion:  "0.3.1-go",
		TargetVersion:   "v0.4.0-go",
		ExecPath:        execPath,
		OS:              "linux",
		Arch:            "amd64",
		DownloadBaseURL: srv.URL + "/dl",
		VerifyFn:        func(context.Context, string) error { return nil },
	})
	if err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Fatalf("expected SHA-256 mismatch error, got %v", err)
	}
	got, _ := os.ReadFile(execPath)
	if string(got) != "ORIGINAL" {
		t.Fatalf("original binary should be untouched after checksum mismatch, got %q", string(got))
	}
}
