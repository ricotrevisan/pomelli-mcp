package driver

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-rod/rod"
)

// DownloadResult summarizes downloaded images, optional Campaign Packet metadata, and any per-asset errors.
type DownloadResult struct {
	Count        int                `json:"count"`
	Source       string             `json:"source,omitempty"` // rpc | dom
	ManifestPath string             `json:"manifest_path,omitempty"`
	CampaignID   string             `json:"campaign_id,omitempty"`
	CampaignURL  string             `json:"campaign_url,omitempty"`
	BusinessName string             `json:"business_name,omitempty"`
	AccountEmail string             `json:"account_email,omitempty"`
	Files        []string           `json:"files"`
	Creatives    []CampaignCreative `json:"creatives,omitempty"`
	Errors       []string           `json:"errors"`
}

var mimeToExt = map[string]string{
	"image/png":     ".png",
	"image/jpeg":    ".jpg",
	"image/jpg":     ".jpg",
	"image/webp":    ".webp",
	"image/avif":    ".avif",
	"image/gif":     ".gif",
	"image/svg+xml": ".svg",
}

// ExtForContentType returns a file extension for an HTTP Content-Type header.
func ExtForContentType(contentType string) string {
	ct := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	if ext, ok := mimeToExt[ct]; ok {
		return ext
	}
	return ".jpg"
}

// DecodeDataURL decodes a data: URL into raw bytes and its MIME type.
func DecodeDataURL(src string) ([]byte, string, error) {
	if !strings.HasPrefix(src, "data:") {
		return nil, "", errors.New("not a data URL")
	}
	header, payload, ok := strings.Cut(src[5:], ",")
	if !ok || payload == "" {
		return nil, "", errors.New("malformed data URL")
	}
	parts := strings.Split(header, ";")
	mime := strings.ToLower(strings.TrimSpace(parts[0]))
	if mime == "" {
		mime = "image/png"
	}
	isB64 := false
	for _, p := range parts[1:] {
		if strings.EqualFold(strings.TrimSpace(p), "base64") {
			isB64 = true
			break
		}
	}
	if isB64 {
		raw, err := base64.StdEncoding.DecodeString(payload)
		if err != nil {
			return nil, "", fmt.Errorf("decode base64 data URL: %w", err)
		}
		return raw, mime, nil
	}
	return []byte(payload), mime, nil
}

type inPageFetchResp struct {
	OK          bool   `json:"ok"`
	Status      int    `json:"status"`
	ContentType string `json:"contentType"`
	B64         string `json:"b64"`
}

func fetchInPage(p *rod.Page, src string) ([]byte, string, error) {
	v, err := p.Eval(fetchInPageJS, src)
	if err != nil {
		return nil, "", err
	}
	var out inPageFetchResp
	rawJSON, err := json.Marshal(v.Value.Val())
	if err != nil {
		return nil, "", err
	}
	if err := json.Unmarshal(rawJSON, &out); err != nil {
		return nil, "", err
	}
	if !out.OK {
		return nil, "", fmt.Errorf("in-page fetch HTTP %d", out.Status)
	}
	raw, err := base64.StdEncoding.DecodeString(out.B64)
	if err != nil {
		return nil, "", fmt.Errorf("decode in-page base64: %w", err)
	}
	return raw, out.ContentType, nil
}

func fetchImageBytes(ctx context.Context, p *rod.Page, httpClient *http.Client, src string) ([]byte, string, error) {
	if strings.HasPrefix(src, "data:") {
		return DecodeDataURL(src)
	}
	if strings.HasPrefix(src, "blob:") {
		return fetchInPage(p, src)
	}
	if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") {
		// Prefer in-page fetch first because it automatically carries the logged-in
		// browser session cookies and Referer headers without leaking credentials.
		if raw, ct, err := fetchInPage(p, src); err == nil {
			return raw, ct, nil
		}
		// Fallback to direct HTTP GET (handles third-party CORS-blocked CDNs).
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, src, nil)
		if err != nil {
			return nil, "", err
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			return nil, "", err
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, "", fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 50<<20))
		if err != nil {
			return nil, "", err
		}
		return raw, resp.Header.Get("Content-Type"), nil
	}
	return nil, "", fmt.Errorf("unsupported image URL scheme: %s", truncate(src, 30))
}

// SaveImages runs deduplication (full URL + SHA-256 content hash), MIME extension mapping,
// and non-overwriting writes to outDir using the supplied fetcher.
func SaveImages(outDir string, urls []string, fetch func(src string) ([]byte, string, error)) (DownloadResult, error) {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return DownloadResult{}, fmt.Errorf("create output directory %q: %w", outDir, err)
	}
	res := DownloadResult{
		Files:  []string{},
		Errors: []string{},
	}
	seenURLs := make(map[string]bool)
	seenHashes := make(map[string]bool)
	idx := 0

	for _, src := range urls {
		if src == "" || seenURLs[src] {
			continue
		}
		seenURLs[src] = true
		raw, ct, err := fetch(src)
		if err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("FAIL %s: %v", truncate(src, 80), err))
			continue
		}
		sum := sha256.Sum256(raw)
		digest := hex.EncodeToString(sum[:])
		if seenHashes[digest] {
			continue
		}
		seenHashes[digest] = true
		ext := ExtForContentType(ct)
		dest := filepath.Join(outDir, fmt.Sprintf("asset-%02d-%s%s", idx, digest[:8], ext))
		if err := os.WriteFile(dest, raw, 0o644); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("FAIL write %s: %v", dest, err))
			continue
		}
		res.Files = append(res.Files, dest)
		idx++
	}
	res.Count = len(res.Files)
	return res, nil
}

// DownloadImages downloads visible generated assets on the current page into outDir.
// On campaign pages it automatically produces a strictly campaign-scoped Campaign Packet + manifest.json.
func (c *Client) DownloadImages(ctx context.Context, outDir string, minPx int) (DownloadResult, error) {
	return c.DownloadAssets(ctx, DownloadOptions{
		OutDir: outDir,
		MinPx:  minPx,
	})
}
