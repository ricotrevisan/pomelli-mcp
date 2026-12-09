package driver

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/go-rod/rod/lib/input"
)

func TestPomelliURL(t *testing.T) {
	cases := []struct {
		account int
		subPath string
		want    string
	}{
		{0, "", "https://labs.google.com/pomelli"},
		{0, "/", "https://labs.google.com/pomelli"},
		{0, "campaigns", "https://labs.google.com/pomelli/campaigns"},
		{0, "/campaigns", "https://labs.google.com/pomelli/campaigns"},
		{0, "brand-book", "https://labs.google.com/pomelli/brand-book"},
		{0, "/photoshoot", "https://labs.google.com/pomelli/photoshoot"},
		{1, "", "https://labs.google.com/u/1/pomelli"},
		{1, "/", "https://labs.google.com/u/1/pomelli"},
		{1, "onboarding", "https://labs.google.com/u/1/pomelli/onboarding"},
		{1, "/campaigns", "https://labs.google.com/u/1/pomelli/campaigns"},
		{2, "/brand-book", "https://labs.google.com/u/2/pomelli/brand-book"},
		{2, "photoshoot", "https://labs.google.com/u/2/pomelli/photoshoot"},
	}
	for _, tc := range cases {
		got := PomelliURL(tc.account, tc.subPath)
		if got != tc.want {
			t.Errorf("PomelliURL(%d, %q) = %q, want %q", tc.account, tc.subPath, got, tc.want)
		}
	}
}

func TestIsPomelliURL(t *testing.T) {
	valid := []string{
		"https://labs.google.com/pomelli",
		"https://labs.google.com/pomelli/",
		"https://labs.google.com/pomelli/onboarding",
		"https://labs.google.com/pomelli/campaigns/abc123",
		"https://labs.google.com/pomelli/campaigns/pomelli",
		"https://labs.google.com/u/0/pomelli",
		"https://labs.google.com/u/0/pomelli/",
		"https://labs.google.com/u/1/pomelli/onboarding",
		"https://labs.google.com/u/12/pomelli/campaigns?hl=en#top",
	}
	for _, u := range valid {
		if !IsPomelliURL(u) {
			t.Errorf("expected IsPomelliURL(%q) = true", u)
		}
	}

	invalid := []string{
		"",
		"https://github.com/ricotrevisan/pomelli-mcp",
		"https://labs.google/pomelli/photoshoot",
		"https://labs.google.com.evil.com/pomelli",
		"https://labs.google.com.evil.com/u/1/pomelli/onboarding",
		"https://evil.labs.google.com/pomelli",
		"https://labs.google.com:8443/pomelli",
		"https://user@labs.google.com/pomelli",
		"https://labs.google.com/pomelli-evil",
		"https://labs.google.com/u/1/pomelli-evil",
		"https://labs.google.com/u/01/pomelli",
		"https://labs.google.com/u/00/pomelli",
		"https://labs.google.com/u/x/pomelli",
		"https://labs.google.com/u/-1/pomelli",
		"https://labs.google.com/u//pomelli",
		"https://labs.google.com/u/1/notpomelli",
		"http://labs.google.com/pomelli",
		"http://labs.google.com/u/1/pomelli/onboarding",
		"https://labs.google.com/u/1/../../pomelli",
		"https://labs.google.com/u/1/pomelli/../../other",
		"https://labs.google.com/pomelli/../other",
		"https://labs.google.com/u/1/pomelli/%2e%2e/other",
		"https://labs.google.com/u/1/pomelli/..%2fother",
		"https://labs.google.com/u/1/pomelli/..\\other",
		"https://labs.google.com/pomelli/campaigns?authuser=1",
		"https://labs.google.com/u/0/pomelli/?authuser=1",
		"https://labs.google.com/u/1/pomelli/?authuser=0",
		"https://labs.google.com/u/1/pomelli/?authuser=abc",
		"https://labs.google.com/u/1/pomelli/?authuser=01",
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

func TestParseAndRewriteSubpathEndingInPomelli(t *testing.T) {
	parsed, ok := ParsePomelliURL("https://labs.google.com/pomelli/campaigns/pomelli")
	if !ok {
		t.Fatalf("expected valid Pomelli URL")
	}
	if parsed.SubPath != "/campaigns/pomelli" {
		t.Fatalf("expected SubPath=/campaigns/pomelli, got %q", parsed.SubPath)
	}
	rewritten, err := RewritePomelliURLForAccount("https://labs.google.com/pomelli/campaigns/pomelli?tab=1", 1)
	if err != nil {
		t.Fatalf("RewritePomelliURLForAccount failed: %v", err)
	}
	want := "https://labs.google.com/u/1/pomelli/campaigns/pomelli?tab=1"
	if rewritten != want {
		t.Fatalf("got %q, want %q", rewritten, want)
	}

	rootParsed, ok := ParsePomelliURL("https://labs.google.com/pomelli")
	if !ok || rootParsed.SubPath != "" {
		t.Fatalf("expected empty SubPath for root, got %+v (ok=%v)", rootParsed, ok)
	}
	slashParsed, ok := ParsePomelliURL("https://labs.google.com/u/0/pomelli/")
	if !ok || slashParsed.SubPath != "/" || !slashParsed.ExplicitAccount || slashParsed.Account != 0 {
		t.Fatalf("unexpected slash parse: %+v (ok=%v)", slashParsed, ok)
	}

	// Matching authuser is allowed and stripped upon account rewrite.
	authParsed, ok := ParsePomelliURL("https://labs.google.com/u/1/pomelli/campaigns?authuser=1&hl=en")
	if !ok || authParsed.Account != 1 {
		t.Fatalf("expected matching authuser=1 to parse, got %+v (ok=%v)", authParsed, ok)
	}
	stripped, err := RewritePomelliURLForAccount("https://labs.google.com/u/1/pomelli/campaigns?authuser=1&hl=en", 2)
	if err != nil || stripped != "https://labs.google.com/u/2/pomelli/campaigns?hl=en" {
		t.Fatalf("expected authuser stripped on rewrite, got (%q, %v)", stripped, err)
	}
}

func TestValidatePomelliURL(t *testing.T) {
	allowed := []string{
		"https://labs.google.com/pomelli",
		"https://labs.google.com/pomelli/campaigns",
		"https://labs.google.com/pomelli/campaigns/1",
		"https://labs.google.com/u/0/pomelli",
		"https://labs.google.com/u/0/pomelli/",
		"https://labs.google.com/u/1/pomelli/onboarding",
		"https://labs.google.com/u/2/pomelli/brand-book",
	}
	for _, u := range allowed {
		got, err := ValidatePomelliURL(u, false)
		if err != nil || got != u {
			t.Errorf("ValidatePomelliURL(%q, false) = (%q, %v), want (%q, nil)", u, got, err, u)
		}
	}

	// Canonicalizes uppercase scheme/host.
	canon, err := ValidatePomelliURL("HTTPS://LABS.GOOGLE.COM/u/1/pomelli/onboarding", false)
	if err != nil || canon != "https://labs.google.com/u/1/pomelli/onboarding" {
		t.Errorf("expected canonical URL, got (%q, %v)", canon, err)
	}

	blocked := []string{
		"",
		"https://mail.google.com",
		"https://myaccount.google.com",
		"https://labs.google/pomelli",
		"https://labs.google.com.evil.com/pomelli",
		"https://labs.google.com.evil.com/u/1/pomelli",
		"https://labs.google.com@evil.com/pomelli",
		"https://labs.google.com:8443/pomelli",
		"https://labs.google.com/u/01/pomelli",
		"https://labs.google.com/u/x/pomelli",
		"https://labs.google.com/u/1/notpomelli",
		"https://labs.google.com/pomelli-evil",
		"https://labs.google.com/u/1/pomelli-evil",
		"http://labs.google.com/pomelli",
		"http://labs.google.com/u/1/pomelli/onboarding",
		"https://labs.google.com/u/1/../../",
		"https://labs.google.com/u/1/../../pomelli",
		"https://labs.google.com/u/1/pomelli/../../other",
		"https://labs.google.com/pomelli/../other",
		"https://labs.google.com/pomelli/..",
		"https://labs.google.com/u/1/pomelli/%2e%2e/other",
		"https://labs.google.com/u/1/pomelli/..%2fother",
		"https://labs.google.com/u/1/pomelli/.",
		"https://labs.google.com/u/1/pomelli/..\\other",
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

func TestSelectTabForAccount(t *testing.T) {
	liveTabs := []string{
		"https://labs.google.com/u/1/pomelli/onboarding",
		"https://labs.google.com/u/0/pomelli/",
		"https://labs.google.com/pomelli/about/",
	}
	if got := SelectTabForAccount(liveTabs, 0); got != 1 {
		t.Errorf("SelectTabForAccount(liveTabs, 0) = %d, want 1", got)
	}
	if got := SelectTabForAccount(liveTabs, 1); got != 0 {
		t.Errorf("SelectTabForAccount(liveTabs, 1) = %d, want 0", got)
	}
	if got := SelectTabForAccount(liveTabs, 2); got != -1 {
		t.Errorf("SelectTabForAccount(liveTabs, 2) = %d, want -1 (must not drive other account's tab)", got)
	}

	// /pomelli and /u/0/pomelli both count as account 0; prefer non-about over about.
	mixedZero := []string{
		"https://github.com/ricotrevisan/pomelli-mcp",
		"https://labs.google.com/pomelli/about/",
		"https://labs.google.com/pomelli/campaigns",
		"https://labs.google.com/u/1/pomelli/",
	}
	if got := SelectTabForAccount(mixedZero, 0); got != 2 {
		t.Errorf("SelectTabForAccount(mixedZero, 0) = %d, want 2", got)
	}
	if got := SelectTabForAccount(mixedZero, 1); got != 3 {
		t.Errorf("SelectTabForAccount(mixedZero, 1) = %d, want 3", got)
	}

	// Only about tab open for account 0 -> falls back to about for account 0, returns -1 for account 1.
	onlyAbout := []string{"https://labs.google.com/pomelli/about/"}
	if got := SelectTabForAccount(onlyAbout, 0); got != 0 {
		t.Errorf("SelectTabForAccount(onlyAbout, 0) = %d, want 0", got)
	}
	if got := SelectTabForAccount(onlyAbout, 1); got != -1 {
		t.Errorf("SelectTabForAccount(onlyAbout, 1) = %d, want -1", got)
	}

	// Only account 0 open -> account 1 must NOT pick account 0's tab.
	onlyZero := []string{"https://labs.google.com/u/0/pomelli/"}
	if got := SelectTabForAccount(onlyZero, 1); got != -1 {
		t.Errorf("SelectTabForAccount(onlyZero, 1) = %d, want -1", got)
	}

	// Only account 1 open -> account 0 must NOT pick account 1's tab.
	onlyOne := []string{"https://labs.google.com/u/1/pomelli/onboarding"}
	if got := SelectTabForAccount(onlyOne, 0); got != -1 {
		t.Errorf("SelectTabForAccount(onlyOne, 0) = %d, want -1", got)
	}
}

func TestIsCachedURLAllowedForAccount(t *testing.T) {
	if !isCachedURLAllowedForAccount("https://labs.google.com/u/1/pomelli/onboarding", 1, false) {
		t.Errorf("expected matching account 1 URL to stay cached")
	}
	if isCachedURLAllowedForAccount("https://labs.google.com/u/0/pomelli/", 1, false) {
		t.Errorf("expected mismatched account 0 URL to be evicted for account 1")
	}
	if isCachedURLAllowedForAccount("https://labs.google.com/pomelli/about/", 0, false) {
		t.Errorf("expected about page to be evicted so logged-in tabs are re-discovered")
	}
	if !isCachedURLAllowedForAccount("https://accounts.google.com/v3/signin", 1, false) {
		t.Errorf("expected accounts.google.com sign-in redirect to remain cached")
	}
	if isCachedURLAllowedForAccount("https://youtube.com/watch?v=1", 1, false) {
		t.Errorf("expected unrelated site to be evicted when allowAny=false")
	}
	if !isCachedURLAllowedForAccount("https://example.com", 1, true) {
		t.Errorf("expected unrelated site to stay cached when allowAny=true")
	}
}

func TestResolveGotoTarget(t *testing.T) {
	// Explicit /u/1/ URL with default account 0 and no explicit account arg -> targets account 1.
	acct, target, err := ResolveGotoTarget("https://labs.google.com/u/1/pomelli/onboarding", 0, 0, false)
	if err != nil || acct != 1 || target != "https://labs.google.com/u/1/pomelli/onboarding" {
		t.Fatalf("got (%d, %q, %v), want (1, /u/1/pomelli/onboarding, nil)", acct, target, err)
	}

	// Explicit account 1 with bare /pomelli/campaigns -> rewrites to /u/1/pomelli/campaigns.
	acct, target, err = ResolveGotoTarget("https://labs.google.com/pomelli/campaigns?x=1", 0, 1, true)
	if err != nil || acct != 1 || target != "https://labs.google.com/u/1/pomelli/campaigns?x=1" {
		t.Fatalf("got (%d, %q, %v), want (1, /u/1/pomelli/campaigns?x=1, nil)", acct, target, err)
	}

	// Explicit account 0 conflicting with /u/1/ URL -> error.
	if _, _, err := ResolveGotoTarget("https://labs.google.com/u/1/pomelli/onboarding", 0, 0, true); err == nil {
		t.Errorf("expected conflict error when explicit account=0 mismatches /u/1/ URL")
	}

	// Negative explicit account -> error.
	if _, _, err := ResolveGotoTarget("https://labs.google.com/pomelli", 0, -1, true); err == nil {
		t.Errorf("expected error for negative account")
	}
}

func TestDefaultAccountFromEnv(t *testing.T) {
	t.Setenv("POMELLI_ACCOUNT", "")
	if got := DefaultAccountFromEnv(); got != 0 {
		t.Errorf("empty POMELLI_ACCOUNT = %d, want 0", got)
	}
	t.Setenv("POMELLI_ACCOUNT", "1")
	if got := DefaultAccountFromEnv(); got != 1 {
		t.Errorf("POMELLI_ACCOUNT=1 -> %d, want 1", got)
	}
	t.Setenv("POMELLI_ACCOUNT", "-2")
	if got := DefaultAccountFromEnv(); got != 0 {
		t.Errorf("negative POMELLI_ACCOUNT -> %d, want 0", got)
	}
	t.Setenv("POMELLI_ACCOUNT", "abc")
	if got := DefaultAccountFromEnv(); got != 0 {
		t.Errorf("invalid POMELLI_ACCOUNT -> %d, want 0", got)
	}
}

func TestExtractEmailFromAriaLabels(t *testing.T) {
	cases := map[string]string{
		"Google Account: rico.trevisan@agilar.org":                                     "rico.trevisan@agilar.org",
		"Google Account: Rico Trevisan  \n(rico.trevisan@gmail.com), Google membership": "rico.trevisan@gmail.com",
		"Follow @brand":    "",
		"No email present": "",
		"":                 "",
	}
	for in, want := range cases {
		if got := ExtractEmailFromAriaLabel(in); got != want {
			t.Errorf("ExtractEmailFromAriaLabel(%q) = %q, want %q", in, got, want)
		}
	}

	// Must skip non-email labels (like "@brand" or "Google") and find the real Google Account avatar email.
	got := ExtractEmailFromAriaLabels([]string{
		"Follow @mybrand",
		"Google",
		"Google Account: rico.trevisan@agilar.org",
	})
	if got != "rico.trevisan@agilar.org" {
		t.Errorf("ExtractEmailFromAriaLabels = %q, want rico.trevisan@agilar.org", got)
	}
}

func TestEvaluateStatus(t *testing.T) {
	sAbout := EvaluateStatus("https://labs.google.com/pomelli/about/", "Pomelli", "Pomelli\nLet's get started")
	if !sAbout.NeedsLogin || sAbout.Ready || sAbout.HasBusinessProfile || sAbout.InOnboarding || sAbout.ProfileState != ProfileStateUnknown {
		t.Errorf("expected /about/ to need login and have unknown profile state: %+v", sAbout)
	}

	sAboutU1 := EvaluateStatus("https://labs.google.com/u/1/pomelli/about/", "Pomelli", "Pomelli")
	if !sAboutU1.NeedsLogin || sAboutU1.Ready || sAboutU1.Account != 1 {
		t.Errorf("expected /u/1/pomelli/about/ to need login with Account=1: %+v", sAboutU1)
	}

	sLoginES := EvaluateStatus("https://accounts.google.com/v3/signin", "Acceder", "Iniciar sesión\nUsa tu cuenta de Google")
	if !sLoginES.NeedsLogin || sLoginES.Ready {
		t.Errorf("expected non-English accounts.google.com to need login: %+v", sLoginES)
	}

	sOther := EvaluateStatus("https://github.com/ricotrevisan/pomelli-mcp", "GitHub", "README")
	if sOther.OnPomelli || sOther.Ready {
		t.Errorf("expected unrelated host not ready: %+v", sOther)
	}

	sGeo := EvaluateStatus("https://labs.google.com/pomelli/app", "Pomelli", "Sorry, Pomelli is not available in your country.")
	if !sGeo.GeoBlocked || sGeo.Ready {
		t.Errorf("expected geo-blocked not ready: %+v", sGeo)
	}

	// Onboarding via /onboarding URL (works across locales).
	sReadyOnboarding := EvaluateStatus("https://labs.google.com/u/1/pomelli/onboarding", "Pomelli", "Voer je website in")
	if !sReadyOnboarding.OnPomelli || sReadyOnboarding.NeedsLogin || sReadyOnboarding.GeoBlocked || !sReadyOnboarding.Ready {
		t.Errorf("expected authenticated /u/1/pomelli/onboarding to be ready: %+v", sReadyOnboarding)
	}
	if sReadyOnboarding.Account != 1 || !sReadyOnboarding.InOnboarding || sReadyOnboarding.HasBusinessProfile || sReadyOnboarding.ProfileState != ProfileStateOnboarding {
		t.Errorf("expected account=1, onboarding state: %+v", sReadyOnboarding)
	}

	// Non-English onboarding at root detected via structural DOM input signal.
	sDomOnboarding := EvaluateStatusWithSignals("https://labs.google.com/u/1/pomelli/", "Pomelli", "Voer je website in", PageSignals{HasOnboardingInput: true})
	if !sDomOnboarding.InOnboarding || sDomOnboarding.HasBusinessProfile || sDomOnboarding.ProfileState != ProfileStateOnboarding {
		t.Errorf("expected structural onboarding input to classify as onboarding: %+v", sDomOnboarding)
	}

	// Existing profile whose generated brand copy contains onboarding-like phrases MUST NOT be misclassified as onboarding.
	sFakeOnboardingCopy := EvaluateStatusWithSignals(
		"https://labs.google.com/u/0/pomelli/",
		"Pomelli by Google Labs",
		"Campaigns\nPhotoshoot\nBrand Book\nRecent Campaigns\nWe help startups build your business profile and enter your website for better SEO.",
		PageSignals{HasWorkspaceUI: true},
	)
	if sFakeOnboardingCopy.InOnboarding || !sFakeOnboardingCopy.HasBusinessProfile || sFakeOnboardingCopy.ProfileState != ProfileStateExists {
		t.Errorf("expected profile page with onboarding-like brand copy to remain ProfileStateExists: %+v", sFakeOnboardingCopy)
	}

	// Loading / indeterminate page MUST NOT falsely claim profile exists, even if a stale shell nav is visible.
	sLoading := EvaluateStatusWithSignals(
		"https://labs.google.com/u/1/pomelli/",
		"Pomelli by Google Labs",
		"Loading your Business Profile...",
		PageSignals{HasWorkspaceUI: true, IsBusy: true},
	)
	if sLoading.HasBusinessProfile || sLoading.InOnboarding || sLoading.ProfileState != ProfileStateUnknown {
		t.Errorf("expected loading page to report ProfileStateUnknown: %+v", sLoading)
	}
}

func TestAssertStatusAccountAndCheckCanExtractDNA(t *testing.T) {
	onboarding := StatusResult{
		Account:            1,
		URL:                "https://labs.google.com/u/1/pomelli/onboarding",
		OnPomelli:          true,
		Ready:              true,
		ProfileState:       ProfileStateOnboarding,
		InOnboarding:       true,
		HasBusinessProfile: false,
	}
	if err := CheckCanExtractDNA(onboarding, 1); err != nil {
		t.Errorf("expected onboarding status on account 1 to allow ExtractDNA, got %v", err)
	}

	// Redirect mismatch: requested account 1, landed on account 0 -> MUST fail!
	redirectedToZero := StatusResult{
		Account:            0,
		URL:                "https://labs.google.com/pomelli/onboarding",
		OnPomelli:          true,
		Ready:              true,
		ProfileState:       ProfileStateOnboarding,
		InOnboarding:       true,
		HasBusinessProfile: false,
	}
	if err := AssertStatusAccount(redirectedToZero, 1); err == nil || !strings.Contains(err.Error(), "landed on account 0") {
		t.Errorf("expected account mismatch error, got %v", err)
	}
	if err := CheckCanExtractDNA(redirectedToZero, 1); err == nil || !strings.Contains(err.Error(), "landed on account 0") {
		t.Errorf("expected CheckCanExtractDNA to reject redirected account 0 when account 1 requested, got %v", err)
	}

	// Existing profile -> explicit "profile exists; reset required" error.
	existing := StatusResult{
		Account:            0,
		URL:                "https://labs.google.com/u/0/pomelli/",
		OnPomelli:          true,
		Ready:              true,
		ProfileState:       ProfileStateExists,
		InOnboarding:       false,
		HasBusinessProfile: true,
	}
	err := CheckCanExtractDNA(existing, 0)
	if err == nil || !strings.Contains(err.Error(), "profile exists; reset required") {
		t.Errorf("expected 'profile exists; reset required' error, got %v", err)
	}

	// Unknown / loading state -> refuses WITHOUT telling the user to reset a profile.
	unknown := StatusResult{
		Account:            1,
		URL:                "https://labs.google.com/u/1/pomelli/",
		OnPomelli:          true,
		Ready:              true,
		ProfileState:       ProfileStateUnknown,
		InOnboarding:       false,
		HasBusinessProfile: false,
	}
	err = CheckCanExtractDNA(unknown, 1)
	if err == nil || strings.Contains(err.Error(), "reset required") || !strings.Contains(err.Error(), "could not be confirmed") {
		t.Errorf("expected unknown-state refusal without reset claim, got %v", err)
	}

	notReady := StatusResult{Account: 1, Ready: false, NeedsLogin: true}
	if err := CheckCanExtractDNA(notReady, 1); err == nil {
		t.Errorf("expected not-ready status to fail CheckCanExtractDNA")
	}
}

func TestWithAccountPageHonorsCanceledContext(t *testing.T) {
	c := New(Config{CDPURL: "http://127.0.0.1:1"})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Status(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled before CDP dial, got: %v", err)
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
	if !IsPomelliAboutURL("https://labs.google.com/u/1/pomelli/about/") {
		t.Errorf("expected /u/1/pomelli/about/ to match")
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

func TestEvaluateStatusNoFalsePositiveOnMarketingCopy(t *testing.T) {
	// Campaign page whose marketing brief/creative contains "sign in" and "let's get started" must stay ready.
	st := EvaluateStatus(
		"https://labs.google.com/u/0/pomelli/campaigns/aSJXbgrgYp8fxhxdrz4_2f",
		"Pomelli by Google Labs",
		"Campaign Brief\nSign in today to claim your trial — let's get started! Why 80% of DIY setups failed.",
	)
	if st.NeedsLogin || !st.Ready || st.ProfileState != ProfileStateExists {
		t.Fatalf("campaign marketing copy must not trigger needs_login: %+v", st)
	}

	// Onboarding page with "Let's get started" copy must remain ready + onboarding.
	stOnboard := EvaluateStatus(
		"https://labs.google.com/u/1/pomelli/onboarding",
		"Pomelli by Google Labs",
		"Welcome to Pomelli\nLet's get started",
	)
	if stOnboard.NeedsLogin || !stOnboard.Ready || !stOnboard.InOnboarding {
		t.Fatalf("onboarding page must not trigger needs_login: %+v", stOnboard)
	}

	// Workspace root with HasWorkspaceUI=true and creative copy containing "sign in" must stay ready.
	stRoot := EvaluateStatusWithSignals(
		"https://labs.google.com/u/0/pomelli/",
		"Pomelli by Google Labs",
		"Campaigns\nPhotoshoot\nSign in to your dashboard in seconds",
		PageSignals{HasWorkspaceUI: true},
	)
	if stRoot.NeedsLogin || !stRoot.Ready || !stRoot.HasBusinessProfile {
		t.Fatalf("workspace root with HasWorkspaceUI must not trigger needs_login: %+v", stRoot)
	}
}

func TestExtractCampaignIDFromURL(t *testing.T) {
	cases := map[string]string{
		"https://labs.google.com/pomelli/campaigns/aSJXbgrgYp8fxhxdrz4_2f":                        "aSJXbgrgYp8fxhxdrz4_2f",
		"https://labs.google.com/u/1/pomelli/campaigns/camp123/cr456":                             "camp123",
		"https://labs.google.com/u/0/pomelli/campaigns":                                           "",
		"https://labs.google.com/u/0/pomelli/campaigns/new":                                       "",
		"https://labs.google.com/u/0/pomelli/photoshoot":                                          "",
		"https://example.com/pomelli/campaigns/evil":                                              "",
	}
	for raw, want := range cases {
		if got := ExtractCampaignIDFromURL(raw); got != want {
			t.Errorf("ExtractCampaignIDFromURL(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestFilterCampaignDOMImagesExcludesProfileAndSidebar(t *testing.T) {
	// Reproduces sakara-cherry incident: 3 unrelated Business Profile images + sidebar avatar + 4 campaign renders.
	imgs := []DOMImageInfo{
		{Src: "https://labs.google.com/pomelli_downloads/accounts/acct1/resources/prof1?authuser=0", Alt: "Business Profile Image", Width: 1200, Height: 1500, InSidebar: false},
		{Src: "https://labs.google.com/pomelli_downloads/accounts/acct1/resources/prof2?authuser=0", Alt: "Business Profile Image", Width: 1200, Height: 1200, InSidebar: false},
		{Src: "https://labs.google.com/pomelli_downloads/accounts/acct1/resources/prof3?authuser=0", Alt: "Business Profile Image", Width: 1600, Height: 1871, InSidebar: false},
		{Src: "https://lh3.googleusercontent.com/avatar.png", Alt: "Marketing image", Width: 256, Height: 256, InSidebar: true},
		{Src: "https://labs.google.com/pomelli_downloads/accounts/acct1/resources/cr1?authuser=0", Alt: "Marketing image", Width: 1080, Height: 1350, InSidebar: false},
		{Src: "https://labs.google.com/pomelli_downloads/accounts/acct1/resources/cr2?authuser=0", Alt: "Marketing image", Width: 1080, Height: 1350, InSidebar: false},
		{Src: "https://labs.google.com/pomelli_downloads/accounts/acct1/resources/cr3?authuser=0", Alt: "Marketing image", Width: 1080, Height: 1350, InSidebar: false},
		{Src: "https://labs.google.com/pomelli_downloads/accounts/acct1/resources/cr4?authuser=0", Alt: "Marketing image", Width: 1080, Height: 1350, InSidebar: false},
	}
	got := FilterCampaignDOMImages(imgs, 200)
	if len(got) != 4 {
		t.Fatalf("expected exactly 4 campaign creatives, got %d: %+v", len(got), got)
	}
	for i, img := range got {
		if !strings.Contains(img.Src, "/resources/cr") {
			t.Errorf("filtered[%d] should be a campaign creative, got %q", i, img.Src)
		}
	}
}

func makeTestPNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	im.Set(0, 0, c)
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestSaveCampaignPacketAssetsDeterministicAndManifest(t *testing.T) {
	png1 := makeTestPNG(t, 108, 135, color.RGBA{R: 10, G: 20, B: 30, A: 255})
	png2 := makeTestPNG(t, 108, 192, color.RGBA{R: 40, G: 50, B: 60, A: 255})

	pkt := CampaignPacket{
		Source:       "rpc",
		Account:      0,
		AccountEmail: "brand@example.test",
		BusinessName: "Example Brand",
		CampaignID:   "camp_xyz",
		CampaignURL:  "https://labs.google.com/pomelli/campaigns/camp_xyz",
		Brief:        "Launch campaign",
		State:        "ready",
		Creatives: []CampaignCreative{
			{Index: 0, CreativeID: "crA123", State: "ready", Headline: "Head 1", Caption: "Cap 1", CTA: "Shop", ImageURL: "https://img/1"},
			{Index: 1, CreativeID: "crB456", State: "ready", Headline: "Head 2", Caption: "Cap 2", CTA: "Try", ImageURL: "https://img/2"},
		},
	}
	fetcher := func(src string) ([]byte, string, error) {
		if src == "https://img/1" {
			return png1, "image/png", nil
		}
		return png2, "image/png", nil
	}

	dir1 := t.TempDir()
	res1, err := SaveCampaignPacketAssets(dir1, pkt, 100, fetcher)
	if err != nil {
		t.Fatalf("SaveCampaignPacketAssets run 1: %v", err)
	}
	dir2 := t.TempDir()
	res2, err := SaveCampaignPacketAssets(dir2, pkt, 100, fetcher)
	if err != nil {
		t.Fatalf("SaveCampaignPacketAssets run 2: %v", err)
	}

	if res1.Count != 2 || res2.Count != 2 {
		t.Fatalf("expected 2 files per run, got %d and %d", res1.Count, res2.Count)
	}
	for i := 0; i < 2; i++ {
		if filepath.Base(res1.Files[i]) != filepath.Base(res2.Files[i]) {
			t.Errorf("non-deterministic filename[%d]: %q vs %q", i, filepath.Base(res1.Files[i]), filepath.Base(res2.Files[i]))
		}
		if res1.Creatives[i].SHA256 != res2.Creatives[i].SHA256 {
			t.Errorf("hash mismatch[%d]: %q vs %q", i, res1.Creatives[i].SHA256, res2.Creatives[i].SHA256)
		}
	}

	if res1.Creatives[0].AspectRatio != "4:5" || res1.Creatives[1].AspectRatio != "9:16" {
		t.Errorf("unexpected aspect ratios: %q, %q", res1.Creatives[0].AspectRatio, res1.Creatives[1].AspectRatio)
	}

	manifestRaw, err := os.ReadFile(res1.ManifestPath)
	if err != nil {
		t.Fatalf("read manifest.json: %v", err)
	}
	var decoded CampaignPacket
	if err := json.Unmarshal(manifestRaw, &decoded); err != nil {
		t.Fatalf("unmarshal manifest.json: %v", err)
	}
	if decoded.Source != "rpc" || decoded.BusinessName != "Example Brand" || decoded.AccountEmail != "brand@example.test" || len(decoded.Creatives) != 2 {
		t.Fatalf("unexpected manifest contents: %+v", decoded)
	}
	if decoded.Creatives[0].Caption != "Cap 1" || decoded.Creatives[0].Width != 108 || decoded.Creatives[0].Height != 135 {
		t.Fatalf("unexpected manifest creative[0]: %+v", decoded.Creatives[0])
	}

	// Duplicate image bytes must deduplicate files on disk while preserving both creative records in manifest.json.
	dupPkt := pkt
	dupDir := t.TempDir()
	dupRes, err := SaveCampaignPacketAssets(dupDir, dupPkt, 100, func(_ string) ([]byte, string, error) {
		return png1, "image/png", nil
	})
	if err != nil {
		t.Fatalf("SaveCampaignPacketAssets duplicate bytes: %v", err)
	}
	if dupRes.Count != 1 || len(dupRes.Creatives) != 2 {
		t.Fatalf("expected 1 file and 2 manifest creatives on duplicate bytes, got count=%d creatives=%d", dupRes.Count, len(dupRes.Creatives))
	}
	if dupRes.Creatives[1].FilePath != dupRes.Creatives[0].FilePath || dupRes.Creatives[1].Caption != "Cap 2" {
		t.Fatalf("second creative should share file path and keep its own caption: %+v", dupRes.Creatives[1])
	}

	// Higher minPx threshold filters out smaller images in RPC downloads too.
	minDir := t.TempDir()
	minRes, err := SaveCampaignPacketAssets(minDir, pkt, 200, fetcher)
	if err != nil {
		t.Fatalf("SaveCampaignPacketAssets minPx filter: %v", err)
	}
	if minRes.Count != 0 {
		t.Fatalf("expected 0 files when 108px images are below minPx=200, got %d", minRes.Count)
	}
}

func TestAssembleCampaignPacketFallsBackToDOMOnDroppedChildRPCs(t *testing.T) {
	// Partial capture: parent campaign has 2 child IDs, 1 child RPC arrived and 1 dropped while
	// BOTH Marketing images are visible in the DOM -> must fall back to DOM so asset #2 isn't omitted.
	calls := []CapturedRPC{
		{Method: "GetBusiness", Status: 200, Body: json.RawMessage(`[["biz_123456","acct_123456",6,"1","2",["Acme","Overview"]]]`)},
		{Method: "GetBusinessItems", Status: 200, Body: json.RawMessage(`[[
			["biz_123456","camp_123456",2,"1","2",[null,null,null,null,null,null,null,null,null,null,["Brief",["cr_a11111","cr_b22222"]]]],
			["biz_123456","cr_a11111",4,"1","2",["Head 1",null,null,null,null,null,null,null,null,null,null,[[["ver_111111",2,"Cap 1","p","1","2","3",null,null,[null,null,["Head 1"],["Cap 1"],["Go"],null,null,["res_111111","image/png"]]]]]]]
		]]`)},
	}
	domImgs := []DOMImageInfo{
		{Src: "https://labs.google.com/pomelli_downloads/accounts/acct_123456/resources/res_111111?authuser=0", Alt: "Marketing image", Width: 1080, Height: 1920},
		{Src: "https://labs.google.com/pomelli_downloads/accounts/acct_123456/resources/res_222222?authuser=0", Alt: "Marketing image", Width: 1080, Height: 1920},
	}
	pkt := AssembleCampaignPacket(0, "a@b.test", "https://labs.google.com/pomelli/campaigns/camp_123456", "camp_123456", false, false, "", false, calls, false, nil, domImgs)
	if pkt.Source != "dom" || pkt.State != "ready" || len(pkt.Creatives) != 2 {
		t.Fatalf("expected DOM fallback with 2 ready creatives when 1 of 2 child RPCs dropped, got source=%s state=%s n=%d", pkt.Source, pkt.State, len(pkt.Creatives))
	}
	if pkt.BusinessName != "Acme" || pkt.Brief != "Brief" {
		t.Fatalf("expected parent metadata preserved on DOM fallback, got business=%q brief=%q", pkt.BusinessName, pkt.Brief)
	}

	// Campaign with 0 linked creative IDs still preserves parent metadata on DOM fallback (S11).
	emptyCalls := []CapturedRPC{
		{Method: "GetBusiness", Status: 200, Body: json.RawMessage(`[["biz_123456","acct_123456",6,"1","2",["Acme","Overview"]]]`)},
		{Method: "GetBusinessItems", Status: 200, Body: json.RawMessage(`[[["biz_123456","camp_empty1",2,"1","2",[null,null,null,null,null,null,null,null,null,null,["Empty brief",[],null,null,null,null,null,null,null,null,null,null,null,null,null,null,null,null,null,["Empty Title","Empty Summary"]]]]]]`)},
	}
	emptyPkt := AssembleCampaignPacket(0, "a@b.test", "https://labs.google.com/pomelli/campaigns/camp_empty1", "camp_empty1", false, false, "", false, emptyCalls, false, nil, nil)
	if emptyPkt.BusinessName != "Acme" || emptyPkt.Title != "Empty Title" || emptyPkt.Brief != "Empty brief" {
		t.Fatalf("expected parent metadata preserved when campaign has 0 creative IDs: %+v", emptyPkt)
	}
}

func TestNormalizeRPCResponseBody(t *testing.T) {
	// Plain JSON
	if b, err := NormalizeRPCResponseBody(`[1,2,3]`, false); err != nil || string(b) != `[1,2,3]` {
		t.Errorf("plain json failed: %q %v", string(b), err)
	}
	// XSSI prefix
	if b, err := NormalizeRPCResponseBody(")]}'\n[1,2]", false); err != nil || string(b) != `[1,2]` {
		t.Errorf("xssi json failed: %q %v", string(b), err)
	}
	// Base64-encoded body (X-Goog-Encode-Response-If-Executable)
	inner := base64.StdEncoding.EncodeToString([]byte(`["ok",42]`))
	if b, err := NormalizeRPCResponseBody(inner, false); err != nil || string(b) != `["ok",42]` {
		t.Errorf("inner base64 failed: %q %v", string(b), err)
	}
	// CDP base64Encoded=true wrapping inner base64
	outer := base64.StdEncoding.EncodeToString([]byte(inner))
	if b, err := NormalizeRPCResponseBody(outer, true); err != nil || string(b) != `["ok",42]` {
		t.Errorf("double base64 failed: %q %v", string(b), err)
	}
}
