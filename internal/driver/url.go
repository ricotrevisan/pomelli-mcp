package driver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	DefaultCDPURL = "http://localhost:9222"
	AppURL        = "https://labs.google.com/pomelli"
)

var allowedHosts = map[string]bool{
	"labs.google.com": true,
	"labs.google":     true,
}

// IsPomelliURL reports whether rawURL points to Google Labs Pomelli.
func IsPomelliURL(rawURL string) bool {
	if rawURL == "" {
		return false
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if !allowedHosts[host] {
		return false
	}
	return u.Path == "/pomelli" || strings.HasPrefix(u.Path, "/pomelli/")
}

// IsPomelliAboutURL reports whether rawURL is the logged-out /pomelli/about landing page.
func IsPomelliAboutURL(rawURL string) bool {
	if !IsPomelliURL(rawURL) {
		return false
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	return strings.TrimRight(u.Path, "/") == "/pomelli/about"
}

// AllowAnyURLFromEnv reports whether POMELLI_ALLOW_ANY_URL is explicitly enabled.
func AllowAnyURLFromEnv() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("POMELLI_ALLOW_ANY_URL")))
	return v == "1" || v == "true" || v == "yes"
}

// ValidatePomelliURL ensures rawURL stays on https://labs.google(.com)/pomelli*
// unless allowAny is true (in which case only http/https schemes are permitted).
func ValidatePomelliURL(rawURL string, allowAny bool) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil || rawURL == "" {
		return "", fmt.Errorf("invalid URL %q", rawURL)
	}
	if allowAny {
		if u.Scheme != "http" && u.Scheme != "https" {
			return "", fmt.Errorf("unsupported URL scheme %q", u.Scheme)
		}
		return rawURL, nil
	}
	if u.Scheme != "https" || !IsPomelliURL(rawURL) {
		return "", fmt.Errorf(
			"refusing to navigate outside https://labs.google.com/pomelli: %q (set POMELLI_ALLOW_ANY_URL=1 to override)",
			rawURL,
		)
	}
	return rawURL, nil
}

// ResolveCDPWSURL converts an HTTP CDP base URL (e.g. http://localhost:9222)
// into a WebSocket debugger URL via /json/version. If cdpURL is already ws:// or wss://,
// it is returned as-is.
func ResolveCDPWSURL(ctx context.Context, cdpURL string) (string, error) {
	cdpURL = strings.TrimSpace(cdpURL)
	if cdpURL == "" {
		cdpURL = DefaultCDPURL
	}
	if strings.HasPrefix(cdpURL, "ws://") || strings.HasPrefix(cdpURL, "wss://") {
		return cdpURL, nil
	}
	endpoint := strings.TrimRight(cdpURL, "/") + "/json/version"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", fmt.Errorf("build CDP version request: %w", err)
	}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("cannot reach Chrome CDP at %s (is Chrome/Brave running with --remote-debugging-port=9222?): %w", endpoint, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("CDP %s returned HTTP %d", endpoint, resp.StatusCode)
	}
	var payload struct {
		WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return "", fmt.Errorf("decode CDP /json/version: %w", err)
	}
	if payload.WebSocketDebuggerURL == "" {
		return "", fmt.Errorf("CDP /json/version returned empty webSocketDebuggerUrl")
	}
	return rewriteRemoteWSURL(cdpURL, payload.WebSocketDebuggerURL), nil
}

// rewriteRemoteWSURL rewrites a loopback webSocketDebuggerUrl returned by Chrome
// (e.g. ws://127.0.0.1:9222/...) to target the remote cdpURL host/scheme when
// connecting over Tailscale or a reverse proxy.
func rewriteRemoteWSURL(cdpURL, wsURL string) string {
	base, err1 := url.Parse(cdpURL)
	ws, err2 := url.Parse(wsURL)
	if err1 != nil || err2 != nil || base.Host == "" {
		return wsURL
	}
	baseHost := strings.ToLower(base.Hostname())
	wsHost := strings.ToLower(ws.Hostname())
	isBaseLoopback := baseHost == "localhost" || baseHost == "127.0.0.1" || baseHost == "::1"
	isWSLoopback := wsHost == "localhost" || wsHost == "127.0.0.1" || wsHost == "::1"
	if !isBaseLoopback && isWSLoopback {
		if base.Scheme == "https" {
			ws.Scheme = "wss"
		} else {
			ws.Scheme = "ws"
		}
		ws.Host = base.Host
		return ws.String()
	}
	return wsURL
}
