package ops

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/ricotrevisan/pomelli-mcp/internal/driver"
	"github.com/ricotrevisan/pomelli-mcp/internal/mcpserver"
	"github.com/ricotrevisan/pomelli-mcp/internal/sage"
)

const DefaultRepo = "ricotrevisan/pomelli-mcp"

// DoctorOptions configures the read-only health diagnostic check.
type DoctorOptions struct {
	Version     string
	Repo        string
	Config      driver.Config
	CheckUpdate bool
	SkipSession bool
	Deep        bool // run zero-quota passive RPC capture + sage decoder shape canary
	HomeDir     string
	APIBaseURL  string
	HTTPClient  *http.Client
}

// ConfigSnapshot holds non-secret runtime settings.
type ConfigSnapshot struct {
	CDPURL      string `json:"cdp_url"`
	Account     int    `json:"account"`
	DebugDir    string `json:"debug_dir"`
	AllowAnyURL bool   `json:"allow_any_url"`
	UnsafeJS    bool   `json:"unsafe_js"`
}

// ReleaseCheck reports latest GitHub release status.
type ReleaseCheck struct {
	LatestTag       string `json:"latest_tag,omitempty"`
	UpdateAvailable bool   `json:"update_available"`
	Error           string `json:"error,omitempty"`
}

// CDPCheck reports direct Chrome DevTools Protocol endpoint reachability.
type CDPCheck struct {
	Reachable bool   `json:"reachable"`
	Browser   string `json:"browser,omitempty"`
	WSURL     string `json:"ws_url,omitempty"`
	Error     string `json:"error,omitempty"`
}

// HarnessCheck reports whether a local agent harness has pomelli wired.
// Never includes tokens, cookies, or unrelated config values.
type HarnessCheck struct {
	Name         string `json:"name"`
	ConfigPath   string `json:"config_path"`
	Present      bool   `json:"present"`
	Configured   bool   `json:"configured"`
	Command      string `json:"command,omitempty"`
	CDPURL       string `json:"cdp_url,omitempty"`
	BinaryExists bool   `json:"binary_exists,omitempty"`
}

// DoctorReport is the structured diagnostic output of `pomelli-mcp doctor`.
type DoctorReport struct {
	OK           bool                 `json:"ok"`
	Version      string               `json:"version"`
	OS           string               `json:"os"`
	Arch         string               `json:"arch"`
	Executable   string               `json:"executable,omitempty"`
	Config       ConfigSnapshot       `json:"config"`
	Release      *ReleaseCheck        `json:"release,omitempty"`
	CDP          CDPCheck             `json:"cdp"`
	Session      *driver.StatusResult `json:"session,omitempty"`
	SessionError string               `json:"session_error,omitempty"`
	Canary       *sage.CanaryReport   `json:"canary,omitempty"`
	CanaryError  string               `json:"canary_error,omitempty"`
	Harnesses    []HarnessCheck       `json:"harnesses"`
	Hints        []string             `json:"hints"`
}

// RunDoctor executes a read-only end-to-end diagnostic check.
func RunDoctor(ctx context.Context, drv *driver.Client, opts DoctorOptions) DoctorReport {
	repo := opts.Repo
	if repo == "" {
		repo = DefaultRepo
	}
	home := opts.HomeDir
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	execPath, _ := os.Executable()

	rep := DoctorReport{
		Version:    opts.Version,
		OS:         runtime.GOOS,
		Arch:       runtime.GOARCH,
		Executable: execPath,
		Config: ConfigSnapshot{
			CDPURL:      opts.Config.CDPURL,
			Account:     opts.Config.Account,
			DebugDir:    opts.Config.DebugDir,
			AllowAnyURL: opts.Config.AllowAnyURL,
			UnsafeJS:    mcpserver.EnableUnsafeJSFromEnv(),
		},
		Hints: []string{},
	}

	if opts.CheckUpdate {
		rc := checkLatestRelease(ctx, client, opts.APIBaseURL, repo, opts.Version)
		rep.Release = &rc
		if rc.UpdateAvailable {
			rep.Hints = append(rep.Hints, fmt.Sprintf("Update available (%s -> %s): run `pomelli-mcp self-update`", opts.Version, rc.LatestTag))
		}
	}

	rep.CDP = probeCDP(ctx, client, opts.Config.CDPURL)
	if !rep.CDP.Reachable {
		rep.Hints = append(rep.Hints, cdpRecoveryHint(opts.Config.CDPURL))
	} else if !opts.SkipSession && drv != nil {
		sctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		st, err := drv.Status(sctx)
		cancel()
		if err != nil {
			rep.SessionError = err.Error()
		} else {
			rep.Session = &st
			if st.NeedsLogin {
				rep.Hints = append(rep.Hints, "Pomelli session is signed out — open the CDP browser window and sign into https://labs.google.com/pomelli")
			}
			if st.GeoBlocked {
				rep.Hints = append(rep.Hints, "Pomelli reported geo-blocked from this node's IP")
			}
			if opts.Deep && st.Ready && st.HasBusinessProfile {
				cctx, ccancel := context.WithTimeout(ctx, 30*time.Second)
				canary, cerr := drv.RunDeepCanary(cctx)
				ccancel()
				if cerr != nil {
					rep.CanaryError = cerr.Error()
					rep.Hints = append(rep.Hints, fmt.Sprintf("Deep RPC canary failed: %v", cerr))
				} else {
					rep.Canary = &canary
					if !canary.OK {
						rep.Hints = append(rep.Hints, fmt.Sprintf("Pomelli RPC/JSPB schema drift detected (%d warnings): inspect canary.warnings", len(canary.Warnings)))
					}
				}
			}
		}
	}

	rep.Harnesses = inspectHarnesses(home)
	for _, h := range rep.Harnesses {
		if h.Configured && h.Command != "" && !h.BinaryExists {
			rep.Hints = append(rep.Hints, fmt.Sprintf("Harness %s points to missing binary %s", h.Name, h.Command))
		}
	}

	deepOK := !opts.Deep || rep.Session == nil || !rep.Session.HasBusinessProfile || (rep.Canary != nil && rep.Canary.OK)
	rep.OK = rep.CDP.Reachable && (opts.SkipSession || (rep.Session != nil && rep.Session.Ready)) && deepOK
	return rep
}

func probeCDP(ctx context.Context, client *http.Client, cdpURL string) CDPCheck {
	cdpURL = strings.TrimSpace(cdpURL)
	if cdpURL == "" {
		cdpURL = driver.DefaultCDPURL
	}
	if strings.HasPrefix(cdpURL, "ws://") || strings.HasPrefix(cdpURL, "wss://") {
		return CDPCheck{Reachable: true, WSURL: cdpURL}
	}
	endpoint := strings.TrimRight(cdpURL, "/") + "/json/version"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return CDPCheck{Reachable: false, Error: err.Error()}
	}
	resp, err := client.Do(req)
	if err != nil {
		return CDPCheck{Reachable: false, Error: err.Error()}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return CDPCheck{Reachable: false, Error: fmt.Sprintf("HTTP %d from %s", resp.StatusCode, endpoint)}
	}
	var payload struct {
		Browser string `json:"Browser"`
		WSURL   string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return CDPCheck{Reachable: false, Error: fmt.Sprintf("decode /json/version: %v", err)}
	}
	if payload.WSURL == "" {
		return CDPCheck{Reachable: false, Error: "empty webSocketDebuggerUrl"}
	}
	return CDPCheck{
		Reachable: true,
		Browser:   payload.Browser,
		WSURL:     payload.WSURL,
	}
}

func cdpRecoveryHint(cdpURL string) string {
	u, err := url.Parse(cdpURL)
	if err == nil && u.Port() == "18800" {
		return "OpenClaw managed Chrome on :18800 is not running — run `openclaw browser start`"
	}
	if err == nil && u.Hostname() != "" && u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1" {
		return fmt.Sprintf("Remote CDP endpoint %s is unreachable — verify the remote browser and Tailscale/TCP proxy are running", cdpURL)
	}
	return fmt.Sprintf("Chrome/Brave CDP is not listening at %s — start Chrome with --remote-debugging-port=9222 --user-data-dir=~/.pomelli-chrome-profile", cdpURL)
}

func checkLatestRelease(ctx context.Context, client *http.Client, apiBase, repo, currentVer string) ReleaseCheck {
	tag, err := fetchLatestReleaseTag(ctx, client, apiBase, repo)
	if err != nil {
		return ReleaseCheck{Error: err.Error()}
	}
	return ReleaseCheck{
		LatestTag:       tag,
		UpdateAvailable: isNewerVersion(tag, currentVer),
	}
}

func inspectHarnesses(home string) []HarnessCheck {
	if home == "" {
		return nil
	}
	checks := []HarnessCheck{
		inspectJSONHarness("openclaw", filepath.Join(home, ".openclaw", "openclaw.json"), true),
		inspectHermesHarness(filepath.Join(home, ".hermes", "config.yaml")),
		inspectJSONHarness("antigravity", filepath.Join(home, ".gemini", "config", "mcp_config.json"), false),
		inspectJSONHarness("pi", filepath.Join(home, ".pi", "agent", "mcp.json"), false),
		inspectJSONHarness("claude", filepath.Join(home, ".claude.json"), false),
	}
	return checks
}

func inspectJSONHarness(name, path string, openclawLayout bool) HarnessCheck {
	hc := HarnessCheck{Name: name, ConfigPath: path}
	raw, err := os.ReadFile(path)
	if err != nil {
		return hc
	}
	hc.Present = true
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return hc
	}
	var servers map[string]any
	if openclawLayout {
		if mcpObj, ok := doc["mcp"].(map[string]any); ok {
			servers, _ = mcpObj["servers"].(map[string]any)
		}
	} else {
		servers, _ = doc["mcpServers"].(map[string]any)
	}
	entry, ok := servers["pomelli"].(map[string]any)
	if !ok {
		return hc
	}
	hc.Configured = true
	if cmd, ok := entry["command"].(string); ok {
		hc.Command = cmd
		if st, err := os.Stat(cmd); err == nil && !st.IsDir() {
			hc.BinaryExists = true
		}
	}
	if envMap, ok := entry["env"].(map[string]any); ok {
		if cdp, ok := envMap["POMELLI_CDP_URL"].(string); ok {
			hc.CDPURL = cdp
		}
	}
	return hc
}

// inspectHermesHarness scans ~/.hermes/config.yaml strictly for mcp_servers.pomelli
// command/POMELLI_CDP_URL without printing or parsing unrelated secrets.
func inspectHermesHarness(path string) HarnessCheck {
	hc := HarnessCheck{Name: "hermes", ConfigPath: path}
	raw, err := os.ReadFile(path)
	if err != nil {
		return hc
	}
	hc.Present = true
	lines := strings.Split(string(raw), "\n")
	inMCP := false
	inPomelli := false
	pomelliIndent := -1
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if indent == 0 {
			inMCP = trimmed == "mcp_servers:"
			inPomelli = false
			continue
		}
		if !inMCP {
			continue
		}
		if !inPomelli {
			if trimmed == "pomelli:" {
				inPomelli = true
				pomelliIndent = indent
				hc.Configured = true
			}
			continue
		}
		if indent <= pomelliIndent {
			break
		}
		if strings.HasPrefix(trimmed, "command:") {
			val := strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "command:")), `"'`)
			hc.Command = val
			if st, err := os.Stat(val); err == nil && !st.IsDir() {
				hc.BinaryExists = true
			}
		} else if strings.HasPrefix(trimmed, "POMELLI_CDP_URL:") {
			val := strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "POMELLI_CDP_URL:")), `"'`)
			hc.CDPURL = val
		}
	}
	return hc
}
