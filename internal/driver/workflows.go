package driver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
)

const (
	CampaignsURL  = "https://labs.google.com/pomelli/campaigns"
	PhotoshootURL = "https://labs.google.com/pomelli/photoshoot"
	BrandBookURL  = "https://labs.google.com/pomelli/brand-book"
)

var aspectRatioLabels = map[string]string{
	"story":        "Story (9:16)",
	"9:16":         "Story (9:16)",
	"story (9:16)": "Story (9:16)",
	"square":       "Square (1:1)",
	"1:1":          "Square (1:1)",
	"square (1:1)": "Square (1:1)",
	"feed":         "Feed (4:5)",
	"4:5":          "Feed (4:5)",
	"feed (4:5)":   "Feed (4:5)",
}

// NormalizeAspectRatio maps shorthand ("story", "square", "feed", "9:16", "1:1", "4:5")
// to Pomelli's exact menu label. Empty input returns "" with nil error.
func NormalizeAspectRatio(spec string) (string, error) {
	key := strings.ToLower(strings.TrimSpace(spec))
	if key == "" {
		return "", nil
	}
	if label, ok := aspectRatioLabels[key]; ok {
		return label, nil
	}
	return "", fmt.Errorf("unsupported aspect_ratio %q (valid: story/9:16, square/1:1, feed/4:5)", spec)
}

// PhotoshootOptions configures CreatePhotoshoot.
// Provide Prompt for prompt-based generation ("Generate or edit an image"),
// or ImagePath / AssetIndex for template-based product photoshoots.
type PhotoshootOptions struct {
	Prompt      string
	ImagePath   string
	AssetIndex  int // 0-based index into Business DNA / Catalog assets when >= 0 and ImagePath is empty
	AspectRatio string
	OutDir      string
	Timeout     time.Duration
}

// PhotoshootResult is returned by CreatePhotoshoot.
type PhotoshootResult struct {
	OK                bool            `json:"ok"`
	Mode              string          `json:"mode"`
	AspectRatio       string          `json:"aspect_ratio,omitempty"`
	Idle              bool            `json:"idle"`
	CatalogGenerating bool            `json:"catalog_generating,omitempty"`
	FailedDetected    bool            `json:"failed_detected"`
	FailureMessage    string          `json:"failure_message,omitempty"`
	URL               string          `json:"url"`
	Body              string          `json:"body,omitempty"`
	Screenshot        string          `json:"screenshot,omitempty"`
	Downloads         *DownloadResult `json:"downloads,omitempty"`
	Error             string          `json:"error,omitempty"`
}

// BrandBookOptions configures CreateBrandBook.
type BrandBookOptions struct {
	CoverIndex int // 0-based index into auto-generated Brand Book covers (default 0)
	Timeout    time.Duration
}

// BrandBookResult is returned by CreateBrandBook.
type BrandBookResult struct {
	OK            bool   `json:"ok"`
	AlreadyExists bool   `json:"already_exists,omitempty"`
	Idle          bool   `json:"idle"`
	URL           string `json:"url"`
	Body          string `json:"body,omitempty"`
	Screenshot    string `json:"screenshot,omitempty"`
	Error         string `json:"error,omitempty"`
}

func waitForHydration(ctx context.Context, p *rod.Page, maxWait time.Duration) {
	if maxWait <= 0 {
		maxWait = 5 * time.Second
	}
	deadline := time.Now().Add(maxWait)
	for time.Now().Before(deadline) {
		if body, err := pageBodyText(p); err == nil && len(strings.TrimSpace(body)) > 40 {
			return
		}
		if sleepCtx(ctx, 250*time.Millisecond) != nil {
			return
		}
	}
}

func selectAspectRatioOnPage(ctx context.Context, p *rod.Page, label string) error {
	if label == "" {
		return nil
	}
	// Open the visible aspect ratio trigger button (differs slightly between Campaigns and Photoshoot).
	v, err := p.Eval(`() => {
		const isVis = (el) => {
			const r = el.getBoundingClientRect();
			if (r.width < 2 || r.height < 2) return false;
			const s = getComputedStyle(el);
			return s.visibility !== 'hidden' && s.display !== 'none' && s.opacity !== '0';
		};
		const btns = Array.from(document.querySelectorAll('button')).filter(isVis);
		const trigger = btns.find(b => {
			const t = (b.innerText || '').toLowerCase();
			return t.includes('aspect_ratio') || t.includes('aspect ratio') || t.includes('(9:16)') || t.includes('(1:1)') || t.includes('(4:5)');
		});
		if (!trigger) return false;
		trigger.click();
		return true;
	}`)
	if err != nil {
		return fmt.Errorf("open aspect ratio menu: %w", err)
	}
	if !v.Value.Bool() {
		return errors.New("aspect ratio selector button not found on page")
	}
	if err := sleepCtx(ctx, 500*time.Millisecond); err != nil {
		return err
	}
	// Pick the matching option inside the Angular CDK overlay menu.
	picked, err := p.Eval(`(targetLabel) => {
		const lc = targetLabel.toLowerCase();
		const opts = Array.from(document.querySelectorAll('.cdk-overlay-pane button, .cdk-overlay-pane [role="menuitem"], .cdk-overlay-pane [role="option"], .cdk-overlay-pane li, .cdk-overlay-pane div'));
		const matches = opts.filter(el => {
			const r = el.getBoundingClientRect();
			if (r.width < 2 || r.height < 2) return false;
			return (el.innerText || '').trim().toLowerCase() === lc;
		});
		if (!matches.length) return false;
		matches[0].click();
		return true;
	}`, label)
	if err != nil {
		return fmt.Errorf("select aspect ratio %q: %w", label, err)
	}
	if !picked.Value.Bool() {
		return fmt.Errorf("aspect ratio option %q not found in dropdown", label)
	}
	return sleepCtx(ctx, 400*time.Millisecond)
}

// CreatePhotoshoot runs either prompt-based image generation ("Generate or edit an image")
// or template-based product photoshoot ("Create a product photoshoot").
func (c *Client) CreatePhotoshoot(ctx context.Context, opts PhotoshootOptions) (PhotoshootResult, error) {
	aspectLabel, err := NormalizeAspectRatio(opts.AspectRatio)
	if err != nil {
		return PhotoshootResult{}, err
	}
	prompt := strings.TrimSpace(opts.Prompt)
	imagePath := strings.TrimSpace(opts.ImagePath)
	if prompt == "" && imagePath == "" && opts.AssetIndex < 0 {
		return PhotoshootResult{}, errors.New("provide either prompt, image_path, or asset_index >= 0")
	}
	var absImage string
	if imagePath != "" {
		expanded := imagePath
		if strings.HasPrefix(expanded, "~/") {
			if home, err := os.UserHomeDir(); err == nil {
				expanded = filepath.Join(home, expanded[2:])
			}
		}
		absImage, err = filepath.Abs(expanded)
		if err != nil {
			return PhotoshootResult{}, fmt.Errorf("resolve image_path %q: %w", imagePath, err)
		}
		info, statErr := os.Stat(absImage)
		if statErr != nil || info.IsDir() {
			return PhotoshootResult{}, fmt.Errorf("image_path not found: %s", absImage)
		}
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 300 * time.Second
	}

	account, err := c.resolveAccount(ctx)
	if err != nil {
		return PhotoshootResult{}, err
	}
	var res PhotoshootResult
	err = c.withAccountPage(ctx, account, func(p *rod.Page) error {
		if err := p.Navigate(PomelliURL(account, "photoshoot")); err != nil {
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
			res = PhotoshootResult{
				OK:    false,
				URL:   st.URL,
				Error: "Pomelli session is not ready (sign in or check geo availability first).",
			}
			return nil
		}
		if err := assertPageAccount(p, account); err != nil {
			return err
		}

		if prompt != "" {
			res.Mode = "prompt"
			if _, err := clickTextOnPage(ctx, p, "Generate or edit an image"); err != nil {
				return err
			}
			if err := sleepCtx(ctx, 1200*time.Millisecond); err != nil {
				return err
			}
			if _, err := fillFirstInputOnPage(ctx, p, prompt, "connect-quill-input [contenteditable='true'], [contenteditable='true'], textarea"); err != nil {
				return err
			}
			if err := sleepCtx(ctx, 400*time.Millisecond); err != nil {
				return err
			}
			if aspectLabel != "" {
				if err := selectAspectRatioOnPage(ctx, p, aspectLabel); err != nil {
					return err
				}
				res.AspectRatio = aspectLabel
			}
			if err := assertPageAccount(p, account); err != nil {
				return err
			}
			if _, err := clickTextOnPage(ctx, p, "Generate"); err != nil {
				return err
			}
		} else {
			res.Mode = "product"
			if _, err := clickTextOnPage(ctx, p, "Create a product photoshoot"); err != nil {
				return err
			}
			if err := sleepCtx(ctx, 1500*time.Millisecond); err != nil {
				return err
			}
			if absImage != "" {
				if err := (proto.PageSetInterceptFileChooserDialog{Enabled: true}).Call(p); err != nil {
					return fmt.Errorf("enable file chooser interception: %w", err)
				}
				// Open product picker modal, then trigger upload if a separate Upload button appears.
				if _, err := clickTextOnPage(ctx, p, "Choose product image"); err != nil {
					return err
				}
				if err := sleepCtx(ctx, 1200*time.Millisecond); err != nil {
					return err
				}
				waitCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
				defer cancel()
				var evt proto.PageFileChooserOpened
				wait := p.Context(waitCtx).WaitEvent(&evt)
				if _, err := clickTextOnPage(ctx, p, "Upload"); err != nil {
					return fmt.Errorf("click Upload in product picker: %w", err)
				}
				done := make(chan struct{})
				go func() {
					wait()
					close(done)
				}()
				select {
				case <-done:
				case <-waitCtx.Done():
					return errors.New("timed out waiting for file chooser after clicking Upload")
				}
				if evt.BackendNodeID == 0 {
					return errors.New("file chooser opened without backendNodeId")
				}
				if err := (proto.DOMSetFileInputFiles{
					Files:         []string{absImage},
					BackendNodeID: evt.BackendNodeID,
				}).Call(p); err != nil {
					return fmt.Errorf("attach product image: %w", err)
				}
				if err := sleepCtx(ctx, 2*time.Second); err != nil {
					return err
				}
			} else {
				if _, err := clickTextOnPage(ctx, p, "Choose product image"); err != nil {
					return err
				}
				if err := sleepCtx(ctx, 2*time.Second); err != nil {
					return err
				}
				picked, err := p.Eval(`(idx) => {
					const imgs = Array.from(document.images).filter(i => {
						const r = i.getBoundingClientRect();
						return r.width > 80 && r.y > 160;
					});
					if (!imgs[idx]) return false;
					imgs[idx].click();
					return true;
				}`, opts.AssetIndex)
				if err != nil || !picked.Value.Bool() {
					return fmt.Errorf("no product/DNA asset found at index %d", opts.AssetIndex)
				}
				if err := sleepCtx(ctx, 800*time.Millisecond); err != nil {
					return err
				}
			}
			// Optional confirmation button in picker modal
			_, _ = clickTextOnPage(ctx, p, "Looks Good")
			_, _ = clickTextOnPage(ctx, p, "Confirm")
			if err := sleepCtx(ctx, 1500*time.Millisecond); err != nil {
				return err
			}
			if aspectLabel != "" {
				if err := selectAspectRatioOnPage(ctx, p, aspectLabel); err != nil {
					return err
				}
				res.AspectRatio = aspectLabel
			}
			_, _ = waitIdleOnPage(ctx, p, 2*time.Second, 90*time.Second, nil)
			if err := assertPageAccount(p, account); err != nil {
				return err
			}
			_, _ = clickTextOnPage(ctx, p, "Generate Photoshoot")
		}

		if err := sleepCtx(ctx, 3*time.Second); err != nil {
			return err
		}
		idle, err := waitIdleOnPage(ctx, p, 3*time.Second, timeout, nil)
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
		failed, failureMsg := detectFailureBannerOnPage(p)
		shotPath, err := c.shotPage(p, "photoshoot")
		if err != nil {
			return err
		}

		res.OK = !failed
		res.Idle = idle
		res.CatalogGenerating = sidebarCatalogGenerating(p)
		res.FailedDetected = failed
		res.FailureMessage = failureMsg
		res.URL = u
		res.Body = truncate(body, 2200)
		res.Screenshot = shotPath
		return nil
	})
	if err != nil {
		return PhotoshootResult{}, err
	}

	if opts.OutDir != "" && res.OK {
		dl, dlErr := c.DownloadImages(ctx, opts.OutDir, 200)
		if dlErr != nil {
			return res, dlErr
		}
		res.Downloads = &dl
	}
	return res, nil
}

// CreateBrandBook opens Pomelli's Brand Book page and completes the 2-step Brand Book
// wizard if a Brand Book has not yet been generated.
func (c *Client) CreateBrandBook(ctx context.Context, opts BrandBookOptions) (BrandBookResult, error) {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 300 * time.Second
	}
	account, err := c.resolveAccount(ctx)
	if err != nil {
		return BrandBookResult{}, err
	}
	var res BrandBookResult
	err = c.withAccountPage(ctx, account, func(p *rod.Page) error {
		if err := p.Navigate(PomelliURL(account, "brand-book")); err != nil {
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
			res = BrandBookResult{
				OK:    false,
				URL:   st.URL,
				Error: "Pomelli session is not ready (sign in or check geo availability first).",
			}
			return nil
		}

		// Wait for initial "Loading your Brand Book" banner to settle.
		_, _ = waitIdleOnPage(ctx, p, 2*time.Second, 60*time.Second, nil)
		if err := assertPageAccount(p, account); err != nil {
			return err
		}
		body, err := pageBodyText(p)
		if err != nil {
			return err
		}
		bodyLC := strings.ToLower(body)

		// If the wizard hasn't auto-opened and "Get started" is present, click it.
		if !strings.Contains(bodyLC, "step 1 of 2") && strings.Contains(bodyLC, "get started") {
			_, _ = clickTextOnPage(ctx, p, "Get started")
			if err := sleepCtx(ctx, 1500*time.Millisecond); err != nil {
				return err
			}
			body, _ = pageBodyText(p)
			bodyLC = strings.ToLower(body)
		}

		if strings.Contains(bodyLC, "step 1 of 2") {
			// Select requested cover card if CoverIndex > 0 (cover 0 is pre-selected by default).
			if opts.CoverIndex > 0 {
				v, _ := p.Eval(`(idx) => {
					const cards = Array.from(document.querySelectorAll('div')).filter(el => {
						const r = el.getBoundingClientRect();
						if (r.width < 120 || r.height < 80) return false;
						const txt = (el.innerText || '').trim();
						return txt.includes('BRAND BOOK') && !el.querySelector('button');
					});
					if (!cards[idx]) return false;
					cards[idx].click();
					return true;
				}`, opts.CoverIndex)
				if v != nil && v.Value.Bool() {
					_ = sleepCtx(ctx, 500*time.Millisecond)
				}
			}
			if err := assertPageAccount(p, account); err != nil {
				return err
			}
			if _, err := clickTextOnPage(ctx, p, "Confirm"); err != nil {
				return fmt.Errorf("confirm Brand Book Step 1: %w", err)
			}
			if err := sleepCtx(ctx, 2*time.Second); err != nil {
				return err
			}
			// Handle Step 2 of 2 if present ("Confirm" requires 3-7 images; fall back to "Skip" if disabled).
			body2, _ := pageBodyText(p)
			if strings.Contains(strings.ToLower(body2), "step 2 of 2") {
				confirmEnabled, _ := p.Eval(`() => {
					const b = Array.from(document.querySelectorAll('button')).find(x => (x.innerText||'').trim().toLowerCase() === 'confirm');
					return !!(b && !b.disabled && b.getAttribute('aria-disabled') !== 'true');
				}`)
				if confirmEnabled != nil && confirmEnabled.Value.Bool() {
					_, _ = clickTextOnPage(ctx, p, "Confirm")
				} else if _, err := clickTextOnPage(ctx, p, "Skip"); err != nil {
					_, _ = clickTextOnPage(ctx, p, "Generate")
				}
			}
			if err := sleepCtx(ctx, 2*time.Second); err != nil {
				return err
			}
			idle, err := waitIdleOnPage(ctx, p, 3*time.Second, timeout, nil)
			if err != nil {
				return err
			}
			u, _, _ := pageURLAndTitle(p)
			finalBody, _ := pageBodyText(p)
			shotPath, _ := c.shotPage(p, "brand-book")
			res = BrandBookResult{
				OK:         true,
				Idle:       idle,
				URL:        u,
				Body:       truncate(finalBody, 6000),
				Screenshot: shotPath,
			}
			return nil
		}

		// Already generated Brand Book (no wizard shown)
		u, _, _ := pageURLAndTitle(p)
		shotPath, _ := c.shotPage(p, "brand-book")
		res = BrandBookResult{
			OK:            true,
			AlreadyExists: true,
			Idle:          true,
			URL:           u,
			Body:          truncate(body, 6000),
			Screenshot:    shotPath,
		}
		return nil
	})
	return res, err
}

// MarshalJSONCompact is a small helper for tests/debugging.
func marshalDebug(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
