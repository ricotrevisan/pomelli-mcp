package driver

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/go-rod/rod/lib/input"
)

func TestIsPomelliURL(t *testing.T) {
	valid := []string{
		"https://labs.google.com/pomelli",
		"https://labs.google.com/pomelli/",
		"https://labs.google.com/pomelli/onboarding",
		"https://labs.google.com/pomelli/campaigns/abc123",
		"https://labs.google/pomelli/photoshoot",
	}
	for _, u := range valid {
		if !IsPomelliURL(u) {
			t.Errorf("expected IsPomelliURL(%q) = true", u)
		}
	}

	invalid := []string{
		"",
		"https://github.com/nicocuenkbermeo/pomelli-mcp",
		"https://labs.google.com/pomelli-evil",
		"https://mail.google.com/mail/u/0/",
		"file:///etc/passwd",
		"javascript:alert(1)",
	}
	for _, u := range invalid {
		if IsPomelliURL(u) {
			t.Errorf("expected IsPomelliURL(%q) = false", u)
		}
	}
}

func TestValidatePomelliURL(t *testing.T) {
	got, err := ValidatePomelliURL("https://labs.google.com/pomelli/campaigns/1", false)
	if err != nil || got != "https://labs.google.com/pomelli/campaigns/1" {
		t.Fatalf("unexpected result: %q, %v", got, err)
	}

	blocked := []string{
		"https://mail.google.com",
		"https://myaccount.google.com",
		"http://labs.google.com/pomelli",
		"file:///etc/passwd",
		"javascript:alert(1)",
	}
	for _, u := range blocked {
		if _, err := ValidatePomelliURL(u, false); err == nil {
			t.Errorf("expected ValidatePomelliURL(%q, false) to fail", u)
		}
	}

	if _, err := ValidatePomelliURL("https://example.com", true); err != nil {
		t.Errorf("expected allowAny=true to permit https://example.com, got %v", err)
	}
	if _, err := ValidatePomelliURL("file:///etc/passwd", true); err == nil {
		t.Errorf("expected allowAny=true to still reject file://")
	}
}

func TestEvaluateStatus(t *testing.T) {
	sAbout := EvaluateStatus("https://labs.google.com/pomelli/about/", "Pomelli", "Pomelli\nLet's get started")
	if !sAbout.NeedsLogin || sAbout.Ready {
		t.Errorf("expected /about/ to need login and not be ready: %+v", sAbout)
	}

	sLoginES := EvaluateStatus("https://accounts.google.com/v3/signin", "Acceder", "Iniciar sesión\nUsa tu cuenta de Google")
	if !sLoginES.NeedsLogin || sLoginES.Ready {
		t.Errorf("expected non-English accounts.google.com to need login: %+v", sLoginES)
	}

	sOther := EvaluateStatus("https://github.com/nicocuenkbermeo/pomelli-mcp", "GitHub", "README")
	if sOther.OnPomelli || sOther.Ready {
		t.Errorf("expected unrelated host not ready: %+v", sOther)
	}

	sGeo := EvaluateStatus("https://labs.google.com/pomelli/app", "Pomelli", "Sorry, Pomelli is not available in your country.")
	if !sGeo.GeoBlocked || sGeo.Ready {
		t.Errorf("expected geo-blocked not ready: %+v", sGeo)
	}

	sReady := EvaluateStatus("https://labs.google.com/pomelli/onboarding", "Pomelli", "Build your Business Profile\nFrom scratch")
	if !sReady.OnPomelli || sReady.NeedsLogin || sReady.GeoBlocked || !sReady.Ready {
		t.Errorf("expected authenticated /onboarding to be ready: %+v", sReady)
	}
}

func TestDecodeDataURLAndExt(t *testing.T) {
	b64 := base64.StdEncoding.EncodeToString([]byte("PNGDATA"))
	raw, mime, err := DecodeDataURL("data:image/png;base64," + b64)
	if err != nil {
		t.Fatalf("DecodeDataURL failed: %v", err)
	}
	if string(raw) != "PNGDATA" || mime != "image/png" {
		t.Fatalf("unexpected decoded data: %q, %q", string(raw), mime)
	}
	if ExtForContentType("image/webp; charset=utf-8") != ".webp" {
		t.Errorf("expected .webp")
	}
	if ExtForContentType("image/avif") != ".avif" {
		t.Errorf("expected .avif")
	}
}

func TestSaveImagesDeduplicatesAndReportsErrors(t *testing.T) {
	tmp := t.TempDir()
	urls := []string{
		"https://cdn.example.com/render?id=1",
		"https://cdn.example.com/render?id=2",
		"https://cdn.example.com/render?id=duplicate-bytes",
		"https://cdn.example.com/forbidden?id=3",
	}
	res, err := SaveImages(tmp, urls, func(src string) ([]byte, string, error) {
		switch {
		case strings.Contains(src, "id=1"):
			return []byte("WEBP_BYTES_1"), "image/webp", nil
		case strings.Contains(src, "id=2"):
			return []byte("AVIF_BYTES_2"), "image/avif", nil
		case strings.Contains(src, "duplicate-bytes"):
			return []byte("WEBP_BYTES_1"), "image/webp", nil
		default:
			return nil, "", errors.New("HTTP 403")
		}
	})
	if err != nil {
		t.Fatalf("SaveImages failed: %v", err)
	}
	if res.Count != 2 {
		t.Fatalf("expected 2 unique images saved, got %d (%+v)", res.Count, res)
	}
	if len(res.Errors) != 1 || !strings.Contains(res.Errors[0], "403") {
		t.Fatalf("expected 1 error containing 403, got %+v", res.Errors)
	}
	exts := []string{filepath.Ext(res.Files[0]), filepath.Ext(res.Files[1])}
	sort.Strings(exts)
	if exts[0] != ".avif" || exts[1] != ".webp" {
		t.Fatalf("unexpected extensions: %v", exts)
	}
}

func TestParseKeyChord(t *testing.T) {
	mods, key, err := ParseKeyChord("Meta+Shift+a")
	if err != nil {
		t.Fatalf("ParseKeyChord failed: %v", err)
	}
	if len(mods) != 2 || mods[0] != input.MetaLeft || mods[1] != input.ShiftLeft || key != input.Key('a') {
		t.Fatalf("unexpected chord: mods=%v key=%v", mods, key)
	}
	if _, _, err := ParseKeyChord("BadMod+a"); err == nil {
		t.Errorf("expected unknown modifier to error")
	}
}

func TestUploadViaRejectsMissingFileBeforeCDP(t *testing.T) {
	c := New(Config{CDPURL: "http://127.0.0.1:1"}) // unreachable CDP; validation must fail first
	_, err := c.UploadVia(context.Background(), "Upload", "/nonexistent/does-not-exist.png")
	if err == nil || !strings.Contains(err.Error(), "upload file not found") {
		t.Fatalf("expected upload file not found error before CDP attach, got: %v", err)
	}
}

func TestNormalizeAspectRatio(t *testing.T) {
	cases := map[string]string{
		"":             "",
		"story":        "Story (9:16)",
		"9:16":         "Story (9:16)",
		"SQUARE":       "Square (1:1)",
		"1:1":          "Square (1:1)",
		"feed":         "Feed (4:5)",
		"4:5":          "Feed (4:5)",
		"Square (1:1)": "Square (1:1)",
	}
	for in, want := range cases {
		got, err := NormalizeAspectRatio(in)
		if err != nil || got != want {
			t.Errorf("NormalizeAspectRatio(%q) = (%q, %v), want (%q, nil)", in, got, err, want)
		}
	}
	if _, err := NormalizeAspectRatio("16:9"); err == nil {
		t.Errorf("expected unsupported aspect ratio 16:9 to error")
	}
}

func TestIsPomelliAboutURL(t *testing.T) {
	if !IsPomelliAboutURL("https://labs.google.com/pomelli/about/") {
		t.Errorf("expected /pomelli/about/ to match")
	}
	if IsPomelliAboutURL("https://labs.google.com/pomelli/campaigns") {
		t.Errorf("expected /pomelli/campaigns not to match about")
	}
}

func TestResolveCDPWSURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/json/version" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"webSocketDebuggerUrl":"ws://127.0.0.1:9222/devtools/browser/test-id"}`))
	}))
	defer srv.Close()

	ws, err := ResolveCDPWSURL(context.Background(), srv.URL)
	if err != nil {
		t.Fatalf("ResolveCDPWSURL failed: %v", err)
	}
	if ws != "ws://127.0.0.1:9222/devtools/browser/test-id" {
		t.Fatalf("unexpected ws url: %q", ws)
	}

	rewritten := rewriteRemoteWSURL("http://office.tailedc0c1.ts.net:9222", "ws://127.0.0.1:9222/devtools/browser/abc")
	if rewritten != "ws://office.tailedc0c1.ts.net:9222/devtools/browser/abc" {
		t.Fatalf("expected remote ws rewrite, got %q", rewritten)
	}
	rewrittenTLS := rewriteRemoteWSURL("https://office.tailedc0c1.ts.net:9222", "ws://127.0.0.1:9222/devtools/browser/abc")
	if rewrittenTLS != "wss://office.tailedc0c1.ts.net:9222/devtools/browser/abc" {
		t.Fatalf("expected remote wss rewrite, got %q", rewrittenTLS)
	}
}
