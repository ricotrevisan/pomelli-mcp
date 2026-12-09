package driver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultCDPURL = "http://localhost:9222"
	PomelliHost   = "labs.google.com"
	AppURL        = "https://labs.google.com/pomelli"
)

// Reject leading zeros (e.g. /u/01/pomelli) while allowing /u/0/ and /u/1/, /u/10/, etc.
var pomelliPathRe = regexp.MustCompile(`^(?:/u/(0|[1-9][0-9]*))?/pomelli(?:/(.*))?$`)

// ParsedPomelliURL holds the validated components of a Google Labs Pomelli URL.
type ParsedPomelliURL struct {
	Account         int
	ExplicitAccount bool
	SubPath         string
	IsAbout         bool
	IsOnboarding    bool
}

// PomelliURL builds a Pomelli URL for the given Google account index.
// Account 0 uses https://labs.google.com/pomelli[/subPath]; account N > 0 uses
// https://labs.google.com/u/N/pomelli[/subPath].
func PomelliURL(account int, subPath string) string {
	base := AppURL
	if account > 0 {
		base = fmt.Sprintf("https://%s/u/%d/pomelli", PomelliHost, account)
	}
	trimmed := strings.TrimLeft(strings.TrimSpace(subPath), "/")
	if trimmed == "" {
		return base
	}
	return base + "/" + trimmed
}

// DefaultAccountFromEnv reads POMELLI_ACCOUNT (non-negative integer, default 0).
// Logs a warning to stderr and falls back to 0 if set to an invalid or negative value.
func DefaultAccountFromEnv() int {
	v := strings.TrimSpace(os.Getenv("POMELLI_ACCOUNT"))
	if v == "" {
		return 0
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		fmt.Fprintf(os.Stderr, "pomelli-mcp warning: ignoring invalid POMELLI_ACCOUNT=%q (must be a non-negative integer; defaulting to 0)\n", v)
		return 0
	}
	return n
}

func hasUnsafePathComponents(u *url.URL) bool {
	if strings.Contains(u.Path, "\\") || strings.Contains(u.RawPath, "\\") {
		return true
	}
	if u.RawPath != "" {
		rp := strings.ToLower(u.RawPath)
		if strings.Contains(rp, "%2f") || strings.Contains(rp, "%5c") {
			return true
		}
	}
	for _, seg := range strings.Split(u.Path, "/") {
		if seg == "." || seg == ".." {
			return true
		}
	}
	return false
}

var canonicalAccountRe = regexp.MustCompile(`^(0|[1-9][0-9]*)$`)

func validateAuthUserQuery(u *url.URL, pathAccount int) bool {
	if u.RawQuery == "" {
		return true
	}
	for k, vals := range u.Query() {
		if !strings.EqualFold(k, "authuser") {
			continue
		}
		for _, v := range vals {
			if !canonicalAccountRe.MatchString(v) {
				return false
			}
			n, err := strconv.Atoi(v)
			if err != nil || n != pathAccount {
				return false
			}
		}
	}
	return true
}

// ParsePomelliURL validates and parses a strict https://labs.google.com/pomelli* or
// https://labs.google.com/u/<digits>/pomelli* URL.
// Any authuser query parameter must be a canonical non-negative integer matching the path account.
func ParsePomelliURL(rawURL string) (ParsedPomelliURL, bool) {
	if rawURL == "" {
		return ParsedPomelliURL{}, false
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Opaque != "" || u.User != nil {
		return ParsedPomelliURL{}, false
	}
	if strings.ToLower(u.Scheme) != "https" {
		return ParsedPomelliURL{}, false
	}
	if strings.ToLower(u.Host) != PomelliHost {
		return ParsedPomelliURL{}, false
	}
	if hasUnsafePathComponents(u) {
		return ParsedPomelliURL{}, false
	}
	idx := pomelliPathRe.FindStringSubmatchIndex(u.Path)
	if idx == nil {
		return ParsedPomelliURL{}, false
	}

	var parsed ParsedPomelliURL
	if idx[2] != -1 {
		acct, err := strconv.Atoi(u.Path[idx[2]:idx[3]])
		if err != nil || acct < 0 {
			return ParsedPomelliURL{}, false
		}
		parsed.Account = acct
		parsed.ExplicitAccount = true
	}

	if !validateAuthUserQuery(u, parsed.Account) {
		return ParsedPomelliURL{}, false
	}

	if idx[4] != -1 {
		parsed.SubPath = "/" + u.Path[idx[4]:idx[5]]
	} else {
		parsed.SubPath = ""
	}

	trimmedSub := strings.TrimRight(parsed.SubPath, "/")
	parsed.IsAbout = trimmedSub == "/about"
	parsed.IsOnboarding = trimmedSub == "/onboarding" || strings.HasPrefix(trimmedSub, "/onboarding/")
	return parsed, true
}

// IsPomelliURL reports whether rawURL points to Google Labs Pomelli on https://labs.google.com.
func IsPomelliURL(rawURL string) bool {
	_, ok := ParsePomelliURL(rawURL)
	return ok
}

// IsPomelliAboutURL reports whether rawURL is the logged-out /pomelli/about (or /u/N/pomelli/about) landing page.
func IsPomelliAboutURL(rawURL string) bool {
	parsed, ok := ParsePomelliURL(rawURL)
	return ok && parsed.IsAbout
}

// ExtractCampaignIDFromURL returns the campaign ID segment from a Pomelli campaign URL
// such as https://labs.google.com/u/0/pomelli/campaigns/<campaignId>[/<creativeId>], or "".
func ExtractCampaignIDFromURL(rawURL string) string {
	parsed, ok := ParsePomelliURL(rawURL)
	if !ok {
		return ""
	}
	sub := strings.Trim(parsed.SubPath, "/")
	parts := strings.Split(sub, "/")
	if len(parts) >= 2 && strings.EqualFold(parts[0], "campaigns") {
		id := strings.TrimSpace(parts[1])
		if id != "" && !strings.EqualFold(id, "new") {
			return id
		}
	}
	return ""
}

// AllowAnyURLFromEnv reports whether POMELLI_ALLOW_ANY_URL is explicitly enabled.
func AllowAnyURLFromEnv() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("POMELLI_ALLOW_ANY_URL")))
	return v == "1" || v == "true" || v == "yes"
}

// ValidatePomelliURL ensures rawURL stays on https://labs.google.com/pomelli* or
// https://labs.google.com/u/<digits>/pomelli* unless allowAny is true (in which case
// only http/https schemes are permitted), returning the canonical serialized URL.
func ValidatePomelliURL(rawURL string, allowAny bool) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil || rawURL == "" {
		return "", fmt.Errorf("invalid URL %q", rawURL)
	}
	if allowAny {
		scheme := strings.ToLower(u.Scheme)
		if (scheme != "http" && scheme != "https") || u.Host == "" {
			return "", fmt.Errorf("unsupported URL scheme %q", u.Scheme)
		}
		u.Scheme = scheme
		return u.String(), nil
	}
	if !IsPomelliURL(rawURL) {
		return "", fmt.Errorf(
			"refusing to navigate outside https://labs.google.com/pomelli or https://labs.google.com/u/<N>/pomelli: %q (set POMELLI_ALLOW_ANY_URL=1 to override)",
			rawURL,
		)
	}
	u.Scheme = "https"
	u.Host = PomelliHost
	return u.String(), nil
}

// RewritePomelliURLForAccount rewrites a validated Pomelli URL to target the requested account index
// while preserving subpath, query string, and fragment.
func RewritePomelliURLForAccount(rawURL string, account int) (string, error) {
	if account < 0 {
		return "", fmt.Errorf("invalid account index %d: must be >= 0", account)
	}
	parsed, ok := ParsePomelliURL(rawURL)
	if !ok {
		return "", fmt.Errorf("not a Pomelli URL: %q", rawURL)
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	base, err := url.Parse(PomelliURL(account, ""))
	if err != nil {
		return "", err
	}
	u.Scheme = base.Scheme
	u.Host = base.Host
	u.Path = base.Path + parsed.SubPath
	u.RawPath = ""
	// Strip any authuser parameter so the rewritten URL never carries conflicting account signals.
	if u.RawQuery != "" {
		q := u.Query()
		for k := range q {
			if strings.EqualFold(k, "authuser") {
				q.Del(k)
			}
		}
		u.RawQuery = q.Encode()
	}
	return u.String(), nil
}

// SelectTabForAccount chooses the best Chrome tab index from urls for the requested Google account.
//   - /pomelli* and /u/0/pomelli* both map to account 0.
//   - /u/N/pomelli* maps to account N.
//   - Prefers a non-about Pomelli tab already on the requested account.
//   - Falls back to an about Pomelli tab on the requested account.
//   - Never selects a tab belonging to a different account.
//   - Returns -1 if no tab matches the requested account.
func SelectTabForAccount(urls []string, account int) int {
	aboutIdx := -1
	for i, rawURL := range urls {
		parsed, ok := ParsePomelliURL(rawURL)
		if !ok || parsed.Account != account {
			continue
		}
		if parsed.IsAbout {
			if aboutIdx == -1 {
				aboutIdx = i
			}
			continue
		}
		return i
	}
	return aboutIdx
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
