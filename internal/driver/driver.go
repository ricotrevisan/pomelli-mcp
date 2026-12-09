package driver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/input"
	"github.com/go-rod/rod/lib/proto"
)

var emailInAriaRe = regexp.MustCompile(`[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}`)

// ExtractEmailFromAriaLabel extracts the first email address found in a Google account avatar aria-label.
func ExtractEmailFromAriaLabel(label string) string {
	return emailInAriaRe.FindString(label)
}

// ExtractEmailFromAriaLabels returns the first valid email found across candidate avatar aria-labels,
// skipping non-email labels (e.g. "Google" or social handles like "@brand").
func ExtractEmailFromAriaLabels(labels []string) string {
	for _, label := range labels {
		if email := ExtractEmailFromAriaLabel(label); email != "" {
			return email
		}
	}
	return ""
}

const (
	ProfileStateExists     = "exists"
	ProfileStateOnboarding = "onboarding"
	ProfileStateUnknown    = "unknown"
)

// PageSignals holds structural DOM markers sampled from the live page to classify
// Business Profile vs onboarding state without relying on arbitrary body copy.
type PageSignals struct {
	HasWorkspaceUI     bool `json:"has_workspace_ui"`
	HasOnboardingInput bool `json:"has_onboarding_input"`
	IsBusy             bool `json:"is_busy"`
}

// DefaultBusyPhrases are matched only against short visible status/progress UI elements,
// never against arbitrary body copy or marketing briefs.
var DefaultBusyPhrases = []string{
	"generating...",
	"creating...",
	"analyzing...",
	"loading...",
	"building...",
	"generating your",
	"creating your",
	"analyzing your",
	"building your",
	"may take a few minutes",
	"please wait",
}

// StatusResult describes the current Pomelli browser session state.
type StatusResult struct {
	Account            int    `json:"account"`
	AccountEmail       string `json:"account_email,omitempty"`
	URL                string `json:"url"`
	Title              string `json:"title"`
	OnPomelli          bool   `json:"on_pomelli"`
	NeedsLogin         bool   `json:"needs_login"`
	GeoBlocked         bool   `json:"geo_blocked"`
	Ready              bool   `json:"ready"`
	ProfileState       string `json:"profile_state"`
	HasBusinessProfile bool   `json:"has_business_profile"`
	InOnboarding       bool   `json:"in_onboarding"`
	Screenshot         string `json:"screenshot"`
}

// UIElement represents a visible interactive element or heading from Snapshot.
type UIElement struct {
	Kind string `json:"kind"`
	Tag  string `json:"tag"`
	Text string `json:"text"`
	Aria string `json:"aria"`
	PH   string `json:"ph"`
	X    int    `json:"x"`
	Y    int    `json:"y"`
	W    int    `json:"w"`
	H    int    `json:"h"`
}

// SnapshotResult is returned by Snapshot.
type SnapshotResult struct {
	URL        string      `json:"url"`
	Title      string      `json:"title"`
	Elements   []UIElement `json:"els"`
	Screenshot string      `json:"screenshot"`
}

// GotoResult is returned by Goto.
type GotoResult struct {
	URL        string `json:"url"`
	Screenshot string `json:"screenshot"`
}

// DefaultFailurePhrases match Pomelli error banners/toasts/dialogs only,
// never arbitrary marketing copy or creative headlines.
var DefaultFailurePhrases = []string{
	"failed to generate",
	"generation failed",
	"something went wrong",
	"high demand",
	"try again later",
	"unable to generate",
	"couldn't generate",
	"could not generate",
}

// ClickOptions controls disambiguation and safety guards for ClickTextWithOptions.
type ClickOptions struct {
	Index           int  // 0-based candidate index; < 0 requires unambiguous match
	AllowGlobalMenu bool // allow clicking top-bar account overflow / destructive items
}

// ClickCandidate describes one visible match returned when ClickText is ambiguous.
type ClickCandidate struct {
	Index int    `json:"index"`
	Tag   string `json:"tag"`
	Text  string `json:"text"`
	Aria  string `json:"aria,omitempty"`
	X     int    `json:"x"`
	Y     int    `json:"y"`
}

// ClickResult is returned by ClickText.
type ClickResult struct {
	Clicked    string `json:"clicked"`
	Matches    int    `json:"matches"`
	Index      int    `json:"index"`
	Via        string `json:"via"`
	Screenshot string `json:"screenshot"`
}

// UploadResult is returned by UploadVia.
type UploadResult struct {
	Uploaded   string `json:"uploaded"`
	Via        string `json:"via"`
	Screenshot string `json:"screenshot"`
}

// FillResult is returned by FillFirstInput.
type FillResult struct {
	Filled string `json:"filled"`
	Mode   string `json:"mode"`
}

// PressResult is returned by PressKey.
type PressResult struct {
	Pressed string `json:"pressed"`
}

// TypeResult is returned by TypeText.
type TypeResult struct {
	Typed string `json:"typed"`
}

// WaitResult is returned by WaitIdle.
type WaitResult struct {
	Idle              bool   `json:"idle"`
	CatalogGenerating bool   `json:"catalog_generating,omitempty"`
	Screenshot        string `json:"screenshot"`
}

// ReadPageResult is returned by ReadPage.
type ReadPageResult struct {
	URL  string `json:"url"`
	Body string `json:"body"`
}

// DNAResult is returned by ExtractDNA.
type DNAResult struct {
	Done       bool   `json:"done"`
	URL        string `json:"url"`
	Body       string `json:"body"`
	Screenshot string `json:"screenshot"`
}

// CampaignResult is returned by CreateCampaign.
type CampaignResult struct {
	OK                bool          `json:"ok"`
	Error             string        `json:"error,omitempty"`
	CampaignID        string        `json:"campaign_id,omitempty"`
	CampaignReached   bool          `json:"campaign_reached"`
	Idle              bool          `json:"idle"`
	CatalogGenerating bool          `json:"catalog_generating,omitempty"`
	FailedDetected    bool          `json:"failed_detected"`
	FailureMessage    string        `json:"failure_message,omitempty"`
	URL               string        `json:"url"`
	Body              string        `json:"body,omitempty"`
	Screenshot        string        `json:"screenshot,omitempty"`
	Status            *StatusResult `json:"status,omitempty"`
}

// ShotResult is returned by Shot.
type ShotResult struct {
	Screenshot string `json:"screenshot"`
}

// JSResult is returned by EvalJS.
type JSResult struct {
	Result any `json:"result"`
}

func isWorkspaceSubpath(subPath string) bool {
	trimmed := strings.TrimRight(strings.ToLower(subPath), "/")
	for _, prefix := range []string{
		"/campaigns",
		"/photoshoot",
		"/brand-book",
		"/business-dna",
		"/websites",
		"/overview",
		"/catalog",
		"/assets",
	} {
		if trimmed == prefix || strings.HasPrefix(trimmed, prefix+"/") {
			return true
		}
	}
	return false
}

func hasWorkspaceChromeCopy(bodyLC string) bool {
	if !strings.Contains(bodyLC, "campaigns") {
		return false
	}
	return strings.Contains(bodyLC, "photoshoot") ||
		strings.Contains(bodyLC, "brand book") ||
		strings.Contains(bodyLC, "generate brief")
}

// EvaluateStatus computes session readiness, active account index, and onboarding/profile state
// from URL, title, and visible body text (without live DOM signals).
func EvaluateStatus(pageURL, title, bodyText string) StatusResult {
	return EvaluateStatusWithSignals(pageURL, title, bodyText, PageSignals{})
}

// EvaluateStatusWithSignals computes session readiness and classifies ProfileState
// ("exists", "onboarding", or "unknown") using URL structure, structural DOM signals,
// and positive workspace chrome evidence — avoiding false positives from arbitrary body copy
// or loading spinners.
func EvaluateStatusWithSignals(pageURL, title, bodyText string, sig PageSignals) StatusResult {
	bodyLC := strings.ToLower(bodyText)
	parsedURL, _ := url.Parse(pageURL)
	var host string
	if parsedURL != nil {
		host = strings.ToLower(parsedURL.Hostname())
	}

	pomelliInfo, onPomelli := ParsePomelliURL(pageURL)
	isLoginHost := host == "accounts.google.com"
	isAboutPage := onPomelli && pomelliInfo.IsAbout
	workspaceRoute := onPomelli && isWorkspaceSubpath(pomelliInfo.SubPath)
	authenticatedEvidence := workspaceRoute || (onPomelli && pomelliInfo.IsOnboarding) || sig.HasWorkspaceUI || sig.HasOnboardingInput

	needsLogin := isLoginHost || isAboutPage ||
		(!authenticatedEvidence && (strings.Contains(bodyLC, "sign in") ||
			strings.Contains(bodyLC, "use your google account") ||
			strings.Contains(bodyLC, "let's get started")))

	geoBlocked := strings.Contains(bodyLC, "not available in your country") ||
		strings.Contains(bodyLC, "isn't available") ||
		strings.Contains(bodyLC, "not yet available")

	ready := onPomelli && !isAboutPage && !needsLogin && !geoBlocked

	profileState := ProfileStateUnknown
	if ready {
		switch {
		case pomelliInfo.IsOnboarding:
			profileState = ProfileStateOnboarding
		case sig.IsBusy && !workspaceRoute:
			profileState = ProfileStateUnknown
		case sig.HasOnboardingInput && !workspaceRoute && !sig.HasWorkspaceUI:
			profileState = ProfileStateOnboarding
		case workspaceRoute || sig.HasWorkspaceUI:
			profileState = ProfileStateExists
		case hasWorkspaceChromeCopy(bodyLC):
			profileState = ProfileStateExists
		default:
			profileState = ProfileStateUnknown
		}
	}

	return StatusResult{
		Account:            pomelliInfo.Account,
		URL:                pageURL,
		Title:              title,
		OnPomelli:          onPomelli,
		NeedsLogin:         needsLogin,
		GeoBlocked:         geoBlocked,
		Ready:              ready,
		ProfileState:       profileState,
		HasBusinessProfile: profileState == ProfileStateExists,
		InOnboarding:       profileState == ProfileStateOnboarding,
	}
}

// AssertStatusAccount verifies that a Pomelli page did not redirect onto a different account
// than requestedAccount.
func AssertStatusAccount(st StatusResult, requestedAccount int) error {
	if st.OnPomelli && st.Account != requestedAccount {
		return fmt.Errorf("requested account %d but page landed on account %d (%s); verify account %d is signed in", requestedAccount, st.Account, st.URL, requestedAccount)
	}
	return nil
}

func assertPageAccount(p *rod.Page, requestedAccount int) error {
	u, _, err := pageURLAndTitle(p)
	if err != nil {
		return err
	}
	if parsed, ok := ParsePomelliURL(u); ok && parsed.Account != requestedAccount {
		return fmt.Errorf("requested account %d but page landed on account %d (%s); verify account %d is signed in", requestedAccount, parsed.Account, u, requestedAccount)
	}
	return nil
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (c *Client) shotPage(p *rod.Page, tag string) (string, error) {
	if tag == "" {
		tag = "shot"
	}
	if err := os.MkdirAll(c.cfg.DebugDir, 0o755); err != nil {
		return "", fmt.Errorf("create debug dir: %w", err)
	}
	data, err := p.Screenshot(false, &proto.PageCaptureScreenshot{
		Format: proto.PageCaptureScreenshotFormatPng,
	})
	if err != nil {
		return "", fmt.Errorf("capture screenshot: %w", err)
	}
	outPath := filepath.Join(c.cfg.DebugDir, fmt.Sprintf("%s-%d.png", tag, time.Now().UnixMilli()))
	if err := os.WriteFile(outPath, data, 0o644); err != nil {
		return "", fmt.Errorf("write screenshot: %w", err)
	}
	return outPath, nil
}

func pageURLAndTitle(p *rod.Page) (string, string, error) {
	info, err := p.Info()
	if err != nil {
		return "", "", err
	}
	return info.URL, info.Title, nil
}

func pageBodyText(p *rod.Page) (string, error) {
	v, err := p.Eval(`() => (document.body && document.body.innerText) || ''`)
	if err != nil {
		return "", err
	}
	return v.Value.Str(), nil
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}

// Shot captures a screenshot of the current Pomelli tab.
func (c *Client) Shot(ctx context.Context, tag string) (ShotResult, error) {
	var res ShotResult
	err := c.withPage(ctx, func(p *rod.Page) error {
		path, err := c.shotPage(p, tag)
		if err != nil {
			return err
		}
		res.Screenshot = path
		return nil
	})
	return res, err
}

// Status reports whether the Pomelli session is logged in, geo-available, and ready,
// along with the active account index, signed-in email (if readable), and Business Profile / onboarding state.
func (c *Client) Status(ctx context.Context) (StatusResult, error) {
	account, err := c.resolveAccount(ctx)
	if err != nil {
		return StatusResult{}, err
	}
	var res StatusResult
	err = c.withAccountPage(ctx, account, func(p *rod.Page) error {
		waitForHydration(ctx, p, 5*time.Second)
		if err := sleepCtx(ctx, 800*time.Millisecond); err != nil {
			return err
		}
		return c.statusOnPage(p, account, &res)
	})
	return res, err
}

func pageAccountEmail(p *rod.Page) string {
	v, err := p.Eval(accountAvatarAriaJS)
	if err != nil {
		return ""
	}
	raw, err := json.Marshal(v.Value.Val())
	if err != nil {
		return ""
	}
	var labels []string
	if err := json.Unmarshal(raw, &labels); err != nil {
		return ""
	}
	return ExtractEmailFromAriaLabels(labels)
}

func pageSignals(p *rod.Page) PageSignals {
	var sig PageSignals
	if v, err := p.Eval(pageSignalsJS); err == nil {
		if raw, err := json.Marshal(v.Value.Val()); err == nil {
			_ = json.Unmarshal(raw, &sig)
		}
	}
	u, _, _ := pageURLAndTitle(p)
	includeSidebar := strings.Contains(strings.ToLower(u), "/catalog")
	if v, err := p.Eval(busyCheckJS, DefaultBusyPhrases, includeSidebar); err == nil {
		sig.IsBusy = v.Value.Bool()
	}
	return sig
}

func sidebarCatalogGenerating(p *rod.Page) bool {
	v, err := p.Eval(sidebarCatalogBusyJS)
	if err != nil {
		return false
	}
	return v.Value.Bool()
}

func detectFailureBannerOnPage(p *rod.Page) (bool, string) {
	v, err := p.Eval(detectFailureBannerJS, DefaultFailurePhrases)
	if err != nil {
		return false, ""
	}
	var out struct {
		Failed  bool   `json:"failed"`
		Message string `json:"message"`
	}
	raw, err := json.Marshal(v.Value.Val())
	if err != nil {
		return false, ""
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return false, ""
	}
	return out.Failed, out.Message
}

func (c *Client) statusOnPage(p *rod.Page, account int, res *StatusResult) error {
	pageURL, title, err := pageURLAndTitle(p)
	if err != nil {
		return err
	}
	body, err := pageBodyText(p)
	if err != nil {
		return err
	}
	sig := pageSignals(p)
	*res = EvaluateStatusWithSignals(pageURL, title, body, sig)
	if !res.OnPomelli {
		res.Account = account
	}
	res.AccountEmail = pageAccountEmail(p)
	shotPath, err := c.shotPage(p, "status")
	if err != nil {
		return err
	}
	res.Screenshot = shotPath
	return nil
}

// Snapshot dumps visible interactive UI elements, clickable cards, headings, and a screenshot.
func (c *Client) Snapshot(ctx context.Context) (SnapshotResult, error) {
	var res SnapshotResult
	err := c.withPage(ctx, func(p *rod.Page) error {
		v, err := p.Eval(snapshotJS)
		if err != nil {
			return fmt.Errorf("evaluate snapshot: %w", err)
		}
		raw, err := json.Marshal(v.Value.Val())
		if err != nil {
			return fmt.Errorf("marshal snapshot: %w", err)
		}
		if err := json.Unmarshal(raw, &res); err != nil {
			return fmt.Errorf("unmarshal snapshot: %w", err)
		}
		shotPath, err := c.shotPage(p, "snap")
		if err != nil {
			return err
		}
		res.Screenshot = shotPath
		return nil
	})
	return res, err
}

// ResolveGotoTarget determines the target Google account index and navigation URL for Goto.
//   - If rawURL has an explicit /u/N/ prefix, that account is targeted unless an explicit
//     per-call account conflicts with it (which returns an error).
//   - If rawURL is a /pomelli* URL without /u/N/ and the effective account is N > 0, the URL
//     is rewritten to /u/N/pomelli* so account N's tab never lands on account 0.
func ResolveGotoTarget(rawURL string, defaultAccount, explicitAccount int, hasExplicitAccount bool) (int, string, error) {
	if hasExplicitAccount && explicitAccount < 0 {
		return 0, "", fmt.Errorf("invalid account index %d: must be >= 0", explicitAccount)
	}
	if !hasExplicitAccount && defaultAccount < 0 {
		return 0, "", fmt.Errorf("invalid default account index %d: must be >= 0", defaultAccount)
	}
	effectiveAccount := defaultAccount
	if hasExplicitAccount {
		effectiveAccount = explicitAccount
	}

	parsed, isPomelli := ParsePomelliURL(rawURL)
	if !isPomelli {
		return effectiveAccount, rawURL, nil
	}
	if parsed.ExplicitAccount {
		if hasExplicitAccount && explicitAccount != parsed.Account {
			return 0, "", fmt.Errorf("account %d conflicts with URL account /u/%d/ in %q", explicitAccount, parsed.Account, rawURL)
		}
		return parsed.Account, rawURL, nil
	}
	if effectiveAccount == 0 {
		return 0, rawURL, nil
	}
	rewritten, err := RewritePomelliURLForAccount(rawURL, effectiveAccount)
	if err != nil {
		return 0, "", err
	}
	return effectiveAccount, rewritten, nil
}

// Goto navigates the Pomelli tab for the target account to rawURL after validating it against the Pomelli allowlist.
func (c *Client) Goto(ctx context.Context, rawURL string) (GotoResult, error) {
	safeURL, err := ValidatePomelliURL(rawURL, c.cfg.AllowAnyURL)
	if err != nil {
		return GotoResult{}, err
	}
	explicitAcct, hasExplicit := AccountFromContext(ctx)
	targetAccount, targetURL, err := ResolveGotoTarget(safeURL, c.cfg.Account, explicitAcct, hasExplicit)
	if err != nil {
		return GotoResult{}, err
	}

	var res GotoResult
	err = c.withAccountPage(ctx, targetAccount, func(p *rod.Page) error {
		if err := p.Navigate(targetURL); err != nil {
			return fmt.Errorf("navigate to %s: %w", targetURL, err)
		}
		_ = p.WaitLoad()
		waitForHydration(ctx, p, 5*time.Second)
		if err := sleepCtx(ctx, 800*time.Millisecond); err != nil {
			return err
		}
		if err := assertPageAccount(p, targetAccount); err != nil {
			return err
		}
		u, _, err := pageURLAndTitle(p)
		if err != nil {
			return err
		}
		shotPath, err := c.shotPage(p, "goto")
		if err != nil {
			return err
		}
		res = GotoResult{URL: u, Screenshot: shotPath}
		return nil
	})
	return res, err
}

func clickTextOnPage(ctx context.Context, p *rod.Page, text string) (ClickResult, error) {
	return clickTextOnPageWithOpts(ctx, p, text, ClickOptions{Index: -1})
}

func clickTextOnPageWithOpts(ctx context.Context, p *rod.Page, text string, opts ClickOptions) (ClickResult, error) {
	if strings.TrimSpace(text) == "" {
		return ClickResult{}, errors.New("click text must not be empty")
	}
	v, err := p.Eval(clickTextJS, text, opts.Index, opts.AllowGlobalMenu)
	if err != nil {
		return ClickResult{}, fmt.Errorf("click %q: %w", text, err)
	}
	var outcome struct {
		Clicked    bool             `json:"clicked"`
		Matches    int              `json:"matches"`
		Index      int              `json:"index"`
		Via        string           `json:"via"`
		Blocked    string           `json:"blocked"`
		Ambiguous  bool             `json:"ambiguous"`
		OutOfRange bool             `json:"out_of_range"`
		Candidates []ClickCandidate `json:"candidates"`
	}
	raw, err := json.Marshal(v.Value.Val())
	if err != nil {
		return ClickResult{}, err
	}
	if err := json.Unmarshal(raw, &outcome); err != nil {
		return ClickResult{}, err
	}
	if outcome.Blocked != "" {
		return ClickResult{}, fmt.Errorf("refusing to click %s UI element matching %q (guarded to prevent destructive account/profile actions)", outcome.Blocked, text)
	}
	if outcome.Ambiguous {
		var parts []string
		for _, cand := range outcome.Candidates {
			label := cand.Text
			if label == "" {
				label = cand.Aria
			}
			parts = append(parts, fmt.Sprintf("[%d] <%s> %q (aria=%q @%d,%d)", cand.Index, cand.Tag, label, cand.Aria, cand.X, cand.Y))
		}
		return ClickResult{}, fmt.Errorf("ambiguous click target %q matched %d elements; pass index (0..%d) or a more specific label: %s", text, outcome.Matches, outcome.Matches-1, strings.Join(parts, "; "))
	}
	if outcome.OutOfRange {
		return ClickResult{}, fmt.Errorf("click index %d out of range for %q (%d matching elements)", opts.Index, text, outcome.Matches)
	}
	if !outcome.Clicked {
		return ClickResult{}, fmt.Errorf("no visible element matching %q", text)
	}
	if err := sleepCtx(ctx, 800*time.Millisecond); err != nil {
		return ClickResult{}, err
	}
	return ClickResult{
		Clicked: text,
		Matches: outcome.Matches,
		Index:   outcome.Index,
		Via:     outcome.Via,
	}, nil
}

// ClickText clicks the visible element whose text or aria-label matches text.
func (c *Client) ClickText(ctx context.Context, text string) (ClickResult, error) {
	return c.ClickTextWithOptions(ctx, text, ClickOptions{Index: -1})
}

// ClickTextWithOptions clicks a visible element with optional disambiguation index and safety controls.
func (c *Client) ClickTextWithOptions(ctx context.Context, text string, opts ClickOptions) (ClickResult, error) {
	var res ClickResult
	err := c.withPage(ctx, func(p *rod.Page) error {
		r, err := clickTextOnPageWithOpts(ctx, p, text, opts)
		if err != nil {
			return err
		}
		shotPath, err := c.shotPage(p, "click")
		if err != nil {
			return err
		}
		r.Screenshot = shotPath
		res = r
		return nil
	})
	return res, err
}

// UploadVia validates filePath, intercepts Chrome's file chooser at the CDP protocol level,
// clicks clickTarget, and attaches the file without opening a native OS dialog.
func (c *Client) UploadVia(ctx context.Context, clickTarget, filePath string) (UploadResult, error) {
	if strings.TrimSpace(clickTarget) == "" {
		return UploadResult{}, errors.New("click_target must not be empty")
	}
	expanded := filePath
	if strings.HasPrefix(expanded, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			expanded = filepath.Join(home, expanded[2:])
		}
	}
	absPath, err := filepath.Abs(expanded)
	if err != nil {
		return UploadResult{}, fmt.Errorf("resolve file path %q: %w", filePath, err)
	}
	info, err := os.Stat(absPath)
	if err != nil || info.IsDir() {
		return UploadResult{}, fmt.Errorf("upload file not found: %s", absPath)
	}

	var res UploadResult
	err = c.withPage(ctx, func(p *rod.Page) error {
		if err := (proto.PageSetInterceptFileChooserDialog{Enabled: true}).Call(p); err != nil {
			return fmt.Errorf("enable file chooser interception: %w", err)
		}

		waitCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()

		var evt proto.PageFileChooserOpened
		wait := p.Context(waitCtx).WaitEvent(&evt)

		if _, err := clickTextOnPage(ctx, p, clickTarget); err != nil {
			return err
		}

		done := make(chan struct{})
		go func() {
			wait()
			close(done)
		}()

		select {
		case <-done:
		case <-waitCtx.Done():
			return fmt.Errorf("timed out waiting for file chooser after clicking %q", clickTarget)
		}

		if evt.BackendNodeID == 0 {
			return fmt.Errorf("file chooser opened without a backendNodeId after clicking %q", clickTarget)
		}
		if err := (proto.DOMSetFileInputFiles{
			Files:         []string{absPath},
			BackendNodeID: evt.BackendNodeID,
		}).Call(p); err != nil {
			return fmt.Errorf("set file input files: %w", err)
		}
		if err := sleepCtx(ctx, 1500*time.Millisecond); err != nil {
			return err
		}
		shotPath, err := c.shotPage(p, "upload")
		if err != nil {
			return err
		}
		res = UploadResult{
			Uploaded:   absPath,
			Via:        clickTarget,
			Screenshot: shotPath,
		}
		return nil
	})
	return res, err
}

func fillFirstInputOnPage(ctx context.Context, p *rod.Page, value, selector string) (FillResult, error) {
	v, err := p.Eval(setInputValueJS, selector, value)
	if err != nil {
		return FillResult{}, fmt.Errorf("fill input: %w", err)
	}
	var setRes struct {
		OK   bool   `json:"ok"`
		Mode string `json:"mode"`
	}
	raw, _ := json.Marshal(v.Value.Val())
	_ = json.Unmarshal(raw, &setRes)
	if setRes.OK {
		return FillResult{Filled: truncate(value, 60), Mode: setRes.Mode}, nil
	}

	// Fallback for contenteditable / custom editors: focus -> select all (OS-aware) -> backspace -> insert text.
	fv, err := p.Eval(focusInputJS, selector)
	if err != nil {
		return FillResult{}, fmt.Errorf("focus input: %w", err)
	}
	var focusRes struct {
		Found bool `json:"found"`
	}
	fraw, _ := json.Marshal(fv.Value.Val())
	_ = json.Unmarshal(fraw, &focusRes)
	if !focusRes.Found {
		return FillResult{}, fmt.Errorf("no visible editable input found (selector=%q)", selector)
	}

	mod := input.ControlLeft
	if runtime.GOOS == "darwin" {
		mod = input.MetaLeft
	}
	if err := p.KeyActions().Press(mod).Type(input.KeyA).Release(mod).Type(input.Backspace).Do(); err != nil {
		return FillResult{}, fmt.Errorf("clear editor before typing: %w", err)
	}
	if err := p.InsertText(value); err != nil {
		return FillResult{}, fmt.Errorf("insert text: %w", err)
	}
	return FillResult{Filled: truncate(value, 60), Mode: "keyboard"}, nil
}

// FillFirstInput fills the first visible input/textarea/contenteditable (or matching selector).
func (c *Client) FillFirstInput(ctx context.Context, value, selector string) (FillResult, error) {
	var res FillResult
	err := c.withPage(ctx, func(p *rod.Page) error {
		r, err := fillFirstInputOnPage(ctx, p, value, selector)
		if err != nil {
			return err
		}
		res = r
		return nil
	})
	return res, err
}

// TypeText inserts literal text into the currently focused element.
func (c *Client) TypeText(ctx context.Context, text string) (TypeResult, error) {
	var res TypeResult
	err := c.withPage(ctx, func(p *rod.Page) error {
		if err := p.InsertText(text); err != nil {
			return err
		}
		res = TypeResult{Typed: truncate(text, 60)}
		return nil
	})
	return res, err
}

// ParseKeyChord parses key strings like "Enter", "Escape", "Meta+a", "Control+Shift+z".
func ParseKeyChord(spec string) (mods []input.Key, key input.Key, err error) {
	parts := strings.Split(strings.TrimSpace(spec), "+")
	if len(parts) == 0 || parts[0] == "" {
		return nil, 0, errors.New("key must not be empty")
	}
	for i, part := range parts {
		tok := strings.TrimSpace(part)
		isLast := i == len(parts)-1
		if !isLast {
			switch strings.ToLower(tok) {
			case "control", "ctrl":
				mods = append(mods, input.ControlLeft)
			case "meta", "cmd", "command", "super":
				mods = append(mods, input.MetaLeft)
			case "alt", "option":
				mods = append(mods, input.AltLeft)
			case "shift":
				mods = append(mods, input.ShiftLeft)
			default:
				return nil, 0, fmt.Errorf("unknown modifier %q in %q", tok, spec)
			}
			continue
		}
		k, ok := namedKey(tok)
		if !ok {
			return nil, 0, fmt.Errorf("unknown key %q in %q", tok, spec)
		}
		key = k
	}
	return mods, key, nil
}

func namedKey(tok string) (input.Key, bool) {
	switch strings.ToLower(tok) {
	case "enter", "return":
		return input.Enter, true
	case "escape", "esc":
		return input.Escape, true
	case "tab":
		return input.Tab, true
	case "backspace":
		return input.Backspace, true
	case "delete":
		return input.Delete, true
	case "space", " ":
		return input.Space, true
	case "arrowup", "up":
		return input.ArrowUp, true
	case "arrowdown", "down":
		return input.ArrowDown, true
	case "arrowleft", "left":
		return input.ArrowLeft, true
	case "arrowright", "right":
		return input.ArrowRight, true
	case "home":
		return input.Home, true
	case "end":
		return input.End, true
	case "pageup":
		return input.PageUp, true
	case "pagedown":
		return input.PageDown, true
	}
	runes := []rune(tok)
	if len(runes) == 1 {
		r := runes[0]
		if r >= 'A' && r <= 'Z' {
			r = r - 'A' + 'a'
		}
		return input.Key(r), true
	}
	return 0, false
}

// PressKey presses a key or key chord (e.g. "Enter", "Escape", "Meta+a") on the page.
func (c *Client) PressKey(ctx context.Context, keySpec string) (PressResult, error) {
	mods, key, err := ParseKeyChord(keySpec)
	if err != nil {
		return PressResult{}, err
	}
	var res PressResult
	err = c.withPage(ctx, func(p *rod.Page) error {
		ka := p.KeyActions()
		for _, m := range mods {
			ka = ka.Press(m)
		}
		ka = ka.Type(key)
		for i := len(mods) - 1; i >= 0; i-- {
			ka = ka.Release(mods[i])
		}
		if err := ka.Do(); err != nil {
			return err
		}
		if err := sleepCtx(ctx, 500*time.Millisecond); err != nil {
			return err
		}
		res = PressResult{Pressed: keySpec}
		return nil
	})
	return res, err
}

func waitIdleOnPage(ctx context.Context, p *rod.Page, quietDur, timeout time.Duration, phrases []string) (bool, error) {
	if quietDur <= 0 {
		quietDur = 3 * time.Second
	}
	if timeout <= 0 {
		timeout = 300 * time.Second
	}
	if len(phrases) == 0 {
		phrases = DefaultBusyPhrases
	}
	lowered := make([]string, len(phrases))
	for i, ph := range phrases {
		lowered[i] = strings.ToLower(ph)
	}

	deadline := time.Now().Add(timeout)
	var quietSince time.Time
	for time.Now().Before(deadline) {
		u, _, _ := pageURLAndTitle(p)
		includeSidebar := strings.Contains(strings.ToLower(u), "/catalog")
		v, err := p.Eval(busyCheckJS, lowered, includeSidebar)
		if err != nil {
			return false, err
		}
		busy := v.Value.Bool()
		if !busy {
			if quietSince.IsZero() {
				quietSince = time.Now()
			} else if time.Since(quietSince) >= quietDur {
				return true, nil
			}
		} else {
			quietSince = time.Time{}
		}
		if err := sleepCtx(ctx, 1*time.Second); err != nil {
			return false, err
		}
	}
	return false, nil
}

// WaitIdle waits until UI progress indicators and busy status banners settle.
func (c *Client) WaitIdle(ctx context.Context, timeout time.Duration) (WaitResult, error) {
	var res WaitResult
	err := c.withPage(ctx, func(p *rod.Page) error {
		idle, err := waitIdleOnPage(ctx, p, 3*time.Second, timeout, nil)
		if err != nil {
			return err
		}
		shotPath, err := c.shotPage(p, "wait")
		if err != nil {
			return err
		}
		res = WaitResult{
			Idle:              idle,
			CatalogGenerating: sidebarCatalogGenerating(p),
			Screenshot:        shotPath,
		}
		return nil
	})
	return res, err
}

// ReadPage returns the visible text of the current page (up to 12,000 chars).
func (c *Client) ReadPage(ctx context.Context) (ReadPageResult, error) {
	var res ReadPageResult
	err := c.withPage(ctx, func(p *rod.Page) error {
		u, _, err := pageURLAndTitle(p)
		if err != nil {
			return err
		}
		body, err := pageBodyText(p)
		if err != nil {
			return err
		}
		res = ReadPageResult{URL: u, Body: truncate(body, 12000)}
		return nil
	})
	return res, err
}

// CheckCanExtractDNA verifies that the Pomelli session is on requestedAccount, ready,
// and confirmed in onboarding (no existing Business Profile).
func CheckCanExtractDNA(st StatusResult, requestedAccount int) error {
	if err := AssertStatusAccount(st, requestedAccount); err != nil {
		return err
	}
	if !st.Ready {
		return errors.New("Pomelli session is not ready (sign in or check geo availability first)")
	}
	if st.HasBusinessProfile || st.ProfileState == ProfileStateExists {
		return fmt.Errorf("account %d already has a Business Profile: profile exists; reset required", st.Account)
	}
	if !st.InOnboarding || st.ProfileState != ProfileStateOnboarding {
		return fmt.Errorf("account %d onboarding state could not be confirmed (profile_state=%s, url=%s); refusing to run extract_dna", st.Account, st.ProfileState, st.URL)
	}
	return nil
}

// ExtractDNA runs the Business DNA onboarding flow for businessURL.
// If the account already has a Business Profile (or redirected to another account, or
// onboarding state cannot be confirmed), it returns an error without mutating the page.
func (c *Client) ExtractDNA(ctx context.Context, businessURL string) (DNAResult, error) {
	if strings.TrimSpace(businessURL) == "" {
		return DNAResult{}, errors.New("business_url must not be empty")
	}
	account, err := c.resolveAccount(ctx)
	if err != nil {
		return DNAResult{}, err
	}
	var res DNAResult
	err = c.withAccountPage(ctx, account, func(p *rod.Page) error {
		// If the tab is already on this account's /pomelli/onboarding page, do NOT re-navigate
		// (re-navigating to /pomelli resets the onboarding SPA back to the "Let's go!" splash screen).
		curURL, _, _ := pageURLAndTitle(p)
		parsedCur, onCurPomelli := ParsePomelliURL(curURL)
		alreadyOnboarding := onCurPomelli && parsedCur.Account == account && parsedCur.IsOnboarding
		if !alreadyOnboarding {
			if err := p.Navigate(PomelliURL(account, "")); err != nil {
				return err
			}
			_ = p.WaitLoad()
			waitForHydration(ctx, p, 8*time.Second)
			if err := sleepCtx(ctx, 1500*time.Millisecond); err != nil {
				return err
			}
		} else {
			waitForHydration(ctx, p, 5*time.Second)
		}

		var st StatusResult
		if err := c.statusOnPage(p, account, &st); err != nil {
			return err
		}
		if err := CheckCanExtractDNA(st, account); err != nil {
			return err
		}
		if err := assertPageAccount(p, account); err != nil {
			return err
		}

		// Target the exact website input tagged by pageSignalsJS (or strict website-URL input
		// fallback); never fall back to generic text inputs that could match unrelated fields.
		const onboardingInputSel = "input[data-pomelli-onboarding-input='1'], input[type='url'], input[placeholder*='www.' i], input[placeholder*='http' i], input[placeholder*='website' i], input[placeholder*='example' i], input[aria-label*='website' i], input[aria-label*='url' i]"

		// If Pomelli is showing the Welcome splash ("Let's go!") before the website input,
		// advance past it automatically instead of failing with "no visible editable input found".
		sig := pageSignals(p)
		if !sig.HasOnboardingInput {
			for _, cta := range []string{"Let's go!", "Let's go", "Get started"} {
				if _, clickErr := clickTextOnPage(ctx, p, cta); clickErr == nil {
					// Wait up to 6s for the website input to mount after dismissing the splash.
					waitDeadline := time.Now().Add(6 * time.Second)
					for time.Now().Before(waitDeadline) {
						if pageSignals(p).HasOnboardingInput {
							break
						}
						if err := sleepCtx(ctx, 300*time.Millisecond); err != nil {
							return err
						}
					}
					break
				}
			}
		}

		if _, err := fillFirstInputOnPage(ctx, p, businessURL, onboardingInputSel); err != nil {
			return fmt.Errorf("onboarding website input not found (even after checking the Welcome screen): %w", err)
		}
		if _, err := clickTextOnPage(ctx, p, "Continue"); err != nil {
			if err := p.KeyActions().Type(input.Enter).Do(); err != nil {
				return err
			}
		}
		ok, err := waitIdleOnPage(ctx, p, 3*time.Second, 420*time.Second, nil)
		if err != nil {
			return err
		}
		u, _, err := pageURLAndTitle(p)
		if err != nil {
			return err
		}
		body, err := pageBodyText(p)
		if err != nil {
			return err
		}
		shotPath, err := c.shotPage(p, "dna")
		if err != nil {
			return err
		}
		res = DNAResult{
			Done:       ok,
			URL:        u,
			Body:       truncate(body, 6000),
			Screenshot: shotPath,
		}
		return nil
	})
	return res, err
}

func waitForBodySubstring(ctx context.Context, p *rod.Page, substr string, timeout time.Duration) bool {
	needle := strings.ToLower(substr)
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if body, err := pageBodyText(p); err == nil && strings.Contains(strings.ToLower(body), needle) {
			return true
		}
		if sleepCtx(ctx, 1*time.Second) != nil {
			return false
		}
	}
	return false
}

func waitForURLSubstring(ctx context.Context, p *rod.Page, substr string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if u, _, err := pageURLAndTitle(p); err == nil && strings.Contains(u, substr) {
			return true
		}
		if sleepCtx(ctx, 1*time.Second) != nil {
			return false
		}
	}
	return false
}

// CreateCampaign runs the full campaign creation flow: readiness check -> fill brief ->
// optional aspect ratio -> Generate Brief -> wait -> Confirm -> wait for /campaigns/ -> detect failures.
func (c *Client) CreateCampaign(ctx context.Context, brief, aspectRatio string) (CampaignResult, error) {
	if strings.TrimSpace(brief) == "" {
		return CampaignResult{}, errors.New("brief must not be empty")
	}
	aspectLabel, err := NormalizeAspectRatio(aspectRatio)
	if err != nil {
		return CampaignResult{}, err
	}
	account, err := c.resolveAccount(ctx)
	if err != nil {
		return CampaignResult{}, err
	}
	var res CampaignResult
	err = c.withAccountPage(ctx, account, func(p *rod.Page) error {
		if err := p.Navigate(PomelliURL(account, "campaigns")); err != nil {
			return err
		}
		_ = p.WaitLoad()
		waitForHydration(ctx, p, 8*time.Second)

		var st StatusResult
		if err := c.statusOnPage(p, account, &st); err != nil {
			return err
		}
		if err := AssertStatusAccount(st, account); err != nil {
			return err
		}
		if !st.Ready {
			res = CampaignResult{
				OK:     false,
				Error:  "Pomelli session is not ready (sign in or check geo availability first).",
				URL:    st.URL,
				Status: &st,
			}
			return nil
		}
		if st.InOnboarding {
			res = CampaignResult{
				OK:     false,
				Error:  "Account is still in onboarding (no Business Profile yet); run extract_dna first.",
				URL:    st.URL,
				Status: &st,
			}
			return nil
		}

		if err := sleepCtx(ctx, 1000*time.Millisecond); err != nil {
			return err
		}
		if err := assertPageAccount(p, account); err != nil {
			return err
		}
		if _, err := fillFirstInputOnPage(ctx, p, brief, ""); err != nil {
			return err
		}
		if err := sleepCtx(ctx, 400*time.Millisecond); err != nil {
			return err
		}
		if aspectLabel != "" {
			if err := selectAspectRatioOnPage(ctx, p, aspectLabel); err != nil {
				return err
			}
		}
		if _, err := clickTextOnPage(ctx, p, "Generate Brief"); err != nil {
			return err
		}

		briefReady := waitForBodySubstring(ctx, p, "Campaign Brief", 180*time.Second)
		idleBrief, err := waitIdleOnPage(ctx, p, 3*time.Second, 180*time.Second, nil)
		if err != nil {
			return err
		}
		if !briefReady {
			u, _, _ := pageURLAndTitle(p)
			body, _ := pageBodyText(p)
			shotPath, _ := c.shotPage(p, "campaign-brief-timeout")
			res = CampaignResult{
				OK:         false,
				Error:      "Timed out waiting for 'Campaign Brief' screen.",
				Idle:       idleBrief,
				URL:        u,
				Body:       truncate(body, 2200),
				Screenshot: shotPath,
			}
			return nil
		}

		if err := sleepCtx(ctx, 1*time.Second); err != nil {
			return err
		}
		if err := assertPageAccount(p, account); err != nil {
			return err
		}
		if _, err := clickTextOnPage(ctx, p, "Confirm"); err != nil {
			return err
		}

		campaignReached := waitForURLSubstring(ctx, p, "/campaigns/", 240*time.Second)
		if err := assertPageAccount(p, account); err != nil {
			return err
		}
		idleCampaign, err := waitIdleOnPage(ctx, p, 3*time.Second, 300*time.Second, nil)
		if err != nil {
			return err
		}
		if err := sleepCtx(ctx, 2*time.Second); err != nil {
			return err
		}
		u, _, err := pageURLAndTitle(p)
		if err != nil {
			return err
		}
		body, err := pageBodyText(p)
		if err != nil {
			return err
		}
		failedDetected, failureMsg := detectFailureBannerOnPage(p)
		shotPath, err := c.shotPage(p, "campaign")
		if err != nil {
			return err
		}
		res = CampaignResult{
			OK:                campaignReached && !failedDetected,
			CampaignID:        ExtractCampaignIDFromURL(u),
			CampaignReached:   campaignReached,
			Idle:              idleCampaign,
			CatalogGenerating: sidebarCatalogGenerating(p),
			FailedDetected:    failedDetected,
			FailureMessage:    failureMsg,
			URL:               u,
			Body:              truncate(body, 2200),
			Screenshot:        shotPath,
		}
		return nil
	})
	return res, err
}

// EvalJS evaluates an arbitrary JS expression on the Pomelli page.
func (c *Client) EvalJS(ctx context.Context, expr string) (JSResult, error) {
	if strings.TrimSpace(expr) == "" {
		return JSResult{}, errors.New("expr must not be empty")
	}
	trimmed := strings.TrimSpace(expr)
	// Wrap bare expressions in an arrow function if not already a function.
	jsFunc := trimmed
	if !strings.HasPrefix(trimmed, "(") && !strings.HasPrefix(trimmed, "function") && !strings.HasPrefix(trimmed, "async") {
		jsFunc = "() => (" + trimmed + ")"
	}
	var res JSResult
	err := c.withPage(ctx, func(p *rod.Page) error {
		v, err := p.Eval(jsFunc)
		if err != nil {
			return err
		}
		res = JSResult{Result: v.Value.Val()}
		return nil
	})
	return res, err
}
