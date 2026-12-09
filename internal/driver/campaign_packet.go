package driver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/ricotrevisan/pomelli-mcp/internal/sage"
)

// DisableRPCFromEnv reports whether passive RPC capture is disabled (for testing DOM fallback).
func DisableRPCFromEnv() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("POMELLI_DISABLE_RPC")))
	return v == "1" || v == "true" || v == "yes"
}

// GetCampaignOptions configures GetCampaign.
type GetCampaignOptions struct {
	CampaignURL string
	DisableRPC  bool
	Settle      time.Duration
}

// CampaignCreative holds structured metadata (and optional downloaded file info) for one creative.
type CampaignCreative struct {
	Index                int    `json:"index"`
	CreativeID           string `json:"creative_id,omitempty"`
	CardURL              string `json:"card_url,omitempty"`
	State                string `json:"state"` // ready | generating | failed
	Headline             string `json:"headline,omitempty"`
	Caption              string `json:"caption,omitempty"`
	CTA                  string `json:"cta,omitempty"`
	ImagePrompt          string `json:"image_prompt,omitempty"`
	ResourceID           string `json:"resource_id,omitempty"`
	ImageURL             string `json:"image_url,omitempty"`
	BackgroundResourceID string `json:"background_resource_id,omitempty"`
	BackgroundURL        string `json:"background_url,omitempty"`
	Width                int    `json:"width,omitempty"`
	Height               int    `json:"height,omitempty"`
	AspectRatio          string `json:"aspect_ratio,omitempty"`
	FilePath             string `json:"file_path,omitempty"`
	SHA256               string `json:"sha256,omitempty"`
	MIME                 string `json:"mime,omitempty"`
	Bytes                int    `json:"bytes,omitempty"`
}

// CampaignPacket is the structured campaign payload returned by GetCampaign and written to manifest.json.
type CampaignPacket struct {
	Source            string             `json:"source"` // rpc | dom
	GeneratedAt       string             `json:"generated_at,omitempty"`
	Account           int                `json:"account"`
	AccountEmail      string             `json:"account_email,omitempty"`
	AccountID         string             `json:"account_id,omitempty"`
	BusinessID        string             `json:"business_id,omitempty"`
	BusinessName      string             `json:"business_name,omitempty"`
	CampaignID        string             `json:"campaign_id,omitempty"`
	CampaignURL       string             `json:"campaign_url,omitempty"`
	Title             string             `json:"title,omitempty"`
	Summary           string             `json:"summary,omitempty"`
	Brief             string             `json:"brief,omitempty"`
	State             string             `json:"state"` // ready | generating | failed
	CatalogGenerating bool               `json:"catalog_generating,omitempty"`
	Creatives         []CampaignCreative `json:"creatives"`
	Warnings          []string           `json:"warnings,omitempty"`
}

// DOMImageInfo describes one visible <img> element returned by listImagesJS.
type DOMImageInfo struct {
	Src       string `json:"src"`
	Alt       string `json:"alt"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	InSidebar bool   `json:"in_sidebar"`
}

var pomelliResourceIDRe = regexp.MustCompile(`/pomelli_downloads/accounts/([^/]+)/resources/([^/?#]+)`)

// ExtractResourceFromDownloadURL extracts (accountID, resourceID) from a Pomelli download URL.
func ExtractResourceFromDownloadURL(rawURL string) (string, string, bool) {
	m := pomelliResourceIDRe.FindStringSubmatch(rawURL)
	if len(m) != 3 {
		return "", "", false
	}
	return m[1], m[2], true
}

// FilterCampaignDOMImages filters visible DOM images strictly to positive campaign renders
// (alt="Marketing image" outside navigation/sidebar chrome and >= minPx).
func FilterCampaignDOMImages(imgs []DOMImageInfo, minPx int) []DOMImageInfo {
	if minPx <= 0 {
		minPx = 200
	}
	var marketing []DOMImageInfo
	seen := make(map[string]bool)
	for _, img := range imgs {
		if img.Src == "" || img.InSidebar || img.Width < minPx || img.Height < minPx {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(img.Alt), "Marketing image") {
			if !seen[img.Src] {
				seen[img.Src] = true
				marketing = append(marketing, img)
			}
		}
	}
	return marketing
}

// FormatAspectRatio converts pixel dimensions to a concise ratio label (e.g. "9:16", "4:5", "1:1").
func FormatAspectRatio(w, h int) string {
	if w <= 0 || h <= 0 {
		return ""
	}
	g := gcdInt(w, h)
	rw, rh := w/g, h/g
	// Map near-exact common social aspect ratios cleanly.
	ratio := float64(w) / float64(h)
	switch {
	case absFloat(ratio-9.0/16.0) < 0.02:
		return "9:16"
	case absFloat(ratio-4.0/5.0) < 0.02:
		return "4:5"
	case absFloat(ratio-1.0) < 0.02:
		return "1:1"
	case absFloat(ratio-16.0/9.0) < 0.02:
		return "16:9"
	default:
		return fmt.Sprintf("%d:%d", rw, rh)
	}
}

func gcdInt(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	if a <= 0 {
		return 1
	}
	return a
}

func absFloat(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func decodeImageDimensions(raw []byte) (int, int) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return 0, 0
	}
	return cfg.Width, cfg.Height
}

func listDOMImagesOnPage(p *rod.Page, minPx int) ([]DOMImageInfo, error) {
	if minPx <= 0 {
		minPx = 200
	}
	v, err := p.Eval(listImagesJS, minPx)
	if err != nil {
		return nil, fmt.Errorf("list DOM images: %w", err)
	}
	raw, err := json.Marshal(v.Value.Val())
	if err != nil {
		return nil, err
	}
	var imgs []DOMImageInfo
	if err := json.Unmarshal(raw, &imgs); err != nil {
		return nil, err
	}
	return imgs, nil
}

func sanitizeFilenamePart(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	out := b.String()
	if len(out) > 32 {
		out = out[:32]
	}
	return out
}

// DeterministicCreativeFilename returns a repeatable filename for a creative asset so
// repeated downloads of the same campaign produce identical filenames.
func DeterministicCreativeFilename(index int, creativeID, sha256Hex, ext string) string {
	shortHash := sha256Hex
	if len(shortHash) > 8 {
		shortHash = shortHash[:8]
	}
	cleanID := sanitizeFilenamePart(creativeID)
	if cleanID != "" {
		return fmt.Sprintf("creative-%02d-%s-%s%s", index+1, cleanID, shortHash, ext)
	}
	return fmt.Sprintf("creative-%02d-%s%s", index+1, shortHash, ext)
}

func capturedToSagePayloads(calls []CapturedRPC) []sage.RPCPayload {
	payloads := make([]sage.RPCPayload, 0, len(calls))
	for _, call := range calls {
		payloads = append(payloads, sage.RPCPayload{
			Method: call.Method,
			Status: call.Status,
			Body:   call.Body,
			Error:  call.Error,
		})
	}
	return payloads
}

// AssembleCampaignPacket combines decoded passive RPC data with scoped DOM campaign images.
// If RPC captured the parent campaign but dropped child creative payloads while visible
// campaign renders exist in the DOM, it falls back to source="dom" so downloads still succeed.
func AssembleCampaignPacket(
	account int,
	accountEmail, curURL, campID string,
	catalogGen, failedBanner bool,
	failureMsg string,
	isBusy bool,
	calls []CapturedRPC,
	disableRPC bool,
	captureErr error,
	campDOMImgs []DOMImageInfo,
) CampaignPacket {
	domByResID := make(map[string]DOMImageInfo, len(campDOMImgs))
	for _, img := range campDOMImgs {
		if _, rid, ok := ExtractResourceFromDownloadURL(img.Src); ok {
			domByResID[rid] = img
		}
	}

	pkt := CampaignPacket{
		GeneratedAt:       time.Now().UTC().Format(time.RFC3339),
		Account:           account,
		AccountEmail:      accountEmail,
		CampaignID:        campID,
		CampaignURL:       curURL,
		CatalogGenerating: catalogGen,
		Creatives:         []CampaignCreative{},
	}
	if captureErr != nil {
		pkt.Warnings = append(pkt.Warnings, fmt.Sprintf("passive RPC capture failed (falling back to DOM): %v", captureErr))
	}

	if !disableRPC && len(calls) > 0 {
		snap := sage.DecodeSnapshot(capturedToSagePayloads(calls))
		if view, ok := sage.BuildCampaignView(snap, campID, account); ok {
			// Always preserve decoded parent campaign metadata even when creative source falls back to DOM.
			pkt.AccountID = view.AccountID
			pkt.BusinessID = view.BusinessID
			pkt.BusinessName = view.BusinessName
			if view.CampaignID != "" {
				pkt.CampaignID = view.CampaignID
			}
			if view.CampaignURL != "" {
				pkt.CampaignURL = view.CampaignURL
			}
			pkt.Title = view.Title
			pkt.Summary = view.Summary
			pkt.Brief = view.Brief
			pkt.Warnings = append(pkt.Warnings, view.Warnings...)

			resolvedResIDs := make(map[string]bool, len(view.Creatives))
			resolvedURLs := make(map[string]bool, len(view.Creatives))
			creatives := make([]CampaignCreative, 0, len(view.Creatives))
			for _, cr := range view.Creatives {
				item := CampaignCreative{
					Index:                cr.Index,
					CreativeID:           cr.CreativeID,
					CardURL:              cr.CardURL,
					State:                cr.State,
					Headline:             cr.Headline,
					Caption:              cr.Caption,
					CTA:                  cr.CTA,
					ImagePrompt:          cr.ImagePrompt,
					ResourceID:           cr.ResourceID,
					MIME:                 cr.MIME,
					ImageURL:             cr.ImageURL,
					BackgroundResourceID: cr.BackgroundResourceID,
					BackgroundURL:        cr.BackgroundURL,
				}
				if domImg, found := domByResID[cr.ResourceID]; found {
					item.Width = domImg.Width
					item.Height = domImg.Height
					item.AspectRatio = FormatAspectRatio(domImg.Width, domImg.Height)
					if item.ImageURL == "" {
						item.ImageURL = domImg.Src
					}
				}
				if item.ResourceID != "" && item.ImageURL != "" {
					resolvedResIDs[item.ResourceID] = true
				}
				if item.ImageURL != "" {
					resolvedURLs[item.ImageURL] = true
				}
				creatives = append(creatives, item)
			}

			// Check whether every visible scoped DOM campaign render is accounted for by the RPC view.
			// If any visible DOM render is missing from RPC (e.g., 1 of 4 child creative RPCs dropped),
			// fall back to scoped DOM renders so downloads never silently omit rendered creatives.
			unaccountedDOM := false
			for _, domImg := range campDOMImgs {
				_, rid, hasRID := ExtractResourceFromDownloadURL(domImg.Src)
				if (hasRID && resolvedResIDs[rid]) || resolvedURLs[domImg.Src] {
					continue
				}
				unaccountedDOM = true
				break
			}

			if len(creatives) > 0 && !unaccountedDOM {
				pkt.Source = "rpc"
				pkt.State = view.State
				pkt.Creatives = creatives
				if failedBanner && pkt.State != sage.StateReady {
					pkt.State = sage.StateFailed
					if failureMsg != "" {
						pkt.Warnings = append(pkt.Warnings, failureMsg)
					}
				}
				return pkt
			}
			if unaccountedDOM {
				pkt.Warnings = append(pkt.Warnings, "one or more visible campaign renders were missing from captured RPC payloads; falling back to scoped DOM renders")
			}
		} else if snap != nil && len(snap.Warnings) > 0 {
			pkt.Warnings = append(pkt.Warnings, snap.Warnings...)
		}
	}

	// Graceful DOM fallback (used when RPC is disabled, unavailable, or missing child responses).
	pkt.Source = "dom"
	for idx, img := range campDOMImgs {
		acctID, resID, _ := ExtractResourceFromDownloadURL(img.Src)
		if pkt.AccountID == "" && acctID != "" {
			pkt.AccountID = acctID
		}
		pkt.Creatives = append(pkt.Creatives, CampaignCreative{
			Index:       idx,
			State:       sage.StateReady,
			ResourceID:  resID,
			ImageURL:    img.Src,
			Width:       img.Width,
			Height:      img.Height,
			AspectRatio: FormatAspectRatio(img.Width, img.Height),
		})
	}
	switch {
	case failedBanner && len(pkt.Creatives) == 0:
		pkt.State = sage.StateFailed
		if failureMsg != "" {
			pkt.Warnings = append(pkt.Warnings, failureMsg)
		}
	case len(pkt.Creatives) > 0 && !isBusy:
		pkt.State = sage.StateReady
	default:
		pkt.State = sage.StateGenerating
	}
	return pkt
}

func (c *Client) inspectCampaignOnPage(ctx context.Context, p *rod.Page, account int, targetURL, expectedCampID string, minPx int, disableRPC bool, settle time.Duration) (CampaignPacket, error) {
	if settle <= 0 {
		settle = 4 * time.Second
	}
	if minPx <= 0 {
		minPx = 200
	}

	var calls []CapturedRPC
	var captureErr error
	if !disableRPC {
		calls, captureErr = captureLabsSageOnPage(ctx, p, targetURL, true, settle)
		if captureErr != nil && targetURL != "" {
			// Ensure navigation still occurs if CDP Network.enable failed before Navigate.
			if navErr := p.Navigate(targetURL); navErr != nil {
				return CampaignPacket{}, fmt.Errorf("navigate to %s after capture error (%v): %w", targetURL, captureErr, navErr)
			}
			_ = p.WaitLoad()
			waitForHydration(ctx, p, 8*time.Second)
		}
	} else if targetURL != "" {
		if err := p.Navigate(targetURL); err != nil {
			return CampaignPacket{}, fmt.Errorf("navigate to %s: %w", targetURL, err)
		}
		_ = p.WaitLoad()
		waitForHydration(ctx, p, 8*time.Second)
		if err := sleepCtx(ctx, 1*time.Second); err != nil {
			return CampaignPacket{}, err
		}
	}

	if err := assertPageAccount(p, account); err != nil {
		return CampaignPacket{}, err
	}

	curURL, _, err := pageURLAndTitle(p)
	if err != nil {
		return CampaignPacket{}, err
	}
	campID := ExtractCampaignIDFromURL(curURL)
	if campID == "" {
		return CampaignPacket{}, fmt.Errorf("page landed on %q instead of a campaign route (/pomelli/campaigns/<id>)", curURL)
	}
	if expectedCampID != "" && campID != expectedCampID {
		return CampaignPacket{}, fmt.Errorf("requested campaign %q but landed on campaign %q (%s)", expectedCampID, campID, curURL)
	}

	email := pageAccountEmail(p)
	catalogGen := sidebarCatalogGenerating(p)
	failedBanner, failureMsg := detectFailureBannerOnPage(p)
	allDOMImgs, _ := listDOMImagesOnPage(p, minPx)
	campDOMImgs := FilterCampaignDOMImages(allDOMImgs, minPx)
	busyVal, _ := p.Eval(busyCheckJS, DefaultBusyPhrases, false)
	isBusy := busyVal != nil && busyVal.Value.Bool()

	return AssembleCampaignPacket(
		account, email, curURL, campID,
		catalogGen, failedBanner, failureMsg, isBusy,
		calls, disableRPC, captureErr, campDOMImgs,
	), nil
}

// GetCampaign inspects a Pomelli campaign via passive LabsSageService RPC capture
// (falling back to scoped DOM inspection) and returns structured state + per-creative metadata.
func (c *Client) GetCampaign(ctx context.Context, opts GetCampaignOptions) (CampaignPacket, error) {
	targetAccount, err := c.resolveAccount(ctx)
	if err != nil {
		return CampaignPacket{}, err
	}
	targetURL := strings.TrimSpace(opts.CampaignURL)
	var expectedCampID string
	if targetURL != "" {
		safeURL, err := ValidatePomelliURL(targetURL, c.cfg.AllowAnyURL)
		if err != nil {
			return CampaignPacket{}, err
		}
		expectedCampID = ExtractCampaignIDFromURL(safeURL)
		if expectedCampID == "" {
			return CampaignPacket{}, fmt.Errorf("campaign_url %q must point to a specific campaign (/pomelli/campaigns/<id>)", targetURL)
		}
		explicitAcct, hasExplicit := AccountFromContext(ctx)
		targetAccount, targetURL, err = ResolveGotoTarget(safeURL, c.cfg.Account, explicitAcct, hasExplicit)
		if err != nil {
			return CampaignPacket{}, err
		}
	}

	disableRPC := opts.DisableRPC || DisableRPCFromEnv()
	var pkt CampaignPacket
	err = c.withAccountPage(ctx, targetAccount, func(p *rod.Page) error {
		if targetURL == "" {
			curURL, _, err := pageURLAndTitle(p)
			if err != nil {
				return err
			}
			expectedCampID = ExtractCampaignIDFromURL(curURL)
			if expectedCampID == "" {
				return fmt.Errorf("current page %q is not a campaign page; pass campaign_url (https://labs.google.com/pomelli/campaigns/<id>)", curURL)
			}
			targetURL = curURL
		}
		pRes, err := c.inspectCampaignOnPage(ctx, p, targetAccount, targetURL, expectedCampID, 200, disableRPC, opts.Settle)
		if err != nil {
			return err
		}
		pkt = pRes
		return nil
	})
	return pkt, err
}

// SaveCampaignPacketAssets downloads each ready creative in pkt into outDir with deterministic
// filenames, enforces minPx, deduplicates identical files while preserving all creative
// records in manifest.json, and writes <outDir>/manifest.json.
func SaveCampaignPacketAssets(outDir string, pkt CampaignPacket, minPx int, fetch func(src string) ([]byte, string, error)) (DownloadResult, error) {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return DownloadResult{}, fmt.Errorf("create output directory %q: %w", outDir, err)
	}
	res := DownloadResult{
		Source:       pkt.Source,
		CampaignID:   pkt.CampaignID,
		CampaignURL:  pkt.CampaignURL,
		BusinessName: pkt.BusinessName,
		AccountEmail: pkt.AccountEmail,
		Files:        []string{},
		Errors:       []string{},
		Creatives:    make([]CampaignCreative, 0, len(pkt.Creatives)),
	}

	hashToPath := make(map[string]string)
	for i := range pkt.Creatives {
		cr := pkt.Creatives[i]
		if cr.ImageURL == "" {
			res.Creatives = append(res.Creatives, cr)
			if cr.State == sage.StateReady {
				res.Errors = append(res.Errors, fmt.Sprintf("FAIL creative[%d] (%s): missing image_url", i, cr.CreativeID))
			}
			continue
		}
		raw, ct, err := fetch(cr.ImageURL)
		if err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("FAIL creative[%d] %s: %v", i, truncate(cr.ImageURL, 80), err))
			res.Creatives = append(res.Creatives, cr)
			continue
		}

		if w, h := decodeImageDimensions(raw); w > 0 && h > 0 {
			cr.Width = w
			cr.Height = h
			cr.AspectRatio = FormatAspectRatio(w, h)
		}
		if minPx > 0 && cr.Width > 0 && cr.Height > 0 && (cr.Width < minPx || cr.Height < minPx) {
			res.Creatives = append(res.Creatives, cr)
			continue
		}

		sum := sha256.Sum256(raw)
		digest := hex.EncodeToString(sum[:])
		if ct == "" && cr.MIME != "" {
			ct = cr.MIME
		}
		cr.SHA256 = digest
		cr.MIME = strings.TrimSpace(strings.Split(ct, ";")[0])
		cr.Bytes = len(raw)

		if existingPath, dup := hashToPath[digest]; dup {
			cr.FilePath = existingPath
			res.Creatives = append(res.Creatives, cr)
			continue
		}

		ext := ExtForContentType(ct)
		fileName := DeterministicCreativeFilename(cr.Index, cr.CreativeID, digest, ext)
		dest := filepath.Join(outDir, fileName)
		if err := os.WriteFile(dest, raw, 0o644); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("FAIL write %s: %v", dest, err))
			res.Creatives = append(res.Creatives, cr)
			continue
		}
		hashToPath[digest] = dest
		cr.FilePath = dest
		res.Files = append(res.Files, dest)
		res.Creatives = append(res.Creatives, cr)
	}

	pkt.Creatives = res.Creatives
	manifestPath := filepath.Join(outDir, "manifest.json")
	manifestBytes, err := json.MarshalIndent(pkt, "", "  ")
	if err != nil {
		return res, fmt.Errorf("marshal manifest.json: %w", err)
	}
	if err := os.WriteFile(manifestPath, manifestBytes, 0o644); err != nil {
		return res, fmt.Errorf("write %s: %w", manifestPath, err)
	}
	res.Count = len(res.Files)
	res.ManifestPath = manifestPath
	return res, nil
}

// RunDeepCanary executes a zero-quota passive RPC capture on /pomelli/campaigns
// and validates internal/sage decoder invariants for `pomelli-mcp doctor --deep`.
func (c *Client) RunDeepCanary(ctx context.Context) (sage.CanaryReport, error) {
	account, err := c.resolveAccount(ctx)
	if err != nil {
		return sage.CanaryReport{}, err
	}
	var report sage.CanaryReport
	err = c.withAccountPage(ctx, account, func(p *rod.Page) error {
		calls, err := captureLabsSageOnPage(ctx, p, PomelliURL(account, "campaigns"), true, 4*time.Second)
		if err != nil {
			return err
		}
		snap := sage.DecodeSnapshot(capturedToSagePayloads(calls))
		report = sage.ValidateCanary(snap)
		return nil
	})
	return report, err
}

// DownloadOptions configures DownloadAssets.
type DownloadOptions struct {
	OutDir      string
	MinPx       int
	CampaignURL string
	DisableRPC  bool
}

// DownloadAssets downloads generated assets to outDir.
// When campaign_url is given (or the current tab is a campaign page), it builds a
// strictly campaign-scoped Campaign Packet (filtering out brand-profile/sidebar images),
// writes deterministic filenames, and outputs <outDir>/manifest.json.
func (c *Client) DownloadAssets(ctx context.Context, opts DownloadOptions) (DownloadResult, error) {
	if opts.MinPx <= 0 {
		opts.MinPx = 200
	}
	outDir := strings.TrimSpace(opts.OutDir)
	if outDir == "" {
		outDir = "downloads"
	}
	targetAccount, err := c.resolveAccount(ctx)
	if err != nil {
		return DownloadResult{}, err
	}
	targetURL := strings.TrimSpace(opts.CampaignURL)
	var expectedCampID string
	if targetURL != "" {
		safeURL, err := ValidatePomelliURL(targetURL, c.cfg.AllowAnyURL)
		if err != nil {
			return DownloadResult{}, err
		}
		expectedCampID = ExtractCampaignIDFromURL(safeURL)
		if expectedCampID == "" {
			return DownloadResult{}, fmt.Errorf("campaign_url %q must point to a specific campaign (/pomelli/campaigns/<id>)", targetURL)
		}
		explicitAcct, hasExplicit := AccountFromContext(ctx)
		targetAccount, targetURL, err = ResolveGotoTarget(safeURL, c.cfg.Account, explicitAcct, hasExplicit)
		if err != nil {
			return DownloadResult{}, err
		}
	}

	disableRPC := opts.DisableRPC || DisableRPCFromEnv()
	httpClient := &http.Client{Timeout: 30 * time.Second}
	var res DownloadResult

	err = c.withAccountPage(ctx, targetAccount, func(p *rod.Page) error {
		curURL, _, err := pageURLAndTitle(p)
		if err != nil {
			return err
		}
		curCampID := ExtractCampaignIDFromURL(curURL)
		isCampaign := targetURL != "" || curCampID != ""
		if isCampaign {
			navURL := targetURL
			expID := expectedCampID
			if navURL == "" {
				navURL = curURL
				expID = curCampID
			}
			pkt, err := c.inspectCampaignOnPage(ctx, p, targetAccount, navURL, expID, opts.MinPx, disableRPC, 4*time.Second)
			if err != nil {
				return err
			}
			r, err := SaveCampaignPacketAssets(outDir, pkt, opts.MinPx, func(src string) ([]byte, string, error) {
				return fetchImageBytes(ctx, p, httpClient, src)
			})
			if err != nil {
				return err
			}
			res = r
			return nil
		}

		// Non-campaign page (e.g. Photoshoot / Business DNA): still exclude sidebar/header images
		// and write a lightweight DOM manifest.json.
		allImgs, err := listDOMImagesOnPage(p, opts.MinPx)
		if err != nil {
			return err
		}
		var urls []string
		for _, img := range allImgs {
			if img.InSidebar || img.Src == "" {
				continue
			}
			urls = append(urls, img.Src)
		}
		r, err := SaveImages(outDir, urls, func(src string) ([]byte, string, error) {
			return fetchImageBytes(ctx, p, httpClient, src)
		})
		if err != nil {
			return err
		}
		r.Source = "dom"
		r.AccountEmail = pageAccountEmail(p)
		res = r
		return nil
	})
	return res, err
}
